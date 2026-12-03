package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Membership requests. Every route is open to every member here
// (MembershipRequestRoutes), and package tenancy authorizes each inside its
// transaction: any member not on the Team may ask to join it, its Team
// owners and Organization admins decide, and only the requester cancels.

const membershipRequestNotFound = "This Organization has no Membership request with this ID that you can see. Reload the list of requests."

// CreateMembershipRequest implements POST /api/v1/orgs/{orgSlug}/teams/{teamId}/membership-requests.
func (s *Server) CreateMembershipRequest(ctx context.Context, req api.CreateMembershipRequestRequestObject) (api.CreateMembershipRequestResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	message := ""
	if req.Body != nil && req.Body.Message != nil {
		message = *req.Body.Message
	}
	r, err := s.Tenancy.RequestMembership(ctx, m, req.TeamId, message)
	if err != nil {
		return membershipRequestFailure(err, teamNotFound)
	}
	return api.CreateMembershipRequest201JSONResponse(membershipRequestJSON(r)), nil
}

// ListMembershipRequests implements GET /api/v1/orgs/{orgSlug}/membership-requests.
func (s *Server) ListMembershipRequests(ctx context.Context, req api.ListMembershipRequestsRequestObject) (api.ListMembershipRequestsResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	o := tenancy.MembershipRequestListOptions{Pending: true, Limit: tenancy.DefaultRequestLimit, TeamID: req.Params.TeamId}
	if st := req.Params.Status; st != nil {
		if !st.Valid() {
			return badRequest("status must be pending or decided."), nil
		}
		o.Pending = *st == api.ListMembershipRequestsParamsStatusPending
	}
	if req.Params.Limit != nil {
		o.Limit = *req.Params.Limit
	}
	if o.Limit < 1 || o.Limit > tenancy.MaxRequestLimit {
		return badRequest(fmt.Sprintf("limit must be between 1 and %d.", tenancy.MaxRequestLimit)), nil
	}
	rows, err := s.Tenancy.ListMembershipRequests(ctx, m, o)
	if err != nil {
		return failure(err, orgNotFoundMessage)
	}
	out := api.MembershipRequestList{MembershipRequests: make([]api.MembershipRequest, len(rows))}
	for i, r := range rows {
		out.MembershipRequests[i] = membershipRequestJSON(r)
	}
	return api.ListMembershipRequests200JSONResponse(out), nil
}

// ApproveMembershipRequest implements POST /api/v1/orgs/{orgSlug}/membership-requests/{membershipRequestId}/approve.
func (s *Server) ApproveMembershipRequest(ctx context.Context, req api.ApproveMembershipRequestRequestObject) (api.ApproveMembershipRequestResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	r, err := s.Tenancy.ApproveMembershipRequest(ctx, m, req.MembershipRequestId, decisionReason(req.Body))
	if err != nil {
		return membershipRequestFailure(err, membershipRequestNotFound)
	}
	return api.ApproveMembershipRequest200JSONResponse(membershipRequestJSON(r)), nil
}

// DenyMembershipRequest implements POST /api/v1/orgs/{orgSlug}/membership-requests/{membershipRequestId}/deny.
func (s *Server) DenyMembershipRequest(ctx context.Context, req api.DenyMembershipRequestRequestObject) (api.DenyMembershipRequestResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	r, err := s.Tenancy.DenyMembershipRequest(ctx, m, req.MembershipRequestId, decisionReason(req.Body))
	if err != nil {
		return membershipRequestFailure(err, membershipRequestNotFound)
	}
	return api.DenyMembershipRequest200JSONResponse(membershipRequestJSON(r)), nil
}

// CancelMembershipRequest implements POST /api/v1/orgs/{orgSlug}/membership-requests/{membershipRequestId}/cancel.
func (s *Server) CancelMembershipRequest(ctx context.Context, req api.CancelMembershipRequestRequestObject) (api.CancelMembershipRequestResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	r, err := s.Tenancy.CancelMembershipRequest(ctx, m, req.MembershipRequestId)
	if err != nil {
		return membershipRequestFailure(err, membershipRequestNotFound)
	}
	return api.CancelMembershipRequest200JSONResponse(membershipRequestJSON(r)), nil
}

func decisionReason(body *api.DecideMembershipRequestRequest) string {
	if body == nil || body.Reason == nil {
		return ""
	}
	return *body.Reason
}

// membershipRequestFailure turns an error from a Membership request change
// into its error response. notFound explains a tenancy.ErrNotFound.
func membershipRequestFailure(err error, notFound string) (apiError, error) {
	if limited, ok := errors.AsType[*tenancy.RequestRateLimitedError](err); ok {
		return requestsRateLimited(limited, "membership_requests_rate_limited"), nil
	}
	switch {
	case errors.Is(err, tenancy.ErrInvalidRequestMessage):
		return badRequest(fmt.Sprintf("The message can't be saved: %v. Use up to %d characters, or leave it out.", err, tenancy.MaxRequestTextLength)), nil
	case errors.Is(err, tenancy.ErrInvalidRequestReason):
		return badRequest(fmt.Sprintf("The reason can't be saved: %v. Use up to %d characters, or leave it out.", err, tenancy.MaxRequestTextLength)), nil
	}
	for _, k := range []struct {
		err     error
		status  int
		code    string
		message string
	}{
		{tenancy.ErrAlreadyTeamMember, http.StatusConflict, "already_team_member", "You're already on this Team, so there's nothing to ask for. Reload the Team to see your role."},
		{tenancy.ErrMembershipRequestPending, http.StatusConflict, "membership_request_pending", "You've already asked to join this Team. Wait for one of its Team owners to decide, or cancel your request and ask again."},
		{tenancy.ErrMembershipRequestDecided, http.StatusConflict, "request_decided", "This Membership request was already approved, denied or cancelled. Reload the list of requests."},
		{tenancy.ErrAdminCanJoinDirectly, http.StatusConflict, "admin_can_join_directly", "Organization admins can add themselves to a Team directly. Add yourself on the Team's page instead of asking."},
		{tenancy.ErrOwnMembershipRequest, http.StatusForbidden, "own_request", "You can't approve or deny your own request to join a Team. One of its Team owners, or another Organization admin, decides it; or cancel it."},
		{tenancy.ErrNotRequester, http.StatusForbidden, "not_requester", "Only the person who asked to join can cancel this request. A Team owner or Organization admin can deny it instead."},
		{tenancy.ErrMembershipRequestNotFound, http.StatusNotFound, "membership_request_not_found", membershipRequestNotFound},
	} {
		if errors.Is(err, k.err) {
			return apiError{status: k.status, code: k.code, message: k.message}, nil
		}
	}
	return failure(err, notFound)
}

// requestsRateLimited is the 429 for an Account past the budget that claim
// requests and Membership requests share.
func requestsRateLimited(limited *tenancy.RequestRateLimitedError, code string) apiError {
	wait := max(int(limited.RetryAfter.Seconds()), 1)
	return apiError{status: http.StatusTooManyRequests, code: code, retryAfter: wait, message: fmt.Sprintf(
		"You've submitted %d requests, claim requests and Membership requests together, in this Organization in the last hour, and each sends email. Try again in %d minutes, or ask an Organization admin or Team owner directly.",
		tenancy.RequestsPerWindow, (wait+59)/60)}
}

func membershipRequestJSON(r tenancy.MembershipRequest) api.MembershipRequest {
	out := api.MembershipRequest{
		Id:        r.ID,
		Team:      api.ClaimRequestTeam{Id: r.TeamID, Name: r.TeamName},
		Message:   r.Message,
		Status:    api.ClaimRequestStatus(r.Status),
		CreatedAt: r.CreatedAt,
		DecidedAt: r.DecidedAt,
		Reason:    r.Reason,
		Automatic: r.Automatic,
		CanDecide: r.CanDecide,
		CanCancel: r.CanCancel,
	}
	if r.RequestedBy != nil && r.RequestedByName != nil {
		out.RequestedBy = &api.ClaimRequestAccount{Id: *r.RequestedBy, DisplayName: *r.RequestedByName}
	}
	if r.DecidedBy != nil && r.DecidedByName != nil {
		out.DecidedBy = &api.ClaimRequestAccount{Id: *r.DecidedBy, DisplayName: *r.DecidedByName}
	}
	return out
}

func (e apiError) VisitCreateMembershipRequestResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
func (e apiError) VisitListMembershipRequestsResponse(w http.ResponseWriter) error { return e.visit(w) }
func (e apiError) VisitApproveMembershipRequestResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
func (e apiError) VisitDenyMembershipRequestResponse(w http.ResponseWriter) error { return e.visit(w) }
func (e apiError) VisitCancelMembershipRequestResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
