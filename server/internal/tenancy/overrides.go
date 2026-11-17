package tenancy

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy"
)

// What keeps a RotationOverride.
const (
	OverrideOfBinding    = "rotation_binding"
	OverrideOfAppDefault = "app_registration_default"
)

// Override fields, as the API's BindingOverrides names them.
const (
	FieldLifetime        = "lifetimeDays"
	FieldThreshold       = "rotationThresholdDays"
	FieldHeadsUp         = "headsUpOffsetDays"
	FieldDeletionWarning = "deletionWarningOffsetDays"
)

// RotationOverride is one value that a Rotation binding or an app
// registration default sets for itself, instead of taking the
// Organization default.
type RotationOverride struct {
	// Kind is OverrideOfBinding or OverrideOfAppDefault.
	Kind string
	// ID is the Rotation binding's, or for an app registration default,
	// its app registration's.
	ID                uuid.UUID
	AppRegistrationID uuid.UUID
	AppRegistration   string
	// KeyVaultSecretName is a Rotation binding's, and "" for an app
	// registration default.
	KeyVaultSecretName string
	// Field is the value's field in BindingOverrides, such as
	// FieldThreshold.
	Field string
	Days  int

	team        *uuid.UUID
	entraTenant uuid.UUID
}

// Overrides lists every override that the Organization's Rotation
// bindings and app registration defaults keep, so that the Defaults page
// can say what locking a default would clear. Only Organization admins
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
		return nil, fmt.Errorf("list the Rotation bindings' and app registration defaults' overrides: %w", err)
	}
	out := make([]RotationOverride, len(rows))
	for i, r := range rows {
		out[i] = RotationOverride{
			Kind: r.Kind, ID: r.ID, AppRegistrationID: r.AppRegistrationID, AppRegistration: r.AppRegistrationName,
			KeyVaultSecretName: r.KeyVaultSecretName, Field: r.Field, Days: int(r.Days),
			team: r.TeamID, entraTenant: r.EntraTenantID,
		}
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
	}
	return false
}

// clearLockedOverrides clears every override of a default d Locks, from
// the Organization's Rotation bindings and app registration defaults,
// deletes the app registration defaults left setting nothing, and returns
// what it cleared. A Locked default is what every binding uses, so
// Lookout keeps no override of one, and rotationpolicy.Resolve never meets
// a stale one. The caller holds the Organization's lock, which saving a
// binding or app registration default takes too, so nothing changes
// between listing the overrides and clearing them.
func clearLockedOverrides(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, d rotationpolicy.Defaults) ([]RotationOverride, error) {
	if !d.Lifetime.Locked && !d.RotationThreshold.Locked && !d.HeadsUpOffset.Locked && !d.DeletionWarningOffset.Locked {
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
	}); err != nil {
		return nil, fmt.Errorf("clear the Rotation bindings' overrides of Locked defaults: %w", err)
	}
	if _, err := q.ClearLockedAppRegistrationDefaultOverrides(ctx, dbq.ClearLockedAppRegistrationDefaultOverridesParams{
		OrganizationID: orgID, LifetimeLocked: d.Lifetime.Locked, RotationThresholdLocked: d.RotationThreshold.Locked,
		HeadsUpOffsetLocked: d.HeadsUpOffset.Locked, DeletionWarningOffsetLocked: d.DeletionWarningOffset.Locked,
	}); err != nil {
		return nil, fmt.Errorf("clear the app registration defaults' overrides of Locked defaults: %w", err)
	}
	if _, err := q.DeleteEmptyAppRegistrationRotationDefaults(ctx, orgID); err != nil {
		return nil, fmt.Errorf("delete the app registration defaults left empty: %w", err)
	}
	return cleared, nil
}

// clearedOverride is how the audit log records an override that locking
// a default cleared: enough to see what it was, and to set it again.
// Migration 00028 writes the same shape.
type clearedOverride struct {
	Kind               string    `json:"kind"`
	ID                 uuid.UUID `json:"id"`
	AppRegistrationID  uuid.UUID `json:"appRegistrationId"`
	AppRegistration    string    `json:"appRegistration"`
	KeyVaultSecretName string    `json:"keyVaultSecretName,omitempty"`
	Field              string    `json:"field"`
	Old                int       `json:"old"`
}

func clearedJSON(os []RotationOverride) []clearedOverride {
	out := make([]clearedOverride, len(os))
	for i, o := range os {
		out[i] = clearedOverride{
			Kind: o.Kind, ID: o.ID, AppRegistrationID: o.AppRegistrationID, AppRegistration: o.AppRegistration,
			KeyVaultSecretName: o.KeyVaultSecretName, Field: o.Field, Old: o.Days,
		}
	}
	return out
}

// auditClearedOverrides records, for each app registration whose overrides
// locking cleared, what it cleared there, so that the app registration's
// and its Team's Activity show it. The Organization defaults' own entry
// lists them all.
func auditClearedOverrides(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, actor audit.Actor, cleared []RotationOverride) error {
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
		if err := audit.Record(ctx, q, audit.Entry{
			Organization: &orgID, Actor: actor, Action: audit.AppRegistrationOverridesCleared,
			TargetType: audit.TargetAppRegistration, TargetID: id.String(),
			Related: audit.ForAppRegistration(id, first.entraTenant, first.team),
			Details: map[string]any{
				"appRegistrationId": id.String(), "appRegistration": first.AppRegistration, "cleared": clearedJSON(os),
			},
		}); err != nil {
			return err
		}
	}
	return nil
}
