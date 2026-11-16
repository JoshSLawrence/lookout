package main

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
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
