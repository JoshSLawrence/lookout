package tenancy

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy"
)

// ErrTeamDefaultsChanged means someone saved the Team's defaults since the
// version a change started from.
var ErrTeamDefaultsChanged = errors.New("the Team's defaults changed since they were read")

// TeamRotationDefaults are a Team's defaults for its Rotation bindings, as
// the Team's Defaults tab shows them. A Team that has never saved any sets
// nothing, at Version 0.
type TeamRotationDefaults struct {
	TeamID uuid.UUID
	// TeamDefaults are the Team's own values and Locks. Name is the Team's
	// name.
	rotationpolicy.TeamDefaults
	// Version counts the Team's saves: a change names the version it
	// started from.
	Version int
	// UpdatedAt and UpdatedBy are when, and by whom, they last changed, or
	// nil if they never have. UpdatedBy is also nil if the Account is gone.
	UpdatedAt *time.Time
	UpdatedBy *AccountName
	// Effective are what each of the Team's Rotation bindings uses unless
	// it sets its own, and where each comes from: the Organization or the
	// Team.
	Effective rotationpolicy.Values
	// CanManage is whether the Account may change them: a Team owner of
	// the Team, or an Organization admin.
	CanManage bool
}

// TeamRotationDefaults returns a Team's defaults for its Rotation bindings.
// Its Team members and Organization admins may read them; anyone else gets
// ErrTeamMemberRequired, and ErrTeamNotFound if there's no such Team.
func (s *Service) TeamRotationDefaults(ctx context.Context, m Membership, teamID uuid.UUID) (TeamRotationDefaults, error) {
	var out TeamRotationDefaults
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		team, err := q.GetTeam(ctx, dbq.GetTeamParams{OrganizationID: m.OrgID, AccountID: m.AccountID, TeamID: teamID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrTeamNotFound
		}
		if err != nil {
			return fmt.Errorf("read Team: %w", err)
		}
		if team.MyRole == nil && !m.IsAdmin() {
			return ErrTeamMemberRequired
		}
		out, err = readTeamDefaults(ctx, q, m.OrgID, team)
		if err != nil {
			return err
		}
		out.CanManage = (team.MyRole != nil && TeamRole(*team.MyRole) == TeamRoleOwner) || m.IsAdmin()
		return nil
	})
	return out, err
}

// SetTeamRotationDefaults replaces a Team's own values for its Rotation
// bindings, own, over version, the version the change started from: 0 for
// a Team that has never saved any. Team owners of the Team and
// Organization admins can; anyone else gets ErrForbidden. A version that's
// no longer the current one fails with ErrTeamDefaultsChanged.
//
// A value of a default the Organization Locks fails with
// *rotationpolicy.TeamLockedByOrganizationError, unless it equals the
// Organization's, when it isn't kept. The rest must meet the rules
// Organization defaults do, with the Organization's values where the Team
// sets none, or fail with rotationpolicy.Violations; a changed Lifetime
// must also be within the passwordLifetime policy of the Entra tenant of
// every app registration the Team claims. Either way nothing changes.
//
// Saving clears nothing: a binding's own values stay, and one that no
// longer meets the rules shows why, as when the Organization defaults
// change. A change is audited with the old and new values; saving the same
// ones again changes and records nothing.
func (s *Service) SetTeamRotationDefaults(ctx context.Context, m Membership, teamID uuid.UUID, own rotationpolicy.Overrides, version int) (TeamRotationDefaults, error) {
	var out TeamRotationDefaults
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		a, err := lockTeamToManage(ctx, q, m, teamID)
		if err != nil {
			return err
		}
		old, err := readTeamDefaults(ctx, q, m.OrgID, a.team)
		if err != nil {
			return err
		}
		if old.Version != version {
			return ErrTeamDefaultsChanged
		}
		d, err := loadDefaults(ctx, q, m.OrgID)
		if err != nil {
			return err
		}
		// The Team's Locks stay on the values it still sets. Nothing sets
		// them yet: Team Locks come in a later slice.
		next := rotationpolicy.TeamDefaults{Name: a.team.Name, Overrides: own, Locked: old.Locked}
		next.Locked = keepLocks(next)
		// As for the Organization defaults, the policies apply only to a
		// changed Lifetime.
		var policies []rotationpolicy.TenantPolicy
		if own.LifetimeDays != nil && !samePtr(own.LifetimeDays, old.LifetimeDays) {
			if policies, err = teamTenantPolicies(ctx, q, m.OrgID, teamID); err != nil {
				return err
			}
		}
		if err := rotationpolicy.ValidateTeamDefaults(d.Defaults, next, policies); err != nil {
			return err
		}
		next = next.WithoutOrganizationLocked(d.Defaults)
		if sameOverrides(next.Overrides, old.Overrides) && next.Locked == old.Locked {
			out = old
			return nil
		}
		if err := saveTeamDefaults(ctx, q, m, teamID, next, version); err != nil {
			return err
		}
		if err := audit.Record(ctx, q, audit.Entry{
			Organization: &m.OrgID, Actor: a.managerActor(), Action: audit.TeamRotationDefaultsChanged,
			TargetType: audit.TargetTeam, TargetID: teamID.String(), Related: audit.ForTeam(teamID),
			Details: map[string]any{
				"teamId": teamID.String(), "team": a.team.Name,
				"from": teamValuesJSON(old.TeamDefaults), "to": teamValuesJSON(next),
			},
		}); err != nil {
			return err
		}
		out, err = readTeamDefaults(ctx, q, m.OrgID, a.team)
		return err
	})
	if err != nil {
		return TeamRotationDefaults{}, err
	}
	out.CanManage = true
	return out, nil
}

// LoadTeamDefaults reads a Team's defaults for its Rotation bindings
// through q, which may be the caller's transaction: package bindings
// resolves a binding's values against them, under the Organization's lock
// when it changes one. A nil teamID, or a Team that has never saved any,
// sets nothing.
func LoadTeamDefaults(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, teamID *uuid.UUID) (rotationpolicy.TeamDefaults, error) {
	if teamID == nil {
		return rotationpolicy.TeamDefaults{}, nil
	}
	r, err := q.GetTeamRotationDefaults(ctx, dbq.GetTeamRotationDefaultsParams{OrganizationID: orgID, TeamID: *teamID})
	if errors.Is(err, pgx.ErrNoRows) {
		return rotationpolicy.TeamDefaults{}, nil
	}
	if err != nil {
		return rotationpolicy.TeamDefaults{}, fmt.Errorf("read the Team's defaults: %w", err)
	}
	return teamDefaultsOf(r), nil
}

// readTeamDefaults reads a Team's defaults, with what they put in force
// under the Organization defaults as they are now.
func readTeamDefaults(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, team dbq.GetTeamRow) (TeamRotationDefaults, error) {
	out := TeamRotationDefaults{TeamID: team.ID, TeamDefaults: rotationpolicy.TeamDefaults{Name: team.Name}}
	r, err := q.GetTeamRotationDefaults(ctx, dbq.GetTeamRotationDefaultsParams{OrganizationID: orgID, TeamID: team.ID})
	switch {
	case err == nil:
		out.TeamDefaults = teamDefaultsOf(r)
		out.Version = int(r.Version)
		at := r.UpdatedAt
		out.UpdatedAt = &at
		if r.UpdatedBy != nil && r.UpdatedByName != nil {
			out.UpdatedBy = &AccountName{ID: *r.UpdatedBy, DisplayName: *r.UpdatedByName}
		}
	case !errors.Is(err, pgx.ErrNoRows):
		return TeamRotationDefaults{}, fmt.Errorf("read the Team's defaults: %w", err)
	}
	d, err := loadDefaults(ctx, q, orgID)
	if err != nil {
		return TeamRotationDefaults{}, err
	}
	out.Effective = rotationpolicy.ForTeam(d.Defaults, out.TeamDefaults)
	return out, nil
}

func teamDefaultsOf(r dbq.GetTeamRotationDefaultsRow) rotationpolicy.TeamDefaults {
	return rotationpolicy.TeamDefaults{
		Name: r.TeamName,
		Overrides: rotationpolicy.Overrides{
			LifetimeDays: intPtr(r.LifetimeDays), RotationThresholdDays: intPtr(r.RotationThresholdDays),
			HeadsUpOffsetDays: intPtr(r.HeadsUpOffsetDays), DeletionWarningOffsetDays: intPtr(r.DeletionWarningOffsetDays),
		},
		Locked: rotationpolicy.TeamLocks{
			LifetimeDays: r.LifetimeLocked, RotationThresholdDays: r.RotationThresholdLocked,
			HeadsUpOffsetDays: r.HeadsUpOffsetLocked, DeletionWarningOffsetDays: r.DeletionWarningOffsetLocked,
		},
	}
}

// saveTeamDefaults writes t over version, or fails with
// ErrTeamDefaultsChanged if that's no longer the current one.
func saveTeamDefaults(ctx context.Context, q *dbq.Queries, m Membership, teamID uuid.UUID, t rotationpolicy.TeamDefaults, version int) error {
	days, err := int32Ptrs(t.LifetimeDays, t.RotationThresholdDays, t.HeadsUpOffsetDays, t.DeletionWarningOffsetDays)
	if err != nil {
		return err
	}
	if version == 0 {
		_, err = q.InsertTeamRotationDefaults(ctx, dbq.InsertTeamRotationDefaultsParams{
			TeamID: teamID, OrganizationID: m.OrgID,
			LifetimeDays: days[0], LifetimeLocked: t.Locked.LifetimeDays,
			RotationThresholdDays: days[1], RotationThresholdLocked: t.Locked.RotationThresholdDays,
			HeadsUpOffsetDays: days[2], HeadsUpOffsetLocked: t.Locked.HeadsUpOffsetDays,
			DeletionWarningOffsetDays: days[3], DeletionWarningOffsetLocked: t.Locked.DeletionWarningOffsetDays,
			UpdatedBy: &m.AccountID,
		})
	} else {
		v32, verr := int32s([]int{version})
		if verr != nil {
			return verr
		}
		_, err = q.UpdateTeamRotationDefaults(ctx, dbq.UpdateTeamRotationDefaultsParams{
			OrganizationID: m.OrgID, TeamID: teamID, Version: v32[0],
			LifetimeDays: days[0], LifetimeLocked: t.Locked.LifetimeDays,
			RotationThresholdDays: days[1], RotationThresholdLocked: t.Locked.RotationThresholdDays,
			HeadsUpOffsetDays: days[2], HeadsUpOffsetLocked: t.Locked.HeadsUpOffsetDays,
			DeletionWarningOffsetDays: days[3], DeletionWarningOffsetLocked: t.Locked.DeletionWarningOffsetDays,
			UpdatedBy: &m.AccountID,
		})
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrTeamDefaultsChanged
	}
	if err != nil {
		return fmt.Errorf("save the Team's defaults: %w", err)
	}
	return nil
}

// teamTenantPolicies are the passwordLifetime limits Lookout knows of the
// Entra tenants of the Team's claimed app registrations, each named by its
// display name.
func teamTenantPolicies(ctx context.Context, q *dbq.Queries, orgID, teamID uuid.UUID) ([]rotationpolicy.TenantPolicy, error) {
	rows, err := q.ListTeamPasswordLifetimes(ctx, dbq.ListTeamPasswordLifetimesParams{OrganizationID: orgID, TeamID: teamID})
	if err != nil {
		return nil, fmt.Errorf("read the passwordLifetime policies of the Team's Entra tenants: %w", err)
	}
	policies := make([]rotationpolicy.TenantPolicy, len(rows))
	for i, r := range rows {
		days := int(r.PasswordLifetimeDays)
		policies[i] = rotationpolicy.TenantPolicy{EntraTenant: r.DisplayName, MaxPasswordLifetimeDays: &days}
	}
	return policies, nil
}

// keepLocks drops t's Locks of values it no longer sets: a Lock needs a
// value to hold.
func keepLocks(t rotationpolicy.TeamDefaults) rotationpolicy.TeamLocks {
	l := t.Locked
	l.LifetimeDays = l.LifetimeDays && t.LifetimeDays != nil
	l.RotationThresholdDays = l.RotationThresholdDays && t.RotationThresholdDays != nil
	l.HeadsUpOffsetDays = l.HeadsUpOffsetDays && t.HeadsUpOffsetDays != nil
	l.DeletionWarningOffsetDays = l.DeletionWarningOffsetDays && t.DeletionWarningOffsetDays != nil
	return l
}

// teamValues is how the audit log records a Team's own values: each one,
// or null where the Team follows the Organization default, and which it
// Locks.
type teamValues struct {
	LifetimeDays              *int                     `json:"lifetimeDays"`
	RotationThresholdDays     *int                     `json:"rotationThresholdDays"`
	HeadsUpOffsetDays         *int                     `json:"headsUpOffsetDays"`
	DeletionWarningOffsetDays *int                     `json:"deletionWarningOffsetDays"`
	Locked                    rotationpolicy.TeamLocks `json:"locked"`
}

func teamValuesJSON(t rotationpolicy.TeamDefaults) teamValues {
	return teamValues{
		LifetimeDays: t.LifetimeDays, RotationThresholdDays: t.RotationThresholdDays,
		HeadsUpOffsetDays: t.HeadsUpOffsetDays, DeletionWarningOffsetDays: t.DeletionWarningOffsetDays,
		Locked: t.Locked,
	}
}

// sameOverrides reports whether a and b set the same values.
func sameOverrides(a, b rotationpolicy.Overrides) bool {
	return samePtr(a.LifetimeDays, b.LifetimeDays) && samePtr(a.RotationThresholdDays, b.RotationThresholdDays) &&
		samePtr(a.HeadsUpOffsetDays, b.HeadsUpOffsetDays) && samePtr(a.DeletionWarningOffsetDays, b.DeletionWarningOffsetDays)
}

func samePtr(a, b *int) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

func intPtr(p *int32) *int {
	if p == nil {
		return nil
	}
	v := int(*p)
	return &v
}

// int32Ptrs converts days for the database, as int32s does, keeping nil.
func int32Ptrs(xs ...*int) ([]*int32, error) {
	out := make([]*int32, len(xs))
	for i, x := range xs {
		if x == nil {
			continue
		}
		v, err := int32s([]int{*x})
		if err != nil {
			return nil, err
		}
		out[i] = &v[0]
	}
	return out, nil
}
