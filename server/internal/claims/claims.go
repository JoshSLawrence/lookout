// Package claims manages which Team each app registration belongs to
// (ADR-0004): claims, claim requests, releases and transfers.
//
//   - A Team owner claims an unclaimed app registration directly if their
//     Account's home Entra identity, tenant ID and object ID, is one of its
//     Entra owners. The check reads the owners live from Graph, within the
//     refresh budgets, or uses the mirrored owners when a budget is spent
//     (entra.Service.OwnersForClaim). An Organization admin can claim
//     directly for any Team.
//   - Otherwise the Team submits a claim request, which every Organization
//     admin is emailed about. An Organization admin approves or denies it,
//     and the Team's owners are emailed the outcome. Several Teams may
//     have pending requests for one app registration; any claim of it
//     decides the rest automatically.
//   - Releasing ends the claim, deletes the app registration's Rotation
//     bindings (releaseBindings) and ends its exemptions
//     (exemptions.EndAll). Notes stay with the app registration.
//   - Transferring moves the claim to another Team, keeping its Rotation
//     bindings, exemptions and Notes (transfer.go).
//
// Connection app registrations, an Entra tenant's Entra connection, the
// Organization's Mail connection or one of its Key Vault connections, are never
// claimed or requested.
//
// The HTTP API's authorization layer only checks that the Account is an
// Organization member. Every change here locks the Organization
// (tenancy.LockTeam, tenancy.LockAsAdmin) and checks the Account's role and
// the app registration's state again inside its transaction. The claims
// table's primary key is the last line: an app registration can't be in
// two claims whatever happens. Every change is audited in the same
// transaction, and its emails are recorded there too.
package claims

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/exemptions"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Errors. tenancy.ErrNotFound, tenancy.ErrForbidden and
// tenancy.ErrTeamNotFound mean what they mean there, and
// entra.ErrDeletedInEntra that the app registration is gone from Entra.
var (
	// ErrAlreadyClaimed means a Team already claims the app registration.
	ErrAlreadyClaimed = errors.New("the app registration is already claimed")
	// ErrConnectionApp means the app registration is an Entra connection's,
	// the Mail connection's or a Key Vault connection's, which no Team can
	// claim.
	ErrConnectionApp = errors.New("connection app registrations can't be claimed")
	// ErrNotClaimed means no Team claims the app registration, or not the
	// one the caller saw.
	ErrNotClaimed = errors.New("the app registration isn't claimed")
	// ErrRequestPending means the Team already has a pending claim request
	// for the app registration.
	ErrRequestPending = errors.New("the Team already has a pending claim request for it")
	// ErrRequestNotFound means the Organization has no such claim request,
	// or the Account can't see it.
	ErrRequestNotFound = errors.New("claim request not found")
	// ErrRequestDecided means the claim request isn't pending any more.
	ErrRequestDecided = errors.New("the claim request was already decided or cancelled")
	// ErrInvalidJustification and ErrInvalidReason mean the text is empty
	// (a justification), too long, or isn't valid text.
	ErrInvalidJustification = errors.New("invalid justification")
	ErrInvalidReason        = errors.New("invalid reason")
	// ErrRoleChanged means the Account's Organization role changed while a
	// claim was being checked. Trying again checks it afresh.
	ErrRoleChanged = errors.New("your role changed during the claim")
)

// MaxTextLength is the longest a justification or reason may be, in
// characters.
const MaxTextLength = 2000

// Claim requests email every Organization admin, so each Account may submit
// at most RequestsPerWindow Requests, claim requests and Membership
// requests together, in an Organization per RequestWindow (the budget
// package tenancy shares), and a Team that submits again for the same app
// registration within RequestWindow, such as after cancelling, emails
// nobody.
const (
	RequestsPerWindow = tenancy.RequestsPerWindow
	RequestWindow     = tenancy.RequestWindow
)

// RequestRateLimitedError means the Account has submitted
// RequestsPerWindow Requests in the Organization in the last RequestWindow.
// It may submit again after RetryAfter.
type RequestRateLimitedError = tenancy.RequestRateLimitedError

// NotEntraOwnerError means a Team owner who isn't an Organization admin
// tried to claim an app registration directly, and their Account's home
// Entra identity isn't one of its Entra owners. Owners says where the
// check read them from. Submitting a claim request is the way forward.
type NotEntraOwnerError struct {
	Owners entra.ClaimOwners
}

func (e *NotEntraOwnerError) Error() string {
	return "you aren't one of the app registration's Entra owners"
}

// Method is how an app registration was claimed.
type Method string

// Methods.
const (
	// MethodEntraOwner is a Team owner who is one of its Entra owners.
	MethodEntraOwner Method = "entra_owner"
	// MethodOrganizationAdmin is an Organization admin claiming it directly
	// for a Team.
	MethodOrganizationAdmin Method = "organization_admin"
	// MethodClaimRequest is an approved claim request.
	MethodClaimRequest Method = "claim_request"
)

// Claim request statuses.
const (
	StatusPending   = "pending"
	StatusApproved  = "approved"
	StatusDenied    = "denied"
	StatusCancelled = "cancelled"
)

// OwnerChecker reads an app registration's Entra owners for a claim's
// ownership check. *entra.Service implements it.
type OwnerChecker interface {
	OwnersForClaim(ctx context.Context, m tenancy.Membership, id uuid.UUID) (entra.ClaimOwners, error)
}

var _ OwnerChecker = (*entra.Service)(nil)

// Recorder records notification events in a transaction. *notify.Recorder
// implements it.
type Recorder interface {
	Record(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, e notify.Event) (uuid.UUID, error)
}

var _ Recorder = (*notify.Recorder)(nil)

// Service manages claims and claim requests.
type Service struct {
	pool     *pgxpool.Pool
	q        *dbq.Queries
	owners   OwnerChecker
	recorder Recorder
	// baseURL is LOOKOUT_PUBLIC_BASE_URL, which emails link under.
	baseURL string
	log     *slog.Logger
	// Now is the clock a bulk Claim checks the mirror's freshness by; tests
	// replace it.
	Now func() time.Time
}

var _ tenancy.TeamReleaser = (*Service)(nil)

// New returns a Service. owners checks Entra ownership for direct claims;
// recorder records the claim request emails; publicBaseURL is where those
// emails link to.
func New(pool *pgxpool.Pool, owners OwnerChecker, recorder Recorder, publicBaseURL string, log *slog.Logger) *Service {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Service{pool: pool, q: dbq.New(pool), owners: owners, recorder: recorder, baseURL: publicBaseURL, log: log, Now: time.Now}
}

// Claimed is the outcome of a direct claim.
type Claimed struct {
	Method Method
	// Owners is the ownership check, for a claim as one of the app
	// registration's Entra owners. It's nil when an Organization admin
	// claimed it, which needs no check.
	Owners *entra.ClaimOwners
}

// Claim claims an unclaimed app registration for a Team. The acting
// Account must be a Team owner of the Team or an Organization admin. A
// Team owner who isn't an Organization admin must also be one of the app
// registration's Entra owners, as read live (or, past a refresh budget,
// from the mirror); otherwise it fails with *NotEntraOwnerError and the
// Team can submit a claim request instead.
//
// Claiming decides the app registration's pending claim requests: the
// claiming Team's own is cancelled and every other Team's denied, and
// those Teams' owners are emailed.
func (s *Service) Claim(ctx context.Context, m tenancy.Membership, appRegistrationID, teamID uuid.UUID) (Claimed, error) {
	// Check what can be checked without Graph first, so a claim that will
	// fail anyway spends no refresh budget.
	app, err := s.appRegistration(ctx, s.q, m, appRegistrationID)
	if err != nil {
		return Claimed{}, err
	}
	if err := claimable(app); err != nil {
		return Claimed{}, err
	}
	team, err := s.q.GetTeam(ctx, dbq.GetTeamParams{OrganizationID: m.OrgID, AccountID: m.AccountID, TeamID: teamID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Claimed{}, tenancy.ErrTeamNotFound
	}
	if err != nil {
		return Claimed{}, fmt.Errorf("read Team: %w", err)
	}
	isOwner := team.MyRole != nil && tenancy.TeamRole(*team.MyRole) == tenancy.TeamRoleOwner
	if !isOwner && !m.IsAdmin() {
		return Claimed{}, tenancy.ErrForbidden
	}
	var owners *entra.ClaimOwners
	if !m.IsAdmin() {
		o, err := s.owners.OwnersForClaim(ctx, m, appRegistrationID)
		if err != nil {
			return Claimed{}, err
		}
		owners = &o
	}

	out := Claimed{Owners: owners}
	err = s.inTx(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		access, err := tenancy.LockTeam(ctx, q, m, teamID)
		if err != nil {
			return err
		}
		if !access.CanManage() {
			return tenancy.ErrForbidden
		}
		app, err := s.lockAppRegistration(ctx, q, m, appRegistrationID)
		if err != nil {
			return err
		}
		if err := claimable(app); err != nil {
			return err
		}
		actor := audit.Account(m.AccountID, audit.RoleOrganizationAdmin)
		out.Method = MethodOrganizationAdmin
		if access.OrgRole() != tenancy.RoleAdmin {
			if owners == nil {
				return ErrRoleChanged
			}
			ok, err := isEntraOwner(ctx, q, m.AccountID, app, owners.Owners)
			if err != nil {
				return err
			}
			if !ok {
				return &NotEntraOwnerError{Owners: *owners}
			}
			actor = audit.Account(m.AccountID, audit.RoleTeamOwner)
			out.Method = MethodEntraOwner
		}
		details := map[string]any{"method": string(out.Method)}
		if owners != nil && out.Method == MethodEntraOwner {
			details["ownerCheck"] = string(owners.Source)
			if owners.MirroredAt != nil {
				details["ownersReadAt"] = owners.MirroredAt.UTC().Format(time.RFC3339)
			}
		}
		if err := s.insertClaim(ctx, q, m, app, access.TeamID(), access.TeamName(), out.Method, actor, details); err != nil {
			return err
		}
		return s.decidePending(ctx, tx, q, m, app, access.TeamID(), access.TeamName(), nil, actor, nil)
	})
	if err != nil {
		return Claimed{}, err
	}
	s.log.InfoContext(ctx, "claimed an app registration", "organization_id", m.OrgID, "app_registration_id", appRegistrationID,
		"team_id", teamID, "method", out.Method)
	return out, nil
}

// isEntraOwner reports whether the Account's home Entra identity is one of
// owners of app: the same Entra tenant, and its object ID among them. A
// guest in the app registration's tenant has another object ID there, so
// it never matches.
func isEntraOwner(ctx context.Context, q *dbq.Queries, accountID uuid.UUID, app dbq.AppRegistrationView, owners []uuid.UUID) (bool, error) {
	id, err := q.GetActorEntraIdentity(ctx, accountID)
	if err != nil {
		return false, fmt.Errorf("read your Entra identity: %w", err)
	}
	return id.EntraTenantID == app.EntraTenantID && slices.Contains(owners, id.EntraObjectID), nil
}

// claimable fails unless a Team may claim, or request, app now.
func claimable(app dbq.AppRegistrationView) error {
	switch {
	case app.IsEntraConnection || app.IsMailConnection || app.IsKeyVaultConnection:
		return ErrConnectionApp
	case app.TeamID != nil:
		return ErrAlreadyClaimed
	case app.DeletedInEntraAt != nil:
		return entra.ErrDeletedInEntra
	}
	return nil
}

func (s *Service) appRegistration(ctx context.Context, q *dbq.Queries, m tenancy.Membership, id uuid.UUID) (dbq.AppRegistrationView, error) {
	app, err := q.GetAppRegistration(ctx, dbq.GetAppRegistrationParams{OrganizationID: m.OrgID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return dbq.AppRegistrationView{}, tenancy.ErrNotFound
	}
	if err != nil {
		return dbq.AppRegistrationView{}, fmt.Errorf("read app registration: %w", err)
	}
	return app, nil
}

// lockAppRegistration locks one of the Organization's app registrations
// against being dropped meanwhile, and reads it again.
func (s *Service) lockAppRegistration(ctx context.Context, q *dbq.Queries, m tenancy.Membership, id uuid.UUID) (dbq.AppRegistrationView, error) {
	if _, err := q.LockAppRegistrationForClaim(ctx, dbq.LockAppRegistrationForClaimParams{OrganizationID: m.OrgID, ID: id}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return dbq.AppRegistrationView{}, tenancy.ErrNotFound
		}
		return dbq.AppRegistrationView{}, fmt.Errorf("lock app registration: %w", err)
	}
	return s.appRegistration(ctx, q, m, id)
}

// insertClaim claims app for a Team and audits it.
func (s *Service) insertClaim(ctx context.Context, q *dbq.Queries, m tenancy.Membership, app dbq.AppRegistrationView,
	teamID uuid.UUID, teamName string, method Method, actor audit.Actor, details map[string]any,
) error {
	_, err := q.InsertClaim(ctx, dbq.InsertClaimParams{
		AppRegistrationID: app.ID, OrganizationID: m.OrgID, TeamID: teamID, Method: string(method), ClaimedBy: &m.AccountID,
	})
	if isUniqueViolation(err, "claims_pkey") {
		return ErrAlreadyClaimed
	}
	if err != nil {
		return fmt.Errorf("claim the app registration: %w", err)
	}
	d := appDetails(app)
	d["teamId"], d["team"] = teamID.String(), teamName
	for k, v := range details {
		d[k] = v
	}
	return audit.Record(ctx, q, audit.Entry{
		Organization: &m.OrgID, Actor: actor, Action: audit.AppRegistrationClaimed,
		TargetType: audit.TargetAppRegistration, TargetID: app.ID.String(),
		Related: audit.ForAppRegistration(app.ID, app.EntraTenantID, &teamID), Details: d,
	})
}

// decidePending decides the app registration's pending claim requests,
// now that teamName's Team has claimed it: approved, if set, is the one
// being approved, which the caller decides. The claiming Team's own other
// request is cancelled, every other Team's is denied, and the denied
// Teams' owners are emailed: for a bulk action's row, bulkActionID, once
// for the whole bulk action (notify.Event.BulkActionID).
func (s *Service) decidePending(ctx context.Context, tx pgx.Tx, q *dbq.Queries, m tenancy.Membership, app dbq.AppRegistrationView,
	teamID uuid.UUID, teamName string, approved *uuid.UUID, actor audit.Actor, bulkActionID *uuid.UUID,
) error {
	pending, err := q.ListPendingClaimRequestsOfAppForUpdate(ctx, dbq.ListPendingClaimRequestsOfAppForUpdateParams{
		OrganizationID: m.OrgID, AppRegistrationID: app.ID,
	})
	if err != nil {
		return fmt.Errorf("list the app registration's pending claim requests: %w", err)
	}
	for _, r := range pending {
		if approved != nil && r.ID == *approved {
			continue
		}
		status, reason := StatusDenied, fmt.Sprintf("The %s Team claimed this app registration.", teamName)
		email := decideEmail{claimedBy: teamName, bulkActionID: bulkActionID}
		if approved != nil {
			reason = fmt.Sprintf("An Organization admin approved the %s Team's claim request for this app registration.", teamName)
			email.claimedBy, email.approvedFor = "", teamName
		}
		if r.TeamID != nil && *r.TeamID == teamID {
			status, reason = StatusCancelled, "The Team claimed this app registration directly."
		}
		if err := s.decide(ctx, tx, q, m, app, r, status, reason, true, actor, email); err != nil {
			return err
		}
	}
	return nil
}

// decideEmail is what decide's email says besides the decision: the Team
// whose direct claim decided it, if one did, or whose request an
// Organization admin approved, if that did, and the bulk action, if it's a
// bulk action's row, which sends its emails once for the whole bulk action
// and whose ID the audit entry gets.
type decideEmail struct {
	claimedBy, approvedFor string
	bulkActionID           *uuid.UUID
}

// decide decides a pending claim request, audits it and, unless it's
// cancelled, emails its Team's owners the outcome.
func (s *Service) decide(ctx context.Context, tx pgx.Tx, q *dbq.Queries, m tenancy.Membership, app dbq.AppRegistrationView,
	r dbq.ClaimRequest, status, reason string, automatic bool, actor audit.Actor, email decideEmail,
) error {
	var why *string
	if reason != "" {
		why = &reason
	}
	decided, err := q.DecideClaimRequest(ctx, dbq.DecideClaimRequestParams{
		OrganizationID: m.OrgID, ID: r.ID, Status: status, DecidedBy: actor.AccountID, Reason: why, Automatic: automatic,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrRequestDecided
	}
	if err != nil {
		return fmt.Errorf("decide the claim request: %w", err)
	}
	action := map[string]audit.Action{
		StatusApproved: audit.ClaimRequestApproved, StatusDenied: audit.ClaimRequestDenied, StatusCancelled: audit.ClaimRequestCancelled,
	}[status]
	d := requestDetails(app, decided)
	d["automatic"] = automatic
	if reason != "" {
		d["reason"] = reason
	}
	if email.bulkActionID != nil {
		d["bulkActionId"] = email.bulkActionID.String()
	}
	if err := audit.Record(ctx, q, audit.Entry{
		Organization: &m.OrgID, Actor: actor, Action: action,
		TargetType: audit.TargetClaimRequest, TargetID: r.ID.String(),
		Related: audit.ForAppRegistration(app.ID, app.EntraTenantID, decided.TeamID), Details: d,
	}); err != nil {
		return err
	}
	if status == StatusCancelled || decided.TeamID == nil {
		return nil
	}
	decidedBy := "Lookout"
	if actor.AccountID != nil {
		decidedBy, err = displayName(ctx, q, *actor.AccountID)
		if err != nil {
			return err
		}
	}
	_, err = s.recorder.Record(ctx, tx, m.OrgID, notify.Event{
		Kind:         notify.KindClaimRequestDecided,
		TeamOwnersOf: decided.TeamID,
		Data: notify.ClaimRequestDecidedData{
			OrganizationName:    m.Name,
			TeamName:            decided.TeamName,
			AppRegistrationName: app.DisplayName,
			Approved:            status == StatusApproved,
			Automatic:           automatic,
			DecidedBy:           decidedBy,
			Reason:              reason,
			ClaimedBy:           email.claimedBy,
			ApprovedFor:         email.approvedFor,
			AppRegistrationURL:  s.appRegistrationURL(m, app.ID),
			RequestsURL:         s.requestsURL(m),
		},
		BulkActionID: email.bulkActionID,
	})
	return err
}

// Request submits a claim request for the Team to claim an unclaimed app
// registration, with a justification for the Organization admins, who are
// each emailed, unless the Team submitted one for it within RequestWindow.
// The acting Account must be a Team owner of the Team or an Organization
// admin, and may submit RequestsPerWindow Requests, claim requests and
// Membership requests together, per RequestWindow in the Organization
// (*RequestRateLimitedError). A Team can have one pending
// request per app registration (ErrRequestPending).
func (s *Service) Request(ctx context.Context, m tenancy.Membership, appRegistrationID, teamID uuid.UUID, justification string) (Request, error) {
	justification, err := CleanJustification(justification)
	if err != nil {
		return Request{}, err
	}
	var id uuid.UUID
	err = s.inTx(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		access, err := tenancy.LockTeam(ctx, q, m, teamID)
		if err != nil {
			return err
		}
		if !access.CanManage() {
			return tenancy.ErrForbidden
		}
		app, err := s.lockAppRegistration(ctx, q, m, appRegistrationID)
		if err != nil {
			return err
		}
		if err := claimable(app); err != nil {
			return err
		}
		if err := tenancy.CheckRequestBudget(ctx, q, m); err != nil {
			return err
		}
		id, err = s.submit(ctx, tx, q, m, access, app, justification, nil)
		return err
	})
	if err != nil {
		return Request{}, err
	}
	return s.getRequest(ctx, m, id, true)
}

// CleanJustification is a Request's justification as it's stored, trimmed,
// or ErrInvalidJustification if it's empty, too long, or isn't valid text.
func CleanJustification(justification string) (string, error) {
	justification, err := cleanText(justification, ErrInvalidJustification)
	if err != nil {
		return "", err
	}
	if justification == "" {
		return "", fmt.Errorf("%w: say why the Team should have it", ErrInvalidJustification)
	}
	return justification, nil
}

// submit submits, in q's transaction, under the Organization's lock, the
// claim request of access's Team for app, which the caller has checked may
// be claimed, audits it and, unless the Team submitted one for it within
// RequestWindow, emails the Organization admins: for a bulk Request's row,
// bulkActionID, once for the whole bulk action (notify.Event.BulkActionID).
func (s *Service) submit(ctx context.Context, tx pgx.Tx, q *dbq.Queries, m tenancy.Membership, access tenancy.TeamAccess,
	app dbq.AppRegistrationView, justification string, bulkActionID *uuid.UUID,
) (uuid.UUID, error) {
	teamID := access.TeamID()
	window := int32(RequestWindow / time.Second)
	// A Team asking again for the same app registration within the
	// window has already emailed the Organization admins.
	resubmitted, err := q.TeamRequestedRecently(ctx, dbq.TeamRequestedRecentlyParams{
		OrganizationID: m.OrgID, TeamID: &teamID, AppRegistrationID: app.ID, WindowSecs: window,
	})
	if err != nil {
		return uuid.Nil, fmt.Errorf("check the Team's recent claim requests: %w", err)
	}
	teamName := access.TeamName()
	r, err := q.InsertClaimRequest(ctx, dbq.InsertClaimRequestParams{
		OrganizationID: m.OrgID, AppRegistrationID: app.ID, TeamID: &teamID, TeamName: teamName,
		RequestedBy: &m.AccountID, Justification: justification, BulkActionID: bulkActionID,
	})
	if isUniqueViolation(err, "claim_requests_pending_key") {
		return uuid.Nil, ErrRequestPending
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("submit the claim request: %w", err)
	}
	details := requestDetails(app, r)
	details["adminsEmailed"] = !resubmitted
	if bulkActionID != nil {
		details["bulkActionId"] = bulkActionID.String()
	}
	if err := audit.Record(ctx, q, audit.Entry{
		Organization: &m.OrgID, Actor: access.ManagerActor(), Action: audit.ClaimRequestSubmitted,
		TargetType: audit.TargetClaimRequest, TargetID: r.ID.String(),
		Related: audit.ForAppRegistration(app.ID, app.EntraTenantID, &teamID), Details: details,
	}); err != nil {
		return uuid.Nil, err
	}
	if resubmitted {
		return r.ID, nil
	}
	requester, err := displayName(ctx, q, m.AccountID)
	if err != nil {
		return uuid.Nil, err
	}
	_, err = s.recorder.Record(ctx, tx, m.OrgID, notify.Event{
		Kind:               notify.KindClaimRequestSubmitted,
		OrganizationAdmins: true,
		Data: notify.ClaimRequestSubmittedData{
			OrganizationName:    m.Name,
			TeamName:            teamName,
			AppRegistrationName: app.DisplayName,
			RequestedBy:         requester,
			Justification:       justification,
			RequestsURL:         s.requestsURL(m),
		},
		BulkActionID: bulkActionID,
	})
	return r.ID, err
}

// Approve approves a pending claim request: its Team claims the app
// registration, the app registration's other pending requests are denied
// automatically, and every Team concerned is emailed. Only Organization
// admins can. reason is optional.
func (s *Service) Approve(ctx context.Context, m tenancy.Membership, requestID uuid.UUID, reason string) (Request, error) {
	return s.decideAsAdmin(ctx, m, requestID, reason, StatusApproved)
}

// Deny denies a pending claim request and emails its Team's owners. Only
// Organization admins can. reason is optional.
func (s *Service) Deny(ctx context.Context, m tenancy.Membership, requestID uuid.UUID, reason string) (Request, error) {
	return s.decideAsAdmin(ctx, m, requestID, reason, StatusDenied)
}

func (s *Service) decideAsAdmin(ctx context.Context, m tenancy.Membership, requestID uuid.UUID, reason, status string) (Request, error) {
	reason, err := cleanText(reason, ErrInvalidReason)
	if err != nil {
		return Request{}, err
	}
	err = s.inTx(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		return s.decideAsAdminIn(ctx, tx, q, m, requestID, reason, status, nil)
	})
	if err != nil {
		return Request{}, err
	}
	return s.getRequest(ctx, m, requestID, false)
}

// decideAsAdminIn approves or denies a pending claim request in q's
// transaction, as one Approve or Deny does, with reason, cleaned: for a
// bulk action's row, bulkActionID, whose status it checks after the
// Organization's lock and before anything changes
// (ErrBulkActionStopped), and on whose row it records that it decided, in
// the same transaction. Its audit entries then name the bulk action, and
// its emails are held, to go with the bulk action's others once it ends.
// A claim request no longer pending is a *tenancy.RequestDecidedError,
// which is ErrRequestDecided; an app registration a Team claims already,
// approving, a *ClaimedByError.
func (s *Service) decideAsAdminIn(ctx context.Context, tx pgx.Tx, q *dbq.Queries, m tenancy.Membership, requestID uuid.UUID,
	reason, status string, bulkActionID *uuid.UUID,
) error {
	if bulkActionID != nil {
		tenancy.BeforeBulkDecide(ctx)
	}
	if err := tenancy.LockAsAdmin(ctx, q, m); err != nil {
		return err
	}
	if bulkActionID != nil {
		if err := tenancy.CheckBulkActionRunning(ctx, q, *bulkActionID); err != nil {
			return err
		}
	}
	r, err := q.GetClaimRequestForUpdate(ctx, dbq.GetClaimRequestForUpdateParams{OrganizationID: m.OrgID, ID: requestID})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrRequestNotFound
	}
	if err != nil {
		return fmt.Errorf("read the claim request: %w", err)
	}
	if r.Status != StatusPending || r.TeamID == nil {
		return decidedRequest(ctx, q, r)
	}
	app, err := s.lockAppRegistration(ctx, q, m, r.AppRegistrationID)
	if err != nil {
		return err
	}
	actor := m.Actor()
	if status == StatusApproved {
		if err := claimable(app); errors.Is(err, ErrAlreadyClaimed) {
			return &ClaimedByError{Team: deref(app.TeamName)}
		} else if err != nil {
			return err
		}
		details := map[string]any{"method": string(MethodClaimRequest), "claimRequestId": r.ID.String()}
		if bulkActionID != nil {
			details["bulkActionId"] = bulkActionID.String()
		}
		if err := s.insertClaim(ctx, q, m, app, *r.TeamID, r.TeamName, MethodClaimRequest, actor, details); err != nil {
			return err
		}
	}
	if err := s.decide(ctx, tx, q, m, app, r, status, reason, false, actor, decideEmail{bulkActionID: bulkActionID}); err != nil {
		return err
	}
	if status == StatusApproved {
		if err := s.decidePending(ctx, tx, q, m, app, *r.TeamID, r.TeamName, &r.ID, actor, bulkActionID); err != nil {
			return err
		}
	}
	if bulkActionID != nil {
		return tenancy.MarkBulkRequestDecided(ctx, q, *bulkActionID, r.ID)
	}
	return nil
}

// decidedRequest is the error for a claim request that's no longer
// pending, or whose Team is gone, which no one may decide.
func decidedRequest(ctx context.Context, q *dbq.Queries, r dbq.ClaimRequest) error {
	if r.Status == StatusPending {
		// A claim request's only other party is its Team.
		return &tenancy.RequestGoneError{Sentinel: ErrRequestDecided}
	}
	return tenancy.NewRequestDecidedError(ctx, q, ErrRequestDecided, r.Status, r.DecidedBy, r.Automatic, r.Reason)
}

// Cancel withdraws a pending claim request. Only the Account that
// submitted it can, as long as it's still an Organization member.
func (s *Service) Cancel(ctx context.Context, m tenancy.Membership, requestID uuid.UUID) (Request, error) {
	err := s.inTx(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		return s.cancelIn(ctx, tx, q, m, requestID, nil)
	})
	if err != nil {
		return Request{}, err
	}
	return s.getRequest(ctx, m, requestID, false)
}

// cancelIn withdraws a pending claim request in q's transaction, as one
// Cancel does: for a bulk action's row, bulkActionID, as decideAsAdminIn
// has it.
func (s *Service) cancelIn(ctx context.Context, tx pgx.Tx, q *dbq.Queries, m tenancy.Membership, requestID uuid.UUID,
	bulkActionID *uuid.UUID,
) error {
	if bulkActionID != nil {
		tenancy.BeforeBulkDecide(ctx)
	}
	role, err := tenancy.LockAsMember(ctx, q, m)
	if err != nil {
		return err
	}
	if bulkActionID != nil {
		if err := tenancy.CheckBulkActionRunning(ctx, q, *bulkActionID); err != nil {
			return err
		}
	}
	r, err := q.GetClaimRequestForUpdate(ctx, dbq.GetClaimRequestForUpdateParams{OrganizationID: m.OrgID, ID: requestID})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrRequestNotFound
	}
	if err != nil {
		return fmt.Errorf("read the claim request: %w", err)
	}
	if r.RequestedBy == nil || *r.RequestedBy != m.AccountID {
		if visible, err := s.canSee(ctx, q, m, r); err != nil {
			return err
		} else if !visible {
			return ErrRequestNotFound
		}
		return tenancy.ErrForbidden
	}
	if r.Status != StatusPending {
		return decidedRequest(ctx, q, r)
	}
	app, err := s.appRegistration(ctx, q, m, r.AppRegistrationID)
	if err != nil {
		return err
	}
	if err := s.decide(ctx, tx, q, m, app, r, StatusCancelled, "", false, m.MemberActor(role), decideEmail{bulkActionID: bulkActionID}); err != nil {
		return err
	}
	if bulkActionID != nil {
		return tenancy.MarkBulkRequestDecided(ctx, q, *bulkActionID, r.ID)
	}
	return nil
}

// canSee reports whether the member may see a claim request: Organization
// admins see every one, others those of their own Teams and their own.
func (s *Service) canSee(ctx context.Context, q *dbq.Queries, m tenancy.Membership, r dbq.ClaimRequest) (bool, error) {
	if m.IsAdmin() || (r.RequestedBy != nil && *r.RequestedBy == m.AccountID) {
		return true, nil
	}
	if r.TeamID == nil {
		return false, nil
	}
	teams, err := q.ListAccountTeamIDs(ctx, dbq.ListAccountTeamIDsParams{OrganizationID: m.OrgID, AccountID: m.AccountID})
	if err != nil {
		return false, fmt.Errorf("list your Teams: %w", err)
	}
	return slices.Contains(teams, *r.TeamID), nil
}

// Released is what releasing an app registration deleted.
type Released struct {
	// Bindings are the Rotation bindings it deleted.
	Bindings []ReleasedBinding
	// ExemptionsEnded is how many exemptions it ended: the app
	// registration's own and its client secrets'.
	ExemptionsEnded int
}

// Release ends a Team's claim on an app registration, deletes its
// Rotation bindings and ends its exemptions. Nothing changes in Entra or
// Key Vault, and its Notes stay. The acting Account must be a Team owner of the claiming Team or an
// Organization admin.
func (s *Service) Release(ctx context.Context, m tenancy.Membership, appRegistrationID uuid.UUID) (Released, error) {
	app, err := s.appRegistration(ctx, s.q, m, appRegistrationID)
	if err != nil {
		return Released{}, err
	}
	if app.TeamID == nil {
		return Released{}, ErrNotClaimed
	}
	teamID := *app.TeamID
	var out Released
	err = s.inTx(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		access, err := tenancy.LockTeam(ctx, q, m, teamID)
		if errors.Is(err, tenancy.ErrTeamNotFound) {
			// Deleted meanwhile, releasing its claims.
			return ErrNotClaimed
		}
		if err != nil {
			return err
		}
		if !access.CanManage() {
			return tenancy.ErrForbidden
		}
		claim, err := q.GetClaimForUpdate(ctx, dbq.GetClaimForUpdateParams{OrganizationID: m.OrgID, AppRegistrationID: appRegistrationID})
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && claim.TeamID != teamID) {
			// Released, and maybe claimed again, meanwhile.
			return ErrNotClaimed
		}
		if err != nil {
			return fmt.Errorf("read the claim: %w", err)
		}
		out, err = s.release(ctx, tx, q, m, app, claim.TeamID, claim.TeamName, access.ManagerActor(), "", nil)
		return err
	})
	if err != nil {
		return Released{}, err
	}
	s.log.InfoContext(ctx, "released an app registration", "organization_id", m.OrgID, "app_registration_id", appRegistrationID,
		"team_id", teamID, "bindings_deleted", len(out.Bindings), "exemptions_ended", out.ExemptionsEnded)
	return out, nil
}

// release deletes the claim on app and its Rotation bindings, ends its
// exemptions, cancels its pending Transfer request, and audits it, under
// the caller's locks, in tx. why, if set, says what released it;
// bulkActionID, if set, the bulk action whose row did.
func (s *Service) release(ctx context.Context, tx pgx.Tx, q *dbq.Queries, m tenancy.Membership, app dbq.AppRegistrationView,
	teamID uuid.UUID, teamName string, actor audit.Actor, why string, bulkActionID *uuid.UUID,
) (Released, error) {
	orgID := m.OrgID
	transfers, err := q.ListPendingTransferRequestsOfAppForUpdate(ctx, dbq.ListPendingTransferRequestsOfAppForUpdateParams{
		OrganizationID: orgID, AppRegistrationID: app.ID,
	})
	if err != nil {
		return Released{}, fmt.Errorf("list the app registration's pending Transfer request: %w", err)
	}
	reason := "The app registration was released."
	if why != "" {
		reason = why
	}
	if err := s.cancelTransfers(ctx, tx, q, m, transfers, reason, actor, bulkActionID); err != nil {
		return Released{}, err
	}
	bindings, err := releaseBindings(ctx, q, orgID, app.ID)
	if err != nil {
		return Released{}, err
	}
	// Before the claim, whose foreign key would end them unrecorded.
	ended, err := exemptions.EndAll(ctx, q, orgID, app.ID)
	if err != nil {
		return Released{}, err
	}
	if _, err := q.DeleteClaim(ctx, dbq.DeleteClaimParams{OrganizationID: orgID, AppRegistrationID: app.ID}); err != nil {
		return Released{}, fmt.Errorf("release the app registration: %w", err)
	}
	d := appDetails(app)
	d["teamId"], d["team"] = teamID.String(), teamName
	d["bindingsDeleted"] = bindings
	d["exemptionsEnded"] = ended
	if why != "" {
		d["reason"] = why
	}
	if bulkActionID != nil {
		d["bulkActionId"] = bulkActionID.String()
	}
	if err := audit.Record(ctx, q, audit.Entry{
		Organization: &orgID, Actor: actor, Action: audit.AppRegistrationReleased,
		TargetType: audit.TargetAppRegistration, TargetID: app.ID.String(),
		Related: audit.ForAppRegistration(app.ID, app.EntraTenantID, &teamID), Details: d,
	}); err != nil {
		return Released{}, err
	}
	return Released{Bindings: bindings, ExemptionsEnded: len(ended)}, nil
}

// ReleaseTeam implements tenancy.TeamReleaser: inside DeleteTeam's
// transaction, under its lock, it cancels the pending Transfer requests
// from the Team and to it, releases every app registration the Team
// claims and cancels its pending claim requests, auditing each, with
// bulkActionId for a bulk Delete's row.
func (s *Service) ReleaseTeam(ctx context.Context, tx pgx.Tx, q *dbq.Queries, m tenancy.Membership, actor audit.Actor,
	teamID uuid.UUID, bulkActionID *uuid.UUID,
) error {
	orgID := m.OrgID
	transfers, err := q.ListPendingTransferRequestsOfTeamForUpdate(ctx, dbq.ListPendingTransferRequestsOfTeamForUpdateParams{
		OrganizationID: orgID, TeamID: teamID,
	})
	if err != nil {
		return fmt.Errorf("list the Team's pending Transfer requests: %w", err)
	}
	for _, r := range transfers {
		team := r.ToTeamName
		if r.FromTeamID != nil && *r.FromTeamID == teamID {
			team = r.FromTeamName
		}
		why := fmt.Sprintf("The %s Team was deleted.", team)
		if err := s.cancelTransfers(ctx, tx, q, m, []dbq.TransferRequest{r}, why, actor, bulkActionID); err != nil {
			return err
		}
	}
	claims, err := q.ListTeamClaimsForUpdate(ctx, dbq.ListTeamClaimsForUpdateParams{OrganizationID: orgID, TeamID: teamID})
	if err != nil {
		return fmt.Errorf("list the Team's claims: %w", err)
	}
	team, err := q.GetTeam(ctx, dbq.GetTeamParams{OrganizationID: orgID, TeamID: teamID})
	if err != nil {
		return fmt.Errorf("read Team: %w", err)
	}
	for _, id := range claims {
		app, err := q.GetAppRegistration(ctx, dbq.GetAppRegistrationParams{OrganizationID: orgID, ID: id})
		if err != nil {
			return fmt.Errorf("read app registration: %w", err)
		}
		if _, err := s.release(ctx, tx, q, m, app, teamID, team.Name, actor, "The Team was deleted.", bulkActionID); err != nil {
			return err
		}
	}
	pending, err := q.ListPendingClaimRequestsOfTeamForUpdate(ctx, dbq.ListPendingClaimRequestsOfTeamForUpdateParams{OrganizationID: orgID, TeamID: &teamID})
	if err != nil {
		return fmt.Errorf("list the Team's pending claim requests: %w", err)
	}
	for _, r := range pending {
		reason := "The Team was deleted."
		decided, err := q.DecideClaimRequest(ctx, dbq.DecideClaimRequestParams{
			OrganizationID: orgID, ID: r.ID, Status: StatusCancelled, DecidedBy: actor.AccountID, Reason: &reason, Automatic: true,
		})
		if err != nil {
			return fmt.Errorf("cancel the Team's claim request: %w", err)
		}
		d := map[string]any{
			"appRegistrationId": r.AppRegistrationID.String(), "appRegistration": r.AppRegistrationName,
			"teamId": teamID.String(), "team": decided.TeamName, "automatic": true, "reason": reason,
		}
		if bulkActionID != nil {
			d["bulkActionId"] = bulkActionID.String()
		}
		if err := audit.Record(ctx, q, audit.Entry{
			Organization: &orgID, Actor: actor, Action: audit.ClaimRequestCancelled,
			TargetType: audit.TargetClaimRequest, TargetID: r.ID.String(),
			Related: audit.ForAppRegistration(r.AppRegistrationID, r.EntraTenantID, &teamID), Details: d,
		}); err != nil {
			return err
		}
	}
	return nil
}

// Request is a claim request, as people see it.
type Request = dbq.ListClaimRequestsRow

// MaxRequests is the most claim requests one list returns.
const MaxRequests = 500

// ListOptions choose which claim requests to list.
type ListOptions struct {
	// Pending lists pending requests, oldest first; otherwise decided and
	// cancelled ones, newest first.
	Pending bool
	// AppRegistrationID, if set, lists only those for it.
	AppRegistrationID *uuid.UUID
	Limit             int
}

// List lists the Organization's claim requests. Organization admins see
// every one; other members those of the Teams they're on, and their own.
func (s *Service) List(ctx context.Context, m tenancy.Membership, o ListOptions) ([]Request, error) {
	if o.Limit < 1 || o.Limit > MaxRequests {
		return nil, fmt.Errorf("limit %d is outside 1 to %d", o.Limit, MaxRequests)
	}
	return s.list(ctx, m, dbq.ListClaimRequestsParams{Pending: o.Pending, AppRegistrationID: o.AppRegistrationID, MaxRows: int32(o.Limit)})
}

func (s *Service) list(ctx context.Context, m tenancy.Membership, p dbq.ListClaimRequestsParams) ([]Request, error) {
	p.OrganizationID, p.AccountID, p.AllTeams = m.OrgID, m.AccountID, m.IsAdmin()
	p.TeamIds = []uuid.UUID{}
	if !m.IsAdmin() {
		teams, err := s.q.ListAccountTeamIDs(ctx, dbq.ListAccountTeamIDsParams{OrganizationID: m.OrgID, AccountID: m.AccountID})
		if err != nil {
			return nil, fmt.Errorf("list your Teams: %w", err)
		}
		p.TeamIds = teams
	}
	rows, err := s.q.ListClaimRequests(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("list claim requests: %w", err)
	}
	return rows, nil
}

func (s *Service) getRequest(ctx context.Context, m tenancy.Membership, id uuid.UUID, pending bool) (Request, error) {
	rows, err := s.list(ctx, m, dbq.ListClaimRequestsParams{Pending: pending, ID: &id, MaxRows: 1})
	if err != nil {
		return Request{}, err
	}
	if len(rows) == 0 {
		return Request{}, ErrRequestNotFound
	}
	return rows[0], nil
}

func (s *Service) appRegistrationURL(m tenancy.Membership, id uuid.UUID) string {
	return s.baseURL + "/o/" + m.Slug + "/app-registrations/" + id.String()
}

// requestsURL is the Organization's Requests page.
func (s *Service) requestsURL(m tenancy.Membership) string {
	return s.baseURL + "/o/" + m.Slug + "/requests"
}

// appDetails is an app registration in an audit entry's details.
func appDetails(app dbq.AppRegistrationView) map[string]any {
	return map[string]any{
		"appRegistrationId": app.ID.String(),
		"appRegistration":   app.DisplayName,
		"appId":             app.AppID.String(),
		"entraTenantId":     app.EntraTenantID.String(),
	}
}

// requestDetails is a claim request in an audit entry's details. The
// justification is the requester's own words to the Organization admins,
// so it's recorded.
func requestDetails(app dbq.AppRegistrationView, r dbq.ClaimRequest) map[string]any {
	d := appDetails(app)
	d["team"] = r.TeamName
	if r.TeamID != nil {
		d["teamId"] = r.TeamID.String()
	}
	d["justification"] = r.Justification
	return d
}

func displayName(ctx context.Context, q *dbq.Queries, accountID uuid.UUID) (string, error) {
	name, err := q.GetEditorName(ctx, accountID)
	if err != nil {
		return "", fmt.Errorf("read your name: %w", err)
	}
	return name, nil
}

// cleanText trims a justification or reason and checks it.
func cleanText(s string, invalid error) (string, error) {
	s = strings.TrimSpace(s)
	switch {
	case !utf8.ValidString(s), strings.ContainsRune(s, 0):
		return "", fmt.Errorf("%w: it isn't valid UTF-8 text", invalid)
	case utf8.RuneCountInString(s) > MaxTextLength:
		return "", fmt.Errorf("%w: it's longer than %d characters", invalid, MaxTextLength)
	}
	return s, nil
}

func (s *Service) inTx(ctx context.Context, fn func(tx pgx.Tx, q *dbq.Queries) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if err := fn(tx, s.q.WithTx(tx)); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

func isUniqueViolation(err error, constraint string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == constraint
}
