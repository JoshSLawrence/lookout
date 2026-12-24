// Package rotationpolicy holds the rules for an Organization's defaults for
// rotation and notification timing, and for the Rotation schedule each
// Rotation binding keeps. It's pure: no database, no HTTP.
//
// A default is what a new binding starts with, and a Lock and the longest
// Lifetime are rules for saving one: none of them changes a binding that
// exists (ADR-0016). ValidateDefaults checks the Organization defaults an
// Organization admin saves, and ValidateTeamDefaults a Team's defaults,
// which a Team owner saves. ForTeam is what a new binding of a Team starts
// with. ValidateSchedule checks a binding's five values as someone saves
// them, and Schedule.Check as it rotates.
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
	"time"
	"unicode"
	"unicode/utf8"
)

// MaxLifetimeDays is the longest Lifetime Lookout ever gives a client
// secret: 24 months.
const MaxLifetimeDays = 730

// MinLifetimeDays is the shortest: under a week, nearly every rotation would
// happen so near expiry that one failure makes a binding failing.
const MinLifetimeDays = 7

// MaxOffsetDays bounds every notification offset.
const MaxOffsetDays = MaxLifetimeDays

// MaxGracePeriodDays is the longest Grace period: how many days after a
// superseded client secret expires Lookout deletes it.
const MaxGracePeriodDays = 7

// CleanupAt is when cleanup deletes a superseded client secret that expires
// at endAt, with a Grace period of gracePeriodDays: days of 24 hours,
// whatever the time zone, as the queries count them.
func CleanupAt(endAt time.Time, gracePeriodDays int) time.Time {
	return endAt.Add(time.Duration(gracePeriodDays) * 24 * time.Hour)
}

// Defaults are an Organization's defaults for rotation and notification
// timing. The JSON form is the API's.
type Defaults struct {
	Lifetime              LifetimeDefault `json:"lifetime"`
	RotationThreshold     DaysDefault     `json:"rotationThreshold"`
	HeadsUpOffset         DaysDefault     `json:"headsUpOffset"`
	DeletionWarningOffset DaysDefault     `json:"deletionWarningOffset"`
	// GracePeriod is in days after expiry, not before it: 0 to
	// MaxGracePeriodDays.
	GracePeriod DaysDefault `json:"gracePeriod"`
	// UnmanagedExpiryWarningOffsets apply Organization-wide: nothing below
	// the Organization sets its own, so they have no lock.
	UnmanagedExpiryWarningOffsets OffsetsDefault `json:"unmanagedExpiryWarningOffsets"`
}

// LifetimeDefault is the default Lifetime. Locked, a new Rotation binding, or
// one whose Lifetime is changed, must use Days. Unlocked, a Team or a Rotation
// binding may choose its own, up to MaxDays.
type LifetimeDefault struct {
	Days   int  `json:"days"`
	Locked bool `json:"locked"`
	// MaxDays is the longest Lifetime a Team or a Rotation binding may
	// choose while the Lifetime isn't Locked: Days or more.
	MaxDays int `json:"maxDays"`
}

// DaysDefault is a default number of days. Locked, a new Rotation binding, or
// one whose value is changed, must use it.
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
		Lifetime:                      LifetimeDefault{Days: 180, MaxDays: MaxLifetimeDays},
		RotationThreshold:             DaysDefault{Days: 30},
		HeadsUpOffset:                 DaysDefault{Days: 40},
		DeletionWarningOffset:         DaysDefault{Days: 15},
		GracePeriod:                   DaysDefault{Days: 0},
		UnmanagedExpiryWarningOffsets: OffsetsDefault{Days: []int{30, 14, 7}},
	}
}

// Normalized returns d with its Expiry warning offsets descending, the order
// they fire in.
func (d Defaults) Normalized() Defaults {
	d.UnmanagedExpiryWarningOffsets.Days = slices.Clone(d.UnmanagedExpiryWarningOffsets.Days)
	slices.Sort(d.UnmanagedExpiryWarningOffsets.Days)
	slices.Reverse(d.UnmanagedExpiryWarningOffsets.Days)
	return d
}

// Equal reports whether d and o are the same defaults, ignoring the order
// of their Expiry warning offsets.
func (d Defaults) Equal(o Defaults) bool {
	d, o = d.Normalized(), o.Normalized()
	return d.Lifetime == o.Lifetime &&
		d.RotationThreshold == o.RotationThreshold &&
		d.HeadsUpOffset == o.HeadsUpOffset &&
		d.DeletionWarningOffset == o.DeletionWarningOffset &&
		d.GracePeriod == o.GracePeriod &&
		slices.Equal(d.UnmanagedExpiryWarningOffsets.Days, o.UnmanagedExpiryWarningOffsets.Days)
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

// Schedule is a Rotation schedule: the five values each Rotation binding
// keeps of its own, all set.
type Schedule struct {
	LifetimeDays              int `json:"lifetimeDays"`
	RotationThresholdDays     int `json:"rotationThresholdDays"`
	HeadsUpOffsetDays         int `json:"headsUpOffsetDays"`
	DeletionWarningOffsetDays int `json:"deletionWarningOffsetDays"`
	GracePeriodDays           int `json:"gracePeriodDays"`
}

// Schedule is the Rotation schedule of the Organization defaults.
func (d Defaults) Schedule() Schedule {
	return Schedule{
		LifetimeDays:              d.Lifetime.Days,
		RotationThresholdDays:     d.RotationThreshold.Days,
		HeadsUpOffsetDays:         d.HeadsUpOffset.Days,
		DeletionWarningOffsetDays: d.DeletionWarningOffset.Days,
		GracePeriodDays:           d.GracePeriod.Days,
	}
}

// Rule names a validation rule. Rules are stable: the API returns them and
// the web client matches on them. openapi.yaml's ViolationRule enum lists
// every one.
type Rule string

// Rules.
const (
	// RuleLifetimeRange: the Lifetime is MinLifetimeDays to MaxLifetimeDays.
	RuleLifetimeRange Rule = "lifetime_range"
	// RuleLifetimeNotAllowed: a Team's or a Rotation binding's Lifetime is
	// at most the longest the Organization allows.
	RuleLifetimeNotAllowed Rule = "lifetime_not_allowed"
	// RuleLifetimePolicyCap: the Lifetime is at most the Entra tenant's
	// passwordLifetime policy, when it has one. Organization defaults are
	// checked against every Entra tenant of the Organization.
	RuleLifetimePolicyCap Rule = "lifetime_policy_cap"
	// RuleMaxLifetimeRange: the longest Lifetime allowed is MinLifetimeDays
	// to MaxLifetimeDays.
	RuleMaxLifetimeRange Rule = "max_lifetime_range"
	// RuleMaxLifetimeBelowDefault: while the Lifetime isn't Locked, the
	// longest Lifetime allowed is at least the default Lifetime.
	RuleMaxLifetimeBelowDefault Rule = "max_lifetime_below_default"
	// RuleMaxLifetimePolicyCap: while the Lifetime isn't Locked, the longest
	// Lifetime allowed is at most the passwordLifetime policy of each of the
	// Organization's Entra tenants that has one.
	RuleMaxLifetimePolicyCap Rule = "max_lifetime_policy_cap"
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
	// RuleGracePeriodRange: the Grace period is 0 to MaxGracePeriodDays.
	// Nothing ties it to the other values.
	RuleGracePeriodRange Rule = "grace_period_range"
	// RuleUnmanagedOffsetRange: each Expiry warning offset is 1 to
	// MaxOffsetDays.
	RuleUnmanagedOffsetRange Rule = "unmanaged_offset_range"
	// RuleUnmanagedOffsetDuplicate: no Expiry warning offset appears twice.
	RuleUnmanagedOffsetDuplicate Rule = "unmanaged_offset_duplicate"
	// RuleLocked: a new Rotation binding, or one whose value is changed, uses
	// the value the Organization or its Team Locks.
	RuleLocked Rule = "locked"
	// RuleLockNeedsValue: a Team Locks only a value it sets. A Lock holds
	// the value every new binding of the Team uses, so there must be one.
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
// Defaults, and the rest fields of Schedule.
const (
	MaxLifetimeField      = "lifetime.maxDays"
	UnmanagedOffsetsField = "unmanagedExpiryWarningOffsets.days"
)

type fieldNames struct{ lifetime, threshold, headsUp, deletionWarning, gracePeriod string }

var (
	defaultsFields = fieldNames{"lifetime.days", "rotationThreshold.days", "headsUpOffset.days", "deletionWarningOffset.days", "gracePeriod.days"}
	scheduleFields = fieldNames{"lifetimeDays", "rotationThresholdDays", "headsUpOffsetDays", "deletionWarningOffsetDays", "gracePeriodDays"}
)

// checkContext is what checkValues needs besides the values: the field
// names, who Locks each value (so fixes never ask to change a Locked one,
// and say whom to ask instead), and the longest Lifetime to suggest.
type checkContext struct {
	fields fieldNames
	// Who Locks each value, if anyone.
	lifetime, threshold, headsUp, deletionWarning LockedBy
	maxLifetime                                   int
	// ask is the fix when every value a rule involves is Locked, or "" to
	// ask whoever Locks one.
	ask string
}

// askAdmin is the fix when every value a rule involves is Locked.
const askAdmin = "Ask an Organization admin to change the Organization defaults."

// useLocked is the fix instead for a Rotation binding that keeps a value
// from before a Lock of it: the Locked values fit together, as the defaults
// that hold them had to when they were saved.
const useLocked = "Use the Locked values."

// ValidateDefaults checks Organization defaults against the rules and the
// passwordLifetime policies of the Organization's Entra tenants, and
// returns every rule they break, or nil. Policies without a limit are
// skipped. An Organization admin can change any of the defaults, Locked or
// not.
func ValidateDefaults(d Defaults, policies []TenantPolicy) error {
	v := checkValues(d.Schedule(), policies, checkContext{fields: defaultsFields, maxLifetime: MaxLifetimeDays})

	// While the Lifetime is Locked, the longest isn't used, but it's still
	// kept, so it's always a Lifetime.
	longest := d.Lifetime.MaxDays
	switch {
	case !inLifetimeRange(longest):
		v = append(v, Violation{MaxLifetimeField, RuleMaxLifetimeRange,
			fmt.Sprintf("The longest Lifetime must be %d to %d days.", MinLifetimeDays, MaxLifetimeDays)})
	case !d.Lifetime.Locked:
		if inLifetimeRange(d.Lifetime.Days) && longest < d.Lifetime.Days {
			v = append(v, Violation{MaxLifetimeField, RuleMaxLifetimeBelowDefault,
				fmt.Sprintf("The longest Lifetime (%d days) is shorter than the default (%d days). Raise it, or lower the default.", longest, d.Lifetime.Days)})
		}
		v = append(v, checkMaxLifetime(longest, policies)...)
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

// checkMaxLifetime checks an unlocked Lifetime's longest against each
// policy. The fix it suggests meets every policy, not just that one.
func checkMaxLifetime(longest int, policies []TenantPolicy) Violations {
	var v Violations
	strict := strictest(policies)
	for _, p := range policies {
		if limit := p.MaxPasswordLifetimeDays; limit == nil || longest <= *limit {
			continue
		}
		v = append(v, Violation{MaxLifetimeField, RuleMaxLifetimePolicyCap, fmt.Sprintf(
			"%s, so it would refuse the longest Lifetime of %d days. %s", p.limits(), longest, checkContext{}.fixes(
				// Only if some Lifetime meets every policy.
				fixFor(*strict < MinLifetimeDays, fmt.Sprintf("allow only Lifetimes of %d days or less", *strict)),
				fix{LockedByNobody, "ask an Entra admin to relax the policy"}))})
	}
	return v
}

// ValidateSchedule checks the Rotation schedule s someone saves on a
// Rotation binding, against the Organization defaults d, its Team's defaults
// t and its Entra tenant's policy. saved is the one the binding has, or nil
// for a new binding. It returns Violations, naming fields of Schedule, or
// nil.
//
// Every value must be in range, and fit with the others. A Lock (RuleLocked),
// the longest Lifetime the Organization allows (RuleLifetimeNotAllowed) and
// the Entra tenant's limit (RuleLifetimePolicyCap) hold only for a value
// this save changes, which for a new binding is all of them: a binding keeps
// a value that was saved before one of them came to forbid it.
func ValidateSchedule(d Defaults, t TeamDefaults, s Schedule, saved *Schedule, policy TenantPolicy) error {
	start := ForTeam(d, t)
	f := scheduleFields
	keeps := func(get func(Schedule) int) bool { return saved != nil && get(*saved) == get(s) }

	var v Violations
	offLock := false
	for _, x := range []struct {
		field, name, when string
		lock              Value
		get               func(Schedule) int
	}{
		{f.lifetime, "Lifetime", "", start.Lifetime, func(s Schedule) int { return s.LifetimeDays }},
		{f.threshold, "rotation", " before expiry", start.RotationThreshold, func(s Schedule) int { return s.RotationThresholdDays }},
		{f.headsUp, "Heads-up email", " before expiry", start.HeadsUpOffset, func(s Schedule) int { return s.HeadsUpOffsetDays }},
		{f.deletionWarning, "Deletion warning email", " before expiry", start.DeletionWarningOffset, func(s Schedule) int { return s.DeletionWarningOffsetDays }},
		{f.gracePeriod, "Grace period", " after expiry", start.GracePeriod, func(s Schedule) int { return s.GracePeriodDays }},
	} {
		if x.lock.LockedBy == LockedByNobody || x.get(s) == x.lock.Days {
			continue
		}
		offLock = true
		if keeps(x.get) {
			continue
		}
		who, ask := "The Organization defaults", "ask an Organization admin to unlock it"
		if x.lock.LockedBy == LockedByTeam {
			who, ask = teamName(t), "ask a Team owner to unlock it"
		}
		leave := "Leave it at " + inDays(x.lock.Days)
		if saved != nil && x.get(*saved) != x.lock.Days {
			leave = fmt.Sprintf("Choose %s, leave it at %s", inDays(x.lock.Days), inDays(x.get(*saved)))
		}
		v = append(v, Violation{x.field, RuleLocked, fmt.Sprintf(
			"%s lock the %s to %s%s. %s, or %s.", who, x.name, inDays(x.lock.Days), x.when, leave, ask)})
	}

	ctx := checkContext{
		fields:          f,
		lifetime:        start.Lifetime.LockedBy,
		threshold:       start.RotationThreshold.LockedBy,
		headsUp:         start.HeadsUpOffset.LockedBy,
		deletionWarning: start.DeletionWarningOffset.LockedBy,
		maxLifetime:     d.Lifetime.MaxDays,
	}
	if offLock {
		ctx.ask = useLocked
	}
	values := checkValues(s, []TenantPolicy{policy}, ctx)
	if keeps(func(s Schedule) int { return s.LifetimeDays }) {
		values = slices.DeleteFunc(values, func(x Violation) bool { return x.Rule == RuleLifetimePolicyCap })
	} else if start.Lifetime.LockedBy != LockedByOrganization {
		values = append(values, checkAllowed(s.LifetimeDays, d)...)
	}
	return append(v, values...).err()
}

// Check checks the Rotation schedule a Rotation binding keeps, as it
// rotates: its values must fit together, and the Entra tenant accept its
// Lifetime. No Lock and no longest Lifetime counts. It returns Violations, or
// nil.
func (s Schedule) Check(policy TenantPolicy) error {
	return checkValues(s, []TenantPolicy{policy}, checkContext{fields: scheduleFields, maxLifetime: MaxLifetimeDays}).err()
}

// checkAllowed checks a Lifetime set below the Organization, which doesn't
// Lock its own, against the longest it allows. One out of range breaks
// RuleLifetimeRange instead.
func checkAllowed(lifetime int, d Defaults) Violations {
	if !inLifetimeRange(lifetime) || lifetime <= d.Lifetime.MaxDays {
		return nil
	}
	return Violations{{scheduleFields.lifetime, RuleLifetimeNotAllowed, fmt.Sprintf(
		"The Organization defaults don't allow a Lifetime of %d days. Choose %d days or less.", lifetime, d.Lifetime.MaxDays)}}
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
// If there are none, it's c.ask, or whom to ask: a Team owner if the Team
// Locks any of the values, since they can unlock it, and otherwise an
// Organization admin.
func (c checkContext) fixes(fs ...fix) string {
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
	case c.ask != "":
		return c.ask
	case team:
		return askTeamOwner
	}
	return askAdmin
}

// checkValues checks the rules that hold for any set of values, whether
// Organization defaults or a Rotation binding's, against
// each policy. Each rule is checked on its own, so one bad value can break
// more than one rule, but nothing is compared with a Lifetime out of range.
func checkValues(s Schedule, policies []TenantPolicy, c checkContext) Violations {
	var v Violations
	f := c.fields
	lifetime, threshold, headsUp, deletion := s.LifetimeDays, s.RotationThresholdDays, s.HeadsUpOffsetDays, s.DeletionWarningOffsetDays

	validLifetime := inLifetimeRange(lifetime)
	if !validLifetime {
		choose := fmt.Sprintf("choose %d days or less", c.maxLifetime)
		if lifetime < MinLifetimeDays {
			choose = fmt.Sprintf("choose %d days or more", MinLifetimeDays)
		}
		v = append(v, Violation{f.lifetime, RuleLifetimeRange,
			fmt.Sprintf("A Lifetime must be %d to %d days. %s", MinLifetimeDays, MaxLifetimeDays, c.fixes(fix{c.lifetime, choose}))})
	}
	// The longest Lifetime that would do, within the strictest of all the
	// policies, so that a fix suggested for one policy doesn't break another.
	longest := c.maxLifetime
	if limit := strictest(policies); limit != nil {
		longest = min(longest, *limit)
	}
	for _, p := range policies {
		if l := p.MaxPasswordLifetimeDays; l == nil || !validLifetime || lifetime <= *l {
			continue
		}
		v = append(v, Violation{f.lifetime, RuleLifetimePolicyCap, fmt.Sprintf(
			"%s, so a Lifetime of %d days would be refused. %s", p.limits(), lifetime, c.fixes(
				// Only if some Lifetime meets every policy.
				lifetimeFix(c.lifetime, longest < MinLifetimeDays, fmt.Sprintf("choose a Lifetime of %d days or less", longest)),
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
	if s.GracePeriodDays < 0 || s.GracePeriodDays > MaxGracePeriodDays {
		v = append(v, Violation{f.gracePeriod, RuleGracePeriodRange,
			fmt.Sprintf("The Grace period must be 0 to %d days after expiry.", MaxGracePeriodDays)})
	}

	// A longer Lifetime is a fix only if one that would do is longer than
	// days.
	longerLifetime := func(days int) fix {
		return lifetimeFix(c.lifetime, longest < MinLifetimeDays || longest <= days, "choose a longer Lifetime")
	}
	if validLifetime && threshold >= lifetime {
		v = append(v, Violation{f.threshold, RuleThresholdBelowLifetime, fmt.Sprintf(
			"The rotation must come after the client secret is created: fewer than %d days before expiry, its Lifetime. %s",
			lifetime, c.fixes(fix{c.threshold, "rotate later"}, longerLifetime(threshold)))})
	}
	if headsUp <= threshold {
		v = append(v, Violation{f.headsUp, RuleHeadsUpAboveThreshold, fmt.Sprintf(
			"The Heads-up email must go out before the rotation: more than %s before expiry. %s",
			inDays(threshold), c.fixes(fix{c.headsUp, "send the Heads-up email earlier"}, fix{c.threshold, "rotate later"}))})
	}
	if validLifetime && headsUp >= lifetime {
		v = append(v, Violation{f.headsUp, RuleHeadsUpBelowLifetime, fmt.Sprintf(
			"The Heads-up email must go out after the client secret is created: fewer than %d days before expiry, its Lifetime. %s",
			lifetime, c.fixes(fix{c.headsUp, "send the Heads-up email later"}, longerLifetime(headsUp)))})
	}
	if deletion >= threshold {
		v = append(v, Violation{f.deletionWarning, RuleDeletionWarningBelowThreshold, fmt.Sprintf(
			"The Deletion warning email must go out after the rotation: fewer than %s before expiry. %s",
			inDays(threshold), c.fixes(fix{c.deletionWarning, "send the Deletion warning email later"}, fix{c.threshold, "rotate earlier"}))})
	}
	return v
}

// lifetimeFix is a fix that changes the Lifetime: Locked by whoever Locks
// it, and otherwise open unless unavailable, when no Lifetime allowed would
// do and nobody can fix it that way.
func lifetimeFix(locked LockedBy, unavailable bool, text string) fix {
	if locked == LockedByNobody && unavailable {
		return fix{LockedByOrganization, text}
	}
	return fix{locked, text}
}

func inLifetimeRange(days int) bool { return days >= MinLifetimeDays && days <= MaxLifetimeDays }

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
