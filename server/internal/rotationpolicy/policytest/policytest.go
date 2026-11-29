// Package policytest enumerates the combinations of the three layers a
// Rotation binding's values come from, for the tests that hold
// rotationpolicy.Layer and binding_policy_view to the same answer.
package policytest

import (
	"fmt"

	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy"
)

// Combination is one arrangement of the layers, the same for each of the
// four values: whether the Organization has saved its defaults and Locks
// the value, whether the Team sets its own and Locks it, and whether the
// binding sets its own. Each layer's days differ from every other's, and
// any mix of them meets the rules, so which layer won is plain from the
// days, and every combination resolves unless an override of a Locked value
// is refused.
type Combination struct {
	OrgSaved, OrgLocked, TeamSet, TeamLocked, OwnSet bool
	// TeamRow is whether the Team has a row of defaults: one that sets
	// nothing, as saving an empty form leaves, when TeamSet is false.
	TeamRow bool

	Defaults  rotationpolicy.Defaults
	Team      rotationpolicy.TeamDefaults
	Overrides rotationpolicy.Overrides
}

// The days of each layer, by value: Lifetime, rotation threshold, heads-up
// offset, deletion-warning offset. Builtin's are 180, 30, 40 and 15.
var (
	SavedOrgDays = [4]int{545, 28, 38, 14}
	TeamDays     = [4]int{365, 21, 35, 7}
	OwnDays      = [4]int{90, 25, 45, 10}
)

// Combinations are every combination a database can hold: an Organization
// that hasn't saved its defaults Locks nothing, a Team Locks only a value it
// sets, and a Team that sets nothing may have no row or a row of NULLs. 24
// in all.
func Combinations() []Combination {
	var out []Combination
	for _, org := range [][2]bool{{false, false}, {true, false}, {true, true}} {
		for _, team := range [][3]bool{{false, false, false}, {true, false, false}, {true, true, false}, {true, true, true}} {
			for _, own := range []bool{false, true} {
				c := build(org[0], org[1], team[1], team[2], own)
				c.TeamRow = team[0]
				out = append(out, c)
			}
		}
	}
	return out
}

func build(orgSaved, orgLocked, teamSet, teamLocked, ownSet bool) Combination {
	c := Combination{OrgSaved: orgSaved, OrgLocked: orgLocked, TeamSet: teamSet, TeamLocked: teamLocked, OwnSet: ownSet}
	c.Defaults = rotationpolicy.Builtin()
	if orgSaved {
		c.Defaults.Lifetime.Days = SavedOrgDays[0]
		c.Defaults.RotationThreshold.Days = SavedOrgDays[1]
		c.Defaults.HeadsUpOffset.Days = SavedOrgDays[2]
		c.Defaults.DeletionWarningOffset.Days = SavedOrgDays[3]
	}
	c.Defaults.Lifetime.Locked = orgLocked
	c.Defaults.RotationThreshold.Locked = orgLocked
	c.Defaults.HeadsUpOffset.Locked = orgLocked
	c.Defaults.DeletionWarningOffset.Locked = orgLocked
	if teamSet {
		c.Team = rotationpolicy.TeamDefaults{Name: "Payments", Overrides: overrides(TeamDays)}
		c.Team.Locked = rotationpolicy.TeamLocks{
			LifetimeDays: teamLocked, RotationThresholdDays: teamLocked, HeadsUpOffsetDays: teamLocked, DeletionWarningOffsetDays: teamLocked,
		}
	}
	if ownSet {
		c.Overrides = overrides(OwnDays)
	}
	return c
}

func overrides(days [4]int) rotationpolicy.Overrides {
	return rotationpolicy.Overrides{LifetimeDays: &days[0], RotationThresholdDays: &days[1], HeadsUpOffsetDays: &days[2], DeletionWarningOffsetDays: &days[3]}
}

func (c Combination) String() string {
	return fmt.Sprintf("org saved %t locked %t, team row %t set %t locked %t, own %t", c.OrgSaved, c.OrgLocked, c.TeamRow, c.TeamSet, c.TeamLocked, c.OwnSet)
}

// Layer is rotationpolicy.Layer of the combination.
func (c Combination) Layer() rotationpolicy.Values {
	return rotationpolicy.Layer(c.Defaults, c.Team, c.Overrides)
}

// Want is the rule written out, apart from rotationpolicy's: the first of
// an Organization Lock, a Team Lock, the binding's own value, the Team's,
// and the Organization's.
func (c Combination) Want() rotationpolicy.Values {
	org := [4]int{c.Defaults.Lifetime.Days, c.Defaults.RotationThreshold.Days, c.Defaults.HeadsUpOffset.Days, c.Defaults.DeletionWarningOffset.Days}
	var v [4]rotationpolicy.Value
	for i := range v {
		switch {
		case c.OrgLocked:
			v[i] = rotationpolicy.Value{Days: org[i], Source: rotationpolicy.SourceOrganization, LockedBy: rotationpolicy.LockedByOrganization}
		case c.TeamSet && c.TeamLocked:
			v[i] = rotationpolicy.Value{Days: TeamDays[i], Source: rotationpolicy.SourceTeam, LockedBy: rotationpolicy.LockedByTeam}
		case c.OwnSet:
			v[i] = rotationpolicy.Value{Days: OwnDays[i], Source: rotationpolicy.SourceBinding}
		case c.TeamSet:
			v[i] = rotationpolicy.Value{Days: TeamDays[i], Source: rotationpolicy.SourceTeam}
		default:
			v[i] = rotationpolicy.Value{Days: org[i], Source: rotationpolicy.SourceOrganization}
		}
	}
	return rotationpolicy.Values{Lifetime: v[0], RotationThreshold: v[1], HeadsUpOffset: v[2], DeletionWarningOffset: v[3]}
}

// OverridesALock reports whether the binding sets its own value of one that
// the Organization or the Team Locks. Its days differ from every other
// layer's, so ResolveTeam refuses it.
func (c Combination) OverridesALock() bool {
	return c.OwnSet && (c.OrgLocked || (c.TeamSet && c.TeamLocked))
}
