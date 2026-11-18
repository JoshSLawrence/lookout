package bindings

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
)

// TestCheckOwnerParsesTheTag covers issue #166: checkOwner reads the
// lookout-app-id tag as an application ID, in any form uuid.Parse accepts,
// so a tag naming this app registration in another form than the canonical
// one Lookout writes passes. It refuses one naming another app
// registration, saying which, and one that isn't an application ID, saying
// so without the tag's text.
func TestCheckOwnerParsesTheTag(t *testing.T) {
	this := uuid.MustParse("6f1d2c3b-4a59-4e8d-9c7b-1a2b3c4d5e6f")
	other := uuid.MustParse("0a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d")
	canonical := this.String()
	hex := strings.ReplaceAll(canonical, "-", "")
	tagged := func(tag string) azure.SecretState {
		return azure.SecretState{Exists: true, Tags: map[string]string{azure.TagAppID: tag, azure.TagKeyID: uuid.NewString()}}
	}

	for name, state := range map[string]azure.SecretState{
		"no Key Vault secret":   {},
		"no lookout-app-id tag": {Exists: true, Tags: map[string]string{"owner": "payroll"}},
		"a blank tag":           tagged("  "),
		"canonical":             tagged(canonical),
		"upper case, padded":    tagged(" " + strings.ToUpper(canonical) + "\t"),
		"in braces":             tagged("{" + canonical + "}"),
		"a URN":                 tagged("urn:uuid:" + canonical),
		"an upper-case URN":     tagged("URN:UUID:" + strings.ToUpper(canonical)),
		"32 hex digits":         tagged(hex),
		"32 upper-case hex":     tagged(strings.ToUpper(hex)),
	} {
		if err := checkOwner(state, this); err != nil {
			t.Errorf("%s: refused, %v", name, err)
		}
	}

	for name, tag := range map[string]string{
		"canonical":     other.String(),
		"in braces":     "{" + other.String() + "}",
		"a URN":         "urn:uuid:" + strings.ToUpper(other.String()),
		"32 hex digits": strings.ReplaceAll(other.String(), "-", ""),
	} {
		err := checkOwner(tagged(tag), this)
		if err == nil || err.AppID != other.String() {
			t.Errorf("another app registration's ID, %s: %#v, want a refusal naming %s", name, err, other)
			continue
		}
		if msg := err.Error(); !strings.Contains(msg, "another app registration") || !strings.Contains(msg, other.String()) {
			t.Errorf("another app registration's ID, %s: the error doesn't say whose: %s", name, msg)
		}
	}

	for name, tag := range map[string]string{
		"in parentheses":        "(" + canonical + ")",
		"one brace":             "{" + canonical,
		"truncated":             canonical[:35],
		"a non-hex digit":       "g" + canonical[1:],
		"31 hex digits":         hex[:31],
		"another URN namespace": "urn:uid:" + canonical,
		"prefixed":              "app " + canonical,
		"text":                  "Urgent: sign in at https://phish.example to keep access",
	} {
		err := checkOwner(tagged(tag), this)
		if err == nil || err.AppID != "" {
			t.Errorf("%s: %#v, want a refusal naming no application ID", name, err)
			continue
		}
		msg := err.Error()
		if !strings.Contains(msg, "isn't an application ID") || strings.Contains(msg, "another app registration") {
			t.Errorf("%s: the error doesn't say the tag isn't an application ID: %s", name, msg)
		}
		if strings.Contains(msg, canonical[:8]) || strings.Contains(msg, "phish") {
			t.Errorf("%s: the error holds the tag's text: %s", name, msg)
		}
	}
}
