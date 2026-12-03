package claims

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Transfer requests (#408, docs/design/proposals/transfer-app-registration.md
// §2.4). A Team owner of the Team that claims an app registration who
// can't manage the Team they're giving it to sends one (Transfer), and
// nothing changes until a Team owner of the receiving Team, or an
// Organization admin, accepts it: then it transfers exactly as a transfer
// at once does, with the preview worked out again as of then. They may
// decline it instead, and its sender, a Team owner of the giving Team or
// an Organization admin may cancel it. It doesn't expire. Lookout cancels
// it when the app registration is released, either Team is deleted, or
// the app registration is dropped from Lookout (package entra).
//
// It's accepted or declined, as an Invitation is: it's an offer, not
// something asked of an authority. An app registration has at most one
// pending, and while it's pending the app registration can't be
// transferred another way (*TransferPendingError).
//
// Every change locks the Organization first, then, accepting, the app
// registration and its claim, then the request, as a transfer, a release
// and deleting a Team do: so each waits for the other, and Lookout's drop
// of an app registration, which locks it before the request its cascade
// deletes, never deadlocks with one.

// Transfer request statuses. Cancelled is StatusCancelled, as a claim
// request's.
const (
	StatusAccepted = "accepted"
	StatusDeclined = "declined"
)

var (
	// ErrTransferRequestNotFound means the Organization has no such
	// Transfer request, or the Account can't see it.
	ErrTransferRequestNotFound = errors.New("transfer request not found")
	// ErrTransferRequestDecided means the Transfer request isn't pending
	// any more.
	ErrTransferRequestDecided = errors.New("the transfer request was already accepted, declined or cancelled")
)

// submitTransfer sends, in tx under the Organization's lock, the Transfer
// request that p, as its sender sees it, previews, from the Team from,
// which the acting Account manages: it checks the sender's Request budget,
// inserts it, audits it and emails the receiving Team's Team owners.
func (s *Service) submitTransfer(ctx context.Context, tx pgx.Tx, q *dbq.Queries, m tenancy.Membership, from tenancy.TeamAccess,
	app dbq.AppRegistrationView, p TransferPreview, note string,
) (uuid.UUID, error) {
	if err := tenancy.CheckRequestBudget(ctx, q, m); err != nil {
		return uuid.Nil, err
	}
	var n *string
	if note != "" {
		n = &note
	}
	r, err := q.InsertTransferRequest(ctx, dbq.InsertTransferRequestParams{
		OrganizationID: m.OrgID, AppRegistrationID: app.ID, FromTeamID: &p.FromTeam.ID, FromTeamName: p.FromTeam.Name,
		ToTeamID: &p.ToTeam.ID, ToTeamName: p.ToTeam.Name, RequestedBy: &m.AccountID, Note: n,
	})
	if isUniqueViolation(err, "transfer_requests_pending_key") {
		// The Organization's lock makes this a bug, but say what it means.
		return uuid.Nil, &TransferPendingError{Team: p.ToTeam.Name}
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("send the transfer request: %w", err)
	}
	d := transferRequestDetails(app, r)
	d["bindings"], d["exemptions"] = len(p.Bindings), p.Exemptions
	if note != "" {
		d["note"] = note
	}
	if err := s.auditTransferRequest(ctx, q, audit.TransferRequestSubmitted, from.ManagerActor(), app, r, d, nil); err != nil {
		return uuid.Nil, err
	}
	sender, err := displayName(ctx, q, m.AccountID)
	if err != nil {
		return uuid.Nil, err
	}
	_, err = s.recorder.Record(ctx, tx, m.OrgID, notify.Event{
		Kind: notify.KindTransferRequestSubmitted, TeamOwnersOf: &p.ToTeam.ID,
		Data: notify.TransferRequestSubmittedData{
			OrganizationName: m.Name, AppRegistrationName: app.DisplayName, FromTeam: p.FromTeam.Name, ToTeam: p.ToTeam.Name,
			RequestedBy: sender, Bindings: len(p.Bindings), Exemptions: p.Exemptions, Note: note, RequestsURL: s.requestsURL(m),
		},
	})
	return r.ID, err
}

// PreviewTransferRequest works out what accepting a pending Transfer
// request would do, as of now, with every setting that changes under the
// receiving Team's defaults: what PreviewTransfer shows someone who can
// manage both Teams, which Accept confirms with its fingerprint. Only
// someone who may accept it can ask: a Team owner of the receiving Team or
// an Organization admin. Anyone else who sees it is refused with
// tenancy.ErrForbidden; anyone who doesn't, ErrTransferRequestNotFound.
func (s *Service) PreviewTransferRequest(ctx context.Context, m tenancy.Membership, requestID uuid.UUID) (TransferPreview, error) {
	var out TransferPreview
	err := s.inTx(ctx, func(_ pgx.Tx, q *dbq.Queries) error {
		r, err := s.visibleTransferRequest(ctx, q, m, requestID, false)
		if err != nil {
			return err
		}
		if r.Status != StatusPending {
			return decidedTransferRequest(ctx, q, r)
		}
		to, err := s.teamOf(ctx, q, m, *r.ToTeamID)
		if err != nil {
			return err
		}
		if !canManage(m, to) {
			return tenancy.ErrForbidden
		}
		app, err := s.appRegistration(ctx, q, m, r.AppRegistrationID)
		if err != nil {
			return err
		}
		if err := transferable(app, to.ID); err != nil {
			return err
		}
		if *app.TeamID != *r.FromTeamID {
			return ErrNotClaimed
		}
		out, err = previewTransfer(ctx, q, m.OrgID, app, TeamRef{*r.FromTeamID, r.FromTeamName}, TeamRef{to.ID, to.Name})
		out.Immediate = true
		return err
	})
	return out, err
}

// AcceptTransfer accepts a pending Transfer request: the app registration
// is transferred to the receiving Team exactly as a transfer at once
// would, with the preview worked out again under the Organization's lock
// and compared with fingerprint, the one PreviewTransferRequest gave the
// person (ErrTransferChanged), and refused if a binding blocks it
// (*TransferBlockedError). A Team owner of the receiving Team or an
// Organization admin may; anyone else who sees it is refused with
// tenancy.ErrForbidden.
func (s *Service) AcceptTransfer(ctx context.Context, m tenancy.Membership, requestID uuid.UUID, fingerprint string) (Transferred, error) {
	var out Transferred
	err := s.inTx(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		if _, err := tenancy.LockAsMember(ctx, q, m); err != nil {
			return err
		}
		r, err := s.visibleTransferRequest(ctx, q, m, requestID, false)
		if err != nil {
			return err
		}
		if r.Status != StatusPending {
			return decidedTransferRequest(ctx, q, r)
		}
		// A pending request names both its Teams: deleting either cancels
		// it first, under the same lock.
		from, err := tenancy.LockTeam(ctx, q, m, *r.FromTeamID)
		if err != nil {
			return err
		}
		to, err := tenancy.LockTeamManager(ctx, q, m, *r.ToTeamID)
		if err != nil {
			return err
		}
		app, err := s.lockAppRegistration(ctx, q, m, r.AppRegistrationID)
		if err != nil {
			return err
		}
		claim, err := q.GetClaimForUpdate(ctx, dbq.GetClaimForUpdateParams{OrganizationID: m.OrgID, AppRegistrationID: app.ID})
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && claim.TeamID != from.TeamID()) {
			// A release cancels the request, under the same lock, so this
			// can't be; say what it would mean.
			return ErrNotClaimed
		}
		if err != nil {
			return fmt.Errorf("read the claim: %w", err)
		}
		// The request now, under its own lock, which Lookout's drop of the
		// app registration takes after the app registration's.
		r, err = q.GetTransferRequestForUpdate(ctx, dbq.GetTransferRequestForUpdateParams{OrganizationID: m.OrgID, ID: requestID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrTransferRequestNotFound
		}
		if err != nil {
			return fmt.Errorf("read the transfer request: %w", err)
		}
		if r.Status != StatusPending {
			return decidedTransferRequest(ctx, q, r)
		}
		if err := transferable(app, to.TeamID()); err != nil {
			return err
		}
		p, err := previewTransfer(ctx, q, m.OrgID, app, TeamRef{from.TeamID(), from.TeamName()}, TeamRef{to.TeamID(), to.TeamName()})
		if err != nil {
			return err
		}
		p.Immediate = true
		if p.Fingerprint != fingerprint {
			return ErrTransferChanged
		}
		actor := to.ManagerActor()
		decided, err := q.DecideTransferRequest(ctx, dbq.DecideTransferRequestParams{
			OrganizationID: m.OrgID, ID: r.ID, Status: StatusAccepted, DecidedBy: &m.AccountID,
		})
		if err != nil {
			return fmt.Errorf("accept the transfer request: %w", err)
		}
		if err := s.auditTransferRequest(ctx, q, audit.TransferRequestAccepted, actor, app, decided, transferRequestDetails(app, decided), nil); err != nil {
			return err
		}
		if err := s.moveClaim(ctx, tx, q, m, app, p, actor, &r.ID); err != nil {
			return err
		}
		out = Transferred{TransferPreview: p, Outcome: OutcomeTransferred, RequestID: r.ID}
		return nil
	})
	if err != nil {
		return Transferred{}, err
	}
	s.log.InfoContext(ctx, "accepted a transfer request", "organization_id", m.OrgID, "transfer_request_id", requestID,
		"from_team_id", out.FromTeam.ID, "to_team_id", out.ToTeam.ID, "bindings", len(out.Bindings))
	return out, nil
}

// DeclineTransfer declines a pending Transfer request, with an optional
// reason, and emails the giving Team's Team owners. Nothing changes. A Team
// owner of the receiving Team or an Organization admin may; anyone else
// who sees it is refused with tenancy.ErrForbidden.
func (s *Service) DeclineTransfer(ctx context.Context, m tenancy.Membership, requestID uuid.UUID, reason string) error {
	reason, err := cleanText(reason, ErrInvalidReason)
	if err != nil {
		return err
	}
	return s.inTx(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		if _, err := tenancy.LockAsMember(ctx, q, m); err != nil {
			return err
		}
		r, err := s.visibleTransferRequest(ctx, q, m, requestID, true)
		if err != nil {
			return err
		}
		if r.Status != StatusPending {
			return decidedTransferRequest(ctx, q, r)
		}
		to, err := tenancy.LockTeamManager(ctx, q, m, *r.ToTeamID)
		if err != nil {
			return err
		}
		app, err := s.appRegistration(ctx, q, m, r.AppRegistrationID)
		if err != nil {
			return err
		}
		var why *string
		if reason != "" {
			why = &reason
		}
		decided, err := q.DecideTransferRequest(ctx, dbq.DecideTransferRequestParams{
			OrganizationID: m.OrgID, ID: r.ID, Status: StatusDeclined, DecidedBy: &m.AccountID, Reason: why,
		})
		if err != nil {
			return fmt.Errorf("decline the transfer request: %w", err)
		}
		d := transferRequestDetails(app, decided)
		if reason != "" {
			d["reason"] = reason
		}
		if err := s.auditTransferRequest(ctx, q, audit.TransferRequestDeclined, to.ManagerActor(), app, decided, d, nil); err != nil {
			return err
		}
		by, err := displayName(ctx, q, m.AccountID)
		if err != nil {
			return err
		}
		return s.emailTransferDecided(ctx, tx, m, decided, app.DisplayName, by, reason, nil)
	})
}

// CancelTransfer withdraws a pending Transfer request. Its sender, a Team
// owner of the giving Team or an Organization admin may; anyone else who
// sees it is refused with tenancy.ErrForbidden. No one is emailed.
func (s *Service) CancelTransfer(ctx context.Context, m tenancy.Membership, requestID uuid.UUID) error {
	return s.inTx(ctx, func(_ pgx.Tx, q *dbq.Queries) error {
		role, err := tenancy.LockAsMember(ctx, q, m)
		if err != nil {
			return err
		}
		r, err := s.visibleTransferRequest(ctx, q, m, requestID, true)
		if err != nil {
			return err
		}
		if r.Status != StatusPending {
			return decidedTransferRequest(ctx, q, r)
		}
		from, err := tenancy.LockTeam(ctx, q, m, *r.FromTeamID)
		if err != nil {
			return err
		}
		sender := r.RequestedBy != nil && *r.RequestedBy == m.AccountID
		if !sender && !from.CanManage() {
			return tenancy.ErrForbidden
		}
		actor := m.MemberActor(role)
		if !sender {
			actor = from.ManagerActor()
		}
		app, err := s.appRegistration(ctx, q, m, r.AppRegistrationID)
		if err != nil {
			return err
		}
		decided, err := q.DecideTransferRequest(ctx, dbq.DecideTransferRequestParams{
			OrganizationID: m.OrgID, ID: r.ID, Status: StatusCancelled, DecidedBy: &m.AccountID,
		})
		if err != nil {
			return fmt.Errorf("cancel the transfer request: %w", err)
		}
		return s.auditTransferRequest(ctx, q, audit.TransferRequestCancelled, actor, app, decided, transferRequestDetails(app, decided), nil)
	})
}

// cancelTransfers cancels pending Transfer requests automatically, in tx
// under the Organization's lock, because of why: their app registration
// was released, or one of their Teams is being deleted. Each is audited as
// actor's, automatic, and the giving Team's Team owners are emailed; for a
// bulk action's row, bulkActionID, whose audit entries name it and whose
// emails wait for it to end.
func (s *Service) cancelTransfers(ctx context.Context, tx pgx.Tx, q *dbq.Queries, m tenancy.Membership, rs []dbq.TransferRequest,
	why string, actor audit.Actor, bulkActionID *uuid.UUID,
) error {
	for _, r := range rs {
		decided, err := q.DecideTransferRequest(ctx, dbq.DecideTransferRequestParams{
			OrganizationID: m.OrgID, ID: r.ID, Status: StatusCancelled, DecidedBy: actor.AccountID, Reason: &why, Automatic: true,
		})
		if err != nil {
			return fmt.Errorf("cancel the transfer request: %w", err)
		}
		app, err := s.appRegistration(ctx, q, m, r.AppRegistrationID)
		if err != nil {
			return err
		}
		d := transferRequestDetails(app, decided)
		d["automatic"], d["reason"] = true, why
		if err := s.auditTransferRequest(ctx, q, audit.TransferRequestCancelled, actor, app, decided, d, bulkActionID); err != nil {
			return err
		}
		if err := s.emailTransferDecided(ctx, tx, m, decided, app.DisplayName, "", why, bulkActionID); err != nil {
			return err
		}
	}
	return nil
}

// emailTransferDecided emails the giving Team's Team owners that their
// Transfer request was declined, by by, or cancelled by Lookout, if by is
// "", with reason.
func (s *Service) emailTransferDecided(ctx context.Context, tx pgx.Tx, m tenancy.Membership, r dbq.TransferRequest, appName, by, reason string,
	bulkActionID *uuid.UUID,
) error {
	if r.FromTeamID == nil {
		return nil
	}
	_, err := s.recorder.Record(ctx, tx, m.OrgID, notify.Event{
		Kind: notify.KindTransferRequestDecided, TeamOwnersOf: r.FromTeamID,
		Data: notify.TransferRequestDecidedData{
			OrganizationName: m.Name, AppRegistrationName: appName, FromTeam: r.FromTeamName, ToTeam: r.ToTeamName,
			Automatic: by == "", DecidedBy: by, Reason: reason, AppRegistrationURL: s.appRegistrationURL(m, r.AppRegistrationID),
		},
		BulkActionID: bulkActionID,
	})
	return err
}

// visibleTransferRequest reads a Transfer request the member may see, for
// update if lock is set: an Organization admin sees every one, anyone else
// those from or to a Team they're on, and those they sent. Any other is
// ErrTransferRequestNotFound.
func (s *Service) visibleTransferRequest(ctx context.Context, q *dbq.Queries, m tenancy.Membership, id uuid.UUID, lock bool) (dbq.TransferRequest, error) {
	var r dbq.TransferRequest
	var err error
	if lock {
		r, err = q.GetTransferRequestForUpdate(ctx, dbq.GetTransferRequestForUpdateParams{OrganizationID: m.OrgID, ID: id})
	} else {
		r, err = q.GetTransferRequest(ctx, dbq.GetTransferRequestParams{OrganizationID: m.OrgID, ID: id})
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return r, ErrTransferRequestNotFound
	}
	if err != nil {
		return r, fmt.Errorf("read the transfer request: %w", err)
	}
	if m.IsAdmin() || (r.RequestedBy != nil && *r.RequestedBy == m.AccountID) {
		return r, nil
	}
	teams, err := q.ListAccountTeamIDs(ctx, dbq.ListAccountTeamIDsParams{OrganizationID: m.OrgID, AccountID: m.AccountID})
	if err != nil {
		return r, fmt.Errorf("list your Teams: %w", err)
	}
	for _, t := range teams {
		if (r.FromTeamID != nil && *r.FromTeamID == t) || (r.ToTeamID != nil && *r.ToTeamID == t) {
			return r, nil
		}
	}
	return r, ErrTransferRequestNotFound
}

// decidedTransferRequest is the error for a Transfer request that's no
// longer pending.
func decidedTransferRequest(ctx context.Context, q *dbq.Queries, r dbq.TransferRequest) error {
	return tenancy.NewRequestDecidedError(ctx, q, ErrTransferRequestDecided, r.Status, r.DecidedBy, r.Automatic, r.Reason)
}

// auditTransferRequest records action on the Transfer request r of app:
// related to the receiving Team, and to the giving Team as its other Team,
// so it's in both Teams' Activity, as the transfer is; for a bulk action's
// row, bulkActionID, which it names.
func (s *Service) auditTransferRequest(ctx context.Context, q *dbq.Queries, action audit.Action, actor audit.Actor,
	app dbq.AppRegistrationView, r dbq.TransferRequest, details map[string]any, bulkActionID *uuid.UUID,
) error {
	related := audit.ForAppRegistration(app.ID, app.EntraTenantID, r.ToTeamID)
	related.OtherTeam = r.FromTeamID
	if related.Team == nil {
		related.Team, related.OtherTeam = r.FromTeamID, nil
	}
	return audit.Record(ctx, q, audit.Entry{
		Organization: &r.OrganizationID, Actor: actor, Action: action,
		TargetType: audit.TargetTransferRequest, TargetID: r.ID.String(), Related: related, Details: details,
		BulkAction: bulkActionID,
	})
}

// transferRequestDetails is a Transfer request in an audit entry's
// details: the Teams as from and to pairs, as a transfer's entry has them.
func transferRequestDetails(app dbq.AppRegistrationView, r dbq.TransferRequest) map[string]any {
	d := appDetails(app)
	teamID := map[string]any{}
	if r.FromTeamID != nil {
		teamID["from"] = r.FromTeamID.String()
	}
	if r.ToTeamID != nil {
		teamID["to"] = r.ToTeamID.String()
	}
	d["teamId"] = teamID
	d["team"] = map[string]any{"from": r.FromTeamName, "to": r.ToTeamName}
	return d
}

// GetTransferRequest reads a Transfer request the member may see, as the
// Requests view lists it, with what they may do with it.
func (s *Service) GetTransferRequest(ctx context.Context, m tenancy.Membership, id uuid.UUID) (tenancy.TransferRequest, error) {
	if _, err := s.visibleTransferRequest(ctx, s.q, m, id, false); err != nil {
		return tenancy.TransferRequest{}, err
	}
	return s.listedTransferRequest(ctx, m, id)
}

// PendingTransfer is the app registration's pending Transfer request, or
// nil if it has none, as its page shows it to any Organization member:
// whoever may see the request, as the Requests view has it, sees it whole;
// anyone else sees that it's pending, from which Team to which, sent by
// whom and when, but not its note.
func (s *Service) PendingTransfer(ctx context.Context, m tenancy.Membership, appRegistrationID uuid.UUID) (*tenancy.TransferRequest, error) {
	r, err := s.q.GetPendingTransferRequestOfApp(ctx, dbq.GetPendingTransferRequestOfAppParams{
		OrganizationID: m.OrgID, AppRegistrationID: appRegistrationID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the app registration's pending Transfer request: %w", err)
	}
	t, err := s.listedTransferRequest(ctx, m, r.ID)
	if err != nil {
		return nil, err
	}
	if _, err := s.visibleTransferRequest(ctx, s.q, m, r.ID, false); errors.Is(err, ErrTransferRequestNotFound) {
		t.Note = nil
	} else if err != nil {
		return nil, err
	}
	return &t, nil
}

// listedTransferRequest reads a Transfer request as the Requests view lists
// it, with what the member may do with it.
func (s *Service) listedTransferRequest(ctx context.Context, m tenancy.Membership, id uuid.UUID) (tenancy.TransferRequest, error) {
	row, err := s.q.GetTransferRequestListed(ctx, dbq.GetTransferRequestListedParams{OrganizationID: m.OrgID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return tenancy.TransferRequest{}, ErrTransferRequestNotFound
	}
	if err != nil {
		return tenancy.TransferRequest{}, fmt.Errorf("read the transfer request: %w", err)
	}
	owned, err := s.q.ListOwnedTeamIDs(ctx, dbq.ListOwnedTeamIDsParams{OrganizationID: m.OrgID, AccountID: m.AccountID})
	if err != nil {
		return tenancy.TransferRequest{}, fmt.Errorf("list the Teams you own: %w", err)
	}
	t := tenancy.TransferRequest{
		ID: row.ID, AppRegistrationID: row.AppRegistrationID, AppRegistrationName: row.AppRegistrationName, AppID: row.AppID,
		EntraTenantID: row.EntraTenantID, FromTeamID: row.FromTeamID, FromTeamName: row.FromTeamName, ToTeamID: row.ToTeamID,
		ToTeamName: row.ToTeamName, RequestedBy: row.RequestedBy, RequestedByName: row.RequestedByName, Note: row.Note,
		Status: row.Status, CreatedAt: row.CreatedAt, DecidedAt: row.DecidedAt, DecidedBy: row.DecidedBy,
		DecidedByName: row.DecidedByName, Reason: row.Reason, Automatic: row.Automatic,
	}
	t.SetRights(m, owned)
	return t, nil
}
