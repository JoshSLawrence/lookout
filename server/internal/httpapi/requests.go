package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// The Requests view's list and counts (lists-at-scale.md §6.4). Every
// member may ask (OrgMemberRoutes): package tenancy scopes both to what the
// Account may see, as the lists by kind are scoped.

// ListRequests implements GET /api/v1/orgs/{orgSlug}/requests.
func (s *Server) ListRequests(ctx context.Context, req api.ListRequestsRequestObject) (api.ListRequestsResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	p := req.Params
	f := requestTabFilter(p.Tab, p.Kind, p.TeamId, p.Q)
	f.Limit = tenancy.DefaultRequestLimit
	if p.Limit != nil {
		f.Limit = *p.Limit
	}
	if p.Cursor != nil {
		f.After = *p.Cursor
	}
	if p.CountOnly != nil {
		f.CountOnly = *p.CountOnly
	}
	list, err := s.Tenancy.ListRequests(ctx, m, f)
	if errors.Is(err, tenancy.ErrInvalidRequestFilter) {
		return badRequest(err.Error() + "."), nil
	}
	if err != nil {
		return failure(err, orgNotFoundMessage)
	}
	out := api.RequestList{Requests: make([]api.RequestListItem, len(list.Requests)), Total: list.Total, CloseMatches: list.CloseMatches}
	if list.Next != "" {
		out.NextCursor = &list.Next
	}
	for i, r := range list.Requests {
		out.Requests[i] = requestListItemJSON(m, r)
	}
	return api.ListRequests200JSONResponse(out), nil
}

// CountRequests implements GET /api/v1/orgs/{orgSlug}/requests/counts.
func (s *Server) CountRequests(ctx context.Context, req api.CountRequestsRequestObject) (api.CountRequestsResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	p := req.Params
	counts, err := s.Tenancy.CountRequests(ctx, m, requestFilter(p.Kind, p.TeamId, p.Q))
	if errors.Is(err, tenancy.ErrInvalidRequestFilter) {
		return badRequest(err.Error() + "."), nil
	}
	if err != nil {
		return failure(err, orgNotFoundMessage)
	}
	return api.CountRequests200JSONResponse(api.RequestCounts{
		ToDecide: counts.ToDecide, Yours: counts.Yours, Teams: counts.Teams, Decided: counts.Decided,
	}), nil
}

// requestTabFilter is a tab of the list, To decide when tab is nil, with its
// kind, Team and search: what the list and a bulk action's selection of it
// (requestQuery) share, so a selection's rows are the tab's.
func requestTabFilter(tab *api.RequestTab, kind *api.RequestKindFilter, team *api.RequestTeamFilter, q *api.RequestSearch) tenancy.RequestFilter {
	f := requestFilter(kind, team, q)
	f.Tab = tenancy.TabDecide
	if tab != nil {
		f.Tab = tenancy.RequestTab(*tab)
	}
	return f
}

// requestFilter is the kind, Team and search the list and the counts share.
func requestFilter(kind *api.RequestKindFilter, team *api.RequestTeamFilter, q *api.RequestSearch) tenancy.RequestFilter {
	var f tenancy.RequestFilter
	if kind != nil {
		f.Kind = tenancy.RequestKind(*kind)
	}
	f.TeamID = team
	if q != nil {
		f.Query = *q
	}
	return f
}

// requestListItemJSON is a request as the lists by kind answer it.
func requestListItemJSON(m tenancy.Membership, r tenancy.ListedRequest) api.RequestListItem {
	if r.Claim != nil {
		c := claimRequestJSON(m, *r.Claim)
		return api.RequestListItem{Kind: api.Claim, ClaimRequest: &c}
	}
	if r.Transfer != nil {
		t := transferRequestJSON(*r.Transfer)
		return api.RequestListItem{Kind: api.Transfer, TransferRequest: &t}
	}
	mr := membershipRequestJSON(*r.Membership)
	return api.RequestListItem{Kind: api.Membership, MembershipRequest: &mr}
}

func (e apiError) VisitListRequestsResponse(w http.ResponseWriter) error  { return e.visit(w) }
func (e apiError) VisitCountRequestsResponse(w http.ResponseWriter) error { return e.visit(w) }
