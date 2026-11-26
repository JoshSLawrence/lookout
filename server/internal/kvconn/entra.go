package kvconn

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/vaulthealth"
)

// Checks of an Entra connection's Key Vault token, by the worker, while vaults
// are reached with it: a Key Vault token is the connection's, for its tenant, so
// Entra refusing it is the connection's problem, and its email's, not each
// vault's. Its syncs, which reach Microsoft Graph alone, check the rest
// (package entra). They're made as a Key Vault connection's are, and on the same
// schedule.

// CheckEntra checks an Entra tenant's Entra connection's Key Vault token for the
// worker, and records what it found, unless Lookout recorded another check, or
// its client secret changed, meanwhile. With ifDue, it does nothing unless it's
// due a check. One that's gone is nothing to check.
func (s *Service) CheckEntra(ctx context.Context, tenantID uuid.UUID, ifDue bool) error {
	if ifDue {
		due, err := s.dueEntra(ctx, &tenantID)
		if err != nil || len(due) == 0 {
			return err
		}
	}
	read, err := s.q.GetEntraConnection(ctx, tenantID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the Entra tenant: %w", err)
	}
	reaches, err := s.q.GetEntraConnectionHealth(ctx, dbq.GetEntraConnectionHealthParams{OrganizationID: read.OrganizationID, TenantID: read.TenantID})
	if err != nil {
		return fmt.Errorf("read the Entra connection's health: %w", err)
	}
	if !reaches.ReachesVaults {
		// No vault is reached with it, so its Key Vault token is no part of its
		// health: it isn't checked, and what was found of it is forgotten.
		if read.KeyVaultProblem == nil {
			return nil
		}
		return s.inPgxTx(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
			if err := q.LockOrganizationForKeyShare(ctx, read.OrganizationID); err != nil {
				return fmt.Errorf("lock the Organization: %w", err)
			}
			emailer := entra.HealthEmailer{Recorder: s.Email.Recorder, PublicBaseURL: s.Email.PublicBaseURL}
			if emailer.Recorder == nil {
				// What clears it, when it emails.
				return q.ClearEntraKeyVaultHealth(ctx, dbq.ClearEntraKeyVaultHealthParams{OrganizationID: read.OrganizationID, TenantID: read.TenantID})
			}
			return emailer.Connection(ctx, tx, q, read.OrganizationID, read.TenantID, entra.HealthOf(read, false))
		})
	}
	log := s.log.With("organization_id", read.OrganizationID, "tenant_id", tenantID)
	outcome := vaulthealth.Passed
	creds, err := entra.OpenCredentials(s.q, s.keys, read.TenantID, read.ClientID, read.ClientSecretKeyVersion, read.ClientSecretCiphertext)
	switch {
	case errors.Is(err, entra.ErrConnectionUnavailable):
		outcome = vaulthealth.OfConnection(azure.ProblemClientSecretUnreadable)
	case err != nil:
		return err
	default:
		checkCtx, cancel := context.WithTimeout(ctx, s.CheckTimeout)
		err := s.keyVault.Tenant(creds).CheckToken(checkCtx)
		cancel()
		if ctx.Err() != nil {
			// Stopped, which says nothing of the connection. It's still due.
			return ctx.Err()
		}
		if err != nil {
			log.InfoContext(ctx, "a check of an Entra connection failed: no token for Key Vault", "error", err)
			outcome = vaulthealth.OfConnection(azure.ProblemOf(err))
		}
	}
	err = s.inPgxTx(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		// Before the Entra tenant's, as an Organization admin's change takes
		// them: recording an email locks the Organization too.
		if err := q.LockOrganizationForKeyShare(ctx, read.OrganizationID); err != nil {
			return fmt.Errorf("lock the Organization: %w", err)
		}
		return s.recordEntra(ctx, tx, q, read, outcome)
	})
	switch {
	case errors.Is(err, errSuperseded), errors.Is(err, pgx.ErrNoRows):
		log.DebugContext(ctx, "didn't record a check of an Entra connection that changed while it was checked", "reason", err)
		return nil
	case err != nil:
		return err
	}
	s.Metrics.Count(vaulthealth.KindEntraConnection, outcome)
	return nil
}

// recordEntra records what a check of an Entra connection's Key Vault token, as
// read before it was made, found. It fails with errSuperseded if the connection
// has another client secret by now, or another check was recorded since.
func (s *Service) recordEntra(ctx context.Context, tx pgx.Tx, q *dbq.Queries, read dbq.EntraTenant, o vaulthealth.Outcome) error {
	cur, err := q.LockEntraConnection(ctx, read.TenantID)
	if err != nil {
		return err
	}
	if cur.OrganizationID != read.OrganizationID || !bytes.Equal(cur.ClientSecretCiphertext, read.ClientSecretCiphertext) ||
		!cur.ClientSecretSetAt.Equal(read.ClientSecretSetAt) || !sameTime(cur.KeyVaultCheckedAt, read.KeyVaultCheckedAt) {
		return errSuperseded
	}
	reaches, err := q.GetEntraConnectionHealth(ctx, dbq.GetEntraConnectionHealthParams{OrganizationID: cur.OrganizationID, TenantID: cur.TenantID})
	if err != nil {
		return fmt.Errorf("read the Entra connection's health: %w", err)
	}
	at, err := q.GetClock(ctx)
	if err != nil {
		return fmt.Errorf("read the clock: %w", err)
	}
	prev := entra.HealthOf(cur, reaches.ReachesVaults)
	next := vaulthealth.Next(prev.KeyVault, o, cur.ClientSecretSetAt, at)
	if err := q.RecordEntraKeyVaultCheck(ctx, dbq.RecordEntraKeyVaultCheckParams{
		OrganizationID: cur.OrganizationID, TenantID: cur.TenantID, CheckedAt: at,
		Problem: next.Problem, FirstFailureAt: next.FirstFailure, FailingSince: next.Since,
	}); err != nil {
		return fmt.Errorf("store the check: %w", err)
	}
	if o == vaulthealth.Passed {
		if err := entra.Lift(ctx, s.jobs, tx, q, cur.OrganizationID, cur.TenantID); err != nil {
			return err
		}
	}
	emailer := entra.HealthEmailer{Recorder: s.Email.Recorder, PublicBaseURL: s.Email.PublicBaseURL}
	return emailer.Connection(ctx, tx, q, cur.OrganizationID, cur.TenantID, prev)
}

// DueEntra lists the Entra tenants, of every Organization, whose Entra
// connection's Key Vault token is due a check, longest ago first, up to
// vaulthealth.MaxPerRun of them.
func (s *Service) DueEntra(ctx context.Context) ([]uuid.UUID, error) { return s.dueEntra(ctx, nil) }

func (s *Service) dueEntra(ctx context.Context, tenantID *uuid.UUID) ([]uuid.UUID, error) {
	ids, err := s.q.ListEntraConnectionsDueKeyVaultCheck(ctx, dbq.ListEntraConnectionsDueKeyVaultCheckParams{
		TenantID: tenantID, Now: s.Now(), CheckEverySecs: vaulthealth.CheckEvery.Seconds(), RetrySecs: vaulthealth.RetryAfterFailure.Seconds(),
		RecheckFailingSecs: vaulthealth.RecheckFailingEvery.Seconds(), JustSavedSecs: vaulthealth.JustSavedFor.Seconds(), MaxRows: vaulthealth.MaxPerRun,
	})
	if err != nil {
		return nil, fmt.Errorf("list Entra connections whose Key Vault token is due a check: %w", err)
	}
	return ids, nil
}
