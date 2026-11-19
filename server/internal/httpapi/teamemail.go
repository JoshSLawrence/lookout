package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/extraaddress"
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

		// Only Team owners and Organization admins see extra addresses,
		// as package extraaddress checks again.
		x, err := s.ExtraAddresses.List(ctx, m, req.TeamId)
		switch {
		case errors.Is(err, tenancy.ErrForbidden):
			// Their role changed since: they get what a Team member does.
			out.CanManage, out.Choices = false, nil
			return out, nil
		case err != nil:
			return optOutFailure(err, teamNotFound)
		}
		addresses := make([]api.TeamExtraAddress, len(x.Addresses))
		for i, a := range x.Addresses {
			addresses[i] = extraAddressJSON(a)
		}
		limit := extraaddress.MaxPerTeam
		allowed := allowedDomainsJSON(x.Allowed)
		out.ExtraAddresses, out.ExtraAddressLimit, out.AllowedDomains = &addresses, &limit, &allowed
	}
	return out, nil
}

// AddTeamExtraAddress implements POST
// /api/v1/orgs/{orgSlug}/teams/{teamId}/email/addresses.
func (s *Server) AddTeamExtraAddress(ctx context.Context, req api.AddTeamExtraAddressRequestObject) (api.AddTeamExtraAddressResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	// A new extra address gets only the Team digest unless told otherwise.
	receives := optout.Receives{Digest: true}
	if r := req.Body.Receives; r != nil {
		receives = optout.Receives{Digest: r.Digest, Routine: r.Routine, Attention: r.Attention}
	}
	added, err := s.ExtraAddresses.Add(ctx, m, req.TeamId, req.Body.Address, receives)
	if err != nil {
		return extraAddressFailure(err, m, teamNotFound)
	}
	return api.AddTeamExtraAddress201JSONResponse{ExtraAddress: extraAddressJSON(added.Address), NoticeSent: added.NoticeSent}, nil
}

// SetTeamExtraAddress implements PATCH
// /api/v1/orgs/{orgSlug}/teams/{teamId}/email/addresses/{addressId}.
func (s *Server) SetTeamExtraAddress(ctx context.Context, req api.SetTeamExtraAddressRequestObject) (api.SetTeamExtraAddressResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	receives := optout.Receives{Digest: req.Body.Digest, Routine: req.Body.Routine, Attention: req.Body.Attention}
	a, err := s.ExtraAddresses.Change(ctx, m, req.TeamId, req.AddressId, receives)
	if err != nil {
		return extraAddressFailure(err, m, teamNotFound)
	}
	return api.SetTeamExtraAddress200JSONResponse(extraAddressJSON(a)), nil
}

// RemoveTeamExtraAddress implements DELETE
// /api/v1/orgs/{orgSlug}/teams/{teamId}/email/addresses/{addressId}.
func (s *Server) RemoveTeamExtraAddress(ctx context.Context, req api.RemoveTeamExtraAddressRequestObject) (api.RemoveTeamExtraAddressResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.ExtraAddresses.Remove(ctx, m, req.TeamId, req.AddressId); err != nil {
		return extraAddressFailure(err, m, teamNotFound)
	}
	return api.RemoveTeamExtraAddress204Response{}, nil
}

func extraAddressJSON(a extraaddress.Address) api.TeamExtraAddress {
	out := api.TeamExtraAddress{Id: a.ID, Address: a.Address, Receives: receivesJSON(a.Receives), AddedAt: a.AddedAt}
	if d := a.LastDelivery; d != nil {
		out.LastDelivery = &api.ExtraAddressDelivery{Status: api.ExtraAddressDeliveryStatus(d.Status), At: d.At}
	}
	if a.Blocked != extraaddress.BlockedNone {
		b := api.TeamExtraAddressBlocked(a.Blocked)
		out.Blocked = &b
	}
	return out
}

// extraAddressFailure is failure, knowing package extraaddress's errors
// too, in m's Organization.
func extraAddressFailure(err error, m tenancy.Membership, notFound string) (apiError, error) {
	if e, ok := errors.AsType[*extraaddress.AlreadyListedError](err); ok {
		return apiError{status: http.StatusConflict, code: "already_listed",
			message: e.Address + " is already one of this Team's extra addresses. Change what it gets in its row instead."}, nil
	}
	if e, ok := errors.AsType[*extraaddress.OrganizationMemberError](err); ok {
		return apiError{status: http.StatusConflict, code: "is_organization_member",
			message: e.Address + " is an Organization member. Add them to the Team, or they can set up their own Subscription."}, nil
	}
	if e, ok := errors.AsType[*extraaddress.DomainNotAllowedError](err); ok {
		return apiError{status: http.StatusBadRequest, code: "domain_not_allowed", message: fmt.Sprintf(
			"%s isn't an allowed domain for %s. Ask an Organization admin to add it under Administration › Email.", e.Domain, m.Name)}, nil
	}
	if e, ok := errors.AsType[*extraaddress.RateLimitedError](err); ok {
		wait := max(int(e.RetryAfter.Seconds()), 1)
		return apiError{status: http.StatusTooManyRequests, code: "rate_limited", retryAfter: wait, message: fmt.Sprintf(
			"You've added %d extra addresses in the last hour. Try again in %d minutes.", extraaddress.AdditionsPerWindow, (wait+59)/60)}, nil
	}
	switch {
	case errors.Is(err, extraaddress.ErrNonASCIIDomain):
		return apiError{status: http.StatusBadRequest, code: "invalid_address",
			message: "The address's domain isn't in ASCII. Use the domain's ASCII form, such as xn--bcher-kva.example for bücher.example: Lookout takes only plain letters, digits, hyphens and dots after the @."}, nil
	case errors.Is(err, extraaddress.ErrUnprintableAddress):
		return apiError{status: http.StatusBadRequest, code: "invalid_address",
			message: "Use only plain letters, digits and punctuation: the address has a character such as a full-width @, a zero-width space, " +
				"a right-to-left mark or an accented letter, which can make it look like another address. Retype it, or copy it from the mailbox's settings."}, nil
	case errors.Is(err, extraaddress.ErrInvalidAddress):
		return apiError{status: http.StatusBadRequest, code: "invalid_address",
			message: fmt.Sprintf("That isn't one email address of at most %d characters, such as it-team@contoso.example.", extraaddress.MaxAddressLength)}, nil
	case errors.Is(err, extraaddress.ErrLimitReached):
		return apiError{status: http.StatusConflict, code: "limit_reached", message: fmt.Sprintf(
			"A Team can have %d extra addresses. Remove one first, or use a distribution list.", extraaddress.MaxPerTeam)}, nil
	case errors.Is(err, extraaddress.ErrNoAllowedDomains):
		return apiError{status: http.StatusConflict, code: "no_allowed_domains", message: fmt.Sprintf(
			"%s has no allowed domains yet. Ask an Organization admin to set them under Administration › Email.", m.Name)}, nil
	case errors.Is(err, extraaddress.ErrNotFound):
		return apiError{status: http.StatusNotFound, code: "extra_address_not_found",
			message: "This Team has no such extra address: someone may have removed it. Reload the page."}, nil
	}
	return failure(err, teamNotFound)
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

func (e apiError) VisitListMyTeamEmailResponse(w http.ResponseWriter) error        { return e.visit(w) }
func (e apiError) VisitSetMyTeamEmailResponse(w http.ResponseWriter) error         { return e.visit(w) }
func (e apiError) VisitGetTeamEmailResponse(w http.ResponseWriter) error           { return e.visit(w) }
func (e apiError) VisitAddTeamExtraAddressResponse(w http.ResponseWriter) error    { return e.visit(w) }
func (e apiError) VisitSetTeamExtraAddressResponse(w http.ResponseWriter) error    { return e.visit(w) }
func (e apiError) VisitRemoveTeamExtraAddressResponse(w http.ResponseWriter) error { return e.visit(w) }
