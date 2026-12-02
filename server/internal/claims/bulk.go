package claims

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// ErrBulkActionStopped means a bulk action's row was about to claim,
// request, decide or cancel when the bulk action had stopped: it did
// nothing. It's tenancy.ErrBulkActionStopped.
var ErrBulkActionStopped = tenancy.ErrBulkActionStopped

// ClaimedByError means a Team already claims the app registration, named
// Team. It is ErrAlreadyClaimed.
type ClaimedByError struct{ Team string }

func (e *ClaimedByError) Error() string {
	return "the app registration is already claimed by " + e.Team
}

// Is makes it ErrAlreadyClaimed.
func (e *ClaimedByError) Is(target error) bool { return target == ErrAlreadyClaimed }

// ClaimForBulk claims an app registration for a Team for a bulk action's
// row (package bulk; bulk-actions.md §8.6), as m, now, by the rules Claim
// has, with one difference (ADR-0004's amendment): a Team owner who isn't an
// Organization admin is checked against the Entra owners Lookout has
// mirrored, and only while they're fresh (entra.MirroredOwnersFresh), never
// against Graph, which it doesn't call. So it takes nothing from the
// refresh budgets.
//
// Everything is checked in the claim's own transaction, under the
// Organization's lock: the person's roles, the Team, the app registration,
// the mirror's freshness and its owners. It fails with what Claim fails
// with: tenancy.ErrTeamNotFound, tenancy.ErrForbidden, tenancy.ErrNotFound,
// ErrConnectionApp, *ClaimedByError, entra.ErrDeletedInEntra, and
// *NotEntraOwnerError; and with *entra.MirrorStaleError where the mirror
// isn't fresh. In the same transaction, under a lock Stop waits for, it
// checks the bulk action still runs (ErrBulkActionStopped if not), and
// records on its row that it claimed (bulk_action_items.asked_at), so a row
// taken again after a crash knows. The audit entry is a single claim's, with
// bulkActionId, and, for a Team owner, ownerCheck "mirrored" and when a sync
// read the owners.
func (s *Service) ClaimForBulk(ctx context.Context, m tenancy.Membership, appRegistrationID, teamID, bulkActionID uuid.UUID) (Claimed, error) {
	var out Claimed
	err := s.inTx(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		out = Claimed{}
		access, err := tenancy.LockTeam(ctx, q, m, teamID)
		if err != nil {
			return err
		}
		if !access.CanManage() {
			return tenancy.ErrForbidden
		}
		// After the Organization's lock, as Stop takes them in that order.
		status, err := q.LockBulkActionStatus(ctx, bulkActionID)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && status != "running") {
			return ErrBulkActionStopped
		} else if err != nil {
			return fmt.Errorf("read the bulk action: %w", err)
		}
		app, err := s.lockAppRegistration(ctx, q, m, appRegistrationID)
		if err != nil {
			return err
		}
		if err := claimable(app); errors.Is(err, ErrAlreadyClaimed) {
			return &ClaimedByError{Team: deref(app.TeamName)}
		} else if err != nil {
			return err
		}
		actor := audit.Account(m.AccountID, audit.RoleOrganizationAdmin)
		out.Method = MethodOrganizationAdmin
		details := map[string]any{"bulkActionId": bulkActionID.String()}
		if access.OrgRole() != tenancy.RoleAdmin {
			tenant, err := q.GetEntraTenant(ctx, dbq.GetEntraTenantParams{OrganizationID: m.OrgID, TenantID: app.EntraTenantID})
			if err != nil {
				return fmt.Errorf("read the Entra tenant: %w", err)
			}
			if !entra.MirroredOwnersFresh(tenant.LastSyncError, tenant.OwnersRefreshedAt, s.Now()) {
				return &entra.MirrorStaleError{SyncFailed: tenant.LastSyncError != nil, MirroredAt: tenant.OwnersRefreshedAt}
			}
			owners := entra.ClaimOwners{Owners: app.OwnerObjectIds, Source: entra.OwnersMirrored, MirroredAt: tenant.OwnersRefreshedAt}
			out.Owners = &owners
			ok, err := isEntraOwner(ctx, q, m.AccountID, app, owners.Owners)
			if err != nil {
				return err
			}
			if !ok {
				return &NotEntraOwnerError{Owners: owners}
			}
			actor = audit.Account(m.AccountID, audit.RoleTeamOwner)
			out.Method = MethodEntraOwner
			details["ownerCheck"] = string(owners.Source)
			details["ownersReadAt"] = owners.MirroredAt.UTC().Format(time.RFC3339)
		}
		details["method"] = string(out.Method)
		if err := s.insertClaim(ctx, q, m, app, access.TeamID(), access.TeamName(), out.Method, actor, details); err != nil {
			return err
		}
		if err := s.decidePending(ctx, tx, q, m, app, access.TeamID(), access.TeamName(), nil, actor, &bulkActionID); err != nil {
			return err
		}
		n, err := q.MarkBulkItemAsked(ctx, dbq.MarkBulkItemAskedParams{
			BulkActionID: bulkActionID, AppRegistrationID: app.ID, Skipped: []byte("{}"),
		})
		if err != nil {
			return fmt.Errorf("record that the bulk action's row claimed: %w", err)
		}
		if n != 1 {
			// A row claims once: another job's got there first.
			return fmt.Errorf("record that the bulk action's row claimed: it has claimed already")
		}
		return nil
	})
	if err != nil {
		return Claimed{}, err
	}
	s.log.InfoContext(ctx, "claimed an app registration for a bulk action", "organization_id", m.OrgID, "app_registration_id", appRegistrationID,
		"team_id", teamID, "method", out.Method, "bulk_action_id", bulkActionID)
	return out, nil
}

// RequestForBulk submits a claim request for an app registration, for a
// Team, with justification, for a bulk Request's row (package bulk;
// bulk-actions.md §8.7), as m, now, by the rules Request has, with one
// difference: it doesn't check the Requests m may submit in an hour, as the
// bulk Request counted once against them as it started (D11). Its email to
// the Organization admins is held, and sent with the bulk action's others
// as one, once it ends (notify.Event.BulkActionID).
//
// Everything is checked in its own transaction, under the Organization's
// lock: the person's roles, the Team and the app registration. It fails with
// what Request fails with: tenancy.ErrTeamNotFound, tenancy.ErrForbidden,
// tenancy.ErrNotFound, ErrConnectionApp, *ClaimedByError,
// entra.ErrDeletedInEntra and ErrRequestPending. In the same transaction,
// under a lock Stop waits for, it checks the bulk action still runs
// (ErrBulkActionStopped if not), and records on its row that it submitted
// (bulk_action_items.asked_at), so a row taken again after a crash knows.
// The audit entry is a single Request's, with bulkActionId.
func (s *Service) RequestForBulk(ctx context.Context, m tenancy.Membership, appRegistrationID, teamID, bulkActionID uuid.UUID, justification string) error {
	justification, err := CleanJustification(justification)
	if err != nil {
		return err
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
		// After the Organization's lock, as Stop takes them in that order.
		status, err := q.LockBulkActionStatus(ctx, bulkActionID)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && status != "running") {
			return ErrBulkActionStopped
		} else if err != nil {
			return fmt.Errorf("read the bulk action: %w", err)
		}
		app, err := s.lockAppRegistration(ctx, q, m, appRegistrationID)
		if err != nil {
			return err
		}
		if err := claimable(app); errors.Is(err, ErrAlreadyClaimed) {
			return &ClaimedByError{Team: deref(app.TeamName)}
		} else if err != nil {
			return err
		}
		id, err = s.submit(ctx, tx, q, m, access, app, justification, &bulkActionID)
		if err != nil {
			return err
		}
		n, err := q.MarkBulkItemAsked(ctx, dbq.MarkBulkItemAskedParams{
			BulkActionID: bulkActionID, AppRegistrationID: app.ID, Skipped: []byte("{}"),
		})
		if err != nil {
			return fmt.Errorf("record that the bulk action's row submitted its claim request: %w", err)
		}
		if n != 1 {
			// A row submits once: another job's got there first.
			return fmt.Errorf("record that the bulk action's row submitted its claim request: it has already")
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.log.InfoContext(ctx, "submitted a claim request for a bulk action", "organization_id", m.OrgID, "app_registration_id", appRegistrationID,
		"team_id", teamID, "claim_request_id", id, "bulk_action_id", bulkActionID)
	return nil
}

// DecideForBulk approves (StatusApproved) or denies (StatusDenied) a claim
// request for a bulk action's row (package bulk; bulk-actions.md slice 6),
// as m, now, by the rules Approve and Deny have, in its own transaction
// under the Organization's lock: it fails with what they fail with,
// tenancy.ErrForbidden, ErrRequestNotFound, a *tenancy.RequestDecidedError
// for one no longer pending, which is ErrRequestDecided, and approving,
// ErrConnectionApp, *ClaimedByError and entra.ErrDeletedInEntra. In the
// same transaction, under a lock Stop waits for, it checks the bulk action
// still runs (ErrBulkActionStopped if not), and records on its row that it
// decided. reason is the bulk action's, optional, already cleaned. The
// audit entries are one decision's, with bulkActionId; the emails to each
// Team concerned are held, and sent as one for each Team once the bulk
// action ends (notify.Event.BulkActionID).
func (s *Service) DecideForBulk(ctx context.Context, m tenancy.Membership, requestID uuid.UUID, status, reason string, bulkActionID uuid.UUID) error {
	if status != StatusApproved && status != StatusDenied {
		return fmt.Errorf("decide a claim request %q: only approved or denied", status)
	}
	return s.inTx(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		return s.decideAsAdminIn(ctx, tx, q, m, requestID, reason, status, &bulkActionID)
	})
}

// CancelForBulk withdraws one of m's pending claim requests for a bulk
// action's row, as one Cancel does, failing as one does, with
// tenancy.ErrForbidden, ErrRequestNotFound, and a
// *tenancy.RequestDecidedError for one no longer pending; and with
// ErrBulkActionStopped, as DecideForBulk has it.
func (s *Service) CancelForBulk(ctx context.Context, m tenancy.Membership, requestID, bulkActionID uuid.UUID) error {
	return s.inTx(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		return s.cancelIn(ctx, tx, q, m, requestID, &bulkActionID)
	})
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
