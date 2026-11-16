package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
)

const ownerDB = "postgres://lookout_owner@localhost:5432/lookout?sslmode=disable"

// migrate connects as the owner role, through its own variable, and never
// reads the app role's URL; api and worker never read the owner role's.
func TestLoadMigrateUsesTheOwnerRolesURL(t *testing.T) {
	cfg, err := config.LoadMigrate(env(map[string]string{config.EnvDatabaseURL: validDB, config.EnvMigrateDatabaseURL: ownerDB}))
	if err != nil {
		t.Fatalf("LoadMigrate: %v", err)
	}
	if cfg.DatabaseURL != ownerDB || cfg.DatabaseAppRole != "lookout_app" {
		t.Errorf("LoadMigrate: DatabaseURL = %q, DatabaseAppRole = %q, want the owner role's URL and lookout_app", cfg.DatabaseURL, cfg.DatabaseAppRole)
	}

	cfg, err = config.LoadMigrate(env(map[string]string{config.EnvMigrateDatabaseURL: ownerDB, config.EnvDatabaseAppRole: "lookout_runtime"}))
	if err != nil || cfg.DatabaseAppRole != "lookout_runtime" {
		t.Errorf("LoadMigrate with an app role: DatabaseAppRole = %q, err = %v, want lookout_runtime", cfg.DatabaseAppRole, err)
	}

	_, err = config.LoadMigrate(env(map[string]string{config.EnvDatabaseURL: validDB, config.EnvDatabaseAppRole: strings.Repeat("r", 64)}))
	for _, want := range []string{"LOOKOUT_MIGRATE_DATABASE_URL is not set", "LOOKOUT_DATABASE_APP_ROLE is", "63-byte limit"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("LoadMigrate with only the app role's URL and a long role name: err = %v, want it to say %q", err, want)
		}
	}

	for name, load := range map[string]func(func(string) string) (config.Config, error){
		"Load": config.Load, "LoadWorker": config.LoadWorker,
	} {
		cfg, err := load(env(map[string]string{config.EnvDatabaseURL: validDB, config.EnvMigrateDatabaseURL: ownerDB, config.EnvAzure: "fake"}))
		if err != nil || cfg.DatabaseURL != validDB || cfg.DatabaseAppRole != "" {
			t.Errorf("%s: DatabaseURL = %q, DatabaseAppRole = %q, err = %v, want the app role's URL alone", name, cfg.DatabaseURL, cfg.DatabaseAppRole, err)
		}
	}
}

func TestDatabaseURLsFromFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "database-url")
	if err := os.WriteFile(path, []byte(validDB+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	const password = "not-a-real-password"
	bad := filepath.Join(dir, "bad-url")
	if err := os.WriteFile(bad, []byte("mysql://lookout:"+password+"@localhost/lookout\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name      string
		load      func(func(string) string) (config.Config, error)
		url, file string
	}{
		{"worker", config.LoadWorker, config.EnvDatabaseURL, config.EnvDatabaseURLFile},
		{"migrate", config.LoadMigrate, config.EnvMigrateDatabaseURL, config.EnvMigrateDatabaseURLFile},
	} {
		vars := map[string]string{config.EnvAzure: "fake"}
		cfg, err := tc.load(env(with(vars, tc.file, path)))
		if err != nil || cfg.DatabaseURL != validDB {
			t.Errorf("%s: DatabaseURL = %q, err = %v, want the file's URL", tc.name, cfg.DatabaseURL, err)
		}
		_, err = tc.load(env(with(vars, tc.file, path, tc.url, validDB)))
		if err == nil || !strings.Contains(err.Error(), "both "+tc.url+" and "+tc.file+" are set") {
			t.Errorf("%s with both set: err = %v, want it refused", tc.name, err)
		}
		_, err = tc.load(env(with(vars, tc.file, bad)))
		if err == nil || !strings.Contains(err.Error(), tc.file+" is not a valid Postgres URL") || strings.Contains(err.Error(), password) {
			t.Errorf("%s with a bad URL in the file: err = %v, want it to name %s and not echo the password", tc.name, err, tc.file)
		}
	}
}
