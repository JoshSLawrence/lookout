package httpapi_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/selfrotation"
)

// TestCleanupAndOrphansLockTheOrganizationFirst covers what self-rotation's
// cleanup, the orphan sweep and a rotation's orphan check record while an
// Organization admin removes the Entra tenant (#307). Each locks the
// Organization for key share before its rows, as the removal locks it for
// update before cascading down to them, so one waits for the other. With
// each locking its rows first, and then needing the app registration or,
// for its notification event, the Organization, Postgres aborted one of the
// two with 40P01.
//
// Each runs twice: once with the removal coming while it records, when the
// removal waits for it and it completes; and once with the removal holding
// the Organization first, when it waits for the removal, then finds its rows
// gone and records nothing it didn't do.
func TestCleanupAndOrphansLockTheOrganizationFirst(t *testing.T) {
	t.Parallel()
	type run func(ctx context.Context, r *rotators) error
	sweep := func(o *bindingsOrg) run {
		return func(ctx context.Context, r *rotators) error {
			_, err := r.bindings.SweepOrphans(ctx, o.contoso, nil)
			return err
		}
	}
	orphan := func(o *bindingsOrg) {
		o.h.plantOrphan(o.contoso, o.hr.ObjectId, o.hr.Id, "Lookout: contoso-hr-portal-client-secret "+time.Now().UTC().Format(time.DateOnly))
		o.h.ageAttempts(sweepLater)
	}
	// rotate readies a rotation of a Rotation binding of HR Portal whose
	// addPassword answer is lost.
	rotate := func(t *testing.T, o *bindingsOrg) run {
		t.Helper()
		b := o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{})
		o.h.graph.LoseNextAddPasswordAnswers(o.contoso, 1)
		wantStatus(t, o.h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/rotate", nil), http.StatusAccepted)
		return func(ctx context.Context, r *rotators) error {
			_, err := r.bindings.Rotate(ctx, b.Id)
			return err
		}
	}
	// refuse is Entra refusing to delete a client secret.
	refuse := func(context.Context, func(context.Context) error) error {
		return &azure.GraphError{Status: http.StatusForbidden, Code: "Authorization_RequestDenied", Message: "fake: refused"}
	}
	for _, tc := range []struct {
		what string
		// prepare readies the path, which run then takes. locks is the
		// query, in the transaction that records, after which the path holds
		// a row the removal's cascade needs; trigger, which the path calls
		// just before that transaction, sets the hook that starts the
		// removal holding the Organization (start).
		prepare func(t *testing.T, o *bindingsOrg) run
		locks   string
		trigger func(h *hooks, start func())
		// cascades has the removal also lock the app registrations, as its cascade does
		// first, before it waits: without it, the path finds nothing
		// locked that it needs until it commits.
		cascades bool
		// records is the audit action the path records, if any, when it
		// completes. Having waited for the removal, it records it only if
		// whenGone: an orphan's deletion, which Entra did make, is still
		// recorded; a cleanup or a report about rows gone isn't.
		records  string
		whenGone bool
	}{
		{"self-rotation cleans up a superseded client secret", func(_ *testing.T, o *bindingsOrg) run {
			id := o.h.entraSelfRotationID(o.contoso)
			o.h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
			o.h.shiftClock(160)
			o.h.mustSelfRotate(id, false, selfrotation.OutcomeRotated)
			o.h.shiftClock(185)
			return func(ctx context.Context, r *rotators) error {
				_, err := r.self.Check(ctx, id, false)
				return err
			}
		}, "ForgetSupersededConnectionSecret", func(h *hooks, start func()) {
			h.removePassword = func(ctx context.Context, remove func(context.Context) error) error {
				h.removePassword = nil
				err := remove(ctx)
				start()
				return err
			}
		}, true, "connection.cleaned_up", false},
		{"the sweep deletes an orphan", func(_ *testing.T, o *bindingsOrg) run {
			orphan(o)
			return sweep(o)
		}, "DeleteMirroredClientSecret", func(h *hooks, start func()) {
			h.removePassword = func(ctx context.Context, remove func(context.Context) error) error {
				h.removePassword = nil
				err := remove(ctx)
				start()
				return err
			}
		}, false, "client_secret.orphan_deleted", true},
		{"the sweep reports an orphan", func(_ *testing.T, o *bindingsOrg) run {
			o.h.setOrphanHandling(o.avery, api.ReportOnly)
			orphan(o)
			return sweep(o)
		}, "LockAttempt", func(h *hooks, start func()) {
			h.beforeApplication = func() { h.beforeApplication = nil; start() }
		}, false, "client_secret.orphan_reported", false},
		{"the sweep records an orphan Entra won't delete", func(_ *testing.T, o *bindingsOrg) run {
			orphan(o)
			o.h.hooks.removePassword = refuse
			return sweep(o)
		}, "ReopenAttempt", func(h *hooks, start func()) {
			h.removePassword = func(ctx context.Context, remove func(context.Context) error) error {
				h.removePassword = nil
				start()
				return refuse(ctx, remove)
			}
		}, true, "", false},
		{"a rotation deletes its orphan", rotate, "DeleteMirroredClientSecret", func(h *hooks, start func()) {
			h.removePassword = func(ctx context.Context, remove func(context.Context) error) error {
				h.removePassword = nil
				err := remove(ctx)
				start()
				return err
			}
		}, false, "client_secret.orphan_deleted", true},
		{"a rotation reports its orphan", func(t *testing.T, o *bindingsOrg) run {
			o.h.setOrphanHandling(o.avery, api.ReportOnly)
			return rotate(t, o)
		}, "LockAttempt", func(h *hooks, start func()) {
			h.beforeApplication = func() { h.beforeApplication = nil; start() }
		}, false, "client_secret.orphan_reported", false},
	} {
		t.Run(tc.what+", and the removal comes while it records", func(t *testing.T) {
			parallel(t)
			o := newBindingsOrg(t)
			h := o.h
			run := tc.prepare(t, o)
			hook := &afterQuery{name: tc.locks}
			r := newRotators(t, h, hook)
			process := dbtest.OtherProcess(t, h.pool)
			var removed *response
			var done sync.WaitGroup
			hook.once(func() {
				done.Go(func() { removed = o.removeContoso() })
				o.waitForLock(process)
			})
			err := run(t.Context(), r)
			done.Wait()
			if !hook.ran.Load() {
				t.Fatalf("it never ran %s", tc.locks)
			}
			r.noDeadlock(t, h, err)
			if removed.StatusCode != http.StatusNoContent {
				t.Fatalf("the removal: status %d\n%s", removed.StatusCode, removed.Body)
			}
			// It completed, then the removal went ahead.
			wantRecorded(t, h, tc.records, true)
		})
		t.Run(tc.what+", and the removal holds the Organization first", func(t *testing.T) {
			parallel(t)
			o := newBindingsOrg(t)
			h := o.h
			run := tc.prepare(t, o)
			r := newRotators(t, h, nil)
			process := dbtest.OtherProcess(t, h.pool)
			removal := make(chan error, 1)
			started := false
			tc.trigger(h.hooks, func() {
				started = true
				go func() { removal <- o.removeContosoHolding(process, tc.cascades) }()
				// The removal holds its locks before the path goes on.
				o.waitForOrganizationLock(process)
			})
			err := run(t.Context(), r)
			if !started {
				t.Fatal("the removal never started")
			}
			if err := <-removal; err != nil {
				t.Fatalf("the removal: %v", err)
			}
			r.noDeadlock(t, h, err)
			if n := h.count(`SELECT count(*) FROM entra_tenants WHERE tenant_id = $1`, o.contoso); n != 0 {
				t.Fatal("the Entra tenant is still there")
			}
			// What it found gone it didn't record, nor try to.
			wantRecorded(t, h, tc.records, tc.whenGone)
			if logs := r.logs.String(); strings.Contains(logs, "23503") {
				t.Errorf("it tried to record rows that were gone:\n%s", logs)
			}
		})
	}
}

// TestMirrorAndRotationWritesLockInTheRemovalsOrder covers the other
// transactions that write below an Organization while an Organization admin
// removes one of its Entra tenants (#319). The removal locks the
// Organization for update, then the Entra tenant, then cascades down to the
// tenant's app registrations and what hangs off them. A sync that wrote an
// app registration the mirror had, and then needed the tenant, deadlocked
// with it: the removal held the tenant and waited for the app registration.
//
// In each, the path runs the query named, holding what it has locked; the
// real removal then starts, through the API, and goes as far as it can. The
// path must complete, then the removal. Those that never deadlocked stay as
// guards. The sync that switches to list sync, and DropDeleted, write audit
// entries, which have no foreign key to the Organization, so they take no
// lock on it; and DropDeleted skips the app registrations the removal holds.
//
// A rotation that tracks a client secret locks its binding, then its
// attempt. The cascade from an app registration reaches its bindings before
// its attempts only because of the order of the two foreign keys' trigger
// names; with them the other way round (cascadeToAttemptsFirst), the two
// deadlocked, so a rotation locks the app registration first. A self-rotation
// that stores its client secret locks the self-rotation, then its attempt:
// the self-rotation hangs off the Entra tenant directly, and the attempt off
// an app registration, so the cascade, which deletes a level before the one
// below it, reaches the self-rotation first however the triggers are named.
func TestMirrorAndRotationWritesLockInTheRemovalsOrder(t *testing.T) {
	t.Parallel()
	type run func(ctx context.Context, r *rotators) error
	syncContoso := func(o *bindingsOrg) run {
		return func(ctx context.Context, r *rotators) error {
			_, err := r.sync.Sync(ctx, o.contoso)
			return err
		}
	}
	// rotate readies a rotation of a Rotation binding of HR Portal, whose
	// addPassword answer is lost if lost.
	rotate := func(t *testing.T, o *bindingsOrg, lost bool) run {
		t.Helper()
		b := o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{})
		if lost {
			o.h.graph.LoseNextAddPasswordAnswers(o.contoso, 1)
		}
		wantStatus(t, o.h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/rotate", nil), http.StatusAccepted)
		return func(ctx context.Context, r *rotators) error {
			_, err := r.bindings.Rotate(ctx, b.Id)
			return err
		}
	}
	// forgetDeltaLink has the next sync a full one, which writes every app
	// registration the mirror has.
	forgetDeltaLink := func(o *bindingsOrg) {
		o.h.exec(`UPDATE entra_tenants SET delta_link = NULL WHERE tenant_id = $1`, o.contoso)
	}
	for _, tc := range []struct {
		what    string
		prepare func(t *testing.T, o *bindingsOrg) run
		// locks is the query after which the removal starts: the path then
		// holds a row the removal needs.
		locks string
		// records is the audit action the path records, if any.
		records audit.Action
		// fails is whether the path fails even on its own, as a rotation
		// whose addPassword answer is lost does.
		fails bool
	}{
		{"a sync writes app registrations the mirror has", func(_ *testing.T, o *bindingsOrg) run {
			forgetDeltaLink(o)
			return syncContoso(o)
		}, "UpsertAppRegistration", "", false},
		{"the sync that switches the Entra tenant to list sync records it", func(_ *testing.T, o *bindingsOrg) run {
			forgetDeltaLink(o)
			o.h.graph.SetDeltaUnsupported(o.contoso, true)
			return syncContoso(o)
		}, "RecordSyncSucceeded", audit.EntraTenantSwitchedToListSync, false},
		{"DropDeleted drops an app registration long deleted in Entra", func(_ *testing.T, o *bindingsOrg) run {
			o.h.exec(`UPDATE app_registrations SET deleted_in_entra_at = now() - interval '31 days' WHERE id = $1`, o.hr.Id)
			return func(ctx context.Context, r *rotators) error {
				_, err := r.sync.DropDeleted(ctx)
				return err
			}
		}, "DropAppRegistrationsDeletedBefore", audit.AppRegistrationDropped, false},
		{"a rotation tracks the client secret it created", func(t *testing.T, o *bindingsOrg) run {
			return rotate(t, o, false)
		}, "StartPropagationWait", "", false},
		{"a rotation tracks the client secret it created, and the cascade reaches its attempt first", func(t *testing.T, o *bindingsOrg) run {
			o.h.cascadeToAttemptsFirst()
			return rotate(t, o, false)
		}, "StartPropagationWait", "", false},
		{"a rotation tracks the orphan it found as pending", func(t *testing.T, o *bindingsOrg) run {
			return rotate(t, o, true)
		}, "InsertPendingClientSecret", "", true},
		{"a rotation tracks the orphan it found as pending, and the cascade reaches its attempt first", func(t *testing.T, o *bindingsOrg) run {
			o.h.cascadeToAttemptsFirst()
			return rotate(t, o, true)
		}, "InsertPendingClientSecret", "", true},
		{"self-rotation stores the client secret it created", func(_ *testing.T, o *bindingsOrg) run {
			id := o.h.entraSelfRotationID(o.contoso)
			o.h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
			o.h.shiftClock(160)
			return func(ctx context.Context, r *rotators) error {
				_, err := r.self.Check(ctx, id, false)
				return err
			}
		}, "StorePendingClientSecret", "", false},
	} {
		t.Run(tc.what, func(t *testing.T) {
			parallel(t)
			o := newBindingsOrg(t)
			h := o.h
			run := tc.prepare(t, o)
			hook := &afterQuery{name: tc.locks}
			r := newRotators(t, h, hook)
			process := dbtest.OtherProcess(t, h.pool)
			var removed *response
			var done sync.WaitGroup
			hook.once(func() {
				done.Go(func() { removed = o.removeContoso() })
				o.waitForLock(process)
			})
			err := run(t.Context(), r)
			done.Wait()
			if !hook.ran.Load() {
				t.Fatalf("it never ran %s", tc.locks)
			}
			r.noDeadlock(t, h, err)
			if err != nil && !tc.fails {
				t.Errorf("the path: %v", err)
			}
			if removed.StatusCode != http.StatusNoContent {
				t.Fatalf("the removal: status %d\n%s", removed.StatusCode, removed.Body)
			}
			if tc.records != "" {
				if got := h.count(`SELECT count(*) FROM audit_entries WHERE action = $1`, string(tc.records)); got != 1 {
					t.Errorf("%d %s audit entries, want 1", got, tc.records)
				}
			}
		})
	}
}

// cascadeToAttemptsFirst has deleting an app registration cascade to its
// attempts before its Rotation bindings. Postgres fires a table's triggers in
// the order of their names, and names a foreign key's after its OID, as
// text: a database whose OIDs passed a power of ten between the migration
// that added Rotation bindings and the one that added attempts has them in
// this order.
func (h *harness) cascadeToAttemptsFirst() {
	h.t.Helper()
	if h.db == nil {
		h.t.Fatal("the harness shares another's pool, so it can't rename a trigger without changing the other's")
	}
	// Only the owner role may rename a trigger on app_registrations.
	if _, err := h.db.Owner.Exec(h.t.Context(), `DO $$
		DECLARE trigger name;
		BEGIN
			SELECT t.tgname INTO STRICT trigger FROM pg_trigger t JOIN pg_constraint c ON c.oid = t.tgconstraint
			WHERE t.tgrelid = 'app_registrations'::regclass AND t.tgfoid = '"RI_FKey_cascade_del"'::regproc
				AND c.conname = 'client_secret_attempts_app_registration_id_organization_id_fkey';
			EXECUTE format('ALTER TRIGGER %I ON app_registrations RENAME TO %I', trigger, 'RI_ConstraintTrigger_a_0');
		END $$`); err != nil {
		h.t.Fatal(err)
	}
}

// wantRecorded fails the test unless the audit log has one entry of action,
// if recorded, and none of what else the paths record.
func wantRecorded(t *testing.T, h *harness, action string, recorded bool) {
	t.Helper()
	for _, a := range []string{"connection.cleaned_up", "client_secret.orphan_reported", "client_secret.orphan_deleted"} {
		want := 0
		if a == action && recorded {
			want = 1
		}
		if got := h.count(`SELECT count(*) FROM audit_entries WHERE action = $1`, a); got != want {
			t.Errorf("%d %s audit entries, want %d", got, a, want)
		}
	}
}

// rotators are a Rotation binding rotator, a self-rotator and a syncer like
// the harness's, on a pool of their own, whose logs are kept.
type rotators struct {
	bindings *bindings.Rotator
	self     *selfrotation.Rotator
	sync     *entra.Syncer
	logs     *lockedBuffer
}

func newRotators(t *testing.T, h *harness, tracer pgx.QueryTracer) *rotators {
	t.Helper()
	cfg := h.pool.Config()
	cfg.MaxConns = 4
	if tracer != nil {
		cfg.ConnConfig.Tracer = tracer
	}
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	logs := &lockedBuffer{}
	log := slog.New(slog.NewTextHandler(logs, nil))
	graph := hookGraph{Graph: h.graph, h: h.hooks}
	b, err := bindings.NewRotator(pool, bindings.RotatorOptions{
		Keys: h.keys, Graph: graph, KeyVault: h.keyVault, Recorder: h.recorder, Jobs: h.jobs, Log: log,
	})
	if err != nil {
		t.Fatal(err)
	}
	b.Now = h.rotator.Now
	s, err := selfrotation.NewRotator(pool, selfrotation.RotatorOptions{
		Keys: h.keys, Graph: graph, KeyVault: h.keyVault, Recorder: h.recorder, Jobs: h.jobs, Log: log,
	})
	if err != nil {
		t.Fatal(err)
	}
	s.Now = h.selfRotator.Now
	s.VerifyFor, s.VerifyEvery, s.RemoveWait = 300*time.Millisecond, 50*time.Millisecond, 10*time.Millisecond
	syncer := entra.NewSyncer(pool, h.keys, graph, nil, log)
	return &rotators{bindings: b, self: s, sync: syncer, logs: logs}
}

// noDeadlock fails the test if the path, which ended with err, or what
// went through the API, such as the removal, was aborted by a deadlock.
func (r *rotators) noDeadlock(t *testing.T, h *harness, err error) {
	t.Helper()
	if err != nil && strings.Contains(err.Error(), "40P01") {
		t.Errorf("the path deadlocked: %v", err)
	}
	if logs := r.logs.String(); strings.Contains(logs, "40P01") {
		t.Errorf("the path deadlocked:\n%s", logs)
	}
	if logs := h.logs.String(); strings.Contains(logs, "40P01") {
		t.Errorf("the API deadlocked:\n%s", logs)
	}
}

// removeContoso removes the Entra tenant contoso, as an Organization admin.
func (o *bindingsOrg) removeContoso() *response {
	o.h.t.Helper()
	return o.h.call(o.avery, http.MethodDelete, "/api/v1/orgs/contoso/entra-tenants/"+o.contoso.String()+"?confirm="+url.QueryEscape(o.tenantName(o.contoso)), nil)
}

// removeContosoHolding removes the Entra tenant contoso in a transaction of
// process's, in the order the removal locks: the Organization for update
// and then, if cascades, the app registrations, as the cascade does first.
// It deletes the Entra tenant once something else waits for a lock.
func (o *bindingsOrg) removeContosoHolding(process *pgxpool.Pool, cascades bool) error {
	ctx := o.h.t.Context()
	tx, err := process.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if _, err := tx.Exec(ctx, `SET LOCAL application_name = 'removal'`); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `SELECT id FROM organizations WHERE id = $1 FOR UPDATE`, o.orgID); err != nil {
		return err
	}
	if cascades {
		if _, err := tx.Exec(ctx, `SELECT id FROM app_registrations WHERE entra_tenant_id = $1 FOR UPDATE`, o.contoso); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `SET LOCAL application_name = 'removal-locked'`); err != nil {
		return err
	}
	if err := waitForWaiter(ctx, process); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM entra_tenants WHERE organization_id = $1 AND tenant_id = $2`, o.orgID, o.contoso); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// waitForOrganizationLock waits until removeContosoHolding holds its locks.
func (o *bindingsOrg) waitForOrganizationLock(process *pgxpool.Pool) {
	o.h.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var locked bool
		if err := process.QueryRow(o.h.t.Context(), `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
			WHERE datname = current_database() AND application_name = 'removal-locked')`).Scan(&locked); err != nil {
			o.h.t.Fatal(err)
		}
		if locked {
			return
		}
		if time.Now().After(deadline) {
			o.h.t.Fatal("the removal never locked the Organization")
		}
	}
}

// waitForWaiter waits until some session waits for a lock.
func waitForWaiter(ctx context.Context, process *pgxpool.Pool) error {
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var waiting bool
		if err := process.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock')`).Scan(&waiting); err != nil {
			return err
		}
		if waiting {
			return nil
		}
		if time.Now().After(deadline) {
			return errNeverWaited
		}
	}
}

// errNeverWaited means nothing waited for the removal's locks.
var errNeverWaited = errors.New("nothing waited for the removal's locks: the path took its rows without the Organization")
