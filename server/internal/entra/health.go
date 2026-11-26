package entra

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/vaulthealth"
)

// An Entra connection's health (package vaulthealth): what its syncs find, and,
// while vaults are reached with it, its Key Vault token's checks (package
// kvconn). Organization admins are emailed once when it becomes failing, and
// once when it works again.
//
// A sync stores its own health with what else it records, and only what's
// changed: one that passes after one that passed writes nothing more than it
// did. An email that may be due is recorded after that, in a transaction of
// its own, which locks the Organization and then the Entra tenant, as an
// Organization admin's change does, so the sync never fails or waits for it.
// One that isn't recorded, as the worker stopped or the database failed, is
// recorded within the hour, from what's stored: by the next sync that fails,
// or, if it's working again, the next that passes, or by the next check of its
// Key Vault token, which is hourly while that's failing.

// Recorder records notification events in a transaction. *notify.Recorder
// implements it.
type Recorder interface {
	Record(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, e notify.Event) (uuid.UUID, error)
}

var _ Recorder = (*notify.Recorder)(nil)

// HealthEmailer records the emails about Entra connections' health.
// PublicBaseURL is LOOKOUT_PUBLIC_BASE_URL, which they link to. With no
// Recorder, it records nothing.
type HealthEmailer struct {
	Recorder      Recorder
	PublicBaseURL string
}

// HowSaved is how an Entra connection came to work again, if an Organization
// admin saved a client secret since its email that it's failing.
const HowSaved = "An Organization admin saved a new client secret."

// maxVaultNames is how many of a connection's vaults an email names.
const maxVaultNames = 5

// syncProblem is what a sync that failed with err found, as its health
// stores it.
func syncProblem(err error) string {
	switch {
	case errors.Is(err, errStopped):
		return vaulthealth.ProblemSyncStopped
	case errors.Is(err, secretbox.ErrOpen), errors.Is(err, ErrConnectionUnavailable):
		return string(azure.ProblemClientSecretUnreadable)
	}
	return string(azure.ProblemOf(err))
}

// HealthOf is what an Entra tenant's row says of its Entra connection's health.
// reachesVaults means that vaults are reached with it: its Key Vault token is
// part of its health only then.
func HealthOf(t dbq.EntraTenant, reachesVaults bool) vaulthealth.Entra {
	h := vaulthealth.Entra{
		Sync:        syncState(t.LastSyncFinishedAt, t.LastSyncProblem, t.FirstSyncFailureAt, t.SyncFailingSince),
		Permissions: permissionsState(t.WriteModeCheckedAt, t.WriteInsufficientSince),
	}
	if !reachesVaults {
		return h
	}
	h.KeyVault = vaulthealth.State{
		TestedAt: t.KeyVaultCheckedAt, Problem: t.KeyVaultProblem, FirstFailure: t.KeyVaultFirstFailureAt, Since: t.KeyVaultFailingSince,
	}
	// Its Key Vault token says nothing of the connection since: its client
	// secret was saved since, or the email that it's failing was recorded since,
	// which may have been for want of any token.
	h.Unchecked = t.KeyVaultCheckedAt == nil || t.KeyVaultCheckedAt.Before(t.ClientSecretSetAt) ||
		(t.NotifiedFailingSince != nil && t.FailingNotifiedAt != nil && t.KeyVaultCheckedAt.Before(*t.FailingNotifiedAt))
	return h
}

// permissionsState is the state of an Entra connection's permissions: failing
// since insufficientSince, if that's set. A person has to fix it, so it's
// failing at once.
func permissionsState(checked, insufficientSince *time.Time) vaulthealth.State {
	if insufficientSince == nil {
		return vaulthealth.State{TestedAt: checked}
	}
	p := vaulthealth.ProblemWriteInsufficient
	return vaulthealth.State{TestedAt: insufficientSince, Problem: &p, FirstFailure: insufficientSince, Since: insufficientSince}
}

// syncState is the state of an Entra connection's syncs, as its columns are.
func syncState(finished *time.Time, problem *string, firstFailure, since *time.Time) vaulthealth.State {
	s := vaulthealth.State{TestedAt: finished, Problem: problem, FirstFailure: firstFailure, Since: since}
	if s.TestedAt == nil && s.Problem != nil {
		// Stored by a sync, which finished.
		s.TestedAt = firstFailure
	}
	return s
}

// recordFailure records a sync that failed with syncErr, as row was read before
// it, with its health, and returns that.
func (s *Syncer) recordFailure(ctx context.Context, row dbq.GetEntraTenantForSyncRow, syncErr error) (dbq.RecordSyncFailedRow, vaulthealth.Entra, time.Time, error) {
	params := dbq.RecordSyncFailedParams{
		TenantID:        row.TenantID,
		Error:           new(describe(syncErr, s.keys, row.ClientSecretKeyVersion)),
		ForgetDeltaLink: errors.Is(syncErr, azure.ErrDeltaExpired),
		ConnectionSetAt: row.ClientSecretSetAt,
		FinishedAt:      row.LastSyncFinishedAt,
		// Its permissions' part, which the check that found it stored.
		KeepHealth: errors.Is(syncErr, errWriteInsufficient),
	}
	prev := syncState(row.LastSyncFinishedAt, row.LastSyncProblem, row.FirstSyncFailureAt, row.SyncFailingSince)
	at, err := s.q.GetClock(ctx)
	if err != nil {
		// Its health stays as it was: no other sync finished at the zero time.
		s.log.WarnContext(ctx, "couldn't read the database's clock, so a failed sync's health isn't recorded", "tenant_id", row.TenantID, "error", err)
		at, params.FinishedAt = s.Now(), &time.Time{}
	}
	next := vaulthealth.Next(prev, vaulthealth.OfSync(syncProblem(syncErr)), row.ClientSecretSetAt, at)
	params.FailedAt, params.Problem, params.FirstFailureAt, params.FailingSince = at, next.Problem, next.FirstFailure, next.Since
	rec, err := s.q.RecordSyncFailed(ctx, params)
	if err != nil {
		return dbq.RecordSyncFailedRow{}, vaulthealth.Entra{}, at, err
	}
	return rec, vaulthealth.Entra{Sync: prev}, at, nil
}

// afterFailure records the email that a failed sync, as recorded at at, makes
// due, if it may make one due.
func (s *Syncer) afterFailure(ctx context.Context, tenantID uuid.UUID, rec dbq.RecordSyncFailedRow, prev vaulthealth.Entra, at time.Time) {
	if s.Email.Recorder == nil || (rec.SyncFailingSince == nil && rec.WriteInsufficientSince == nil) || rec.NotifiedFailingSince != nil {
		return
	}
	if rec.RecoveredNotifiedAt != nil && at.Before(rec.RecoveredNotifiedAt.Add(vaulthealth.QuietAfterRecovery)) {
		// Held back: a sync after the quiet period records it.
		return
	}
	s.health(ctx, rec.OrganizationID, tenantID, prev, false)
}

// afterPass is afterFailure for a sync that passed, as recorded: if the one
// before had failed, it also asks for a check of its Key Vault token, which may
// have failed for that too.
func (s *Syncer) afterPass(ctx context.Context, tenantID uuid.UUID, rec dbq.RecordSyncSucceededRow) {
	due := s.Email.Recorder != nil && rec.NotifiedFailingSince != nil && rec.KeyVaultProblem == nil && rec.WriteInsufficientSince == nil
	recheck := rec.WasProblem != nil || due
	if !recheck {
		return
	}
	prev := vaulthealth.Entra{
		Sync:        syncState(nil, rec.WasProblem, rec.WasFirstFailureAt, rec.WasFailingSince),
		Permissions: permissionsState(nil, rec.WriteInsufficientSince),
		KeyVault: vaulthealth.State{
			TestedAt: rec.KeyVaultCheckedAt, Problem: rec.KeyVaultProblem, FirstFailure: rec.KeyVaultFirstFailureAt, Since: rec.KeyVaultFailingSince,
		},
	}
	s.health(ctx, rec.OrganizationID, tenantID, prev, recheck)
}

// health records, in a transaction of its own, the email that the Entra
// connection's health is due, if it's due one, and with recheck, asks for a check
// of its Key Vault token. What fails is logged, not returned: the next sync
// does it again.
func (s *Syncer) health(ctx context.Context, org, tenantID uuid.UUID, prev vaulthealth.Entra, recheck bool) {
	if ctx.Err() != nil {
		return
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		// As an Organization admin's change takes them: recording an email locks
		// the Organization too.
		if err := q.LockOrganizationForKeyShare(ctx, org); err != nil {
			return fmt.Errorf("lock the Organization: %w", err)
		}
		if _, err := q.LockEntraConnection(ctx, tenantID); err != nil {
			return fmt.Errorf("lock the Entra tenant: %w", err)
		}
		if recheck {
			// What its Key Vault token's last check found may be from before, so
			// it's checked again, if vaults are reached with it: one that passes
			// asks for checks of its vaults failing for want of a token (Lift).
			if err := vaulthealth.QueueEntraConnection(ctx, s.Jobs, tx, tenantID); err != nil {
				return err
			}
		}
		return s.Email.Connection(ctx, tx, q, org, tenantID, prev)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return
	}
	if err != nil {
		s.log.WarnContext(ctx, "couldn't record the email about an Entra connection's health; the next sync tries again", "tenant_id", tenantID, "error", err)
	}
}

// Lift asks, with jobs, for a check of each Registered vault reached with an
// Entra tenant's Entra connection that's failing for want of a token: the
// connection has just got a Key Vault token, so a vault still failing for a
// reason of its own is emailed about within the minute, not the hour. With no
// client, it does nothing.
func Lift(ctx context.Context, jobs *river.Client[pgx.Tx], tx pgx.Tx, q *dbq.Queries, org, tenantID uuid.UUID) error {
	if jobs == nil {
		return nil
	}
	vaults, err := q.ListVaultsFailingForEntraConnection(ctx, dbq.ListVaultsFailingForEntraConnectionParams{OrganizationID: org, EntraTenantID: tenantID})
	if err != nil {
		return fmt.Errorf("list the Registered vaults failing for want of a token: %w", err)
	}
	return vaulthealth.QueueVaults(ctx, jobs, tx, vaults...)
}

// Connection records, in tx, the email that an Entra connection's health is
// due, if it's due one (vaulthealth.Decide): it's called wherever a sync of it,
// or a check of its Key Vault token, has just been stored, after prev, with its
// Organization locked for key share. It locks the Entra tenant.
func (e HealthEmailer) Connection(ctx context.Context, tx pgx.Tx, q *dbq.Queries, org, tenantID uuid.UUID, prev vaulthealth.Entra) error {
	if e.Recorder == nil {
		return nil
	}
	t, err := q.LockEntraConnection(ctx, tenantID)
	if err != nil {
		return fmt.Errorf("lock the Entra tenant: %w", err)
	}
	if t.OrganizationID != org {
		return pgx.ErrNoRows
	}
	info, err := q.GetEntraConnectionHealth(ctx, dbq.GetEntraConnectionHealthParams{OrganizationID: org, TenantID: tenantID})
	if err != nil {
		return fmt.Errorf("read the Entra connection's health: %w", err)
	}
	at, err := q.GetClock(ctx)
	if err != nil {
		return fmt.Errorf("read the clock: %w", err)
	}
	// No vault is reached with it any more, so its Key Vault token is no part of
	// its health: what its checks found is forgotten, and if that was what it
	// was failing for, it isn't any more, though its token wasn't checked.
	dropped := !info.ReachesVaults && t.KeyVaultProblem != nil
	if dropped {
		if err := q.ClearEntraKeyVaultHealth(ctx, dbq.ClearEntraKeyVaultHealthParams{OrganizationID: org, TenantID: tenantID}); err != nil {
			return fmt.Errorf("forget the Entra connection's Key Vault token: %w", err)
		}
		prev.KeyVault = vaulthealth.State{TestedAt: t.KeyVaultCheckedAt, Problem: t.KeyVaultProblem, FirstFailure: t.KeyVaultFirstFailureAt, Since: t.KeyVaultFailingSince}
		t.KeyVaultCheckedAt, t.KeyVaultProblem, t.KeyVaultFirstFailureAt, t.KeyVaultFailingSince = nil, nil, nil, nil
	}
	health := HealthOf(t, info.ReachesVaults)
	s, part := health.At(at)
	emailed := vaulthealth.Emailed{Since: t.NotifiedFailingSince, RecoveredAt: t.RecoveredNotifiedAt}
	email := vaulthealth.Decide(s, emailed, false)
	// What it was found failing for last, for the email that it works again,
	// which may follow another check: what's just been stored, or before it.
	was, wasPart := s, part
	if !failingFor(s) {
		was, wasPart = prev.At(at)
	}
	last := deref(t.NotifiedProblem)
	if failingFor(was) {
		last = notifiedProblem(wasPart, *was.Problem)
	}
	if email == vaulthealth.NoEmail {
		if emailed.Since != nil && last != deref(t.NotifiedProblem) {
			if err := q.SetEntraConnectionNotifiedProblem(ctx, dbq.SetEntraConnectionNotifiedProblemParams{
				OrganizationID: org, TenantID: tenantID, NotifiedProblem: last,
			}); err != nil {
				return fmt.Errorf("store what the Entra connection was failing for: %w", err)
			}
		}
		return nil
	}
	use, rotations, err := useOf(ctx, q, org, tenantID)
	if err != nil {
		return err
	}
	data := notify.CheckData{
		OrganizationName: info.OrganizationName, Kind: "Entra connection", Label: "Entra tenant",
		Name: t.DisplayName, Object: "the Entra connection of " + t.DisplayName, Noun: "the connection",
		Open: "Open the Entra tenants page", URL: e.url(info.OrganizationSlug, "/entra-tenants"),
	}
	if email == vaulthealth.EmailFailing {
		cause := vaulthealth.CauseOfEntra(part, *s.Problem)
		effect := vaulthealth.EffectOnEntra(part, cause, *s.Problem, use, health.Sync.Problem == nil)
		if part == vaulthealth.PartKeyVault {
			// The Entra tenants page doesn't show it; its vaults' pages do.
			data.Open, data.URL = "Open the Key Vaults page", e.url(info.OrganizationSlug, "/key-vaults")
			rotations.Bindings, rotations.NextAt = use.VaultBindings, rotations.VaultNextAt
		}
		data.ClientID, data.Summary, data.Verdict = t.ClientID.String(), cause.Is, effect.Verdict
		failing := notify.CheckFailingData{
			CheckData: data, Stops: effect.Stops, Writes: effect.Writes, Advice: vaulthealth.EntraAdvice(part, cause, use.Vaults),
			FailingSince: *s.FailingSince(), LastRecoveredAt: emailed.HeldBack(*s.FailingSince()), Vaults: someOf(rotations.Vaults),
		}
		err = e.record(ctx, tx, org, notify.KindCheckFailing, rotations.failing(failing, at))
	} else {
		how, problem := "", ""
		var cause vaulthealth.Cause
		if wasPart, problem = parseNotifiedProblem(last); problem != "" {
			cause = vaulthealth.CauseOfEntra(wasPart, problem)
			if t.ClientSecretSetAt.After(*emailed.Since) {
				how = HowSaved
			}
		}
		// Otherwise another Lookout's sync stored what it found.
		effect := vaulthealth.EffectOnEntra(wasPart, cause, problem, use, true)
		data.Summary, data.Verdict = cause.Was, effect.Recovered
		recovered := notify.CheckRecoveredData{
			CheckData: data, FailingSince: *emailed.Since, RecoveredAt: at, How: how, Resume: effect.Resume,
		}
		if dropped && wasPart == vaulthealth.PartKeyVault {
			// Its token wasn't checked: it's no part of its health any more.
			recovered.NoVaults, recovered.Verdict, recovered.How, recovered.Resume = true, "No vault needs its token", "", ""
		}
		err = e.record(ctx, tx, org, notify.KindCheckRecovered, recovered)
	}
	if err != nil {
		return err
	}
	after := emailed.After(email, s)
	var notified *string
	var notifiedAt *time.Time
	if email == vaulthealth.EmailFailing {
		notified, notifiedAt = &last, &at
	}
	if err := q.SetEntraConnectionEmailed(ctx, dbq.SetEntraConnectionEmailedParams{
		OrganizationID: org, TenantID: tenantID, NotifiedFailingSince: after.Since, RecoveredNotifiedAt: after.RecoveredAt,
		NotifiedProblem: notified, FailingNotifiedAt: notifiedAt,
	}); err != nil {
		return fmt.Errorf("store that the Entra connection's health was emailed: %w", err)
	}
	return nil
}

func (e HealthEmailer) record(ctx context.Context, tx pgx.Tx, org uuid.UUID, kind notify.Kind, data any) error {
	_, err := e.Recorder.Record(ctx, tx, org, notify.Event{Kind: kind, OrganizationAdmins: true, Data: data})
	return err
}

// url is the address of a page of the Organization with this slug, or "" if
// Lookout doesn't know its own.
func (e HealthEmailer) url(slug, page string) string {
	if e.PublicBaseURL == "" {
		return ""
	}
	return e.PublicBaseURL + "/o/" + slug + page
}

// rotations are the Rotation bindings that use an Entra connection, and the
// vaults reached with it.
type rotations struct {
	Bindings int
	// NextAt is when the first of them is due to rotate, and VaultNextAt of those
	// on its vaults, or nil if none is.
	NextAt, VaultNextAt *time.Time
	Vaults              []string
}

// useOf is what uses an Entra tenant's Entra connection.
func useOf(ctx context.Context, q *dbq.Queries, org, tenantID uuid.UUID) (vaulthealth.EntraUse, rotations, error) {
	threshold, err := builtinThresholdDays()
	if err != nil {
		return vaulthealth.EntraUse{}, rotations{}, err
	}
	row, err := q.CountRotationsUsingEntraConnection(ctx, dbq.CountRotationsUsingEntraConnectionParams{
		OrganizationID: org, TenantID: tenantID, BuiltinThresholdDays: threshold,
	})
	if err != nil {
		return vaulthealth.EntraUse{}, rotations{}, fmt.Errorf("count the Rotation bindings: %w", err)
	}
	names, err := q.ListRegisteredVaultsUsingTenant(ctx, dbq.ListRegisteredVaultsUsingTenantParams{OrganizationID: org, EntraTenantID: tenantID})
	if err != nil {
		return vaulthealth.EntraUse{}, rotations{}, fmt.Errorf("list the Registered vaults reached with the Entra connection: %w", err)
	}
	r := rotations{Bindings: int(row.Bindings), Vaults: names}
	if !row.NextRotationAt.IsZero() {
		r.NextAt = &row.NextRotationAt
	}
	if !row.VaultNextRotationAt.IsZero() {
		r.VaultNextAt = &row.VaultNextRotationAt
	}
	return vaulthealth.EntraUse{
		Vaults: len(names), Bindings: int(row.Bindings), VaultBindings: int(row.VaultBindings), Unregistered: int(row.Unregistered),
	}, r, nil
}

// failing is d, with the Rotation bindings as they are at at.
func (r rotations) failing(d notify.CheckFailingData, at time.Time) notify.CheckFailingData {
	d.Bindings = r.Bindings
	if r.Bindings > 0 && r.NextAt != nil {
		d.RotationDue = !r.NextAt.After(at)
		if !d.RotationDue {
			d.NextRotationAt = r.NextAt
		}
	}
	return d
}

// someOf is the first few of some vaults' names.
func someOf(names []string) string {
	if len(names) <= maxVaultNames {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(names[:maxVaultNames], ", "), len(names)-maxVaultNames)
}

// failingFor reports whether s has a problem that it was found to have, rather
// than its Key Vault token not being checked.
func failingFor(s vaulthealth.State) bool {
	return s.Problem != nil && (s.FailingSince() != nil || s.FirstFailure != nil)
}

// notifiedParts are the parts of an Entra connection's health, as
// notified_problem names them.
var notifiedParts = map[vaulthealth.EntraPart]string{
	vaulthealth.PartSync: "sync", vaulthealth.PartKeyVault: "key_vault", vaulthealth.PartPermissions: "permissions",
}

// notifiedProblem is a part's problem, as notified_problem stores it.
func notifiedProblem(part vaulthealth.EntraPart, problem string) string {
	return notifiedParts[part] + ":" + problem
}

// parseNotifiedProblem is the part and problem notified_problem says, or its
// syncs and "".
func parseNotifiedProblem(s string) (vaulthealth.EntraPart, string) {
	for part, name := range notifiedParts {
		if p, ok := strings.CutPrefix(s, name+":"); ok {
			return part, p
		}
	}
	return vaulthealth.PartSync, ""
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
