package tenancy

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy"
)

// OverrideOfBinding is what keeps a RotationOverride: a Rotation binding.
// App registration defaults, which kept them too, are gone (migration
// 00062), though the audit log still names some.
const OverrideOfBinding = "rotation_binding"

// Override fields, as the API's BindingOverrides names them.
const (
	FieldLifetime        = "lifetimeDays"
	FieldThreshold       = "rotationThresholdDays"
	FieldHeadsUp         = "headsUpOffsetDays"
	FieldDeletionWarning = "deletionWarningOffsetDays"
	FieldGracePeriod     = "gracePeriodDays"
)

// RotationOverride is one value that a Rotation binding sets for itself,
// instead of taking its Team's default or the Organization's.
type RotationOverride struct {
	// Kind is OverrideOfBinding.
	Kind string
	// ID is the Rotation binding's.
	ID                 uuid.UUID
	AppRegistrationID  uuid.UUID
	AppRegistration    string
	KeyVaultSecretName string
	// VaultURI is the binding's vault, and RegisteredVaultID and
	// RegisteredVault its Registered vault, if it's on one, which name the
	// binding with its Key Vault secret's name: four bindings in four
	// vaults can share that.
	VaultURI          string
	RegisteredVaultID *uuid.UUID
	RegisteredVault   *string
	// Field is the value's field in BindingOverrides, such as
	// FieldThreshold.
	Field string
	Days  int

	team        *uuid.UUID
	entraTenant uuid.UUID
}

// Overrides lists every override that the Organization's Rotation
// bindings keep, so that the Defaults page can say what locking a default
// would clear. Only Organization admins
// can.
func (s *Service) Overrides(ctx context.Context, m Membership) ([]RotationOverride, error) {
	if !m.IsAdmin() {
		return nil, ErrForbidden
	}
	return listOverrides(ctx, s.q, m.OrgID)
}

func listOverrides(ctx context.Context, q *dbq.Queries, orgID uuid.UUID) ([]RotationOverride, error) {
	rows, err := q.ListRotationOverrides(ctx, orgID)
	if err != nil {
		return nil, fmt.Errorf("list the Rotation bindings' overrides: %w", err)
	}
	out := make([]RotationOverride, len(rows))
	for i, r := range rows {
		out[i] = RotationOverride{
			Kind: r.Kind, ID: r.ID, AppRegistrationID: r.AppRegistrationID, AppRegistration: r.AppRegistrationName,
			KeyVaultSecretName: r.KeyVaultSecretName, Field: r.Field, Days: int(r.Days),
			VaultURI: r.VaultUri, RegisteredVaultID: r.RegisteredVaultID, RegisteredVault: r.RegisteredVaultName,
			team: r.TeamID, entraTenant: r.EntraTenantID,
		}
	}
	return out, nil
}

// TeamDefaultValue is one value a Team sets for its Rotation bindings,
// instead of taking the Organization default, and whether it Locks it.
type TeamDefaultValue struct {
	TeamID uuid.UUID
	Team   string
	// Field is the value's field in BindingOverrides, such as
	// FieldThreshold.
	Field  string
	Days   int
	Locked bool
}

// TeamDefaultValues lists every value the Organization's Teams set for
// their Rotation bindings, so that the Defaults page can say which Teams
// set their own, and what locking a default would clear. Only
// Organization admins can.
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

// Locks reports whether d Locks the default that field overrides.
func Locks(d rotationpolicy.Defaults, field string) bool {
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

// locksAny reports whether d Locks any of the defaults an override sets.
func locksAny(d rotationpolicy.Defaults) bool {
	return d.Lifetime.Locked || d.RotationThreshold.Locked || d.HeadsUpOffset.Locked || d.DeletionWarningOffset.Locked || d.GracePeriod.Locked
}

// clearLockedOverrides clears every override of a default d Locks from
// the Organization's Rotation bindings, and returns what it cleared. A
// Locked default is what every binding uses, so Lookout keeps no override
// of one, and rotationpolicy.Resolve never meets a stale one. The caller
// holds the Organization's lock, which saving a binding takes too, so
// nothing changes between listing the overrides and clearing them.
func clearLockedOverrides(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, d rotationpolicy.Defaults) ([]RotationOverride, error) {
	if !locksAny(d) {
		return nil, nil
	}
	all, err := listOverrides(ctx, q, orgID)
	if err != nil {
		return nil, err
	}
	var cleared []RotationOverride
	for _, o := range all {
		if Locks(d, o.Field) {
			cleared = append(cleared, o)
		}
	}
	if len(cleared) == 0 {
		return nil, nil
	}
	if _, err := q.ClearLockedBindingOverrides(ctx, dbq.ClearLockedBindingOverridesParams{
		OrganizationID: orgID, LifetimeLocked: d.Lifetime.Locked, RotationThresholdLocked: d.RotationThreshold.Locked,
		HeadsUpOffsetLocked: d.HeadsUpOffset.Locked, DeletionWarningOffsetLocked: d.DeletionWarningOffset.Locked,
		GracePeriodLocked: d.GracePeriod.Locked,
	}); err != nil {
		return nil, fmt.Errorf("clear the Rotation bindings' overrides of Locked defaults: %w", err)
	}
	return cleared, nil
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
		if Locks(d, v.Field) {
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

// clearedTeamDefault is how the audit log records a Team's value that a
// Lock cleared: enough to see what it was, and to set it again.
type clearedTeamDefault struct {
	TeamID uuid.UUID `json:"teamId"`
	Team   string    `json:"team"`
	Field  string    `json:"field"`
	Old    int       `json:"old"`
	Locked bool      `json:"locked"`
}

func clearedTeamJSON(vs []TeamDefaultValue) []clearedTeamDefault {
	out := make([]clearedTeamDefault, len(vs))
	for i, v := range vs {
		out[i] = clearedTeamDefault{TeamID: v.TeamID, Team: v.Team, Field: v.Field, Old: v.Days, Locked: v.Locked}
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
			"teamId": id.String(), "team": vs[0].Team, "reason": ClearedByOrganizationLock, "cleared": clearedTeamJSON(vs),
		}); err != nil {
			return err
		}
	}
	return nil
}

// clearedOverride is how the audit log records an override that locking
// a default cleared: enough to see what it was, and to set it again.
// Migration 00029 writes the same shape, without the vault, which entries
// record since bindings are named vault first (#398): its vault URI, and
// its Registered vault, null on an unregistered one, as other entries
// record it, which audit.TeamDetails leaves out for those outside its Team.
type clearedOverride struct {
	Kind               string     `json:"kind"`
	ID                 uuid.UUID  `json:"id"`
	AppRegistrationID  uuid.UUID  `json:"appRegistrationId"`
	AppRegistration    string     `json:"appRegistration"`
	KeyVaultSecretName string     `json:"keyVaultSecretName,omitempty"`
	VaultURI           string     `json:"vaultUri,omitempty"`
	RegisteredVaultID  *uuid.UUID `json:"registeredVaultId"`
	RegisteredVault    *string    `json:"registeredVault"`
	Field              string     `json:"field"`
	Old                int        `json:"old"`
}

func clearedJSON(os []RotationOverride) []clearedOverride {
	out := make([]clearedOverride, len(os))
	for i, o := range os {
		out[i] = clearedOverride{
			Kind: o.Kind, ID: o.ID, AppRegistrationID: o.AppRegistrationID, AppRegistration: o.AppRegistration,
			KeyVaultSecretName: o.KeyVaultSecretName, VaultURI: o.VaultURI,
			RegisteredVaultID: o.RegisteredVaultID, RegisteredVault: o.RegisteredVault,
			Field: o.Field, Old: o.Days,
		}
	}
	return out
}

// lockingTeam is the Team whose Lock cleared overrides, for the audit log.
type lockingTeam struct {
	id   uuid.UUID
	name string
}

// auditClearedOverrides records, for each app registration whose overrides
// locking cleared, what it cleared there, so that the app registration's
// and its Team's Activity show it. The Organization defaults' own entry, or
// the Team defaults' if team Locked them, lists them all; such an entry
// says lockedBy team, and names the Team.
func auditClearedOverrides(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, actor audit.Actor, cleared []RotationOverride, team *lockingTeam) error {
	var order []uuid.UUID
	byApp := map[uuid.UUID][]RotationOverride{}
	for _, o := range cleared {
		if _, ok := byApp[o.AppRegistrationID]; !ok {
			order = append(order, o.AppRegistrationID)
		}
		byApp[o.AppRegistrationID] = append(byApp[o.AppRegistrationID], o)
	}
	for _, id := range order {
		os := byApp[id]
		first := os[0]
		details := map[string]any{
			"appRegistrationId": id.String(), "appRegistration": first.AppRegistration, "cleared": clearedJSON(os),
		}
		if team != nil {
			details["lockedBy"], details["teamId"], details["team"] = string(rotationpolicy.LockedByTeam), team.id.String(), team.name
		}
		if err := audit.Record(ctx, q, audit.Entry{
			Organization: &orgID, Actor: actor, Action: audit.AppRegistrationOverridesCleared,
			TargetType: audit.TargetAppRegistration, TargetID: id.String(),
			Related: audit.ForAppRegistration(id, first.entraTenant, first.team),
			Details: details,
		}); err != nil {
			return err
		}
	}
	return nil
}
