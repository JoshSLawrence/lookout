package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/claims"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notes"
	"github.com/JoshSLawrence/lookout-v3/server/internal/selfrotation"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// The master list, app registration details, refresh and Notes. Any
// Organization member may use them; package notes decides who may edit a
// Note (NoteRoutes). Claims are in claims.go.

const appRegistrationNotFound = "This Organization has no app registration with this ID. It may have been dropped 30 days after it was deleted in Entra. Reload the master list."

const unknownNoteTarget = "This app registration has no client secret with this ID. It may have been removed in Entra since; reload the app registration."

// ListAppRegistrations implements GET /api/v1/orgs/{orgSlug}/app-registrations.
func (s *Server) ListAppRegistrations(ctx context.Context, req api.ListAppRegistrationsRequestObject) (api.ListAppRegistrationsResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	p := req.Params
	o := entra.ListOptions{
		Size: entra.DefaultPageSize,
		Sort: entra.SortName,
		Filter: entra.Filter{
			EntraTenantID:                         p.EntraTenantId,
			TeamID:                                p.TeamId,
			Claimed:                               p.Claimed,
			Managed:                               p.Managed,
			HasUnmanagedClientSecrets:             p.HasUnmanagedClientSecrets,
			HasExemptClientSecrets:                p.HasExemptClientSecrets,
			HasClientSecretsWithoutExpiryWarnings: p.HasClientSecretsWithoutExpiryWarnings,
			MinClientSecrets:                      p.MinClientSecrets,
			MaxClientSecrets:                      p.MaxClientSecrets,
			ExpiringWithinDays:                    p.ExpiringWithinDays,
			HasExpiredClientSecrets:               p.HasExpiredClientSecrets,
			HasOrphanedClientSecrets:              p.HasOrphanedClientSecrets,
			WriteAccess:                           p.WriteAccess,
			HasExpiredUnmanagedClientSecrets:      p.HasExpiredUnmanagedClientSecrets,
			UnmanagedExpiringWithinDays:           p.UnmanagedExpiringWithinDays,
			HasOrphanedAttentionClientSecrets:     p.HasOrphanedAttentionClientSecrets,
			HasSupersededClientSecrets:            p.HasSupersededClientSecrets,
			RotatingWithinDays:                    p.RotatingWithinDays,
		},
	}
	if p.BindingState != nil {
		o.Filter.BindingState = entra.BindingState(*p.BindingState)
	}
	if p.Management != nil {
		for _, m := range *p.Management {
			o.Filter.Management = append(o.Filter.Management, entra.Management(m))
		}
	}
	if p.Limit != nil {
		o.Size = *p.Limit
	}
	if p.Name != nil {
		o.Filter.Name = *p.Name
	}
	if p.Sort != nil {
		o.Sort = entra.Sort(*p.Sort)
	}
	if p.Order != nil {
		if *p.Order != api.Asc && *p.Order != api.Desc {
			return badRequest("order must be asc or desc."), nil
		}
		o.Descending = *p.Order == api.Desc
	}
	if p.Cursor != nil {
		o.After = *p.Cursor
	}
	if o.Size < 1 || o.Size > entra.MaxPageSize {
		return badRequest(fmt.Sprintf("limit must be between 1 and %d.", entra.MaxPageSize)), nil
	}
	if !o.Sort.Valid() {
		return badRequest("sort must be name, nextExpiry or clientSecretCount."), nil
	}
	// The page, its connections' self-rotations and its Rotation bindings'
	// counts are read in one snapshot, so a row's client secrets agree
	// with the rest.
	var page entra.AppRegistrationPage
	var selfRotations map[selfrotation.AppKey]selfrotation.View
	counts, err := s.Bindings.CountsWith(ctx, m, func(db dbq.DBTX) ([]uuid.UUID, error) {
		var err error
		if page, err = s.Entra.AppRegistrationsIn(ctx, db, m, o); err != nil {
			return nil, err
		}
		if selfRotations, err = s.selfRotationsOf(ctx, db, m, page.Items...); err != nil {
			return nil, err
		}
		ids := make([]uuid.UUID, len(page.Items))
		for i, a := range page.Items {
			ids[i] = a.ID
		}
		return ids, nil
	})
	if errors.Is(err, entra.ErrInvalidFilter) {
		return badRequest(err.Error() + ". Check the filters against openapi.yaml."), nil
	}
	if err != nil {
		return failure(err, orgNotFoundMessage)
	}
	out := api.AppRegistrationPage{AppRegistrations: make([]api.AppRegistration, len(page.Items)), Total: page.Total}
	apps := make([]*api.AppRegistration, len(page.Items))
	for i, a := range page.Items {
		out.AppRegistrations[i] = appRegistrationJSON(a, counts[a.ID])
		apps[i] = &out.AppRegistrations[i]
	}
	withSelfRotation(selfRotations, apps...)
	if page.Next != "" {
		out.NextCursor = &page.Next
	}
	return api.ListAppRegistrations200JSONResponse(out), nil
}

// GetAppRegistrationSummary implements GET /api/v1/orgs/{orgSlug}/app-registration-summary.
func (s *Server) GetAppRegistrationSummary(ctx context.Context, req api.GetAppRegistrationSummaryRequestObject) (api.GetAppRegistrationSummaryResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	days := entra.DefaultSummaryExpiryDays
	if req.Params.ExpiringWithinDays != nil {
		days = *req.Params.ExpiringWithinDays
	}
	sum, err := s.Entra.Summary(ctx, m, req.Params.TeamId, days)
	if errors.Is(err, entra.ErrInvalidFilter) {
		return badRequest(err.Error() + ". Check the parameters against openapi.yaml."), nil
	}
	if err != nil {
		return failure(err, orgNotFoundMessage)
	}
	c, a, b := sum.ClientSecrets, sum.AppRegistrations, sum.RotationBindings
	out := api.GetAppRegistrationSummary200JSONResponse{
		ClientSecrets: api.ClientSecretCounts{
			Total: c.Total, ExpiredUnmanaged: c.ExpiredUnmanaged, ExpiringUnmanaged: c.ExpiringUnmanaged,
			Active: c.Active, UnmanagedActive: c.UnmanagedActive, ExemptActive: c.ExemptActive,
			ExemptWithoutWarnings: c.ExemptWithoutWarnings, Orphaned: c.Orphaned, Superseded: c.Superseded,
		},
		AppRegistrations: api.AppRegistrationCounts{
			Total: a.Total, Unmanaged: a.Unmanaged, PartiallyManaged: a.PartiallyManaged, Exempt: a.Exempt,
			WithUnmanagedActive: a.WithUnmanagedActive, WithExpiredUnmanaged: a.WithExpiredUnmanaged,
			WithExpiringUnmanaged: a.WithExpiringUnmanaged, WithOrphaned: a.WithOrphaned,
			WithBindingAttention: a.WithBindingAttention, WithSuperseded: a.WithSuperseded, WithRotating: a.WithRotating,
		},
		RotationBindings: api.RotationBindingCounts{Total: b.Total, Broken: b.Broken, Failing: b.Failing, Paused: b.Paused, Rotating: b.Rotating},
		EntraTenants:     api.EntraTenantCounts{Total: sum.EntraTenants},
	}
	// The connections are the Organization's, and only its Organization
	// admins hear about them: anyone else gets none, whatever they ask.
	if req.Params.IncludeConnections != nil && *req.Params.IncludeConnections && req.Params.TeamId == nil && m.IsAdmin() {
		conns, err := s.Entra.Connections(ctx, m)
		if err != nil {
			return failure(err, orgNotFoundMessage)
		}
		out.Connections = &api.ConnectionCounts{
			Total: conns.Total, WithProblems: conns.WithProblems, MailHasProblems: conns.MailHasProblems,
			KeyVaultWithProblems: conns.KeyVaultWithProblems, VaultsWithProblems: conns.VaultsWithProblems,
		}
		if len(conns.Objects) > 0 {
			objects := make([]api.ConnectionAttention, 0, len(conns.Objects))
			for _, f := range conns.Objects {
				o := api.ConnectionAttention{
					Connection: api.ConnectionAttentionConnection(f.Connection), Name: f.Name, TenantId: f.TenantID, KeyVaultConnectionId: f.KeyVaultConnectionID,
					RegisteredVaultId: f.RegisteredVaultID, Problem: api.ConnectionAttentionProblem(f.Problem), CheckProblem: f.CheckProblem, At: f.At,
				}
				if f.Vaults > 0 {
					o.VaultCount = &f.Vaults
				}
				objects = append(objects, o)
			}
			// The first problem is the first object's.
			first := objects[0]
			out.Connections.First, out.Connections.Objects = &first, &objects
		}
	}
	return out, nil
}

// GetAppRegistration implements GET /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}.
func (s *Server) GetAppRegistration(ctx context.Context, req api.GetAppRegistrationRequestObject) (api.GetAppRegistrationResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	d, err := s.appRegistrationDetail(ctx, m, req.AppRegistrationId)
	if err != nil {
		return failure(err, appRegistrationNotFound)
	}
	return api.GetAppRegistration200JSONResponse(d), nil
}

// RefreshAppRegistration implements POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/refresh.
func (s *Server) RefreshAppRegistration(ctx context.Context, req api.RefreshAppRegistrationRequestObject) (api.RefreshAppRegistrationResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	err = s.Entra.Refresh(ctx, m, req.AppRegistrationId)
	if limited, ok := errors.AsType[*entra.RefreshLimitedError](err); ok {
		wait := limited.RetryAfterSeconds()
		why := fmt.Sprintf("Lookout refreshes an app registration at most once every %d seconds", int(entra.RefreshInterval.Seconds()))
		switch limited.Limit {
		case entra.LimitEntraTenant:
			why = fmt.Sprintf("Lookout refreshes at most %d app registrations a minute in each Entra tenant, so it doesn't overload Microsoft Graph",
				entra.RefreshesPerTenant)
		case entra.LimitAccount:
			why = fmt.Sprintf("You can refresh at most %d app registrations a minute", entra.RefreshesPerAccount)
		}
		return api.RefreshAppRegistration429JSONResponse{
			Body:    api.Error{Code: "rate_limited", Message: fmt.Sprintf("%s. Try again in %d seconds.", why, wait)},
			Headers: api.RefreshAppRegistration429ResponseHeaders{RetryAfter: wait},
		}, nil
	}
	if failed, ok := errors.AsType[*entra.RefreshFailedError](err); ok {
		s.Log.WarnContext(ctx, "refreshing an app registration failed", "app_registration_id", req.AppRegistrationId, "error", err)
		message := "Microsoft Graph didn't answer the refresh. Try again in a minute; if it keeps failing, ask an Organization admin to test the Entra connection."
		if failed.Problem != "" {
			message = "Microsoft Graph refused the Entra connection, so Lookout couldn't refresh this app registration. " + failed.Problem.Advice()
		}
		return apiError{status: http.StatusBadGateway, code: "graph_failed", message: message}, nil
	}
	if err != nil {
		return failure(err, appRegistrationNotFound)
	}
	d, err := s.appRegistrationDetail(ctx, m, req.AppRegistrationId)
	if err != nil {
		return failure(err, appRegistrationNotFound)
	}
	return api.RefreshAppRegistration200JSONResponse(d), nil
}

// SetAppRegistrationNote implements PUT /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/note.
func (s *Server) SetAppRegistrationNote(ctx context.Context, req api.SetAppRegistrationNoteRequestObject) (api.SetAppRegistrationNoteResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	n, err := s.Notes.Save(ctx, m, notes.Target{AppRegistrationID: req.AppRegistrationId}, req.Body.Body, req.Body.Version)
	if err != nil {
		return noteFailure(err, appRegistrationNotFound)
	}
	return api.SetAppRegistrationNote200JSONResponse(noteJSON(n)), nil
}

// SetClientSecretNote implements PUT /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/client-secrets/{clientSecretId}/note.
func (s *Server) SetClientSecretNote(ctx context.Context, req api.SetClientSecretNoteRequestObject) (api.SetClientSecretNoteResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	secret := req.ClientSecretId
	t := notes.Target{AppRegistrationID: req.AppRegistrationId, ClientSecretID: &secret}
	n, err := s.Notes.Save(ctx, m, t, req.Body.Body, req.Body.Version)
	if err != nil {
		return noteFailure(err, unknownNoteTarget)
	}
	return api.SetClientSecretNote200JSONResponse(noteJSON(n)), nil
}

func noteFailure(err error, notFound string) (apiError, error) {
	switch {
	case errors.Is(err, notes.ErrConflict):
		return apiError{status: http.StatusConflict, code: "note_changed", message: "Someone saved this Note since you opened it, so yours wasn't saved. Copy your text, reload the Note, and edit it again."}, nil
	case errors.Is(err, notes.ErrInvalid):
		return badRequest(fmt.Sprintf("The Note can't be saved: %v. Notes are Markdown of up to %d characters.", err, notes.MaxLength)), nil
	case errors.Is(err, tenancy.ErrForbidden):
		return apiError{status: http.StatusForbidden, code: "forbidden", message: "Only the Team members of the Team that claims this app registration, and Organization admins, can edit its Notes. Ask one of them, or join the Team."}, nil
	}
	return failure(err, notFound)
}

// appRegistrationDetail is an app registration with its Notes, whether
// the member may edit them, and the pending claim requests for it that
// the member may see.
func (s *Server) appRegistrationDetail(ctx context.Context, m tenancy.Membership, id uuid.UUID) (api.AppRegistrationDetail, error) {
	// The client secrets, a connection's self-rotation and the Rotation
	// bindings are read in one snapshot, so a rotation that commits
	// meanwhile is in all or in none: read apart, the page could show the
	// client secrets from before it and nothing rotating, and stop polling
	// (#273), or a self-rotation naming a client secret it doesn't list.
	var a entra.AppRegistration
	var selfRotations map[selfrotation.AppKey]selfrotation.View
	var cleanups []bindings.ExpiredCleanup
	rotation, err := s.Bindings.ForAppWith(ctx, m, id, func(db dbq.DBTX) error {
		var err error
		if a, err = s.Entra.AppRegistrationIn(ctx, db, m, id); err != nil {
			return err
		}
		if selfRotations, err = s.selfRotationsOf(ctx, db, m, a); err != nil {
			return err
		}
		cleanups, err = bindings.ExpiredCleanupsOf(ctx, db, m.OrgID, id)
		return err
	})
	if err != nil {
		return api.AppRegistrationDetail{}, err
	}
	list, err := s.Notes.List(ctx, m, id)
	if err != nil {
		return api.AppRegistrationDetail{}, err
	}
	canEdit, err := s.Notes.CanEdit(ctx, m, id)
	if err != nil {
		return api.AppRegistrationDetail{}, err
	}
	requests, err := s.Claims.List(ctx, m, claims.ListOptions{Pending: true, AppRegistrationID: &id, Limit: claims.MaxRequests})
	if err != nil {
		return api.AppRegistrationDetail{}, err
	}
	canSeeActivity, err := s.Tenancy.CanSeeAppRegistrationActivity(ctx, m, id)
	if err != nil {
		return api.AppRegistrationDetail{}, err
	}
	canExempt, err := s.Exemptions.CanExempt(ctx, m, id)
	if err != nil {
		return api.AppRegistrationDetail{}, err
	}
	out := api.AppRegistrationDetail{
		AppRegistration:                appRegistrationJSON(a, bindings.CountsOf(rotation.Bindings)),
		Note:                           noteJSON(notes.Note{}),
		ClientSecretNotes:              []api.ClientSecretNote{},
		CanEditNotes:                   canEdit,
		ClaimRequests:                  make([]api.ClaimRequest, len(requests)),
		Bindings:                       make([]api.RotationBinding, len(rotation.Bindings)),
		CanManageBindings:              rotation.CanManage,
		CanExempt:                      canExempt,
		CanSeeActivity:                 canSeeActivity,
		RotationPropagationWaitSeconds: int(s.Bindings.PropagationWait / time.Second),
		ClientSecretCleanups:           make([]api.ClientSecretCleanup, len(cleanups)),
	}
	for i, c := range cleanups {
		out.ClientSecretCleanups[i] = api.ClientSecretCleanup{KeyId: c.KeyID, CleanupQueued: c.Queued, CleanupError: c.Error, CleanupUncertain: c.Uncertain}
	}
	withSelfRotation(selfRotations, &out.AppRegistration)
	for i, r := range requests {
		out.ClaimRequests[i] = claimRequestJSON(m, r)
	}
	byBinding := bindingNotes(list)
	for i, b := range rotation.Bindings {
		out.Bindings[i] = bindingWithNote(b, byBinding)
	}
	for _, n := range list {
		switch {
		case n.BindingID != nil:
		case n.ClientSecretID == nil:
			out.Note = noteJSON(n)
		default:
			out.ClientSecretNotes = append(out.ClientSecretNotes, api.ClientSecretNote{ClientSecretId: *n.ClientSecretID, Note: noteJSON(n)})
		}
	}
	return out, nil
}

func noteJSON(n notes.Note) api.Note {
	out := api.Note{Body: n.Body, Version: n.Version, UpdatedAt: n.UpdatedAt}
	if n.UpdatedBy != nil && n.UpdatedByName != nil {
		out.UpdatedBy = &api.NoteEditor{Id: *n.UpdatedBy, DisplayName: *n.UpdatedByName}
	}
	return out
}

func appRegistrationJSON(a entra.AppRegistration, rotation bindings.Counts) api.AppRegistration {
	out := api.AppRegistration{
		Id:                     a.ID,
		EntraTenantId:          a.EntraTenantID,
		ObjectId:               a.ObjectID,
		AppId:                  a.AppID,
		DisplayName:            a.DisplayName,
		CreatedInEntraAt:       a.CreatedInEntraAt,
		OwnerObjectIds:         a.OwnerObjectIds,
		IsEntraConnection:      a.IsEntraConnection,
		LookoutIsOwner:         a.LookoutIsOwner,
		WriteAccess:            a.WriteAccess,
		TeamId:                 a.TeamID,
		TeamName:               a.TeamName,
		ClaimedAt:              a.ClaimedAt,
		Managed:                a.Managed,
		Management:             api.Management(a.Management),
		UnmanagedClientSecrets: a.UnmanagedClientSecrets,
		ExemptClientSecrets:    a.ExemptClientSecrets,
		IsMailConnection:       a.IsMailConnection,
		IsKeyVaultConnection:   a.IsKeyVaultConnection,
		DeletedInEntraAt:       a.DeletedInEntraAt,
		LastSyncedAt:           a.LastSyncedAt,
		RefreshedAt:            a.RefreshedAt,
		ClientSecretCount:      a.ClientSecretCount,
		NextExpiryAt:           a.NextExpiry,
		RotationBindings: api.AppRegistrationBindingCounts{
			Total: rotation.Total, NeedingAttention: rotation.NeedingAttention, Rotating: rotation.Rotating,
		},
		ClientSecrets: make([]api.ClientSecret, len(a.ClientSecrets)),
		Certificates:  make([]api.Certificate, len(a.Certificates)),
	}
	if out.OwnerObjectIds == nil {
		out.OwnerObjectIds = []uuid.UUID{}
	}
	for i, cs := range a.ClientSecrets {
		out.ClientSecrets[i] = api.ClientSecret{
			Id: cs.ID, KeyId: cs.KeyID, DisplayName: cs.DisplayName, Hint: cs.Hint, StartAt: cs.StartAt, EndAt: cs.EndAt,
			// Never null: sqlc can't tell that an OR of two EXISTS isn't.
			Managed:    cs.Managed != nil && *cs.Managed,
			Superseded: cs.Superseded,
			Orphaned:   cs.Orphaned != nil && *cs.Orphaned,
		}
	}
	withExemptions(&out, a)
	for i, c := range a.Certificates {
		out.Certificates[i] = api.Certificate{Id: c.ID, KeyId: c.KeyID, DisplayName: c.DisplayName, EndAt: c.EndAt}
	}
	return out
}
