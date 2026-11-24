package httpapi

import (
	"context"
	"net/http"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/selfrotation"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// The self-rotation handlers, and the self-rotation status that Entra
// tenants, the Mail connection, Key Vault connections and connection app
// registrations carry.

// SetEntraSelfRotation implements PUT /api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}/self-rotation.
func (s *Server) SetEntraSelfRotation(ctx context.Context, req api.SetEntraSelfRotationRequestObject) (api.SetEntraSelfRotationResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	v, err := s.SelfRotation.SetEntraEnabled(ctx, m, req.TenantId, req.Body.Enabled)
	if err != nil {
		return failure(err, entraTenantNotFound)
	}
	return api.SetEntraSelfRotation200JSONResponse(selfRotationJSON(v)), nil
}

// SetMailSelfRotation implements PUT /api/v1/orgs/{orgSlug}/mail-connection/self-rotation.
func (s *Server) SetMailSelfRotation(ctx context.Context, req api.SetMailSelfRotationRequestObject) (api.SetMailSelfRotationResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	v, err := s.SelfRotation.SetMailEnabled(ctx, m, req.Body.Enabled)
	if err != nil {
		return failure(err, orgNotFoundMessage)
	}
	return api.SetMailSelfRotation200JSONResponse(selfRotationJSON(v)), nil
}

// SetKeyVaultConnectionSelfRotation implements PUT /api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}/self-rotation.
func (s *Server) SetKeyVaultConnectionSelfRotation(ctx context.Context, req api.SetKeyVaultConnectionSelfRotationRequestObject) (api.SetKeyVaultConnectionSelfRotationResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	v, err := s.SelfRotation.SetKeyVaultEnabled(ctx, m, req.ConnectionId, req.Body.Enabled)
	if err != nil {
		return failure(err, keyVaultConnectionNotFound)
	}
	return api.SetKeyVaultConnectionSelfRotation200JSONResponse(selfRotationJSON(v)), nil
}

// selfRotations returns the self-rotation of each of the Organization's
// connections, by app registration.
func (s *Server) selfRotations(ctx context.Context, m tenancy.Membership) (map[selfrotation.AppKey]selfrotation.View, error) {
	return s.SelfRotation.ForOrganization(ctx, m)
}

// withSelfRotation fills in the self-rotation of each connection app
// registration among apps.
func (s *Server) withSelfRotation(ctx context.Context, m tenancy.Membership, apps ...*api.AppRegistration) error {
	connections := false
	for _, a := range apps {
		connections = connections || isConnection(a)
	}
	if !connections {
		return nil
	}
	views, err := s.selfRotations(ctx, m)
	if err != nil {
		return err
	}
	for _, a := range apps {
		if !isConnection(a) {
			continue
		}
		if v, ok := views[selfrotation.AppKey{TenantID: a.EntraTenantId, ClientID: a.AppId}]; ok {
			j := selfRotationJSON(v)
			a.SelfRotation = &j
		}
	}
	return nil
}

// isConnection reports whether the app registration is a connection's.
func isConnection(a *api.AppRegistration) bool {
	return a.IsEntraConnection || a.IsMailConnection || a.IsKeyVaultConnection
}

func (e apiError) VisitSetKeyVaultConnectionSelfRotationResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
func (e apiError) VisitSetEntraSelfRotationResponse(w http.ResponseWriter) error { return e.visit(w) }
func (e apiError) VisitSetMailSelfRotationResponse(w http.ResponseWriter) error  { return e.visit(w) }

func selfRotationJSON(v selfrotation.View) api.SelfRotation {
	out := api.SelfRotation{
		Enabled:                 v.Enabled,
		Status:                  api.SelfRotationStatus(v.Status),
		ExpiryStatus:            api.SelfRotationExpiryStatus(v.ExpiryStatus),
		ClientSecretKeyId:       v.KeyID,
		ExpiresAt:               v.ExpiresAt,
		LastRotatedAt:           v.LastRotatedAt,
		LastAttemptAt:           v.LastAttemptAt,
		ConsecutiveFailures:     v.ConsecutiveFailures,
		FailingSince:            v.FailingSince,
		Problem:                 v.Problem,
		LastError:               v.LastError,
		SupersededClientSecrets: make([]api.SupersededConnectionClientSecret, len(v.Superseded)),
	}
	for i, s := range v.Superseded {
		out.SupersededClientSecrets[i] = api.SupersededConnectionClientSecret{KeyId: s.KeyID, ExpiresAt: s.ExpiresAt}
	}
	return out
}
