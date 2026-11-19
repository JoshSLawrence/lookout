package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/extraaddress"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// The Organization's settings for its extra addresses: its Allowed domains
// and its Notification contact, for Organization admins only. Package
// extraaddress authorizes each read and change.

// GetExtraAddressSettings implements GET
// /api/v1/orgs/{orgSlug}/extra-address-settings.
func (s *Server) GetExtraAddressSettings(ctx context.Context, _ api.GetExtraAddressSettingsRequestObject) (api.GetExtraAddressSettingsResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	v, err := s.ExtraAddresses.Settings(ctx, m)
	if err != nil {
		return extraAddressSettingsFailure(err, m)
	}
	out := api.GetExtraAddressSettings200JSONResponse{
		Version:     v.Version,
		AnyDomain:   v.Allowed.Any,
		Domains:     v.Allowed.Domains,
		Suggestions: make([]api.ExtraAddressDomainSuggestion, len(v.Suggestions)),
	}
	if v.NotificationContact != "" {
		out.NotificationContact = &v.NotificationContact
	}
	if v.SenderDomain != "" {
		out.SenderDomain = &v.SenderDomain
	}
	for i, sg := range v.Suggestions {
		out.Suggestions[i] = api.ExtraAddressDomainSuggestion{Domain: sg.Domain, Members: sg.Members}
	}
	return out, nil
}

// SetExtraAddressSettings implements PUT
// /api/v1/orgs/{orgSlug}/extra-address-settings.
func (s *Server) SetExtraAddressSettings(ctx context.Context, req api.SetExtraAddressSettingsRequestObject) (api.SetExtraAddressSettingsResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	b := req.Body
	set := extraaddress.Settings{Allowed: notify.AllowedDomains{Any: b.AnyDomain, Domains: b.Domains}, Version: b.Version}
	if b.NotificationContact != nil {
		set.NotificationContact = *b.NotificationContact
	}
	dryRun := b.DryRun != nil && *b.DryRun
	c, err := s.ExtraAddresses.SetSettings(ctx, m, set, dryRun)
	if err != nil {
		return extraAddressSettingsFailure(err, m)
	}
	out := api.SetExtraAddressSettings200JSONResponse{
		AnyDomain: c.Settings.Allowed.Any, Domains: c.Settings.Allowed.Domains, WouldBlock: c.WouldBlock, Version: c.Settings.Version,
	}
	if c.Settings.NotificationContact != "" {
		out.NotificationContact = &c.Settings.NotificationContact
	}
	return out, nil
}

// extraAddressSettingsFailure is failure, knowing the settings' errors
// too, in m's Organization.
func extraAddressSettingsFailure(err error, m tenancy.Membership) (apiError, error) {
	if e, ok := errors.AsType[*extraaddress.InvalidDomainError](err); ok && e.NonASCII {
		return apiError{status: http.StatusBadRequest, code: "invalid_domain", message: fmt.Sprintf(
			"%q isn't in ASCII. Use the domain's ASCII form, such as xn--bcher-kva.example for bücher.example: Lookout takes only plain letters, digits, hyphens and dots after the @.", e.Domain)}, nil
	}
	if e, ok := errors.AsType[*extraaddress.InvalidDomainError](err); ok {
		return apiError{status: http.StatusBadRequest, code: "invalid_domain", message: fmt.Sprintf(
			"%q isn't a domain. Enter only the part of the address after the @, such as contoso.example.", e.Domain)}, nil
	}
	switch {
	case errors.Is(err, extraaddress.ErrTooManyDomains):
		return apiError{status: http.StatusBadRequest, code: "too_many_domains", message: fmt.Sprintf(
			"%s can have %d allowed domains. Remove some first, or choose Any domain.", m.Name, extraaddress.MaxAllowedDomains)}, nil
	case errors.Is(err, extraaddress.ErrSettingsChanged):
		return apiError{status: http.StatusConflict, code: "settings_changed",
			message: "Another Organization admin changed these settings. Reload to see their changes, then try again."}, nil
	case errors.Is(err, extraaddress.ErrInvalidContact) && errors.Is(err, extraaddress.ErrNonASCIIDomain):
		return apiError{status: http.StatusBadRequest, code: "invalid_address",
			message: "The Notification contact's domain isn't in ASCII. Use the domain's ASCII form, such as xn--bcher-kva.example for bücher.example: Lookout takes only plain letters, digits, hyphens and dots after the @."}, nil
	case errors.Is(err, extraaddress.ErrInvalidContact) && errors.Is(err, extraaddress.ErrUnprintableAddress):
		return apiError{status: http.StatusBadRequest, code: "invalid_address",
			message: "Use only plain letters, digits and punctuation in the Notification contact: it has a character such as a " +
				"full-width @, a zero-width space or an accented letter, which can make it look like another address. Retype it."}, nil
	case errors.Is(err, extraaddress.ErrInvalidContact):
		return apiError{status: http.StatusBadRequest, code: "invalid_address", message: fmt.Sprintf(
			"The Notification contact isn't one email address of at most %d characters. Enter one, such as lookout-admins@contoso.example, or leave it empty.",
			extraaddress.MaxAddressLength)}, nil
	case errors.Is(err, tenancy.ErrForbidden):
		return apiError{status: http.StatusForbidden, code: "forbidden",
			message: "Only Organization admins can see and change the allowed domains for extra addresses. Ask one of them."}, nil
	}
	return failure(err, orgNotFoundMessage)
}

// isExtraAddressError reports whether err is one of package extraaddress's
// guardrails refusing an extra address, as a Rotation binding's change may
// be refused.
func isExtraAddressError(err error) bool {
	_, member := errors.AsType[*extraaddress.OrganizationMemberError](err)
	_, domain := errors.AsType[*extraaddress.DomainNotAllowedError](err)
	_, limited := errors.AsType[*extraaddress.RateLimitedError](err)
	return member || domain || limited || errors.Is(err, extraaddress.ErrNoAllowedDomains)
}

// allowedDomainsJSON is a as the API gives it.
func allowedDomainsJSON(a notify.AllowedDomains) api.ExtraAddressAllowedDomains {
	out := api.ExtraAddressAllowedDomains{AnyDomain: a.Any, Domains: a.Domains}
	if out.Domains == nil {
		out.Domains = []string{}
	}
	return out
}

func (e apiError) VisitGetExtraAddressSettingsResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
func (e apiError) VisitSetExtraAddressSettingsResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
