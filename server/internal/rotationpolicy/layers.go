package rotationpolicy

import (
	"fmt"
)

// A Rotation binding's five values each come from one of three layers: the
// Organization defaults, its Team's defaults, and its own overrides. For
// each value, the first of these that applies wins:
//
//  1. the Organization default, Locked;
//  2. the Team default, Locked;
//  3. the binding's own value;
//  4. the Team default;
//  5. the Organization default.
//
// pick is the one definition of that rule in Go. binding_policy_view
// (migrations 00061 and 00088) is its definition in SQL, for the queries that need a
// binding's values, and web/src/rotationPolicy.ts mirrors it; the vectors
// in testdata/vectors.json and TestBindingPolicyViewMatchesRotationpolicy
// hold the three to one answer.

// Source says which layer a Rotation binding's value comes from. Lookout's
// built-in defaults are the Organization's, for an Organization that never
// saved its own.
type Source string

// Sources.
const (
	SourceOrganization Source = "organization"
	SourceTeam         Source = "team"
	SourceBinding      Source = "binding"
)

// LockedBy says who Locks a value: the Organization, the Team, or nobody
// ("").
type LockedBy string

// Who Locks a value.
const (
	LockedByNobody       LockedBy = ""
	LockedByOrganization LockedBy = "organization"
	LockedByTeam         LockedBy = "team"
)

// TeamDefaults are a Team's defaults for its Rotation bindings: its own
// value for each of the five, nil to follow the Organization default, and
// which of them it Locks. A Lock holds only a value the Team sets. The zero
// value is a Team that sets nothing.
type TeamDefaults struct {
	// Name is the Team's name, which messages about its Locks name it by.
	Name string `json:"name,omitempty"`
	Overrides
	Locked TeamLocks `json:"locked"`
}

// TeamLocks are which of its defaults a Team Locks, by the field of
// Overrides each is.
type TeamLocks struct {
	LifetimeDays              bool `json:"lifetimeDays,omitempty"`
	RotationThresholdDays     bool `json:"rotationThresholdDays,omitempty"`
	HeadsUpOffsetDays         bool `json:"headsUpOffsetDays,omitempty"`
	DeletionWarningOffsetDays bool `json:"deletionWarningOffsetDays,omitempty"`
	GracePeriodDays           bool `json:"gracePeriodDays,omitempty"`
}

// IsZero reports whether t sets nothing, so its bindings follow the
// Organization in everything.
func (t TeamDefaults) IsZero() bool {
	return t.Overrides == (Overrides{}) && t.Locked == (TeamLocks{})
}

// Value is one of a Rotation binding's values: how many days, which layer
// it comes from, and who Locks it, if anyone.
type Value struct {
	Days     int      `json:"days"`
	Source   Source   `json:"source"`
	LockedBy LockedBy `json:"lockedBy,omitempty"`
}

// Values are a Rotation binding's five values, each with where it comes
// from. They're the values it rotates with once Resolve has checked them.
type Values struct {
	Lifetime              Value `json:"lifetimeDays"`
	RotationThreshold     Value `json:"rotationThresholdDays"`
	HeadsUpOffset         Value `json:"headsUpOffsetDays"`
	DeletionWarningOffset Value `json:"deletionWarningOffsetDays"`
	GracePeriod           Value `json:"gracePeriodDays"`
}

// Effective are the days of v.
func (v Values) Effective() Effective {
	return Effective{
		LifetimeDays:              v.Lifetime.Days,
		RotationThresholdDays:     v.RotationThreshold.Days,
		HeadsUpOffsetDays:         v.HeadsUpOffset.Days,
		DeletionWarningOffsetDays: v.DeletionWarningOffset.Days,
		GracePeriodDays:           v.GracePeriod.Days,
	}
}

// pick is the rule above for one value: the Organization default org, the
// Team's own value team (nil if it sets none) and whether the Team Locks
// it, and the binding's own value own (nil if it sets none).
func pick(org DaysDefault, team *int, teamLocked bool, own *int) Value {
	teamLocked = teamLocked && team != nil
	switch {
	case org.Locked:
		return Value{Days: org.Days, Source: SourceOrganization, LockedBy: LockedByOrganization}
	case teamLocked:
		return Value{Days: *team, Source: SourceTeam, LockedBy: LockedByTeam}
	case own != nil:
		return Value{Days: *own, Source: SourceBinding}
	case team != nil:
		return Value{Days: *team, Source: SourceTeam}
	}
	return Value{Days: org.Days, Source: SourceOrganization}
}

// Layer returns the values a Rotation binding with overrides o uses, under
// the Organization defaults d and its Team's defaults t, and where each
// comes from, without checking them against the rules: Resolve does.
func Layer(d Defaults, t TeamDefaults, o Overrides) Values {
	return Values{
		Lifetime:              pick(DaysDefault{d.Lifetime.Days, d.Lifetime.Locked}, t.LifetimeDays, t.Locked.LifetimeDays, o.LifetimeDays),
		RotationThreshold:     pick(d.RotationThreshold, t.RotationThresholdDays, t.Locked.RotationThresholdDays, o.RotationThresholdDays),
		HeadsUpOffset:         pick(d.HeadsUpOffset, t.HeadsUpOffsetDays, t.Locked.HeadsUpOffsetDays, o.HeadsUpOffsetDays),
		DeletionWarningOffset: pick(d.DeletionWarningOffset, t.DeletionWarningOffsetDays, t.Locked.DeletionWarningOffsetDays, o.DeletionWarningOffsetDays),
		GracePeriod:           pick(d.GracePeriod, t.GracePeriodDays, t.Locked.GracePeriodDays, o.GracePeriodDays),
	}
}

// WithoutLockedBy returns o without its overrides of the values d or t
// Locks, as WithoutLocked does for d alone.
func (o Overrides) WithoutLockedBy(d Defaults, t TeamDefaults) Overrides {
	v := Layer(d, t, Overrides{})
	if v.Lifetime.LockedBy != LockedByNobody {
		o.LifetimeDays = nil
	}
	if v.RotationThreshold.LockedBy != LockedByNobody {
		o.RotationThresholdDays = nil
	}
	if v.HeadsUpOffset.LockedBy != LockedByNobody {
		o.HeadsUpOffsetDays = nil
	}
	if v.DeletionWarningOffset.LockedBy != LockedByNobody {
		o.DeletionWarningOffsetDays = nil
	}
	if v.GracePeriod.LockedBy != LockedByNobody {
		o.GracePeriodDays = nil
	}
	return o
}

// ForTeam are the values a Team's defaults put in force for its Rotation
// bindings, and where each comes from, the Organization or the Team: what
// a binding that sets nothing of its own uses.
func ForTeam(d Defaults, t TeamDefaults) Values {
	return Layer(d, t, Overrides{})
}

// teamName is how messages name the Team whose defaults Lock a value.
func teamName(t TeamDefaults) string {
	if t.Name == "" {
		return "The Team's defaults"
	}
	return fmt.Sprintf("The %s Team's defaults", t.Name)
}

// askTeamOwner is the fix when every value a rule involves is Locked, and
// the Team Locks one of them.
const askTeamOwner = "Ask a Team owner to change the Team's defaults."

// TeamLockedByOrganizationError means a Team set its own value for a
// default the Organization Locks, which nothing below the Organization
// can. Fields are the Overrides fields, such as "rotationThresholdDays".
type TeamLockedByOrganizationError struct {
	Fields []string
}

func (e *TeamLockedByOrganizationError) Error() string {
	return fmt.Sprintf("the Organization defaults Lock %v, so a Team can't set its own", e.Fields)
}

// ValidateTeamDefaults checks a Team's own values, the overrides in t, and
// its Locks, against the Organization defaults d, as a Team owner saves
// them. A Lock of a value the Team doesn't set breaks RuleLockNeedsValue. A value
// of a default the Organization Locks fails with
// *TeamLockedByOrganizationError, unless it equals the Organization's,
// when the caller doesn't keep it (WithoutOrganizationLocked). The rest
// must, with the Organization defaults where the Team sets none, meet the
// rules Organization defaults do: a Lifetime in range and no longer than the
// Organization allows, and the rules between the values. policies are the
// passwordLifetime policies to check the Team's Lifetime against; the
// caller passes them only when the Team's Lifetime changes. Fields in the
// violations are those of Overrides.
func ValidateTeamDefaults(d Defaults, t TeamDefaults, policies []TenantPolicy) error {
	var locked []string
	for _, x := range []struct {
		field string
		org   DaysDefault
		own   *int
	}{
		{overrideFields.lifetime, DaysDefault{d.Lifetime.Days, d.Lifetime.Locked}, t.LifetimeDays},
		{overrideFields.threshold, d.RotationThreshold, t.RotationThresholdDays},
		{overrideFields.headsUp, d.HeadsUpOffset, t.HeadsUpOffsetDays},
		{overrideFields.deletionWarning, d.DeletionWarningOffset, t.DeletionWarningOffsetDays},
		{overrideFields.gracePeriod, d.GracePeriod, t.GracePeriodDays},
	} {
		if x.org.Locked && x.own != nil && *x.own != x.org.Days {
			locked = append(locked, x.field)
		}
	}
	if len(locked) > 0 {
		return &TeamLockedByOrganizationError{Fields: locked}
	}

	// The Team's own Locks don't stop its Team owners changing a value, so
	// only the Organization's count here.
	v := Layer(d, TeamDefaults{Overrides: t.Overrides}, Overrides{})
	f := overrideFields
	ctx := checkContext{
		fields:          f,
		lifetime:        v.Lifetime.LockedBy,
		threshold:       v.RotationThreshold.LockedBy,
		headsUp:         v.HeadsUpOffset.LockedBy,
		deletionWarning: v.DeletionWarningOffset.LockedBy,
		maxLifetime:     d.Lifetime.MaxDays,
	}
	var policyCheck []TenantPolicy
	if t.LifetimeDays != nil && !d.Lifetime.Locked {
		policyCheck = policies
	}
	e := v.Effective()
	vs := checkValues(e, policyCheck, ctx)
	for _, x := range []struct {
		field, name       string
		locked, orgLocked bool
		own               *int
	}{
		{f.lifetime, "Lifetime", t.Locked.LifetimeDays, d.Lifetime.Locked, t.LifetimeDays},
		{f.threshold, "rotation", t.Locked.RotationThresholdDays, d.RotationThreshold.Locked, t.RotationThresholdDays},
		{f.headsUp, "Heads-up email", t.Locked.HeadsUpOffsetDays, d.HeadsUpOffset.Locked, t.HeadsUpOffsetDays},
		{f.deletionWarning, "Deletion warning email", t.Locked.DeletionWarningOffsetDays, d.DeletionWarningOffset.Locked, t.DeletionWarningOffsetDays},
		{f.gracePeriod, "Grace period", t.Locked.GracePeriodDays, d.GracePeriod.Locked, t.GracePeriodDays},
	} {
		// A Lock of what the Organization Locks isn't kept
		// (WithoutOrganizationLocked), so it holds nothing to check.
		if x.locked && !x.orgLocked && x.own == nil {
			vs = append(vs, Violation{x.field, RuleLockNeedsValue, fmt.Sprintf(
				"A Lock holds the value every Rotation binding of the Team uses, so set the %s to Lock it, or leave it unlocked to follow the Organization default.", x.name)})
		}
	}
	if t.LifetimeDays != nil && !d.Lifetime.Locked {
		vs = append(vs, checkAllowed(e.LifetimeDays, d)...)
	}
	return vs.err()
}

// WithoutOrganizationLocked returns t without its values of the defaults d
// Locks, which ValidateTeamDefaults accepted only because they equal the
// Organization's, and without its Locks of them: nothing below a Locked
// Organization default keeps a value of it.
func (t TeamDefaults) WithoutOrganizationLocked(d Defaults) TeamDefaults {
	if d.Lifetime.Locked {
		t.LifetimeDays, t.Locked.LifetimeDays = nil, false
	}
	if d.RotationThreshold.Locked {
		t.RotationThresholdDays, t.Locked.RotationThresholdDays = nil, false
	}
	if d.HeadsUpOffset.Locked {
		t.HeadsUpOffsetDays, t.Locked.HeadsUpOffsetDays = nil, false
	}
	if d.DeletionWarningOffset.Locked {
		t.DeletionWarningOffsetDays, t.Locked.DeletionWarningOffsetDays = nil, false
	}
	if d.GracePeriod.Locked {
		t.GracePeriodDays, t.Locked.GracePeriodDays = nil, false
	}
	return t
}
