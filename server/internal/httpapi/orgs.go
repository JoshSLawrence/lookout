package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/session"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// The Organization-scoped handlers. authorize has already resolved the
// signed-in Account's membership of {orgSlug}, and checked its role; every
// handler passes the membership, and so its Organization ID, to package
// tenancy.

const (
	memberNotFound     = "This Account isn't a member of this Organization. Reload the list of members."
	invitationNotFound = "This Organization has no Invitation with this ID. Reload the list of Invitations."
)

// GetOrganization implements GET /api/v1/orgs/{orgSlug}.
func (s *Server) GetOrganization(ctx context.Context, _ api.GetOrganizationRequestObject) (api.GetOrganizationResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	return api.GetOrganization200JSONResponse(myOrganization(m)), nil
}

// ListMembers implements GET /api/v1/orgs/{orgSlug}/members.
func (s *Server) ListMembers(ctx context.Context, req api.ListMembersRequestObject) (api.ListMembersResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	p := req.Params
	f := tenancy.MemberFilter{Limit: tenancy.DefaultMemberLimit}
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
	list, err := s.Tenancy.ListMembers(ctx, m, f)
	if errors.Is(err, tenancy.ErrInvalidMemberFilter) {
		return badRequest(err.Error() + "."), nil
	}
	if err != nil {
		return failure(err, orgNotFoundMessage)
	}
	out := api.MemberList{Members: make([]api.Member, len(list.Members)), Total: list.Total, CloseMatches: list.CloseMatches}
	if list.Next != "" {
		out.NextCursor = &list.Next
	}
	for i, r := range list.Members {
		out.Members[i] = memberJSON(r)
	}
	return api.ListMembers200JSONResponse(out), nil
}

// SearchMembers implements GET /api/v1/orgs/{orgSlug}/member-search.
func (s *Server) SearchMembers(ctx context.Context, req api.SearchMembersRequestObject) (api.SearchMembersResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	if limited := s.allowMemberSearch(ctx, m); limited != nil {
		return *limited, nil
	}
	limit := tenancy.MaxMemberSearchLimit
	if req.Params.Limit != nil {
		limit = *req.Params.Limit
	}
	found, err := s.Tenancy.SearchMembers(ctx, m, req.Params.Q, limit)
	if err != nil {
		return failure(err, orgNotFoundMessage)
	}
	return api.SearchMembers200JSONResponse(api.MemberSearchResults{
		Accounts:     foundMembersJSON(found.Matches),
		CloseMatches: foundMembersJSON(found.CloseMatches),
	}), nil
}

// foundMembersJSON is who a member search found, as the API has them.
func foundMembersJSON(found []tenancy.FoundMember) []api.AccountSummary {
	out := make([]api.AccountSummary, len(found))
	for i, r := range found {
		out[i] = api.AccountSummary{Id: r.ID, DisplayName: r.DisplayName, Email: r.Email, Username: r.Username}
	}
	return out
}

// notARole refuses a role that isn't one of an Organization's.
func notARole(role tenancy.Role) string {
	return fmt.Sprintf("%q isn't a role. Use member or admin.", role)
}

// SetMemberRole implements PUT /api/v1/orgs/{orgSlug}/members/{accountId}/role.
func (s *Server) SetMemberRole(ctx context.Context, req api.SetMemberRoleRequestObject) (api.SetMemberRoleResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	role := tenancy.Role(req.Body.Role)
	if !role.Valid() {
		return badRequest(notARole(role)), nil
	}
	member, err := s.Tenancy.SetMemberRole(ctx, m, req.AccountId, role)
	if err != nil {
		return failure(err, memberNotFound)
	}
	return api.SetMemberRole200JSONResponse(memberJSON(member)), nil
}

// RemoveMember implements DELETE /api/v1/orgs/{orgSlug}/members/{accountId}.
func (s *Server) RemoveMember(ctx context.Context, req api.RemoveMemberRequestObject) (api.RemoveMemberResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	var params []string
	if req.Params.ReplacementOwner != nil {
		params = *req.Params.ReplacementOwner
	}
	replacements, bad := parseReplacements(params)
	if bad != nil {
		return *bad, nil
	}
	if err := s.Tenancy.RemoveMember(ctx, m, req.AccountId, replacements); err != nil {
		return failure(err, memberNotFound)
	}
	return api.RemoveMember204Response{}, nil
}

// ListInvitations implements GET /api/v1/orgs/{orgSlug}/invitations.
func (s *Server) ListInvitations(ctx context.Context, req api.ListInvitationsRequestObject) (api.ListInvitationsResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	p := req.Params
	f := tenancy.InvitationFilter{Limit: tenancy.DefaultInvitationLimit}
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
	list, err := s.Tenancy.ListInvitations(ctx, m, f)
	if errors.Is(err, tenancy.ErrInvalidInvitationFilter) {
		return badRequest(err.Error() + "."), nil
	}
	if err != nil {
		return failure(err, orgNotFoundMessage)
	}
	now := time.Now()
	out := api.InvitationList{
		Invitations: make([]api.Invitation, len(list.Invitations)),
		Total:       list.Total, Pending: list.Pending, CloseMatches: list.CloseMatches,
	}
	if list.Next != "" {
		out.NextCursor = &list.Next
	}
	for i, r := range list.Invitations {
		out.Invitations[i] = invitationJSON(r, now)
	}
	return api.ListInvitations200JSONResponse(out), nil
}

// CreateInvitation implements POST /api/v1/orgs/{orgSlug}/invitations.
func (s *Server) CreateInvitation(ctx context.Context, req api.CreateInvitationRequestObject) (api.CreateInvitationResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	role := tenancy.RoleMember
	if req.Body.Role != nil {
		role = tenancy.Role(*req.Body.Role)
	}
	if !role.Valid() {
		return badRequest(notARole(role)), nil
	}
	inv, err := s.Tenancy.Invite(ctx, m, accountName(ctx), req.Body.Email, role)
	if err != nil {
		return failure(err, orgNotFoundMessage)
	}
	return api.CreateInvitation201JSONResponse(invitationJSON(inv, time.Now())), nil
}

// ResendInvitation implements POST /api/v1/orgs/{orgSlug}/invitations/{invitationId}/resend.
func (s *Server) ResendInvitation(ctx context.Context, req api.ResendInvitationRequestObject) (api.ResendInvitationResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	inv, err := s.Tenancy.ResendInvitation(ctx, m, accountName(ctx), req.InvitationId)
	if err != nil {
		return failure(err, invitationNotFound)
	}
	return api.ResendInvitation200JSONResponse(invitationJSON(inv, time.Now())), nil
}

// SetInvitationRole implements PUT /api/v1/orgs/{orgSlug}/invitations/{invitationId}/role.
func (s *Server) SetInvitationRole(ctx context.Context, req api.SetInvitationRoleRequestObject) (api.SetInvitationRoleResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	role := tenancy.Role(req.Body.Role)
	if !role.Valid() {
		return badRequest(notARole(role)), nil
	}
	inv, err := s.Tenancy.SetInvitationRole(ctx, m, req.InvitationId, role)
	if err != nil {
		return failure(err, invitationNotFound)
	}
	return api.SetInvitationRole200JSONResponse(invitationJSON(inv, time.Now())), nil
}

// RevokeInvitation implements POST /api/v1/orgs/{orgSlug}/invitations/{invitationId}/revoke.
func (s *Server) RevokeInvitation(ctx context.Context, req api.RevokeInvitationRequestObject) (api.RevokeInvitationResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	inv, err := s.Tenancy.RevokeInvitation(ctx, m, req.InvitationId)
	if err != nil {
		return failure(err, invitationNotFound)
	}
	return api.RevokeInvitation200JSONResponse(invitationJSON(inv, time.Now())), nil
}

// ListOrganizationAudit implements GET /api/v1/orgs/{orgSlug}/audit.
func (s *Server) ListOrganizationAudit(ctx context.Context, req api.ListOrganizationAuditRequestObject) (api.ListOrganizationAuditResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	before, size, bad := pageParams(req.Params.Cursor, req.Params.Limit)
	if bad != nil {
		return *bad, nil
	}
	p := req.Params
	f := auditFilter(auditParams{From: p.From, To: p.To, Actor: p.Actor, Group: p.Group, Action: p.Action,
		Team: p.TeamId, AppRegistration: p.AppRegistrationId, EntraTenant: p.EntraTenantId})
	// Only here: a Key Vault connection is never a Team's (ADR-0013).
	f.KeyVaultConnection = p.KeyVaultConnectionId
	page, err := s.Tenancy.OrganizationAudit(ctx, m, f, before, size)
	if errors.Is(err, audit.ErrInvalidFilter) {
		return badRequest(err.Error() + "."), nil
	}
	if err != nil {
		return failure(err, orgNotFoundMessage)
	}
	out, err := auditPageJSON(page)
	if err != nil {
		return nil, err
	}
	return api.ListOrganizationAudit200JSONResponse(out), nil
}

// auditParams are the audit log filters a request gives, as the
// Organization audit log and each Activity take them. An Activity leaves
// out the ones it fixes.
type auditParams struct {
	From, To                           *time.Time
	Actor, Group, Action               *string
	Team, AppRegistration, EntraTenant *uuid.UUID
}

// auditFilter is the audit log filter that p asks for. A filter that can't
// be applied, such as a malformed actor, fails with audit.ErrInvalidFilter
// when it's read, after the checks of who may read it, so a member who may
// not gets 403 or 404 rather than 400.
func auditFilter(p auditParams) audit.Filter {
	f := audit.Filter{From: p.From, To: p.To, Team: p.Team, AppRegistration: p.AppRegistration, EntraTenant: p.EntraTenant}
	if p.Actor != nil {
		f.SetActor(*p.Actor)
	}
	if p.Group != nil {
		f.Group = audit.Group(*p.Group)
	}
	if p.Action != nil {
		f.Action = audit.Action(*p.Action)
	}
	return f
}

// ListOrganizationAuditActions implements GET
// /api/v1/orgs/{orgSlug}/audit/actions.
func (s *Server) ListOrganizationAuditActions(_ context.Context, _ api.ListOrganizationAuditActionsRequestObject) (api.ListOrganizationAuditActionsResponseObject, error) {
	groups := audit.Groups(false)
	out := api.AuditActions{Groups: make([]api.AuditActionGroup, len(groups))}
	for i, g := range groups {
		actions := make([]string, len(g.Actions))
		for j, a := range g.Actions {
			actions[j] = string(a)
		}
		out.Groups[i] = api.AuditActionGroup{Group: string(g.Group), Actions: actions}
	}
	return api.ListOrganizationAuditActions200JSONResponse(out), nil
}

// accountName is the signed-in Account's display name.
func accountName(ctx context.Context) string {
	sess, _ := session.FromContext(ctx)
	return sess.Account.DisplayName
}

func myOrganization(m tenancy.Membership) api.MyOrganization {
	return api.MyOrganization{Id: m.OrgID, Slug: m.Slug, Name: m.Name, Role: api.Role(m.Role)}
}

func memberJSON(r dbq.GetMemberRow) api.Member {
	return api.Member{
		Account:      api.AccountSummary{Id: r.ID, DisplayName: r.DisplayName, Email: r.Email, Username: r.Username},
		Role:         api.Role(r.Role),
		JoinedAt:     r.JoinedAt,
		LastSignInAt: r.LastSignInAt,
	}
}

func invitationJSON(r dbq.GetInvitationRow, now time.Time) api.Invitation {
	return api.Invitation{
		Id:          r.ID,
		Email:       r.Email,
		Status:      api.InvitationStatus(tenancy.InvitationStatus(r.Status, r.ExpiresAt, now)),
		Role:        api.Role(r.Role),
		InvitedBy:   api.AccountName{Id: r.InvitedBy, DisplayName: r.InvitedByName},
		CreatedAt:   r.CreatedAt,
		SentAt:      r.SentAt,
		ExpiresAt:   r.ExpiresAt,
		RespondedAt: r.RespondedAt,
	}
}

// pageParams reads an audit page's cursor and size, or returns the 400 to
// send if they're wrong.
func pageParams(cursor *string, limit *int) (int64, int32, *apiError) {
	size := int32(audit.DefaultPageSize)
	if limit != nil {
		if *limit < 1 || *limit > audit.MaxPageSize {
			e := badRequest(fmt.Sprintf("limit must be between 1 and %d.", audit.MaxPageSize))
			return 0, 0, &e
		}
		size = int32(*limit)
	}
	var before int64
	if cursor != nil {
		n, err := strconv.ParseInt(*cursor, 10, 64)
		if err != nil || n < 1 {
			e := badRequest("cursor isn't one Lookout gave out. Use the nextCursor of the previous page, or leave it out.")
			return 0, 0, &e
		}
		before = n
	}
	return before, size, nil
}

func auditPageJSON(p audit.Page) (api.AuditPage, error) {
	out := api.AuditPage{Entries: make([]api.AuditEntry, len(p.Entries))}
	for i, e := range p.Entries {
		entry, err := auditEntryJSON(e)
		if err != nil {
			return api.AuditPage{}, err
		}
		out.Entries[i] = entry
	}
	if p.Next > 0 {
		next := strconv.FormatInt(p.Next, 10)
		out.NextCursor = &next
	}
	out.Objects = make([]api.AuditObject, len(p.Objects))
	for i, o := range p.Objects {
		out.Objects[i] = api.AuditObject{Type: api.AuditObjectType(o.Type), Id: o.ID}
	}
	return out, nil
}

// auditEntryJSON is one audit entry as the API returns it.
func auditEntryJSON(e audit.Row) (api.AuditEntry, error) {
	details := map[string]any{}
	if err := json.Unmarshal(e.Details, &details); err != nil {
		return api.AuditEntry{}, fmt.Errorf("decode audit entry %d: %w", e.ID, err)
	}
	actor := api.AuditActor{Type: api.AuditActorTypeSystem}
	if e.ActorAccountID != nil {
		actor = api.AuditActor{Type: api.AuditActorTypeAccount, Account: &api.AuditActorAccount{Id: *e.ActorAccountID, DisplayName: auditActorName(e)}}
	}
	return api.AuditEntry{
		Id:                strconv.FormatInt(e.ID, 10),
		At:                e.CreatedAt,
		Actor:             actor,
		ActingRole:        api.AuditEntryActingRole(e.ActingRole),
		Action:            e.Action,
		Target:            api.AuditTarget{Type: e.TargetType, Id: e.TargetID},
		OrganizationId:    e.OrganizationID,
		AppRegistrationId: e.AppRegistrationID,
		TeamId:            e.TeamID,
		EntraTenantId:     e.EntraTenantID,
		Details:           details,
	}, nil
}

// auditActorName is the display name of the Account that wrote e, or what
// stands in for it once the Account is gone. The system has none.
func auditActorName(e audit.Row) string {
	switch {
	case e.ActorAccountID == nil:
		return ""
	case e.ActorName == nil:
		return "Unknown Account"
	}
	return *e.ActorName
}
