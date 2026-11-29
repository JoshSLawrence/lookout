package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/exemptions"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Exemptions on app registrations and client secrets (#339). Package
// exemptions decides who may set and remove them.

const unknownExemptionTarget = "This app registration has no client secret with this ID. It may have been removed in Entra since; reload the app registration."

// SetAppRegistrationExemption implements PUT /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/exemption.
func (s *Server) SetAppRegistrationExemption(ctx context.Context, req api.SetAppRegistrationExemptionRequestObject) (api.SetAppRegistrationExemptionResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	x, err := s.setExemption(ctx, m, exemptions.Target{AppRegistrationID: req.AppRegistrationId}, *req.Body)
	if err != nil {
		return exemptionFailure(err, appRegistrationNotFound)
	}
	return api.SetAppRegistrationExemption200JSONResponse(x), nil
}

// RemoveAppRegistrationExemption implements DELETE /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/exemption.
func (s *Server) RemoveAppRegistrationExemption(ctx context.Context, req api.RemoveAppRegistrationExemptionRequestObject) (api.RemoveAppRegistrationExemptionResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Exemptions.Remove(ctx, m, exemptions.Target{AppRegistrationID: req.AppRegistrationId}); err != nil {
		return exemptionFailure(err, appRegistrationNotFound)
	}
	return api.RemoveAppRegistrationExemption204Response{}, nil
}

// SetClientSecretExemption implements PUT /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/client-secrets/{clientSecretId}/exemption.
func (s *Server) SetClientSecretExemption(ctx context.Context, req api.SetClientSecretExemptionRequestObject) (api.SetClientSecretExemptionResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	secret := req.ClientSecretId
	x, err := s.setExemption(ctx, m, exemptions.Target{AppRegistrationID: req.AppRegistrationId, ClientSecretID: &secret}, *req.Body)
	if err != nil {
		return exemptionFailure(err, unknownExemptionTarget)
	}
	return api.SetClientSecretExemption200JSONResponse(x), nil
}

// RemoveClientSecretExemption implements DELETE /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/client-secrets/{clientSecretId}/exemption.
func (s *Server) RemoveClientSecretExemption(ctx context.Context, req api.RemoveClientSecretExemptionRequestObject) (api.RemoveClientSecretExemptionResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	secret := req.ClientSecretId
	if err := s.Exemptions.Remove(ctx, m, exemptions.Target{AppRegistrationID: req.AppRegistrationId, ClientSecretID: &secret}); err != nil {
		return exemptionFailure(err, unknownExemptionTarget)
	}
	return api.RemoveClientSecretExemption204Response{}, nil
}

func (s *Server) setExemption(ctx context.Context, m tenancy.Membership, t exemptions.Target, body api.SetExemptionRequest) (api.Exemption, error) {
	saved, _, err := s.Exemptions.Set(ctx, m, t, exemptions.Settings{Reason: body.Reason, ExpiryWarnings: body.ExpiryWarnings})
	if err != nil {
		return api.Exemption{}, err
	}
	// Who set it and when, which editing it doesn't change.
	out := api.Exemption{Reason: saved.Reason, ExpiryWarnings: saved.ExpiryWarnings, SetAt: saved.CreatedAt}
	if saved.CreatedBy != nil {
		name, err := s.Exemptions.EditorName(ctx, *saved.CreatedBy)
		if err != nil {
			return api.Exemption{}, err
		}
		out.SetBy = &api.ExemptionEditor{Id: *saved.CreatedBy, DisplayName: name}
	}
	return out, nil
}

func exemptionFailure(err error, notFound string) (apiError, error) {
	switch {
	case errors.Is(err, exemptions.ErrInvalidReason):
		return badRequest(fmt.Sprintf("The exemption can't be saved: %v. Give a reason of 1 to %d characters.", err, exemptions.MaxReasonLength)), nil
	case errors.Is(err, tenancy.ErrForbidden):
		return apiError{status: http.StatusForbidden, code: "forbidden", message: "Only Team owners of the Team that claims this app registration, and Organization admins, can exempt it or its client secrets. Ask one of them."}, nil
	case errors.Is(err, exemptions.ErrConnectionApp):
		return apiError{status: http.StatusConflict, code: "connection_app_registration", message: "This is the app registration of an Entra connection, the Mail connection or a Key Vault connection. Lookout keeps its client secret for itself, so it can't be exempt."}, nil
	case errors.Is(err, exemptions.ErrNotClaimed):
		return apiError{status: http.StatusConflict, code: "not_claimed", message: "No Team claims this app registration, or another Team does now. Only a claimed app registration can be exempt: claim it for your Team first, then reload it."}, nil
	case errors.Is(err, exemptions.ErrClientSecretManaged):
		return apiError{status: http.StatusConflict, code: "client_secret_managed", message: "A Rotation binding manages this client secret, or it's superseded, so it isn't unmanaged and needs no exemption. Reload the app registration."}, nil
	case errors.Is(err, exemptions.ErrClientSecretOrphaned):
		return apiError{status: http.StatusConflict, code: "client_secret_orphaned", message: "This client secret is orphaned: Lookout created it but never received its value, so nothing holds it and nobody can be managing it elsewhere. Delete it in Entra instead of exempting it."}, nil
	case errors.Is(err, exemptions.ErrNotExempt):
		return apiError{status: http.StatusNotFound, code: "not_exempt", message: "There's no exemption of its own here to remove. A client secret covered by its app registration's exemption stops being exempt when that's removed. Reload the app registration."}, nil
	}
	return failure(err, notFound)
}

// exemptionJSON is an exemption as the API shows it.
func exemptionJSON(x dbq.ListExemptionsOfRow) api.Exemption {
	out := api.Exemption{Reason: x.Reason, ExpiryWarnings: x.ExpiryWarnings, SetAt: x.SetAt}
	if x.SetBy != nil && x.SetByName != nil {
		out.SetBy = &api.ExemptionEditor{Id: *x.SetBy, DisplayName: *x.SetByName}
	}
	return out
}

// withExemptions sets the app registration's own exemption, and each
// exempt client secret's: its own, or the app registration's.
func withExemptions(out *api.AppRegistration, a entra.AppRegistration) {
	var whole *api.Exemption
	own := map[uuid.UUID]api.Exemption{}
	for _, x := range a.Exemptions {
		if x.KeyID == nil {
			e := exemptionJSON(x)
			whole = &e
		} else {
			own[*x.KeyID] = exemptionJSON(x)
		}
	}
	out.Exemption = whole
	for i, cs := range a.ClientSecrets {
		if cs.Exempt == nil || !*cs.Exempt {
			continue
		}
		e, inherited := own[cs.KeyID], false
		if _, ok := own[cs.KeyID]; !ok {
			if whole == nil {
				continue
			}
			e, inherited = *whole, true
		}
		out.ClientSecrets[i].Exemption = &api.ClientSecretExemption{
			Reason: e.Reason, ExpiryWarnings: e.ExpiryWarnings, SetBy: e.SetBy, SetAt: e.SetAt, Inherited: inherited,
		}
	}
}
