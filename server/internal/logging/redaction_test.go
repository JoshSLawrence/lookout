package logging_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
)

// canary stands in for a credential. No test output below may contain it.
const canary = "canary-7c1f-logging-credential-value"

// TestRedactionReachesNestedGroups covers credentials under sensitive keys
// inside groups, groups added with WithGroup, and attributes added with
// With: each is redacted wherever it sits, at every level.
func TestRedactionReachesNestedGroups(t *testing.T) {
	var buf bytes.Buffer
	log := logging.New(&buf, slog.LevelDebug)
	log.Debug("debug", slog.Group("conn", slog.String("client_secret", canary),
		slog.Group("inner", slog.String("access_token", canary), slog.Group("deeper", "password", canary))))
	log.With("client_secret", canary).WithGroup("graph").Info("info", "refresh_token", canary)
	log.WithGroup("a").WithGroup("b").Warn("warn", slog.Group("c", "secretText", canary))
	log.Error("error", slog.Group("headers", "Authorization", canary, "Cookie", canary))
	log.Log(context.Background(), slog.LevelError+4, "above error", "api_key", canary)
	out := buf.String()
	if strings.Contains(out, canary) {
		t.Fatalf("the log holds a credential:\n%s", out)
	}
	for _, level := range []string{"DEBUG", "INFO", "WARN", "ERROR"} {
		if !strings.Contains(out, `"level":"`+level) {
			t.Errorf("no %s line was logged, so the test didn't reach that level:\n%s", level, out)
		}
	}
}

// credentials is a struct holding a Secret, as azure.Credentials does.
type credentials struct {
	ClientID string
	Current  logging.Secret
	Nested   struct{ Value logging.Secret }
	Pointer  *logging.Secret
	List     []logging.Secret
	Map      map[string]logging.Secret
}

// TestSecretInsideValuesStaysRedacted covers a Secret logged inside
// another value: a struct, a pointer, a slice, a map or an error, through
// slog's JSON handler and through fmt, so a whole credentials struct can
// be logged by mistake without its value.
func TestSecretInsideValuesStaysRedacted(t *testing.T) {
	s := logging.Secret(canary)
	c := credentials{ClientID: "client", Current: s, Pointer: &s, List: []logging.Secret{s}, Map: map[string]logging.Secret{"k": s}}
	c.Nested.Value = s
	wrapped := fmt.Errorf("token request for %s: %w", c.Current, errors.New("refused"))

	var buf bytes.Buffer
	log := logging.New(&buf, slog.LevelDebug)
	log.Info("creds", "harmless", c, "ptr", &c, "err", wrapped, "list", []any{s, &s})
	if strings.Contains(buf.String(), canary) {
		t.Fatalf("the log holds the value:\n%s", buf.String())
	}

	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%10s", "%-12v"} {
		for what, v := range map[string]any{"a Secret": s, "a struct holding one": c, "a pointer to one": &s, "an error wrapping one": wrapped} {
			if out := fmt.Sprintf(verb, v); strings.Contains(out, canary) || strings.Contains(out, fmt.Sprintf("%x", canary)) {
				t.Errorf("%s formats %s with its value: %s", verb, what, out)
			}
		}
	}
	b, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), canary) {
		t.Errorf("JSON of a struct holding a Secret holds its value: %s", b)
	}
}

// TestKeyRedactionStopsAtAttributes pins down what the key-based safety
// net can't do: it redacts slog attributes by key, not text inside a
// value. A credential inside an error's text, such as a token endpoint
// error that echoes the form it was sent, or under a sensitive key inside
// a map or a struct of plain strings, reaches the log as is. Keeping it
// out is the job of the code that builds those values: wrap credentials
// in Secret, and build errors without request bodies (see package azure's
// TestTokenErrorsNeverEchoTheRequest). If redaction gets smarter and this
// fails, update it.
func TestKeyRedactionStopsAtAttributes(t *testing.T) {
	for name, v := range map[string]any{
		"an error's text": errors.New("invalid_client: client_id=x&client_secret=" + canary),
		"a map":           map[string]any{"client_secret": canary},
		"a struct":        struct{ ClientSecret string }{canary},
	} {
		var buf bytes.Buffer
		logging.New(&buf, slog.LevelInfo).Info("logged by mistake", "harmless", v)
		if !strings.Contains(buf.String(), canary) {
			t.Errorf("redaction now reaches inside %s; update this test and its comment:\n%s", name, buf.String())
		}
	}
}
