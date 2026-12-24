// Package policytest enumerates the combinations of the three layers a
// Rotation binding's values come from, for the tests that hold
// rotationpolicy.Layer and binding_policy_view to the same answer.
package policytest

import (
	"fmt"

	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy"
)

// Combination is one arrangement of the layers: whether the Organization
// has saved its defaults, and which of the five values it Locks; whether
// the Team sets its own, and which of them it Locks; and whether the
// binding sets its own. Each layer's days differ from every other's, and
// any mix of them meets the rules, so which layer won is plain from the
// days, and every combination resolves unless an override of a Locked value
// is refused.
type Combination struct {
	OrgSaved, TeamSet, OwnSet bool
	// OrgLocked and TeamLocked are which values each Locks, by the order of
	// the days below: Lifetime, rotation threshold, heads-up offset,
	// deletion-warning offset, Grace period.
	OrgLocked, TeamLocked [5]bool
	// TeamRow is whether the Team has a row of defaults: one that sets
	// nothing, as saving an empty form leaves, when TeamSet is false.
	TeamRow bool

	Defaults  rotationpolicy.Defaults
	Team      rotationpolicy.TeamDefaults
	Overrides rotationpolicy.Overrides
}

// The days of each layer, by value: Lifetime, rotation threshold, heads-up
// offset, deletion-warning offset, Grace period. Builtin's are 180, 30, 40, 15
// and 0.
var (
	SavedOrgDays = [5]int{545, 28, 38, 14, 2}
	TeamDays     = [5]int{365, 21, 35, 7, 3}
	OwnDays      = [5]int{90, 25, 45, 10, 5}
)

var none, all = [5]bool{}, [5]bool{true, true, true, true, true}

// Combinations are every combination a database can hold with each layer
// the same for all five values, 24 in all: an Organization that hasn't
// saved its defaults Locks nothing, a Team Locks only a value it sets, and
// a Team that sets nothing may have no row or a row of NULLs. Then 24 more
// in which the Organization and the Team each Lock some values and not
// others, overlapping or not, so one binding's values come from different
// layers.
func Combinations() []Combination {
	var out []Combination
	for _, org := range []struct{ saved, locked bool }{{false, false}, {true, false}, {true, true}} {
		for _, team := range [][3]bool{{false, false, false}, {true, false, false}, {true, true, false}, {true, true, true}} {
			for _, own := range []bool{false, true} {
				c := build(org.saved, pick(org.locked), team[1], pick(team[2]), own)
				c.TeamRow = team[0]
				out = append(out, c)
			}
		}
	}
	for _, org := range [][5]bool{none, {false, true, false, true, false}, {true, false, false, true, true}} {
		for _, team := range [][5]bool{{false, false, true, true, true}, {false, true, true, false, false}, {true, false, true, false, true}, all} {
			for _, own := range []bool{false, true} {
				c := build(true, org, true, team, own)
				c.TeamRow = true
				out = append(out, c)
			}
		}
	}
	return out
}

func pick(locked bool) [5]bool {
	if locked {
		return all
	}
	return none
}

func build(orgSaved bool, orgLocked [5]bool, teamSet bool, teamLocked [5]bool, ownSet bool) Combination {
	c := Combination{OrgSaved: orgSaved, OrgLocked: orgLocked, TeamSet: teamSet, OwnSet: ownSet}
	c.Defaults = rotationpolicy.Builtin()
	if orgSaved {
		c.Defaults.Lifetime.Days = SavedOrgDays[0]
		c.Defaults.RotationThreshold.Days = SavedOrgDays[1]
		c.Defaults.HeadsUpOffset.Days = SavedOrgDays[2]
		c.Defaults.DeletionWarningOffset.Days = SavedOrgDays[3]
		c.Defaults.GracePeriod.Days = SavedOrgDays[4]
	}
	c.Defaults.Lifetime.Locked = orgLocked[0]
	c.Defaults.RotationThreshold.Locked = orgLocked[1]
	c.Defaults.HeadsUpOffset.Locked = orgLocked[2]
	c.Defaults.DeletionWarningOffset.Locked = orgLocked[3]
	c.Defaults.GracePeriod.Locked = orgLocked[4]
	if teamSet {
		c.TeamLocked = teamLocked
		c.Team = rotationpolicy.TeamDefaults{Name: "Payments", Overrides: overrides(TeamDays)}
		c.Team.Locked = rotationpolicy.TeamLocks{
			LifetimeDays: teamLocked[0], RotationThresholdDays: teamLocked[1], HeadsUpOffsetDays: teamLocked[2], DeletionWarningOffsetDays: teamLocked[3],
			GracePeriodDays: teamLocked[4],
		}
	}
	if ownSet {
		c.Overrides = overrides(OwnDays)
	}
	return c
}

func overrides(days [5]int) rotationpolicy.Overrides {
	return rotationpolicy.Overrides{LifetimeDays: &days[0], RotationThresholdDays: &days[1], HeadsUpOffsetDays: &days[2], DeletionWarningOffsetDays: &days[3], GracePeriodDays: &days[4]}
}

func mask(locked [5]bool) string {
	out := []byte("-----")
	for i, l := range locked {
		if l {
			out[i] = "LTHDG"[i]
		}
	}
	return string(out)
}

func (c Combination) String() string {
	return fmt.Sprintf("org saved %t locked %s, team row %t set %t locked %s, own %t",
		c.OrgSaved, mask(c.OrgLocked), c.TeamRow, c.TeamSet, mask(c.TeamLocked), c.OwnSet)
}

// Layer is rotationpolicy.Layer of the combination.
func (c Combination) Layer() rotationpolicy.Values {
	return rotationpolicy.Layer(c.Defaults, c.Team, c.Overrides)
}

// Want is the rule written out, apart from rotationpolicy's: the first of
// an Organization Lock, a Team Lock, the binding's own value, the Team's,
// and the Organization's.
func (c Combination) Want() rotationpolicy.Values {
	org := [5]int{c.Defaults.Lifetime.Days, c.Defaults.RotationThreshold.Days, c.Defaults.HeadsUpOffset.Days, c.Defaults.DeletionWarningOffset.Days, c.Defaults.GracePeriod.Days}
	var v [5]rotationpolicy.Value
	for i := range v {
		switch {
		case c.OrgLocked[i]:
			v[i] = rotationpolicy.Value{Days: org[i], Source: rotationpolicy.SourceOrganization, LockedBy: rotationpolicy.LockedByOrganization}
		case c.TeamSet && c.TeamLocked[i]:
			v[i] = rotationpolicy.Value{Days: TeamDays[i], Source: rotationpolicy.SourceTeam, LockedBy: rotationpolicy.LockedByTeam}
		case c.OwnSet:
			v[i] = rotationpolicy.Value{Days: OwnDays[i], Source: rotationpolicy.SourceBinding}
		case c.TeamSet:
			v[i] = rotationpolicy.Value{Days: TeamDays[i], Source: rotationpolicy.SourceTeam}
		default:
			v[i] = rotationpolicy.Value{Days: org[i], Source: rotationpolicy.SourceOrganization}
		}
	}
	return rotationpolicy.Values{Lifetime: v[0], RotationThreshold: v[1], HeadsUpOffset: v[2], DeletionWarningOffset: v[3], GracePeriod: v[4]}
}

// OverridesALock reports whether the binding sets its own value of one that
// the Organization or the Team Locks. Its days differ from every other
// layer's, so ResolveTeam refuses it.
func (c Combination) OverridesALock() bool {
	if !c.OwnSet {
		return false
	}
	for i := range c.OrgLocked {
		if c.OrgLocked[i] || (c.TeamSet && c.TeamLocked[i]) {
			return true
		}
	}
	return false
}
