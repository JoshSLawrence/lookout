package tenancy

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

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// Membership requests (GLOSSARY.md). An Organization member who isn't on a
// Team asks to join it, with an optional message. The Team's Team owners
// are emailed, and one of them, or an Organization admin, approves or
// denies it; approving adds the requester as a Team member, never a Team
// owner, in the same transaction, and the requester is emailed the
// outcome. The requester may cancel it while it's pending.
//
// Lookout decides a pending request itself (automatic): adding the
// requester to the Team any other way approves it, and deleting the Team
// or removing the requester from the Organization cancels it. So a pending
// request's requester is always an Organization member who isn't on the
// Team.
//
// Like every Team change here, each one locks the Organization and reads
// the acting Account's roles again inside its transaction, and is audited
// in it, with its emails recorded there too.

// Requests, claim requests and Membership requests alike, send email, so
// each Account may submit at most RequestsPerWindow of them, of both kinds
// together, in an Organization per RequestWindow (CheckRequestBudget).
const (
	RequestsPerWindow = 10
	RequestWindow     = time.Hour
)

// MaxRequestTextLength is the longest a Membership request's message or a
// decision's reason may be, in characters.
const MaxRequestTextLength = 2000

// MaxMembershipRequests is the most Membership requests one list returns.
const MaxMembershipRequests = 500

// Membership request statuses, as for claim requests.
const (
	RequestPending   = "pending"
	RequestApproved  = "approved"
	RequestDenied    = "denied"
	RequestCancelled = "cancelled"
)

// Membership request errors. ErrAlreadyTeamMember means the requester is on
// the Team already, and ErrTeamNotFound that there's no such Team.
var (
	// ErrMembershipRequestPending means the Account already has a pending
	// request to join the Team.
	ErrMembershipRequestPending = errors.New("you already asked to join this Team")
	// ErrAdminCanJoinDirectly means an Organization admin asked to join a
	// Team. They can add themselves instead, and mustn't decide their own
	// request.
	ErrAdminCanJoinDirectly = errors.New("organization admins can add themselves to a Team directly")
	// ErrMembershipRequestNotFound means the Organization has no such
	// Membership request, or the Account can't see it.
	ErrMembershipRequestNotFound = errors.New("membership request not found")
	// ErrOwnMembershipRequest means the requester tried to approve or deny
	// their own request.
	ErrOwnMembershipRequest = errors.New("you can't decide your own Membership request")
	// ErrMembershipRequestDecided means the request isn't pending any more.
	ErrMembershipRequestDecided = errors.New("the Membership request was already decided or cancelled")
	// ErrNotRequester means someone other than the requester tried to
	// cancel the request.
	ErrNotRequester = errors.New("only the requester can cancel it")
	// ErrInvalidRequestMessage and ErrInvalidRequestReason mean the text is
	// too long, or isn't valid text.
	ErrInvalidRequestMessage = errors.New("invalid message")
	ErrInvalidRequestReason  = errors.New("invalid reason")
)

// RequestRateLimitedError means the Account has submitted RequestsPerWindow
// Requests in the Organization in the last RequestWindow. It may submit
// again after RetryAfter.
type RequestRateLimitedError struct {
	RetryAfter time.Duration
}

func (e *RequestRateLimitedError) Error() string {
	return fmt.Sprintf("more than %d Requests in %s", RequestsPerWindow, RequestWindow)
}

// CheckRequestBudget fails with *RequestRateLimitedError if the acting
// Account has submitted RequestsPerWindow Requests, claim requests and
// Membership requests together, in the Organization in the last
// RequestWindow. The caller holds the Organization's lock, so the count
// holds until it inserts its own.
func CheckRequestBudget(ctx context.Context, q *dbq.Queries, m Membership) error {
	recent, err := q.GetRecentRequestsBy(ctx, dbq.GetRecentRequestsByParams{
		OrganizationID: m.OrgID, RequestedBy: m.AccountID, WindowSecs: int32(RequestWindow / time.Second),
	})
	if err != nil {
		return fmt.Errorf("count your recent requests: %w", err)
	}
	if recent.Submitted >= RequestsPerWindow {
		return &RequestRateLimitedError{RetryAfter: time.Duration(recent.RetryAfterSeconds) * time.Second}
	}
	return nil
}

// MembershipRequestSubmittedEmail is what the email to the Team's Team
// owners about a new Membership request says.
type MembershipRequestSubmittedEmail struct {
	OrganizationID   uuid.UUID
	OrganizationSlug string
	OrganizationName string
	TeamID           uuid.UUID
	TeamName         string
	RequestedBy      string
	// Message is the requester's message, or "".
	Message string
}

// MembershipRequestDecidedEmail is what the email telling the requester
// how their Membership request was decided says.
type MembershipRequestDecidedEmail struct {
	OrganizationID   uuid.UUID
	OrganizationSlug string
	OrganizationName string
	TeamID           uuid.UUID
	TeamName         string
	// To is the requester's address.
	To       string
	Approved bool
	// Automatic is whether Lookout approved it, because someone added the
	// requester to the Team directly.
	Automatic bool
	DecidedBy string
	Reason    string
	// BulkActionID is the bulk action whose row decided it, if one did: its
	// email is held, and sent with the bulk action's others once it ends.
	BulkActionID *uuid.UUID
}

// MembershipRequestMailer emails people about Membership requests. Each
// method runs inside tx, the transaction that submits or decides the
// request, and records the email there, to be sent once it commits
// (package notify).
type MembershipRequestMailer interface {
	MembershipRequestSubmitted(ctx context.Context, tx pgx.Tx, email MembershipRequestSubmittedEmail) error
	MembershipRequestDecided(ctx context.Context, tx pgx.Tx, email MembershipRequestDecidedEmail) error
}

// NoMembershipRequestMail is a MembershipRequestMailer that sends nothing,
// and logs that it didn't.
type NoMembershipRequestMail struct{ Log *slog.Logger }

// MembershipRequestSubmitted implements MembershipRequestMailer.
func (n NoMembershipRequestMail) MembershipRequestSubmitted(ctx context.Context, _ pgx.Tx, e MembershipRequestSubmittedEmail) error {
	n.Log.InfoContext(ctx, "not emailing the Membership request: no MembershipRequestMailer is configured; the Team's owners see it on the Requests page",
		"organization_id", e.OrganizationID, "team_id", e.TeamID)
	return nil
}

// MembershipRequestDecided implements MembershipRequestMailer.
func (n NoMembershipRequestMail) MembershipRequestDecided(ctx context.Context, _ pgx.Tx, e MembershipRequestDecidedEmail) error {
	n.Log.InfoContext(ctx, "not emailing the Membership request's outcome: no MembershipRequestMailer is configured",
		"organization_id", e.OrganizationID, "team_id", e.TeamID)
	return nil
}

// WithMembershipRequestMailer makes the Service email people about
// Membership requests through mailer. Without one, it emails nobody.
func WithMembershipRequestMailer(mailer MembershipRequestMailer) Option {
	return func(s *Service) { s.requestMailer = mailer }
}

// MembershipRequest is a Membership request, as the Account that asked
// sees it.
type MembershipRequest struct {
	dbq.ListMembershipRequestsRow
	// CanDecide is whether the Account may approve or deny it now: it's
	// pending, and the Account is a Team owner of its Team or an
	// Organization admin.
	CanDecide bool
	// CanCancel is whether the Account may cancel it now: it's pending,
	// and the Account asked.
	CanCancel bool
}

// RequestMembership asks for the acting Account to join a Team as a Team
// member, with an optional message for its Team owners, who are emailed
// unless the Account asked to join it within RequestWindow already. Any
// Organization member who isn't on the Team can, except Organization
// admins, who add themselves directly (ErrAdminCanJoinDirectly), so nobody
// decides their own request. The Account may have one
// pending request per Team (ErrMembershipRequestPending), and its Requests
// share a budget (*RequestRateLimitedError).
func (s *Service) RequestMembership(ctx context.Context, m Membership, teamID uuid.UUID, message string) (MembershipRequest, error) {
	message, err := cleanRequestText(message, ErrInvalidRequestMessage)
	if err != nil {
		return MembershipRequest{}, err
	}
	var id uuid.UUID
	err = s.inTxWith(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		a, err := lockTeam(ctx, q, m, teamID)
		if err != nil {
			return err
		}
		if a.teamRole != "" {
			return ErrAlreadyTeamMember
		}
		if a.orgRole == RoleAdmin {
			return ErrAdminCanJoinDirectly
		}
		if err := CheckRequestBudget(ctx, q, m); err != nil {
			return err
		}
		// Asking again within the window, such as after cancelling, has
		// emailed the Team's owners already.
		resubmitted, err := q.MemberRequestedTeamRecently(ctx, dbq.MemberRequestedTeamRecentlyParams{
			OrganizationID: m.OrgID, RequestedBy: &m.AccountID, TeamID: &teamID, WindowSecs: int32(RequestWindow / time.Second),
		})
		if err != nil {
			return fmt.Errorf("check your recent requests to join the Team: %w", err)
		}
		r, err := q.InsertMembershipRequest(ctx, dbq.InsertMembershipRequestParams{
			OrganizationID: m.OrgID, TeamID: &teamID, TeamName: a.team.Name, RequestedBy: &m.AccountID, Message: optionalText(message),
		})
		if isUniqueViolation(err, "membership_requests_pending_key") {
			return ErrMembershipRequestPending
		}
		if err != nil {
			return fmt.Errorf("submit the Membership request: %w", err)
		}
		id = r.ID
		requester, err := displayName(ctx, q, m.AccountID)
		if err != nil {
			return err
		}
		details := requestDetails(r, requester)
		details["emailed"] = !resubmitted
		if err := recordRequest(ctx, q, m.OrgID, m.MemberActor(a.orgRole), audit.MembershipRequestSubmitted, r, details); err != nil {
			return err
		}
		if resubmitted {
			return nil
		}
		return s.requestMailer.MembershipRequestSubmitted(ctx, tx, MembershipRequestSubmittedEmail{
			OrganizationID: m.OrgID, OrganizationSlug: m.Slug, OrganizationName: m.Name,
			TeamID: teamID, TeamName: a.team.Name, RequestedBy: requester, Message: message,
		})
	})
	if err != nil {
		return MembershipRequest{}, err
	}
	return s.getMembershipRequest(ctx, m, id, true)
}

// ApproveMembershipRequest approves a pending Membership request: the
// requester joins its Team as a Team member, and is emailed. Team owners of
// the Team and Organization admins can. reason is optional.
func (s *Service) ApproveMembershipRequest(ctx context.Context, m Membership, id uuid.UUID, reason string) (MembershipRequest, error) {
	return s.decideMembershipRequest(ctx, m, id, reason, RequestApproved)
}

// DenyMembershipRequest denies a pending Membership request and emails the
// requester. Team owners of the Team and Organization admins can. reason is
// optional.
func (s *Service) DenyMembershipRequest(ctx context.Context, m Membership, id uuid.UUID, reason string) (MembershipRequest, error) {
	return s.decideMembershipRequest(ctx, m, id, reason, RequestDenied)
}

func (s *Service) decideMembershipRequest(ctx context.Context, m Membership, id uuid.UUID, reason, status string) (MembershipRequest, error) {
	reason, err := cleanRequestText(reason, ErrInvalidRequestReason)
	if err != nil {
		return MembershipRequest{}, err
	}
	err = s.inTxWith(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		return s.decideMembershipRequestIn(ctx, tx, q, m, id, reason, status, nil)
	})
	if err != nil {
		return MembershipRequest{}, err
	}
	return s.getMembershipRequest(ctx, m, id, false)
}

// decideMembershipRequestIn approves or denies a pending Membership request
// in q's transaction, as one decision does, with reason, cleaned: for a bulk
// action's row, bulkActionID, whose status it checks after the
// Organization's lock and before anything changes (ErrBulkActionStopped),
// and on whose row it records that it decided, in the same transaction. Its
// audit entries then name the bulk action, and its email is held, to go
// with the bulk action's others once it ends.
func (s *Service) decideMembershipRequestIn(ctx context.Context, tx pgx.Tx, q *dbq.Queries, m Membership, id uuid.UUID,
	reason, status string, bulkActionID *uuid.UUID,
) error {
	if bulkActionID != nil {
		BeforeBulkDecide(ctx)
	}
	role, err := lockAsMember(ctx, q, m)
	if err != nil {
		return err
	}
	if bulkActionID != nil {
		if err := CheckBulkActionRunning(ctx, q, *bulkActionID); err != nil {
			return err
		}
	}
	r, err := q.GetMembershipRequestForUpdate(ctx, dbq.GetMembershipRequestForUpdateParams{OrganizationID: m.OrgID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrMembershipRequestNotFound
	}
	if err != nil {
		return fmt.Errorf("read the Membership request: %w", err)
	}
	a, err := requestAccess(ctx, q, m, role, r)
	if err != nil {
		return err
	}
	// The requester sees their request but never decides it, even as an
	// Organization admin since asking. Anyone else who may not decide
	// it can't see it.
	if r.RequestedBy != nil && *r.RequestedBy == m.AccountID {
		return ErrOwnMembershipRequest
	}
	if !a.canManage() {
		return ErrMembershipRequestNotFound
	}
	if r.Status != RequestPending || r.TeamID == nil || r.RequestedBy == nil {
		return decidedMembershipRequest(ctx, q, r)
	}
	actor := a.managerActor()
	if status == RequestApproved {
		requester, err := q.GetMember(ctx, dbq.GetMemberParams{OrganizationID: m.OrgID, AccountID: *r.RequestedBy})
		if err != nil {
			return fmt.Errorf("read the requester: %w", err)
		}
		n, err := q.AddTeamMember(ctx, dbq.AddTeamMemberParams{
			TeamID: *r.TeamID, OrganizationID: m.OrgID, AccountID: requester.ID, Role: string(TeamRoleMember),
		})
		if err != nil {
			return fmt.Errorf("add the requester to the Team: %w", err)
		}
		if n == 0 {
			return ErrAlreadyTeamMember
		}
		details := map[string]any{
			"team": a.team.Name, "accountId": requester.ID, "displayName": requester.DisplayName, "role": string(TeamRoleMember),
			"via": "membership_request", "membershipRequestId": r.ID.String(),
		}
		if bulkActionID != nil {
			details["bulkActionId"] = bulkActionID.String()
		}
		if err := recordTeam(ctx, q, m.OrgID, actor, audit.TeamMemberAdded, *r.TeamID, details); err != nil {
			return err
		}
	}
	if err := s.decideRequest(ctx, tx, q, m, r, status, reason, false, actor, bulkActionID); err != nil {
		return err
	}
	if bulkActionID != nil {
		return MarkBulkRequestDecided(ctx, q, *bulkActionID, r.ID)
	}
	return nil
}

// CancelMembershipRequest withdraws a pending Membership request. Only the
// Account that asked can, while it's an Organization member.
func (s *Service) CancelMembershipRequest(ctx context.Context, m Membership, id uuid.UUID) (MembershipRequest, error) {
	err := s.inTxWith(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		return s.cancelMembershipRequestIn(ctx, tx, q, m, id, nil)
	})
	if err != nil {
		return MembershipRequest{}, err
	}
	return s.getMembershipRequest(ctx, m, id, false)
}

// cancelMembershipRequestIn withdraws a pending Membership request in q's
// transaction, as one Cancel does: for a bulk action's row, bulkActionID,
// as decideMembershipRequestIn has it.
func (s *Service) cancelMembershipRequestIn(ctx context.Context, tx pgx.Tx, q *dbq.Queries, m Membership, id uuid.UUID,
	bulkActionID *uuid.UUID,
) error {
	if bulkActionID != nil {
		BeforeBulkDecide(ctx)
	}
	role, err := lockAsMember(ctx, q, m)
	if err != nil {
		return err
	}
	if bulkActionID != nil {
		if err := CheckBulkActionRunning(ctx, q, *bulkActionID); err != nil {
			return err
		}
	}
	r, err := q.GetMembershipRequestForUpdate(ctx, dbq.GetMembershipRequestForUpdateParams{OrganizationID: m.OrgID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrMembershipRequestNotFound
	}
	if err != nil {
		return fmt.Errorf("read the Membership request: %w", err)
	}
	if r.RequestedBy == nil || *r.RequestedBy != m.AccountID {
		// Its Team owners and Organization admins see it, but only the
		// requester cancels it. Anyone else can't see it.
		a, err := requestAccess(ctx, q, m, role, r)
		if err != nil {
			return err
		}
		if a.canManage() {
			return ErrNotRequester
		}
		return ErrMembershipRequestNotFound
	}
	if r.Status != RequestPending {
		return decidedMembershipRequest(ctx, q, r)
	}
	if err := s.decideRequest(ctx, tx, q, m, r, RequestCancelled, "", false, m.MemberActor(role), bulkActionID); err != nil {
		return err
	}
	if bulkActionID != nil {
		return MarkBulkRequestDecided(ctx, q, *bulkActionID, r.ID)
	}
	return nil
}

// requestAccess is what the acting Account, whose Organization role
// lockAsMember read as role, may do to a Membership request's Team, under
// the caller's lock. A request whose Team is gone has none: only
// Organization admins can manage it.
func requestAccess(ctx context.Context, q *dbq.Queries, m Membership, role Role, r dbq.MembershipRequest) (teamAccess, error) {
	a := teamAccess{account: m.AccountID, orgRole: role}
	if r.TeamID == nil {
		return a, nil
	}
	team, err := q.GetTeam(ctx, dbq.GetTeamParams{OrganizationID: m.OrgID, AccountID: m.AccountID, TeamID: *r.TeamID})
	if err != nil {
		return teamAccess{}, fmt.Errorf("read the Membership request's Team: %w", err)
	}
	a.team = team
	if team.MyRole != nil {
		a.teamRole = TeamRole(*team.MyRole)
	}
	return a, nil
}

// decideRequest decides a pending Membership request, under the caller's
// lock, audits it and, unless it's cancelled, emails the requester: for a
// bulk action's row, bulkActionID, whose ID the audit entry gets and which
// holds the email until it ends.
func (s *Service) decideRequest(ctx context.Context, tx pgx.Tx, q *dbq.Queries, m Membership, r dbq.MembershipRequest,
	status, reason string, automatic bool, actor audit.Actor, bulkActionID *uuid.UUID,
) error {
	decided, err := q.DecideMembershipRequest(ctx, dbq.DecideMembershipRequestParams{
		OrganizationID: m.OrgID, ID: r.ID, Status: status, DecidedBy: actor.AccountID, Reason: optionalText(reason), Automatic: automatic,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrMembershipRequestDecided
	}
	if err != nil {
		return fmt.Errorf("decide the Membership request: %w", err)
	}
	requester := ""
	if r.RequestedBy != nil {
		if requester, err = displayName(ctx, q, *r.RequestedBy); err != nil {
			return err
		}
	}
	action := map[string]audit.Action{
		RequestApproved: audit.MembershipRequestApproved, RequestDenied: audit.MembershipRequestDenied, RequestCancelled: audit.MembershipRequestCancelled,
	}[status]
	details := requestDetails(decided, requester)
	details["automatic"] = automatic
	if reason != "" {
		details["reason"] = reason
	}
	if bulkActionID != nil {
		details["bulkActionId"] = bulkActionID.String()
	}
	if err := recordRequest(ctx, q, m.OrgID, actor, action, decided, details); err != nil {
		return err
	}
	if status == RequestCancelled || r.RequestedBy == nil || r.TeamID == nil {
		return nil
	}
	addresses, err := q.GetAccountAddresses(ctx, *r.RequestedBy)
	if err != nil {
		return fmt.Errorf("read the requester's address: %w", err)
	}
	to := ""
	for _, a := range []*string{addresses.Email, addresses.Upn} {
		if a != nil && strings.TrimSpace(*a) != "" {
			to = strings.TrimSpace(*a)
			break
		}
	}
	if to == "" {
		return nil
	}
	decidedBy := "Lookout"
	if actor.AccountID != nil {
		if decidedBy, err = displayName(ctx, q, *actor.AccountID); err != nil {
			return err
		}
	}
	return s.requestMailer.MembershipRequestDecided(ctx, tx, MembershipRequestDecidedEmail{
		OrganizationID: m.OrgID, OrganizationSlug: m.Slug, OrganizationName: m.Name,
		TeamID: *r.TeamID, TeamName: decided.TeamName, To: to,
		Approved: status == RequestApproved, Automatic: automatic, DecidedBy: decidedBy, Reason: reason,
		BulkActionID: bulkActionID,
	})
}

// approveJoined approves, automatically, every pending Membership request
// whose requester someone has just put on its Team directly, under the
// caller's lock: by adding them, or by making them a Team owner in
// another's place. actor is who did. The requesters are emailed, so they
// learn they're in.
func (s *Service) approveJoined(ctx context.Context, tx pgx.Tx, q *dbq.Queries, m Membership, actor audit.Actor) error {
	joined, err := q.ListJoinedPendingMembershipRequestsForUpdate(ctx, m.OrgID)
	if err != nil {
		return fmt.Errorf("list the Membership requests of people now on their Teams: %w", err)
	}
	if len(joined) == 0 {
		return nil
	}
	by := "someone"
	if actor.AccountID != nil {
		if by, err = displayName(ctx, q, *actor.AccountID); err != nil {
			return err
		}
	}
	for _, r := range joined {
		if err := s.decideRequest(ctx, tx, q, m, r, RequestApproved, "Added to the Team by "+by+".", true, actor, nil); err != nil {
			return err
		}
	}
	return nil
}

// cancelTeamRequests cancels, automatically, every pending Membership
// request to join a Team that's being deleted, under DeleteTeam's lock.
func (s *Service) cancelTeamRequests(ctx context.Context, tx pgx.Tx, q *dbq.Queries, m Membership, actor audit.Actor, teamID uuid.UUID,
	bulkActionID *uuid.UUID,
) error {
	pending, err := q.ListPendingMembershipRequestsOfTeamForUpdate(ctx, dbq.ListPendingMembershipRequestsOfTeamForUpdateParams{
		OrganizationID: m.OrgID, TeamID: &teamID,
	})
	if err != nil {
		return fmt.Errorf("list the Team's pending Membership requests: %w", err)
	}
	for _, r := range pending {
		if err := s.decideRequest(ctx, tx, q, m, r, RequestCancelled, "The Team was deleted.", true, actor, bulkActionID); err != nil {
			return err
		}
	}
	return nil
}

// cancelMemberRequests cancels, automatically, every pending Membership
// request of a member being removed from the Organization, under
// RemoveMember's lock: for a bulk action's row, bulkActionID, whose ID each
// audit entry gets.
func (s *Service) cancelMemberRequests(ctx context.Context, tx pgx.Tx, q *dbq.Queries, m Membership, actor audit.Actor, accountID uuid.UUID,
	bulkActionID *uuid.UUID,
) error {
	pending, err := q.ListPendingMembershipRequestsByForUpdate(ctx, dbq.ListPendingMembershipRequestsByForUpdateParams{
		OrganizationID: m.OrgID, RequestedBy: &accountID,
	})
	if err != nil {
		return fmt.Errorf("list the member's pending Membership requests: %w", err)
	}
	for _, r := range pending {
		if err := s.decideRequest(ctx, tx, q, m, r, RequestCancelled, "No longer a member of the Organization.", true, actor, bulkActionID); err != nil {
			return err
		}
	}
	return nil
}

// MembershipRequestListOptions choose which Membership requests to list.
type MembershipRequestListOptions struct {
	// Pending lists pending requests, oldest first; otherwise decided and
	// cancelled ones, newest first.
	Pending bool
	// TeamID, if set, lists only those to join it.
	TeamID *uuid.UUID
	Limit  int
}

// ListMembershipRequests lists the Organization's Membership requests.
// Organization admins see every one; other members those to join the Teams
// they're a Team owner of, and their own.
func (s *Service) ListMembershipRequests(ctx context.Context, m Membership, o MembershipRequestListOptions) ([]MembershipRequest, error) {
	if o.Limit < 1 || o.Limit > MaxMembershipRequests {
		return nil, fmt.Errorf("limit %d is outside 1 to %d", o.Limit, MaxMembershipRequests)
	}
	return s.listMembershipRequests(ctx, m, dbq.ListMembershipRequestsParams{Pending: o.Pending, TeamID: o.TeamID, MaxRows: int32(o.Limit)})
}

func (s *Service) listMembershipRequests(ctx context.Context, m Membership, p dbq.ListMembershipRequestsParams) ([]MembershipRequest, error) {
	p.OrganizationID, p.AccountID, p.AllTeams = m.OrgID, m.AccountID, m.IsAdmin()
	owned, err := s.q.ListOwnedTeamIDs(ctx, dbq.ListOwnedTeamIDsParams{OrganizationID: m.OrgID, AccountID: m.AccountID})
	if err != nil {
		return nil, fmt.Errorf("list the Teams you own: %w", err)
	}
	p.TeamIds = owned
	if p.TeamIds == nil {
		p.TeamIds = []uuid.UUID{}
	}
	rows, err := s.q.ListMembershipRequests(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("list Membership requests: %w", err)
	}
	out := make([]MembershipRequest, len(rows))
	for i, r := range rows {
		pending := r.Status == RequestPending
		out[i] = MembershipRequest{
			ListMembershipRequestsRow: r,
			CanDecide:                 pending && (m.IsAdmin() || (r.TeamID != nil && slices.Contains(owned, *r.TeamID))),
			CanCancel:                 pending && r.RequestedBy != nil && *r.RequestedBy == m.AccountID,
		}
	}
	return out, nil
}

func (s *Service) getMembershipRequest(ctx context.Context, m Membership, id uuid.UUID, pending bool) (MembershipRequest, error) {
	rows, err := s.listMembershipRequests(ctx, m, dbq.ListMembershipRequestsParams{Pending: pending, ID: &id, MaxRows: 1})
	if err != nil {
		return MembershipRequest{}, err
	}
	if len(rows) == 0 {
		// Decided, and so no longer the caller's to see, meanwhile: an
		// approver who is no longer a Team owner, say.
		return MembershipRequest{}, ErrMembershipRequestNotFound
	}
	return rows[0], nil
}

// PendingMembershipRequest is the asking Account's own pending request to
// join a Team.
type PendingMembershipRequest struct {
	ID        uuid.UUID
	CreatedAt time.Time
}

// addMyRequests sets each Team's MyMembershipRequest, read through q.
func addMyRequests(ctx context.Context, q *dbq.Queries, m Membership, teams []Team) error {
	rows, err := q.ListMyPendingMembershipRequests(ctx, dbq.ListMyPendingMembershipRequestsParams{OrganizationID: m.OrgID, RequestedBy: &m.AccountID})
	if err != nil {
		return fmt.Errorf("list your pending Membership requests: %w", err)
	}
	mine := make(map[uuid.UUID]PendingMembershipRequest, len(rows))
	for _, r := range rows {
		if r.TeamID != nil {
			mine[*r.TeamID] = PendingMembershipRequest{ID: r.ID, CreatedAt: r.CreatedAt}
		}
	}
	for i := range teams {
		if r, ok := mine[teams[i].ID]; ok {
			teams[i].MyMembershipRequest = &r
		}
	}
	return nil
}

// recordRequest audits a change to a Membership request, which targets the
// request and relates to its Team.
func recordRequest(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, actor audit.Actor, action audit.Action,
	r dbq.MembershipRequest, details map[string]any,
) error {
	var related audit.Related
	if r.TeamID != nil {
		related = audit.ForTeam(*r.TeamID)
	}
	return audit.Record(ctx, q, audit.Entry{
		Organization: &orgID, Actor: actor, Action: action,
		TargetType: audit.TargetMembershipRequest, TargetID: r.ID.String(),
		Related: related, Details: details,
	})
}

// requestDetails is a Membership request in an audit entry's details. The
// message is the requester's own words to the Team's owners, so it's
// recorded.
func requestDetails(r dbq.MembershipRequest, requester string) map[string]any {
	d := map[string]any{"team": r.TeamName}
	if r.TeamID != nil {
		d["teamId"] = r.TeamID.String()
	}
	if r.RequestedBy != nil {
		d["accountId"] = r.RequestedBy.String()
		d["displayName"] = requester
	}
	if r.Message != nil {
		d["message"] = *r.Message
	}
	return d
}

func displayName(ctx context.Context, q *dbq.Queries, accountID uuid.UUID) (string, error) {
	name, err := q.GetEditorName(ctx, accountID)
	if err != nil {
		return "", fmt.Errorf("read a name: %w", err)
	}
	return name, nil
}

// cleanRequestText trims a message or reason and checks it. "" is fine:
// both are optional.
func cleanRequestText(s string, invalid error) (string, error) {
	s = strings.TrimSpace(s)
	switch {
	case !utf8.ValidString(s), strings.ContainsRune(s, 0):
		return "", fmt.Errorf("%w: it isn't valid UTF-8 text", invalid)
	case utf8.RuneCountInString(s) > MaxRequestTextLength:
		return "", fmt.Errorf("%w: it's longer than %d characters", invalid, MaxRequestTextLength)
	}
	return s, nil
}

func optionalText(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
