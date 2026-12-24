package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// GetTeamRotationDefaults implements GET /api/v1/orgs/{orgSlug}/teams/{teamId}/rotation-defaults.
func (s *Server) GetTeamRotationDefaults(ctx context.Context, req api.GetTeamRotationDefaultsRequestObject) (api.GetTeamRotationDefaultsResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	d, err := s.Tenancy.TeamRotationDefaults(ctx, m, req.TeamId)
	if errors.Is(err, tenancy.ErrTeamMemberRequired) {
		return apiError{status: http.StatusForbidden, code: "team_member_required",
			message: "Only this Team's members and Organization admins can see its defaults. Its Team owners are listed on the Team: ask one of them to add you."}, nil
	}
	if err != nil {
		return failure(err, orgNotFoundMessage)
	}
	return api.GetTeamRotationDefaults200JSONResponse(teamRotationDefaultsJSON(d)), nil
}

// SetTeamRotationDefaults implements PUT /api/v1/orgs/{orgSlug}/teams/{teamId}/rotation-defaults.
func (s *Server) SetTeamRotationDefaults(ctx context.Context, req api.SetTeamRotationDefaultsRequestObject) (api.SetTeamRotationDefaultsResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	b := req.Body
	own := rotationpolicy.Overrides{
		LifetimeDays: b.Own.LifetimeDays, RotationThresholdDays: b.Own.RotationThresholdDays,
		HeadsUpOffsetDays: b.Own.HeadsUpOffsetDays, DeletionWarningOffsetDays: b.Own.DeletionWarningOffsetDays,
		GracePeriodDays: b.Own.GracePeriodDays,
	}
	c := tenancy.TeamDefaultsChange{Own: own, VaultLocked: b.VaultLocked != nil && *b.VaultLocked}
	if v := b.Vault; v != nil {
		check, err := s.Bindings.TeamVaultCheck(m, v.RegisteredVaultId, v.VaultUri)
		if err != nil {
			return bindingFailure(err, orgNotFoundMessage)
		}
		c.Vault = check
	}
	if l := b.Locked; l != nil {
		c.Locked = rotationpolicy.TeamLocks{
			LifetimeDays: l.LifetimeDays, RotationThresholdDays: l.RotationThresholdDays,
			HeadsUpOffsetDays: l.HeadsUpOffsetDays, DeletionWarningOffsetDays: l.DeletionWarningOffsetDays,
			GracePeriodDays: l.GracePeriodDays,
		}
	}
	d, err := s.Tenancy.SetTeamRotationDefaults(ctx, m, req.TeamId, c, b.Version)
	if v, ok := errors.AsType[rotationpolicy.Violations](err); ok {
		return api.SetTeamRotationDefaults422JSONResponse{ValidationFailedJSONResponse: validationFailed("invalid_team_defaults", v)}, nil
	}
	if locked, ok := errors.AsType[*rotationpolicy.TeamLockedByOrganizationError](err); ok {
		return apiError{status: http.StatusConflict, code: "locked_by_organization", message: lockedByOrganizationMessage(locked.Fields)}, nil
	}
	if isTeamVaultError(err) {
		return bindingFailure(err, orgNotFoundMessage)
	}
	switch {
	case errors.Is(err, tenancy.ErrTeamDefaultsChanged):
		return apiError{status: http.StatusConflict, code: "version_conflict",
			message: "Someone saved this Team's defaults since you opened them, so yours weren't saved. Reload them, check what changed, and save again."}, nil
	case errors.Is(err, tenancy.ErrForbidden):
		return apiError{status: http.StatusForbidden, code: "forbidden",
			message: "Only this Team's Team owners and Organization admins can change its defaults. Ask one of them."}, nil
	case err != nil:
		return failure(err, orgNotFoundMessage)
	}
	return api.SetTeamRotationDefaults200JSONResponse(teamRotationDefaultsJSON(d)), nil
}

// ListTeamRotationOverrides implements GET /api/v1/orgs/{orgSlug}/teams/{teamId}/rotation-defaults/overrides.
func (s *Server) ListTeamRotationOverrides(ctx context.Context, req api.ListTeamRotationOverridesRequestObject) (api.ListTeamRotationOverridesResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	os, err := s.Tenancy.TeamOverrides(ctx, m, req.TeamId)
	if errors.Is(err, tenancy.ErrForbidden) {
		return apiError{status: http.StatusForbidden, code: "forbidden",
			message: "Only this Team's Team owners and Organization admins can see what its Locks would clear. Ask one of them."}, nil
	}
	if err != nil {
		return failure(err, orgNotFoundMessage)
	}
	out := api.TeamRotationOverrides{
		Overrides:     make([]api.RotationOverride, len(os.Overrides)),
		BindingVaults: make([]api.TeamBindingVault, len(os.Vaults)),
	}
	for i, o := range os.Overrides {
		out.Overrides[i] = rotationOverrideJSON(o)
	}
	for i, v := range os.Vaults {
		out.BindingVaults[i] = api.TeamBindingVault{RegisteredVaultId: v.RegisteredVaultID, VaultUri: v.VaultURI, Bindings: v.Bindings}
	}
	return api.ListTeamRotationOverrides200JSONResponse(out), nil
}

// isTeamVaultError reports whether err is package bindings' refusal of the
// vault a Team owner named as the Team's default.
func isTeamVaultError(err error) bool {
	_, notAvailable := errors.AsType[*bindings.VaultNotAvailableError](err)
	_, unregistered := errors.AsType[*bindings.UnregisteredNotAllowedError](err)
	return notAvailable || unregistered || errors.Is(err, bindings.ErrVaultNotAllowed) ||
		errors.Is(err, bindings.ErrInvalidVault) || errors.Is(err, bindings.ErrInvalidVaultURI)
}

// valueNames are how messages name each Team default, by its field: as the
// Defaults tab does.
var valueNames = map[string]string{
	"lifetimeDays":              "Lifetime",
	"rotationThresholdDays":     "rotation",
	"headsUpOffsetDays":         "Heads-up email",
	"deletionWarningOffsetDays": "Deletion warning email",
	"gracePeriodDays":           "Grace period",
}

func lockedByOrganizationMessage(fields []string) string {
	names := make([]string, len(fields))
	for i, f := range fields {
		names[i] = valueNames[f]
	}
	what := names[0]
	if len(names) > 1 {
		what = strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
	}
	if len(names) == 1 {
		return fmt.Sprintf("The Organization defaults lock the %s, so no Team can set its own. Leave it blank to follow them, or ask an Organization admin to unlock it.", what)
	}
	return fmt.Sprintf("The Organization defaults lock the %s, so no Team can set its own. Leave them blank to follow them, or ask an Organization admin to unlock them.", what)
}

func teamRotationDefaultsJSON(d tenancy.TeamRotationDefaults) api.TeamRotationDefaults {
	out := api.TeamRotationDefaults{
		TeamId: d.TeamID,
		Own: api.TeamDefaultValues{
			LifetimeDays: d.LifetimeDays, RotationThresholdDays: d.RotationThresholdDays,
			HeadsUpOffsetDays: d.HeadsUpOffsetDays, DeletionWarningOffsetDays: d.DeletionWarningOffsetDays,
			GracePeriodDays: d.GracePeriodDays,
		},
		Locked: api.TeamDefaultLocks{
			LifetimeDays: d.Locked.LifetimeDays, RotationThresholdDays: d.Locked.RotationThresholdDays,
			HeadsUpOffsetDays: d.Locked.HeadsUpOffsetDays, DeletionWarningOffsetDays: d.Locked.DeletionWarningOffsetDays,
			GracePeriodDays: d.Locked.GracePeriodDays,
		},
		Vault:       teamDefaultVaultJSON(d.Vault),
		VaultLocked: d.VaultLocked,
		Effective:   rotationValuesJSON(d.Effective),
		Version:     d.Version,
		UpdatedAt:   d.UpdatedAt,
		CanManage:   d.CanManage,
	}
	if by := d.UpdatedBy; by != nil {
		out.UpdatedBy = &api.AccountName{Id: by.ID, DisplayName: by.DisplayName}
	}
	return out
}

// teamDefaultVaultJSON is a Team's default Key Vault, or nil.
func teamDefaultVaultJSON(v *tenancy.TeamVault) *api.TeamDefaultVault {
	if v == nil {
		return nil
	}
	out := &api.TeamDefaultVault{VaultUri: v.VaultURI}
	if r := v.RegisteredVault; r != nil {
		out.RegisteredVault = &api.TeamDefaultRegisteredVault{Id: r.ID, Name: r.Name}
	}
	return out
}

// rotationValuesJSON are a binding's values, or a Team's, with where each
// comes from.
func rotationValuesJSON(v rotationpolicy.Values) api.RotationValues {
	return api.RotationValues{
		LifetimeDays:              rotationValueJSON(v.Lifetime),
		RotationThresholdDays:     rotationValueJSON(v.RotationThreshold),
		HeadsUpOffsetDays:         rotationValueJSON(v.HeadsUpOffset),
		DeletionWarningOffsetDays: rotationValueJSON(v.DeletionWarningOffset),
		GracePeriodDays:           rotationValueJSON(v.GracePeriod),
	}
}

func rotationValueJSON(v rotationpolicy.Value) api.RotationValue {
	out := api.RotationValue{Days: v.Days, Source: api.RotationValueSource(v.Source)}
	if v.LockedBy != rotationpolicy.LockedByNobody {
		by := api.RotationValueLockedBy(v.LockedBy)
		out.LockedBy = &by
	}
	return out
}

func (e apiError) VisitGetTeamRotationDefaultsResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
func (e apiError) VisitSetTeamRotationDefaultsResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
func (e apiError) VisitListTeamRotationOverridesResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
