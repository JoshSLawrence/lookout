package tenancy

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// InvitationLifetime is how long an Invitation can be accepted after it's
// sent or resent.
const InvitationLifetime = 14 * 24 * time.Hour

// Invitation statuses, as the API reports them. A pending Invitation whose
// time is up is expired.
const (
	StatusPending  = "pending"
	StatusExpired  = "expired"
	StatusAccepted = "accepted"
	StatusDeclined = "declined"
	StatusRevoked  = "revoked"
)

// InvitationStatus is inv's status at now.
func InvitationStatus(status string, expiresAt, now time.Time) string {
	if status == StatusPending && !expiresAt.After(now) {
		return StatusExpired
	}
	return status
}

// InvitationEmail is what an Invitation email says.
type InvitationEmail struct {
	InvitationID     uuid.UUID
	OrganizationID   uuid.UUID
	OrganizationName string
	To               string
	// Role is what accepting it makes the invitee.
	Role      Role
	InvitedBy string
	ExpiresAt time.Time
}

// InvitationMailer emails Invitations when they're sent or resent.
//
// SendInvitation runs inside tx, the transaction that sends or resends the
// Invitation, so it records the email in that transaction, to be sent once
// it commits (package notify, through the Organization's Mail connection).
// An error rolls the Invitation back. Sending happens later: if it fails,
// the Invitation stands, and the invitee still finds it on their Account
// page.
type InvitationMailer interface {
	SendInvitation(ctx context.Context, tx pgx.Tx, email InvitationEmail) error
}

// NoInvitationMail is an InvitationMailer that sends nothing, and logs that
// it didn't. Tests use it when they don't care about email.
type NoInvitationMail struct{ Log *slog.Logger }

// SendInvitation implements InvitationMailer.
func (n NoInvitationMail) SendInvitation(ctx context.Context, _ pgx.Tx, e InvitationEmail) error {
	n.Log.InfoContext(ctx, "not emailing the Invitation: no InvitationMailer is configured; the invitee sees it on their Account page",
		"invitation_id", e.InvitationID, "organization_id", e.OrganizationID)
	return nil
}

// mail records an Invitation email in tx, to be sent once it commits, or,
// whether one Resend's or a bulk Resend's row's.
func (s *Service) mail(ctx context.Context, tx pgx.Tx, m Membership, inv dbq.Invitation, invitedBy string) error {
	err := s.mailer.SendInvitation(ctx, tx, InvitationEmail{
		InvitationID:     inv.ID,
		OrganizationID:   m.OrgID,
		OrganizationName: m.Name,
		To:               inv.Email,
		Role:             Role(inv.Role),
		InvitedBy:        invitedBy,
		ExpiresAt:        inv.ExpiresAt,
	})
	if err != nil {
		return fmt.Errorf("record the Invitation email: %w", err)
	}
	return nil
}

// Invite sends an Invitation to an email address, to join with role. Only
// Organization admins can. inviterName is the admin's display name, for the
// email.
func (s *Service) Invite(ctx context.Context, m Membership, inviterName, email string, role Role) (dbq.GetInvitationRow, error) {
	if !m.IsAdmin() {
		return dbq.GetInvitationRow{}, ErrForbidden
	}
	if !role.Valid() {
		return dbq.GetInvitationRow{}, fmt.Errorf("unknown role %q", role)
	}
	email, err := cleanEmail(email)
	if err != nil {
		return dbq.GetInvitationRow{}, err
	}
	var inv dbq.Invitation
	err = s.inTxWith(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		if err := lockAsAdmin(ctx, q, m); err != nil {
			return err
		}
		member, err := q.IsMemberByUPN(ctx, dbq.IsMemberByUPNParams{OrganizationID: m.OrgID, Email: email})
		if err != nil {
			return fmt.Errorf("check membership: %w", err)
		}
		if member {
			return ErrAlreadyMember
		}
		_, err = q.GetPendingInvitationForEmail(ctx, dbq.GetPendingInvitationForEmailParams{OrganizationID: m.OrgID, Email: email})
		if err == nil {
			return ErrInvitationExists
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("check for an existing Invitation: %w", err)
		}
		inv, err = q.CreateInvitation(ctx, dbq.CreateInvitationParams{
			OrganizationID:  m.OrgID,
			Email:           email,
			Role:            string(role),
			InvitedBy:       m.AccountID,
			LifetimeSeconds: int32(InvitationLifetime / time.Second),
		})
		if isUniqueViolation(err, "invitations_pending_email_key") {
			return ErrInvitationExists
		}
		if err != nil {
			return fmt.Errorf("create Invitation: %w", err)
		}
		if err := audit.Record(ctx, q, audit.Entry{
			Organization: &m.OrgID,
			Actor:        m.actor(),
			Action:       audit.InvitationSent,
			TargetType:   audit.TargetInvitation,
			TargetID:     inv.ID.String(),
			Details:      map[string]any{"email": inv.Email, "role": inv.Role, "expiresAt": inv.ExpiresAt},
		}); err != nil {
			return err
		}
		return s.mail(ctx, tx, m, inv, inviterName)
	})
	if err != nil {
		return dbq.GetInvitationRow{}, err
	}
	return withInviter(inv, inviterName), nil
}

// ResendInvitation gives a pending or expired Invitation a new 14 days and
// emails it again. Only Organization admins can.
func (s *Service) ResendInvitation(ctx context.Context, m Membership, inviterName string, id uuid.UUID) (dbq.GetInvitationRow, error) {
	if !m.IsAdmin() {
		return dbq.GetInvitationRow{}, ErrForbidden
	}
	err := s.inTxWith(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		return s.resendInvitationIn(ctx, tx, q, m, inviterName, id, nil)
	})
	if err != nil {
		return dbq.GetInvitationRow{}, err
	}
	return s.invitation(ctx, m.OrgID, id)
}

// resendInvitationIn resends an Invitation in q's transaction, as one
// Resend does: for a bulk action's row, bulkActionID, whose status it checks
// after the Organization's lock and before anything changes
// (ErrBulkActionStopped), and on whose row it records that it resent it, in
// the same transaction. Its audit entry then names the bulk action. Its
// email is sent once it commits, as one Resend's is, not held until the
// bulk action ends: so one revoked or accepted after its row is never sent
// a fresh Invitation at the end.
func (s *Service) resendInvitationIn(ctx context.Context, tx pgx.Tx, q *dbq.Queries, m Membership, inviterName string, id uuid.UUID,
	bulkActionID *uuid.UUID,
) error {
	if err := lockInvitationsAsAdmin(ctx, q, m, bulkActionID); err != nil {
		return err
	}
	inv, err := q.ResendInvitation(ctx, dbq.ResendInvitationParams{
		OrganizationID:  m.OrgID,
		ID:              id,
		LifetimeSeconds: int32(InvitationLifetime / time.Second),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return whyNotPending(ctx, q, m.OrgID, id)
	}
	if err != nil {
		return fmt.Errorf("resend Invitation: %w", err)
	}
	details := map[string]any{"email": inv.Email, "role": inv.Role, "expiresAt": inv.ExpiresAt}
	if err := audit.Record(ctx, q, audit.Entry{
		Organization: &m.OrgID,
		Actor:        m.actor(),
		Action:       audit.InvitationResent,
		TargetType:   audit.TargetInvitation,
		TargetID:     inv.ID.String(),
		Details:      details,
		BulkAction:   bulkActionID,
	}); err != nil {
		return err
	}
	if err := s.mail(ctx, tx, m, inv, inviterName); err != nil {
		return err
	}
	if bulkActionID != nil {
		return MarkBulkItemActed(ctx, q, *bulkActionID, inv.ID)
	}
	return nil
}

// SetInvitationRole changes the role a pending or expired Invitation gives,
// and nothing else about it: not its expiry, its address or who sent it. It
// sends no email. Only Organization admins can. Setting the role it already
// has changes, and records, nothing.
//
// The Organization's lock serializes it with other role changes, a Resend,
// a Revoke and AcceptInvitation, which reads the role after taking that
// lock. DeclineInvitation takes only the Invitation's own lock, so the
// change is made only while it's still pending.
func (s *Service) SetInvitationRole(ctx context.Context, m Membership, id uuid.UUID, role Role) (dbq.GetInvitationRow, error) {
	if !m.IsAdmin() {
		return dbq.GetInvitationRow{}, ErrForbidden
	}
	if !role.Valid() {
		return dbq.GetInvitationRow{}, fmt.Errorf("unknown role %q", role)
	}
	var changed dbq.GetInvitationRow
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		if err := lockAsAdmin(ctx, q, m); err != nil {
			return err
		}
		inv, err := q.GetInvitation(ctx, dbq.GetInvitationParams{OrganizationID: m.OrgID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read Invitation: %w", err)
		}
		if inv.Status != StatusPending {
			return &InvitationAnsweredError{Status: inv.Status}
		}
		changed = inv
		if Role(inv.Role) == role {
			return nil
		}
		updated, err := q.SetInvitationRole(ctx, dbq.SetInvitationRoleParams{OrganizationID: m.OrgID, ID: id, Role: string(role)})
		if errors.Is(err, pgx.ErrNoRows) {
			// Declined since it was read.
			return whyNotPending(ctx, q, m.OrgID, id)
		}
		if err != nil {
			return fmt.Errorf("set the Invitation's role: %w", err)
		}
		changed.Role = updated.Role
		return audit.Record(ctx, q, audit.Entry{
			Organization: &m.OrgID,
			Actor:        m.actor(),
			Action:       audit.InvitationRoleChanged,
			TargetType:   audit.TargetInvitation,
			TargetID:     inv.ID.String(),
			Details:      map[string]any{"email": inv.Email, "from": inv.Role, "to": updated.Role},
		})
	})
	if err != nil {
		return dbq.GetInvitationRow{}, err
	}
	return changed, nil
}

// RevokeInvitation stops a pending or expired Invitation from being
// accepted. Only Organization admins can.
func (s *Service) RevokeInvitation(ctx context.Context, m Membership, id uuid.UUID) (dbq.GetInvitationRow, error) {
	if !m.IsAdmin() {
		return dbq.GetInvitationRow{}, ErrForbidden
	}
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		return revokeInvitationIn(ctx, q, m, id, nil)
	})
	if err != nil {
		return dbq.GetInvitationRow{}, err
	}
	return s.invitation(ctx, m.OrgID, id)
}

// revokeInvitationIn revokes an Invitation in q's transaction, as one
// Revoke does: for a bulk action's row, bulkActionID, as
// resendInvitationIn has it.
func revokeInvitationIn(ctx context.Context, q *dbq.Queries, m Membership, id uuid.UUID, bulkActionID *uuid.UUID) error {
	if err := lockInvitationsAsAdmin(ctx, q, m, bulkActionID); err != nil {
		return err
	}
	inv, err := q.RevokeInvitation(ctx, dbq.RevokeInvitationParams{OrganizationID: m.OrgID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return whyNotPending(ctx, q, m.OrgID, id)
	}
	if err != nil {
		return fmt.Errorf("revoke Invitation: %w", err)
	}
	details := map[string]any{"email": inv.Email}
	if err := audit.Record(ctx, q, audit.Entry{
		Organization: &m.OrgID,
		Actor:        m.actor(),
		Action:       audit.InvitationRevoked,
		TargetType:   audit.TargetInvitation,
		TargetID:     inv.ID.String(),
		Details:      details,
		BulkAction:   bulkActionID,
	}); err != nil {
		return err
	}
	if bulkActionID != nil {
		return MarkBulkItemActed(ctx, q, *bulkActionID, inv.ID)
	}
	return nil
}

// lockInvitationsAsAdmin is lockAsAdmin for a change to an Invitation: for a
// bulk action's row, bulkActionID, it runs the test hook first, and checks,
// under the Organization's lock, that the bulk action still runs before it
// checks the role.
func lockInvitationsAsAdmin(ctx context.Context, q *dbq.Queries, m Membership, bulkActionID *uuid.UUID) error {
	if bulkActionID == nil {
		return lockAsAdmin(ctx, q, m)
	}
	BeforeBulkAct(ctx)
	role, err := lockAsMember(ctx, q, m)
	if err != nil {
		return err
	}
	if err := CheckBulkActionRunning(ctx, q, *bulkActionID); err != nil {
		return err
	}
	if role != RoleAdmin {
		return ErrForbidden
	}
	return nil
}

// whyNotPending explains why an Invitation the Organization admin named
// isn't pending: it isn't the Organization's (ErrNotFound), or it was
// already answered or revoked (an *InvitationAnsweredError, which is
// ErrInvitationAnswered).
func whyNotPending(ctx context.Context, q *dbq.Queries, orgID, id uuid.UUID) error {
	inv, err := q.GetInvitation(ctx, dbq.GetInvitationParams{OrganizationID: orgID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("read Invitation: %w", err)
	}
	return &InvitationAnsweredError{Status: inv.Status}
}

func (s *Service) invitation(ctx context.Context, orgID, id uuid.UUID) (dbq.GetInvitationRow, error) {
	row, err := s.q.GetInvitation(ctx, dbq.GetInvitationParams{OrganizationID: orgID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return dbq.GetInvitationRow{}, ErrNotFound
	}
	if err != nil {
		return dbq.GetInvitationRow{}, fmt.Errorf("read Invitation: %w", err)
	}
	return row, nil
}

func withInviter(inv dbq.Invitation, inviterName string) dbq.GetInvitationRow {
	return dbq.GetInvitationRow{
		ID:             inv.ID,
		OrganizationID: inv.OrganizationID,
		Email:          inv.Email,
		Status:         inv.Status,
		Role:           inv.Role,
		InvitedBy:      inv.InvitedBy,
		CreatedAt:      inv.CreatedAt,
		SentAt:         inv.SentAt,
		ExpiresAt:      inv.ExpiresAt,
		RespondedAt:    inv.RespondedAt,
		RespondedBy:    inv.RespondedBy,
		InvitedByName:  inviterName,
	}
}

// MyInvitations lists the pending, unexpired Invitations addressed to the
// Account's verified UPN, ignoring case.
func (s *Service) MyInvitations(ctx context.Context, acct dbq.Account) ([]dbq.ListInvitationsForUPNRow, error) {
	u := upn(acct)
	if u == "" {
		return nil, nil
	}
	rows, err := s.q.ListInvitationsForUPN(ctx, u)
	if err != nil {
		return nil, fmt.Errorf("list the Account's Invitations: %w", err)
	}
	return rows, nil
}

// AcceptInvitation makes the Account a member of the Invitation's
// Organization, with the Invitation's role. The Invitation must be pending
// and addressed to the Account's verified UPN (ErrNotFound otherwise), and
// unexpired (ErrInvitationExpired). An Account that's already a member keeps
// the role it has. If the Account has no Default Organization, this one
// becomes it.
//
// It takes the Organization's lock before it reads and locks the Invitation,
// the order every change an Organization admin makes to one takes them in.
// So it accepts the Invitation as a Resend, a role change or a Revoke that
// got there first left it, and never deadlocks with one.
func (s *Service) AcceptInvitation(ctx context.Context, acct dbq.Account, id uuid.UUID) (Membership, error) {
	var m Membership
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		// No row is an Invitation that isn't the Account's to accept, or an
		// Account with no UPN: myPendingInvitation says so.
		if _, err := q.LockInvitationOrganization(ctx, dbq.LockInvitationOrganizationParams{ID: id, Upn: upn(acct)}); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("lock Organization: %w", err)
		}
		inv, err := s.myPendingInvitation(ctx, q, acct, id)
		if err != nil {
			return err
		}
		if inv.Expired {
			return ErrInvitationExpired
		}
		added, err := q.AddMember(ctx, dbq.AddMemberParams{OrganizationID: inv.OrganizationID, AccountID: acct.ID, Role: inv.Role})
		if err != nil {
			return fmt.Errorf("add member: %w", err)
		}
		if err := q.RespondToInvitation(ctx, dbq.RespondToInvitationParams{ID: inv.ID, Status: StatusAccepted, AccountID: acct.ID}); err != nil {
			return fmt.Errorf("accept Invitation: %w", err)
		}
		if err := q.SetDefaultOrganizationIfUnset(ctx, dbq.SetDefaultOrganizationIfUnsetParams{ID: acct.ID, OrganizationID: inv.OrganizationID}); err != nil {
			return fmt.Errorf("set the Default Organization: %w", err)
		}
		row, err := q.GetMembership(ctx, dbq.GetMembershipParams{ID: inv.OrganizationID, AccountID: acct.ID})
		if err != nil {
			return fmt.Errorf("read membership: %w", err)
		}
		m = Membership{AccountID: acct.ID, OrgID: row.ID, Slug: row.Slug, Name: row.Name, Role: Role(row.Role)}
		return audit.Record(ctx, q, audit.Entry{
			Organization: &inv.OrganizationID,
			Actor:        audit.Account(acct.ID, audit.RoleInvitee),
			Action:       audit.InvitationAccepted,
			TargetType:   audit.TargetInvitation,
			TargetID:     inv.ID.String(),
			Details:      map[string]any{"email": inv.Email, "role": inv.Role, "displayName": acct.DisplayName, "alreadyMember": added == 0},
		})
	})
	if err != nil {
		return Membership{}, err
	}
	return m, nil
}

// DeclineInvitation declines a pending Invitation addressed to the
// Account's verified UPN, expired or not.
func (s *Service) DeclineInvitation(ctx context.Context, acct dbq.Account, id uuid.UUID) error {
	return s.inTx(ctx, func(q *dbq.Queries) error {
		inv, err := s.myPendingInvitation(ctx, q, acct, id)
		if err != nil {
			return err
		}
		if err := q.RespondToInvitation(ctx, dbq.RespondToInvitationParams{ID: inv.ID, Status: StatusDeclined, AccountID: acct.ID}); err != nil {
			return fmt.Errorf("decline Invitation: %w", err)
		}
		return audit.Record(ctx, q, audit.Entry{
			Organization: &inv.OrganizationID,
			Actor:        audit.Account(acct.ID, audit.RoleInvitee),
			Action:       audit.InvitationDeclined,
			TargetType:   audit.TargetInvitation,
			TargetID:     inv.ID.String(),
			Details:      map[string]any{"email": inv.Email, "displayName": acct.DisplayName},
		})
	})
}

// myPendingInvitation locks and returns a pending Invitation addressed to
// the Account. Anything else, including someone else's Invitation, is
// ErrNotFound.
func (s *Service) myPendingInvitation(ctx context.Context, q *dbq.Queries, acct dbq.Account, id uuid.UUID) (dbq.GetInvitationForUPNRow, error) {
	u := upn(acct)
	if u == "" {
		return dbq.GetInvitationForUPNRow{}, ErrNotFound
	}
	inv, err := q.GetInvitationForUPN(ctx, dbq.GetInvitationForUPNParams{ID: id, Upn: u})
	if errors.Is(err, pgx.ErrNoRows) {
		return dbq.GetInvitationForUPNRow{}, ErrNotFound
	}
	if err != nil {
		return dbq.GetInvitationForUPNRow{}, fmt.Errorf("read Invitation: %w", err)
	}
	return inv, nil
}
