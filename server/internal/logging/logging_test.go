package logging_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
)

const value = "s3cr3t-value"

func TestSecretNeverLogsItsValue(t *testing.T) {
	var buf bytes.Buffer
	log := logging.New(&buf, slog.LevelInfo)
	s := logging.Secret(value)

	log.Info("rotated", "harmless_key", s, slog.Group("nested", "also_harmless", s))
	if strings.Contains(buf.String(), value) {
		t.Fatalf("log contains the secret value: %s", buf.String())
	}
	if !strings.Contains(buf.String(), logging.Redacted) {
		t.Fatalf("log does not contain %q: %s", logging.Redacted, buf.String())
	}

	for _, out := range []string{fmt.Sprint(s), fmt.Sprintf("%v %s %#v", s, s, s)} {
		if strings.Contains(out, value) {
			t.Errorf("formatting leaks the secret value: %q", out)
		}
	}
	b, err := json.Marshal(struct{ S logging.Secret }{s})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), value) {
		t.Errorf("JSON leaks the secret value: %s", b)
	}
	if s.Reveal() != value {
		t.Errorf("Reveal = %q, want %q", s.Reveal(), value)
	}
}

func TestSensitiveKeysAreRedacted(t *testing.T) {
	var buf bytes.Buffer
	log := logging.New(&buf, slog.LevelInfo)
	log.Info("request",
		"password", value,
		"client_secret", value,
		"Authorization", value,
		slog.Group("graph", "access-token", value),
		"client_secret_id", "kept",
	)
	if strings.Contains(buf.String(), value) {
		t.Fatalf("log contains a sensitive value: %s", buf.String())
	}
	if !strings.Contains(buf.String(), `"client_secret_id":"kept"`) {
		t.Errorf("identifier was redacted: %s", buf.String())
	}
}

func TestIsSensitiveKey(t *testing.T) {
	for key, want := range map[string]bool{
		"password":         true,
		"DB_PASSWORD":      true,
		"client_secret":    true,
		"refresh_token":    true,
		"set-cookie":       true,
		"database_url":     true,
		"client_secret_id": false,
		"key_id":           false,
		"app_registration": false,
		"version":          false,
	} {
		if got := logging.IsSensitiveKey(key); got != want {
			t.Errorf("IsSensitiveKey(%q) = %v, want %v", key, got, want)
		}
	}
}

// ADR-0002: generated client secret values never reach the log, whatever
// the key holding them is called.
func TestSecretValueKeysAreRedacted(t *testing.T) {
	keys := []string{
		"secretText", // Graph's passwordCredential field
		"SECRETTEXT",
		"secret_text",
		"client_secret_value",
		"CLIENT_SECRET_VALUE",
		"ClientSecretValue",
		"keyVaultSecretValue",
		"new-secret-value",
		"secret.value",
	}
	for _, key := range keys {
		if !logging.IsSensitiveKey(key) {
			t.Errorf("IsSensitiveKey(%q) = false, want true", key)
		}
	}

	var buf bytes.Buffer
	log := logging.New(&buf, slog.LevelInfo)
	for _, key := range keys {
		log.Info("rotated", key, value, slog.Group("graph", key, value))
	}
	if strings.Contains(buf.String(), value) {
		t.Fatalf("log contains a client secret value: %s", buf.String())
	}

	for _, key := range []string{"client_secret_id", "secret_count", "key_vault_secret_name", "value", "text"} {
		if logging.IsSensitiveKey(key) {
			t.Errorf("IsSensitiveKey(%q) = true, want false", key)
		}
	}
}

func TestOutputIsJSON(t *testing.T) {
	var buf bytes.Buffer
	logging.New(&buf, slog.LevelInfo).Info("hello", "n", 1)
	var m map[string]any
	if err := json.Unmarshal(buf.Bytes(), &m); err != nil {
		t.Fatalf("log line is not JSON: %v: %s", err, buf.String())
	}
	if m["msg"] != "hello" {
		t.Errorf("msg = %v, want hello", m["msg"])
	}
}
