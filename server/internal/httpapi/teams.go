package httpapi

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// The Team handlers. authorize lets any Organization member reach the
// routes in TeamRoutes; package tenancy then checks the Account's Team role,
// or that it's an Organization admin, inside the transaction that makes
// the change.

const (
	teamNotFound       = "This Organization has no Team with this ID. Reload the list of Teams."
	teamMemberNotFound = "This Account isn't on this Team, or isn't a member of this Organization. Reload the Team's members."
)

// ListTeams implements GET /api/v1/orgs/{orgSlug}/teams.
func (s *Server) ListTeams(ctx context.Context, req api.ListTeamsRequestObject) (api.ListTeamsResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	p := req.Params
	f := teamListFilter(p.Q, p.Mine)
	f.Limit = tenancy.DefaultTeamLimit
	if p.Limit != nil {
		f.Limit = *p.Limit
	}
	if p.Cursor != nil {
		f.After = *p.Cursor
	}
	if p.CountOnly != nil {
		f.CountOnly = *p.CountOnly
	}
	// match=fuzzy was Team search's letters in order. It's accepted and
	// ignored: a picker's search is the one search, with close matches
	// (lists-at-scale.md §9).
	if p.Match != nil && !p.Match.Valid() {
		return badRequest("match must be contains or fuzzy."), nil
	}
	list, err := s.Tenancy.ListTeams(ctx, m, f)
	if errors.Is(err, tenancy.ErrInvalidTeamFilter) {
		return badRequest(err.Error() + "."), nil
	}
	if err != nil {
		return failure(err, teamNotFound)
	}
	out := api.TeamList{Teams: make([]api.Team, len(list.Teams)), Total: list.Total, CloseMatches: list.CloseMatches}
	if list.Next != "" {
		out.NextCursor = &list.Next
	}
	for i, t := range list.Teams {
		out.Teams[i] = teamJSON(t)
	}
	return api.ListTeams200JSONResponse(out), nil
}

// teamListFilter is the Teams list's search and toggle: what the list and a
// bulk action's selection of it (teamQuery) share, so a selection's rows
// are the list's.
func teamListFilter(q *string, mine *bool) tenancy.TeamFilter {
	var f tenancy.TeamFilter
	if q != nil {
		f.Query = *q
	}
	if mine != nil {
		f.Mine = *mine
	}
	return f
}

// CreateTeam implements POST /api/v1/orgs/{orgSlug}/teams.
func (s *Server) CreateTeam(ctx context.Context, req api.CreateTeamRequestObject) (api.CreateTeamResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	team, err := s.Tenancy.CreateTeam(ctx, m, req.Body.Name)
	if err != nil {
		return failure(err, orgNotFoundMessage)
	}
	return api.CreateTeam201JSONResponse(teamJSON(team)), nil
}

// GetTeam implements GET /api/v1/orgs/{orgSlug}/teams/{teamId}.
func (s *Server) GetTeam(ctx context.Context, req api.GetTeamRequestObject) (api.GetTeamResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	team, err := s.Tenancy.GetTeam(ctx, m, req.TeamId)
	if err != nil {
		return failure(err, teamNotFound)
	}
	return api.GetTeam200JSONResponse(teamJSON(team)), nil
}

// DeleteTeam implements POST /api/v1/orgs/{orgSlug}/teams/{teamId}/delete.
func (s *Server) DeleteTeam(ctx context.Context, req api.DeleteTeamRequestObject) (api.DeleteTeamResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Tenancy.DeleteTeam(ctx, m, req.TeamId, req.Body.ConfirmName); err != nil {
		return failure(err, teamNotFound)
	}
	return api.DeleteTeam204Response{}, nil
}

// ListTeamMembers implements GET /api/v1/orgs/{orgSlug}/teams/{teamId}/members.
func (s *Server) ListTeamMembers(ctx context.Context, req api.ListTeamMembersRequestObject) (api.ListTeamMembersResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	p := req.Params
	f := tenancy.TeamMemberFilter{Limit: tenancy.DefaultTeamMemberLimit}
	if p.Q != nil {
		f.Query = *p.Q
	}
	if p.Limit != nil {
		f.Limit = *p.Limit
	}
	if p.Cursor != nil {
		f.After = *p.Cursor
	}
	if p.CountOnly != nil {
		f.CountOnly = *p.CountOnly
	}
	list, err := s.Tenancy.ListTeamMembers(ctx, m, req.TeamId, f)
	if errors.Is(err, tenancy.ErrInvalidTeamMemberFilter) {
		return badRequest(err.Error() + "."), nil
	}
	if err != nil {
		return failure(err, teamNotFound)
	}
	out := api.TeamMemberList{Members: make([]api.TeamMember, len(list.Members)), Total: list.Total, CloseMatches: list.CloseMatches}
	if list.Next != "" {
		out.NextCursor = &list.Next
	}
	for i, r := range list.Members {
		out.Members[i] = teamMemberJSON(r, m)
	}
	return api.ListTeamMembers200JSONResponse(out), nil
}

// AddTeamMember implements POST /api/v1/orgs/{orgSlug}/teams/{teamId}/members.
func (s *Server) AddTeamMember(ctx context.Context, req api.AddTeamMemberRequestObject) (api.AddTeamMemberResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	role := tenancy.TeamRole(req.Body.Role)
	if !role.Valid() {
		return badRequest(fmt.Sprintf("%q isn't a Team role. Use member or owner.", req.Body.Role)), nil
	}
	member, err := s.Tenancy.AddTeamMember(ctx, m, req.TeamId, req.Body.AccountId, role)
	if err != nil {
		return failure(err, memberNotFound)
	}
	return api.AddTeamMember201JSONResponse(teamMemberJSON(member, m)), nil
}

// SetTeamMemberRole implements PUT /api/v1/orgs/{orgSlug}/teams/{teamId}/members/{accountId}/role.
func (s *Server) SetTeamMemberRole(ctx context.Context, req api.SetTeamMemberRoleRequestObject) (api.SetTeamMemberRoleResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	role := tenancy.TeamRole(req.Body.Role)
	if !role.Valid() {
		return badRequest(fmt.Sprintf("%q isn't a Team role. Use member or owner.", req.Body.Role)), nil
	}
	member, err := s.Tenancy.SetTeamMemberRole(ctx, m, req.TeamId, req.AccountId, role, req.Body.ReplacementOwnerId)
	if err != nil {
		return failure(err, teamMemberNotFound)
	}
	return api.SetTeamMemberRole200JSONResponse(teamMemberJSON(member, m)), nil
}

// RemoveTeamMember implements DELETE /api/v1/orgs/{orgSlug}/teams/{teamId}/members/{accountId}.
func (s *Server) RemoveTeamMember(ctx context.Context, req api.RemoveTeamMemberRequestObject) (api.RemoveTeamMemberResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Tenancy.RemoveTeamMember(ctx, m, req.TeamId, req.AccountId, req.Params.ReplacementOwnerId); err != nil {
		return failure(err, teamMemberNotFound)
	}
	return api.RemoveTeamMember204Response{}, nil
}

// GetMember implements GET /api/v1/orgs/{orgSlug}/members/{accountId}.
func (s *Server) GetMember(ctx context.Context, req api.GetMemberRequestObject) (api.GetMemberResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	member, teams, err := s.Tenancy.MemberTeams(ctx, m, req.AccountId)
	if err != nil {
		return failure(err, memberNotFound)
	}
	out := api.MemberDetail{Member: memberJSON(member), Teams: make([]api.MemberTeam, len(teams))}
	for i, t := range teams {
		out.Teams[i] = api.MemberTeam{
			Team:          api.TeamName{Id: t.ID, Name: t.Name},
			Role:          api.TeamRole(t.Role),
			LastTeamOwner: t.LastOwner,
		}
	}
	return api.GetMember200JSONResponse(out), nil
}

// PreviewOwnershipTransfer implements GET /api/v1/orgs/{orgSlug}/members/{accountId}/ownership-transfer.
func (s *Server) PreviewOwnershipTransfer(ctx context.Context, req api.PreviewOwnershipTransferRequestObject) (api.PreviewOwnershipTransferResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	removeSource := req.Params.RemoveSource != nil && *req.Params.RemoveSource
	t, err := s.Tenancy.PreviewTransfer(ctx, m, req.AccountId, req.Params.TargetAccountId, removeSource)
	if err != nil {
		return failure(err, memberNotFound)
	}
	return api.PreviewOwnershipTransfer200JSONResponse(transferJSON(t)), nil
}

// TransferOwnership implements POST /api/v1/orgs/{orgSlug}/members/{accountId}/ownership-transfer.
func (s *Server) TransferOwnership(ctx context.Context, req api.TransferOwnershipRequestObject) (api.TransferOwnershipResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	removeSource := req.Body.RemoveSource != nil && *req.Body.RemoveSource
	t, err := s.Tenancy.TransferOwnership(ctx, m, req.AccountId, req.Body.TargetAccountId, removeSource, req.Body.TeamIds)
	if err != nil {
		return failure(err, memberNotFound)
	}
	return api.TransferOwnership200JSONResponse(transferJSON(t)), nil
}

// parseReplacements reads removeMember's replacementOwner parameters, each
// "<teamId>:<accountId>", or returns the 400 to send.
func parseReplacements(params []string) (map[uuid.UUID]uuid.UUID, *apiError) {
	out := make(map[uuid.UUID]uuid.UUID, len(params))
	for _, p := range params {
		team, account, ok := strings.Cut(p, ":")
		teamID, err1 := uuid.Parse(team)
		accountID, err2 := uuid.Parse(account)
		if !ok || err1 != nil || err2 != nil {
			e := badRequest(fmt.Sprintf("replacementOwner %q isn't <teamId>:<accountId>.", p))
			return nil, &e
		}
		if _, dup := out[teamID]; dup {
			e := badRequest(fmt.Sprintf("replacementOwner names Team %s more than once. Name one replacement Team owner per Team.", teamID))
			return nil, &e
		}
		out[teamID] = accountID
	}
	return out, nil
}

func teamJSON(t tenancy.Team) api.Team {
	out := api.Team{
		Id:          t.ID,
		Name:        t.Name,
		CreatedAt:   t.CreatedAt,
		MemberCount: int(t.MemberCount),
		Owners:      make([]api.AccountName, len(t.Owners)),
		CanManage:   t.CanManage,
	}
	for i, o := range t.Owners {
		out.Owners[i] = api.AccountName{Id: o.ID, DisplayName: o.DisplayName}
	}
	if t.MyRole != "" {
		role := api.TeamMyRole(t.MyRole)
		out.MyRole = &role
	}
	if r := t.MyMembershipRequest; r != nil {
		out.MyMembershipRequest = &api.PendingMembershipRequest{Id: r.ID, CreatedAt: r.CreatedAt}
	}
	return out
}

// teamMemberJSON is a Team member as viewer may see them: their last sign-in
// only if viewer is an Organization admin (ADR-0012). Any member can create
// a Team and add anyone to it, so every response with Team members leaves
// it out for everyone else.
func teamMemberJSON(r dbq.GetTeamMemberRow, viewer tenancy.Membership) api.TeamMember {
	out := api.TeamMember{
		Account: api.AccountSummary{Id: r.ID, DisplayName: r.DisplayName, Email: r.Email, Username: r.Username},
		Role:    api.TeamRole(r.Role),
		AddedAt: r.AddedAt,
	}
	if viewer.IsAdmin() {
		out.LastSignInAt = &r.LastSignInAt
	}
	return out
}

func transferJSON(t tenancy.Transfer) api.OwnershipTransfer {
	out := api.OwnershipTransfer{
		Source:       api.AccountName{Id: t.Source.ID, DisplayName: t.Source.DisplayName},
		Target:       api.AccountName{Id: t.Target.ID, DisplayName: t.Target.DisplayName},
		RemoveSource: t.RemoveSource,
		Teams:        make([]api.OwnershipTransferTeam, len(t.Teams)),
	}
	for i, team := range t.Teams {
		out.Teams[i] = api.OwnershipTransferTeam{
			Team:   api.TeamName{Id: team.ID, Name: team.Name},
			Target: api.OwnershipTransferTeamTarget(team.Target),
			Source: api.OwnershipTransferTeamSource(team.Source),
		}
	}
	return out
}
