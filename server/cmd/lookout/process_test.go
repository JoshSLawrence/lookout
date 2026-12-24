package main

import (
	"bytes"
	"context"
	"io/fs"
	"log"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/worker"
)

// syncBuffer is a bytes.Buffer that the worker writes to while a test reads it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// eventually waits up to d for done, failing with what it was waiting for.
func eventually(t *testing.T, d time.Duration, what string, logs *syncBuffer, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(d); !done(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("waited %s for %s\n%s", d, what, logs.String())
		}
	}
}

// TestWorkerStopsOnSIGTERM sends SIGTERM to `lookout worker`, in fake mode,
// while a rotation waits to write to Key Vault: the test of the wiring from the
// signal to the exit code. The signal ends the wait at once, so the worker
// exits 0 well within its stop timeout, before River would have cancelled the
// rotation (worker.SoftStopTimeout); meanwhile its ops server still answers,
// and /readyz says it's stopping. The binding counts no failure, holds no
// lease, and its job is due again, with no attempt counted.
//
// The worker runs in this process, as start, which main runs, and the signal
// goes to this process, as Docker and Kubernetes send it. So the test doesn't
// run in parallel: nothing else of this package's runs meanwhile that the
// signal could stop.
//
// It's safe only while nothing else in this test binary takes SIGTERM: a
// TestMain that calls dbtest.Main, for one, would drop every test database
// and exit 1 on it. So it refuses to run if this package has a TestMain.
func TestWorkerStopsOnSIGTERM(t *testing.T) {
	noOtherSignalHandler(t)
	was := log.Writer()
	t.Cleanup(func() { log.SetOutput(was) })
	pool := dbtest.Pool(t)
	ctx := t.Context()
	env := map[string]string{
		config.EnvDatabaseURL:      pool.Config().ConnString(),
		config.EnvAzure:            string(config.AzureFake),
		config.EnvWorkerListenAddr: "127.0.0.1:0",
		config.EnvPropagationWait:  "10m",
	}
	cfg, err := config.LoadWorker(func(name string) string { return env[name] })
	if err != nil {
		t.Fatal(err)
	}
	contoso, _ := seedTenants(t, pool, cfg.MasterKey, false)

	logs := &syncBuffer{}
	// exited is closed once start has returned, with its exit code.
	exited := make(chan struct{})
	code := -1
	go func() {
		defer close(exited)
		code = start([]string{"worker"}, func(name string) string { return env[name] }, logs, logs)
	}()
	signalled := false
	t.Cleanup(func() {
		select {
		case <-exited:
			return
		default:
		}
		// The test failed before it stopped the worker: stop it, as start
		// still takes the signal.
		t.Logf("stopping the worker, which is still running:\n%s", logs.String())
		if !signalled {
			_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
		}
		<-exited
	})

	// The worker syncs the Entra tenant on start. A Team claims one of its app
	// registrations, with a binding to an unregistered vault.
	var appID uuid.UUID
	eventually(t, time.Minute, "the worker to sync "+contoso.DisplayName, logs, func() bool {
		err := pool.QueryRow(ctx, `SELECT id FROM app_registration_view WHERE entra_tenant_id = $1 AND write_access
			AND NOT is_entra_connection ORDER BY display_name LIMIT 1`, contoso.TenantID).Scan(&appID)
		return err == nil
	})
	var bindingID uuid.UUID
	if err := pool.QueryRow(ctx, `WITH a AS (SELECT id, organization_id, (SELECT id FROM accounts LIMIT 1) AS account_id FROM app_registrations WHERE id = $1),
		m AS (INSERT INTO organization_members (organization_id, account_id, role) SELECT organization_id, account_id, 'admin' FROM a RETURNING account_id),
		t AS (INSERT INTO teams (organization_id, name, created_by) SELECT organization_id, 'Payments', account_id FROM a RETURNING id, organization_id),
		o AS (INSERT INTO team_members (team_id, organization_id, account_id, role) SELECT t.id, t.organization_id, m.account_id, 'owner' FROM t, m),
		c AS (INSERT INTO claims (app_registration_id, organization_id, team_id, method) SELECT $1, organization_id, id, 'organization_admin' FROM t)
		INSERT INTO rotation_bindings (organization_id, app_registration_id, vault_uri, key_vault_secret_name, rotation_requested_at,
			lifetime_days, heads_up_offset_days, rotation_threshold_days, deletion_warning_offset_days, grace_period_days)
		SELECT organization_id, id, 'https://contoso-payments.vault.azure.net/', 'payments-api', now(), 180, 40, 30, 15, 0 FROM a RETURNING id`, appID).Scan(&bindingID); err != nil {
		t.Fatal(err)
	}
	jobs, err := river.NewClient(riverpgxv5.New(pool), &river.Config{})
	if err != nil {
		t.Fatal(err)
	}
	rotate := func() {
		t.Helper()
		if _, err := jobs.Insert(ctx, bindings.RotateArgs{BindingID: bindingID}, nil); err != nil {
			t.Fatal(err)
		}
	}
	// The Key Vault secret has no version yet, so the first rotation writes at
	// once. The second waits.
	rotate()
	eventually(t, 30*time.Second, "the first rotation", logs, func() bool {
		return countRows(t, pool, `SELECT count(*) FROM rotation_bindings WHERE id = $1 AND last_rotated_at IS NOT NULL AND rotation_lease IS NULL`, bindingID) == 1 &&
			// Until then, River takes another for the same one.
			countRows(t, pool, `SELECT count(*) FROM river_job WHERE kind = $1 AND state <> 'completed'`, bindings.RotateArgs{}.Kind()) == 0
	})
	if _, err := pool.Exec(ctx, `UPDATE rotation_bindings SET rotation_requested_at = now() WHERE id = $1`, bindingID); err != nil {
		t.Fatal(err)
	}
	rotate()
	eventually(t, 30*time.Second, "the second rotation to wait", logs, func() bool {
		return countRows(t, pool, `SELECT count(*) FROM rotation_bindings WHERE id = $1 AND rotation_writes_at > now()`, bindingID) == 1
	})
	m := regexp.MustCompile(`"msg":"listening",.*"addr":"(127\.0\.0\.1:\d+)"`).FindStringSubmatch(logs.String())
	if m == nil {
		t.Fatalf("the worker didn't say where its ops server listens\n%s", logs.String())
	}
	ops := "http://" + m[1]

	// Holding the binding's row holds the rotation as it ends its lease, and so
	// the stop, long enough to see it.
	hold, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback(context.WithoutCancel(ctx)) }()
	if _, err := hold.Exec(ctx, `SELECT 1 FROM rotation_bindings WHERE id = $1 FOR UPDATE`, bindingID); err != nil {
		t.Fatal(err)
	}
	signalledAt := time.Now()
	// start takes it (signal.NotifyContext), so it doesn't end this process.
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	signalled = true
	for deadline := time.Now().Add(3 * time.Second); ; {
		code, body, err := fetch(t, ops+"/readyz")
		if err == nil && code == http.StatusServiceUnavailable && body == "stopping\n" {
			break
		}
		if time.Now().After(deadline) {
			t.Errorf("/readyz while the worker stops = %d %q, %v; want 503 stopping", code, body, err)
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if code, _, err := fetch(t, ops+"/healthz"); err != nil || code != http.StatusOK {
		t.Errorf("/healthz while the worker stops = %d, %v; want 200", code, err)
	}
	if err := hold.Rollback(ctx); err != nil {
		t.Fatal(err)
	}

	select {
	case <-exited:
		if code != 0 {
			t.Fatalf("the worker exited with %d\n%s", code, logs.String())
		}
	case <-time.After(workerStopTimeout + 10*time.Second):
		t.Fatalf("the worker was still running %s after SIGTERM\n%s", workerStopTimeout+10*time.Second, logs.String())
	}
	took := time.Since(signalledAt)
	if took > workerStopTimeout || took >= worker.SoftStopTimeout {
		t.Errorf("the worker took %s to exit; want it within %s, and before River cancels its jobs at %s", took, workerStopTimeout, worker.SoftStopTimeout)
	}
	if !strings.Contains(logs.String(), `"msg":"stopped"`) {
		t.Errorf("the worker didn't say it stopped\n%s", logs.String())
	}

	if n := countRows(t, pool, `SELECT count(*) FROM rotation_bindings WHERE id = $1 AND consecutive_failures = 0 AND last_error IS NULL
		AND failing_since IS NULL AND rotation_lease IS NULL AND rotation_writes_at IS NULL AND rotation_requested_at IS NOT NULL`, bindingID); n != 1 {
		t.Error("the binding counts a failure, holds a lease, or is no longer due")
	}
	if n := countRows(t, pool, `SELECT count(*) FROM rotation_pending_client_secrets WHERE binding_id = $1`, bindingID); n != 0 {
		t.Errorf("%d client secrets left pending: the stopped rotation didn't remove its own", n)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_entries WHERE action = $1`, string(audit.RotationFailed)) +
		countRows(t, pool, `SELECT count(*) FROM notification_events WHERE kind = 'rotation_failed'`); n != 0 {
		t.Errorf("%d Rotation failed audit entries and events", n)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM river_job WHERE kind = $1 AND state IN ('scheduled', 'available') AND attempt = 0
		AND coalesce(jsonb_array_length(to_jsonb(errors)), 0) = 0`, bindings.RotateArgs{}.Kind()); n != 1 {
		t.Error("the rotation's job isn't due again with no attempt counted")
	}
}

func countRows(t *testing.T, pool *pgxpool.Pool, query string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// noOtherSignalHandler fails t if this package's tests have a TestMain, or call
// dbtest.Main, either of which may take the SIGTERM that TestWorkerStopsOnSIGTERM
// sends this process.
func noOtherSignalHandler(t *testing.T) {
	t.Helper()
	dir := os.DirFS(".")
	files, err := fs.Glob(dir, "*_test.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("can't read this package's tests (%v): run them from their directory, as go test does", err)
	}
	handler := regexp.MustCompile(`(?m)^func TestMain\(|\bdbtest\.Main\(`)
	for _, f := range files {
		b, err := fs.ReadFile(dir, f)
		if err != nil {
			t.Fatal(err)
		}
		if handler.Match(b) {
			t.Fatalf("%s has a TestMain, or calls dbtest.Main, which may take the SIGTERM this test sends the process: "+
				"run the worker in a process of its own, or send the signal some other way", f)
		}
	}
}
