package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/kvconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/selfrotation"
)

// The Key Vault connection handlers. Only Organization admins reach them
// (authorize), and package kvconn checks so again: nobody else may see a Key
// Vault connection.

const keyVaultConnectionNotFound = "This Organization has no Key Vault connection with this ID. Reload the list of connections."

// ListKeyVaultConnections implements GET /api/v1/orgs/{orgSlug}/key-vault-connections.
func (s *Server) ListKeyVaultConnections(ctx context.Context, _ api.ListKeyVaultConnectionsRequestObject) (api.ListKeyVaultConnectionsResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	list, err := s.KeyVaultConnections.List(ctx, m)
	if err != nil {
		return keyVaultConnectionFailure(err)
	}
	views, err := s.SelfRotation.ForKeyVaultConnections(ctx, m)
	if err != nil {
		return keyVaultConnectionFailure(err)
	}
	out := api.KeyVaultConnectionList{
		Connections:      make([]api.KeyVaultConnection, len(list.KeyVault)),
		EntraConnections: make([]api.EntraVaultConnection, len(list.Entra)),
	}
	for i, c := range list.KeyVault {
		v, ok := views[c.ID]
		if !ok {
			// Removed between the two reads.
			v = selfrotation.Pending(selfrotation.ConnectionKeyVault)
		}
		out.Connections[i] = s.keyVaultConnectionJSON(c, v)
	}
	for i, c := range list.Entra {
		out.EntraConnections[i] = api.EntraVaultConnection{
			EntraTenantId: c.EntraTenantID, DisplayName: c.DisplayName, ClientId: c.ClientID,
			WriteMode: (*api.WriteMode)(c.WriteMode), Uses: vaultConnectionUsesJSON(c.Uses),
		}
	}
	return api.ListKeyVaultConnections200JSONResponse(out), nil
}

// CreateKeyVaultConnection implements POST /api/v1/orgs/{orgSlug}/key-vault-connections.
func (s *Server) CreateKeyVaultConnection(ctx context.Context, req api.CreateKeyVaultConnectionRequestObject) (api.CreateKeyVaultConnectionResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	b := req.Body
	c := kvconn.Creation{DisplayName: b.DisplayName, TenantID: b.TenantId, ClientID: b.ClientId}
	if b.ClientSecret != nil {
		c.ClientSecret = logging.Secret(*b.ClientSecret)
	}
	created, err := s.KeyVaultConnections.Create(ctx, m, c)
	if err != nil {
		return keyVaultConnectionFailure(err)
	}
	return api.CreateKeyVaultConnection201JSONResponse(s.keyVaultConnectionJSON(created, selfrotation.Pending(selfrotation.ConnectionKeyVault))), nil
}

// GetKeyVaultConnection implements GET /api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}.
func (s *Server) GetKeyVaultConnection(ctx context.Context, req api.GetKeyVaultConnectionRequestObject) (api.GetKeyVaultConnectionResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	c, err := s.KeyVaultConnections.Get(ctx, m, req.ConnectionId)
	if err != nil {
		return keyVaultConnectionFailure(err)
	}
	v, err := s.SelfRotation.ForKeyVaultConnection(ctx, m, c.ID)
	if err != nil {
		return keyVaultConnectionFailure(err)
	}
	return api.GetKeyVaultConnection200JSONResponse(s.keyVaultConnectionJSON(c, v)), nil
}

// UpdateKeyVaultConnection implements PATCH /api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}.
func (s *Server) UpdateKeyVaultConnection(ctx context.Context, req api.UpdateKeyVaultConnectionRequestObject) (api.UpdateKeyVaultConnectionResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	b := req.Body
	u := kvconn.Update{Version: b.Version, DisplayName: b.DisplayName}
	if b.ClientSecret != nil {
		secret := logging.Secret(*b.ClientSecret)
		u.ClientSecret = &secret
	}
	c, err := s.KeyVaultConnections.Update(ctx, m, req.ConnectionId, u)
	if err != nil {
		return keyVaultConnectionFailure(err)
	}
	v, err := s.SelfRotation.ForKeyVaultConnection(ctx, m, c.ID)
	if err != nil {
		return keyVaultConnectionFailure(err)
	}
	return api.UpdateKeyVaultConnection200JSONResponse(s.keyVaultConnectionJSON(c, v)), nil
}

// RemoveKeyVaultConnection implements DELETE /api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}.
func (s *Server) RemoveKeyVaultConnection(ctx context.Context, req api.RemoveKeyVaultConnectionRequestObject) (api.RemoveKeyVaultConnectionResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.KeyVaultConnections.Remove(ctx, m, req.ConnectionId, req.Params.Confirm); err != nil {
		return keyVaultConnectionFailure(err)
	}
	return api.RemoveKeyVaultConnection204Response{}, nil
}

// TestKeyVaultConnection implements POST /api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}/test.
func (s *Server) TestKeyVaultConnection(ctx context.Context, req api.TestKeyVaultConnectionRequestObject) (api.TestKeyVaultConnectionResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	res, err := s.KeyVaultConnections.Test(ctx, m, req.ConnectionId)
	if err != nil {
		return keyVaultConnectionFailure(err)
	}
	return api.TestKeyVaultConnection200JSONResponse(keyVaultConnectionTestJSON(res)), nil
}

func keyVaultConnectionTestJSON(res kvconn.TestResult) api.KeyVaultConnectionTest {
	out := api.KeyVaultConnectionTest{Ok: res.OK, Message: res.Message, TestedAt: res.TestedAt}
	if !res.OK {
		p := api.ConnectionProblem(res.Problem)
		out.Problem = &p
	}
	return out
}

func (s *Server) keyVaultConnectionJSON(c kvconn.Connection, v selfrotation.View) api.KeyVaultConnection {
	out := api.KeyVaultConnection{
		Id: c.ID, Version: int(c.Version), DisplayName: c.DisplayName, TenantId: c.TenantID, EntraTenantName: c.EntraTenantName,
		ClientId: c.ClientID, ClientSecretSetAt: c.ClientSecretSetAt,
		ClientSecretUnreadable: clientSecretUnreadableJSON(c.ClientSecretUnreadableAt, c.ClientSecretUnreadableReason, c.ClientSecretKeyVersion),
		SelfRotation:           selfRotationJSON(v),
		Uses:                   vaultConnectionUsesJSON(c.Uses), CreatedAt: c.CreatedAt,
		Health: api.VaultHealth(c.State.Health(s.KeyVaultConnections.Now())), FailingSince: c.State.FailingSince(),
	}
	if last := c.LastTest(); last != nil {
		test := keyVaultConnectionTestJSON(*last)
		out.LastTest = &test
	}
	return out
}

func vaultConnectionUsesJSON(u kvconn.Uses) api.VaultConnectionUses {
	out := api.VaultConnectionUses{
		Vaults: make([]api.BindingRegisteredVault, len(u.Vaults)), VaultBindingCount: int(u.VaultBindings),
		UnregisteredVaults: u.Setting, UnregisteredBindingCount: int(u.UnregisteredBindings),
	}
	for i, v := range u.Vaults {
		out.Vaults[i] = api.BindingRegisteredVault{Id: v.ID, Name: v.Name}
	}
	return out
}

// keyVaultConnectionFailure turns an error from package kvconn into its error
// response.
func keyVaultConnectionFailure(err error) (apiError, error) {
	if rejected, ok := errors.AsType[*kvconn.RejectedError](err); ok {
		return apiError{status: http.StatusBadRequest, code: "connection_failed",
			message: "Entra wouldn't issue a Key Vault token for this connection, so nothing was saved. " + rejected.Problem.KeyVaultAdvice()}, nil
	}
	if used, ok := errors.AsType[*kvconn.EntraConnectionError](err); ok {
		return apiError{status: http.StatusConflict, code: "client_id_in_use", message: fmt.Sprintf(
			"This is the client ID of %s's Entra connection, which can reach vaults itself: choose that Entra connection for the vault. Use a separate app registration for a Key Vault connection.",
			used.EntraTenant)}, nil
	}
	if claimed, ok := errors.AsType[*kvconn.ClaimedAppError](err); ok {
		return claimedConnectionApp("Key Vault connection", claimed.AppRegistration, claimed.Team), nil
	}
	if inUse, ok := errors.AsType[*kvconn.InUseError](err); ok {
		on := ", on the app registrations "
		if inUse.Bindings.AppRegistrations == 1 {
			on = ", on the app registration "
		}
		return apiError{status: http.StatusConflict, code: "connection_in_use",
			message: inUseMessage("this Key Vault connection", on, "the Key Vault connection", inUse.Vaults, inUse.Setting, inUse.Bindings)}, nil
	}
	if limited, ok := errors.AsType[*kvconn.RateLimitedError](err); ok {
		wait := retryAfterSeconds(limited.RetryAfter)
		message := fmt.Sprintf("Lookout checks each Key Vault connection at most once every %d seconds, to test it or to save a new client secret. Try again in %d seconds.",
			int(kvconn.TestInterval.Seconds()), wait)
		if limited.Organization {
			message = fmt.Sprintf("Your Organization has used up its %d checks of Key Vault connections for now, and gets another every %d seconds. Try again in %d seconds.",
				kvconn.CheckBurst, int(kvconn.CheckInterval.Seconds()), wait)
		}
		return apiError{status: http.StatusTooManyRequests, code: "rate_limited", message: message, retryAfter: wait}, nil
	}
	for _, k := range []struct {
		err     error
		status  int
		code    string
		message string
	}{
		{kvconn.ErrInvalidDisplayName, http.StatusBadRequest, "invalid_display_name", fmt.Sprintf("Give the Key Vault connection a display name of 1 to %d characters.", kvconn.MaxDisplayNameLength)},
		{kvconn.ErrInvalidTenantID, http.StatusBadRequest, "invalid_tenant_id", "Enter the ID of the Entra tenant the vaults are in, the GUID on its Overview page in the Entra admin center."},
		{kvconn.ErrInvalidClientID, http.StatusBadRequest, "invalid_client_id", "Enter the client (application) ID of the connection's app registration, from its Overview page."},
		{kvconn.ErrInvalidClientSecret, http.StatusBadRequest, "invalid_client_secret", "Paste the client secret's value, on one line, as Entra showed it when you created it, not its ID."},
		{kvconn.ErrNameTaken, http.StatusConflict, "key_vault_connection_name_taken", "Another Key Vault connection in this Organization already has this display name, ignoring case. Choose a different one."},
		{kvconn.ErrExists, http.StatusConflict, "key_vault_connection_exists", "This Organization already has a Key Vault connection with this tenant ID and client ID. Edit it in the list of connections instead."},
		{kvconn.ErrMailConnectionApp, http.StatusConflict, "client_id_in_use", "This is the client ID of the Mail connection, whose app registration stays separate. Use another app registration for the Key Vault connection."},
		{kvconn.ErrChanged, http.StatusConflict, "key_vault_connection_changed", "Another Organization admin changed this Key Vault connection since you opened it. Reload it, check it, and make your change again."},
		{kvconn.ErrConfirmationMismatch, http.StatusBadRequest, "confirmation_mismatch", "To remove the Key Vault connection, type its display name exactly as shown."},
	} {
		if errors.Is(err, k.err) {
			return apiError{status: k.status, code: k.code, message: k.message}, nil
		}
	}
	return failure(err, keyVaultConnectionNotFound)
}

func (e apiError) VisitListKeyVaultConnectionsResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
func (e apiError) VisitCreateKeyVaultConnectionResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
func (e apiError) VisitGetKeyVaultConnectionResponse(w http.ResponseWriter) error { return e.visit(w) }
func (e apiError) VisitUpdateKeyVaultConnectionResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
func (e apiError) VisitRemoveKeyVaultConnectionResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
func (e apiError) VisitTestKeyVaultConnectionResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
