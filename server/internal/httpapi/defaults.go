package httpapi

import (
	"context"
	"errors"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// GetOrganizationDefaults implements GET /api/v1/orgs/{orgSlug}/defaults.
func (s *Server) GetOrganizationDefaults(ctx context.Context, _ api.GetOrganizationDefaultsRequestObject) (api.GetOrganizationDefaultsResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	d, err := s.Tenancy.Defaults(ctx, m)
	if err != nil {
		return failure(err, orgNotFoundMessage)
	}
	return api.GetOrganizationDefaults200JSONResponse(defaultsJSON(d)), nil
}

// SetOrganizationDefaults implements PUT /api/v1/orgs/{orgSlug}/defaults.
func (s *Server) SetOrganizationDefaults(ctx context.Context, req api.SetOrganizationDefaultsRequestObject) (api.SetOrganizationDefaultsResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	d, err := s.Tenancy.SetDefaults(ctx, m, defaultsFromJSON(*req.Body))
	var v rotationpolicy.Violations
	if errors.As(err, &v) {
		return api.SetOrganizationDefaults422JSONResponse{ValidationFailedJSONResponse: validationFailed("invalid_organization_defaults", v)}, nil
	}
	if err != nil {
		return failure(err, orgNotFoundMessage)
	}
	return api.SetOrganizationDefaults200JSONResponse(defaultsJSON(d)), nil
}

// ListRotationOverrides implements GET /api/v1/orgs/{orgSlug}/defaults/overrides.
func (s *Server) ListRotationOverrides(ctx context.Context, _ api.ListRotationOverridesRequestObject) (api.ListRotationOverridesResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	os, err := s.Tenancy.Overrides(ctx, m)
	if err != nil {
		return failure(err, orgNotFoundMessage)
	}
	teams, err := s.Tenancy.TeamDefaultValues(ctx, m)
	if err != nil {
		return failure(err, orgNotFoundMessage)
	}
	out := api.RotationOverrides{Overrides: make([]api.RotationOverride, len(os)), TeamDefaults: make([]api.TeamDefaultOverride, len(teams))}
	for i, t := range teams {
		out.TeamDefaults[i] = api.TeamDefaultOverride{
			TeamId: t.TeamID, Team: t.Team, Field: api.TeamDefaultOverrideField(t.Field), Days: t.Days, Locked: t.Locked,
		}
	}
	for i, o := range os {
		out.Overrides[i] = rotationOverrideJSON(o)
	}
	return api.ListRotationOverrides200JSONResponse(out), nil
}

func rotationOverrideJSON(o tenancy.RotationOverride) api.RotationOverride {
	var name *string
	if o.KeyVaultSecretName != "" {
		name = &o.KeyVaultSecretName
	}
	var vault *api.BindingRegisteredVault
	if o.RegisteredVaultID != nil && o.RegisteredVault != nil {
		vault = &api.BindingRegisteredVault{Id: *o.RegisteredVaultID, Name: *o.RegisteredVault}
	}
	return api.RotationOverride{
		Kind: api.RotationOverrideKind(o.Kind), Id: o.ID, AppRegistrationId: o.AppRegistrationID,
		AppRegistration: o.AppRegistration, KeyVaultSecretName: name,
		VaultUri: o.VaultURI, RegisteredVault: vault,
		Field: api.RotationOverrideField(o.Field), Days: o.Days,
	}
}

// validationFailed is the 422 body for broken rules.
func validationFailed(code string, v rotationpolicy.Violations) api.ValidationFailedJSONResponse {
	out := api.ValidationFailedJSONResponse{Code: code, Message: v.Error(), Violations: make([]api.Violation, len(v))}
	for i, x := range v {
		out.Violations[i] = api.Violation{Field: x.Field, Rule: api.ViolationRule(x.Rule), Message: x.Message}
	}
	return out
}

func defaultsJSON(d tenancy.OrganizationDefaults) api.OrganizationDefaults {
	allowed := make([]api.LifetimeDays, len(d.Lifetime.AllowedDays))
	for i, x := range d.Lifetime.AllowedDays {
		allowed[i] = api.LifetimeDays(x)
	}
	offsets := d.UnmanagedExpiryWarningOffsets.Days
	if offsets == nil {
		offsets = []int{}
	}
	return api.OrganizationDefaults{
		Lifetime:                      api.LifetimeDefault{Days: api.LifetimeDays(d.Lifetime.Days), Locked: d.Lifetime.Locked, AllowedDays: allowed},
		RotationThreshold:             api.DaysDefault(d.RotationThreshold),
		HeadsUpOffset:                 api.DaysDefault(d.HeadsUpOffset),
		DeletionWarningOffset:         api.DaysDefault(d.DeletionWarningOffset),
		UnmanagedExpiryWarningOffsets: api.OffsetsDefault{Days: offsets},
		SyncIntervalSeconds:           d.SyncIntervalSeconds,
		ListSyncIntervalSeconds:       d.ListSyncIntervalSeconds,
	}
}

func defaultsFromJSON(b api.OrganizationDefaults) tenancy.OrganizationDefaults {
	allowed := make([]int, len(b.Lifetime.AllowedDays))
	for i, x := range b.Lifetime.AllowedDays {
		allowed[i] = int(x)
	}
	offsets := b.UnmanagedExpiryWarningOffsets.Days
	if offsets == nil {
		offsets = []int{}
	}
	return tenancy.OrganizationDefaults{
		Defaults: rotationpolicy.Defaults{
			Lifetime:                      rotationpolicy.LifetimeDefault{Days: int(b.Lifetime.Days), Locked: b.Lifetime.Locked, AllowedDays: allowed},
			RotationThreshold:             rotationpolicy.DaysDefault(b.RotationThreshold),
			HeadsUpOffset:                 rotationpolicy.DaysDefault(b.HeadsUpOffset),
			DeletionWarningOffset:         rotationpolicy.DaysDefault(b.DeletionWarningOffset),
			UnmanagedExpiryWarningOffsets: rotationpolicy.OffsetsDefault{Days: offsets},
		},
		SyncIntervalSeconds:     b.SyncIntervalSeconds,
		ListSyncIntervalSeconds: b.ListSyncIntervalSeconds,
	}
}
