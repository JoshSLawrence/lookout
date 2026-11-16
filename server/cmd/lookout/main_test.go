package main

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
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
