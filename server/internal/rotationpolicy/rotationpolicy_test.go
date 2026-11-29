package rotationpolicy_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/apitest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy/policytest"
)

// The vectors in testdata/vectors.json are shared with the web client's
// tests, which run them against its mirror of these rules.
type vectors struct {
	Comment          []string `json:"$comment"`
	ValidateDefaults []struct {
		Name     string                        `json:"name"`
		Defaults json.RawMessage               `json:"defaults"`
		Policies []rotationpolicy.TenantPolicy `json:"policies"`
		expectation
	} `json:"validateDefaults"`
	Resolve []struct {
		Name      string                      `json:"name"`
		Defaults  json.RawMessage             `json:"defaults"`
		Overrides rotationpolicy.Overrides    `json:"overrides"`
		Policy    rotationpolicy.TenantPolicy `json:"policy"`
		Effective *rotationpolicy.Effective   `json:"effective"`
		expectation
	} `json:"resolve"`
	ResolveTeam []struct {
		Name      string                      `json:"name"`
		Defaults  json.RawMessage             `json:"defaults"`
		Team      rotationpolicy.TeamDefaults `json:"team"`
		Overrides rotationpolicy.Overrides    `json:"overrides"`
		Policy    rotationpolicy.TenantPolicy `json:"policy"`
		Values    rotationpolicy.Values       `json:"values"`
		Effective *rotationpolicy.Effective   `json:"effective"`
		expectation
	} `json:"resolveTeam"`
	ValidateTeamDefaults []struct {
		Name                 string                        `json:"name"`
		Defaults             json.RawMessage               `json:"defaults"`
		Team                 rotationpolicy.TeamDefaults   `json:"team"`
		Policies             []rotationpolicy.TenantPolicy `json:"policies"`
		LockedByOrganization []string                      `json:"lockedByOrganization"`
		expectation
	} `json:"validateTeamDefaults"`
}

// expectation is what a vector expects of the violations.
type expectation struct {
	Violations [][2]string `json:"violations"`
	// No message may contain any of ForbiddenHints, and some message must
	// contain each of RequiredHints, ignoring case.
	ForbiddenHints []string `json:"forbiddenHints"`
	RequiredHints  []string `json:"requiredHints"`
}

func (x expectation) check(t *testing.T, err error) {
	t.Helper()
	var v rotationpolicy.Violations
	if err != nil && !errors.As(err, &v) {
		t.Fatalf("error %v isn't Violations", err)
	}
	got := make([]string, len(v))
	var messages []string
	for i, y := range v {
		if y.Message == "" {
			t.Errorf("%s %s has no message", y.Field, y.Rule)
		}
		got[i] = y.Field + " " + string(y.Rule)
		messages = append(messages, strings.ToLower(y.Message))
	}
	want := make([]string, len(x.Violations))
	for i, w := range x.Violations {
		want[i] = w[0] + " " + w[1]
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("violations = %q, want %q\n%v", got, want, err)
	}
	for _, h := range x.ForbiddenHints {
		for _, m := range messages {
			if strings.Contains(m, strings.ToLower(h)) {
				t.Errorf("a message suggests %q, which it mustn't: %s", h, m)
			}
		}
	}
	for _, h := range x.RequiredHints {
		if !slices.ContainsFunc(messages, func(m string) bool { return strings.Contains(m, strings.ToLower(h)) }) {
			t.Errorf("no message suggests %q:\n%s", h, strings.Join(messages, "\n"))
		}
	}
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
	if len(v.ValidateDefaults) == 0 || len(v.Resolve) == 0 || len(v.ResolveTeam) == 0 || len(v.ValidateTeamDefaults) == 0 {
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
	for k, raw := range keys {
		var dst any
		switch k {
		case "lifetime":
			d.Lifetime = rotationpolicy.LifetimeDefault{}
			dst = &d.Lifetime
		case "rotationThreshold":
			d.RotationThreshold = rotationpolicy.DaysDefault{}
			dst = &d.RotationThreshold
		case "headsUpOffset":
			d.HeadsUpOffset = rotationpolicy.DaysDefault{}
			dst = &d.HeadsUpOffset
		case "deletionWarningOffset":
			d.DeletionWarningOffset = rotationpolicy.DaysDefault{}
			dst = &d.DeletionWarningOffset
		case "unmanagedExpiryWarningOffsets":
			d.UnmanagedExpiryWarningOffsets = rotationpolicy.OffsetsDefault{}
			dst = &d.UnmanagedExpiryWarningOffsets
		default:
			t.Fatalf("vector defaults have an unknown key %q", k)
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(dst); err != nil {
			t.Fatalf("vector defaults %q: %v", k, err)
		}
	}
	return d
}

func TestValidateDefaultsVectors(t *testing.T) {
	for _, tc := range loadVectors(t).ValidateDefaults {
		t.Run(tc.Name, func(t *testing.T) {
			tc.check(t, rotationpolicy.ValidateDefaults(defaultsFrom(t, tc.Defaults), tc.Policies))
		})
	}
}

func TestResolveVectors(t *testing.T) {
	for _, tc := range loadVectors(t).Resolve {
		t.Run(tc.Name, func(t *testing.T) {
			got, err := rotationpolicy.Resolve(defaultsFrom(t, tc.Defaults), tc.Overrides, tc.Policy)
			tc.check(t, err)
			if err != nil {
				return
			}
			if tc.Effective == nil {
				t.Fatal("a vector with no violations needs an effective result")
			}
			if got != *tc.Effective {
				t.Errorf("effective = %+v, want %+v", got, *tc.Effective)
			}
		})
	}
}

func TestResolveTeamVectors(t *testing.T) {
	for _, tc := range loadVectors(t).ResolveTeam {
		t.Run(tc.Name, func(t *testing.T) {
			d := defaultsFrom(t, tc.Defaults)
			if got := rotationpolicy.Layer(d, tc.Team, tc.Overrides); got != tc.Values {
				t.Errorf("values = %+v, want %+v", got, tc.Values)
			}
			got, err := rotationpolicy.ResolveTeam(d, tc.Team, tc.Overrides, tc.Policy)
			tc.check(t, err)
			if err != nil {
				return
			}
			if tc.Effective == nil {
				t.Fatal("a vector with no violations needs an effective result")
			}
			if got != *tc.Effective {
				t.Errorf("effective = %+v, want %+v", got, *tc.Effective)
			}
		})
	}
}

func TestValidateTeamDefaultsVectors(t *testing.T) {
	for _, tc := range loadVectors(t).ValidateTeamDefaults {
		t.Run(tc.Name, func(t *testing.T) {
			err := rotationpolicy.ValidateTeamDefaults(defaultsFrom(t, tc.Defaults), tc.Team, tc.Policies)
			if locked, ok := errors.AsType[*rotationpolicy.TeamLockedByOrganizationError](err); ok {
				if !slices.Equal(locked.Fields, tc.LockedByOrganization) {
					t.Errorf("locked by the Organization: %q, want %q", locked.Fields, tc.LockedByOrganization)
				}
				return
			}
			if len(tc.LockedByOrganization) > 0 {
				t.Fatalf("err = %v, want the Organization to Lock %q", err, tc.LockedByOrganization)
			}
			tc.check(t, err)
		})
	}
}

// TestLayerEveryCombination checks the precedence in every combination of
// an Organization Lock, a Team value and Lock, and a binding's own value,
// for each of the four values, against the rule written out: the first of
// an Organization Lock, a Team Lock, the binding's own, the Team's, the
// Organization's. ResolveTeam agrees, wherever the values resolve, and
// refuses an override of a Locked value that differs from it.
func TestLayerEveryCombination(t *testing.T) {
	for _, c := range policytest.Combinations() {
		t.Run(c.String(), func(t *testing.T) {
			want := c.Want()
			got := c.Layer()
			if got != want {
				t.Fatalf("Layer = %+v, want %+v", got, want)
			}
			e, err := rotationpolicy.ResolveTeam(c.Defaults, c.Team, c.Overrides, rotationpolicy.TenantPolicy{})
			var v rotationpolicy.Violations
			switch {
			case errors.As(err, &v):
				refusedLock := slices.ContainsFunc(v, func(x rotationpolicy.Violation) bool { return x.Rule == rotationpolicy.RuleLocked })
				if refusedLock != c.OverridesALock() {
					t.Errorf("refused an override of a Locked value: %v, want %v: %v", refusedLock, c.OverridesALock(), err)
				}
			case err != nil:
				t.Fatal(err)
			case c.OverridesALock():
				t.Error("an override of a Locked value that differs from it resolved")
			case e != want.Effective():
				t.Errorf("effective = %+v, want %+v", e, want.Effective())
			}
		})
	}
}

// specRules are the rules in openapi.yaml's ViolationRule enum: every rule
// the API can return.
func specRules(t *testing.T) []string {
	t.Helper()
	spec, err := apitest.Spec()
	if err != nil {
		t.Fatal(err)
	}
	schema, ok := spec.Components.Schemas["ViolationRule"]
	if !ok || schema.Value == nil || len(schema.Value.Enum) == 0 {
		t.Fatal("openapi.yaml has no ViolationRule enum")
	}
	rules := make([]string, len(schema.Value.Enum))
	for i, r := range schema.Value.Enum {
		s, ok := r.(string)
		if !ok {
			t.Fatalf("ViolationRule enum value %v isn't a string", r)
		}
		rules[i] = s
	}
	return rules
}

// TestVectorsCoverEveryRule fails when a rule in openapi.yaml has no vector
// that breaks it, so a new rule can't go untested in either
// implementation, or when a vector expects a rule the API doesn't
// document. The vector tests already fail if an implementation returns a
// rule the vectors don't expect.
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
	for _, tc := range v.ResolveTeam {
		for _, p := range tc.Violations {
			seen[p[1]] = true
		}
	}
	for _, tc := range v.ValidateTeamDefaults {
		for _, p := range tc.Violations {
			seen[p[1]] = true
		}
	}
	rules := specRules(t)
	for _, r := range rules {
		if !seen[r] {
			t.Errorf("no vector breaks rule %s: add one to testdata/vectors.json", r)
		}
	}
	for r := range seen {
		if !slices.Contains(rules, r) {
			t.Errorf("a vector expects rule %s, which isn't in openapi.yaml's ViolationRule enum", r)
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

	l := rotationpolicy.LifetimeDefault{Days: 180, AllowedDays: []int{365, 180}}
	if !l.Equal(rotationpolicy.LifetimeDefault{Days: 180, AllowedDays: []int{180, 365}}) {
		t.Error("Lifetimes differing only in the order of the allowed Lifetimes aren't Equal")
	}
	for _, o := range []rotationpolicy.LifetimeDefault{
		{Days: 365, AllowedDays: []int{180, 365}},
		{Days: 180, Locked: true, AllowedDays: []int{180, 365}},
		{Days: 180, AllowedDays: []int{180}},
	} {
		if l.Equal(o) {
			t.Errorf("%+v is Equal to %+v", l, o)
		}
	}
	if l.AllowedDays[0] != 365 {
		t.Error("Equal sorted the allowed Lifetimes it was called on")
	}
}

func TestBuiltinIsValid(t *testing.T) {
	if err := rotationpolicy.ValidateDefaults(rotationpolicy.Builtin(), nil); err != nil {
		t.Fatal(err)
	}
	// Builtin returns a fresh copy each time.
	b := rotationpolicy.Builtin()
	b.Lifetime.AllowedDays[0] = 1
	if rotationpolicy.Builtin().Lifetime.AllowedDays[0] != 90 || rotationpolicy.Lifetimes[0] != 90 {
		t.Error("Builtin shares its slices")
	}
}

// TestResolveUnderLocks covers Resolve with every default Locked but the
// deletion-warning offset: an override that differs from a Locked default
// is refused, one that equals it changes nothing, and WithoutLocked drops
// exactly the overrides of Locked defaults, so what it keeps resolves.
func TestResolveUnderLocks(t *testing.T) {
	d := rotationpolicy.Builtin()
	d.Lifetime.Locked = true
	d.RotationThreshold = rotationpolicy.DaysDefault{Days: 30, Locked: true}
	d.HeadsUpOffset = rotationpolicy.DaysDefault{Days: 40, Locked: true}
	locked := rotationpolicy.Effective{LifetimeDays: 180, RotationThresholdDays: 30, HeadsUpOffsetDays: 40, DeletionWarningOffsetDays: 15}

	stale := rotationpolicy.Overrides{
		LifetimeDays: new(90), RotationThresholdDays: new(21), HeadsUpOffsetDays: new(35), DeletionWarningOffsetDays: new(10),
	}
	_, err := rotationpolicy.Resolve(d, stale, rotationpolicy.TenantPolicy{})
	var v rotationpolicy.Violations
	if !errors.As(err, &v) {
		t.Fatalf("Resolve(stale) err = %v, want Violations", err)
	}
	var fields []string
	for _, x := range v {
		if x.Rule == rotationpolicy.RuleLocked {
			fields = append(fields, x.Field)
		}
	}
	slices.Sort(fields)
	if want := []string{"headsUpOffsetDays", "lifetimeDays", "rotationThresholdDays"}; !slices.Equal(fields, want) {
		t.Errorf("locked violations on %q, want %q", fields, want)
	}

	same := rotationpolicy.Overrides{LifetimeDays: new(180), RotationThresholdDays: new(30), HeadsUpOffsetDays: new(40)}
	if got, err := rotationpolicy.Resolve(d, same, rotationpolicy.TenantPolicy{}); err != nil || got != locked {
		t.Errorf("Resolve(same) = %+v, %v; want %+v", got, err, locked)
	}

	kept := stale.WithoutLocked(d)
	if kept != (rotationpolicy.Overrides{DeletionWarningOffsetDays: stale.DeletionWarningOffsetDays}) {
		t.Errorf("WithoutLocked = %+v, want only the deletion-warning offset", kept)
	}
	want := locked
	want.DeletionWarningOffsetDays = 10
	if got, err := rotationpolicy.Resolve(d, kept, rotationpolicy.TenantPolicy{}); err != nil || got != want {
		t.Errorf("Resolve(WithoutLocked) = %+v, %v; want %+v", got, err, want)
	}
	if got := stale.WithoutLocked(rotationpolicy.Builtin()); got != stale {
		t.Errorf("WithoutLocked with nothing Locked = %+v, want %+v", got, stale)
	}
}
