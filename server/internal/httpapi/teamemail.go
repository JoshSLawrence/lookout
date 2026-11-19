package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/optout"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// The Team email handlers: Opt-outs. authorize lets any Organization member
// reach them (TeamEmailRoutes); package optout scopes each change to the
// acting member's own choices on a Team they're on, and lets only a Team's
// members and Organization admins read who gets its email.

// ListMyTeamEmail implements GET /api/v1/orgs/{orgSlug}/team-email.
func (s *Server) ListMyTeamEmail(ctx context.Context, _ api.ListMyTeamEmailRequestObject) (api.ListMyTeamEmailResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	mine, err := s.OptOuts.Mine(ctx, m)
	if err != nil {
		return optOutFailure(err, orgNotFoundMessage)
	}
	out := api.ListMyTeamEmail200JSONResponse{TimeZone: mine.TimeZone, Teams: make([]api.MyTeamEmail, len(mine.Teams))}
	for i, t := range mine.Teams {
		out.Teams[i] = myTeamEmailJSON(t)
	}
	return out, nil
}

// SetMyTeamEmail implements PUT /api/v1/orgs/{orgSlug}/teams/{teamId}/email/me.
func (s *Server) SetMyTeamEmail(ctx context.Context, req api.SetMyTeamEmailRequestObject) (api.SetMyTeamEmailResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	want := optout.Receives{Digest: req.Body.Digest, Routine: req.Body.Routine, Attention: req.Body.Attention}
	t, err := s.OptOuts.SetMine(ctx, m, req.TeamId, want)
	if err != nil {
		return optOutFailure(err, teamNotFound)
	}
	return api.SetMyTeamEmail200JSONResponse(myTeamEmailJSON(t)), nil
}

// GetTeamEmail implements GET /api/v1/orgs/{orgSlug}/teams/{teamId}/email.
func (s *Server) GetTeamEmail(ctx context.Context, req api.GetTeamEmailRequestObject) (api.GetTeamEmailResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	t, err := s.OptOuts.Team(ctx, m, req.TeamId)
	if err != nil {
		return optOutFailure(err, teamNotFound)
	}
	out := api.GetTeamEmail200JSONResponse{
		Members:   t.Members,
		Receiving: api.TeamEmailCounts{Digest: t.Receiving.Digest, Routine: t.Receiving.Routine, Attention: t.Receiving.Attention},
		CanManage: t.CanManage,
	}
	if t.CanManage {
		choices := make([]api.TeamEmailChoice, len(t.Choices))
		for i, c := range t.Choices {
			choices[i] = api.TeamEmailChoice{
				Account:  api.AccountName{Id: c.AccountID, DisplayName: c.DisplayName},
				Role:     api.TeamRole(c.Role),
				Receives: receivesJSON(c.Receives),
				Locked:   groupsJSON(c.Locked),
			}
		}
		out.Choices = &choices
	}
	return out, nil
}

func myTeamEmailJSON(t optout.MyTeam) api.MyTeamEmail {
	return api.MyTeamEmail{
		Team: api.TeamName{Id: t.TeamID, Name: t.TeamName},
		Role: api.TeamRole(t.Role),
		Digest: api.TeamDigestSchedule{
			Cadence: api.DigestCadence(t.Digest.Cadence), Time: timeOfDay(t.Digest.Minute), Weekday: weekdayJSON(t.Digest.Weekday),
		},
		Receives: receivesJSON(t.Receives),
		Locked:   groupsJSON(t.Locked),
	}
}

func receivesJSON(r optout.Receives) api.TeamEmailReceives {
	return api.TeamEmailReceives{Digest: r.Digest, Routine: r.Routine, Attention: r.Attention}
}

func groupsJSON(gs []notify.Group) []api.TeamEmailGroup {
	out := make([]api.TeamEmailGroup, len(gs))
	for i, g := range gs {
		out[i] = api.TeamEmailGroup(g)
	}
	return out
}

// optOutFailure is failure, knowing package optout's errors too.
func optOutFailure(err error, notFound string) (apiError, error) {
	switch {
	case errors.Is(err, optout.ErrNotOnTeam):
		return apiError{status: http.StatusForbidden, code: "not_team_member",
			message: "Only the Team's own members choose which of its email they get. Ask one of its Team owners to add you to the Team first."}, nil
	case errors.Is(err, optout.ErrTeamOwnerAlwaysReceives):
		return apiError{status: http.StatusConflict, code: "team_owner_always_receives",
			message: "Team owners always get Needs attention emails. To stop them, ask another Team owner to make you a Team member."}, nil
	case errors.Is(err, tenancy.ErrTeamMemberRequired):
		return apiError{status: http.StatusForbidden, code: "team_member_required",
			message: "Only this Team's members and Organization admins can see who gets its email. Its Team owners are listed on the Team: ask one of them to add you."}, nil
	}
	return failure(err, notFound)
}

func (e apiError) VisitListMyTeamEmailResponse(w http.ResponseWriter) error { return e.visit(w) }
func (e apiError) VisitSetMyTeamEmailResponse(w http.ResponseWriter) error  { return e.visit(w) }
func (e apiError) VisitGetTeamEmailResponse(w http.ResponseWriter) error    { return e.visit(w) }
