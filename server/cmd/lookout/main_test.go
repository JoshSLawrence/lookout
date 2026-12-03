package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"log"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/keycheck"
	"github.com/JoshSLawrence/lookout-v3/server/internal/keyvaults"
	"github.com/JoshSLawrence/lookout-v3/server/internal/kvconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/providers"
)

// A call to Azure that times out must leave time to say so: past the write
// timeout, the client gets no answer at all.
func TestRequestsOutliveAzure(t *testing.T) {
	const spare = 5 * time.Second
	for name, timeout := range map[string]time.Duration{
		"azure.RequestTimeout":  azure.RequestTimeout,
		"entra.TestTimeout":     entra.TestTimeout,
		"entra.RefreshTimeout":  entra.RefreshTimeout,
		"bindings.CheckTimeout": bindings.New(nil, nil, nil, nil, nil, nil).CheckTimeout,
		// Clean up expired's calls to Entra, then the read that confirms a
		// delete whose answer failed.
		"bindings.ExpiredTimeout": bindings.New(nil, nil, nil, nil, nil, nil).ExpiredTimeout + bindings.ExpiredConfirmTimeout,
		"keyvaults.CheckTimeout":  keyvaults.New(nil, nil, nil, nil, nil, nil).CheckTimeout,
		"kvconn.CheckTimeout":     kvconn.New(nil, nil, nil, nil, nil).CheckTimeout,
		"notify.TestEmailTimeout": notify.NewService(nil, nil, nil).TestEmailTimeout,
	} {
		if timeout <= 0 || timeout+spare > writeTimeout {
			t.Errorf("%s is %s: make it at least %s shorter than the write timeout, %s", name, timeout, spare, writeTimeout)
		}
	}
}

// api and worker's rotations have the propagation wait they're configured
// with.
func TestServicesHaveThePropagationWait(t *testing.T) {
	const wait = 7 * time.Minute
	cfg := config.Config{Azure: config.AzureFake, PropagationWait: wait}
	set, err := providers.New(cfg, prometheus.NewRegistry(), nil)
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	svc := newBindings(cfg, nil, set, nil, log)
	if got := svc.PropagationWait; got != wait {
		t.Errorf("Rotation bindings: %s, want %s", got, wait)
	}
	// Clean up expired calls Entra from the api, as the person waits.
	if svc.Graph == nil {
		t.Error("Rotation bindings have no Microsoft Graph for Clean up expired")
	}
	rotator, err := newRotator(cfg, nil, set, nil, nil, nil, nil, log)
	if err != nil {
		t.Fatal(err)
	}
	if got := rotator.PropagationWait(); got != wait {
		t.Errorf("rotator: %s, want %s", got, wait)
	}
}

func TestRunUsage(t *testing.T) {
	noEnv := func(string) string { return "" }
	for _, tc := range []struct {
		args     []string
		wantCode int
		wantOut  string
	}{
		{nil, 2, "Usage: lookout"},
		{[]string{"bogus"}, 2, `unknown command "bogus"`},
		{[]string{"--help"}, 0, "Usage: lookout"},
		{[]string{"api"}, 1, "LOOKOUT_DATABASE_URL is not set"},
		{[]string{"api"}, 1, "LOOKOUT_SIGNIN_CLIENT_ID is not set"},
		{[]string{"migrate"}, 1, "LOOKOUT_MIGRATE_DATABASE_URL is not set"},
	} {
		var stdout, stderr bytes.Buffer
		code := run(tc.args, noEnv, &stdout, &stderr)
		if code != tc.wantCode {
			t.Errorf("run(%q) = %d, want %d", tc.args, code, tc.wantCode)
		}
		if out := stdout.String() + stderr.String(); !strings.Contains(out, tc.wantOut) {
			t.Errorf("run(%q) output %q doesn't contain %q", tc.args, out, tc.wantOut)
		}
	}
}

func TestStartupWarnsInFakeModeOnly(t *testing.T) {
	for _, tc := range []struct {
		mode     config.AzureMode
		wantWarn bool
	}{
		{config.AzureFake, true},
		{config.AzureReal, false},
	} {
		var buf bytes.Buffer
		logStartup(t.Context(), logging.New(&buf, slog.LevelInfo), config.Config{Azure: tc.mode})
		gotWarn := strings.Contains(buf.String(), `"level":"WARN","msg":"FAKE MODE`)
		if gotWarn != tc.wantWarn {
			t.Errorf("LOOKOUT_AZURE=%s: fake-mode warning logged = %v, want %v\n%s", tc.mode, gotWarn, tc.wantWarn, buf.String())
		}
	}
}

// A worker started before `lookout migrate` says to run it, rather than
// blaming the master key.
func TestWorkerWithoutMigrationsSaysToMigrate(t *testing.T) {
	d := dbtest.New(t)
	env := map[string]string{
		config.EnvDatabaseURL: d.App.Config().ConnString(),
		config.EnvAzure:       string(config.AzureFake),
		// Port 0: any free port, should it ever get as far as listening.
		config.EnvWorkerListenAddr: "127.0.0.1:0",
	}
	var stdout, stderr bytes.Buffer
	code := run([]string{"worker"}, func(name string) string { return env[name] }, &stdout, &stderr)
	out := stdout.String() + stderr.String()
	if code != 1 || !strings.Contains(out, "database schema is missing or out of date: run `lookout migrate`") || strings.Contains(out, "MASTER_KEY") {
		t.Errorf("worker without migrations: exit %d, output:\n%s\nwant exit 1 saying to run `lookout migrate`, and nothing about the master key", code, out)
	}
}

// An api started before `lookout migrate` says to run it, rather than
// failing on the first query that needs a table.
func TestAPIWithoutMigrationsSaysToMigrate(t *testing.T) {
	d := dbtest.New(t)
	env := map[string]string{
		config.EnvDatabaseURL: d.App.Config().ConnString(),
		config.EnvAzure:       string(config.AzureFake),
		// Port 0: any free port, should it ever get as far as listening.
		config.EnvAPIListenAddr: "127.0.0.1:0",
	}
	var stdout, stderr bytes.Buffer
	code := run([]string{"api"}, func(name string) string { return env[name] }, &stdout, &stderr)
	out := stdout.String() + stderr.String()
	if code != 1 || !strings.Contains(out, "database schema is missing or out of date: run `lookout migrate`") {
		t.Errorf("api without migrations: exit %d, output:\n%s\nwant exit 1 saying to run `lookout migrate`", code, out)
	}
}

// An api whose master key isn't the one the deployment recorded a key check
// value for (ADR-0011) refuses to start, and says what to fix.
func TestAPIRefusesAMismatchedMasterKey(t *testing.T) {
	pool := dbtest.Pool(t)
	recorded, err := secretbox.Parse(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("r"), secretbox.KeySize)))
	if err != nil {
		t.Fatal(err)
	}
	if err := keycheck.Verify(t.Context(), pool, recorded, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		config.EnvDatabaseURL:   pool.Config().ConnString(),
		config.EnvAzure:         string(config.AzureFake),
		config.EnvAPIListenAddr: "127.0.0.1:0",
		config.EnvMasterKey:     base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("w"), secretbox.KeySize)),
	}
	var stdout, stderr bytes.Buffer
	code := run([]string{"api"}, func(name string) string { return env[name] }, &stdout, &stderr)
	out := stdout.String() + stderr.String()
	if code != 1 || !strings.Contains(out, "master key version 1") || !strings.Contains(out, config.EnvMasterKey) {
		t.Errorf("api with a mismatched master key: exit %d, output:\n%s\nwant exit 1 naming master key version 1 and %s", code, out, config.EnvMasterKey)
	}
}

// A worker whose database holds one Entra connection with a client secret
// it can't decrypt, because it was tampered with, while the other's
// decrypts, still starts: it logs that connection, marks it, and syncs the
// other.
func TestWorkerStartsWithAnUndecryptableConnection(t *testing.T) {
	pool := dbtest.Pool(t)
	env := map[string]string{
		config.EnvDatabaseURL:      pool.Config().ConnString(),
		config.EnvAzure:            string(config.AzureFake),
		config.EnvWorkerListenAddr: "127.0.0.1:0",
	}
	cfg, err := config.LoadWorker(func(name string) string { return env[name] })
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	good, bad := seedTenants(t, pool, cfg.MasterKey, true)

	var logs bytes.Buffer
	workerCtx, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- runWorker(workerCtx, cfg, logging.New(&logs, slog.LevelInfo)) }()

	// It syncs the good Entra tenant, and marks the other.
	deadline := time.Now().Add(time.Minute)
	for {
		var synced, marked bool
		if err := pool.QueryRow(ctx, `SELECT
			EXISTS (SELECT 1 FROM entra_tenants WHERE tenant_id = $1 AND last_sync_succeeded_at IS NOT NULL),
			EXISTS (SELECT 1 FROM entra_tenants WHERE tenant_id = $2 AND client_secret_unreadable_at IS NOT NULL)`,
			good.TenantID, bad.TenantID).Scan(&synced, &marked); err != nil {
			t.Fatal(err)
		}
		if synced && marked {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("the worker stopped: %v\n%s", err, logs.String())
		case <-time.After(100 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			stop()
			err := <-done
			t.Fatalf("within a minute, synced %s: %v; marked %s: %v; the worker stopped with %v\n%s",
				good.DisplayName, synced, bad.DisplayName, marked, err, logs.String())
		}
	}
	stop()
	if err := <-done; err != nil {
		t.Errorf("the worker stopped with %v", err)
	}
	if out := logs.String(); !strings.Contains(out, "can't decrypt an Entra connection's client secret") || !strings.Contains(out, bad.TenantID.String()) {
		t.Errorf("the worker didn't log which Entra connection it can't decrypt:\n%s", out)
	} else if strings.Contains(out, bad.ClientSecret) || strings.Contains(out, good.ClientSecret) {
		t.Errorf("the worker logged a connection's client secret:\n%s", out)
	}
}

// A worker whose keyring is wrong for the whole deployment, here missing
// the master key version every connection was sealed with, refuses to
// start and says what to fix, rather than marking every connection.
func TestWorkerRefusesAShortKeyring(t *testing.T) {
	pool := dbtest.Pool(t)
	env := map[string]string{
		config.EnvDatabaseURL:      pool.Config().ConnString(),
		config.EnvAzure:            string(config.AzureFake),
		config.EnvWorkerListenAddr: "127.0.0.1:0",
	}
	cfg, err := config.LoadWorker(func(name string) string { return env[name] })
	if err != nil {
		t.Fatal(err)
	}
	seedTenants(t, pool, cfg.MasterKey, false)

	// Only a new version 2: version 1 was dropped too soon.
	env[config.EnvMasterKey] = "2:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("n"), secretbox.KeySize))
	var stdout, stderr bytes.Buffer
	code := run([]string{"worker"}, func(name string) string { return env[name] }, &stdout, &stderr)
	out := stdout.String() + stderr.String()
	if code != 1 || !strings.Contains(out, "master key version 1") || !strings.Contains(out, config.EnvMasterKey) {
		t.Errorf("worker with a short keyring: exit %d, output:\n%s\nwant exit 1 naming master key version 1 and %s", code, out, config.EnvMasterKey)
	}
	var marked int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM entra_tenants WHERE client_secret_unreadable_at IS NOT NULL`).Scan(&marked); err != nil {
		t.Fatal(err)
	}
	if marked != 0 {
		t.Errorf("a short keyring marked %d connections unreadable", marked)
	}
}

// seedTenants gives the database an Organization with two of the fake
// Entra tenants, their connections sealed with keys. If tamperBad is set,
// the second one's ciphertext was tampered with. It returns both.
func seedTenants(t *testing.T, pool *pgxpool.Pool, keys *secretbox.Keyring, tamperBad bool) (good, bad azure.FakeTenantSeed) {
	t.Helper()
	ctx := t.Context()
	var accountID, orgID uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name)
		VALUES (gen_random_uuid(), gen_random_uuid(), 'Avery') RETURNING id`).Scan(&accountID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO organizations (slug, name, created_by) VALUES ('contoso', 'Contoso', $1) RETURNING id`,
		accountID).Scan(&orgID); err != nil {
		t.Fatal(err)
	}
	good, bad = azure.FakeTenants[0], azure.FakeTenants[1]
	for _, seed := range []azure.FakeTenantSeed{good, bad} {
		version, ciphertext, err := entra.SealClientSecret(keys, seed.TenantID, logging.Secret(seed.ClientSecret))
		if err != nil {
			t.Fatal(err)
		}
		if seed == bad && tamperBad {
			ciphertext[len(ciphertext)-1] ^= 1
		}
		if _, err := pool.Exec(ctx, `INSERT INTO entra_tenants (tenant_id, organization_id, display_name, client_id,
			client_secret_key_version, client_secret_ciphertext) VALUES ($1, $2, $3, $4, $5, $6)`,
			seed.TenantID, orgID, seed.DisplayName, seed.ClientID, version, ciphertext); err != nil {
			t.Fatal(err)
		}
	}
	return good, bad
}

// migrate connects as the owner role and grants the app role its
// privileges; api and worker refuse to start as the owner role, saying how
// to fix it, so they can't disable the audit log's trigger.
func TestAPIAndWorkerRefuseTheOwnerRole(t *testing.T) {
	d := dbtest.New(t)
	ownerURL := d.Owner.Config().ConnString()
	migrateEnv := map[string]string{
		config.EnvMigrateDatabaseURL: ownerURL,
		config.EnvDatabaseAppRole:    d.AppRole,
		config.EnvAzure:              string(config.AzureFake),
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"migrate"}, func(name string) string { return migrateEnv[name] }, &stdout, &stderr); code != 0 {
		t.Fatalf("migrate: exit %d, output:\n%s%s", code, stdout.String(), stderr.String())
	}

	env := map[string]string{
		config.EnvDatabaseURL:      ownerURL,
		config.EnvAzure:            string(config.AzureFake),
		config.EnvAPIListenAddr:    "127.0.0.1:0",
		config.EnvWorkerListenAddr: "127.0.0.1:0",
	}
	for _, cmd := range []string{"api", "worker"} {
		var stdout, stderr bytes.Buffer
		code := run([]string{cmd}, func(name string) string { return env[name] }, &stdout, &stderr)
		out := stdout.String() + stderr.String()
		if code != 1 || !strings.Contains(out, "has more privileges than api and worker need") || !strings.Contains(out, "docs/self-hosting.md") {
			t.Errorf("%s as the owner role: exit %d, output:\n%s\nwant exit 1 refusing the role and pointing to the guide", cmd, code, out)
		}
	}
}

// On a database set up before the bootstraps created search's extensions,
// migrate exits 1 and prints what to run, as lines that can be read and
// copied, not only in the JSON log, which escapes them.
func TestMigrateSaysHowToAddTheSearchExtensions(t *testing.T) {
	d := dbtest.New(t)
	if _, err := d.Admin.Exec(t.Context(), "DROP EXTENSION pg_trgm, unaccent"); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		config.EnvMigrateDatabaseURL: d.Owner.Config().ConnString(),
		config.EnvDatabaseAppRole:    d.AppRole,
		config.EnvAzure:              string(config.AzureFake),
	}
	var stdout, stderr bytes.Buffer
	code := run([]string{"migrate"}, func(name string) string { return env[name] }, &stdout, &stderr)
	want := "\nlookout migrate: The database needs the pg_trgm and unaccent extensions, and " + d.Owner.Config().ConnConfig.User + " may not create them.\n" +
		"Run this once, as a database superuser, then run migrate again:\n\n" +
		"  CREATE EXTENSION IF NOT EXISTS pg_trgm SCHEMA public; CREATE EXTENSION IF NOT EXISTS unaccent SCHEMA public;\n\n" +
		"With Docker Compose:\n" +
		"  docker compose exec -T postgres psql -U lookout -d lookout -c 'CREATE EXTENSION IF NOT EXISTS pg_trgm SCHEMA public; CREATE EXTENSION IF NOT EXISTS unaccent SCHEMA public;'\n"
	if code != 1 || !strings.HasPrefix(stderr.String(), want) {
		t.Errorf("migrate: exit %d, stderr:\n%s\nwant exit 1, and stderr starting:\n%s", code, stderr.String(), want)
	}
	if !strings.Contains(stdout.String(), "may not create them") {
		t.Errorf("migrate's log doesn't have the error:\n%s", stdout.String())
	}
}

// The worker and migrate don't need the sign-in app registration, so they
// get past config without it, even in real mode.
func TestOnlyAPINeedsSignInConfig(t *testing.T) {
	env := func(name string) string {
		if name == config.EnvDatabaseURL || name == config.EnvMigrateDatabaseURL {
			// Port 1 refuses connections, so migrate fails fast and touches
			// no database.
			return "postgres://lookout@127.0.0.1:1/lookout?sslmode=disable&connect_timeout=2"
		}
		return ""
	}
	for _, cmd := range []string{"worker", "migrate"} {
		var stdout, stderr bytes.Buffer
		run([]string{cmd}, env, &stdout, &stderr)
		if out := stdout.String() + stderr.String(); strings.Contains(out, "LOOKOUT_SIGNIN") || strings.Contains(out, "LOOKOUT_PUBLIC_BASE_URL") {
			t.Errorf("lookout %s asked for sign-in config:\n%s", cmd, out)
		}
	}
}

// The standard logger, which net/http uses, is on stderr, without what net/http
// quotes of what it received. Not parallel: it's the process's.
func TestStartSanitizesTheStandardLog(t *testing.T) {
	was := log.Writer()
	t.Cleanup(func() { log.SetOutput(was) })
	var stdout, stderr bytes.Buffer
	if code := start(nil, func(string) string { return "" }, &stdout, &stderr); code != 2 {
		t.Fatalf("exit code %d", code)
	}
	stderr.Reset()
	log.Printf("Unsolicited response received on idle HTTP channel starting with %q; err=<nil>", "canary")
	if got := stderr.String(); !strings.Contains(got, "Unsolicited response") || strings.Contains(got, "canary") {
		t.Errorf("stderr = %q", got)
	}
}
