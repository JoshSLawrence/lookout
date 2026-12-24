package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notes"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Rotation bindings. Every member may reach
// these routes; package bindings authorizes each change (BindingRoutes),
// and package notes each Note edit.

const bindingNotFound = "This app registration has no Rotation binding with this ID. It may have been deleted when the app registration was released; reload the app registration."

// CreateRotationBinding implements POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings.
func (s *Server) CreateRotationBinding(ctx context.Context, req api.CreateRotationBindingRequestObject) (api.CreateRotationBindingResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	b := req.Body
	if b.StartFrom != nil && !b.StartFrom.Valid() {
		// Never taken for existing, nor for new: either might do what the
		// client didn't mean.
		return apiError{status: http.StatusBadRequest, code: "invalid_start",
			message: "startFrom must be existing, to start from one of the app registration's client secrets, or new, to start with a new one. Check it against openapi.yaml."}, nil
	}
	n := bindings.NewBinding{
		Settings:   settingsFromJSON(b.RegisteredVaultId, b.VaultUri, b.KeyVaultSecretName, b.Schedule, b.ExtraRecipients, b.OverwriteExisting),
		StartFresh: b.StartFrom != nil && *b.StartFrom == api.New,
	}
	if b.ClientSecretId != nil {
		n.ClientSecretID = *b.ClientSecretId
	}
	if b.AdoptCurrentValue != nil {
		n.AdoptCurrentValue = *b.AdoptCurrentValue
	}
	if b.Note != nil {
		n.Note = *b.Note
	}
	created, err := s.Bindings.Create(ctx, m, req.AppRegistrationId, n)
	if v, ok := errors.AsType[rotationpolicy.Violations](err); ok {
		return api.CreateRotationBinding422JSONResponse{ValidationFailedJSONResponse: validationFailed("invalid_rotation_binding", v)}, nil
	}
	if isExtraAddressError(err) {
		return extraAddressFailure(err, m, appRegistrationNotFound)
	}
	if err != nil {
		return bindingFailure(err, appRegistrationNotFound)
	}
	out, err := s.bindingJSON(ctx, m, created)
	if err != nil {
		return nil, err
	}
	return api.CreateRotationBinding201JSONResponse(out), nil
}

// GetRotationBinding implements GET /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}.
func (s *Server) GetRotationBinding(ctx context.Context, req api.GetRotationBindingRequestObject) (api.GetRotationBindingResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	b, err := s.Bindings.Get(ctx, m, req.AppRegistrationId, req.BindingId)
	if err != nil {
		return bindingFailure(err, appRegistrationNotFound)
	}
	out, err := s.bindingJSON(ctx, m, b)
	if err != nil {
		return bindingFailure(err, appRegistrationNotFound)
	}
	return api.GetRotationBinding200JSONResponse(out), nil
}

// UpdateRotationBinding implements PUT /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}.
func (s *Server) UpdateRotationBinding(ctx context.Context, req api.UpdateRotationBindingRequestObject) (api.UpdateRotationBindingResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	b := req.Body
	updated, err := s.Bindings.Update(ctx, m, req.AppRegistrationId, req.BindingId,
		settingsFromJSON(b.RegisteredVaultId, b.VaultUri, b.KeyVaultSecretName, b.Schedule, b.ExtraRecipients, b.OverwriteExisting))
	if v, ok := errors.AsType[rotationpolicy.Violations](err); ok {
		return api.UpdateRotationBinding422JSONResponse{ValidationFailedJSONResponse: validationFailed("invalid_rotation_binding", v)}, nil
	}
	if isExtraAddressError(err) {
		return extraAddressFailure(err, m, appRegistrationNotFound)
	}
	if err != nil {
		return bindingFailure(err, appRegistrationNotFound)
	}
	out, err := s.bindingJSON(ctx, m, updated)
	if err != nil {
		return nil, err
	}
	return api.UpdateRotationBinding200JSONResponse(out), nil
}

// DeleteRotationBinding implements DELETE /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}.
func (s *Server) DeleteRotationBinding(ctx context.Context, req api.DeleteRotationBindingRequestObject) (api.DeleteRotationBindingResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	deleted, err := s.Bindings.Delete(ctx, m, req.AppRegistrationId, req.BindingId)
	switch {
	case err == nil:
		// As the audit entry counts them, so the two agree.
		return api.DeleteRotationBinding200JSONResponse{LeftInEntra: deleted.Kept.InEntra(), Exempt: deleted.Exempt}, nil
	case errors.Is(err, bindings.ErrBindingBusy):
		return apiError{status: http.StatusConflict, code: "rotation_in_progress", message: "Lookout is rotating this Rotation binding's client secret, " +
			"or cleaning up its superseded ones, right now, so nothing was deleted. Try again once it's done. A rotation can take several minutes, " +
			"as Lookout waits for Entra before it writes to Key Vault."}, nil
	case errors.Is(err, bindings.ErrNotClaimed):
		return apiError{status: http.StatusConflict, code: "not_claimed", message: "This app registration was released, or claimed by another " +
			"Team, so nothing was deleted: releasing it deletes its Rotation bindings. Reload the app registration."}, nil
	case errors.Is(err, tenancy.ErrForbidden):
		return apiError{status: http.StatusForbidden, code: "forbidden", message: "Only the Team owners of the Team that claims this " +
			"app registration, and Organization admins, can delete its Rotation bindings. Ask one of them."}, nil
	}
	return bindingFailure(err, appRegistrationNotFound)
}

// ForceRotation implements POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/rotate.
func (s *Server) ForceRotation(ctx context.Context, req api.ForceRotationRequestObject) (api.ForceRotationResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	now := req.Body != nil && req.Body.WriteNow != nil && *req.Body.WriteNow
	b, err := s.Bindings.RequestRotation(ctx, m, req.AppRegistrationId, req.BindingId, now)
	if err != nil {
		return bindingFailure(err, appRegistrationNotFound)
	}
	out, err := s.bindingJSON(ctx, m, b)
	if err != nil {
		return nil, err
	}
	return api.ForceRotation202JSONResponse(out), nil
}

// WriteRotationNow implements POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/write-now.
func (s *Server) WriteRotationNow(ctx context.Context, req api.WriteRotationNowRequestObject) (api.WriteRotationNowResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	b, err := s.Bindings.WriteNow(ctx, m, req.AppRegistrationId, req.BindingId)
	if err != nil {
		return bindingFailure(err, appRegistrationNotFound)
	}
	out, err := s.bindingJSON(ctx, m, b)
	if err != nil {
		return nil, err
	}
	return api.WriteRotationNow202JSONResponse(out), nil
}

// ForceCleanup implements POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/client-secrets/{keyId}/cleanup.
func (s *Server) ForceCleanup(ctx context.Context, req api.ForceCleanupRequestObject) (api.ForceCleanupResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	b, err := s.Bindings.ForceCleanup(ctx, m, req.AppRegistrationId, req.BindingId, req.KeyId, req.Body.ConfirmAppRegistrationName)
	if err != nil {
		return bindingFailure(err, appRegistrationNotFound)
	}
	out, err := s.bindingJSON(ctx, m, b)
	if err != nil {
		return nil, err
	}
	return api.ForceCleanup202JSONResponse(out), nil
}

// CleanUpExpiredClientSecrets implements POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/client-secrets/clean-up-expired.
func (s *Server) CleanUpExpiredClientSecrets(ctx context.Context, req api.CleanUpExpiredClientSecretsRequestObject) (api.CleanUpExpiredClientSecretsResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	res, err := s.Bindings.CleanUpExpired(ctx, m, req.AppRegistrationId, req.Body.KeyIds)
	if err != nil {
		return s.expiredCleanupFailure(ctx, req.AppRegistrationId, err)
	}
	out := api.ExpiredCleanupResult{Deleted: res.Deleted, Skipped: skippedJSON(res.Skipped), Failed: make([]api.ExpiredCleanupFailed, len(res.Failed)), Message: res.Message()}
	for i, f := range res.Failed {
		out.Failed[i] = api.ExpiredCleanupFailed{KeyId: f.KeyID, Message: f.Message}
	}
	return api.CleanUpExpiredClientSecrets200JSONResponse(out), nil
}

func skippedJSON(skipped []bindings.ExpiredSkipped) []api.ExpiredCleanupSkipped {
	out := make([]api.ExpiredCleanupSkipped, len(skipped))
	for i, k := range skipped {
		out[i] = api.ExpiredCleanupSkipped{KeyId: k.KeyID, Reason: api.ExpiredCleanupSkippedReason(k.Reason), Message: k.Reason.Message()}
	}
	return out
}

// expiredCleanupFailure is bindingFailure, in Clean up expired's own words
// where they differ: who may, what to do about an unclaimed app
// registration (D18), and Entra unreadable or gone.
func (s *Server) expiredCleanupFailure(ctx context.Context, appRegistrationID uuid.UUID, err error) (apiError, error) {
	if none, ok := errors.AsType[*bindings.NothingToCleanUpError](err); ok {
		return apiError{status: http.StatusConflict, code: "nothing_to_clean_up", message: none.Message()}, nil
	}
	if read, ok := errors.AsType[*bindings.ExpiredReadError](err); ok {
		s.Log.WarnContext(ctx, "Clean up expired couldn't read the app registration from Entra", "app_registration_id", appRegistrationID, "error", err)
		return apiError{status: http.StatusBadGateway, code: "graph_failed", message: read.Message()}, nil
	}
	switch {
	case errors.Is(err, bindings.ErrGoneFromEntra):
		return apiError{status: http.StatusConflict, code: "deleted_in_entra", message: bindings.ExpiredGoneMessage}, nil
	case errors.Is(err, bindings.ErrNotClaimed):
		return apiError{status: http.StatusConflict, code: "not_claimed",
			message: "Lookout cleans up expired client secrets once a Team has claimed the app registration. Claim it first."}, nil
	case errors.Is(err, bindings.ErrConnectionApp):
		return apiError{status: http.StatusConflict, code: "connection_app_registration",
			message: bindings.ExpiredConnectionAppMessage}, nil
	case errors.Is(err, bindings.ErrDeletedInEntra):
		return apiError{status: http.StatusConflict, code: "deleted_in_entra",
			message: bindings.ExpiredDeletedInEntraMessage}, nil
	case errors.Is(err, tenancy.ErrForbidden):
		return apiError{status: http.StatusForbidden, code: "forbidden",
			message: "Only the Team owners of the Team that claims this app registration, and Organization admins, can clean up its expired client secrets. Ask one of them."}, nil
	}
	if wm, ok := errors.AsType[*bindings.WriteModeError](err); ok {
		return apiError{status: http.StatusConflict, code: "no_write_access", message: bindings.ExpiredWriteModeAdvice(wm.Mode)}, nil
	}
	return bindingFailure(err, appRegistrationNotFound)
}

// RepairRotationBinding implements POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/repair.
func (s *Server) RepairRotationBinding(ctx context.Context, req api.RepairRotationBindingRequestObject) (api.RepairRotationBindingResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	b, err := s.Bindings.Repair(ctx, m, req.AppRegistrationId, req.BindingId, req.Body.ClientSecretId)
	if err != nil {
		return bindingFailure(err, appRegistrationNotFound)
	}
	out, err := s.bindingJSON(ctx, m, b)
	if err != nil {
		return nil, err
	}
	return api.RepairRotationBinding200JSONResponse(out), nil
}

// SetRotationBindingNote implements PUT /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/note.
func (s *Server) SetRotationBindingNote(ctx context.Context, req api.SetRotationBindingNoteRequestObject) (api.SetRotationBindingNoteResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	id := req.BindingId
	n, err := s.Notes.Save(ctx, m, notes.Target{AppRegistrationID: req.AppRegistrationId, BindingID: &id}, req.Body.Body, req.Body.Version)
	if err != nil {
		return noteFailure(err, bindingNotFound)
	}
	return api.SetRotationBindingNote200JSONResponse(noteJSON(n)), nil
}

func settingsFromJSON(registeredVault *uuid.UUID, vault *string, name string, schedule api.RotationSchedule, recipients *api.ExtraRecipients, overwrite *bool) bindings.Settings {
	s := bindings.Settings{RegisteredVaultID: registeredVault, VaultURI: vault, KeyVaultSecretName: name, Schedule: scheduleFromJSON(schedule)}
	if recipients != nil {
		s.ExtraRecipients = *recipients
	}
	if overwrite != nil {
		s.OverwriteExisting = *overwrite
	}
	return s
}

// unverifiedWarning is a binding's warning until a rotation has written to
// its vault and Key Vault secret name.
const unverifiedWarning = "Lookout hasn't written to this Key Vault secret yet. The pre-check proved it can reach the vault and read the secret's versions, but only a write proves it may write: that's verified at the first rotation."

// reverifyWarning is its warning when a rotation has, but not since an
// Organization admin changed its Registered vault's connection, which it
// doesn't name: its Team sees it.
//
// Only those who may see which vault it's on are told so.
const reverifyWarning = "Lookout hasn't written to this Key Vault secret since an Organization admin changed how it reaches the vault. A test proved it can reach the vault and read it, but only a write proves it may write: that's verified at the next rotation."

// bindingWarning is a binding's warning, or nil.
func bindingWarning(b bindings.Binding) *string {
	w := unverifiedWarning
	switch {
	case !b.SeesVault:
		// Whether it's verified since it moved, or since its connection
		// changed, can tell that it's on a Registered vault. That it has
		// never rotated can't.
		if b.LastRotatedAt != nil {
			return nil
		}
	case b.VaultVerified():
		return nil
	case b.VaultVerifiedAt != nil:
		w = reverifyWarning
	}
	return &w
}

// keyVaultSecretWritten is whether a recorded rotation wrote the binding's
// current client secret to its Key Vault secret since it was created or last
// moved (Binding.KeyVaultSecretWritten), as the audit entry of its deletion
// records it, for whoever may see which Registered vault it's on. For anyone else it's whether it has ever rotated, as Warning
// is: a move clears the other, so it would tell a move onto a Registered
// vault at the vault URI the binding had.
func keyVaultSecretWritten(b bindings.Binding) bool {
	if !b.SeesVault {
		return b.LastRotatedAt != nil
	}
	return b.KeyVaultSecretWritten()
}

// bindingJSON is a binding with its Note.
func (s *Server) bindingJSON(ctx context.Context, m tenancy.Membership, b bindings.Binding) (api.RotationBinding, error) {
	list, err := s.Notes.List(ctx, m, b.AppRegistrationID)
	if err != nil {
		return api.RotationBinding{}, err
	}
	return bindingWithNote(b, bindingNotes(list)), nil
}

// bindingNotes are the Notes on Rotation bindings among list, by binding.
func bindingNotes(list []notes.Note) map[uuid.UUID]notes.Note {
	out := map[uuid.UUID]notes.Note{}
	for _, n := range list {
		if n.BindingID != nil {
			out[*n.BindingID] = n
		}
	}
	return out
}

func bindingWithNote(b bindings.Binding, notesByBinding map[uuid.UUID]notes.Note) api.RotationBinding {
	out := api.RotationBinding{
		Id:                        b.ID,
		AppRegistrationId:         b.AppRegistrationID,
		VaultUri:                  b.VaultUri,
		KeyVaultSecretName:        b.KeyVaultSecretName,
		Schedule:                  scheduleJSON(b.Schedule()),
		Defaults:                  bindingDefaultsJSON(b.Defaults, b.MaxLifetimeDays),
		InvalidReason:             invalidReason(b.Invalid),
		ExtraRecipients:           b.ExtraRecipients,
		State:                     api.BindingState(b.State),
		FailingSince:              b.FailingSince,
		BrokenAt:                  b.BrokenAt,
		PausedAt:                  b.PausedAt,
		ConsecutiveFailures:       int(b.ConsecutiveFailures),
		LastError:                 b.LastError,
		LastAttemptAt:             b.LastAttemptAt,
		LastRotatedAt:             b.LastRotatedAt,
		RotationQueued:            b.RotationRequestedAt != nil,
		SupersededClientSecrets:   make([]api.ManagedClientSecret, len(b.Superseded)),
		Note:                      noteJSON(notesByBinding[b.ID]),
		CreatedAt:                 b.CreatedAt,
		UpdatedAt:                 b.UpdatedAt,
		AwaitingFirstClientSecret: b.AwaitingFirst(),
		InterruptedClientSecrets:  b.Interrupted,
		PendingClientSecrets:      b.Pending,
		KeyVaultSecretWritten:     keyVaultSecretWritten(b),
	}
	if out.ExtraRecipients == nil {
		out.ExtraRecipients = []string{}
	}
	out.BlockedExtraRecipients = b.BlockedRecipients
	if out.BlockedExtraRecipients == nil {
		out.BlockedExtraRecipients = []string{}
	}
	if v := b.RegisteredVault; v != nil {
		out.RegisteredVault = &api.BindingRegisteredVault{Id: v.ID, Name: v.Name}
	}
	out.Warning = bindingWarning(b)
	out.CurrentClientSecret = currentJSON(b.Current)
	out.Rotation = rotationJSON(b.Rotation)
	for i, cs := range b.Superseded {
		out.SupersededClientSecrets[i] = managedJSON(cs)
	}
	return out
}

// scheduleJSON is a binding's Rotation schedule as the API answers it.
func scheduleJSON(s rotationpolicy.Schedule) api.RotationSchedule {
	return api.RotationSchedule{
		LifetimeDays: s.LifetimeDays, RotationThresholdDays: s.RotationThresholdDays, HeadsUpOffsetDays: s.HeadsUpOffsetDays,
		DeletionWarningOffsetDays: s.DeletionWarningOffsetDays, GracePeriodDays: s.GracePeriodDays,
	}
}

func scheduleFromJSON(s api.RotationSchedule) rotationpolicy.Schedule {
	return rotationpolicy.Schedule{
		LifetimeDays: s.LifetimeDays, RotationThresholdDays: s.RotationThresholdDays, HeadsUpOffsetDays: s.HeadsUpOffsetDays,
		DeletionWarningOffsetDays: s.DeletionWarningOffsetDays, GracePeriodDays: s.GracePeriodDays,
	}
}

// invalidReason is why a binding can't rotate with its values. It's nil if it
// can.
func invalidReason(v rotationpolicy.Violations) *string {
	if len(v) == 0 {
		return nil
	}
	reason := v.Error()
	return &reason
}

// bindingDefaultsJSON are d, what a new binding of a Team would start with,
// and maxLifetime, the longest Lifetime it may choose.
func bindingDefaultsJSON(d rotationpolicy.Values, maxLifetime int) api.BindingDefaults {
	one := func(v rotationpolicy.Value) api.BindingDefault {
		out := api.BindingDefault{Days: v.Days}
		if v.LockedBy != rotationpolicy.LockedByNobody {
			by := api.BindingDefaultLockedBy(v.LockedBy)
			out.LockedBy = &by
		}
		return out
	}
	return api.BindingDefaults{
		LifetimeDays: one(d.Lifetime), RotationThresholdDays: one(d.RotationThreshold), HeadsUpOffsetDays: one(d.HeadsUpOffset),
		DeletionWarningOffsetDays: one(d.DeletionWarningOffset), GracePeriodDays: one(d.GracePeriod), MaxLifetimeDays: maxLifetime,
	}
}

// currentJSON is a binding's current client secret. It's nil if it has none.
func currentJSON(cs *bindings.ManagedClientSecret) *api.ManagedClientSecret {
	if cs == nil {
		return nil
	}
	out := managedJSON(*cs)
	return &out
}

// rotationJSON is a rotation in progress. It's nil if there isn't one.
func rotationJSON(r *bindings.RotationInProgress) *api.RotationInProgress {
	if r == nil {
		return nil
	}
	out := &api.RotationInProgress{StartedAt: r.StartedAt, CreatedAt: r.CreatedAt, WritesAt: r.WritesAt}
	if w := r.WriteNow; w != nil {
		out.WriteNow = &api.WriteNowRequest{At: w.At}
		if w.By != nil {
			out.WriteNow.By = &api.AccountName{Id: w.By.ID, DisplayName: w.By.Name}
		}
	}
	return out
}

func managedJSON(cs bindings.ManagedClientSecret) api.ManagedClientSecret {
	return api.ManagedClientSecret{
		KeyId: cs.KeyID, ClientSecretId: cs.ClientSecretID, DisplayName: cs.DisplayName, Hint: cs.Hint,
		EndAt: cs.EndAt, AddedAt: cs.AddedAt, SupersededAt: cs.SupersededAt, CleanupAt: cs.CleanupAt,
		CleanupQueued: cs.CleanupRequestedAt != nil, CleanupError: cs.CleanupError,
		InterruptedRotation: cs.Interrupted,
	}
}

// vaultCheckFailed refuses to save something whose check of the vault found
// problem. advice says what to do.
func vaultCheckFailed(problem azure.KeyVaultProblem, advice string) apiError {
	code := map[azure.KeyVaultProblem]string{
		azure.KeyVaultUnreachable:   "key_vault_unreachable",
		azure.KeyVaultFirewall:      "key_vault_firewall",
		azure.KeyVaultForbidden:     "key_vault_forbidden",
		azure.KeyVaultConnection:    "key_vault_connection",
		azure.KeyVaultWrongTenant:   "key_vault_wrong_tenant",
		azure.KeyVaultDeletedSecret: "key_vault_deleted_secret",
	}[problem]
	if code == "" {
		code = "key_vault_failed"
	}
	return apiError{status: http.StatusBadGateway, code: code,
		message: "Lookout checked the vault before saving, and the check failed. " + advice}
}

// invalidVaultURI refuses a vault URI, for err, azure.ErrInvalidVaultURI.
func invalidVaultURI(err error) apiError {
	return apiError{status: http.StatusBadRequest, code: "invalid_vault_uri", message: fmt.Sprintf(
		"The vault URI can't be used: %v. Enter the vault's URI from its Overview page, such as https://contoso-prod.vault.azure.net/.", err)}
}

// bindingFailure turns an error from package bindings into its error
// response. notFound explains a tenancy.ErrNotFound.
func bindingFailure(err error, notFound string) (apiError, error) {
	if pre, ok := errors.AsType[*bindings.PrecheckError](err); ok {
		return vaultCheckFailed(pre.KeyVault.Problem, pre.Advice()), nil
	}
	if unreadable, ok := errors.AsType[*bindings.ConnectionUnreadableError](err); ok {
		return apiError{status: http.StatusBadGateway, code: "key_vault_connection", message: unreadable.Advice()}, nil
	}
	if inUse, ok := errors.AsType[*bindings.SecretInUseError](err); ok {
		// AppID is an application ID or "", never the tag's text.
		if inUse.AppID == "" {
			return apiError{status: http.StatusConflict, code: "key_vault_secret_in_use", message: "This Key Vault secret's latest version has a " +
				azure.TagAppID + " tag that isn't an application ID, so Lookout can't tell whose client secret it holds. Binding it here could " +
				"overwrite another app's credential: choose another Key Vault secret name, or, once nothing else uses this one, set the tag to " +
				"this app registration's application ID."}, nil
		}
		return apiError{status: http.StatusConflict, code: "key_vault_secret_in_use", message: "This Key Vault secret holds the client secret of " +
			"another app registration (application ID " + inUse.AppID + "), which Lookout rotates into it. Binding it here would overwrite " +
			"that app's credential: choose another Key Vault secret name."}, nil
	}
	if no, ok := errors.AsType[*bindings.VaultNotAvailableError](err); ok {
		// One answer for every vault the Team can't bind to, so it tells
		// nothing of those it can't see.
		return apiError{status: http.StatusForbidden, code: "vault_not_available",
			message: no.Team + " can't bind to this vault. Ask an Organization admin."}, nil
	}
	if no, ok := errors.AsType[*bindings.UnregisteredNotAllowedError](err); ok {
		// The same whether or not the vault is registered.
		return apiError{status: http.StatusForbidden, code: "unregistered_vaults_not_allowed", message: fmt.Sprintf(
			"%s only allows Rotation bindings to be created on, or moved to, Registered vaults shared with the Team. "+
				"Choose one shared with %s, or ask an Organization admin to register this vault or share it.", no.Organization, no.Team)}, nil
	}
	if locked, ok := errors.AsType[*bindings.VaultLockedByTeamError](err); ok {
		return apiError{status: http.StatusConflict, code: "vault_locked_by_team", message: fmt.Sprintf(
			"The %s Team's defaults Lock the Key Vault to %s: every new or moved Rotation binding of the Team writes there. "+
				"Choose it, or ask a Team owner to unlock it on the Team's Defaults tab.", locked.Team, locked.Vault)}, nil
	}
	if wm, ok := errors.AsType[*bindings.WriteModeError](err); ok {
		return apiError{status: http.StatusConflict, code: "no_write_access", message: bindings.WriteModeAdvice(wm.Mode)}, nil
	}
	switch {
	case errors.Is(err, bindings.ErrVaultNotAllowed):
		return apiError{status: http.StatusBadRequest, code: "invalid_vault_uri", message: "Lookout no longer allows this vault's URI. " +
			"Ask whoever runs Lookout to check " + config.EnvKeyVaultSuffixes + ", or choose another vault."}, nil
	case errors.Is(err, bindings.ErrInvalidVault):
		return apiError{status: http.StatusBadRequest, code: "invalid_vault",
			message: "Name the vault once: send registeredVaultId for a Registered vault, or vaultUri for another, and not both."}, nil
	case errors.Is(err, bindings.ErrInvalidVaultURI):
		return invalidVaultURI(err), nil
	case errors.Is(err, bindings.ErrInvalidSecretName):
		return apiError{status: http.StatusBadRequest, code: "invalid_key_vault_secret_name",
			message: "The Key Vault secret name can't be used: Key Vault allows 1 to 127 letters, digits and hyphens. Change the name, such as contoso-payroll-api-client-secret."}, nil
	case errors.Is(err, bindings.ErrInvalidExtraRecipients):
		return apiError{status: http.StatusBadRequest, code: "invalid_extra_recipients", message: fmt.Sprintf(
			"The extra addresses can't be saved: %v. Enter one email address for each.", err)}, nil
	case errors.Is(err, bindings.ErrInvalidStart):
		return apiError{status: http.StatusBadRequest, code: "invalid_start", message: fmt.Sprintf(
			"The Rotation binding can't start like this: %v. Send startFrom new, with no clientSecretId or adoptCurrentValue, to start with a new client secret, "+
				"or a clientSecretId to start from one of the app registration's.", strings.TrimPrefix(err.Error(), bindings.ErrInvalidStart.Error()+": "))}, nil
	case errors.Is(err, bindings.ErrInvalidNote):
		return badRequest(fmt.Sprintf("The Note can't be saved: %v. Notes are Markdown of up to %d characters.", err, notes.MaxLength)), nil
	case errors.Is(err, tenancy.ErrForbidden):
		return apiError{status: http.StatusForbidden, code: "forbidden",
			message: "Only the Team owners of the Team that claims this app registration, and Organization admins, can configure its rotation. Ask one of them."}, nil
	}
	for _, k := range []struct {
		err     error
		status  int
		code    string
		message string
	}{
		{bindings.ErrNotClaimed, http.StatusConflict, "not_claimed", "Claim this app registration for a Team before binding its client secrets to a Key Vault: only the claiming Team's owners and Organization admins configure rotation. If it was just released or claimed by another Team, reload it."},
		{bindings.ErrConnectionApp, http.StatusConflict, "connection_app_registration", "This is the app registration of an Entra connection, the Mail connection or a Key Vault connection. Lookout keeps its client secret for itself, so it can't be bound to a Key Vault."},
		{bindings.ErrDeletedInEntra, http.StatusConflict, "deleted_in_entra", "This app registration was deleted in Entra, so Lookout can't create client secrets on it. Restore it in Entra within 30 days of its deletion, refresh it, then try again."},
		{bindings.ErrBindingNotFound, http.StatusNotFound, "binding_not_found", bindingNotFound},
		{bindings.ErrClientSecretNotFound, http.StatusNotFound, "client_secret_not_found", "This app registration has no client secret with this ID. It may have been removed in Entra since; reload the app registration and choose another."},
		{bindings.ErrAlreadyManaged, http.StatusConflict, "client_secret_managed", "This client secret already belongs to a Rotation binding. Choose an unmanaged client secret, or edit that binding instead."},
		{bindings.ErrVaultSecretTaken, http.StatusConflict, "key_vault_secret_taken", "Another Rotation binding in this Organization already writes this Key Vault secret in this vault. Choose another Key Vault secret name, or another vault."},
		{bindings.ErrVaultSecretExists, http.StatusConflict, "key_vault_secret_exists", "This Key Vault secret already exists, and Lookout didn't write it. Its rotations will overwrite it: if whatever reads it should get this app registration's client secret, confirm that it may be overwritten and save again. Otherwise choose another Key Vault secret name."},
		{bindings.ErrCleanupCurrent, http.StatusConflict, "client_secret_current", "This is the Rotation binding's current client secret, the one in its Key Vault secret, so it can't be cleaned up. Force a rotation first: it becomes superseded, and can be cleaned up then."},
		{bindings.ErrCleanupPending, http.StatusConflict, "client_secret_pending", "A rotation of this Rotation binding created this client secret and hasn't written it to Key Vault and recorded it yet, so it can't be cleaned up. Try again once the rotation is done."},
		{bindings.ErrNotSuperseded, http.StatusNotFound, "client_secret_not_found", "This Rotation binding has no superseded client secret with this key ID. It may have been cleaned up already; reload the app registration."},
		{bindings.ErrAppNameMismatch, http.StatusBadRequest, "app_registration_name_mismatch", "Type the app registration's name exactly as it's shown to confirm deleting the client secret."},
		{bindings.ErrBindingPaused, http.StatusConflict, "binding_paused", "This Rotation binding is paused because its app registration was deleted in Entra. Restore the app registration in Entra within 30 days of its deletion; the binding resumes at the next sync."},
		{bindings.ErrNotWaiting, http.StatusConflict, "not_waiting", "This rotation isn't waiting any more: it's writing the client secret now, or isn't running."},
		{bindings.ErrNotBroken, http.StatusConflict, "binding_not_broken", "This Rotation binding isn't broken: its current client secret is still in Entra, so there's nothing to repair. Reload the app registration."},
		{bindings.ErrBindingBusy, http.StatusConflict, "rotation_in_progress", "Lookout is rotating this Rotation binding's client secret, or cleaning up its superseded ones, right now. Try again in a minute."},
		{bindings.ErrBindingChanged, http.StatusConflict, "binding_changed", "Someone changed this Rotation binding's vault or Key Vault secret name while you were editing it. Reload it, check it, and save again."},
		{bindings.ErrVaultChanged, http.StatusConflict, "binding_changed", "How Lookout reaches this vault changed while Lookout was checking it, so nothing was saved. Check the vault, and save again."},
	} {
		if errors.Is(err, k.err) {
			return apiError{status: k.status, code: k.code, message: k.message}, nil
		}
	}
	return failure(err, notFound)
}

func (e apiError) VisitCreateRotationBindingResponse(w http.ResponseWriter) error  { return e.visit(w) }
func (e apiError) VisitGetRotationBindingResponse(w http.ResponseWriter) error     { return e.visit(w) }
func (e apiError) VisitUpdateRotationBindingResponse(w http.ResponseWriter) error  { return e.visit(w) }
func (e apiError) VisitForceRotationResponse(w http.ResponseWriter) error          { return e.visit(w) }
func (e apiError) VisitWriteRotationNowResponse(w http.ResponseWriter) error       { return e.visit(w) }
func (e apiError) VisitSetRotationBindingNoteResponse(w http.ResponseWriter) error { return e.visit(w) }
func (e apiError) VisitForceCleanupResponse(w http.ResponseWriter) error           { return e.visit(w) }
func (e apiError) VisitRepairRotationBindingResponse(w http.ResponseWriter) error  { return e.visit(w) }
func (e apiError) VisitCleanUpExpiredClientSecretsResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
func (e apiError) VisitDeleteRotationBindingResponse(w http.ResponseWriter) error { return e.visit(w) }
