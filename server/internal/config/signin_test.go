package config_test

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
)

// realSignIn is the sign-in config that LoadAPI requires in real mode, plus
// the database URL and the master key.
func realSignIn() map[string]string {
	return map[string]string{
		config.EnvDatabaseURL:    validDB,
		config.EnvPublicBaseURL:  "https://lookout.contoso.example",
		config.EnvSignInClientID: "11111111-2222-3333-4444-555555555555",
		config.EnvSignInSecret:   "not-a-real-secret",
		config.EnvMasterKey:      testMasterKey(),
	}
}

// testMasterKey is a well-formed master key that protects nothing.
func testMasterKey() string {
	return base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("k"), 32))
}

func with(base map[string]string, kv ...string) map[string]string {
	out := map[string]string{}
	for k, v := range base {
		out[k] = v
	}
	for i := 0; i+1 < len(kv); i += 2 {
		out[kv[i]] = kv[i+1]
	}
	return out
}

func TestLoadSignInRealMode(t *testing.T) {
	cfg, err := config.LoadAPI(env(with(realSignIn(),
		config.EnvPublicBaseURL, "https://lookout.contoso.example/",
		config.EnvPlatformOperators, " 11111111-1111-1111-1111-111111111111:22222222-2222-2222-2222-222222222222 ,"+
			"33333333-3333-3333-3333-333333333333:44444444-4444-4444-4444-444444444444",
	)))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.PublicBaseURL != "https://lookout.contoso.example" {
		t.Errorf("PublicBaseURL = %q, want it without the trailing slash", cfg.PublicBaseURL)
	}
	if got, want := cfg.SignInRedirectURI(), "https://lookout.contoso.example/api/v1/auth/callback"; got != want {
		t.Errorf("SignInRedirectURI = %q, want %q", got, want)
	}
	if cfg.SignInClientSecret.Reveal() != "not-a-real-secret" {
		t.Error("SignInClientSecret wasn't read from the environment")
	}
	want := []config.EntraIdentity{
		{TenantID: uuid.MustParse("11111111-1111-1111-1111-111111111111"), ObjectID: uuid.MustParse("22222222-2222-2222-2222-222222222222")},
		{TenantID: uuid.MustParse("33333333-3333-3333-3333-333333333333"), ObjectID: uuid.MustParse("44444444-4444-4444-4444-444444444444")},
	}
	if len(cfg.PlatformOperators) != len(want) || cfg.PlatformOperators[0] != want[0] || cfg.PlatformOperators[1] != want[1] {
		t.Errorf("PlatformOperators = %v, want %v", cfg.PlatformOperators, want)
	}
}

func TestLoadSignInRealModeRequiresEverything(t *testing.T) {
	_, err := config.LoadAPI(env(map[string]string{config.EnvDatabaseURL: validDB}))
	if err == nil {
		t.Fatal("Load succeeded without sign-in config in real mode")
	}
	for _, want := range []string{
		"LOOKOUT_PUBLIC_BASE_URL is not set",
		"LOOKOUT_SIGNIN_CLIENT_ID is not set",
		"neither LOOKOUT_SIGNIN_CLIENT_SECRET nor LOOKOUT_SIGNIN_CLIENT_SECRET_FILE is set",
		"no master key: set LOOKOUT_MASTER_KEY or LOOKOUT_MASTER_KEY_FILE",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q doesn't mention %q", err, want)
		}
	}
}

func TestLoadSignInFakeModeDefaults(t *testing.T) {
	cfg, err := config.LoadAPI(env(map[string]string{config.EnvDatabaseURL: validDB, config.EnvAzure: "fake"}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.PublicBaseURL != "http://localhost:8080" {
		t.Errorf("PublicBaseURL = %q, want http://localhost:8080", cfg.PublicBaseURL)
	}
	if cfg.SignInClientID != config.FakeSignInClientID {
		t.Errorf("SignInClientID = %q, want the fake one", cfg.SignInClientID)
	}
	op := config.EntraIdentity{TenantID: uuid.MustParse(config.FakeOperatorTenantID), ObjectID: uuid.MustParse(config.FakeOperatorObjectID)}
	if len(cfg.PlatformOperators) != 1 || cfg.PlatformOperators[0] != op {
		t.Errorf("PlatformOperators = %v, want just the fake Platform operator", cfg.PlatformOperators)
	}
}

func TestLoadSignInSecretFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "secret")
	if err := os.WriteFile(path, []byte("from-a-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	vars := with(realSignIn(), config.EnvSignInSecret, "", config.EnvSignInSecretFile, path)
	cfg, err := config.LoadAPI(env(vars))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.SignInClientSecret.Reveal() != "from-a-file" {
		t.Error("SignInClientSecret wasn't read from the file, without its trailing newline")
	}

	empty := filepath.Join(dir, "empty")
	if err := os.WriteFile(empty, []byte("\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		vars map[string]string
		want string
	}{
		"both set":     {with(realSignIn(), config.EnvSignInSecretFile, path), "both LOOKOUT_SIGNIN_CLIENT_SECRET and LOOKOUT_SIGNIN_CLIENT_SECRET_FILE are set"},
		"missing file": {with(vars, config.EnvSignInSecretFile, filepath.Join(dir, "nope")), "can't be read"},
		"empty file":   {with(vars, config.EnvSignInSecretFile, empty), "empty file"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := config.LoadAPI(env(tc.vars))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load error = %v, want one mentioning %q", err, tc.want)
			}
			if strings.Contains(err.Error(), "not-a-real-secret") || strings.Contains(err.Error(), "from-a-file") {
				t.Errorf("error leaks the client secret: %v", err)
			}
		})
	}
}

func TestLoadSignInRejectsBadValues(t *testing.T) {
	for name, tc := range map[string]struct {
		key, value, want string
	}{
		"base URL with a path":   {config.EnvPublicBaseURL, "https://lookout.contoso.example/lookout", "with no path"},
		"base URL not http":      {config.EnvPublicBaseURL, "ftp://lookout.contoso.example", "with no path"},
		"plain http off-machine": {config.EnvPublicBaseURL, "http://lookout.contoso.example", "use https"},
		"client ID not a GUID":   {config.EnvSignInClientID, "lookout", "which is not a GUID"},
		"operator without colon": {config.EnvPlatformOperators, "11111111-1111-1111-1111-111111111111", "aren't <tenant ID>:<object ID> pairs"},
		"operator not GUIDs":     {config.EnvPlatformOperators, "contoso:avery", `"contoso:avery"`},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := config.LoadAPI(env(with(realSignIn(), tc.key, tc.value)))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load error = %v, want one mentioning %q", err, tc.want)
			}
		})
	}
}

func TestLoadSignInAllowsPlainHTTPOnLoopback(t *testing.T) {
	for _, base := range []string{"http://localhost:8080", "http://127.0.0.1:9000", "http://[::1]:8080"} {
		if _, err := config.LoadAPI(env(with(realSignIn(), config.EnvPublicBaseURL, base))); err != nil {
			t.Errorf("Load with %s: %v", base, err)
		}
	}
}

// The worker reads the sign-in client ID if it's set, to check which Entra
// tenants have approved the sign-in app registration, and never needs it.
func TestLoadWorkerSignInClientID(t *testing.T) {
	base := map[string]string{config.EnvDatabaseURL: validDB, config.EnvMasterKey: testMasterKey()}
	cfg, err := config.LoadWorker(env(base))
	if err != nil || cfg.SignInClientID != "" {
		t.Errorf("LoadWorker without it: %q, %v; want none and no error", cfg.SignInClientID, err)
	}
	id := "11111111-2222-3333-4444-555555555555"
	cfg, err = config.LoadWorker(env(with(base, config.EnvSignInClientID, id)))
	if err != nil || cfg.SignInClientID != id {
		t.Errorf("LoadWorker with it: %q, %v; want %s", cfg.SignInClientID, err, id)
	}
	if cfg.SignInClientSecret.Reveal() != "" || cfg.PlatformOperators != nil {
		t.Error("LoadWorker read the other sign-in settings")
	}
	_, err = config.LoadWorker(env(with(base, config.EnvSignInClientID, "not-a-guid")))
	if err == nil || !strings.Contains(err.Error(), config.EnvSignInClientID) {
		t.Errorf("LoadWorker with a bad one: err = %v, want one naming %s", err, config.EnvSignInClientID)
	}
	cfg, err = config.LoadWorker(env(map[string]string{config.EnvDatabaseURL: validDB, config.EnvAzure: "fake"}))
	if err != nil || cfg.SignInClientID != config.FakeSignInClientID {
		t.Errorf("LoadWorker in fake mode: %q, %v; want the fake sign-in client ID", cfg.SignInClientID, err)
	}
}

func TestLoadMasterKey(t *testing.T) {
	// The worker needs the master key in real mode, and says so.
	_, err := config.LoadWorker(env(map[string]string{config.EnvDatabaseURL: validDB}))
	if err == nil || !strings.Contains(err.Error(), config.EnvMasterKey) {
		t.Errorf("LoadWorker without a master key: err = %v, want one naming %s", err, config.EnvMasterKey)
	}
	cfg, err := config.LoadWorker(env(map[string]string{config.EnvDatabaseURL: validDB, config.EnvMasterKey: testMasterKey()}))
	if err != nil || cfg.MasterKey == nil {
		t.Fatalf("LoadWorker: %v", err)
	}
	if cfg.PublicBaseURL != "" {
		t.Error("LoadWorker read the sign-in settings")
	}
	_, err = config.LoadWorker(env(map[string]string{config.EnvDatabaseURL: validDB, config.EnvMasterKey: "not a key"}))
	if err == nil || strings.Contains(err.Error(), "not a key") {
		t.Errorf("LoadWorker with a bad master key: err = %v, want an error that doesn't echo it", err)
	}

	// Fake mode falls back to a well-known key, the same in every process.
	fake := map[string]string{config.EnvDatabaseURL: validDB, config.EnvAzure: "fake"}
	worker, err := config.LoadWorker(env(fake))
	if err != nil {
		t.Fatal(err)
	}
	api, err := config.LoadAPI(env(fake))
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := api.MasterKey.Seal([]byte("value"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := worker.MasterKey.Open(sealed, nil); err != nil || string(got) != "value" {
		t.Errorf("the worker can't open what the API sealed in fake mode: %q, %v", got, err)
	}

	// migrate never needs it.
	if cfg, err := config.Load(env(map[string]string{config.EnvDatabaseURL: validDB})); err != nil || cfg.MasterKey != nil {
		t.Errorf("Load read the master key: %v", err)
	}
}

func TestLoadSkipsSignInForOtherCommands(t *testing.T) {
	cfg, err := config.Load(env(map[string]string{config.EnvDatabaseURL: validDB}))
	if err != nil {
		t.Fatalf("Load without sign-in config in real mode: %v", err)
	}
	if cfg.PublicBaseURL != "" || cfg.SignInClientID != "" || cfg.PlatformOperators != nil {
		t.Errorf("Load read sign-in settings: %+v", cfg)
	}
	// Even invalid sign-in settings don't stop the worker or migrate.
	if _, err := config.Load(env(map[string]string{config.EnvDatabaseURL: validDB, config.EnvPlatformOperators: "bad"})); err != nil {
		t.Errorf("Load with an invalid %s: %v", config.EnvPlatformOperators, err)
	}
}
