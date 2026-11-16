package rotationpolicy_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy"
)

// The vectors in testdata/vectors.json are shared with the web client's
// tests, which run them against its mirror of these rules.
type vectors struct {
	Comment          []string `json:"$comment"`
	ValidateDefaults []struct {
		Name       string                      `json:"name"`
		Defaults   json.RawMessage             `json:"defaults"`
		Policy     rotationpolicy.TenantPolicy `json:"policy"`
		Violations [][2]string                 `json:"violations"`
	} `json:"validateDefaults"`
	Resolve []struct {
		Name       string                      `json:"name"`
		Defaults   json.RawMessage             `json:"defaults"`
		Overrides  rotationpolicy.Overrides    `json:"overrides"`
		Policy     rotationpolicy.TenantPolicy `json:"policy"`
		Violations [][2]string                 `json:"violations"`
		Effective  *rotationpolicy.Effective   `json:"effective"`
	} `json:"resolve"`
}

func loadVectors(t *testing.T) vectors {
	t.Helper()
	raw, err := os.ReadFile("testdata/vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("decode testdata/vectors.json: %v", err)
	}
	if len(v.ValidateDefaults) == 0 || len(v.Resolve) == 0 {
		t.Fatal("testdata/vectors.json has no vectors")
	}
	return v
}

// defaultsFrom applies a vector's defaults over the built-in ones. Each
// top-level key the vector gives replaces that default whole.
func defaultsFrom(t *testing.T, patch json.RawMessage) rotationpolicy.Defaults {
	t.Helper()
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(patch, &keys); err != nil {
		t.Fatal(err)
	}
	d := rotationpolicy.Builtin()
	fields := map[string]any{
		"lifetime":                      &d.Lifetime,
		"rotationThreshold":             &d.RotationThreshold,
		"headsUpOffset":                 &d.HeadsUpOffset,
		"deletionWarningOffset":         &d.DeletionWarningOffset,
		"unmanagedExpiryWarningOffsets": &d.UnmanagedExpiryWarningOffsets,
	}
	for k, raw := range keys {
		dst, ok := fields[k]
		if !ok {
			t.Fatalf("vector defaults have an unknown key %q", k)
		}
		// Decode into a zero value, so the key replaces the default whole.
		switch p := dst.(type) {
		case *rotationpolicy.LifetimeDefault:
			*p = rotationpolicy.LifetimeDefault{}
		case *rotationpolicy.DaysDefault:
			*p = rotationpolicy.DaysDefault{}
		case *rotationpolicy.OffsetsDefault:
			*p = rotationpolicy.OffsetsDefault{}
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(dst); err != nil {
			t.Fatalf("vector defaults %q: %v", k, err)
		}
	}
	return d
}

// pairs turns an error from the package into sorted "field rule" pairs,
// checking each violation has a message.
func pairs(t *testing.T, err error) []string {
	t.Helper()
	if err == nil {
		return []string{}
	}
	var v rotationpolicy.Violations
	if !errors.As(err, &v) {
		t.Fatalf("error %v isn't Violations", err)
	}
	out := make([]string, len(v))
	for i, x := range v {
		if x.Message == "" {
			t.Errorf("%s %s has no message", x.Field, x.Rule)
		}
		out[i] = x.Field + " " + string(x.Rule)
	}
	slices.Sort(out)
	return out
}

func wantPairs(want [][2]string) []string {
	out := make([]string, len(want))
	for i, w := range want {
		out[i] = w[0] + " " + w[1]
	}
	slices.Sort(out)
	return out
}

func TestValidateDefaultsVectors(t *testing.T) {
	for _, tc := range loadVectors(t).ValidateDefaults {
		t.Run(tc.Name, func(t *testing.T) {
			err := rotationpolicy.ValidateDefaults(defaultsFrom(t, tc.Defaults), tc.Policy)
			if got, want := pairs(t, err), wantPairs(tc.Violations); !slices.Equal(got, want) {
				t.Errorf("violations = %q, want %q\n%v", got, want, err)
			}
		})
	}
}

func TestResolveVectors(t *testing.T) {
	for _, tc := range loadVectors(t).Resolve {
		t.Run(tc.Name, func(t *testing.T) {
			got, err := rotationpolicy.Resolve(defaultsFrom(t, tc.Defaults), tc.Overrides, tc.Policy)
			if g, w := pairs(t, err), wantPairs(tc.Violations); !slices.Equal(g, w) {
				t.Errorf("violations = %q, want %q\n%v", g, w, err)
			}
			if err != nil {
				return
			}
			if tc.Effective == nil {
				t.Fatal("a vector with no violations needs an effective result")
			}
			if fmt.Sprint(got) != fmt.Sprint(*tc.Effective) {
				t.Errorf("effective = %+v, want %+v", got, *tc.Effective)
			}
		})
	}
}

// TestVectorsCoverEveryRule fails when a rule has no vector that breaks it,
// so a new rule can't go untested in either implementation.
func TestVectorsCoverEveryRule(t *testing.T) {
	v := loadVectors(t)
	seen := map[string]bool{}
	for _, tc := range v.ValidateDefaults {
		for _, p := range tc.Violations {
			seen[p[1]] = true
		}
	}
	for _, tc := range v.Resolve {
		for _, p := range tc.Violations {
			seen[p[1]] = true
		}
	}
	for _, r := range []rotationpolicy.Rule{
		rotationpolicy.RuleLifetimeMax,
		rotationpolicy.RuleLifetimeNotOffered,
		rotationpolicy.RuleLifetimePolicyCap,
		rotationpolicy.RuleAllowedLifetimesInvalid,
		rotationpolicy.RuleAllowedLifetimesExcludeDefault,
		rotationpolicy.RuleAllowedLifetimesNeedLock,
		rotationpolicy.RuleDaysPositive,
		rotationpolicy.RuleThresholdBelowLifetime,
		rotationpolicy.RuleHeadsUpAboveThreshold,
		rotationpolicy.RuleHeadsUpBelowLifetime,
		rotationpolicy.RuleDeletionWarningBelowThreshold,
		rotationpolicy.RuleUnmanagedOffsetRange,
		rotationpolicy.RuleUnmanagedOffsetDuplicate,
		rotationpolicy.RuleLocked,
	} {
		if !seen[string(r)] {
			t.Errorf("no vector breaks rule %s: add one to testdata/vectors.json", r)
		}
	}
}

func TestNormalizedAndEqual(t *testing.T) {
	d := rotationpolicy.Builtin()
	d.Lifetime.AllowedDays = []int{730, 90, 180, 545, 365}
	d.UnmanagedExpiryWarningOffsets.Days = []int{7, 30, 14}
	n := d.Normalized()
	if !slices.Equal(n.Lifetime.AllowedDays, rotationpolicy.Lifetimes) {
		t.Errorf("allowed Lifetimes = %v, want ascending", n.Lifetime.AllowedDays)
	}
	if !slices.Equal(n.UnmanagedExpiryWarningOffsets.Days, []int{30, 14, 7}) {
		t.Errorf("Expiry warning offsets = %v, want descending", n.UnmanagedExpiryWarningOffsets.Days)
	}
	if d.UnmanagedExpiryWarningOffsets.Days[0] != 7 {
		t.Error("Normalized changed the defaults it was called on")
	}
	if !d.Equal(rotationpolicy.Builtin()) {
		t.Error("defaults differing only in list order aren't Equal")
	}
	d.RotationThreshold.Locked = true
	if d.Equal(rotationpolicy.Builtin()) {
		t.Error("defaults differing in a lock are Equal")
	}
}

func TestBuiltinIsValid(t *testing.T) {
	if err := rotationpolicy.ValidateDefaults(rotationpolicy.Builtin(), rotationpolicy.TenantPolicy{}); err != nil {
		t.Fatal(err)
	}
	// Builtin returns a fresh copy each time.
	b := rotationpolicy.Builtin()
	b.Lifetime.AllowedDays[0] = 1
	if rotationpolicy.Builtin().Lifetime.AllowedDays[0] != 90 || rotationpolicy.Lifetimes[0] != 90 {
		t.Error("Builtin shares its slices")
	}
}
