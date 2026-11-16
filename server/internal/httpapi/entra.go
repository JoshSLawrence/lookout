package httpapi

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
)

// The Entra tenant and mirror handlers. Like every Organization-scoped
// handler, they pass the membership that authorize resolved to package
// entra, which scopes every query to its Organization.

const entraTenantNotFound = "This Organization has no Entra tenant with this ID. Reload the list of Entra tenants."

// ListEntraTenants implements GET /api/v1/orgs/{orgSlug}/entra-tenants.
func (s *Server) ListEntraTenants(ctx context.Context, _ api.ListEntraTenantsRequestObject) (api.ListEntraTenantsResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	tenants, err := s.Entra.List(ctx, m)
	if err != nil {
		return failure(err, orgNotFoundMessage)
	}
	now := time.Now()
	out := api.EntraTenantList{EntraTenants: make([]api.EntraTenant, len(tenants))}
	for i, t := range tenants {
		out.EntraTenants[i] = entraTenantJSON(t, now)
	}
	return api.ListEntraTenants200JSONResponse(out), nil
}

// RegisterEntraTenant implements POST /api/v1/orgs/{orgSlug}/entra-tenants.
func (s *Server) RegisterEntraTenant(ctx context.Context, req api.RegisterEntraTenantRequestObject) (api.RegisterEntraTenantResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	b := req.Body
	r := entra.Registration{TenantID: b.TenantId, DisplayName: b.DisplayName, ClientID: b.ClientId}
	if b.UsersMaySignIn != nil {
		r.UsersMaySignIn = *b.UsersMaySignIn
	}
	if b.ClientSecret != nil {
		r.ClientSecret = logging.Secret(*b.ClientSecret)
	}
	t, err := s.Entra.Register(ctx, m, r)
	if err != nil {
		return failure(err, orgNotFoundMessage)
	}
	return api.RegisterEntraTenant201JSONResponse(entraTenantJSON(t, time.Now())), nil
}

// GetEntraTenant implements GET /api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}.
func (s *Server) GetEntraTenant(ctx context.Context, req api.GetEntraTenantRequestObject) (api.GetEntraTenantResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	t, err := s.Entra.Get(ctx, m, req.TenantId)
	if err != nil {
		return failure(err, entraTenantNotFound)
	}
	return api.GetEntraTenant200JSONResponse(entraTenantJSON(t, time.Now())), nil
}

// UpdateEntraTenant implements PATCH /api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}.
func (s *Server) UpdateEntraTenant(ctx context.Context, req api.UpdateEntraTenantRequestObject) (api.UpdateEntraTenantResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	b := req.Body
	u := entra.Update{DisplayName: b.DisplayName, UsersMaySignIn: b.UsersMaySignIn}
	if b.ClientId != nil {
		id := *b.ClientId
		u.ClientID = &id
	}
	if b.ClientSecret != nil {
		secret := logging.Secret(*b.ClientSecret)
		u.ClientSecret = &secret
	}
	t, err := s.Entra.Update(ctx, m, req.TenantId, u)
	if err != nil {
		return failure(err, entraTenantNotFound)
	}
	return api.UpdateEntraTenant200JSONResponse(entraTenantJSON(t, time.Now())), nil
}

// RemoveEntraTenant implements DELETE /api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}.
func (s *Server) RemoveEntraTenant(ctx context.Context, req api.RemoveEntraTenantRequestObject) (api.RemoveEntraTenantResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Entra.Remove(ctx, m, req.TenantId, req.Params.Confirm); err != nil {
		return failure(err, entraTenantNotFound)
	}
	return api.RemoveEntraTenant204Response{}, nil
}

// TestEntraConnection implements POST /api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}/test.
func (s *Server) TestEntraConnection(ctx context.Context, req api.TestEntraConnectionRequestObject) (api.TestEntraConnectionResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	res, err := s.Entra.Test(ctx, m, req.TenantId)
	if err != nil {
		return failure(err, entraTenantNotFound)
	}
	out := api.ConnectionTest{Ok: res.OK, Message: res.Message, GrantedPermissions: res.Granted}
	if out.GrantedPermissions == nil {
		out.GrantedPermissions = []string{}
	}
	if !res.OK {
		p := api.ConnectionProblem(res.Problem)
		out.Problem = &p
	}
	if res.WriteMode != nil {
		w := api.WriteMode(*res.WriteMode)
		out.WriteMode = &w
	}
	return api.TestEntraConnection200JSONResponse(out), nil
}

// ListAppRegistrations implements GET /api/v1/orgs/{orgSlug}/app-registrations.
func (s *Server) ListAppRegistrations(ctx context.Context, req api.ListAppRegistrationsRequestObject) (api.ListAppRegistrationsResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	size := entra.DefaultPageSize
	if req.Params.Limit != nil {
		if *req.Params.Limit < 1 || *req.Params.Limit > entra.MaxPageSize {
			return badRequest("limit must be between 1 and 500."), nil
		}
		size = *req.Params.Limit
	}
	var tenantID *uuid.UUID
	if req.Params.EntraTenantId != nil {
		id := *req.Params.EntraTenantId
		tenantID = &id
	}
	after := ""
	if req.Params.Cursor != nil {
		after = *req.Params.Cursor
	}
	page, err := s.Entra.AppRegistrations(ctx, m, tenantID, after, size)
	if err != nil {
		return failure(err, orgNotFoundMessage)
	}
	out := api.AppRegistrationPage{AppRegistrations: make([]api.AppRegistration, len(page.Items))}
	for i, a := range page.Items {
		out.AppRegistrations[i] = appRegistrationJSON(a)
	}
	if page.Next != "" {
		out.NextCursor = &page.Next
	}
	return api.ListAppRegistrations200JSONResponse(out), nil
}

func entraTenantJSON(t entra.Tenant, now time.Time) api.EntraTenant {
	granted := t.GrantedPermissions
	if granted == nil {
		granted = []string{}
	}
	out := api.EntraTenant{
		TenantId:       t.TenantID,
		DisplayName:    t.DisplayName,
		UsersMaySignIn: t.UsersMaySignIn,
		Connection: api.EntraConnection{
			ClientId:          t.ClientID,
			ClientSecretSetAt: t.ClientSecretSetAt,
		},
		WriteMode: api.WriteModeStatus{GrantedPermissions: granted, CheckedAt: t.WriteModeCheckedAt},
		PasswordLifetime: api.PasswordLifetime{
			Status:      api.PasswordLifetimeStatus(t.PasswordLifetimeStatus),
			MaxLifetime: t.PasswordMaxLifetime,
		},
		Sync: api.EntraTenantSync{
			InProgress:      t.LastSyncStartedAt != nil && (t.LastSyncFinishedAt == nil || t.LastSyncStartedAt.After(*t.LastSyncFinishedAt)),
			LastStartedAt:   t.LastSyncStartedAt,
			LastFinishedAt:  t.LastSyncFinishedAt,
			LastSucceededAt: t.LastSyncSucceededAt,
			LastFullSyncAt:  t.LastFullSyncAt,
			LastError:       t.LastSyncError,
			LastErrorAt:     t.LastSyncErrorAt,
		},
		AppRegistrationCount: int(t.AppRegistrations),
		CreatedAt:            t.CreatedAt,
	}
	if t.WriteMode != nil {
		w := api.WriteMode(*t.WriteMode)
		out.WriteMode.Mode = &w
	}
	if t.PasswordLifetimeDays != nil {
		days := int(*t.PasswordLifetimeDays)
		out.PasswordLifetime.Days = &days
	}
	if t.LastSyncSucceededAt != nil {
		lag := max(int(now.Sub(*t.LastSyncSucceededAt).Seconds()), 0)
		out.Sync.LagSeconds = &lag
	}
	return out
}

func appRegistrationJSON(a entra.AppRegistration) api.AppRegistration {
	out := api.AppRegistration{
		Id:                a.ID,
		EntraTenantId:     a.EntraTenantID,
		ObjectId:          a.ObjectID,
		AppId:             a.AppID,
		DisplayName:       a.DisplayName,
		CreatedInEntraAt:  a.CreatedInEntraAt,
		OwnerObjectIds:    a.OwnerObjectIds,
		IsEntraConnection: a.IsEntraConnection,
		LookoutIsOwner:    a.LookoutIsOwner,
		DeletedInEntraAt:  a.DeletedInEntraAt,
		LastSyncedAt:      a.LastSyncedAt,
		ClientSecrets:     make([]api.ClientSecret, len(a.ClientSecrets)),
		Certificates:      make([]api.Certificate, len(a.Certificates)),
	}
	if out.OwnerObjectIds == nil {
		out.OwnerObjectIds = []uuid.UUID{}
	}
	for i, cs := range a.ClientSecrets {
		out.ClientSecrets[i] = api.ClientSecret{
			Id: cs.ID, KeyId: cs.KeyID, DisplayName: cs.DisplayName, Hint: cs.Hint, StartAt: cs.StartAt, EndAt: cs.EndAt,
		}
	}
	for i, c := range a.Certificates {
		out.Certificates[i] = api.Certificate{Id: c.ID, KeyId: c.KeyID, DisplayName: c.DisplayName, EndAt: c.EndAt}
	}
	return out
}
