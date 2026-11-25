package config_test

import (
	"log/slog"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
)

func env(vars map[string]string) func(string) string {
	return func(name string) string { return vars[name] }
}

const validDB = "postgres://lookout@localhost:5432/lookout?sslmode=disable"

func TestLoadDefaults(t *testing.T) {
	cfg, err := config.Load(env(map[string]string{config.EnvDatabaseURL: validDB}))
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

// LOOKOUT_PROJECT_LINKS hides the web app's links to the Lookout project.
// They show by default, and every command checks the setting.
func TestProjectLinks(t *testing.T) {
	loaders := map[string]func(func(string) string) (config.Config, error){
		"load": config.Load, "migrate": config.LoadMigrate, "api": config.LoadAPI, "worker": config.LoadWorker,
	}
	base := map[string]string{
		config.EnvDatabaseURL:        validDB,
		config.EnvMigrateDatabaseURL: validDB,
		config.EnvAzure:              "fake",
	}
	for name, load := range loaders {
		t.Run(name, func(t *testing.T) {
			for value, want := range map[string]bool{"": true, "true": true, "TRUE": true, " false ": false, "False": false} {
				cfg, err := load(env(with(base, config.EnvProjectLinks, value)))
				if err != nil {
					t.Fatalf("%s=%q: %v", config.EnvProjectLinks, value, err)
				}
				if cfg.ProjectLinks != want {
					t.Errorf("%s=%q: ProjectLinks = %t, want %t", config.EnvProjectLinks, value, cfg.ProjectLinks, want)
				}
			}
			_, err := load(env(with(base, config.EnvProjectLinks, "no")))
			want := `LOOKOUT_PROJECT_LINKS must be true or false, got "no": set it to false to hide the links to the Lookout project, or unset it`
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s=no: %v, want an error saying %q", config.EnvProjectLinks, err, want)
			}
		})
	}
}

// TestPropagationWait covers how long rotations wait before they write to Key
// Vault: api and worker read it alike.
func TestPropagationWait(t *testing.T) {
	base := map[string]string{config.EnvDatabaseURL: validDB}
	for _, tc := range []struct {
		azure, value string
		want         time.Duration
	}{
		{"real", "", 12 * time.Minute},
		{"fake", "", 30 * time.Second},
		{"real", "0", 0},
		{"real", "0s", 0},
		{"fake", "90s", 90 * time.Second},
		{"real", " 30m ", 30 * time.Minute},
	} {
		cfg, err := config.Load(env(with(with(base, config.EnvAzure, tc.azure), config.EnvPropagationWait, tc.value)))
		if err != nil || cfg.PropagationWait != tc.want {
			t.Errorf("%s, %q: %s, %v; want %s", tc.azure, tc.value, cfg.PropagationWait, err, tc.want)
		}
	}
	for _, value := range []string{"10", "ten minutes", "-1m", "31m", "30m1ns", "1h"} {
		_, err := config.Load(env(with(base, config.EnvPropagationWait, value)))
		if err == nil || !strings.Contains(err.Error(), config.EnvPropagationWait+" is ") || !strings.Contains(err.Error(), "from 0, which turns the wait off, to 30m") {
			t.Errorf("%q: %v, want an error saying what to set it to", value, err)
		}
	}
}
