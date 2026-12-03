package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/extraaddress"
	"github.com/JoshSLawrence/lookout-v3/server/internal/optout"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Organization admin email (GLOSSARY.md): each Organization admin's
// Opt-outs of it, and its extra addresses. authorize lets only
// Organization admins reach these routes (none is in OrgMemberRoutes), and
// packages optout and extraaddress check the role again, under the
// Organization's lock for a change.

// GetOrganizationAdminEmail implements GET
// /api/v1/orgs/{orgSlug}/organization-admin-email.
func (s *Server) GetOrganizationAdminEmail(ctx context.Context, _ api.GetOrganizationAdminEmailRequestObject) (api.GetOrganizationAdminEmailResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	x, err := s.ExtraAddresses.OrganizationAdminEmail(ctx, m)
	if err != nil {
		return organizationAdminExtraFailure(err, m)
	}
	r, err := s.OptOuts.AdminReceiving(ctx, m)
	if err != nil {
		return failure(err, orgNotFoundMessage)
	}
	out := api.GetOrganizationAdminEmail200JSONResponse{
		Admins: r.Admins,
		Receiving: api.OrganizationAdminEmailCounts{
			Routine: r.Receiving.Routine, Attention: r.Receiving.Attention, ClaimRequests: r.Receiving.ClaimRequests,
		},
		ExtraAddresses:    make([]api.OrganizationAdminExtraAddress, len(x.Addresses)),
		ExtraAddressLimit: extraaddress.MaxPerOrganizationAdmins,
		AllowedDomains:    allowedDomainsJSON(x.Allowed),
	}
	for i, a := range x.Addresses {
		out.ExtraAddresses[i] = organizationAdminExtraAddressJSON(a)
	}
	return out, nil
}

// ListOrganizationAdminEmailChoices implements GET
// /api/v1/orgs/{orgSlug}/organization-admin-email/choices.
func (s *Server) ListOrganizationAdminEmailChoices(ctx context.Context, req api.ListOrganizationAdminEmailChoicesRequestObject) (api.ListOrganizationAdminEmailChoicesResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	f := optout.AdminChoiceFilter{Limit: optout.DefaultAdminChoiceLimit}
	if req.Params.Limit != nil {
		f.Limit = *req.Params.Limit
	}
	if req.Params.Cursor != nil {
		f.After = *req.Params.Cursor
	}
	list, err := s.OptOuts.AdminChoices(ctx, m, f)
	if errors.Is(err, optout.ErrInvalidAdminChoiceLimit) {
		return badRequest(err.Error() + "."), nil
	}
	if err != nil {
		return failure(err, orgNotFoundMessage)
	}
	out := api.OrganizationAdminEmailChoiceList{Choices: make([]api.OrganizationAdminEmailChoice, len(list.Choices)), Total: list.Total}
	if list.Next != "" {
		out.NextCursor = &list.Next
	}
	for i, c := range list.Choices {
		out.Choices[i] = api.OrganizationAdminEmailChoice{
			Account:  api.AccountName{Id: c.AccountID, DisplayName: c.DisplayName},
			Receives: adminReceivesJSON(c.Receives),
		}
	}
	return api.ListOrganizationAdminEmailChoices200JSONResponse(out), nil
}

// GetMyOrganizationAdminEmail implements GET
// /api/v1/orgs/{orgSlug}/organization-admin-email/me.
func (s *Server) GetMyOrganizationAdminEmail(ctx context.Context, _ api.GetMyOrganizationAdminEmailRequestObject) (api.GetMyOrganizationAdminEmailResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	r, err := s.OptOuts.AdminMine(ctx, m)
	if err != nil {
		return failure(err, orgNotFoundMessage)
	}
	return api.GetMyOrganizationAdminEmail200JSONResponse{Receives: adminReceivesJSON(r)}, nil
}

// SetMyOrganizationAdminEmail implements PUT
// /api/v1/orgs/{orgSlug}/organization-admin-email/me.
func (s *Server) SetMyOrganizationAdminEmail(ctx context.Context, req api.SetMyOrganizationAdminEmailRequestObject) (api.SetMyOrganizationAdminEmailResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	r, err := s.OptOuts.SetAdminMine(ctx, m, adminReceivesFromJSON(*req.Body))
	if err != nil {
		return failure(err, orgNotFoundMessage)
	}
	return api.SetMyOrganizationAdminEmail200JSONResponse{Receives: adminReceivesJSON(r)}, nil
}

// AddOrganizationAdminExtraAddress implements POST
// /api/v1/orgs/{orgSlug}/organization-admin-email/addresses.
func (s *Server) AddOrganizationAdminExtraAddress(ctx context.Context, req api.AddOrganizationAdminExtraAddressRequestObject) (api.AddOrganizationAdminExtraAddressResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	// A new extra address gets only Needs attention unless told otherwise.
	receives := optout.AdminReceives{Attention: true}
	if r := req.Body.Receives; r != nil {
		receives = adminReceivesFromJSON(*r)
	}
	added, err := s.ExtraAddresses.AddToOrganizationAdminEmail(ctx, m, req.Body.Address, receives)
	if err != nil {
		return organizationAdminExtraFailure(err, m)
	}
	return api.AddOrganizationAdminExtraAddress201JSONResponse{
		ExtraAddress: organizationAdminExtraAddressJSON(added.Address), NoticeSent: added.NoticeSent,
	}, nil
}

// SetOrganizationAdminExtraAddress implements PATCH
// /api/v1/orgs/{orgSlug}/organization-admin-email/addresses/{addressId}.
func (s *Server) SetOrganizationAdminExtraAddress(ctx context.Context, req api.SetOrganizationAdminExtraAddressRequestObject) (api.SetOrganizationAdminExtraAddressResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	a, err := s.ExtraAddresses.ChangeOrganizationAdminAddress(ctx, m, req.AddressId, adminReceivesFromJSON(*req.Body))
	if err != nil {
		return organizationAdminExtraFailure(err, m)
	}
	return api.SetOrganizationAdminExtraAddress200JSONResponse(organizationAdminExtraAddressJSON(a)), nil
}

// RemoveOrganizationAdminExtraAddress implements DELETE
// /api/v1/orgs/{orgSlug}/organization-admin-email/addresses/{addressId}.
func (s *Server) RemoveOrganizationAdminExtraAddress(ctx context.Context, req api.RemoveOrganizationAdminExtraAddressRequestObject) (api.RemoveOrganizationAdminExtraAddressResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.ExtraAddresses.RemoveFromOrganizationAdminEmail(ctx, m, req.AddressId); err != nil {
		return organizationAdminExtraFailure(err, m)
	}
	return api.RemoveOrganizationAdminExtraAddress204Response{}, nil
}

func adminReceivesFromJSON(r api.OrganizationAdminEmailReceives) optout.AdminReceives {
	return optout.AdminReceives{Routine: r.Routine, Attention: r.Attention, ClaimRequests: r.ClaimRequests}
}

func adminReceivesJSON(r optout.AdminReceives) api.OrganizationAdminEmailReceives {
	return api.OrganizationAdminEmailReceives{Routine: r.Routine, Attention: r.Attention, ClaimRequests: r.ClaimRequests}
}

func organizationAdminExtraAddressJSON(a extraaddress.OrganizationAdminAddress) api.OrganizationAdminExtraAddress {
	out := api.OrganizationAdminExtraAddress{
		Id: a.ID, Address: a.Address, AddedAt: a.AddedAt, Receives: adminReceivesJSON(a.Receives),
	}
	if d := a.LastDelivery; d != nil {
		out.LastDelivery = &api.ExtraAddressDelivery{Status: api.ExtraAddressDeliveryStatus(d.Status), At: d.At}
	}
	if a.Blocked != extraaddress.BlockedNone {
		b := api.OrganizationAdminExtraAddressBlocked(a.Blocked)
		out.Blocked = &b
	}
	return out
}

// organizationAdminExtraFailure is extraAddressFailure for Organization
// admin email's extra addresses, which name Organization admin email
// rather than a Team.
func organizationAdminExtraFailure(err error, m tenancy.Membership) (apiError, error) {
	if e, ok := errors.AsType[*extraaddress.AlreadyListedError](err); ok {
		return apiError{status: http.StatusConflict, code: "already_listed",
			message: e.Address + " already gets Organization admin email as an extra address. Change what it gets in its row instead."}, nil
	}
	if e, ok := errors.AsType[*extraaddress.OrganizationMemberError](err); ok {
		return apiError{status: http.StatusConflict, code: "is_organization_member",
			message: e.Address + " is an Organization member. Make them an Organization admin instead, so they choose what they get for themselves."}, nil
	}
	switch {
	case errors.Is(err, extraaddress.ErrLimitReached):
		return apiError{status: http.StatusConflict, code: "limit_reached", message: fmt.Sprintf(
			"Organization admin email can have %d extra addresses. Remove one first, or use a distribution list.", extraaddress.MaxPerOrganizationAdmins)}, nil
	case errors.Is(err, extraaddress.ErrNotFound):
		return apiError{status: http.StatusNotFound, code: "extra_address_not_found",
			message: "Organization admin email has no such extra address: someone may have removed it. Reload the page."}, nil
	}
	return extraAddressFailure(err, m, orgNotFoundMessage)
}

func (e apiError) VisitGetOrganizationAdminEmailResponse(w http.ResponseWriter) error {
	return e.visit(w)
}

func (e apiError) VisitListOrganizationAdminEmailChoicesResponse(w http.ResponseWriter) error {
	return e.visit(w)
}

func (e apiError) VisitGetMyOrganizationAdminEmailResponse(w http.ResponseWriter) error {
	return e.visit(w)
}

func (e apiError) VisitSetMyOrganizationAdminEmailResponse(w http.ResponseWriter) error {
	return e.visit(w)
}

func (e apiError) VisitAddOrganizationAdminExtraAddressResponse(w http.ResponseWriter) error {
	return e.visit(w)
}

func (e apiError) VisitSetOrganizationAdminExtraAddressResponse(w http.ResponseWriter) error {
	return e.visit(w)
}

func (e apiError) VisitRemoveOrganizationAdminExtraAddressResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
