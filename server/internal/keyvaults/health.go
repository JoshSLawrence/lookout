package keyvaults

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
	"github.com/JoshSLawrence/lookout-v3/server/internal/vaultcreds"
	"github.com/JoshSLawrence/lookout-v3/server/internal/vaulthealth"
)

// Checks of a Registered vault's health, by an Organization admin's Test and
// the worker's CheckVault, which record what they find alike. They're
// observations, so they aren't audited.

// errSuperseded means that another check was recorded while a scheduled one was
// made, so the scheduled one isn't.
var errSuperseded = errors.New("another check was recorded meanwhile")

// Test checks a Registered vault with its connection, and stores what it
// found. Only Organization admins can.
func (s *Service) Test(ctx context.Context, m tenancy.Membership, id uuid.UUID) (TestResult, error) {
	if !m.IsAdmin() {
		return TestResult{}, tenancy.ErrForbidden
	}
	read, err := s.q.GetRegisteredVaultHealth(ctx, dbq.GetRegisteredVaultHealthParams{OrganizationID: m.OrgID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return TestResult{}, tenancy.ErrNotFound
	}
	if err != nil {
		return TestResult{}, fmt.Errorf("read the Registered vault: %w", err)
	}
	if err := s.allowTest(id); err != nil {
		return TestResult{}, err
	}
	conn, checkErr := s.checkRegistered(ctx, id, read)
	outcome, advice, ok := outcomeOf(checkErr)
	switch {
	case errors.Is(checkErr, vaultcreds.ErrNotFound):
		return TestResult{}, tenancy.ErrNotFound
	case !ok:
		return TestResult{}, checkErr
	}
	res := TestResult{OK: outcome == vaulthealth.Passed, Problem: azure.KeyVaultProblem(outcome.Problem), Message: passedMessage}
	if !res.OK {
		res.Message = advice
	}
	err = s.inPgxTx(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		if err := tenancy.LockAsAdmin(ctx, q, m); err != nil {
			return err
		}
		var err error
		res.TestedAt, err = s.record(ctx, tx, q, id, read, conn, outcome, false)
		return err
	})
	if err != nil {
		return TestResult{}, err
	}
	s.Metrics.Count(vaulthealth.KindVault, outcome)
	if errors.Is(checkErr, ErrVaultNotAllowed) {
		// Recorded, but nothing that a test of the vault found.
		return TestResult{}, checkErr
	}
	return res, nil
}

// CheckVault checks a Registered vault for the worker, and records what it
// found, unless Lookout recorded another check, or the vault's connection
// changed, meanwhile. With ifDue, it does nothing unless the vault is due a
// check. One that's gone is nothing to check.
func (s *Service) CheckVault(ctx context.Context, id uuid.UUID, ifDue bool) error {
	org, err := s.q.GetRegisteredVaultOrganization(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the Registered vault: %w", err)
	}
	if ifDue {
		due, err := s.due(ctx, &id)
		if err != nil || len(due) == 0 {
			return err
		}
	}
	read, err := s.q.GetRegisteredVaultHealth(ctx, dbq.GetRegisteredVaultHealthParams{OrganizationID: org, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the Registered vault: %w", err)
	}
	log := s.log.With("organization_id", org, "registered_vault_id", id)
	outcome, err := s.checkAndRecord(ctx, id, read)
	if errors.Is(err, errSuperseded) && vaulthealth.NoToken(outcome.Problem) {
		// Its connection may have been given a working client secret, and
		// the vault's check, which that asks for, was this one.
		// So it's made again, as it would be.
		read, err = s.q.GetRegisteredVaultHealth(ctx, dbq.GetRegisteredVaultHealthParams{OrganizationID: org, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read the Registered vault: %w", err)
		}
		outcome, err = s.checkAndRecord(ctx, id, read)
	}
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, vaultcreds.ErrNotFound), errors.Is(err, errSuperseded), errors.Is(err, ErrConnectionChanged), errors.Is(err, tenancy.ErrNotFound):
		log.DebugContext(ctx, "didn't record a check of a vault that changed while it was checked", "reason", err)
		return nil
	case err != nil:
		return err
	}
	s.Metrics.Count(vaulthealth.KindVault, outcome)
	if outcome == vaulthealth.Passed {
		log.DebugContext(ctx, "a check of a vault passed")
	}
	return nil
}

// checkAndRecord makes a scheduled check of a vault, as read, and records what
// it found, unless ctx ended, which says nothing of the vault.
func (s *Service) checkAndRecord(ctx context.Context, id uuid.UUID, read dbq.GetRegisteredVaultHealthRow) (vaulthealth.Outcome, error) {
	conn, err := s.checkRegistered(ctx, id, read)
	if ctx.Err() != nil {
		return vaulthealth.Outcome{}, ctx.Err()
	}
	outcome, _, ok := outcomeOf(err)
	if !ok {
		return outcome, err
	}
	return outcome, s.inPgxTx(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		// Before the vault's, as an Organization admin's Test takes them:
		// recording an email locks the Organization too.
		if err := q.LockOrganizationForKeyShare(ctx, read.OrganizationID); err != nil {
			return fmt.Errorf("lock the Organization: %w", err)
		}
		_, err := s.record(ctx, tx, q, id, read, conn, outcome, true)
		return err
	})
}

// DueVaults lists the Registered vaults, of every Organization, that are due a
// check, longest ago first, up to vaulthealth.MaxPerRun of them.
func (s *Service) DueVaults(ctx context.Context) ([]uuid.UUID, error) {
	return s.due(ctx, nil)
}

// due is DueVaults, of only the vault with this ID if it isn't nil.
func (s *Service) due(ctx context.Context, id *uuid.UUID) ([]uuid.UUID, error) {
	ids, err := s.q.ListRegisteredVaultsDueCheck(ctx, dbq.ListRegisteredVaultsDueCheckParams{
		ID: id, Now: s.Now(), CheckEverySecs: vaulthealth.CheckEvery.Seconds(), RetrySecs: vaulthealth.RetryAfterFailure.Seconds(),
		RecheckFailingSecs: vaulthealth.RecheckFailingEvery.Seconds(), JustSavedSecs: vaulthealth.JustSavedFor.Seconds(), MaxRows: vaulthealth.MaxPerRun,
	})
	if err != nil {
		return nil, fmt.Errorf("list Registered vaults due a check: %w", err)
	}
	return ids, nil
}

// checkRegistered checks a Registered vault, as read, with its connection,
// which it returns. It fails as check does, or with ErrVaultNotAllowed.
func (s *Service) checkRegistered(ctx context.Context, id uuid.UUID, read dbq.GetRegisteredVaultHealthRow) (vaultcreds.Connection, error) {
	uri, err := s.allowed(read.VaultUri)
	if err != nil {
		s.log.WarnContext(ctx, "couldn't check a vault whose URI Lookout no longer allows: check LOOKOUT_KEY_VAULT_EXTRA_SUFFIXES",
			"organization_id", read.OrganizationID, "registered_vault_id", id, "error", err)
		conn := vaultcreds.Connection{ClientID: read.ClientID}
		if ref := vaultcreds.RefOf(read.EntraTenantID, read.KeyVaultConnectionID); ref != nil {
			conn.Ref = *ref
		}
		return conn, err
	}
	return s.check(ctx, vaultcreds.Target{OrganizationID: read.OrganizationID, RegisteredVaultID: &id}, uri)
}

// outcomeOf is what a check that ended with err found, and what to do about it.
// ok is false if err says nothing of the vault.
func outcomeOf(err error) (o vaulthealth.Outcome, advice string, ok bool) {
	if err == nil {
		return vaulthealth.Passed, "", true
	}
	if errors.Is(err, ErrVaultNotAllowed) {
		return vaulthealth.OfVault(vaulthealth.ProblemNotAllowed, ""), NotAllowedAdvice, true
	}
	if failed, is := errors.AsType[*CheckError](err); is {
		return vaulthealth.OfVault(failed.Problem, failed.Connection), failed.Advice, true
	}
	return vaulthealth.Outcome{}, "", false
}

// record records what a check of a vault, as read before it was made, found
// with conn, and returns when. It fails with ErrConnectionChanged if conn isn't
// the vault's connection any more, or it has another client ID, and, for a
// scheduled check, with errSuperseded if another was recorded since, or the
// connection it got no token with has a new client secret, or, a Key Vault
// connection, was checked since.
//
// A vault that has just come to get no token with a Key Vault connection's client
// secret, or to be failing for that, has that checked too, so that one dead
// connection is listed once, and not as each of its vaults. Only when it has
// just: a connection that passes has its failing vaults checked again (package
// kvconn), and one whose vaults refuse its token must not go round and round.
//
// The email that the vault's health is due, if any, is recorded with it.
func (s *Service) record(ctx context.Context, tx pgx.Tx, q *dbq.Queries, id uuid.UUID, read dbq.GetRegisteredVaultHealthRow,
	conn vaultcreds.Connection, o vaulthealth.Outcome, scheduled bool,
) (time.Time, error) {
	cur, err := q.GetRegisteredVaultHealthForUpdate(ctx, dbq.GetRegisteredVaultHealthForUpdateParams{OrganizationID: read.OrganizationID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, tenancy.ErrNotFound
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("lock the Registered vault: %w", err)
	}
	if !vaultcreds.SameRef(vaultcreds.RefOf(cur.EntraTenantID, cur.KeyVaultConnectionID), &conn.Ref) || cur.ClientID != conn.ClientID {
		return time.Time{}, ErrConnectionChanged
	}
	overlapped := !sameTime(cur.LastTestedAt, read.LastTestedAt)
	// Its connection was given a client secret meanwhile, or, for a Key Vault
	// connection, checked, as a self-rotation's switch is, so what it got no
	// token with may be gone.
	renewed := vaulthealth.NoToken(o.Problem) &&
		(!cur.ClientSecretSetAt.Equal(read.ClientSecretSetAt) || !sameTime(cur.ConnectionCheckedAt, read.ConnectionCheckedAt))
	if scheduled && (overlapped || renewed) {
		return time.Time{}, errSuperseded
	}
	at, err := q.GetClock(ctx)
	if err != nil {
		return time.Time{}, fmt.Errorf("read the clock: %w", err)
	}
	prev := vaulthealth.OfRow(cur.LastTestedAt, cur.LastTestedClientID, cur.ClientID, cur.LastTestProblem, cur.FirstFailureAt, cur.FailingSince)
	next := vaulthealth.Next(prev, o, cur.ClientSecretSetAt, at)
	asked := connectionDoubted(cur, prev, next)
	if err := q.RecordRegisteredVaultTest(ctx, dbq.RecordRegisteredVaultTestParams{
		OrganizationID: cur.OrganizationID, ID: id, ClientID: conn.ClientID, TestedAt: at,
		Problem: next.Problem, FirstFailureAt: next.FirstFailure, FailingSince: next.Since, ConnectionCheckAskedAt: asked,
	}); err != nil {
		return time.Time{}, fmt.Errorf("store the test: %w", err)
	}
	// Asked for just now, or 10 minutes ago, and not made since, as when the
	// worker that was making it stopped: the vault's email waits for it.
	if cur.KeyVaultConnectionID != nil && asked != nil && (asked.Equal(at) ||
		(!at.Before(asked.Add(vaulthealth.RetryAfterFailure)) && (cur.ConnectionCheckedAt == nil || cur.ConnectionCheckedAt.Before(*asked)))) {
		if err := vaulthealth.QueueConnection(ctx, s.jobs, tx, *cur.KeyVaultConnectionID); err != nil {
			return time.Time{}, err
		}
	}
	return at, s.email(ctx, tx, q, cur.OrganizationID, id, prev, "")
}

// connectionDoubted is when a check of a vault, next, after prev, or the one
// that first did, doubted its connection: as it came to get no token that the
// vault accepts with the connection's client secret, or to be failing for that.
// It's nil if it got one.
func connectionDoubted(cur dbq.GetRegisteredVaultHealthForUpdateRow, prev, next vaulthealth.State) *time.Time {
	if next.Problem == nil || !vaulthealth.NoToken(*next.Problem) {
		return nil
	}
	justNoToken := prev.Problem == nil || !vaulthealth.NoToken(*prev.Problem) || prev.TestedAt.Before(cur.ClientSecretSetAt)
	justFailing := next.FailingSince() != nil && prev.FailingSince() == nil
	switch {
	case justNoToken || justFailing:
		return next.TestedAt
	case cur.ConnectionCheckAskedAt != nil:
		return cur.ConnectionCheckAskedAt
	case prev.FirstFailure != nil:
		// Stored by a Lookout from before it was.
		return prev.FirstFailure
	}
	return next.TestedAt
}

func sameTime(a, b *time.Time) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && a.Equal(*b))
}
