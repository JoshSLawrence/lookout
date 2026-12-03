package entra

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/ratelimit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Refresh budgets (ADR-0001). A refresh takes from all three.
const (
	// RefreshInterval is how often one app registration may be refreshed.
	RefreshInterval = 10 * time.Second
	// RefreshesPerTenant is how many refreshes one Entra tenant may have a
	// minute, whoever asks, so many people refreshing can't fan out into
	// Graph throttling.
	RefreshesPerTenant = 30
	// RefreshesPerAccount is how many refreshes one Account may make a
	// minute, so one person can't spend an Entra tenant's whole budget.
	RefreshesPerAccount = 10
)

// refreshBudgets are the token buckets an Entra tenant's and an Account's
// refreshes take from: a minute's budget at once at most, then one more
// every minute / budget. Unlike a fixed one-minute window, the limit holds
// at every moment: no burst is ever bigger than the budget.
var refreshBudgets = map[RefreshLimit]ratelimit.Limit{
	LimitEntraTenant: ratelimit.PerMinute(RefreshesPerTenant, RefreshesPerTenant),
	LimitAccount:     ratelimit.PerMinute(RefreshesPerAccount, RefreshesPerAccount),
}

// RefreshTimeout bounds a refresh, and a claim's owner check, which a person
// waits on.
const RefreshTimeout = azure.RequestTimeout

// RefreshLimit is which refresh budget is spent.
type RefreshLimit string

// Refresh budgets, as refresh_budgets names their scopes.
const (
	LimitAppRegistration RefreshLimit = "app_registration"
	LimitEntraTenant     RefreshLimit = "entra_tenant"
	LimitAccount         RefreshLimit = "account"
)

// RefreshLimitedError means a refresh budget is spent: the app
// registration was refreshed less than RefreshInterval ago, or its Entra
// tenant or the Account has used its refreshes and none has come back yet.
// RetryAfter is how long until one will have.
type RefreshLimitedError struct {
	Limit      RefreshLimit
	RetryAfter time.Duration
}

func (e *RefreshLimitedError) Error() string {
	return fmt.Sprintf("the %s refresh budget is spent", e.Limit)
}

// RetryAfterSeconds is RetryAfter in whole seconds, rounded up so a retry
// that waits it isn't refused again, and at least 1, for Retry-After.
func (e *RefreshLimitedError) RetryAfterSeconds() int {
	return max(int((e.RetryAfter+time.Second-1)/time.Second), 1)
}

// RefreshFailedError means Microsoft Graph wouldn't answer a refresh.
// Problem says why when the Entra connection itself is the problem.
type RefreshFailedError struct {
	Problem azure.ConnectionProblem
	Err     error
}

func (e *RefreshFailedError) Error() string {
	return "refresh from Microsoft Graph failed: " + e.Err.Error()
}

func (e *RefreshFailedError) Unwrap() error { return e.Err }

// Refresh reads one of the Organization's app registrations live from
// Graph, with its client secrets, certificates and Entra owners, and
// mirrors it at once rather than at the next sync. One that's gone from
// Entra is flagged as deleted in Entra; one that's back is restored.
//
// Any Organization member may refresh, at most once every RefreshInterval
// per app registration, RefreshesPerTenant times a minute per Entra tenant
// and RefreshesPerAccount times a minute per Account, as token buckets
// (refreshBudgets); past any of them it fails with *RefreshLimitedError,
// taking nothing from the others. Postgres enforces the budgets, so they
// hold across API replicas. A refresh that Graph then fails still counts,
// so retrying can't hammer Graph.
//
// It's one of the few times an API request reaches Entra (ADR-0001): a
// bounded few requests, for one app registration, that a person asked for.
func (s *Service) Refresh(ctx context.Context, m tenancy.Membership, id uuid.UUID) error {
	row, err := s.q.GetAppRegistration(ctx, dbq.GetAppRegistrationParams{OrganizationID: m.OrgID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return tenancy.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("read app registration: %w", err)
	}
	if err := s.claimRefresh(ctx, m, row); err != nil {
		return err
	}

	tenant, err := s.q.GetEntraTenant(ctx, dbq.GetEntraTenantParams{OrganizationID: m.OrgID, TenantID: row.EntraTenantID})
	if errors.Is(err, pgx.ErrNoRows) {
		return tenancy.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("read Entra tenant: %w", err)
	}
	creds, err := OpenCredentials(s.q, s.keys, tenant.TenantID, tenant.ClientID, tenant.ClientSecretKeyVersion, tenant.ClientSecretCiphertext)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, RefreshTimeout)
	defer cancel()

	app, err := s.graph.Tenant(creds).Application(ctx, row.ObjectID)
	if errors.Is(err, azure.ErrNotFound) {
		return s.markDeleted(ctx, row)
	}
	if err != nil {
		return &RefreshFailedError{Problem: azure.ProblemOf(err), Err: err}
	}
	owners, err := s.RefreshAppOwners(ctx, m, row.EntraTenantID, row.ObjectID)
	if errors.Is(err, tenancy.ErrNotFound) {
		// Deleted between the two reads.
		return s.markDeleted(ctx, row)
	}
	if err != nil {
		return &RefreshFailedError{Problem: azure.ProblemOf(err), Err: err}
	}
	err = s.inTx(ctx, func(q *dbq.Queries) error {
		ok, err := mirror(ctx, q, row.EntraTenantID, app, owners, false, nil, true)
		if err != nil {
			return err
		}
		if !ok {
			return tenancy.ErrNotFound
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.log.InfoContext(ctx, "refreshed an app registration", "organization_id", m.OrgID, "app_registration_id", id)
	return nil
}

// claimRefresh takes a refresh from the app registration's, its Entra
// tenant's and the Account's budgets, all in one transaction, or fails with
// *RefreshLimitedError for the first that's spent and takes from none.
func (s *Service) claimRefresh(ctx context.Context, m tenancy.Membership, row dbq.AppRegistrationView) error {
	return s.inTx(ctx, func(q *dbq.Queries) error {
		interval := int32(RefreshInterval / time.Second)
		n, err := q.ClaimAppRegistrationRefresh(ctx, dbq.ClaimAppRegistrationRefreshParams{
			OrganizationID: m.OrgID, ID: row.ID, IntervalSeconds: interval,
		})
		if err != nil {
			return fmt.Errorf("claim the refresh: %w", err)
		}
		if n == 0 {
			wait, err := q.GetAppRegistrationRefreshWait(ctx, dbq.GetAppRegistrationRefreshWaitParams{
				OrganizationID: m.OrgID, ID: row.ID, IntervalSeconds: interval,
			})
			if errors.Is(err, pgx.ErrNoRows) {
				return tenancy.ErrNotFound
			}
			if err != nil {
				return fmt.Errorf("read when the app registration was last refreshed: %w", err)
			}
			return &RefreshLimitedError{Limit: LimitAppRegistration, RetryAfter: time.Duration(wait) * time.Second}
		}
		err = takeRefreshBudgets(ctx, q, row.EntraTenantID, m.AccountID)
		if limited, ok := errors.AsType[*RefreshLimitedError](err); ok {
			s.log.WarnContext(ctx, "refused a refresh over budget", "limit", limited.Limit, "organization_id", m.OrgID,
				"account_id", m.AccountID, "tenant_id", row.EntraTenantID)
		}
		return err
	})
}

// takeRefreshBudgets takes one refresh from an Entra tenant's and then an
// Account's refresh budget, in q's transaction, or fails with
// *RefreshLimitedError for the first that's spent. The caller rolls the
// transaction back then, so it takes from neither.
func takeRefreshBudgets(ctx context.Context, q *dbq.Queries, tenantID, accountID uuid.UUID) error {
	return takeRefreshBudgetsAt(ctx, q, tenantID, accountID, time.Time{})
}

// takeRefreshBudgetsAt is takeRefreshBudgets by the clock at, or by
// Postgres's clock if at is zero. Tests fix at so that the time a test takes
// can't give back refreshes partway through it.
func takeRefreshBudgetsAt(ctx context.Context, q *dbq.Queries, tenantID, accountID uuid.UUID, at time.Time) error {
	// Always the Entra tenant's, then the Account's, so concurrent
	// refreshes lock them in the same order.
	for _, b := range []struct {
		limit   RefreshLimit
		subject uuid.UUID
	}{
		{LimitEntraTenant, tenantID},
		{LimitAccount, accountID},
	} {
		wait, err := takeRefreshBudget(ctx, q, b.limit, b.subject, at)
		if err != nil {
			return err
		}
		if wait != 0 {
			return &RefreshLimitedError{Limit: b.limit, RetryAfter: wait}
		}
	}
	return nil
}

// takeRefreshBudget takes one refresh from an Entra tenant's or an
// Account's refresh budget, in q's transaction, which holds the budget's
// row locked until it ends. If the budget is spent, it takes nothing and
// returns how long until a refresh comes back, which is never 0. It goes by
// the clock at, or by Postgres's clock if at is zero.
func takeRefreshBudget(ctx context.Context, q *dbq.Queries, limit RefreshLimit, subject uuid.UUID, at time.Time) (wait time.Duration, err error) {
	l, ok := refreshBudgets[limit]
	if !ok {
		return 0, fmt.Errorf("no refresh budget %q", limit)
	}
	cur, err := q.LockRefreshBudget(ctx, dbq.LockRefreshBudgetParams{Scope: string(limit), SubjectID: subject})
	if err != nil {
		return 0, fmt.Errorf("read the %s refresh budget: %w", limit, err)
	}
	now := cur.Now
	if !at.IsZero() {
		now = at
	}
	next, ok, wait := ratelimit.Bucket{FullAt: cur.FullAt}.Take(l, now)
	if !ok {
		return wait, nil
	}
	if err := q.SetRefreshBudget(ctx, dbq.SetRefreshBudgetParams{Scope: string(limit), SubjectID: subject, FullAt: next.FullAt}); err != nil {
		return 0, fmt.Errorf("take from the %s refresh budget: %w", limit, err)
	}
	return 0, nil
}

func (s *Service) markDeleted(ctx context.Context, row dbq.AppRegistrationView) error {
	if _, err := s.q.MarkAppRegistrationDeleted(ctx, dbq.MarkAppRegistrationDeletedParams{
		EntraTenantID: row.EntraTenantID, ObjectID: row.ObjectID,
	}); err != nil {
		return fmt.Errorf("mark app registration deleted: %w", err)
	}
	s.log.InfoContext(ctx, "a refresh found an app registration deleted in Entra",
		"organization_id", row.OrganizationID, "app_registration_id", row.ID)
	return nil
}

// DeletedRetention is how long Lookout keeps an app registration after a
// sync finds it deleted in Entra, as long as Entra lets it be restored.
// Restored within it, it keeps its Notes; after it, Lookout drops it.
const DeletedRetention = 30 * 24 * time.Hour

// dropBatch is how many app registrations one transaction drops.
const dropBatch = 500

// DropDeleted drops every app registration deleted in Entra more than
// DeletedRetention ago, with its client secrets, certificates, Notes,
// Rotation bindings and Transfer requests, writing an audit entry for each
// as the system, which names the bindings deleted, and one for each
// pending Transfer request it cancels. It returns how many it dropped.
func (s *Syncer) DropDeleted(ctx context.Context) (int, error) {
	before := s.Now().Add(-DeletedRetention)
	total := 0
	for {
		var n int
		err := inTx(ctx, s.pool, s.q, func(q *dbq.Queries) error {
			rows, err := q.DropAppRegistrationsDeletedBefore(ctx, dbq.DropAppRegistrationsDeletedBeforeParams{
				DeletedBefore: &before, MaxRows: dropBatch,
			})
			if err != nil {
				return fmt.Errorf("drop app registrations deleted in Entra: %w", err)
			}
			for _, r := range rows {
				var team *uuid.UUID
				if len(r.TeamIds) > 0 {
					team = &r.TeamIds[0]
				}
				err := audit.Record(ctx, q, audit.Entry{
					Organization: &r.OrganizationID,
					Actor:        audit.System(),
					Action:       audit.AppRegistrationDropped,
					TargetType:   audit.TargetAppRegistration,
					TargetID:     r.ID.String(),
					Related:      audit.ForAppRegistration(r.ID, r.EntraTenantID, team),
					Details: map[string]any{
						"displayName":      r.DisplayName,
						"entraTenantId":    r.EntraTenantID.String(),
						"objectId":         r.ObjectID.String(),
						"appId":            r.AppID.String(),
						"deletedInEntraAt": r.DeletedInEntraAt,
						// Its Rotation bindings, which had been paused, go
						// with it, with the client secrets they tracked.
						"bindingsDeleted": json.RawMessage(r.Bindings),
					},
				})
				if err != nil {
					return err
				}
				if err := recordDroppedTransfers(ctx, q, r); err != nil {
					return err
				}
			}
			n = len(rows)
			return nil
		})
		if err != nil {
			return total, err
		}
		total += n
		if n < dropBatch {
			return total, nil
		}
	}
}

// droppedTransferReason is why Lookout cancels a pending Transfer request
// of an app registration it drops.
const droppedTransferReason = "The app registration was deleted in Entra more than 30 days ago, so Lookout dropped it."

// recordDroppedTransfers records, as the system, the cancellation of each
// pending Transfer request of the dropped app registration r, which went
// with it: in both its Teams' Activity, as every Transfer request's entry
// is.
func recordDroppedTransfers(ctx context.Context, q *dbq.Queries, r dbq.DropAppRegistrationsDeletedBeforeRow) error {
	var transfers []struct {
		ID         uuid.UUID  `json:"id"`
		FromTeamID *uuid.UUID `json:"fromTeamId"`
		FromTeam   string     `json:"fromTeam"`
		ToTeamID   *uuid.UUID `json:"toTeamId"`
		ToTeam     string     `json:"toTeam"`
	}
	if err := json.Unmarshal(r.PendingTransfers, &transfers); err != nil {
		return fmt.Errorf("read the dropped app registration's Transfer requests: %w", err)
	}
	for _, t := range transfers {
		related := audit.ForAppRegistration(r.ID, r.EntraTenantID, t.ToTeamID)
		related.OtherTeam = t.FromTeamID
		err := audit.Record(ctx, q, audit.Entry{
			Organization: &r.OrganizationID, Actor: audit.System(), Action: audit.TransferRequestCancelled,
			TargetType: audit.TargetTransferRequest, TargetID: t.ID.String(), Related: related,
			Details: map[string]any{
				"appRegistrationId": r.ID.String(), "appRegistration": r.DisplayName, "appId": r.AppID.String(),
				"entraTenantId": r.EntraTenantID.String(),
				"teamId":        map[string]any{"from": t.FromTeamID, "to": t.ToTeamID},
				"team":          map[string]any{"from": t.FromTeam, "to": t.ToTeam},
				"automatic":     true, "reason": droppedTransferReason,
			},
		})
		if err != nil {
			return err
		}
	}
	return nil
}
