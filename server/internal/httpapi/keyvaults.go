package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/keyvaults"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
	"github.com/JoshSLawrence/lookout-v3/server/internal/vaultcreds"
)

// The Registered vault handlers, and those of the Organization's setting for
// unregistered vaults. Only Organization admins reach them
// (authorize), and package keyvaults checks so again: they may name a
// vault's connection. The exception is ListTeamKeyVaults, which names none.

const noTeamKeyVaults = "Only this Team's members and Organization admins can see the Key Vaults shared with it. " +
	"Ask one of its Team owners to add you to the Team."

const keyVaultNotFound = "This Organization has no Registered vault with this ID. Reload the list of Key Vaults."

// ListRegisteredVaults implements GET /api/v1/orgs/{orgSlug}/key-vaults.
func (s *Server) ListRegisteredVaults(ctx context.Context, _ api.ListRegisteredVaultsRequestObject) (api.ListRegisteredVaultsResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	vaults, err := s.KeyVaults.List(ctx, m)
	if err != nil {
		return keyVaultFailure(err)
	}
	out := api.RegisteredVaultList{Vaults: make([]api.RegisteredVault, len(vaults))}
	for i, v := range vaults {
		out.Vaults[i] = s.registeredVaultJSON(v)
	}
	return api.ListRegisteredVaults200JSONResponse(out), nil
}

// RegisterKeyVault implements POST /api/v1/orgs/{orgSlug}/key-vaults.
func (s *Server) RegisterKeyVault(ctx context.Context, req api.RegisterKeyVaultRequestObject) (api.RegisterKeyVaultResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	b := req.Body
	connection, ok := connectionFromJSON(b.Connection)
	if !ok {
		return badRequest(badConnection), nil
	}
	v, err := s.KeyVaults.Register(ctx, m, keyvaults.Registration{
		Name: b.Name, VaultURI: b.VaultUri, Connection: connection, Sharing: sharingFromJSON(b.Sharing),
	})
	if err != nil {
		return keyVaultFailure(err)
	}
	return api.RegisterKeyVault201JSONResponse(s.registeredVaultJSON(v)), nil
}

// GetRegisteredVault implements GET /api/v1/orgs/{orgSlug}/key-vaults/{vaultId}.
func (s *Server) GetRegisteredVault(ctx context.Context, req api.GetRegisteredVaultRequestObject) (api.GetRegisteredVaultResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	d, err := s.KeyVaults.Get(ctx, m, req.VaultId)
	if err != nil {
		return keyVaultFailure(err)
	}
	out := api.RegisteredVaultDetail{
		Vault:        s.registeredVaultJSON(d.Vault),
		TeamBindings: make([]api.RegisteredVaultTeamBindings, len(d.TeamBindings)),
		TeamDefaults: make([]api.RegisteredVaultTeamDefault, len(d.TeamDefaults)),
	}
	for i, t := range d.TeamDefaults {
		out.TeamDefaults[i] = api.RegisteredVaultTeamDefault{TeamId: t.TeamID, Team: t.Team, Locked: t.Locked}
	}
	for i, t := range d.TeamBindings {
		out.TeamBindings[i] = api.RegisteredVaultTeamBindings{TeamId: t.TeamID, TeamName: t.TeamName, Bindings: int(t.Bindings)}
	}
	return api.GetRegisteredVault200JSONResponse(out), nil
}

// ListRegisteredVaultBindings implements GET /api/v1/orgs/{orgSlug}/key-vaults/{vaultId}/bindings.
func (s *Server) ListRegisteredVaultBindings(ctx context.Context, req api.ListRegisteredVaultBindingsRequestObject) (api.ListRegisteredVaultBindingsResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	list, err := s.KeyVaults.Bindings(ctx, m, req.VaultId, keyVaultPage(req.Params.Limit, req.Params.Cursor))
	if err != nil {
		return keyVaultFailure(err)
	}
	out := api.RegisteredVaultBindingList{Bindings: make([]api.RegisteredVaultBinding, len(list.Bindings)), Total: int(list.Total)}
	if list.Next != "" {
		out.NextCursor = &list.Next
	}
	ids := make([]uuid.UUID, len(list.Bindings))
	for i, b := range list.Bindings {
		ids[i] = b.ID
	}
	schedules, err := s.Bindings.Schedules(ctx, m, ids)
	if err != nil {
		return keyVaultFailure(err)
	}
	for i, b := range list.Bindings {
		sched := schedules[b.ID]
		out.Bindings[i] = api.RegisteredVaultBinding{
			Id: b.ID, AppRegistrationId: b.AppRegistrationID, AppRegistrationName: b.AppRegistrationName,
			EntraTenantId: b.EntraTenantID, EntraTenantName: b.EntraTenantName, TeamId: b.TeamID, TeamName: b.TeamName,
			KeyVaultSecretName: b.KeyVaultSecretName, State: api.BindingState(b.State), Registered: b.Registered,
			FailingSince: sched.FailingSince, ConsecutiveFailures: sched.ConsecutiveFailures, RotationQueued: sched.RotationQueued,
			Rotation: rotationJSON(sched.Rotation), Schedule: scheduleJSON(sched.Values), InvalidReason: invalidReason(sched.Invalid), CurrentClientSecret: currentJSON(sched.Current),
		}
	}
	return api.ListRegisteredVaultBindings200JSONResponse(out), nil
}

// keyVaultPage is the page a Key Vaults list asks for: the first, of
// keyvaults.DefaultLimit rows, unless it says.
func keyVaultPage(limit *int, cursor *string) keyvaults.Page {
	p := keyvaults.Page{Limit: keyvaults.DefaultLimit}
	if limit != nil {
		p.Limit = *limit
	}
	if cursor != nil {
		p.After = *cursor
	}
	return p
}

// UpdateRegisteredVault implements PATCH /api/v1/orgs/{orgSlug}/key-vaults/{vaultId}.
func (s *Server) UpdateRegisteredVault(ctx context.Context, req api.UpdateRegisteredVaultRequestObject) (api.UpdateRegisteredVaultResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	b := req.Body
	u := keyvaults.Update{Version: b.Version, Name: b.Name}
	if b.Connection != nil {
		connection, ok := connectionFromJSON(*b.Connection)
		if !ok {
			return badRequest(badConnection), nil
		}
		u.Connection = &connection
	}
	if b.Sharing != nil {
		sharing := sharingFromJSON(*b.Sharing)
		u.Sharing = &sharing
	}
	v, err := s.KeyVaults.Update(ctx, m, req.VaultId, u)
	if err != nil {
		return keyVaultFailure(err)
	}
	return api.UpdateRegisteredVault200JSONResponse(s.registeredVaultJSON(v)), nil
}

// RemoveRegisteredVault implements DELETE /api/v1/orgs/{orgSlug}/key-vaults/{vaultId}.
func (s *Server) RemoveRegisteredVault(ctx context.Context, req api.RemoveRegisteredVaultRequestObject) (api.RemoveRegisteredVaultResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.KeyVaults.Remove(ctx, m, req.VaultId, req.Params.Confirm); err != nil {
		return keyVaultFailure(err)
	}
	return api.RemoveRegisteredVault204Response{}, nil
}

// TestRegisteredVault implements POST /api/v1/orgs/{orgSlug}/key-vaults/{vaultId}/test.
func (s *Server) TestRegisteredVault(ctx context.Context, req api.TestRegisteredVaultRequestObject) (api.TestRegisteredVaultResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	res, err := s.KeyVaults.Test(ctx, m, req.VaultId)
	if err != nil {
		return keyVaultFailure(err)
	}
	return api.TestRegisteredVault200JSONResponse(vaultTestJSON(res)), nil
}

// ListTeamKeyVaults implements GET /api/v1/orgs/{orgSlug}/teams/{teamId}/key-vaults.
func (s *Server) ListTeamKeyVaults(ctx context.Context, req api.ListTeamKeyVaultsRequestObject) (api.ListTeamKeyVaultsResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	vaults, err := s.KeyVaults.SharedWith(ctx, m, req.TeamId)
	if errors.Is(err, tenancy.ErrTeamMemberRequired) {
		return apiError{status: http.StatusForbidden, code: "team_member_required", message: noTeamKeyVaults}, nil
	}
	if err != nil {
		return failure(err, teamNotFound)
	}
	out := api.TeamKeyVaultList{
		Vaults: make([]api.TeamKeyVault, len(vaults.Shared)), UnregisteredVaultsAllowed: vaults.UnregisteredAllowed,
		DefaultVault: teamDefaultVaultJSON(vaults.Default), VaultLocked: vaults.DefaultLocked,
	}
	for i, v := range vaults.Shared {
		out.Vaults[i] = api.TeamKeyVault{Id: v.ID, Name: v.Name, VaultUri: v.VaultURI, AllTeams: v.AllTeams}
	}
	return api.ListTeamKeyVaults200JSONResponse(out), nil
}

// GetKeyVaultSettings implements GET /api/v1/orgs/{orgSlug}/key-vault-settings.
func (s *Server) GetKeyVaultSettings(ctx context.Context, _ api.GetKeyVaultSettingsRequestObject) (api.GetKeyVaultSettingsResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	v, err := s.KeyVaults.Settings(ctx, m)
	if err != nil {
		return keyVaultFailure(err)
	}
	return api.GetKeyVaultSettings200JSONResponse(keyVaultSettingsJSON(v)), nil
}

// UpdateKeyVaultSettings implements PATCH /api/v1/orgs/{orgSlug}/key-vault-settings.
func (s *Server) UpdateKeyVaultSettings(ctx context.Context, req api.UpdateKeyVaultSettingsRequestObject) (api.UpdateKeyVaultSettingsResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	b := req.Body
	u := keyvaults.SettingsUpdate{Version: b.Version, UnregisteredAllowed: b.UnregisteredVaults == api.UnregisteredVaultsAllowed}
	if !b.UnregisteredVaults.Valid() {
		return badRequest("unregisteredVaults must be allowed or registered_only. Check it against openapi.yaml."), nil
	}
	if c := b.UnregisteredVaultConnection; c != nil {
		connection, ok := connectionFromJSON(*c)
		if !ok {
			return badRequest(badConnection), nil
		}
		u.Connection = &connection
	}
	v, err := s.KeyVaults.UpdateSettings(ctx, m, u)
	if err != nil {
		return keyVaultFailure(err)
	}
	return api.UpdateKeyVaultSettings200JSONResponse(keyVaultSettingsJSON(v)), nil
}

// ListUnregisteredVaults implements GET /api/v1/orgs/{orgSlug}/unregistered-vaults.
func (s *Server) ListUnregisteredVaults(ctx context.Context, req api.ListUnregisteredVaultsRequestObject) (api.ListUnregisteredVaultsResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	list, err := s.KeyVaults.Unregistered(ctx, m, keyVaultPage(req.Params.Limit, req.Params.Cursor))
	if err != nil {
		return keyVaultFailure(err)
	}
	out := api.UnregisteredVaultList{
		Vaults: make([]api.UnregisteredVault, len(list.Vaults)), Total: int(list.Total), BindingsTotal: int(list.TotalBindings),
	}
	if list.Next != "" {
		out.NextCursor = &list.Next
	}
	for i, v := range list.Vaults {
		j := api.UnregisteredVault{
			VaultUri: v.VaultURI, Bindings: int(v.Bindings),
			Connections: make([]api.VaultConnection, len(v.Connections)), Teams: make([]api.RegisteredVaultTeam, len(v.Teams)),
		}
		if v.Registered != nil {
			j.RegisteredVault = &api.BindingRegisteredVault{Id: v.Registered.ID, Name: v.Registered.Name}
		}
		for k, c := range v.Connections {
			j.Connections[k] = vaultConnectionJSON(c)
		}
		for k, t := range v.Teams {
			j.Teams[k] = api.RegisteredVaultTeam{Id: t.ID, Name: t.Name}
		}
		out.Vaults[i] = j
	}
	return api.ListUnregisteredVaults200JSONResponse(out), nil
}

func keyVaultSettingsJSON(v keyvaults.SettingsView) api.KeyVaultSettings {
	out := api.KeyVaultSettings{
		UnregisteredVaults: api.UnregisteredVaultsRegisteredOnly, Version: v.Version, UnregisteredBindingCount: int(v.Bindings),
		TeamDefaultVaultUris: make([]api.TeamDefaultVaultUri, len(v.TeamDefaults)),
	}
	for i, t := range v.TeamDefaults {
		out.TeamDefaultVaultUris[i] = api.TeamDefaultVaultUri{TeamId: t.TeamID, Team: t.Team, VaultUri: t.VaultURI, Locked: t.Locked}
	}
	if v.UnregisteredAllowed {
		out.UnregisteredVaults = api.UnregisteredVaultsAllowed
	}
	if v.Connection != nil {
		c := vaultConnectionJSON(*v.Connection)
		out.UnregisteredVaultConnection = &c
	}
	return out
}

func vaultConnectionJSON(c keyvaults.SettingsConnection) api.VaultConnection {
	return api.VaultConnection{Kind: api.VaultConnectionKind(c.Kind), Id: c.ID, EntraTenantId: c.TenantID, DisplayName: c.DisplayName}
}

const badConnection = "A connection's kind must be entra or key_vault. Check it against openapi.yaml."

// connectionFromJSON is the connection c names, unless it's of no kind.
func connectionFromJSON(c api.VaultConnectionRef) (vaultcreds.Ref, bool) {
	switch c.Kind {
	case api.VaultConnectionKindEntra:
		return vaultcreds.EntraRef(c.Id), true
	case api.VaultConnectionKindKeyVault:
		return vaultcreds.KeyVaultRef(c.Id), true
	}
	return vaultcreds.Ref{}, false
}

func sharingFromJSON(sh api.SetRegisteredVaultSharing) keyvaults.Sharing {
	out := keyvaults.Sharing{AllTeams: sh.AllTeams}
	if sh.TeamIds != nil {
		out.Teams = *sh.TeamIds
	}
	return out
}

func (s *Server) registeredVaultJSON(v keyvaults.Vault) api.RegisteredVault {
	out := api.RegisteredVault{
		Id:       v.ID,
		Version:  int(v.Version),
		Name:     v.Name,
		VaultUri: v.VaultUri,
		Connection: api.RegisteredVaultConnection{
			Kind: api.VaultConnectionKind(v.Connection.Kind), Id: v.Connection.ID, EntraTenantId: v.Connection.TenantID,
			DisplayName: v.Connection.DisplayName, ClientId: v.Connection.ClientID,
		},
		Sharing:                  api.RegisteredVaultSharing{AllTeams: v.SharedWithAllTeams, Teams: make([]api.RegisteredVaultTeam, len(v.Teams))},
		BindingCount:             int(v.Bindings),
		FailingBindingCount:      int(v.Failing),
		UnregisteredBindingCount: int(v.Unregistered),
		LastWrittenAt:            v.LastWrittenAt,
		CreatedAt:                v.CreatedAt,
	}
	for i, t := range v.Teams {
		out.Sharing.Teams[i] = api.RegisteredVaultTeam{Id: t.ID, Name: t.Name}
	}
	state := v.State()
	out.Health, out.FailingSince = api.VaultHealth(state.Health(s.KeyVaults.Now())), state.FailingSince()
	if last := v.LastTest(); last != nil {
		test := vaultTestJSON(*last)
		out.LastTest = &test
	}
	return out
}

func vaultTestJSON(res keyvaults.TestResult) api.RegisteredVaultTest {
	out := api.RegisteredVaultTest{Ok: res.OK, Message: res.Message, TestedAt: res.TestedAt}
	if !res.OK {
		p := api.RegisteredVaultProblem(res.Problem)
		out.Problem = &p
	}
	return out
}

// keyVaultFailure turns an error from package keyvaults into its error
// response.
func keyVaultFailure(err error) (apiError, error) {
	if check, ok := errors.AsType[*keyvaults.CheckError](err); ok {
		if check.Problem == keyvaults.ProblemClientSecretUnreadable {
			return apiError{status: http.StatusBadGateway, code: "key_vault_connection",
				message: "Lookout couldn't check the vault before saving. " + check.Advice}, nil
		}
		return vaultCheckFailed(check.Problem, check.Advice), nil
	}
	if inUse, ok := errors.AsType[*keyvaults.InUseError](err); ok {
		return apiError{status: http.StatusConflict, code: "key_vault_in_use", message: vaultInUseMessage(inUse.Teams)}, nil
	}
	if limited, ok := errors.AsType[*keyvaults.RateLimitedError](err); ok {
		wait := int(limited.RetryAfter.Seconds()) + 1
		return apiError{status: http.StatusTooManyRequests, code: "rate_limited",
			message: fmt.Sprintf("Test vault runs at most once every %d seconds per vault. Try again in %d seconds.",
				int(keyvaults.TestInterval.Seconds()), wait),
			retryAfter: wait}, nil
	}
	if errors.Is(err, keyvaults.ErrVaultNotAllowed) {
		return apiError{status: http.StatusBadRequest, code: "invalid_vault_uri", message: keyvaults.NotAllowedAdvice}, nil
	}
	if errors.Is(err, keyvaults.ErrInvalidVaultURI) {
		return invalidVaultURI(err), nil
	}
	for _, k := range []struct {
		err     error
		status  int
		code    string
		message string
	}{
		{keyvaults.ErrInvalidName, http.StatusBadRequest, "invalid_key_vault_name", fmt.Sprintf("Give the Registered vault a name of 1 to %d characters.", keyvaults.MaxNameLength)},
		{keyvaults.ErrNameTaken, http.StatusConflict, "key_vault_name_taken", "Another Registered vault in this Organization already has this name, ignoring case. Choose a different one."},
		{keyvaults.ErrRegistered, http.StatusConflict, "key_vault_registered", "This vault is already registered to this Organization. Edit it in the list of Key Vaults instead."},
		{keyvaults.ErrConnectionNotFound, http.StatusNotFound, "connection_not_found", "This Organization has no such connection: the Entra tenant or Key Vault connection may have been removed. Reload the page and choose another."},
		{keyvaults.ErrInvalidSharing, http.StatusBadRequest, "invalid_sharing", "Share the vault with All Teams or with Selected Teams, not both: leave out teamIds with allTeams."},
		{keyvaults.ErrChanged, http.StatusConflict, "key_vault_changed", "Another Organization admin changed this vault since you opened it. Reload it, check it, and make your change again."},
		{keyvaults.ErrConnectionChanged, http.StatusConflict, "key_vault_changed", "The connection changed while Lookout was checking the vault with it, so nothing was saved. Reload, check it, and try again."},
		{keyvaults.ErrSettingsChanged, http.StatusConflict, "settings_changed", "Another Organization admin changed this setting since you opened it. Reload to see the change, check it, and make yours again."},
		{keyvaults.ErrConfirmationMismatch, http.StatusBadRequest, "confirmation_mismatch", "To remove the Registered vault, type its name exactly as shown."},
		{tenancy.ErrTeamNotFound, http.StatusNotFound, "team_not_found", "This Organization doesn't have every Team you chose. One may have been deleted: reload the page and choose again."},
		{keyvaults.ErrInvalidLimit, http.StatusBadRequest, "bad_request", keyvaults.ErrInvalidLimit.Error() + "."},
		{keyvaults.ErrInvalidCursor, http.StatusBadRequest, "invalid_cursor", "cursor isn't one Lookout gave out for this list. Use the nextCursor of the previous page, of the same list, or leave it out."},
	} {
		if errors.Is(err, k.err) {
			return apiError{status: k.status, code: k.code, message: k.message}, nil
		}
	}
	return failure(err, keyVaultNotFound)
}

// vaultInUseMessage refuses to remove a vault that these Teams have
// Rotation bindings on.
func vaultInUseMessage(teams []keyvaults.TeamBindings) string {
	const next = "Delete them, or move them to another vault, then remove this one."
	if len(teams) == 0 {
		return "Rotation bindings write to this vault. " + next
	}
	var total int64
	counts := make([]string, len(teams))
	for i, t := range teams {
		total += t.Bindings
		counts[i] = fmt.Sprintf("%s %d", t.TeamName, t.Bindings)
	}
	if total == 1 {
		return fmt.Sprintf("1 Rotation binding writes to this vault, the %s Team's. Delete it, or move it to another vault, then remove this one.", teams[0].TeamName)
	}
	return fmt.Sprintf("%d Rotation bindings write to this vault: %s. %s", total, strings.Join(counts, ", "), next)
}

func (e apiError) VisitListRegisteredVaultsResponse(w http.ResponseWriter) error { return e.visit(w) }
func (e apiError) VisitRegisterKeyVaultResponse(w http.ResponseWriter) error     { return e.visit(w) }
func (e apiError) VisitGetRegisteredVaultResponse(w http.ResponseWriter) error   { return e.visit(w) }
func (e apiError) VisitListRegisteredVaultBindingsResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
func (e apiError) VisitUpdateRegisteredVaultResponse(w http.ResponseWriter) error { return e.visit(w) }
func (e apiError) VisitRemoveRegisteredVaultResponse(w http.ResponseWriter) error { return e.visit(w) }
func (e apiError) VisitTestRegisteredVaultResponse(w http.ResponseWriter) error   { return e.visit(w) }
func (e apiError) VisitListTeamKeyVaultsResponse(w http.ResponseWriter) error     { return e.visit(w) }
func (e apiError) VisitGetKeyVaultSettingsResponse(w http.ResponseWriter) error   { return e.visit(w) }
func (e apiError) VisitUpdateKeyVaultSettingsResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
func (e apiError) VisitListUnregisteredVaultsResponse(w http.ResponseWriter) error { return e.visit(w) }
