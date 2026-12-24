package tenancy

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy"
)

// The values a Team may set, as the API's TeamDefaultValues names them.
const (
	FieldLifetime        = "lifetimeDays"
	FieldThreshold       = "rotationThresholdDays"
	FieldHeadsUp         = "headsUpOffsetDays"
	FieldDeletionWarning = "deletionWarningOffsetDays"
	FieldGracePeriod     = "gracePeriodDays"
)

// TeamDefaultValue is one value a Team sets for its new Rotation bindings,
// instead of taking the Organization default, and whether it Locks it.
type TeamDefaultValue struct {
	TeamID uuid.UUID
	Team   string
	// Field is the value's field in TeamDefaultValues, such as
	// FieldThreshold.
	Field  string
	Days   int
	Locked bool
}

// TeamDefaultValues lists every value the Organization's Teams set for
// their new Rotation bindings, so that the Defaults page can say which Teams
// set their own, and which of those locking a default would clear, or a lower
// longest Lifetime would lower. Only Organization admins can.
func (s *Service) TeamDefaultValues(ctx context.Context, m Membership) ([]TeamDefaultValue, error) {
	if !m.IsAdmin() {
		return nil, ErrForbidden
	}
	return listTeamDefaultValues(ctx, s.q, m.OrgID)
}

func listTeamDefaultValues(ctx context.Context, q *dbq.Queries, orgID uuid.UUID) ([]TeamDefaultValue, error) {
	rows, err := q.ListTeamDefaultValues(ctx, orgID)
	if err != nil {
		return nil, fmt.Errorf("list the Teams' defaults: %w", err)
	}
	out := make([]TeamDefaultValue, len(rows))
	for i, r := range rows {
		out[i] = TeamDefaultValue{TeamID: r.TeamID, Team: r.TeamName, Field: r.Field, Days: int(r.Days), Locked: r.Locked}
	}
	return out, nil
}

// locks reports whether d Locks the default of field.
func locks(d rotationpolicy.Defaults, field string) bool {
	switch field {
	case FieldLifetime:
		return d.Lifetime.Locked
	case FieldThreshold:
		return d.RotationThreshold.Locked
	case FieldHeadsUp:
		return d.HeadsUpOffset.Locked
	case FieldDeletionWarning:
		return d.DeletionWarningOffset.Locked
	case FieldGracePeriod:
		return d.GracePeriod.Locked
	}
	return false
}

// locksAny reports whether d Locks any of the defaults a Team may set.
func locksAny(d rotationpolicy.Defaults) bool {
	return d.Lifetime.Locked || d.RotationThreshold.Locked || d.HeadsUpOffset.Locked || d.DeletionWarningOffset.Locked || d.GracePeriod.Locked
}

// clearLockedTeamDefaults clears every Team's own value, and its Lock, of
// a default d Locks, and returns what it cleared: nothing below a Locked
// Organization default keeps a value of it. The caller holds the
// Organization's lock, which saving a Team's defaults takes too.
func clearLockedTeamDefaults(ctx context.Context, q *dbq.Queries, m Membership, d rotationpolicy.Defaults) ([]TeamDefaultValue, error) {
	if !locksAny(d) {
		return nil, nil
	}
	all, err := listTeamDefaultValues(ctx, q, m.OrgID)
	if err != nil {
		return nil, err
	}
	var cleared []TeamDefaultValue
	for _, v := range all {
		if locks(d, v.Field) {
			cleared = append(cleared, v)
		}
	}
	if len(cleared) == 0 {
		return nil, nil
	}
	if _, err := q.ClearLockedTeamDefaults(ctx, dbq.ClearLockedTeamDefaultsParams{
		OrganizationID: m.OrgID, LifetimeLocked: d.Lifetime.Locked, RotationThresholdLocked: d.RotationThreshold.Locked,
		HeadsUpOffsetLocked: d.HeadsUpOffset.Locked, DeletionWarningOffsetLocked: d.DeletionWarningOffset.Locked,
		GracePeriodLocked: d.GracePeriod.Locked,
		UpdatedBy:         &m.AccountID,
	}); err != nil {
		return nil, fmt.Errorf("clear the Teams' defaults of Locked Organization defaults: %w", err)
	}
	return cleared, nil
}

// lowerTeamLifetimes lowers every Team's own Lifetime that's longer than d
// allows to the longest it allows, and returns what each was. The caller holds
// the Organization's lock, as for clearLockedTeamDefaults. If a Team's other
// values then don't fit its Lifetime, its Defaults tab and its new bindings'
// form say so until someone changes one.
func lowerTeamLifetimes(ctx context.Context, q *dbq.Queries, m Membership, d rotationpolicy.Defaults) ([]TeamDefaultValue, error) {
	all, err := listTeamDefaultValues(ctx, q, m.OrgID)
	if err != nil {
		return nil, err
	}
	var lowered []TeamDefaultValue
	for _, v := range all {
		if v.Field == FieldLifetime && v.Days > d.Lifetime.MaxDays {
			lowered = append(lowered, v)
		}
	}
	if len(lowered) == 0 {
		return nil, nil
	}
	longest, err := int32s([]int{d.Lifetime.MaxDays})
	if err != nil {
		return nil, err
	}
	if _, err := q.LowerTeamLifetimes(ctx, dbq.LowerTeamLifetimesParams{
		OrganizationID: m.OrgID, MaxLifetimeDays: longest[0], UpdatedBy: &m.AccountID,
	}); err != nil {
		return nil, fmt.Errorf("lower the Teams' default Lifetimes: %w", err)
	}
	return lowered, nil
}

// oldTeamDefault is how the audit log records a Team's value that a change to
// the Organization defaults cleared or lowered: enough to see what it was, and
// to set it again.
type oldTeamDefault struct {
	TeamID uuid.UUID `json:"teamId"`
	Team   string    `json:"team"`
	Field  string    `json:"field"`
	Old    int       `json:"old"`
	Locked bool      `json:"locked"`
}

func oldTeamDefaultsJSON(vs []TeamDefaultValue) []oldTeamDefault {
	out := make([]oldTeamDefault, len(vs))
	for i, v := range vs {
		out[i] = oldTeamDefault{TeamID: v.TeamID, Team: v.Team, Field: v.Field, Old: v.Days, Locked: v.Locked}
	}
	return out
}

// ClearedByOrganizationLock is the reason a team.rotation_defaults_cleared
// entry gives when an Organization admin locking an Organization default
// cleared the Team's value of it.
const ClearedByOrganizationLock = "organization_lock"

// auditClearedTeamDefaults records, for each Team whose values locking
// cleared, what it cleared there, so that the Team's Activity shows it. The
// Organization defaults' own entry lists them all.
func auditClearedTeamDefaults(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, actor audit.Actor, cleared []TeamDefaultValue) error {
	var order []uuid.UUID
	byTeam := map[uuid.UUID][]TeamDefaultValue{}
	for _, v := range cleared {
		if _, ok := byTeam[v.TeamID]; !ok {
			order = append(order, v.TeamID)
		}
		byTeam[v.TeamID] = append(byTeam[v.TeamID], v)
	}
	for _, id := range order {
		vs := byTeam[id]
		if err := recordTeam(ctx, q, orgID, actor, audit.TeamRotationDefaultsCleared, id, map[string]any{
			"teamId": id.String(), "team": vs[0].Team, "reason": ClearedByOrganizationLock, "cleared": oldTeamDefaultsJSON(vs),
		}); err != nil {
			return err
		}
	}
	return nil
}

// LoweredWithLongestLifetime is the reason a team.rotation_defaults_changed
// entry gives when an Organization admin lowering the longest Lifetime allowed
// lowered the Team's own.
const LoweredWithLongestLifetime = "longest_lifetime_lowered"

// auditLoweredTeamLifetimes records, for each Team whose Lifetime a lower
// longest one lowered, what it was and is, so that the Team's Activity shows
// it. The Organization defaults' own entry lists them all.
func auditLoweredTeamLifetimes(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, actor audit.Actor, lowered []TeamDefaultValue, longest int) error {
	for _, v := range lowered {
		if err := recordTeam(ctx, q, orgID, actor, audit.TeamRotationDefaultsChanged, v.TeamID, map[string]any{
			"teamId": v.TeamID.String(), "team": v.Team, "reason": LoweredWithLongestLifetime,
			"from": map[string]int{FieldLifetime: v.Days}, "to": map[string]int{FieldLifetime: longest},
		}); err != nil {
			return err
		}
	}
	return nil
}
