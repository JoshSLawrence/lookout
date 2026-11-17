package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// The Activity handlers: the part of the audit log related to one Team or
// one app registration, for the members who may read it. Package tenancy
// checks who may (ActivityRoutes).

const (
	noTeamActivity = "Only this Team's Team members and Organization admins can read its Activity. " +
		"Ask one of its Team owners to add you to the Team."
	noAppRegistrationActivity = "Only Team members of the Team that claims this app registration now, and Organization admins, " +
		"can read its Activity. Ask one of that Team's Team owners to add you to the Team."
)

// ListTeamActivity implements GET /api/v1/orgs/{orgSlug}/teams/{teamId}/activity.
func (s *Server) ListTeamActivity(ctx context.Context, req api.ListTeamActivityRequestObject) (api.ListTeamActivityResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	p := req.Params
	before, size, bad := pageParams(p.Cursor, p.Limit)
	if bad != nil {
		return *bad, nil
	}
	f, bad := auditFilter(auditParams{From: p.From, To: p.To, Actor: p.Actor, Group: p.Group, Action: p.Action,
		AppRegistration: p.AppRegistrationId, EntraTenant: p.EntraTenantId})
	if bad != nil {
		return *bad, nil
	}
	page, err := s.Tenancy.TeamActivity(ctx, m, req.TeamId, f, before, size)
	if err != nil {
		return activityFailure(err, teamNotFound, noTeamActivity)
	}
	out, err := auditPageJSON(page)
	if err != nil {
		return nil, err
	}
	return api.ListTeamActivity200JSONResponse(out), nil
}

// ListAppRegistrationActivity implements GET
// /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/activity.
func (s *Server) ListAppRegistrationActivity(ctx context.Context, req api.ListAppRegistrationActivityRequestObject) (api.ListAppRegistrationActivityResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	p := req.Params
	before, size, bad := pageParams(p.Cursor, p.Limit)
	if bad != nil {
		return *bad, nil
	}
	f, bad := auditFilter(auditParams{From: p.From, To: p.To, Actor: p.Actor, Group: p.Group, Action: p.Action, Team: p.TeamId})
	if bad != nil {
		return *bad, nil
	}
	page, err := s.Tenancy.AppRegistrationActivity(ctx, m, req.AppRegistrationId, f, before, size)
	if err != nil {
		return activityFailure(err, appRegistrationNotFound, noAppRegistrationActivity)
	}
	out, err := auditPageJSON(page)
	if err != nil {
		return nil, err
	}
	return api.ListAppRegistrationActivity200JSONResponse(out), nil
}

// activityFailure answers an Activity that can't be read: 400 for a filter
// that can't be applied, and 404, as for anything a member can't reach,
// when the Team or app registration doesn't exist or the member may not
// read its Activity.
func activityFailure(err error, notFound, noAccess string) (apiError, error) {
	switch {
	case errors.Is(err, audit.ErrInvalidFilter):
		return badRequest(err.Error() + "."), nil
	case errors.Is(err, tenancy.ErrNoActivityAccess):
		return apiError{status: http.StatusNotFound, code: "activity_not_found", message: noAccess}, nil
	}
	return failure(err, notFound)
}

func (e apiError) VisitListTeamActivityResponse(w http.ResponseWriter) error { return e.visit(w) }
func (e apiError) VisitListAppRegistrationActivityResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
