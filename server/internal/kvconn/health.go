package kvconn

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
	"github.com/JoshSLawrence/lookout-v3/server/internal/vaulthealth"
)

// Checks of a Key Vault connection's health, by an Organization admin's Test
// and the worker's Check, which record what they find alike. They're
// observations, so they aren't audited.

// TestResult is what Test connection found.
type TestResult struct {
	// OK means Entra gave the connection a token for Key Vault.
	OK bool
	// Problem is why not, when OK is false.
	Problem azure.ConnectionProblem
	// Message says what was found and, if something's wrong, what to do.
	Message  string
	TestedAt time.Time
}

const passedMessage = "The connection works: Lookout got a Key Vault token with it. Test each vault to check its role there."

// errSuperseded means that another check was recorded, or the client secret
// changed, while one was made, so it isn't recorded.
var errSuperseded = errors.New("the connection was checked again, or its client secret changed, meanwhile")

// Test gets a token for Key Vault with a Key Vault connection, which is all
// that can be known without a vault, and stores what it found, unless the client
// secret changed meanwhile. Only Organization admins can, and no sooner than
// TestInterval after the connection's last check, or past the Organization's
// budget, with a *RateLimitedError.
func (s *Service) Test(ctx context.Context, m tenancy.Membership, id uuid.UUID) (TestResult, error) {
	if !m.IsAdmin() {
		return TestResult{}, tenancy.ErrForbidden
	}
	read, err := s.q.GetKeyVaultConnection(ctx, dbq.GetKeyVaultConnectionParams{OrganizationID: m.OrgID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return TestResult{}, tenancy.ErrNotFound
	}
	if err != nil {
		return TestResult{}, fmt.Errorf("read the Key Vault connection: %w", err)
	}
	if err := s.allowCheck(ctx, m, &id); err != nil {
		return TestResult{}, err
	}
	res, err := s.check(ctx, read)
	if err != nil {
		return TestResult{}, err
	}
	outcome := res.outcome()
	err = s.inPgxTx(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		if err := tenancy.LockAsAdmin(ctx, q, m); err != nil {
			return err
		}
		var err error
		res.TestedAt, err = s.record(ctx, tx, q, read, outcome, false)
		return err
	})
	if errors.Is(err, errSuperseded) {
		res.TestedAt = s.Now()
		return res, nil
	}
	if err != nil {
		return TestResult{}, err
	}
	s.Metrics.Count(vaulthealth.KindConnection, outcome)
	return res, nil
}

// Check checks a Key Vault connection for the worker, and records what it found,
// unless Lookout recorded another check, or its client secret changed,
// meanwhile. With ifDue, it does nothing unless the connection is due a check.
// One that's gone is nothing to check. It isn't limited as Test is, which stops
// people trying client secrets: these are saved.
func (s *Service) Check(ctx context.Context, id uuid.UUID, ifDue bool) error {
	org, err := s.q.GetKeyVaultConnectionOrganization(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the Key Vault connection: %w", err)
	}
	if ifDue {
		due, err := s.due(ctx, &id)
		if err != nil || len(due) == 0 {
			return err
		}
	}
	read, err := s.q.GetKeyVaultConnection(ctx, dbq.GetKeyVaultConnectionParams{OrganizationID: org, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the Key Vault connection: %w", err)
	}
	log := s.log.With("organization_id", org, "key_vault_connection_id", id)
	res, err := s.check(ctx, read)
	if ctx.Err() != nil {
		// Stopped, which says nothing of the connection. It's still due.
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	outcome := res.outcome()
	err = s.inPgxTx(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		// Before the connection's, as an Organization admin's Test takes them:
		// recording an email locks the Organization too.
		if err := q.LockOrganizationForKeyShare(ctx, org); err != nil {
			return fmt.Errorf("lock the Organization: %w", err)
		}
		_, err := s.record(ctx, tx, q, read, outcome, true)
		return err
	})
	switch {
	case errors.Is(err, errSuperseded), errors.Is(err, tenancy.ErrNotFound):
		log.DebugContext(ctx, "didn't record a check of a Key Vault connection that changed while it was checked", "reason", err)
		return nil
	case err != nil:
		return err
	}
	s.Metrics.Count(vaulthealth.KindConnection, outcome)
	if res.OK {
		log.DebugContext(ctx, "a check of a Key Vault connection passed")
	}
	return nil
}

// Due lists the Key Vault connections, of every Organization, that are due a
// check, longest ago first, up to vaulthealth.MaxPerRun of them.
func (s *Service) Due(ctx context.Context) ([]uuid.UUID, error) { return s.due(ctx, nil) }

// due is Due, of only the connection with this ID if it isn't nil.
func (s *Service) due(ctx context.Context, id *uuid.UUID) ([]uuid.UUID, error) {
	ids, err := s.q.ListKeyVaultConnectionsDueCheck(ctx, dbq.ListKeyVaultConnectionsDueCheckParams{
		ID: id, Now: s.Now(), CheckEverySecs: vaulthealth.CheckEvery.Seconds(), RetrySecs: vaulthealth.RetryAfterFailure.Seconds(),
		RecheckFailingSecs: vaulthealth.RecheckFailingEvery.Seconds(), JustSavedSecs: vaulthealth.JustSavedFor.Seconds(), MaxRows: vaulthealth.MaxPerRun,
	})
	if err != nil {
		return nil, fmt.Errorf("list Key Vault connections due a check: %w", err)
	}
	return ids, nil
}

// check gets a new token for Key Vault with the connection's current client
// secret, never its previous one. Whatever it finds is a result, not an error.
func (s *Service) check(ctx context.Context, read dbq.KeyVaultConnection) (TestResult, error) {
	creds, err := OpenCredentials(s.q, s.keys, read.ID, read.TenantID, read.ClientID, read.ClientSecretKeyVersion, read.ClientSecretCiphertext)
	if errors.Is(err, entra.ErrConnectionUnavailable) {
		s.log.WarnContext(ctx, "couldn't check a Key Vault connection: can't decrypt its client secret", "key_vault_connection_id", read.ID,
			"key_version", read.ClientSecretKeyVersion, "error", err)
		return TestResult{Problem: azure.ProblemClientSecretUnreadable, Message: UnreadableAdvice(s.keys, read.ClientSecretKeyVersion, err)}, nil
	}
	if err != nil {
		return TestResult{}, err
	}
	if read.ClientSecretUnreadableAt != nil {
		if err := ClearUnreadable(ctx, s.q, read.ID, read.ClientSecretKeyVersion, read.ClientSecretCiphertext); err != nil {
			return TestResult{}, err
		}
	}
	checkCtx, cancel := context.WithTimeout(ctx, s.CheckTimeout)
	defer cancel()
	if err := s.keyVault.Tenant(creds).CheckToken(checkCtx); err != nil {
		s.log.InfoContext(ctx, "a check of a Key Vault connection failed: no token for Key Vault", "key_vault_connection_id", read.ID, "error", err)
		p := azure.ProblemOf(err)
		return TestResult{Problem: p, Message: p.KeyVaultAdvice()}, nil
	}
	return TestResult{OK: true, Message: passedMessage}, nil
}

// outcome is the result, as it's recorded.
func (r TestResult) outcome() vaulthealth.Outcome {
	if r.OK {
		return vaulthealth.Passed
	}
	return vaulthealth.OfConnection(r.Problem)
}

// record records what a check of a connection, as read before it was made,
// found, and returns when. It fails with errSuperseded if the connection has
// another client secret by now, or, for a scheduled check, if another check was
// recorded since.
func (s *Service) record(ctx context.Context, tx pgx.Tx, q *dbq.Queries, read dbq.KeyVaultConnection, o vaulthealth.Outcome, scheduled bool) (time.Time, error) {
	cur, err := q.GetKeyVaultConnectionForUpdate(ctx, dbq.GetKeyVaultConnectionForUpdateParams{OrganizationID: read.OrganizationID, ID: read.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, tenancy.ErrNotFound
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("lock the Key Vault connection: %w", err)
	}
	overlapped := !sameTime(cur.LastCheckedAt, read.LastCheckedAt)
	if !bytes.Equal(cur.ClientSecretCiphertext, read.ClientSecretCiphertext) || (overlapped && scheduled) {
		return time.Time{}, errSuperseded
	}
	at, err := q.GetClock(ctx)
	if err != nil {
		return time.Time{}, fmt.Errorf("read the clock: %w", err)
	}
	prev := StateOf(cur)
	next := vaulthealth.Next(prev, o, cur.ClientSecretSetAt, at)
	if err := q.RecordKeyVaultConnectionCheck(ctx, dbq.RecordKeyVaultConnectionCheckParams{
		OrganizationID: read.OrganizationID, ID: read.ID, CheckedAt: at,
		Problem: next.Problem, FirstFailureAt: next.FirstFailure, FailingSince: next.Since,
	}); err != nil {
		return time.Time{}, fmt.Errorf("store the check: %w", err)
	}
	if o == vaulthealth.Passed {
		if err := Lift(ctx, s.jobs, tx, q, read.OrganizationID, read.ID); err != nil {
			return time.Time{}, err
		}
	}
	return at, s.Email.Connection(ctx, tx, q, read.OrganizationID, read.ID, prev, "")
}

// StateOf is what a Key Vault connection's row says of its last check.
func StateOf(k dbq.KeyVaultConnection) vaulthealth.State {
	return vaulthealth.State{TestedAt: k.LastCheckedAt, Problem: k.LastCheckProblem, FirstFailure: k.FirstFailureAt, Since: k.FailingSince}
}

// Lift asks, with jobs, for a check of each Registered vault that's failing for
// want of a token from a Key Vault connection, which has just got one: otherwise
// they'd show as failing for up to an hour more. With no client, it does nothing.
func Lift(ctx context.Context, jobs *river.Client[pgx.Tx], tx pgx.Tx, q *dbq.Queries, org, id uuid.UUID) error {
	if jobs == nil {
		return nil
	}
	vaults, err := q.ListVaultsFailingForConnection(ctx, dbq.ListVaultsFailingForConnectionParams{OrganizationID: org, KeyVaultConnectionID: id})
	if err != nil {
		return fmt.Errorf("list the Registered vaults failing for want of a token: %w", err)
	}
	return vaulthealth.QueueVaults(ctx, jobs, tx, vaults...)
}

func sameTime(a, b *time.Time) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && a.Equal(*b))
}
