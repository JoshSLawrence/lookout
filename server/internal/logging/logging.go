// Package logging builds Lookout's structured JSON logger and keeps
// credentials out of the log.
//
// Two layers of redaction apply:
//   - Values wrapped in Secret always log as "[REDACTED]", whatever their key.
//   - Attributes whose key names a credential (password, token, client_secret,
//     authorization and so on) are redacted even if the caller forgot to wrap
//     the value.
//
// Wrap values in Secret at the point they're read; the key-based rule is a
// safety net, not the main defence.
package logging

import (
	"io"
	"log/slog"
	"strings"
)

// Redacted is what a redacted value logs as.
const Redacted = "[REDACTED]"

// Secret holds a credential. It logs, prints and marshals as Redacted, so it
// can't reach the log by accident. Call Reveal to use the value.
type Secret string

// Reveal returns the underlying value.
func (s Secret) Reveal() string { return string(s) }

// LogValue implements slog.LogValuer.
func (Secret) LogValue() slog.Value { return slog.StringValue(Redacted) }

// String implements fmt.Stringer.
func (Secret) String() string { return Redacted }

// GoString implements fmt.GoStringer, which covers %#v.
func (Secret) GoString() string { return Redacted }

// MarshalText implements encoding.TextMarshaler, which covers JSON too.
func (Secret) MarshalText() ([]byte, error) { return []byte(Redacted), nil }

// sensitiveKeys are attribute keys, normalised by normaliseKey, whose values
// are always redacted.
var sensitiveKeys = map[string]bool{
	"authorization": true,
	"cookie":        true,
	"setcookie":     true,
	"apikey":        true,
	"privatekey":    true,
	"masterkey":     true,
	"databaseurl":   true,
	"dsn":           true,
	"passwd":        true,
}

// sensitiveSuffixes redact keys such as "password", "client_secret" or
// "access_token" but leave identifiers such as "client_secret_id" alone.
var sensitiveSuffixes = []string{"password", "secret", "token"}

func normaliseKey(key string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '_', '-', '.', ' ':
			return -1
		}
		return r
	}, strings.ToLower(key))
}

// secretValueMarkers redact keys that hold a secret's value under another
// name: Graph returns a new client secret as "secretText", and code tends to
// say "client_secret_value" or "keyVaultSecretValue". A key matches when one
// of these follows "secret" anywhere in it.
var secretValueMarkers = []string{"value", "text"}

// IsSensitiveKey reports whether an attribute with this key is redacted.
// Matching ignores case and the separators _ - . and space.
func IsSensitiveKey(key string) bool {
	k := normaliseKey(key)
	if sensitiveKeys[k] {
		return true
	}
	for _, s := range sensitiveSuffixes {
		if strings.HasSuffix(k, s) {
			return true
		}
	}
	if i := strings.Index(k, "secret"); i >= 0 {
		rest := k[i+len("secret"):]
		for _, m := range secretValueMarkers {
			if strings.Contains(rest, m) {
				return true
			}
		}
	}
	return false
}

func redact(_ []string, a slog.Attr) slog.Attr {
	if a.Value.Kind() != slog.KindGroup && IsSensitiveKey(a.Key) {
		return slog.String(a.Key, Redacted)
	}
	return a
}

// New returns a JSON logger that writes to w at the given level and redacts
// credentials.
func New(w io.Writer, level slog.Leveler) *slog.Logger {
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{
		Level:       level,
		ReplaceAttr: redact,
	}))
}
