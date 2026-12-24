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
	ForTeam []struct {
		Name     string                      `json:"name"`
		Defaults json.RawMessage             `json:"defaults"`
		Team     rotationpolicy.TeamDefaults `json:"team"`
		Values   rotationpolicy.Values       `json:"values"`
	} `json:"forTeam"`
	ValidateSchedule []struct {
		Name     string                      `json:"name"`
		Defaults json.RawMessage             `json:"defaults"`
		Team     rotationpolicy.TeamDefaults `json:"team"`
		Saved    json.RawMessage             `json:"saved"`
		Schedule json.RawMessage             `json:"schedule"`
		Policy   rotationpolicy.TenantPolicy `json:"policy"`
		expectation
	} `json:"validateSchedule"`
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
	if len(v.ValidateDefaults) == 0 || len(v.ForTeam) == 0 || len(v.ValidateSchedule) == 0 || len(v.ValidateTeamDefaults) == 0 {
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
		case "gracePeriod":
			d.GracePeriod = rotationpolicy.DaysDefault{}
			dst = &d.GracePeriod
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

// scheduleFrom applies the values a vector gives over from.
func scheduleFrom(t *testing.T, from rotationpolicy.Schedule, patch json.RawMessage) rotationpolicy.Schedule {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(patch))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&from); err != nil {
		t.Fatalf("vector schedule %s: %v", patch, err)
	}
	return from
}

func TestForTeamVectors(t *testing.T) {
	for _, tc := range loadVectors(t).ForTeam {
		t.Run(tc.Name, func(t *testing.T) {
			if got := rotationpolicy.ForTeam(defaultsFrom(t, tc.Defaults), tc.Team); got != tc.Values {
				t.Errorf("values = %+v, want %+v", got, tc.Values)
			}
		})
	}
}

func TestValidateScheduleVectors(t *testing.T) {
	for _, tc := range loadVectors(t).ValidateSchedule {
		t.Run(tc.Name, func(t *testing.T) {
			d := defaultsFrom(t, tc.Defaults)
			from := rotationpolicy.ForTeam(d, tc.Team).Schedule()
			var saved *rotationpolicy.Schedule
			if tc.Saved != nil {
				from = scheduleFrom(t, rotationpolicy.Builtin().Schedule(), tc.Saved)
				saved = &from
			}
			tc.check(t, rotationpolicy.ValidateSchedule(d, tc.Team, scheduleFrom(t, from, tc.Schedule), saved, tc.Policy))
		})
	}
}

// TestScheduleCheck covers what a rotation holds its binding to: the order
// of its own values and the Entra tenant's limit. It takes no defaults, so no
// Lock or longest Lifetime can stop one.
func TestScheduleCheck(t *testing.T) {
	limit := rotationpolicy.TenantPolicy{EntraTenant: "Contoso", MaxPasswordLifetimeDays: new(365)}
	for _, tc := range []struct {
		name  string
		with  func(*rotationpolicy.Schedule)
		rules []rotationpolicy.Rule
	}{
		{"the built-in defaults", func(*rotationpolicy.Schedule) {}, nil},
		{"a Lifetime of the Entra tenant's limit", func(s *rotationpolicy.Schedule) { s.LifetimeDays = 365 }, nil},
		{
			"a Lifetime over it", func(s *rotationpolicy.Schedule) { s.LifetimeDays = 366 },
			[]rotationpolicy.Rule{rotationpolicy.RuleLifetimePolicyCap},
		},
		{
			"values out of order", func(s *rotationpolicy.Schedule) { s.HeadsUpOffsetDays, s.DeletionWarningOffsetDays = 20, 35 },
			[]rotationpolicy.Rule{rotationpolicy.RuleHeadsUpAboveThreshold, rotationpolicy.RuleDeletionWarningBelowThreshold},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := rotationpolicy.Builtin().Schedule()
			tc.with(&s)
			err := s.Check(limit)
			var v rotationpolicy.Violations
			if err != nil && !errors.As(err, &v) {
				t.Fatalf("error %v isn't Violations", err)
			}
			var rules []rotationpolicy.Rule
			for _, x := range v {
				rules = append(rules, x.Rule)
			}
			if !slices.Equal(rules, tc.rules) {
				t.Errorf("rules broken = %q, want %q", rules, tc.rules)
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
	for _, tc := range v.ValidateSchedule {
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
	d.UnmanagedExpiryWarningOffsets.Days = []int{7, 30, 14}
	n := d.Normalized()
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
	d = rotationpolicy.Builtin()
	d.Lifetime.MaxDays = 365
	if d.Equal(rotationpolicy.Builtin()) {
		t.Error("defaults differing in the longest Lifetime are Equal")
	}
}

func TestBuiltinIsValid(t *testing.T) {
	if err := rotationpolicy.ValidateDefaults(rotationpolicy.Builtin(), nil); err != nil {
		t.Fatal(err)
	}
}
