package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// The Rotation bindings that differ from the current defaults
// (defaults-grandfathering.md §4). Every member may ask (OrgMemberRoutes):
// package tenancy lists only those the Account may edit.

// differingForbidden answers someone who may edit none of the bindings asked
// for.
var differingForbidden = apiError{status: http.StatusForbidden, code: "forbidden",
	message: "Only Organization admins, and Team owners for their own Teams, can see which Rotation bindings differ from the current defaults and update them. Ask one of them."}

// ListDifferingBindings implements GET /api/v1/orgs/{orgSlug}/rotation-bindings.
func (s *Server) ListDifferingBindings(ctx context.Context, req api.ListDifferingBindingsRequestObject) (api.ListDifferingBindingsResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	p := req.Params
	f := differingFilter(p.Q, p.TeamId, p.Differs)
	f.Limit = tenancy.DefaultDifferingLimit
	if p.Limit != nil {
		f.Limit = *p.Limit
	}
	if p.Cursor != nil {
		f.After = *p.Cursor
	}
	list, err := s.Tenancy.ListDifferingBindings(ctx, m, f)
	switch {
	case errors.Is(err, tenancy.ErrInvalidDifferingFilter):
		return badRequest(err.Error() + "."), nil
	case errors.Is(err, tenancy.ErrForbidden):
		return differingForbidden, nil
	case err != nil:
		return failure(err, orgNotFoundMessage)
	}
	out := api.DifferingBindingList{Bindings: make([]api.DifferingBinding, len(list.Bindings)), Total: list.Total, CloseMatches: list.CloseMatches}
	if list.Next != "" {
		out.NextCursor = &list.Next
	}
	for i, b := range list.Bindings {
		out.Bindings[i] = api.DifferingBinding{
			Id: b.ID, AppRegistrationId: b.AppRegistrationID, AppRegistrationName: b.AppRegistrationName, TeamId: b.TeamID, TeamName: b.TeamName,
			VaultUri: b.VaultURI, KeyVaultSecretName: b.KeyVaultSecretName, Schedule: scheduleJSON(b.Schedule),
			Defaults:            bindingDefaultsJSON(b.Defaults, b.MaxLifetimeDays),
			RotatesStraightAway: b.RotatesStraightAway, CurrentEndsAt: b.CurrentEndAt,
		}
		if b.RegisteredVaultID != nil && b.RegisteredVaultName != nil {
			out.Bindings[i].RegisteredVault = &api.BindingRegisteredVault{Id: *b.RegisteredVaultID, Name: *b.RegisteredVaultName}
		}
	}
	return api.ListDifferingBindings200JSONResponse(out), nil
}

// CountDifferingBindings implements GET /api/v1/orgs/{orgSlug}/rotation-bindings/counts.
func (s *Server) CountDifferingBindings(ctx context.Context, req api.CountDifferingBindingsRequestObject) (api.CountDifferingBindingsResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	n, err := s.Tenancy.CountDifferingBindings(ctx, m, req.Params.TeamId)
	if errors.Is(err, tenancy.ErrForbidden) {
		return differingForbidden, nil
	}
	if err != nil {
		return failure(err, orgNotFoundMessage)
	}
	return api.CountDifferingBindings200JSONResponse{Differing: n.Differing, Total: n.Total}, nil
}

// differingFilter is the list's search and filters: what the list and a bulk
// action's selection of it (bindingQuery) share, so a selection's rows are
// the list's.
func differingFilter(q *string, team *uuid.UUID, differs *api.BindingDiffers) tenancy.DifferingFilter {
	f := tenancy.DifferingFilter{TeamID: team}
	if q != nil {
		f.Query = *q
	}
	if differs != nil {
		f.Differs = tenancy.Differs(*differs)
	}
	return f
}

func (e apiError) VisitListDifferingBindingsResponse(w http.ResponseWriter) error { return e.visit(w) }
func (e apiError) VisitCountDifferingBindingsResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
