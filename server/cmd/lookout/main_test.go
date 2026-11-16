package main

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
)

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
	pool := dbtest.EmptyPool(t)
	env := map[string]string{
		config.EnvDatabaseURL: pool.Config().ConnString(),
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
	pool := dbtest.EmptyPool(t)
	env := map[string]string{
		config.EnvDatabaseURL: pool.Config().ConnString(),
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

// A worker whose database holds one Entra connection with a client secret
// it can't decrypt, sealed under a master key version that isn't
// configured, still starts: it logs that connection, marks it, and syncs
// the others.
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

	// An Organization with two of the fake Entra tenants. The first's
	// connection works; the second's was sealed under master key version 7.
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
	good, bad := azure.FakeTenants[0], azure.FakeTenants[1]
	for _, seed := range []azure.FakeTenantSeed{good, bad} {
		version, ciphertext, err := entra.SealClientSecret(cfg.MasterKey, seed.TenantID, logging.Secret(seed.ClientSecret))
		if err != nil {
			t.Fatal(err)
		}
		if seed == bad {
			version = 7
		}
		if _, err := pool.Exec(ctx, `INSERT INTO entra_tenants (tenant_id, organization_id, display_name, client_id,
			client_secret_key_version, client_secret_ciphertext) VALUES ($1, $2, $3, $4, $5, $6)`,
			seed.TenantID, orgID, seed.DisplayName, seed.ClientID, version, ciphertext); err != nil {
			t.Fatal(err)
		}
	}

	var logs bytes.Buffer
	workerCtx, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- runWorker(workerCtx, cfg, logging.New(&logs, slog.LevelInfo)) }()

	// It syncs the good Entra tenant, and records why it can't the other.
	deadline := time.Now().Add(time.Minute)
	for {
		var synced, marked bool
		if err := pool.QueryRow(ctx, `SELECT
			EXISTS (SELECT 1 FROM entra_tenants WHERE tenant_id = $1 AND last_sync_succeeded_at IS NOT NULL),
			EXISTS (SELECT 1 FROM entra_tenants WHERE tenant_id = $2 AND client_secret_unreadable_reason LIKE '%version 7%')`,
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
			t.Fatalf("within a minute, synced %s: %v; recorded why %s can't sync: %v; the worker stopped with %v\n%s",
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

// The worker and migrate don't need the sign-in app registration, so they
// get past config without it, even in real mode.
func TestOnlyAPINeedsSignInConfig(t *testing.T) {
	env := func(name string) string {
		if name == config.EnvDatabaseURL {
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
