package entra

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// RefreshInterval is how often one app registration may be refreshed.
const RefreshInterval = 10 * time.Second

// refreshTimeout bounds a refresh, which a person waits on.
const refreshTimeout = 30 * time.Second

// RefreshLimitedError means the app registration was refreshed less than
// RefreshInterval ago.
type RefreshLimitedError struct {
	RetryAfter time.Duration
}

func (e *RefreshLimitedError) Error() string {
	return fmt.Sprintf("the app registration was refreshed less than %s ago", RefreshInterval)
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
// per app registration; sooner fails with *RefreshLimitedError. Postgres
// enforces the limit, so it holds across API replicas. A refresh that
// Graph then fails still counts, so retrying can't hammer Graph.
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
	if err := s.claimRefresh(ctx, m, id); err != nil {
		return err
	}

	tenant, err := s.q.GetEntraTenant(ctx, dbq.GetEntraTenantParams{OrganizationID: m.OrgID, TenantID: row.EntraTenantID})
	if errors.Is(err, pgx.ErrNoRows) {
		return tenancy.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("read Entra tenant: %w", err)
	}
	creds, err := credentials(s.keys, tenant.TenantID, tenant.ClientID, tenant.ClientSecretKeyVersion, tenant.ClientSecretCiphertext)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, refreshTimeout)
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
		ok, err := mirror(ctx, q, row.EntraTenantID, app, owners)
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

// claimRefresh records that the app registration is being refreshed now,
// or fails with *RefreshLimitedError if it was less than RefreshInterval
// ago.
func (s *Service) claimRefresh(ctx context.Context, m tenancy.Membership, id uuid.UUID) error {
	interval := int32(RefreshInterval / time.Second)
	n, err := s.q.ClaimAppRegistrationRefresh(ctx, dbq.ClaimAppRegistrationRefreshParams{
		OrganizationID: m.OrgID, ID: id, IntervalSeconds: interval,
	})
	if err != nil {
		return fmt.Errorf("claim the refresh: %w", err)
	}
	if n == 1 {
		return nil
	}
	wait, err := s.q.GetAppRegistrationRefreshWait(ctx, dbq.GetAppRegistrationRefreshWaitParams{
		OrganizationID: m.OrgID, ID: id, IntervalSeconds: interval,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return tenancy.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("read when the app registration was last refreshed: %w", err)
	}
	return &RefreshLimitedError{RetryAfter: time.Duration(wait) * time.Second}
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
// DeletedRetention ago, with its client secrets, certificates and Notes,
// writing an audit entry for each as the system. It returns how many it
// dropped.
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
				err := audit.Record(ctx, q, audit.Entry{
					Organization: &r.OrganizationID,
					Actor:        audit.System(),
					Action:       audit.AppRegistrationDropped,
					TargetType:   audit.TargetAppRegistration,
					TargetID:     r.ID.String(),
					Details: map[string]any{
						"displayName":      r.DisplayName,
						"entraTenantId":    r.EntraTenantID.String(),
						"objectId":         r.ObjectID.String(),
						"appId":            r.AppID.String(),
						"deletedInEntraAt": r.DeletedInEntraAt,
					},
				})
				if err != nil {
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
