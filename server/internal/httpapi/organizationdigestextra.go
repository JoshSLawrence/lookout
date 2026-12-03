package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/digest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/extraaddress"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// The Organization digest's extra addresses and their schedule. authorize
// lets only Organization admins reach these routes (none is in
// OrgMemberRoutes), and packages extraaddress and digest check the role
// again, under the Organization's lock for a change.

// GetOrganizationDigestExtra implements GET
// /api/v1/orgs/{orgSlug}/organization-digest/extra.
func (s *Server) GetOrganizationDigestExtra(ctx context.Context, _ api.GetOrganizationDigestExtraRequestObject) (api.GetOrganizationDigestExtraResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	sched, err := s.Digests.ExtraSchedule(ctx, m)
	if err != nil {
		return digestFailure(err, orgNotFoundMessage)
	}
	x, err := s.ExtraAddresses.OrganizationDigest(ctx, m)
	if err != nil {
		return organizationExtraFailure(err, m)
	}
	out := api.GetOrganizationDigestExtra200JSONResponse{
		Schedule:       extraScheduleJSON(sched),
		Addresses:      make([]api.OrganizationDigestExtraAddress, len(x.Addresses)),
		Limit:          extraaddress.MaxPerOrganizationDigest,
		AllowedDomains: allowedDomainsJSON(x.Allowed),
	}
	for i, a := range x.Addresses {
		out.Addresses[i] = organizationExtraAddressJSON(a)
	}
	return out, nil
}

// SetOrganizationDigestExtraSchedule implements PUT
// /api/v1/orgs/{orgSlug}/organization-digest/extra/schedule.
func (s *Server) SetOrganizationDigestExtraSchedule(ctx context.Context, req api.SetOrganizationDigestExtraScheduleRequestObject) (api.SetOrganizationDigestExtraScheduleResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	st, err := digestSettings(req.Body.Cadence, req.Body.Time, req.Body.Weekday, req.Body.MonthDay)
	if err != nil {
		return digestFailure(err, orgNotFoundMessage)
	}
	sched, err := s.Digests.SetExtraSchedule(ctx, m, st)
	if err != nil {
		return digestFailure(err, orgNotFoundMessage)
	}
	return api.SetOrganizationDigestExtraSchedule200JSONResponse(extraScheduleJSON(sched)), nil
}

// AddOrganizationDigestExtraAddress implements POST
// /api/v1/orgs/{orgSlug}/organization-digest/extra/addresses.
func (s *Server) AddOrganizationDigestExtraAddress(ctx context.Context, req api.AddOrganizationDigestExtraAddressRequestObject) (api.AddOrganizationDigestExtraAddressResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	added, err := s.ExtraAddresses.AddToOrganizationDigest(ctx, m, req.Body.Address, extraaddress.Version(req.Body.Version))
	if err != nil {
		return organizationExtraFailure(err, m)
	}
	return api.AddOrganizationDigestExtraAddress201JSONResponse{
		ExtraAddress: organizationExtraAddressJSON(added.Address), NoticeSent: added.NoticeSent,
	}, nil
}

// SetOrganizationDigestExtraAddress implements PATCH
// /api/v1/orgs/{orgSlug}/organization-digest/extra/addresses/{addressId}.
func (s *Server) SetOrganizationDigestExtraAddress(ctx context.Context, req api.SetOrganizationDigestExtraAddressRequestObject) (api.SetOrganizationDigestExtraAddressResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	a, err := s.ExtraAddresses.ChangeOrganizationDigestVersion(ctx, m, req.AddressId, extraaddress.Version(req.Body.Version))
	if err != nil {
		return organizationExtraFailure(err, m)
	}
	return api.SetOrganizationDigestExtraAddress200JSONResponse(organizationExtraAddressJSON(a)), nil
}

// RemoveOrganizationDigestExtraAddress implements DELETE
// /api/v1/orgs/{orgSlug}/organization-digest/extra/addresses/{addressId}.
func (s *Server) RemoveOrganizationDigestExtraAddress(ctx context.Context, req api.RemoveOrganizationDigestExtraAddressRequestObject) (api.RemoveOrganizationDigestExtraAddressResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.ExtraAddresses.RemoveFromOrganizationDigest(ctx, m, req.AddressId); err != nil {
		return organizationExtraFailure(err, m)
	}
	return api.RemoveOrganizationDigestExtraAddress204Response{}, nil
}

func extraScheduleJSON(s digest.ExtraSchedule) api.OrganizationDigestExtraSchedule {
	return api.OrganizationDigestExtraSchedule{
		Cadence: api.DigestCadence(s.Cadence), Time: timeOfDay(s.Minute), Weekday: weekdayJSON(s.Weekday), MonthDay: s.MonthDay,
		TimeZone: s.TimeZone, NextDigestAt: s.NextAt,
	}
}

func organizationExtraAddressJSON(a extraaddress.OrganizationDigestAddress) api.OrganizationDigestExtraAddress {
	out := api.OrganizationDigestExtraAddress{
		Id: a.ID, Address: a.Address, Version: api.OrganizationDigestExtraVersion(a.Version), AddedAt: a.AddedAt,
	}
	if d := a.LastDelivery; d != nil {
		out.LastDelivery = &api.ExtraAddressDelivery{Status: api.ExtraAddressDeliveryStatus(d.Status), At: d.At}
	}
	if a.Blocked != extraaddress.BlockedNone {
		b := api.OrganizationDigestExtraAddressBlocked(a.Blocked)
		out.Blocked = &b
	}
	return out
}

// organizationExtraFailure is extraAddressFailure for the Organization
// digest's extra addresses, which name the Organization digest rather than
// a Team.
func organizationExtraFailure(err error, m tenancy.Membership) (apiError, error) {
	if e, ok := errors.AsType[*extraaddress.AlreadyListedError](err); ok {
		return apiError{status: http.StatusConflict, code: "already_listed",
			message: e.Address + " already gets the Organization digest as an extra address. Change its version in its row instead."}, nil
	}
	if e, ok := errors.AsType[*extraaddress.OrganizationMemberError](err); ok {
		return apiError{status: http.StatusConflict, code: "is_organization_member",
			message: e.Address + " is an Organization member. They can turn on the Organization digest for themselves, on their Notifications page."}, nil
	}
	switch {
	case errors.Is(err, extraaddress.ErrInvalidVersion):
		return badRequest("Choose the member version, what an Organization member's digest says, or the admin version, which adds connection problems."), nil
	case errors.Is(err, extraaddress.ErrLimitReached):
		return apiError{status: http.StatusConflict, code: "limit_reached", message: fmt.Sprintf(
			"The Organization digest can have %d extra addresses. Remove one first, or use a distribution list.", extraaddress.MaxPerOrganizationDigest)}, nil
	case errors.Is(err, extraaddress.ErrNotFound):
		return apiError{status: http.StatusNotFound, code: "extra_address_not_found",
			message: "The Organization digest has no such extra address: someone may have removed it. Reload the page."}, nil
	}
	return extraAddressFailure(err, m, orgNotFoundMessage)
}

func (e apiError) VisitGetOrganizationDigestExtraResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
func (e apiError) VisitSetOrganizationDigestExtraScheduleResponse(w http.ResponseWriter) error {
	return e.visit(w)
}

func (e apiError) VisitAddOrganizationDigestExtraAddressResponse(w http.ResponseWriter) error {
	return e.visit(w)
}

func (e apiError) VisitSetOrganizationDigestExtraAddressResponse(w http.ResponseWriter) error {
	return e.visit(w)
}

func (e apiError) VisitRemoveOrganizationDigestExtraAddressResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
