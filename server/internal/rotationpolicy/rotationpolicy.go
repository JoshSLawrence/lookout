// Package rotationpolicy holds the rules for an Organization's defaults for
// rotation and notification timing, and for the values a Rotation binding
// takes from them. It's pure: no database, no HTTP.
//
// ValidateDefaults checks the Organization defaults an Organization admin
// saves. Resolve applies a Rotation binding's overrides to the Organization
// defaults and returns the effective values, refusing any override of a
// Locked default.
//
// The web client mirrors these rules in web/src/rotationPolicy.ts, for
// inline validation. Both test suites run the vectors in
// testdata/vectors.json, so the two can't drift apart: change a rule here,
// there and in the vectors together.
package rotationpolicy

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// MaxLifetimeDays is the longest Lifetime Lookout ever gives a client
// secret: 24 months.
const MaxLifetimeDays = 730

// Lifetimes are the Lifetimes, in days, that Lookout offers.
var Lifetimes = []int{90, 180, 365, 545, MaxLifetimeDays}

// MaxOffsetDays bounds every notification offset.
const MaxOffsetDays = MaxLifetimeDays

// Defaults are an Organization's defaults for rotation and notification
// timing. Each can be Locked so that nothing below the Organization can
// override it. The JSON form is the API's.
type Defaults struct {
	Lifetime                      LifetimeDefault `json:"lifetime"`
	RotationThreshold             DaysDefault     `json:"rotationThreshold"`
	HeadsUpOffset                 DaysDefault     `json:"headsUpOffset"`
	DeletionWarningOffset         DaysDefault     `json:"deletionWarningOffset"`
	UnmanagedExpiryWarningOffsets OffsetsDefault  `json:"unmanagedExpiryWarningOffsets"`
}

// LifetimeDefault is the default Lifetime. Locking it limits a Rotation
// binding's Lifetime to AllowedDays; allowing only Days locks it outright.
type LifetimeDefault struct {
	Days   int  `json:"days"`
	Locked bool `json:"locked"`
	// AllowedDays are the Lifetimes a Rotation binding may choose. Unless
	// the Lifetime is Locked, they're every one of Lifetimes.
	AllowedDays []int `json:"allowedDays"`
}

// DaysDefault is a default number of days.
type DaysDefault struct {
	Days   int  `json:"days"`
	Locked bool `json:"locked"`
}

// OffsetsDefault is a default list of offsets, in days before expiry.
type OffsetsDefault struct {
	Days   []int `json:"days"`
	Locked bool  `json:"locked"`
}

// Builtin returns the defaults an Organization starts with.
func Builtin() Defaults {
	return Defaults{
		Lifetime:                      LifetimeDefault{Days: 180, AllowedDays: slices.Clone(Lifetimes)},
		RotationThreshold:             DaysDefault{Days: 30},
		HeadsUpOffset:                 DaysDefault{Days: 40},
		DeletionWarningOffset:         DaysDefault{Days: 15},
		UnmanagedExpiryWarningOffsets: OffsetsDefault{Days: []int{30, 14, 7}},
	}
}

// Normalized returns d with its lists in a canonical order: allowed
// Lifetimes ascending and Expiry warning offsets descending, the order
// they fire in.
func (d Defaults) Normalized() Defaults {
	d.Lifetime.AllowedDays = slices.Clone(d.Lifetime.AllowedDays)
	slices.Sort(d.Lifetime.AllowedDays)
	d.UnmanagedExpiryWarningOffsets.Days = slices.Clone(d.UnmanagedExpiryWarningOffsets.Days)
	slices.Sort(d.UnmanagedExpiryWarningOffsets.Days)
	slices.Reverse(d.UnmanagedExpiryWarningOffsets.Days)
	return d
}

// Equal reports whether d and o are the same defaults, ignoring the order
// of their lists.
func (d Defaults) Equal(o Defaults) bool {
	d, o = d.Normalized(), o.Normalized()
	return d.Lifetime.Days == o.Lifetime.Days && d.Lifetime.Locked == o.Lifetime.Locked &&
		slices.Equal(d.Lifetime.AllowedDays, o.Lifetime.AllowedDays) &&
		d.RotationThreshold == o.RotationThreshold &&
		d.HeadsUpOffset == o.HeadsUpOffset &&
		d.DeletionWarningOffset == o.DeletionWarningOffset &&
		d.UnmanagedExpiryWarningOffsets.Locked == o.UnmanagedExpiryWarningOffsets.Locked &&
		slices.Equal(d.UnmanagedExpiryWarningOffsets.Days, o.UnmanagedExpiryWarningOffsets.Days)
}

// TenantPolicy is what an Entra tenant's app management policy says about
// client secrets.
type TenantPolicy struct {
	// MaxPasswordLifetimeDays is the policy's passwordLifetime restriction,
	// in days, or nil if the Entra tenant has none.
	MaxPasswordLifetimeDays *int `json:"maxPasswordLifetimeDays,omitempty"`
}

// Overrides are the values a Rotation binding sets for itself. Nil means it
// takes the Organization default.
type Overrides struct {
	LifetimeDays              *int `json:"lifetimeDays,omitempty"`
	RotationThresholdDays     *int `json:"rotationThresholdDays,omitempty"`
	HeadsUpOffsetDays         *int `json:"headsUpOffsetDays,omitempty"`
	DeletionWarningOffsetDays *int `json:"deletionWarningOffsetDays,omitempty"`
	// UnmanagedExpiryWarningOffsetsDays is nil to take the default.
	UnmanagedExpiryWarningOffsetsDays []int `json:"unmanagedExpiryWarningOffsetsDays"`
}

// Effective are the values that apply once overrides are resolved against
// the Organization defaults.
type Effective struct {
	LifetimeDays                      int   `json:"lifetimeDays"`
	RotationThresholdDays             int   `json:"rotationThresholdDays"`
	HeadsUpOffsetDays                 int   `json:"headsUpOffsetDays"`
	DeletionWarningOffsetDays         int   `json:"deletionWarningOffsetDays"`
	UnmanagedExpiryWarningOffsetsDays []int `json:"unmanagedExpiryWarningOffsetsDays"`
}

// Rule names a validation rule. Rules are stable: the API returns them and
// the web client matches on them.
type Rule string

// Rules.
const (
	// RuleLifetimeMax: the Lifetime is at most MaxLifetimeDays.
	RuleLifetimeMax Rule = "lifetime_max"
	// RuleLifetimeNotOffered: the Lifetime is one of Lifetimes.
	RuleLifetimeNotOffered Rule = "lifetime_not_offered"
	// RuleLifetimePolicyCap: the Lifetime is at most the Entra tenant's
	// passwordLifetime policy, when it has one.
	RuleLifetimePolicyCap Rule = "lifetime_policy_cap"
	// RuleAllowedLifetimesInvalid: the allowed Lifetimes are one or more of
	// Lifetimes, each once.
	RuleAllowedLifetimesInvalid Rule = "allowed_lifetimes_invalid"
	// RuleAllowedLifetimesExcludeDefault: the allowed Lifetimes include the
	// default Lifetime.
	RuleAllowedLifetimesExcludeDefault Rule = "allowed_lifetimes_exclude_default"
	// RuleAllowedLifetimesNeedLock: only a Locked Lifetime narrows the
	// allowed Lifetimes.
	RuleAllowedLifetimesNeedLock Rule = "allowed_lifetimes_need_lock"
	// RuleDaysPositive: the rotation threshold and each offset are at least
	// one day.
	RuleDaysPositive Rule = "days_positive"
	// RuleThresholdBelowLifetime: rotation threshold < Lifetime.
	RuleThresholdBelowLifetime Rule = "threshold_below_lifetime"
	// RuleHeadsUpAboveThreshold: rotation threshold < heads-up offset.
	RuleHeadsUpAboveThreshold Rule = "heads_up_above_threshold"
	// RuleHeadsUpBelowLifetime: heads-up offset < Lifetime.
	RuleHeadsUpBelowLifetime Rule = "heads_up_below_lifetime"
	// RuleDeletionWarningBelowThreshold: deletion-warning offset < rotation
	// threshold.
	RuleDeletionWarningBelowThreshold Rule = "deletion_warning_below_threshold"
	// RuleUnmanagedOffsetRange: each Expiry warning offset is 1 to
	// MaxOffsetDays.
	RuleUnmanagedOffsetRange Rule = "unmanaged_offset_range"
	// RuleUnmanagedOffsetDuplicate: no Expiry warning offset appears twice.
	RuleUnmanagedOffsetDuplicate Rule = "unmanaged_offset_duplicate"
	// RuleLocked: a Locked Organization default can't be overridden.
	RuleLocked Rule = "locked"
)

// Violation is one broken rule: the field it's about, which rule, and a
// message saying what's wrong and how to fix it.
type Violation struct {
	Field   string `json:"field"`
	Rule    Rule   `json:"rule"`
	Message string `json:"message"`
}

// Violations are every rule a set of values breaks. As an error, it says
// all of them.
type Violations []Violation

func (v Violations) Error() string {
	msgs := make([]string, len(v))
	for i, x := range v {
		msgs[i] = x.Message
	}
	return strings.Join(msgs, " ")
}

func (v Violations) err() error {
	if len(v) == 0 {
		return nil
	}
	return v
}

// The field names that violations use. ValidateDefaults names fields of
// Defaults; Resolve names fields of Overrides.
type fieldNames struct {
	lifetime, threshold, headsUp, deletionWarning, unmanagedOffsets string
}

var (
	defaultsFields = fieldNames{
		lifetime:         "lifetime.days",
		threshold:        "rotationThreshold.days",
		headsUp:          "headsUpOffset.days",
		deletionWarning:  "deletionWarningOffset.days",
		unmanagedOffsets: "unmanagedExpiryWarningOffsets.days",
	}
	overrideFields = fieldNames{
		lifetime:         "lifetimeDays",
		threshold:        "rotationThresholdDays",
		headsUp:          "headsUpOffsetDays",
		deletionWarning:  "deletionWarningOffsetDays",
		unmanagedOffsets: "unmanagedExpiryWarningOffsetsDays",
	}
)

// AllowedLifetimesField is the field of Defaults that the allowed-Lifetime
// rules name.
const AllowedLifetimesField = "lifetime.allowedDays"

// ValidateDefaults checks Organization defaults, against the Entra tenant
// policy if there is one, and returns every rule they break, or nil.
func ValidateDefaults(d Defaults, policy TenantPolicy) error {
	v := checkValues(d.effective(), policy, defaultsFields)

	allowed := d.Lifetime.AllowedDays
	switch {
	case len(allowed) == 0 || hasDuplicate(allowed) || slices.ContainsFunc(allowed, notOffered):
		v = append(v, Violation{AllowedLifetimesField, RuleAllowedLifetimesInvalid,
			"Allow one or more of the Lifetimes Lookout offers (" + daysList(Lifetimes, "or") + "), each once."})
	case !slices.Contains(allowed, d.Lifetime.Days):
		v = append(v, Violation{AllowedLifetimesField, RuleAllowedLifetimesExcludeDefault,
			fmt.Sprintf("The allowed Lifetimes don't include the default Lifetime of %d days. Allow it, or choose an allowed Lifetime as the default.", d.Lifetime.Days)})
	case !d.Lifetime.Locked && !sameSet(allowed, Lifetimes):
		v = append(v, Violation{AllowedLifetimesField, RuleAllowedLifetimesNeedLock,
			"Only a Locked Lifetime can narrow the allowed Lifetimes. Lock the Lifetime, or allow every Lifetime."})
	}
	return v.err()
}

// Resolve applies a Rotation binding's overrides to the Organization
// defaults, checks the result against the rules and the Entra tenant
// policy, and returns the effective values. If any rule fails, it returns
// Violations naming Overrides fields instead.
//
// An override of a Locked default fails with RuleLocked, unless it equals
// the default or, for the Lifetime, is one of its allowed Lifetimes.
func Resolve(d Defaults, o Overrides, policy TenantPolicy) (Effective, error) {
	e := d.effective()
	var v Violations
	f := overrideFields

	if o.LifetimeDays != nil {
		if d.Lifetime.Locked && !slices.Contains(d.Lifetime.AllowedDays, *o.LifetimeDays) {
			v = append(v, Violation{f.lifetime, RuleLocked,
				"The Organization defaults lock the Lifetime to " + daysList(d.Lifetime.AllowedDays, "or") +
					". Choose one of those, or ask an Organization admin to change the Organization defaults."})
		} else {
			e.LifetimeDays = *o.LifetimeDays
		}
	}
	for _, x := range []struct {
		field, name string
		def         DaysDefault
		override    *int
		effective   *int
	}{
		{f.threshold, "rotation threshold", d.RotationThreshold, o.RotationThresholdDays, &e.RotationThresholdDays},
		{f.headsUp, "heads-up offset", d.HeadsUpOffset, o.HeadsUpOffsetDays, &e.HeadsUpOffsetDays},
		{f.deletionWarning, "deletion-warning offset", d.DeletionWarningOffset, o.DeletionWarningOffsetDays, &e.DeletionWarningOffsetDays},
	} {
		if x.override == nil {
			continue
		}
		switch {
		case !x.def.Locked:
			*x.effective = *x.override
		case *x.override != x.def.Days:
			v = append(v, lockedViolation(x.field, x.name, strconv.Itoa(x.def.Days)+" days"))
		}
	}
	if o.UnmanagedExpiryWarningOffsetsDays != nil {
		def := d.UnmanagedExpiryWarningOffsets
		switch {
		case !def.Locked:
			e.UnmanagedExpiryWarningOffsetsDays = slices.Clone(o.UnmanagedExpiryWarningOffsetsDays)
		case !sameSet(o.UnmanagedExpiryWarningOffsetsDays, def.Days) || hasDuplicate(o.UnmanagedExpiryWarningOffsetsDays):
			v = append(v, lockedViolation(f.unmanagedOffsets, "Expiry warning offsets", daysList(def.Days, "and")))
		}
	}

	v = append(v, checkValues(e, policy, f)...)
	if len(v) > 0 {
		return Effective{}, v
	}
	return e, nil
}

func lockedViolation(field, name, value string) Violation {
	return Violation{field, RuleLocked,
		"The Organization defaults lock the " + name + " to " + value +
			". Leave it as it is, or ask an Organization admin to unlock it."}
}

func (d Defaults) effective() Effective {
	return Effective{
		LifetimeDays:                      d.Lifetime.Days,
		RotationThresholdDays:             d.RotationThreshold.Days,
		HeadsUpOffsetDays:                 d.HeadsUpOffset.Days,
		DeletionWarningOffsetDays:         d.DeletionWarningOffset.Days,
		UnmanagedExpiryWarningOffsetsDays: slices.Clone(d.UnmanagedExpiryWarningOffsets.Days),
	}
}

// checkValues checks the rules that hold for any set of values, whether
// Organization defaults or a Rotation binding's effective values. Each rule
// is checked on its own, so one bad value can break more than one rule.
func checkValues(e Effective, policy TenantPolicy, f fieldNames) Violations {
	var v Violations
	lifetime := e.LifetimeDays

	switch {
	case lifetime > MaxLifetimeDays:
		v = append(v, Violation{f.lifetime, RuleLifetimeMax,
			fmt.Sprintf("A Lifetime can't be longer than %d days (24 months). Choose %s.", MaxLifetimeDays, daysList(Lifetimes, "or"))})
	case notOffered(lifetime):
		v = append(v, Violation{f.lifetime, RuleLifetimeNotOffered,
			fmt.Sprintf("%d days isn't a Lifetime Lookout offers. Choose %s.", lifetime, daysList(Lifetimes, "or"))})
	}
	if limit := policy.MaxPasswordLifetimeDays; limit != nil && lifetime > *limit {
		v = append(v, Violation{f.lifetime, RuleLifetimePolicyCap,
			fmt.Sprintf("The Entra tenant's app management policy limits client secrets to %d days (passwordLifetime), so a Lifetime of %d days would be refused. Choose a Lifetime of %d days or less, or ask an Entra admin to relax the policy.", *limit, lifetime, *limit)})
	}

	for _, x := range []struct {
		field, name string
		days        int
	}{
		{f.threshold, "Rotation threshold", e.RotationThresholdDays},
		{f.headsUp, "Heads-up offset", e.HeadsUpOffsetDays},
		{f.deletionWarning, "Deletion-warning offset", e.DeletionWarningOffsetDays},
	} {
		if x.days < 1 {
			v = append(v, Violation{x.field, RuleDaysPositive, x.name + " must be at least 1 day."})
		}
	}

	threshold, headsUp, deletion := e.RotationThresholdDays, e.HeadsUpOffsetDays, e.DeletionWarningOffsetDays
	if threshold >= lifetime {
		v = append(v, Violation{f.threshold, RuleThresholdBelowLifetime,
			fmt.Sprintf("The rotation threshold (%d days) must be less than the Lifetime (%d days), or a new client secret would be rotated as soon as it's created. Lower the rotation threshold or choose a longer Lifetime.", threshold, lifetime)})
	}
	if headsUp <= threshold {
		v = append(v, Violation{f.headsUp, RuleHeadsUpAboveThreshold,
			fmt.Sprintf("The heads-up offset (%d days) must be more than the rotation threshold (%d days), so the Heads-up goes out before the rotation. Raise the heads-up offset or lower the rotation threshold.", headsUp, threshold)})
	}
	if headsUp >= lifetime {
		v = append(v, Violation{f.headsUp, RuleHeadsUpBelowLifetime,
			fmt.Sprintf("The heads-up offset (%d days) must be less than the Lifetime (%d days). Lower the heads-up offset or choose a longer Lifetime.", headsUp, lifetime)})
	}
	if deletion >= threshold {
		v = append(v, Violation{f.deletionWarning, RuleDeletionWarningBelowThreshold,
			fmt.Sprintf("The deletion-warning offset (%d days) must be less than the rotation threshold (%d days), so the Deletion warning comes after the client secret is superseded. Lower the deletion-warning offset or raise the rotation threshold.", deletion, threshold)})
	}

	offsets := e.UnmanagedExpiryWarningOffsetsDays
	if slices.ContainsFunc(offsets, func(d int) bool { return d < 1 || d > MaxOffsetDays }) {
		v = append(v, Violation{f.unmanagedOffsets, RuleUnmanagedOffsetRange,
			fmt.Sprintf("Each Expiry warning offset must be between 1 and %d days.", MaxOffsetDays)})
	}
	if hasDuplicate(offsets) {
		v = append(v, Violation{f.unmanagedOffsets, RuleUnmanagedOffsetDuplicate,
			"Each Expiry warning offset can appear only once. Remove the repeated ones."})
	}
	return v
}

func notOffered(days int) bool { return !slices.Contains(Lifetimes, days) }

func hasDuplicate(xs []int) bool {
	seen := make(map[int]bool, len(xs))
	for _, x := range xs {
		if seen[x] {
			return true
		}
		seen[x] = true
	}
	return false
}

// sameSet reports whether a and b hold the same values, ignoring order and
// repeats.
func sameSet(a, b []int) bool {
	for _, x := range a {
		if !slices.Contains(b, x) {
			return false
		}
	}
	for _, x := range b {
		if !slices.Contains(a, x) {
			return false
		}
	}
	return true
}

// daysList writes days as "90, 180 or 365 days".
func daysList(days []int, conj string) string {
	s := make([]string, len(days))
	for i, d := range days {
		s[i] = strconv.Itoa(d)
	}
	switch len(s) {
	case 0:
		return "no days"
	case 1:
		return s[0] + " days"
	}
	return strings.Join(s[:len(s)-1], ", ") + " " + conj + " " + s[len(s)-1] + " days"
}
