package httpapi

import (
	"context"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/session"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// GetMe implements GET /api/v1/me.
func (s *Server) GetMe(ctx context.Context, _ api.GetMeRequestObject) (api.GetMeResponseObject, error) {
	sess, ok := session.FromContext(ctx)
	if !ok {
		return api.GetMe401JSONResponse{UnauthorizedJSONResponse: notSignedIn}, nil
	}
	memberships, err := s.Tenancy.Memberships(ctx, sess.Account.ID)
	if err != nil {
		return nil, err
	}
	orgs := make([]api.MyOrganization, len(memberships))
	for i, m := range memberships {
		orgs[i] = myOrganization(m)
	}
	var defaultSlug *string
	if slug := tenancy.DefaultSlug(sess.Account, memberships); slug != "" {
		defaultSlug = &slug
	}
	a := sess.Account
	return api.GetMe200JSONResponse{
		Account: api.Account{
			Id:            a.ID,
			EntraTenantId: a.EntraTenantID,
			EntraObjectId: a.EntraObjectID,
			DisplayName:   a.DisplayName,
			Email:         a.Email,
			Username:      a.Username,
			Upn:           a.Upn,
			LastSignInAt:  a.LastSignInAt,
		},
		IsPlatformOperator:      sess.IsPlatformOperator,
		Organizations:           orgs,
		DefaultOrganizationSlug: defaultSlug,
		CsrfToken:               sess.CSRFToken,
		LookoutVersion:          s.Version,
	}, nil
}

// ListMyTeams implements GET /api/v1/me/teams.
func (s *Server) ListMyTeams(ctx context.Context, _ api.ListMyTeamsRequestObject) (api.ListMyTeamsResponseObject, error) {
	sess, ok := session.FromContext(ctx)
	if !ok {
		return api.ListMyTeams401JSONResponse{UnauthorizedJSONResponse: notSignedIn}, nil
	}
	teams, err := s.Tenancy.MyTeams(ctx, sess.Account.ID)
	if err != nil {
		return nil, err
	}
	out := api.MyTeamList{Teams: make([]api.MyTeam, len(teams))}
	for i, t := range teams {
		out.Teams[i] = api.MyTeam{
			OrganizationSlug: t.OrganizationSlug,
			Team:             api.TeamName{Id: t.ID, Name: t.Name},
			Role:             api.TeamRole(t.Role),
		}
	}
	return api.ListMyTeams200JSONResponse(out), nil
}

// SetDefaultOrganization implements PUT /api/v1/me/default-organization.
func (s *Server) SetDefaultOrganization(ctx context.Context, req api.SetDefaultOrganizationRequestObject) (api.SetDefaultOrganizationResponseObject, error) {
	sess, ok := session.FromContext(ctx)
	if !ok {
		return unauthorized(), nil
	}
	if err := s.Tenancy.SetDefault(ctx, sess.Account.ID, req.Body.Slug); err != nil {
		return failure(err, orgNotFoundMessage)
	}
	return api.SetDefaultOrganization204Response{}, nil
}

const myInvitationNotFound = "No pending Invitation with this ID is addressed to your UPN. Sign in with the Entra account whose UPN it was sent to, or ask an Organization admin to invite your UPN."

// ListMyInvitations implements GET /api/v1/me/invitations.
func (s *Server) ListMyInvitations(ctx context.Context, _ api.ListMyInvitationsRequestObject) (api.ListMyInvitationsResponseObject, error) {
	sess, ok := session.FromContext(ctx)
	if !ok {
		return unauthorized(), nil
	}
	rows, err := s.Tenancy.MyInvitations(ctx, sess.Account)
	if err != nil {
		return nil, err
	}
	out := api.MyInvitationList{Invitations: make([]api.MyInvitation, len(rows))}
	for i, r := range rows {
		out.Invitations[i] = api.MyInvitation{
			Id:           r.ID,
			Email:        r.Email,
			Organization: api.OrganizationName{Slug: r.OrganizationSlug, Name: r.OrganizationName},
			Role:         api.Role(r.Role),
			InvitedBy:    api.AccountName{Id: r.InvitedBy, DisplayName: r.InvitedByName},
			CreatedAt:    r.CreatedAt,
			ExpiresAt:    r.ExpiresAt,
		}
	}
	return api.ListMyInvitations200JSONResponse(out), nil
}

// AcceptInvitation implements POST /api/v1/me/invitations/{invitationId}/accept.
func (s *Server) AcceptInvitation(ctx context.Context, req api.AcceptInvitationRequestObject) (api.AcceptInvitationResponseObject, error) {
	sess, ok := session.FromContext(ctx)
	if !ok {
		return unauthorized(), nil
	}
	m, err := s.Tenancy.AcceptInvitation(ctx, sess.Account, req.InvitationId)
	if err != nil {
		return failure(err, myInvitationNotFound)
	}
	s.Log.InfoContext(ctx, "accepted an Invitation", "account_id", sess.Account.ID, "organization_id", m.OrgID)
	return api.AcceptInvitation200JSONResponse(myOrganization(m)), nil
}

// DeclineInvitation implements POST /api/v1/me/invitations/{invitationId}/decline.
func (s *Server) DeclineInvitation(ctx context.Context, req api.DeclineInvitationRequestObject) (api.DeclineInvitationResponseObject, error) {
	sess, ok := session.FromContext(ctx)
	if !ok {
		return unauthorized(), nil
	}
	if err := s.Tenancy.DeclineInvitation(ctx, sess.Account, req.InvitationId); err != nil {
		return failure(err, myInvitationNotFound)
	}
	return api.DeclineInvitation204Response{}, nil
}
