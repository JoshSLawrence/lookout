package config_test

import (
	"log/slog"
	"net/url"
	"strings"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
)

func env(vars map[string]string) func(string) string {
	return func(name string) string { return vars[name] }
}

const validDB = "postgres://lookout@localhost:5432/lookout?sslmode=disable"

// realSignIn is the sign-in config that real mode requires, plus the
// database URL.
func realSignIn() map[string]string {
	return map[string]string{
		config.EnvDatabaseURL:    validDB,
		config.EnvPublicBaseURL:  "https://lookout.contoso.example",
		config.EnvSignInClientID: "11111111-2222-3333-4444-555555555555",
		config.EnvSignInSecret:   "not-a-real-secret",
	}
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := config.Load(env(realSignIn()))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Azure != config.AzureReal {
		t.Errorf("Azure = %q, want %q", cfg.Azure, config.AzureReal)
	}
	if cfg.APIListenAddr != ":8081" {
		t.Errorf("APIListenAddr = %q, want :8081", cfg.APIListenAddr)
	}
	if cfg.WorkerListenAddr != ":8082" {
		t.Errorf("WorkerListenAddr = %q, want :8082", cfg.WorkerListenAddr)
	}
	if cfg.LogLevel != slog.LevelInfo {
		t.Errorf("LogLevel = %v, want info", cfg.LogLevel)
	}
}

func TestLoadOverrides(t *testing.T) {
	cfg, err := config.Load(env(map[string]string{
		config.EnvDatabaseURL:      validDB,
		config.EnvAzure:            "FAKE",
		config.EnvAPIListenAddr:    "127.0.0.1:9000",
		config.EnvWorkerListenAddr: ":9001",
		config.EnvLogLevel:         "debug",
	}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Azure != config.AzureFake {
		t.Errorf("Azure = %q, want %q", cfg.Azure, config.AzureFake)
	}
	if cfg.APIListenAddr != "127.0.0.1:9000" || cfg.WorkerListenAddr != ":9001" {
		t.Errorf("listen addrs = %q, %q", cfg.APIListenAddr, cfg.WorkerListenAddr)
	}
	if cfg.LogLevel != slog.LevelDebug {
		t.Errorf("LogLevel = %v, want debug", cfg.LogLevel)
	}
}

func TestLoadReportsEveryProblem(t *testing.T) {
	_, err := config.Load(env(map[string]string{
		config.EnvAzure:         "staging",
		config.EnvAPIListenAddr: "8081",
		config.EnvLogLevel:      "loud",
	}))
	if err == nil {
		t.Fatal("Load succeeded, want an error")
	}
	msg := err.Error()
	for _, want := range []string{
		"LOOKOUT_DATABASE_URL is not set",
		`LOOKOUT_AZURE is "staging": set it to "real" or "fake"`,
		`LOOKOUT_API_LISTEN_ADDR is "8081"`,
		`LOOKOUT_LOG_LEVEL is "loud"`,
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q does not mention %q", msg, want)
		}
	}
}

func TestLoadNeverEchoesDatabaseURL(t *testing.T) {
	const password = "not-a-real-password"
	bad := url.URL{Scheme: "mysql", User: url.UserPassword("lookout", password), Host: "localhost", Path: "/lookout"}
	_, err := config.Load(env(map[string]string{config.EnvDatabaseURL: bad.String()}))
	if err == nil {
		t.Fatal("Load succeeded, want an error")
	}
	if strings.Contains(err.Error(), password) {
		t.Errorf("error leaks the database password: %v", err)
	}
}
