package httpapi

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/auth"
	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/selfrotation"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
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
	views, err := s.selfRotations(ctx, m)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	out := api.EntraTenantList{EntraTenants: make([]api.EntraTenant, len(tenants))}
	for i, t := range tenants {
		out.EntraTenants[i] = s.entraTenantView(m, t, now, views)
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
	views, err := s.selfRotations(ctx, m)
	if err != nil {
		return nil, err
	}
	return api.RegisterEntraTenant201JSONResponse(s.entraTenantView(m, t, time.Now(), views)), nil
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
	views, err := s.selfRotations(ctx, m)
	if err != nil {
		return nil, err
	}
	return api.GetEntraTenant200JSONResponse(s.entraTenantView(m, t, time.Now(), views)), nil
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
	views, err := s.selfRotations(ctx, m)
	if err != nil {
		return nil, err
	}
	return api.UpdateEntraTenant200JSONResponse(s.entraTenantView(m, t, time.Now(), views)), nil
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

// entraTenantView is t as m sees it: with its sign-in approval only for an
// Organization admin.
func (s *Server) entraTenantView(m tenancy.Membership, t entra.Tenant, now time.Time, views map[selfrotation.AppKey]selfrotation.View) api.EntraTenant {
	out := entraTenantJSON(t, now, views)
	if m.IsAdmin() && s.SignInClientID != uuid.Nil {
		out.SignInApproval = s.signInApprovalJSON(t)
	}
	return out
}

// signInApprovalJSON is whether t has approved the sign-in app
// registration, with its admin-consent link. What the worker recorded for
// another sign-in client ID, as after the deployment's changed, is
// unknown.
func (s *Server) signInApprovalJSON(t entra.Tenant) *api.SignInApproval {
	status := api.SignInApprovalStatus(t.SignInApproval)
	if t.SignInApprovalClientID == nil || *t.SignInApprovalClientID != s.SignInClientID || !status.Valid() {
		status = api.SignInApprovalStatusUnknown
	}
	return &api.SignInApproval{
		Status:          status,
		CheckedAt:       t.SignInApprovalCheckedAt,
		SignInClientId:  s.SignInClientID,
		AdminConsentUrl: auth.AdminConsentURL(t.TenantID, s.SignInClientID, config.SignInRedirectURI(s.PublicBaseURL)),
	}
}

// entraTenantJSON is t, with its Entra connection's self-rotation from
// views.
func entraTenantJSON(t entra.Tenant, now time.Time, views map[selfrotation.AppKey]selfrotation.View) api.EntraTenant {
	granted := t.GrantedPermissions
	if granted == nil {
		granted = []string{}
	}
	out := api.EntraTenant{
		TenantId:       t.TenantID,
		DisplayName:    t.DisplayName,
		UsersMaySignIn: t.UsersMaySignIn,
		Connection: api.EntraConnection{
			ClientId:               t.ClientID,
			ClientSecretSetAt:      t.ClientSecretSetAt,
			ClientSecretUnreadable: clientSecretUnreadableJSON(t.ClientSecretUnreadableAt, t.ClientSecretUnreadableReason, t.ClientSecretKeyVersion),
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
			FailingSince:    t.SyncFailingSince,
			Mode:            api.EntraTenantSyncMode(t.SyncMode),
			IntervalSeconds: t.SyncIntervalSeconds,
			ModeChangedAt:   t.SyncModeChangedAt,
		},
		SelfRotation:         selfRotationJSON(views[selfrotation.AppKey{TenantID: t.TenantID, ClientID: t.ClientID}]),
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
