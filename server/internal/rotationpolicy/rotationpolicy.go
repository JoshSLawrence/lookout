// Package rotationpolicy holds the rules for an Organization's defaults for
// rotation and notification timing, and for the values a Rotation binding
// takes from them. It's pure: no database, no HTTP.
//
// ValidateDefaults checks the Organization defaults an Organization admin
// saves, and ValidateTeamDefaults a Team's defaults, which a Team owner
// saves. ResolveTeam applies a Rotation binding's overrides to its Team's
// defaults and the Organization defaults, by the precedence in layers.go,
// and returns the effective values, refusing any override of a Locked
// value; Resolve does it for a binding whose Team sets nothing.
//
// The web client mirrors these rules in web/src/rotationPolicy.ts, for
// inline validation. Both test suites run the vectors in
// testdata/vectors.json, so the two can't drift apart: change a rule here,
// there and in the vectors together. The rules themselves are the
// ViolationRule enum in openapi.yaml.
package rotationpolicy

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxLifetimeDays is the longest Lifetime Lookout ever gives a client
// secret: 24 months.
const MaxLifetimeDays = 730

// Lifetimes are the Lifetimes, in days, that Lookout offers.
var Lifetimes = []int{90, 180, 365, 545, MaxLifetimeDays}

// MaxOffsetDays bounds every notification offset.
const MaxOffsetDays = MaxLifetimeDays

// Defaults are an Organization's defaults for rotation and notification
// timing. The JSON form is the API's.
type Defaults struct {
	Lifetime              LifetimeDefault `json:"lifetime"`
	RotationThreshold     DaysDefault     `json:"rotationThreshold"`
	HeadsUpOffset         DaysDefault     `json:"headsUpOffset"`
	DeletionWarningOffset DaysDefault     `json:"deletionWarningOffset"`
	// UnmanagedExpiryWarningOffsets apply Organization-wide: nothing below
	// the Organization sets its own, so they have no lock.
	UnmanagedExpiryWarningOffsets OffsetsDefault `json:"unmanagedExpiryWarningOffsets"`
}

// LifetimeDefault is the default Lifetime. Locked, every Rotation binding
// uses Days. Unlocked, a Rotation binding may choose any of AllowedDays.
type LifetimeDefault struct {
	Days   int  `json:"days"`
	Locked bool `json:"locked"`
	// AllowedDays are the Lifetimes a Rotation binding may choose while the
	// Lifetime isn't Locked. They include Days.
	AllowedDays []int `json:"allowedDays"`
}

// DaysDefault is a default number of days. Locked, every Rotation binding
// uses it.
type DaysDefault struct {
	Days   int  `json:"days"`
	Locked bool `json:"locked"`
}

// OffsetsDefault is a list of offsets, in days before expiry.
type OffsetsDefault struct {
	Days []int `json:"days"`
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
	return d.Lifetime.Equal(o.Lifetime) &&
		d.RotationThreshold == o.RotationThreshold &&
		d.HeadsUpOffset == o.HeadsUpOffset &&
		d.DeletionWarningOffset == o.DeletionWarningOffset &&
		slices.Equal(d.UnmanagedExpiryWarningOffsets.Days, o.UnmanagedExpiryWarningOffsets.Days)
}

// Equal reports whether l and o are the same Lifetime default, ignoring the
// order of the allowed Lifetimes.
func (l LifetimeDefault) Equal(o LifetimeDefault) bool {
	return l.Days == o.Days && l.Locked == o.Locked &&
		slices.Equal(slices.Sorted(slices.Values(l.AllowedDays)), slices.Sorted(slices.Values(o.AllowedDays)))
}

// TenantPolicy is what an Entra tenant's app management policy says about
// client secrets.
type TenantPolicy struct {
	// EntraTenant is the Entra tenant's display name, which messages about
	// its policy name. Empty, they say "the Entra tenant".
	EntraTenant string `json:"entraTenant,omitempty"`
	// MaxPasswordLifetimeDays is the policy's passwordLifetime restriction,
	// in days, or nil if the Entra tenant has none or Lookout doesn't know
	// it.
	MaxPasswordLifetimeDays *int `json:"maxPasswordLifetimeDays,omitempty"`
}

// limits says what the policy limits client secrets to. Call it only for a
// policy with a limit.
func (p TenantPolicy) limits() string {
	who := "The Entra tenant's app management policy"
	if p.EntraTenant != "" {
		who = `The app management policy of Entra tenant "` + p.EntraTenant + `"`
	}
	return fmt.Sprintf("%s limits client secrets to %s (passwordLifetime)", who, inDays(*p.MaxPasswordLifetimeDays))
}

// strictest is the lowest limit of any of the policies, or nil if none has
// one.
func strictest(policies []TenantPolicy) *int {
	var low *int
	for _, p := range policies {
		if l := p.MaxPasswordLifetimeDays; l != nil && (low == nil || *l < *low) {
			low = l
		}
	}
	return low
}

// Overrides are the values a Rotation binding sets for itself. Nil means it
// takes the Organization default.
type Overrides struct {
	LifetimeDays              *int `json:"lifetimeDays,omitempty"`
	RotationThresholdDays     *int `json:"rotationThresholdDays,omitempty"`
	HeadsUpOffsetDays         *int `json:"headsUpOffsetDays,omitempty"`
	DeletionWarningOffsetDays *int `json:"deletionWarningOffsetDays,omitempty"`
}

// WithoutLocked returns o without its overrides of the defaults d Locks.
// A Locked default is what every Rotation binding uses, so Lookout keeps
// no override of one: Resolve refuses an override that differs from it,
// and one that equals it changes nothing. Locking a default clears the
// overrides of it that Lookout already keeps, so Resolve never meets a
// stale one. WithoutLockedBy does the same with a Team's Locks too.
func (o Overrides) WithoutLocked(d Defaults) Overrides {
	return o.WithoutLockedBy(d, TeamDefaults{})
}

// Effective are a Rotation binding's values once its overrides are
// resolved against the Organization defaults.
type Effective struct {
	LifetimeDays              int `json:"lifetimeDays"`
	RotationThresholdDays     int `json:"rotationThresholdDays"`
	HeadsUpOffsetDays         int `json:"headsUpOffsetDays"`
	DeletionWarningOffsetDays int `json:"deletionWarningOffsetDays"`
}

// Rule names a validation rule. Rules are stable: the API returns them and
// the web client matches on them. openapi.yaml's ViolationRule enum lists
// every one.
type Rule string

// Rules.
const (
	// RuleLifetimeMax: the Lifetime is at most MaxLifetimeDays.
	RuleLifetimeMax Rule = "lifetime_max"
	// RuleLifetimeNotOffered: the Lifetime is one of Lifetimes.
	RuleLifetimeNotOffered Rule = "lifetime_not_offered"
	// RuleLifetimeNotAllowed: a Rotation binding's Lifetime is one of the
	// Organization's allowed Lifetimes.
	RuleLifetimeNotAllowed Rule = "lifetime_not_allowed"
	// RuleLifetimePolicyCap: the Lifetime is at most the Entra tenant's
	// passwordLifetime policy, when it has one. Organization defaults are
	// checked against every Entra tenant of the Organization.
	RuleLifetimePolicyCap Rule = "lifetime_policy_cap"
	// RuleAllowedLifetimesPolicyCap: while the Lifetime isn't Locked, each
	// allowed Lifetime is at most the passwordLifetime policy of each of
	// the Organization's Entra tenants that has one.
	RuleAllowedLifetimesPolicyCap Rule = "allowed_lifetimes_policy_cap"
	// RuleAllowedLifetimesInvalid: the allowed Lifetimes are one or more of
	// Lifetimes, each once.
	RuleAllowedLifetimesInvalid Rule = "allowed_lifetimes_invalid"
	// RuleAllowedLifetimesExcludeDefault: an unlocked Lifetime's allowed
	// Lifetimes include the default Lifetime.
	RuleAllowedLifetimesExcludeDefault Rule = "allowed_lifetimes_exclude_default"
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
	// RuleLocked: a Locked Organization default, or a Locked Team default,
	// can't be overridden.
	RuleLocked Rule = "locked"
	// RuleLockNeedsValue: a Team Locks only a value it sets. A Lock holds
	// the value every binding of the Team uses, so there must be one.
	RuleLockNeedsValue Rule = "lock_needs_value"
)

// Violation is one broken rule: the field it's about, which rule, and a
// message saying what's wrong and how to fix it. The fix never asks for a
// change to a Locked value.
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

// Field names used in violations: ValidateDefaults names fields of
// Defaults, and Resolve fields of Overrides.
const (
	AllowedLifetimesField = "lifetime.allowedDays"
	UnmanagedOffsetsField = "unmanagedExpiryWarningOffsets.days"
)

type fieldNames struct{ lifetime, threshold, headsUp, deletionWarning string }

var (
	defaultsFields = fieldNames{"lifetime.days", "rotationThreshold.days", "headsUpOffset.days", "deletionWarningOffset.days"}
	overrideFields = fieldNames{"lifetimeDays", "rotationThresholdDays", "headsUpOffsetDays", "deletionWarningOffsetDays"}
)

// checkContext is what checkValues needs besides the values: the field
// names, who Locks each value (so fixes never ask to change a Locked one,
// and say whom to ask instead), and the Lifetimes to offer.
type checkContext struct {
	fields fieldNames
	// Who Locks each value, if anyone.
	lifetime, threshold, headsUp, deletionWarning LockedBy
	choices                                       []int
}

// askAdmin is the fix when every value a rule involves is Locked.
const askAdmin = "Ask an Organization admin to change the Organization defaults."

// ValidateDefaults checks Organization defaults against the rules and the
// passwordLifetime policies of the Organization's Entra tenants, and
// returns every rule they break, or nil. Policies without a limit are
// skipped. An Organization admin can change any of the defaults, Locked or
// not.
func ValidateDefaults(d Defaults, policies []TenantPolicy) error {
	v := checkValues(d.effective(), policies, checkContext{fields: defaultsFields, choices: Lifetimes})

	allowed := d.Lifetime.AllowedDays
	invalid := len(allowed) == 0 || hasDuplicate(allowed) || slices.ContainsFunc(allowed, notOffered)
	switch {
	case invalid:
		v = append(v, Violation{AllowedLifetimesField, RuleAllowedLifetimesInvalid,
			"Allow one or more of the Lifetimes Lookout offers (" + daysList(Lifetimes, "or") + "), each once."})
	case !d.Lifetime.Locked && !slices.Contains(allowed, d.Lifetime.Days):
		v = append(v, Violation{AllowedLifetimesField, RuleAllowedLifetimesExcludeDefault,
			fmt.Sprintf("The allowed Lifetimes don't include the default Lifetime of %d days. Allow it, or choose an allowed Lifetime as the default.", d.Lifetime.Days)})
	}
	// While the Lifetime is Locked, the allowed Lifetimes are ignored.
	if !invalid && !d.Lifetime.Locked {
		v = append(v, checkAllowedLifetimes(allowed, policies)...)
	}

	offsets := d.UnmanagedExpiryWarningOffsets.Days
	if slices.ContainsFunc(offsets, func(d int) bool { return d < 1 || d > MaxOffsetDays }) {
		v = append(v, Violation{UnmanagedOffsetsField, RuleUnmanagedOffsetRange,
			fmt.Sprintf("Each Expiry warning email must be 1 to %d days before expiry.", MaxOffsetDays)})
	}
	if hasDuplicate(offsets) {
		v = append(v, Violation{UnmanagedOffsetsField, RuleUnmanagedOffsetDuplicate,
			"Two Expiry warning emails are on the same day. Change or empty one."})
	}
	return v.err()
}

// checkAllowedLifetimes checks an unlocked Lifetime's allowed Lifetimes
// against each policy, naming the allowed Lifetimes over its limit. The fix
// it suggests meets every policy, not just that one.
func checkAllowedLifetimes(allowed []int, policies []TenantPolicy) Violations {
	var v Violations
	strict := strictest(policies)
	for _, p := range policies {
		limit := p.MaxPasswordLifetimeDays
		if limit == nil {
			continue
		}
		var over []int
		for _, days := range slices.Sorted(slices.Values(allowed)) {
			if days > *limit {
				over = append(over, days)
			}
		}
		if len(over) == 0 {
			continue
		}
		which := "the allowed Lifetime of "
		if len(over) > 1 {
			which = "the allowed Lifetimes of "
		}
		v = append(v, Violation{AllowedLifetimesField, RuleAllowedLifetimesPolicyCap, fmt.Sprintf(
			"%s, so it would refuse %s%s. %s", p.limits(), which, daysList(over, "and"), fixes(
				// Only if some Lifetime on offer meets every policy.
				fixFor(!slices.ContainsFunc(Lifetimes, func(d int) bool { return d <= *strict }), fmt.Sprintf("allow only Lifetimes of %d days or less", *strict)),
				fix{LockedByNobody, "ask an Entra admin to relax the policy"}))})
	}
	return v
}

// Resolve applies a Rotation binding's overrides to the Organization
// defaults, for a binding whose Team sets no defaults of its own, as
// ResolveTeam does.
func Resolve(d Defaults, o Overrides, policy TenantPolicy) (Effective, error) {
	return ResolveTeam(d, TeamDefaults{}, o, policy)
}

// ResolveTeam applies a Rotation binding's overrides to its Team's
// defaults t and the Organization defaults d, by the precedence in
// layers.go, checks the result against the rules and the Entra tenant
// policy, and returns the effective values. If any rule fails, it returns
// Violations naming Overrides fields instead.
//
// An override of a Locked value, the Organization's or the Team's, fails
// with RuleLocked unless it equals the value. A Lifetime that nobody Locks
// must be one of the Organization's allowed Lifetimes.
func ResolveTeam(d Defaults, t TeamDefaults, o Overrides, policy TenantPolicy) (Effective, error) {
	values := Layer(d, t, o)
	e := values.Effective()
	f := overrideFields
	var v Violations
	for _, x := range []struct {
		field, name string
		value       Value
		override    *int
	}{
		{f.lifetime, "Lifetime", values.Lifetime, o.LifetimeDays},
		{f.threshold, "rotation", values.RotationThreshold, o.RotationThresholdDays},
		{f.headsUp, "Heads-up email", values.HeadsUpOffset, o.HeadsUpOffsetDays},
		{f.deletionWarning, "Deletion warning email", values.DeletionWarningOffset, o.DeletionWarningOffsetDays},
	} {
		if x.override == nil || x.value.LockedBy == LockedByNobody || *x.override == x.value.Days {
			continue
		}
		who, ask := "The Organization defaults", "ask an Organization admin to unlock it"
		if x.value.LockedBy == LockedByTeam {
			who, ask = teamName(t), "ask a Team owner to unlock it"
		}
		before := " before expiry"
		if x.field == f.lifetime {
			before = ""
		}
		v = append(v, Violation{x.field, RuleLocked, fmt.Sprintf(
			"%s lock the %s to %s%s. Leave it at %s, or %s.", who, x.name, inDays(x.value.Days), before, inDays(x.value.Days), ask)})
	}

	ctx := checkContext{
		fields:          f,
		lifetime:        values.Lifetime.LockedBy,
		threshold:       values.RotationThreshold.LockedBy,
		headsUp:         values.HeadsUpOffset.LockedBy,
		deletionWarning: values.DeletionWarningOffset.LockedBy,
		choices:         d.Lifetime.AllowedDays,
	}
	v = append(v, checkValues(e, []TenantPolicy{policy}, ctx)...)
	if values.Lifetime.LockedBy != LockedByOrganization && !notOffered(e.LifetimeDays) && !slices.Contains(d.Lifetime.AllowedDays, e.LifetimeDays) {
		v = append(v, Violation{f.lifetime, RuleLifetimeNotAllowed, fmt.Sprintf(
			"The Organization defaults don't allow a Lifetime of %d days. Choose %s.", e.LifetimeDays, daysList(d.Lifetime.AllowedDays, "or"))})
	}
	if len(v) > 0 {
		return Effective{}, v
	}
	return e, nil
}

func (d Defaults) effective() Effective {
	return Effective{
		LifetimeDays:              d.Lifetime.Days,
		RotationThresholdDays:     d.RotationThreshold.Days,
		HeadsUpOffsetDays:         d.HeadsUpOffset.Days,
		DeletionWarningOffsetDays: d.DeletionWarningOffset.Days,
	}
}

// fix is one way to fix a broken rule, unless the value it changes is
// Locked, and by whom.
type fix struct {
	locked LockedBy
	text   string
}

// fixFor is a fix that's open unless locked.
func fixFor(locked bool, text string) fix {
	if locked {
		return fix{LockedByOrganization, text}
	}
	return fix{LockedByNobody, text}
}

// fixes writes the fixes that don't change a Locked value as a sentence.
// If there are none, it says whom to ask: a Team owner if the Team Locks
// any of the values, since they can unlock it, and otherwise an
// Organization admin.
func fixes(fs ...fix) string {
	var open []string
	team := false
	for _, f := range fs {
		switch f.locked {
		case LockedByNobody:
			open = append(open, f.text)
		case LockedByTeam:
			team = true
		}
	}
	switch {
	case len(open) > 0:
		return capitalize(strings.Join(open, " or ")) + "."
	case team:
		return askTeamOwner
	}
	return askAdmin
}

// checkValues checks the rules that hold for any set of values, whether
// Organization defaults or a Rotation binding's effective values, against
// each policy. Each rule is checked on its own, so one bad value can break
// more than one rule.
func checkValues(e Effective, policies []TenantPolicy, c checkContext) Violations {
	var v Violations
	f := c.fields
	lifetime, threshold, headsUp, deletion := e.LifetimeDays, e.RotationThresholdDays, e.HeadsUpOffsetDays, e.DeletionWarningOffsetDays
	choose := fix{c.lifetime, "choose " + daysList(c.choices, "or")}

	switch {
	case lifetime > MaxLifetimeDays:
		v = append(v, Violation{f.lifetime, RuleLifetimeMax,
			fmt.Sprintf("A Lifetime can't be longer than %d days (24 months). %s", MaxLifetimeDays, fixes(choose))})
	case notOffered(lifetime):
		v = append(v, Violation{f.lifetime, RuleLifetimeNotOffered,
			fmt.Sprintf("%d days isn't a Lifetime Lookout offers. %s", lifetime, fixes(choose))})
	}
	// The strictest limit of all the policies, so that a fix suggested for
	// one policy doesn't break another.
	limit := strictest(policies)
	for _, p := range policies {
		if l := p.MaxPasswordLifetimeDays; l == nil || lifetime <= *l {
			continue
		}
		v = append(v, Violation{f.lifetime, RuleLifetimePolicyCap, fmt.Sprintf(
			"%s, so a Lifetime of %d days would be refused. %s", p.limits(), lifetime, fixes(
				// Only if some Lifetime on offer meets every policy.
				lifetimeFix(c.lifetime, !slices.ContainsFunc(c.choices, func(d int) bool { return d <= *limit }), fmt.Sprintf("choose a Lifetime of %d days or less", *limit)),
				fix{LockedByNobody, "ask an Entra admin to relax the policy"}))})
	}

	for _, x := range []struct {
		field, name string
		days        int
	}{
		{f.threshold, "rotation", threshold},
		{f.headsUp, "Heads-up email", headsUp},
		{f.deletionWarning, "Deletion warning email", deletion},
	} {
		if x.days < 1 {
			v = append(v, Violation{x.field, RuleDaysPositive, "The " + x.name + " must be at least 1 day before expiry."})
		}
	}

	// A longer Lifetime is a fix only if one on offer, within every
	// policy, is longer than days.
	longerLifetime := func(days int) fix {
		longer := slices.ContainsFunc(c.choices, func(d int) bool {
			return d > days && (limit == nil || d <= *limit)
		})
		return lifetimeFix(c.lifetime, !longer, "choose a longer Lifetime")
	}
	if threshold >= lifetime {
		v = append(v, Violation{f.threshold, RuleThresholdBelowLifetime, fmt.Sprintf(
			"The rotation must come after the client secret is created: fewer than %d days before expiry, its Lifetime. %s",
			lifetime, fixes(fix{c.threshold, "rotate later"}, longerLifetime(threshold)))})
	}
	if headsUp <= threshold {
		v = append(v, Violation{f.headsUp, RuleHeadsUpAboveThreshold, fmt.Sprintf(
			"The Heads-up email must go out before the rotation: more than %s before expiry. %s",
			inDays(threshold), fixes(fix{c.headsUp, "send the Heads-up email earlier"}, fix{c.threshold, "rotate later"}))})
	}
	if headsUp >= lifetime {
		v = append(v, Violation{f.headsUp, RuleHeadsUpBelowLifetime, fmt.Sprintf(
			"The Heads-up email must go out after the client secret is created: fewer than %d days before expiry, its Lifetime. %s",
			lifetime, fixes(fix{c.headsUp, "send the Heads-up email later"}, longerLifetime(headsUp)))})
	}
	if deletion >= threshold {
		v = append(v, Violation{f.deletionWarning, RuleDeletionWarningBelowThreshold, fmt.Sprintf(
			"The Deletion warning email must go out after the rotation: fewer than %s before expiry. %s",
			inDays(threshold), fixes(fix{c.deletionWarning, "send the Deletion warning email later"}, fix{c.threshold, "rotate earlier"}))})
	}
	return v
}

// lifetimeFix is a fix that changes the Lifetime: Locked by whoever Locks
// it, and otherwise open unless unavailable, when no Lifetime on offer
// would do and nobody can fix it that way.
func lifetimeFix(locked LockedBy, unavailable bool, text string) fix {
	if locked == LockedByNobody && unavailable {
		return fix{LockedByOrganization, text}
	}
	return fix{locked, text}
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

func capitalize(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[n:]
}

// inDays writes days as "1 day" or "30 days".
func inDays(days int) string {
	if days == 1 {
		return "1 day"
	}
	return strconv.Itoa(days) + " days"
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
