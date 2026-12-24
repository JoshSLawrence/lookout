package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pressly/goose/v3"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertest"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/claims"
	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/keycheck"
	"github.com/JoshSLawrence/lookout-v3/server/internal/keyvaults"
	"github.com/JoshSLawrence/lookout-v3/server/internal/kvconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/reseal"
	"github.com/JoshSLawrence/lookout-v3/server/internal/selfrotation"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
	"github.com/JoshSLawrence/lookout-v3/server/internal/vaultcreds"
	"github.com/JoshSLawrence/lookout-v3/server/internal/worker"
)

// Key Vault connections: the third kind of connection, which only reaches
// vaults (ADR-0013). TestRoleMatrix, TestOrganizationIsolation and
// TestEveryChangeIsAudited cover who may reach each endpoint, and with which
// Organization's objects.

const (
	keyVaultConnectionsPath = "/api/v1/orgs/contoso/key-vault-connections"
	vaultWriterSecret       = "vault-writer-client-secret"
)

func keyVaultConnectionPath(id uuid.UUID) string {
	return keyVaultConnectionsPath + "/" + id.String()
}

// spaceKeyVaultChecks has each check of a Key Vault connection be long enough
// after the one before for neither limit on them to apply, for a test that
// checks them more often than people may.
func (h *harness) spaceKeyVaultChecks() {
	// The clock is read under the service's lock.
	now := time.Now()
	h.keyVaultConnections.Now = func() time.Time { now = now.Add(time.Hour); return now }
}

// addKeyVaultConnection adds a Key Vault connection to the Organization
// contoso.
func (h *harness) addKeyVaultConnection(admin *browser, name string, tenantID, clientID uuid.UUID, secret string) api.KeyVaultConnection {
	h.t.Helper()
	res := h.call(admin, http.MethodPost, keyVaultConnectionsPath, api.CreateKeyVaultConnectionRequest{
		DisplayName: name, TenantId: tenantID, ClientId: clientID, ClientSecret: &secret,
	})
	wantStatus(h.t, res, http.StatusCreated)
	return decode[api.KeyVaultConnection](h.t, res)
}

// writer adds "Vault writer", a Key Vault connection in an Entra tenant.
func (o *bindingsOrg) writer(tenantID uuid.UUID) api.KeyVaultConnection {
	o.h.t.Helper()
	return o.h.addKeyVaultConnection(o.avery, "Vault writer", tenantID, uuid.New(), vaultWriterSecret)
}

func (o *bindingsOrg) keyVaultConnection(id uuid.UUID) api.KeyVaultConnection {
	o.h.t.Helper()
	res := o.h.get(o.avery.Client, keyVaultConnectionPath(id))
	wantStatus(o.h.t, res, http.StatusOK)
	return decode[api.KeyVaultConnection](o.h.t, res)
}

func (o *bindingsOrg) connections() api.KeyVaultConnectionList {
	o.h.t.Helper()
	res := o.h.get(o.avery.Client, keyVaultConnectionsPath)
	wantStatus(o.h.t, res, http.StatusOK)
	return decode[api.KeyVaultConnectionList](o.h.t, res)
}

func (o *bindingsOrg) removeKeyVaultConnection(c api.KeyVaultConnection) *response {
	o.h.t.Helper()
	return o.h.call(o.avery, http.MethodDelete, keyVaultConnectionPath(c.Id)+"?confirm="+url.QueryEscape(c.DisplayName), nil)
}

func (o *bindingsOrg) patchKeyVaultConnection(id uuid.UUID, req api.UpdateKeyVaultConnectionRequest) *response {
	o.h.t.Helper()
	return o.h.call(o.avery, http.MethodPatch, keyVaultConnectionPath(id), req)
}

// setConnection allows unregistered vaults, reached with connection.
func (o *bindingsOrg) setConnection(connection *api.VaultConnectionRef) {
	o.h.t.Helper()
	wantStatus(o.h.t, o.h.call(o.avery, http.MethodPatch, settingsPath, api.UpdateKeyVaultSettingsRequest{
		UnregisteredVaults: api.UnregisteredVaultsAllowed, UnregisteredVaultConnection: connection,
		Version: o.h.keyVaultSettings(o.avery, "contoso").Version,
	}), http.StatusOK)
}

// registerOn registers a vault, shared with every Team, reached with a
// connection.
func (o *bindingsOrg) registerOn(name, uri string, connection *api.VaultConnectionRef) api.RegisteredVault {
	o.h.t.Helper()
	res := o.h.call(o.avery, http.MethodPost, keyVaultsPath, api.RegisterKeyVaultRequest{
		Name: name, VaultUri: uri, Connection: *connection, Sharing: allTeams(),
	})
	wantStatus(o.h.t, res, http.StatusCreated)
	return decode[api.RegisteredVault](o.h.t, res)
}

// wantRecordedWriter checks which Key Vault connection the binding records.
func (o *bindingsOrg) wantRecordedWriter(what string, id uuid.UUID, want *uuid.UUID) {
	o.h.t.Helper()
	var entra, keyVault *uuid.UUID
	if err := o.h.pool.QueryRow(o.h.t.Context(), `SELECT vault_entra_tenant_id, vault_key_vault_connection_id FROM rotation_bindings WHERE id = $1`, id).
		Scan(&entra, &keyVault); err != nil {
		o.h.t.Fatal(err)
	}
	if (keyVault == nil) != (want == nil) || (want != nil && *keyVault != *want) || (want != nil && entra != nil) {
		o.h.t.Errorf("%s: it records the Entra tenant %v and the Key Vault connection %v, want the Key Vault connection %v", what, entra, keyVault, want)
	}
}

// vaultCallers are the client IDs that called the vault since the first n
// calls, each once.
func (o *bindingsOrg) vaultCallers(uri string, n int) []uuid.UUID {
	o.h.t.Helper()
	var out []uuid.UUID
	for _, c := range o.h.keyVault.Calls()[n:] {
		if c.Vault == vaultURI(o.h.t, uri) && !slices.Contains(out, c.ClientID) {
			out = append(out, c.ClientID)
		}
	}
	return out
}

// actions are the audit entries' actions, oldest first.
func actions(entries []auditEntry) []audit.Action {
	out := make([]audit.Action, len(entries))
	for i, e := range entries {
		out[i] = audit.Action(e.action)
	}
	return out
}

// TestKeyVaultConnections covers adding, reading, changing and removing one,
// what's checked, and what's recorded of each.
func TestKeyVaultConnections(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	if got := o.connections(); len(got.Connections) != 0 || len(got.EntraConnections) != 2 {
		t.Errorf("to start with: %+v", got)
	}
	h.spaceKeyVaultChecks()
	tenant, client := uuid.New(), uuid.New()
	last, graphCalls := h.lastAuditID(), len(h.writes.graphWrites())
	res := h.call(o.avery, http.MethodPost, keyVaultConnectionsPath, api.CreateKeyVaultConnectionRequest{
		DisplayName: "  Vault writer ", TenantId: tenant, ClientId: client, ClientSecret: new(" " + vaultWriterSecret + "\n"),
	})
	wantStatus(t, res, http.StatusCreated)
	c := decode[api.KeyVaultConnection](t, res)
	if c.DisplayName != "Vault writer" || c.TenantId != tenant || c.ClientId != client || c.Version != 1 || c.EntraTenantName != nil ||
		c.ClientSecretSetAt.IsZero() || c.ClientSecretUnreadable != nil || len(c.Uses.Vaults) != 0 {
		t.Errorf("added %+v", c)
	}
	// One token, for exactly those credentials, and neither Graph nor a vault.
	if got := h.keyVault.TokenChecks(); len(got) != 1 || got[0].TenantID != tenant || got[0].ClientID != client || got[0].ClientSecret.Reveal() != vaultWriterSecret {
		t.Errorf("token checks: %v", len(got))
	}
	if len(h.keyVault.Calls()) != 0 || len(h.writes.graphWrites()) != graphCalls {
		t.Error("adding one called a vault or Graph")
	}
	entries := h.auditEntriesAfter(last)
	if !slices.Equal(actions(entries), []audit.Action{audit.KeyVaultConnectionCreated}) || entries[0].targetID != c.Id.String() {
		t.Errorf("audited %+v", entries)
	}
	// Sealed with its own AAD, so only its own ID opens it.
	var version int32
	var ciphertext []byte
	if err := h.pool.QueryRow(t.Context(), `SELECT client_secret_key_version, client_secret_ciphertext FROM key_vault_connections WHERE id = $1`, c.Id).Scan(&version, &ciphertext); err != nil {
		t.Fatal(err)
	}
	if got, err := kvconn.OpenCredentials(dbqOf(h), h.keys, c.Id, tenant, client, version, ciphertext); err != nil || got.ClientSecret.Reveal() != vaultWriterSecret {
		t.Errorf("it opens as its own: %v", err)
	}
	if _, err := kvconn.OpenCredentials(dbqOf(h), h.keys, uuid.New(), tenant, client, version, ciphertext); err == nil {
		t.Error("it opens as another's")
	}

	// In a registered Entra tenant, it says which.
	contoso := h.addKeyVaultConnection(o.avery, "Contoso writer", o.contoso, uuid.New(), vaultWriterSecret)
	if contoso.EntraTenantName == nil || *contoso.EntraTenantName != o.tenantName(o.contoso) {
		t.Errorf("in a registered Entra tenant: %v", contoso.EntraTenantName)
	}
	list := o.connections()
	if len(list.Connections) != 2 || list.Connections[0].Id != contoso.Id || list.Connections[1].Id != c.Id {
		t.Errorf("listed %+v", list.Connections)
	}

	// Renamed; its client secret replaced; both; and the same again.
	last = h.lastAuditID()
	set := c.ClientSecretSetAt
	for _, step := range []struct {
		what    string
		req     api.UpdateKeyVaultConnectionRequest
		version int
		actions []audit.Action
	}{
		{"a new name", api.UpdateKeyVaultConnectionRequest{DisplayName: new("Vault writer two")}, 2, []audit.Action{audit.KeyVaultConnectionUpdated}},
		{"a new client secret", api.UpdateKeyVaultConnectionRequest{ClientSecret: new("second-secret")}, 3, []audit.Action{audit.KeyVaultConnectionRenewed}},
		{"both", api.UpdateKeyVaultConnectionRequest{DisplayName: new("Vault writer"), ClientSecret: new("third-secret")}, 4,
			[]audit.Action{audit.KeyVaultConnectionUpdated, audit.KeyVaultConnectionRenewed}},
		{"the same name", api.UpdateKeyVaultConnectionRequest{DisplayName: new(" Vault writer ")}, 4, nil},
		{"another case of its own name", api.UpdateKeyVaultConnectionRequest{DisplayName: new("VAULT writer")}, 5, []audit.Action{audit.KeyVaultConnectionUpdated}},
		{"nothing", api.UpdateKeyVaultConnectionRequest{}, 5, nil},
	} {
		step.req.Version = o.keyVaultConnection(c.Id).Version
		res := o.patchKeyVaultConnection(c.Id, step.req)
		wantStatus(t, res, http.StatusOK)
		got := decode[api.KeyVaultConnection](t, res)
		if got.Version != step.version || got.ClientId != client || got.TenantId != tenant {
			t.Errorf("%s: %+v", step.what, got)
		}
		if (step.req.ClientSecret != nil) != got.ClientSecretSetAt.After(set) {
			t.Errorf("%s: its client secret was set at %s, after %s", step.what, got.ClientSecretSetAt, set)
		}
		set = got.ClientSecretSetAt
		if entries := h.auditEntriesAfter(last); !slices.Equal(actions(entries), step.actions) {
			t.Errorf("%s: audited %v", step.what, actions(entries))
		}
		last = h.lastAuditID()
	}
	checks := h.keyVault.TokenChecks()
	if n := len(checks); n != 4 || checks[3].ClientSecret.Reveal() != "third-secret" || checks[3].ClientID != client || checks[3].TenantID != tenant {
		t.Errorf("%d token checks", n)
	}

	// The audit log filtered to it, its page's Activity, holds its own
	// entries, newest first, and not the other connection's.
	activity := func() []audit.Action {
		t.Helper()
		res := h.get(o.avery.Client, "/api/v1/orgs/contoso/audit?keyVaultConnectionId="+c.Id.String())
		wantStatus(t, res, http.StatusOK)
		var out []audit.Action
		for _, e := range decode[api.AuditPage](t, res).Entries {
			if e.Target.Type != audit.TargetKeyVaultConnection || e.Target.Id != c.Id.String() {
				t.Errorf("its Activity holds an entry about %s %s", e.Target.Type, e.Target.Id)
			}
			out = append(out, audit.Action(e.Action))
		}
		return out
	}
	created, updated, renewed := audit.KeyVaultConnectionCreated, audit.KeyVaultConnectionUpdated, audit.KeyVaultConnectionRenewed
	if got, want := activity(), []audit.Action{updated, renewed, updated, renewed, updated, created}; !slices.Equal(got, want) {
		t.Errorf("its Activity is %v, want %v", got, want)
	}
	wantError(t, h.get(o.avery.Client, "/api/v1/orgs/contoso/audit?keyVaultConnectionId=vault-writer"), http.StatusBadRequest, "bad_request")

	wantError(t, h.call(o.avery, http.MethodDelete, keyVaultConnectionPath(c.Id)+"?confirm=vault+writer", nil), http.StatusBadRequest, "confirmation_mismatch")
	wantStatus(t, o.removeKeyVaultConnection(o.keyVaultConnection(c.Id)), http.StatusNoContent)
	if entries := h.auditEntriesAfter(last); !slices.Equal(actions(entries), []audit.Action{audit.KeyVaultConnectionRemoved}) {
		t.Errorf("removing it audited %v", actions(entries))
	}
	// Its Activity outlives it.
	if got := activity(); len(got) != 7 || got[0] != audit.KeyVaultConnectionRemoved {
		t.Errorf("once removed, its Activity is %v", got)
	}
	for _, res := range []*response{
		h.get(o.avery.Client, keyVaultConnectionPath(c.Id)),
		o.patchKeyVaultConnection(c.Id, api.UpdateKeyVaultConnectionRequest{Version: 5, ClientSecret: new("x")}),
		h.call(o.avery, http.MethodPost, keyVaultConnectionPath(c.Id)+"/test", nil),
		h.call(o.avery, http.MethodDelete, keyVaultConnectionPath(c.Id)+"?confirm=x", nil),
	} {
		wantError(t, res, http.StatusNotFound, "not_found")
	}
	// No entry holds a client secret, or is a Team's.
	for _, secret := range []string{vaultWriterSecret, "second-secret", "third-secret"} {
		if n := h.count(`SELECT count(*) FROM audit_entries WHERE details::text LIKE '%' || $1 || '%'`, secret); n != 0 {
			t.Errorf("the audit log holds %q", secret)
		}
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action LIKE 'key_vault_connection.%' AND (team_id IS NOT NULL OR app_registration_id IS NOT NULL OR entra_tenant_id IS NULL)`); n != 0 {
		t.Error("an entry is related to a Team or app registration, or not to its Entra tenant")
	}
}

// TestKeyVaultConnectionRefused covers what can't be added, or changed to:
// nothing is saved or audited, and no token is asked for where Lookout knows
// without one.
func TestKeyVaultConnectionRefused(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	first := o.writer(o.contoso)
	second := h.addKeyVaultConnection(o.avery, "Second", o.contoso, o.export.AppId, vaultWriterSecret)
	rejected, expired := uuid.New(), uuid.New()
	h.keyVault.RejectConnection(rejected, azure.ProblemAppNotFound)
	h.keyVault.RejectConnection(expired, azure.ProblemSecretExpired)
	const noToken = "Entra wouldn't issue a Key Vault token for this connection, so nothing was saved. "
	base := func(change func(*api.CreateKeyVaultConnectionRequest)) func() *response {
		return func() *response {
			req := api.CreateKeyVaultConnectionRequest{DisplayName: "New", TenantId: o.contoso, ClientId: uuid.New(), ClientSecret: new("new-secret")}
			change(&req)
			return h.call(o.avery, http.MethodPost, keyVaultConnectionsPath, req)
		}
	}
	patch := func(req api.UpdateKeyVaultConnectionRequest) func() *response {
		return func() *response { return o.patchKeyVaultConnection(first.Id, req) }
	}
	for _, tc := range []struct {
		what   string
		call   func() *response
		status int
		code   string
		says   string
		// asked is whether Entra is asked for a token first.
		asked bool
	}{
		{"a client ID Entra doesn't have", base(func(r *api.CreateKeyVaultConnectionRequest) { r.ClientId = rejected }), http.StatusBadRequest, "connection_failed", noToken + "Entra has no app registration", true},
		{"an expired client secret", base(func(r *api.CreateKeyVaultConnectionRequest) { r.ClientId = expired }), http.StatusBadRequest, "connection_failed", noToken + "The client secret has expired", true},
		{"a wrong client secret", base(func(r *api.CreateKeyVaultConnectionRequest) { r.ClientSecret = new(azure.FakeRejected) }), http.StatusBadRequest, "connection_failed", noToken + "Entra rejected the client secret", true},
		{"a wrong client secret, replacing one", patch(api.UpdateKeyVaultConnectionRequest{Version: 1, ClientSecret: new(azure.FakeRejected), DisplayName: new("Renamed")}), http.StatusBadRequest, "connection_failed", noToken, true},
		{"a name that's taken, ignoring case", base(func(r *api.CreateKeyVaultConnectionRequest) { r.DisplayName = " VAULT writer " }), http.StatusConflict, "key_vault_connection_name_taken", "Choose a different one", false},
		{"a name that's taken, changing one's", patch(api.UpdateKeyVaultConnectionRequest{Version: 1, DisplayName: new("SECOND")}), http.StatusConflict, "key_vault_connection_name_taken", "", false},
		{"the same app registration", base(func(r *api.CreateKeyVaultConnectionRequest) { r.ClientId = first.ClientId }), http.StatusConflict, "key_vault_connection_exists", "", false},
		{"an Entra connection's", base(func(r *api.CreateKeyVaultConnectionRequest) { r.ClientId = contosoSeed.ClientID }), http.StatusConflict, "client_id_in_use",
			"Contoso's Entra connection, which can reach vaults itself: choose that Entra connection", false},
		{"another Entra tenant's Entra connection's", base(func(r *api.CreateKeyVaultConnectionRequest) { r.ClientId = fabrikamSeed.ClientID }), http.StatusConflict, "client_id_in_use", "Fabrikam's Entra connection", false},
		{"the Mail connection's", base(func(r *api.CreateKeyVaultConnectionRequest) { r.ClientId = mailSettings(nil).ClientId }), http.StatusConflict, "client_id_in_use", "the Mail connection", false},
		{"a claimed app registration's", base(func(r *api.CreateKeyVaultConnectionRequest) { r.ClientId = o.hr.AppId }), http.StatusConflict, "app_registration_claimed",
			"Contoso HR Portal, whose client ID this is, is claimed by the Payments Team", false},
		{"a claimed one's, in another tenant", base(func(r *api.CreateKeyVaultConnectionRequest) { r.ClientId, r.TenantId = o.hr.AppId, uuid.New() }), http.StatusConflict, "app_registration_claimed",
			"release it first", false},
		{"no name", base(func(r *api.CreateKeyVaultConnectionRequest) { r.DisplayName = "  " }), http.StatusBadRequest, "invalid_display_name", "", false},
		{"no tenant ID", base(func(r *api.CreateKeyVaultConnectionRequest) { r.TenantId = uuid.Nil }), http.StatusBadRequest, "invalid_tenant_id", "", false},
		{"no client ID", base(func(r *api.CreateKeyVaultConnectionRequest) { r.ClientId = uuid.Nil }), http.StatusBadRequest, "invalid_client_id", "", false},
		{"a blank client secret", base(func(r *api.CreateKeyVaultConnectionRequest) { r.ClientSecret = new("   ") }), http.StatusBadRequest, "invalid_client_secret", "", false},
		{"two lines", base(func(r *api.CreateKeyVaultConnectionRequest) { r.ClientSecret = new("one\ntwo") }), http.StatusBadRequest, "invalid_client_secret", "", false},
		{"a blank client secret, replacing one", patch(api.UpdateKeyVaultConnectionRequest{Version: 1, ClientSecret: new(" ")}), http.StatusBadRequest, "invalid_client_secret", "", false},
		{"no name, changing one's", patch(api.UpdateKeyVaultConnectionRequest{Version: 1, DisplayName: new(" ")}), http.StatusBadRequest, "invalid_display_name", "", false},
		{"a stale change", patch(api.UpdateKeyVaultConnectionRequest{Version: 0, ClientSecret: new("x")}), http.StatusConflict, "key_vault_connection_changed", "", false},
		// And the reverse: a Key Vault connection's client ID isn't another
		// connection's.
		{"a Key Vault connection's, for the Entra connection", func() *response {
			// In the fake Graph it becomes the Entra connection's, so it would
			// work.
			h.graph.AddTenant(azure.FakeTenantSeed{
				TenantID: o.contoso, DisplayName: "Contoso", ClientID: second.ClientId, ClientSecret: "reused", WriteMode: azure.WriteModeTenantWide,
			})
			return h.call(o.avery, http.MethodPatch, "/api/v1/orgs/contoso/entra-tenants/"+o.contoso.String(), api.UpdateEntraTenantRequest{
				ClientId: &second.ClientId, ClientSecret: new("reused"),
			})
		}, http.StatusConflict, "client_id_in_use", "The Key Vault connection Second has this client ID", false},
		{"a Key Vault connection's, for the Mail connection", func() *response {
			mail := mailSettings(new(mailSecret))
			mail.ClientId = first.ClientId
			return h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/mail-connection", mail)
		}, http.StatusConflict, "client_id_in_use", "Use another app registration for the Mail connection", false},
	} {
		before, asked := h.lastAuditID(), len(h.keyVault.TokenChecks())
		state := h.orgState(t, o.orgID)
		res := tc.call()
		wantError(t, res, tc.status, tc.code)
		if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, tc.says) {
			t.Errorf("%s: %q", tc.what, msg)
		}
		if h.lastAuditID() != before || h.orgState(t, o.orgID) != state {
			t.Errorf("%s: something was saved or audited", tc.what)
		}
		if got := len(h.keyVault.TokenChecks()) > asked; got != tc.asked {
			t.Errorf("%s: asked Entra for a token: %v", tc.what, got)
		}
	}

	// Released, its client ID can be used, and registering an Entra tenant
	// with it then can't.
	wantStatus(t, h.release(o.blake, o.hr.Id), http.StatusOK)
	wantStatus(t, base(func(r *api.CreateKeyVaultConnectionRequest) { r.ClientId = o.hr.AppId })(), http.StatusCreated)
	tailspin := azure.FakeTenants[2]
	tail := h.addKeyVaultConnection(o.avery, "Tailspin writer", tailspin.TenantID, tailspin.ClientID, vaultWriterSecret)
	register := func() *response {
		return h.call(o.avery, http.MethodPost, "/api/v1/orgs/contoso/entra-tenants", api.RegisterEntraTenantRequest{
			TenantId: tailspin.TenantID, DisplayName: "Tailspin", ClientId: tailspin.ClientID, ClientSecret: new(tailspin.ClientSecret),
		})
	}
	wantError(t, register(), http.StatusConflict, "client_id_in_use")
	if n := h.count(`SELECT count(*) FROM entra_tenants WHERE tenant_id = $1`, tailspin.TenantID); n != 0 {
		t.Error("it was registered")
	}
	wantStatus(t, o.removeKeyVaultConnection(tail), http.StatusNoContent)
	wantStatus(t, register(), http.StatusCreated)
}

// TestKeyVaultConnectionChangedWhileChecked covers what changes while Lookout
// gets a token, outside any transaction: what it would refuse, it refuses
// under the lock too, and saves nothing.
func TestKeyVaultConnectionChangedWhileChecked(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		what string
		// during happens once the token is got.
		during func(o *bindingsOrg, c api.KeyVaultConnection, client uuid.UUID)
		// update changes c's client secret, rather than adding one with client.
		update bool
		status int
		code   string
	}{
		{"a Team claims the app registration", func(o *bindingsOrg, _ api.KeyVaultConnection, _ uuid.UUID) {
			wantStatus(o.h.t, o.h.claim(o.avery, o.export.Id, o.ops.Id), http.StatusOK)
		}, false, http.StatusConflict, "app_registration_claimed"},
		{"an Entra connection takes the client ID", func(o *bindingsOrg, _ api.KeyVaultConnection, client uuid.UUID) {
			o.h.exec(`UPDATE entra_tenants SET client_id = $2 WHERE tenant_id = $1`, o.fabr, client)
		}, false, http.StatusConflict, "client_id_in_use"},
		{"the Mail connection takes the client ID", func(o *bindingsOrg, _ api.KeyVaultConnection, client uuid.UUID) {
			o.h.exec(`UPDATE mail_connections SET client_id = $2 WHERE organization_id = $1`, o.orgID, client)
		}, false, http.StatusConflict, "client_id_in_use"},
		{"another admin adds it", func(o *bindingsOrg, _ api.KeyVaultConnection, client uuid.UUID) {
			o.h.addKeyVaultConnection(o.avery, "First", o.contoso, client, "x")
		}, false, http.StatusConflict, "key_vault_connection_exists"},
		{"another admin takes the name", func(o *bindingsOrg, _ api.KeyVaultConnection, _ uuid.UUID) {
			o.h.addKeyVaultConnection(o.avery, "NEW", o.contoso, uuid.New(), "x")
		}, false, http.StatusConflict, "key_vault_connection_name_taken"},
		{"the admin is demoted", func(o *bindingsOrg, _ api.KeyVaultConnection, _ uuid.UUID) {
			o.h.exec(`UPDATE organization_members SET role = 'member' WHERE account_id = $1`, o.avery.accountID)
		}, false, http.StatusForbidden, "forbidden"},
		{"the admin is demoted, changing one", func(o *bindingsOrg, _ api.KeyVaultConnection, _ uuid.UUID) {
			o.h.exec(`UPDATE organization_members SET role = 'member' WHERE account_id = $1`, o.avery.accountID)
		}, true, http.StatusForbidden, "forbidden"},
		{"another admin renames it", func(o *bindingsOrg, c api.KeyVaultConnection, _ uuid.UUID) {
			wantStatus(o.h.t, o.patchKeyVaultConnection(c.Id, api.UpdateKeyVaultConnectionRequest{Version: c.Version, DisplayName: new("Theirs")}), http.StatusOK)
		}, true, http.StatusConflict, "key_vault_connection_changed"},
		{"another admin replaces its client secret", func(o *bindingsOrg, c api.KeyVaultConnection, _ uuid.UUID) {
			// A check of it takes long enough that it may be checked again.
			o.h.keyVaultConnections.Now = func() time.Time { return time.Now().Add(kvconn.TestInterval) }
			wantStatus(o.h.t, o.patchKeyVaultConnection(c.Id, api.UpdateKeyVaultConnectionRequest{Version: c.Version, ClientSecret: new("theirs")}), http.StatusOK)
		}, true, http.StatusConflict, "key_vault_connection_changed"},
		{"another admin removes it", func(o *bindingsOrg, c api.KeyVaultConnection, _ uuid.UUID) {
			wantStatus(o.h.t, o.removeKeyVaultConnection(c), http.StatusNoContent)
		}, true, http.StatusNotFound, "not_found"},
	} {
		t.Run(tc.what, func(t *testing.T) {
			parallel(t)
			o := newBindingsOrg(t)
			h := o.h
			c := o.writer(o.contoso)
			ran := false
			h.hooks.afterCheckToken = func() { h.hooks.afterCheckToken = nil; ran = true; tc.during(o, c, o.export.AppId) }
			var res *response
			if tc.update {
				res = o.patchKeyVaultConnection(c.Id, api.UpdateKeyVaultConnectionRequest{Version: c.Version, ClientSecret: new("mine")})
			} else {
				res = h.call(o.avery, http.MethodPost, keyVaultConnectionsPath, api.CreateKeyVaultConnectionRequest{
					DisplayName: "New", TenantId: o.contoso, ClientId: o.export.AppId, ClientSecret: new("mine"),
				})
			}
			if !ran {
				t.Fatal("no token was asked for")
			}
			wantError(t, res, tc.status, tc.code)
			for _, s := range h.openSealed(h.keys) {
				if s.Reveal() == "mine" {
					t.Error("it was saved")
				}
			}
		})
	}
}

// TestKeyVaultConnectionsAreForAdmins covers package kvconn refusing on its
// own, whatever the routes let through.
func TestKeyVaultConnectionsAreForAdmins(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	s := o.h.keyVaultConnections
	c := o.writer(o.contoso)
	m := tenancy.Membership{OrgID: o.orgID, AccountID: o.blake.accountID, Role: tenancy.RoleMember}
	_, errList := s.List(t.Context(), m)
	_, errGet := s.Get(t.Context(), m, c.Id)
	_, errCreate := s.Create(t.Context(), m, kvconn.Creation{})
	_, errUpdate := s.Update(t.Context(), m, c.Id, kvconn.Update{Version: 1})
	_, errTest := s.Test(t.Context(), m, c.Id)
	for what, err := range map[string]error{
		"List": errList, "Get": errGet, "Create": errCreate, "Update": errUpdate, "Test": errTest,
		"Remove": s.Remove(t.Context(), m, c.Id, c.DisplayName),
	} {
		if !errors.Is(err, tenancy.ErrForbidden) {
			t.Errorf("%s as a member: %v, want ErrForbidden", what, err)
		}
	}
	// Nor may one read another Organization's, by its ID.
	var other uuid.UUID
	if err := o.h.pool.QueryRow(t.Context(), `INSERT INTO organizations (name, slug, created_by) VALUES ('Fabrikam', 'fabrikam-kvc', $1) RETURNING id`, o.avery.accountID).Scan(&other); err != nil {
		t.Fatal(err)
	}
	o.h.exec(`INSERT INTO organization_members (organization_id, account_id, role) VALUES ($1, $2, 'admin')`, other, o.dana.accountID)
	admin := tenancy.Membership{OrgID: other, AccountID: o.dana.accountID, Role: tenancy.RoleAdmin}
	_, errGet = s.Get(t.Context(), admin, c.Id)
	_, errUpdate = s.Update(t.Context(), admin, c.Id, kvconn.Update{Version: 1, DisplayName: new("Theirs")})
	_, errTest = s.Test(t.Context(), admin, c.Id)
	for what, err := range map[string]error{
		"Get": errGet, "Update": errUpdate, "Test": errTest, "Remove": s.Remove(t.Context(), admin, c.Id, c.DisplayName),
	} {
		if !errors.Is(err, tenancy.ErrNotFound) {
			t.Errorf("%s of another Organization's: %v, want ErrNotFound", what, err)
		}
	}
	if list, err := s.List(t.Context(), admin); err != nil || len(list.KeyVault) != 0 || len(list.Entra) != 0 {
		t.Errorf("another Organization's list: %+v, %v", list, err)
	}
}

// TestKeyVaultConnectionTest covers Test connection: a token is all it gets,
// and every problem, an unreadable client secret included, is a result.
func TestKeyVaultConnectionTest(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	c := o.writer(uuid.New())
	now := time.Now()
	h.keyVaultConnections.Now = func() time.Time { return now }
	test := func() api.KeyVaultConnectionTest {
		t.Helper()
		now = now.Add(kvconn.TestInterval)
		// Whatever it finds, it stores that, and what it emails Organization
		// admins of it, and nothing else.
		forget := func() {
			h.exec(`UPDATE key_vault_connections SET last_checked_at = NULL, last_check_problem = NULL, first_failure_at = NULL, failing_since = NULL,
				notified_failing_since = NULL, recovered_notified_at = NULL WHERE id = $1`, c.Id)
			h.exec(`DELETE FROM notification_events WHERE kind IN ('check_failing', 'check_recovered')`)
		}
		forget()
		state := h.orgState(t, o.orgID)
		res := h.call(o.avery, http.MethodPost, keyVaultConnectionPath(c.Id)+"/test", nil)
		wantStatus(t, res, http.StatusOK)
		got := decode[api.KeyVaultConnectionTest](t, res)
		stored := o.keyVaultConnection(c.Id).LastTest
		if stored == nil || stored.Ok != got.Ok || !stored.TestedAt.Equal(got.TestedAt) ||
			(stored.Problem == nil) != (got.Problem == nil) || (stored.Problem != nil && *stored.Problem != *got.Problem) {
			t.Errorf("stored %+v, want %+v", stored, got)
		}
		forget()
		if after := h.orgState(t, o.orgID); after != state {
			t.Errorf("a test stored something else:\nbefore %s\nafter  %s", state, after)
		}
		return got
	}
	checks := len(h.keyVault.TokenChecks())
	if got := test(); !got.Ok || got.Problem != nil || got.Message != "The connection works: Lookout got a Key Vault token with it. Test each vault to check its role there." {
		t.Errorf("a working one: %+v", got)
	}
	if got := h.keyVault.TokenChecks(); len(got) != checks+1 || got[checks].ClientID != c.ClientId || got[checks].TenantID != c.TenantId || got[checks].ClientSecret.Reveal() != vaultWriterSecret {
		t.Errorf("token checks: %d", len(got)-checks)
	}
	if len(h.keyVault.Calls()) != 0 {
		t.Error("a vault was called")
	}
	// Rate-limited, for this connection alone.
	res := h.call(o.avery, http.MethodPost, keyVaultConnectionPath(c.Id)+"/test", nil)
	wantError(t, res, http.StatusTooManyRequests, "rate_limited")
	if res.Header.Get("Retry-After") == "" {
		t.Error("no Retry-After")
	}
	other := h.addKeyVaultConnection(o.avery, "Other", o.contoso, uuid.New(), "other")
	wantStatus(t, h.call(o.avery, http.MethodPost, keyVaultConnectionPath(other.Id)+"/test", nil), http.StatusOK)
	wantStatus(t, o.removeKeyVaultConnection(other), http.StatusNoContent)

	for p, says := range map[azure.ConnectionProblem]string{
		azure.ProblemInvalidSecret:  "Entra rejected the client secret",
		azure.ProblemSecretExpired:  "has expired",
		azure.ProblemAppNotFound:    "no app registration with this client ID",
		azure.ProblemTenantNotFound: "doesn't know this tenant ID",
		azure.ProblemConsentMissing: "a token for Azure Key Vault",
		azure.ProblemUnreachable:    "couldn't reach Entra.",
	} {
		h.keyVault.RejectConnection(c.ClientId, p)
		got := test()
		if got.Ok || got.Problem == nil || string(*got.Problem) != string(p) || !strings.Contains(got.Message, says) {
			t.Errorf("%s: %+v", p, got)
		}
		// Nothing about Graph, which it never reaches.
		if strings.Contains(got.Message, "Graph") {
			t.Errorf("%s: %q", p, got.Message)
		}
	}
	h.keyVault.RejectConnection(c.ClientId, "")

	// Entra that doesn't answer is unreachable, in time.
	h.keyVaultConnections.CheckTimeout = time.Nanosecond
	if got := test(); got.Ok || got.Message == "" {
		t.Errorf("no answer in time: %+v", got)
	}
	h.keyVaultConnections.CheckTimeout = azure.RequestTimeout

	checks = len(h.keyVault.TokenChecks())
	for what, broken := range map[string]string{
		"tampered":              `UPDATE key_vault_connections SET ` + tamper + ` WHERE id = $1`,
		"another key version":   `UPDATE key_vault_connections SET client_secret_key_version = 7 WHERE id = $1`,
		"an Entra connection's": `UPDATE key_vault_connections k SET client_secret_ciphertext = e.client_secret_ciphertext FROM entra_tenants e WHERE k.id = $1 AND e.tenant_id = '` + o.contoso.String() + `'`,
	} {
		var version int32
		var ciphertext []byte
		if err := h.pool.QueryRow(t.Context(), `SELECT client_secret_key_version, client_secret_ciphertext FROM key_vault_connections WHERE id = $1`, c.Id).Scan(&version, &ciphertext); err != nil {
			t.Fatal(err)
		}
		h.exec(broken, c.Id)
		got := test()
		if got.Ok || got.Problem == nil || *got.Problem != api.ConnectionProblemClientSecretUnreadable ||
			!strings.Contains(got.Message, "can't decrypt this Key Vault connection's client secret") || !strings.Contains(got.Message, "Enter the connection's client secret again") {
			t.Errorf("%s: %+v", what, got)
		}
		h.exec(`UPDATE key_vault_connections SET client_secret_key_version = $2, client_secret_ciphertext = $3 WHERE id = $1`, c.Id, version, ciphertext)
	}
	if len(h.keyVault.TokenChecks()) != checks {
		t.Error("Entra was asked for a token with a client secret that doesn't open")
	}
}

// TestKeyVaultConnectionCheckLimits covers how often Lookout asks Entra for a
// token to check a connection: an Organization's checks, whichever connection
// they're of and whoever asks, share one budget, and a connection's, by Test
// connection or a new client secret, are TestInterval apart. A refusal asks
// Entra for nothing, saves nothing and is audited nowhere.
func TestKeyVaultConnectionCheckLimits(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	now := time.Now()
	h.keyVaultConnections.Now = func() time.Time { return now }
	add := func(b *browser, slug string, client uuid.UUID) *response {
		return h.call(b, http.MethodPost, "/api/v1/orgs/"+slug+"/key-vault-connections", api.CreateKeyVaultConnectionRequest{
			DisplayName: client.String(), TenantId: o.contoso, ClientId: client, ClientSecret: new("a-secret"),
		})
	}
	test := func(id uuid.UUID) *response {
		return h.call(o.avery, http.MethodPost, keyVaultConnectionPath(id)+"/test", nil)
	}
	renew := func(c api.KeyVaultConnection) *response {
		return o.patchKeyVaultConnection(c.Id, api.UpdateKeyVaultConnectionRequest{Version: o.keyVaultConnection(c.Id).Version, ClientSecret: new("another-secret")})
	}
	limited := func(what string, do func() *response, retryAfter, says string) {
		t.Helper()
		state, checks := h.orgState(t, o.orgID), len(h.keyVault.TokenChecks())
		res := do()
		wantError(t, res, http.StatusTooManyRequests, "rate_limited")
		if got := res.Header.Get("Retry-After"); got != retryAfter {
			t.Errorf("%s: Retry-After %q, want %q", what, got, retryAfter)
		}
		if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, says) || !strings.Contains(msg, "Try again in "+retryAfter+" seconds.") {
			t.Errorf("%s: %q", what, msg)
		}
		if h.orgState(t, o.orgID) != state || len(h.keyVault.TokenChecks()) != checks {
			t.Errorf("%s: Entra was asked, or something saved", what)
		}
	}
	const perConnection, perOrganization = "each Key Vault connection at most once every 10 seconds", "10 checks"

	res := add(o.avery, "contoso", uuid.New())
	wantStatus(t, res, http.StatusCreated)
	first := decode[api.KeyVaultConnection](t, res)
	// A connection's checks are TestInterval apart, whichever way they're made.
	wantStatus(t, test(first.Id), http.StatusOK)
	limited("a test after a test", func() *response { return test(first.Id) }, "10", perConnection)
	now = now.Add(4 * time.Second)
	limited("a client secret after a test", func() *response { return renew(first) }, "6", perConnection)
	// What checks nothing isn't limited.
	wantStatus(t, o.patchKeyVaultConnection(first.Id, api.UpdateKeyVaultConnectionRequest{Version: first.Version, DisplayName: new("First")}), http.StatusOK)
	now = now.Add(6 * time.Second)
	wantStatus(t, renew(first), http.StatusOK)
	limited("a client secret after a client secret", func() *response { return renew(first) }, "10", perConnection)
	limited("a test after a client secret", func() *response { return test(first.Id) }, "10", perConnection)
	// One Entra refuses counts too.
	now = now.Add(kvconn.TestInterval)
	h.keyVault.RejectConnection(first.ClientId, azure.ProblemInvalidSecret)
	wantError(t, renew(first), http.StatusBadRequest, "connection_failed")
	limited("after one Entra refused", func() *response { return renew(first) }, "10", perConnection)
	h.keyVault.RejectConnection(first.ClientId, "")

	// The Organization's are 10 at once, full again after 100 seconds, then one
	// every 10. What's refused before Entra is asked takes none.
	now = now.Add(10 * kvconn.TestInterval)
	for range 15 {
		wantError(t, add(o.avery, "contoso", first.ClientId), http.StatusConflict, "key_vault_connection_exists")
	}
	stale := o.patchKeyVaultConnection(first.Id, api.UpdateKeyVaultConnectionRequest{Version: 99, ClientSecret: new("another-secret")})
	wantError(t, stale, http.StatusConflict, "key_vault_connection_changed")
	// Nor does one the connection's own limit refuses.
	wantStatus(t, test(first.Id), http.StatusOK)
	for range 15 {
		wantError(t, test(first.Id), http.StatusTooManyRequests, "rate_limited")
	}
	rejected := uuid.New()
	h.keyVault.RejectConnection(rejected, azure.ProblemInvalidSecret)
	for range 9 {
		wantError(t, add(o.avery, "contoso", rejected), http.StatusBadRequest, "connection_failed")
	}
	second := uuid.New()
	limited("the 11th", func() *response { return add(o.avery, "contoso", second) }, "10", perOrganization)
	h.exec(`UPDATE organization_members SET role = 'admin' WHERE account_id = $1`, o.blake.accountID)
	limited("the 11th, by another admin", func() *response { return add(o.blake, "contoso", second) }, "10", perOrganization)
	now = now.Add(9 * time.Second)
	limited("the 11th, later", func() *response { return add(o.avery, "contoso", second) }, "1", perOrganization)
	now = now.Add(time.Second)
	wantStatus(t, test(first.Id), http.StatusOK)
	limited("and the next", func() *response { return add(o.avery, "contoso", second) }, "10", perOrganization)
	// An Organization's budget refuses a connection's own checks too, and
	// leaves its interval as it was.
	now = now.Add(kvconn.TestInterval)
	wantStatus(t, add(o.avery, "contoso", second), http.StatusCreated)
	limited("a test, with the budget spent", func() *response { return test(first.Id) }, "10", perOrganization)
	limited("a client secret, with the budget spent", func() *response { return renew(first) }, "10", perOrganization)
	// Another Organization has its own.
	h.createOrg(o.avery, "Fabrikam", "fabrikam-kvc")
	wantStatus(t, add(o.avery, "fabrikam-kvc", second), http.StatusCreated)
	now = now.Add(kvconn.TestInterval)
	wantStatus(t, test(first.Id), http.StatusOK)
}

// TestKeyVaultConnectionAppRegistration covers the app registration of a Key
// Vault connection: marked so, to anyone, never claimed, requested or bound,
// and not counted among expired client secrets, until the connection's gone.
func TestKeyVaultConnectionAppRegistration(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	res := o.onHR(o.blake, api.CreateRotationBindingRequest{})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	request := h.requestClaim(o.dana, o.export.Id, o.ops.Id, "Ours")
	wantStatus(t, request, http.StatusCreated)
	// In another Entra tenant than its own: it's the same app registration's
	// client secret.
	writer := h.addKeyVaultConnection(o.avery, "Export", uuid.New(), o.export.AppId, vaultWriterSecret)
	app := func(as *browser, id uuid.UUID) api.AppRegistration {
		t.Helper()
		return h.appRegistration(as, "contoso", id).AppRegistration
	}
	got := app(o.blake, o.export.Id)
	// Managed, as its self-rotation is on, which a member sees nothing more of.
	if !got.IsKeyVaultConnection || got.IsEntraConnection || got.IsMailConnection || !got.Managed || got.SelfRotation != nil {
		t.Errorf("its app registration, to a member: %+v", got)
	}
	if o.conn.IsKeyVaultConnection || app(o.blake, o.crm.Id).IsKeyVaultConnection {
		t.Error("another app registration is marked")
	}
	if n := len(slices.DeleteFunc(h.appRegistrations(o.blake, "contoso", ""), func(a api.AppRegistration) bool { return !a.IsKeyVaultConnection })); n != 1 {
		t.Errorf("the master list marks %d", n)
	}

	const refusal = "a Key Vault connection. Lookout keeps its client secret for itself"
	for what, res := range map[string]*response{
		"an Organization admin's claim": h.claim(o.avery, o.export.Id, o.ops.Id),
		"a claim request":               h.requestClaim(o.blake, o.export.Id, o.payments.Id, "Ours"),
		"approving one from before": h.call(o.avery, http.MethodPost, "/api/v1/orgs/contoso/claim-requests/"+decode[api.ClaimRequest](t, request).Id.String()+"/approve",
			api.DecideClaimRequestRequest{}),
	} {
		wantError(t, res, http.StatusConflict, "connection_app_registration")
		if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, refusal) {
			t.Errorf("%s: %q", what, msg)
		}
	}
	// Were one claimed all the same, it couldn't be bound or rotated.
	h.exec(`INSERT INTO key_vault_connections (organization_id, display_name, tenant_id, client_id, client_secret_ciphertext, client_secret_key_version)
		VALUES ($1, 'HR', $2, $3, '\x00', 1)`, o.orgID, o.contoso, o.hr.AppId)
	res = o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{KeyVaultSecretName: "again"})
	wantError(t, res, http.StatusConflict, "connection_app_registration")
	if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, refusal) {
		t.Errorf("bound: %q", msg)
	}
	added := h.graph.PasswordsAdded(o.contoso)
	var failure *bindings.RotationError
	if err := o.rotateNow(b.Id); !errors.As(err, &failure) || !strings.Contains(failure.Message, "connection's app registration") {
		t.Errorf("rotated: %v", err)
	}
	if h.graph.PasswordsAdded(o.contoso) != added {
		t.Error("a client secret was created on it")
	}
	h.exec(`DELETE FROM key_vault_connections WHERE display_name = 'HR'`)

	// Its client secrets aren't anyone's to attend to.
	h.exec(`UPDATE client_secrets SET end_at = now() - interval '1 day' WHERE app_registration_id = $1`, o.export.Id)
	summary := func() api.AppRegistrationSummary {
		t.Helper()
		res := h.get(o.avery.Client, "/api/v1/orgs/contoso/app-registration-summary")
		wantStatus(t, res, http.StatusOK)
		return decode[api.AppRegistrationSummary](t, res)
	}
	expired := func() (attention, listed int) {
		t.Helper()
		return h.count(`SELECT count(*) FROM attention_client_secret_view WHERE app_registration_id = $1`, o.export.Id),
			len(slices.DeleteFunc(h.appRegistrations(o.avery, "contoso", "hasExpiredUnmanagedClientSecrets=true"), func(a api.AppRegistration) bool { return a.Id != o.export.Id }))
	}
	// Nor is an orphaned one, which is listed with the connections' own
	// problems; an orphan sweep counts it a connection's.
	h.exec(`INSERT INTO orphaned_client_secrets (app_registration_id, key_id, organization_id, found_at)
		SELECT app_registration_id, key_id, $2, now() FROM client_secrets WHERE app_registration_id = $1 LIMIT 1`, o.export.Id, o.orgID)
	if n := h.count(`SELECT count(*) FROM attention_orphaned_client_secret_view WHERE app_registration_id = $1`, o.export.Id); n != 0 {
		t.Errorf("%d of its orphaned client secrets need attention with the app registrations', want 0", n)
	}
	problems, err := dbqOf(h).ListConnectionAttention(t.Context(), dbq.ListConnectionAttentionParams{OrganizationID: o.orgID, Now: time.Now(), Until: time.Now()})
	if err != nil || len(problems) != 1 || problems[0].Problem != "orphaned_client_secret" || problems[0].Connection != "key_vault" || problems[0].Name != "Export" ||
		problems[0].KeyVaultConnectionID == nil || *problems[0].KeyVaultConnectionID != writer.Id || problems[0].TenantID != nil {
		t.Errorf("the connections' problems: %+v, %v", problems, err)
	}
	h.exec(`DELETE FROM orphaned_client_secrets`)
	targets, err := dbqOf(h).ListOrphanSweepTargets(t.Context(), []uuid.UUID{o.export.Id, o.crm.Id})
	if err != nil || len(targets) != 2 {
		t.Fatalf("sweep targets: %v, %v", targets, err)
	}
	for _, target := range targets {
		if target.Connection != (target.ID == o.export.Id) {
			t.Errorf("a sweep of %s says it's a connection's: %v", target.DisplayName, target.Connection)
		}
	}
	during := summary()
	if a, l := expired(); a != 0 || l != 0 {
		t.Errorf("its expired client secrets count: %d, %d", a, l)
	}
	if n := h.count(`SELECT count(*) FROM app_registrations WHERE id = $1 AND connection_released_at IS NOT NULL`, o.export.Id); n != 0 {
		t.Error("it counts as released already")
	}
	wantStatus(t, o.removeKeyVaultConnection(writer), http.StatusNoContent)
	if a, l := expired(); a == 0 || l != 1 {
		t.Errorf("once it's removed they count: %d, %d", a, l)
	}
	after := summary()
	if after.ClientSecrets.ExpiredUnmanaged <= during.ClientSecrets.ExpiredUnmanaged || after.ClientSecrets.Total <= during.ClientSecrets.Total {
		t.Errorf("the summary: %+v, then %+v", during.ClientSecrets, after.ClientSecrets)
	}
	// They count as first seen then, so nobody's emailed of what passed before.
	if n := h.count(`SELECT count(*) FROM app_registrations WHERE id = $1 AND connection_released_at IS NOT NULL`, o.export.Id); n != 1 {
		t.Error("its release wasn't recorded")
	}
	if app(o.blake, o.export.Id).IsKeyVaultConnection {
		t.Error("it's still marked")
	}
	wantStatus(t, h.claim(o.avery, o.export.Id, o.ops.Id), http.StatusOK)
}

// TestKeyVaultConnectionAppFiresNothing covers the client secrets of a Key
// Vault connection's app registration: no unmanaged event fires for them, and
// no Subscription's rule matches it, until the connection's removed, and then
// only for what's still to pass.
func TestKeyVaultConnectionAppFiresNothing(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	matches := func() int {
		t.Helper()
		return h.preview(o.blake, api.SubscriptionRule{AppRegistrationNamePattern: new(o.export.DisplayName)}).MatchCount
	}
	if matches() != 1 {
		t.Fatal("no rule matches it to start with")
	}
	expired, expiring := uuid.New(), uuid.New()
	for key, end := range map[uuid.UUID]string{expired: "now() - interval '30 days'", expiring: "now() + interval '6 days'"} {
		h.exec(`INSERT INTO client_secrets (app_registration_id, key_id, display_name, end_at, first_synced_at)
			VALUES ($1, $2, 'writer', `+end+`, now() - interval '365 days')`, o.export.Id, key)
	}
	c := h.addKeyVaultConnection(o.avery, "Export writer", o.contoso, o.export.AppId, vaultWriterSecret)
	h.fire(h.lifecycle)
	if got := append(h.occurrences(expired), h.occurrences(expiring)...); len(got) != 0 {
		t.Errorf("while it's a connection's: %v", got)
	}
	if n := matches(); n != 0 {
		t.Errorf("a rule matches %d", n)
	}
	wantStatus(t, o.removeKeyVaultConnection(c), http.StatusNoContent)
	h.fire(h.lifecycle)
	if got := append(h.occurrences(expired), h.occurrences(expiring)...); len(got) != 0 {
		t.Errorf("what passed while it was a connection's fired: %v", got)
	}
	h.exec(`UPDATE app_registrations SET connection_released_at = NULL WHERE id = $1`, o.export.Id)
	h.fire(h.lifecycle)
	if len(h.occurrences(expired)) == 0 || len(h.occurrences(expiring)) == 0 || matches() != 1 {
		t.Error("without the connection nothing fires, so the test proves nothing")
	}
}

// TestKeyVaultConnectionMarksOnlyItsOwnOrganizations covers an Organization
// admin adding a Key Vault connection with the client ID of another
// Organization's app registration, which anyone can read in Entra: it marks
// nothing there, and stops nobody claiming or binding it.
func TestKeyVaultConnectionMarksOnlyItsOwnOrganizations(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	blake := h.createOrg(o.avery, "Fabrikam", "fabrikam-other")
	for _, client := range []uuid.UUID{o.hr.AppId, o.export.AppId, contosoSeed.ClientID, mailSettings(nil).ClientId} {
		wantStatus(t, h.call(o.avery, http.MethodPost, "/api/v1/orgs/fabrikam-other/key-vault-connections", api.CreateKeyVaultConnectionRequest{
			DisplayName: client.String(), TenantId: o.contoso, ClientId: client, ClientSecret: new("anything"),
		}), http.StatusCreated)
	}
	if n := h.count(`SELECT count(*) FROM key_vault_connections WHERE organization_id = $1`, blake.Id); n != 4 {
		t.Fatalf("%d added", n)
	}
	for _, a := range h.appRegistrations(o.avery, "contoso", "") {
		if a.IsKeyVaultConnection {
			t.Errorf("%s is marked by another Organization's connection", a.DisplayName)
		}
	}
	wantStatus(t, h.claim(o.avery, o.export.Id, o.ops.Id), http.StatusOK)
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{})
	wantStatus(t, res, http.StatusCreated)
	o.mustRotate()
	h.exec(`UPDATE client_secrets SET end_at = now() - interval '1 day' WHERE app_registration_id = $1`, o.export.Id)
	if n := h.count(`SELECT count(*) FROM attention_client_secret_view WHERE app_registration_id = $1`, o.export.Id); n == 0 {
		t.Error("its expired client secrets don't count")
	}
	// Nor does it stand in the way of the connections there.
	secret := mailSecret
	wantStatus(t, h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/mail-connection", mailSettings(&secret)), http.StatusOK)
	// And removing it changes nothing there.
	h.exec(`DELETE FROM key_vault_connections WHERE organization_id = $1`, blake.Id)
	if n := h.count(`SELECT count(*) FROM app_registrations WHERE connection_released_at IS NOT NULL`); n != 0 {
		t.Error("removing it released another Organization's app registration")
	}
}

// TestKeyVaultConnectionReachesAVault covers a Registered vault reached with a
// Key Vault connection, from registering it to rotating a binding on it:
// Microsoft Graph is reached as the app registration's Entra tenant, and the
// vault as the Key Vault connection alone, in another Entra tenant or the
// same one as an Entra connection.
func TestKeyVaultConnectionReachesAVault(t *testing.T) {
	t.Parallel()
	for _, same := range []bool{false, true} {
		t.Run(fmt.Sprintf("the app registration's Entra tenant %v", same), func(t *testing.T) {
			parallel(t)
			o := newBindingsOrg(t)
			h := o.h
			tenant := uuid.New()
			if same {
				tenant = o.contoso
			}
			c := o.writer(tenant)
			h.keyVault.SetVaultTenant(vaultURI(t, testVault).Name, tenant)
			v := o.registerOn("Payments production", testVault, keyVaultRef(c.Id))
			if got := v.Connection; got.Kind != api.VaultConnectionKindKeyVault || got.Id != c.Id || got.EntraTenantId != tenant ||
				got.DisplayName != "Vault writer" || got.ClientId != c.ClientId {
				t.Errorf("registered with %+v", got)
			}
			if v.LastTest == nil || !v.LastTest.Ok {
				t.Errorf("last test: %+v", v.LastTest)
			}
			if got := o.vaultCallers(testVault, 0); !slices.Equal(got, []uuid.UUID{c.ClientId}) {
				t.Errorf("registering it called the vault as %v", got)
			}
			uses := o.keyVaultConnection(c.Id).Uses
			if len(uses.Vaults) != 1 || uses.Vaults[0].Id != v.Id || uses.VaultBindingCount != 0 || uses.UnregisteredVaults || uses.UnregisteredBindingCount != 0 {
				t.Errorf("used by %+v", uses)
			}

			n, added := len(h.keyVault.Calls()), h.graph.PasswordsAdded(o.contoso)
			res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{RegisteredVaultId: &v.Id})
			wantStatus(t, res, http.StatusCreated)
			b := decode[api.RotationBinding](t, res)
			o.mustRotate()
			if got := o.vaultCallers(testVault, n); !slices.Equal(got, []uuid.UUID{c.ClientId}) {
				t.Errorf("binding and rotating called the vault as %v, want %v alone", got, c.ClientId)
			}
			if h.graph.PasswordsAdded(o.contoso) != added+1 {
				t.Error("no client secret was created in the app registration's Entra tenant")
			}
			if n := len(h.keyVault.Versions(vaultURI(t, testVault), b.KeyVaultSecretName)); n != 1 {
				t.Errorf("%d versions written", n)
			}
			if got := o.hrBinding(); got.Warning != nil || got.LastError != nil {
				t.Errorf("after rotating: %v, %v", got.Warning, got.LastError)
			}
			if got := o.keyVaultConnection(c.Id).Uses; got.VaultBindingCount != 1 {
				t.Errorf("used by %+v", got)
			}
			for _, e := range o.connections().EntraConnections {
				if len(e.Uses.Vaults) != 0 || e.Uses.VaultBindingCount != 0 || e.Uses.UnregisteredBindingCount != 0 {
					t.Errorf("%s's Entra connection is used by %+v", e.DisplayName, e.Uses)
				}
			}

			// Its test, and a failure's advice, name the connection to admins.
			vault := vaultURI(t, testVault)
			now := time.Now()
			h.keyVaults.Now = func() time.Time { return now }
			name := fmt.Sprintf("the Key Vault connection Vault writer (client ID %s)", c.ClientId)
			for p, says := range map[azure.KeyVaultProblem]string{
				azure.KeyVaultForbidden: "Grant " + name + " Key Vault Secrets Officer",
				azure.KeyVaultWrongTenant: "This vault is not in the Entra tenant (tenant ID " + tenant.String() + ") of the Key Vault connection Vault writer, so it doesn't accept the token of " + name +
					". Choose a connection of the vault's own Entra tenant.",
				azure.KeyVaultConnection: "T" + name[1:] + " couldn't get a token for Key Vault. Entra rejected the client secret.",
			} {
				now = now.Add(time.Minute)
				h.keyVault.FailVault(vault.Name, p)
				res := h.call(o.avery, http.MethodPost, keyVaultPath(v.Id)+"/test", nil)
				wantStatus(t, res, http.StatusOK)
				got := decode[api.RegisteredVaultTest](t, res)
				if !strings.Contains(got.Message, says) || strings.Contains(got.Message, "Entra connection") || strings.Contains(got.Message, "Entra tenants page") {
					t.Errorf("%s: %q", p, got.Message)
				}
				// And as it's read again.
				last := o.vaultDetail(v.Id).Vault.LastTest
				if last == nil || last.Ok || !strings.Contains(last.Message, name) || strings.Contains(last.Message, "Entra connection") {
					t.Errorf("%s, read again: %+v", p, last)
				}
			}
			h.keyVault.FailVault(vault.Name, "")
		})
	}
}

// TestVaultConnectionIDsAudited covers the IDs of the connections that
// registering a vault and changing its connection record, by kind, so the
// audit log can link them (#294): a Key Vault connection's in
// keyVaultConnectionId, and an Entra connection's as its Entra tenant.
func TestVaultConnectionIDsAudited(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	c, d := o.writer(o.contoso), h.addKeyVaultConnection(o.avery, "Second writer", o.contoso, uuid.New(), "second")
	details := func(after int64, want audit.Action) map[string]any {
		t.Helper()
		entries := h.auditEntriesAfter(after)
		if !slices.Equal(actions(entries), []audit.Action{want}) {
			t.Fatalf("audited %v, want %s", actions(entries), want)
		}
		var out map[string]any
		if err := json.Unmarshal(entries[0].details, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	last := h.lastAuditID()
	res := h.call(o.avery, http.MethodPost, keyVaultsPath, api.RegisterKeyVaultRequest{
		Name: "Payments production", VaultUri: testVault, Connection: *keyVaultRef(c.Id), Sharing: selectedTeams(),
	})
	wantStatus(t, res, http.StatusCreated)
	v := decode[api.RegisteredVault](t, res)
	if got := details(last, audit.KeyVaultRegistered); got["keyVaultConnectionId"] != c.Id.String() || got["connectionKind"] != "key_vault" {
		t.Errorf("registered with a Key Vault connection: %v", got)
	}

	ids := func(changes any) (kv, entra any) {
		t.Helper()
		m, _ := changes.(map[string]any)
		return m["keyVaultConnectionId"], m["entraTenantId"]
	}
	pair := func(from, to any) map[string]any { return map[string]any{"from": from, "to": to} }
	for _, step := range []struct {
		to        *api.VaultConnectionRef
		kv, entra map[string]any
	}{
		{entraRef(o.contoso), pair(c.Id.String(), nil), pair(nil, o.contoso.String())},
		{keyVaultRef(d.Id), pair(nil, d.Id.String()), pair(o.contoso.String(), nil)},
		{keyVaultRef(c.Id), pair(d.Id.String(), c.Id.String()), pair(nil, nil)},
	} {
		last := h.lastAuditID()
		wantStatus(t, o.updateVault(v.Id, api.UpdateRegisteredVaultRequest{Connection: step.to}), http.StatusOK)
		kv, entra := ids(details(last, audit.KeyVaultConnectionChanged)["changes"])
		if !reflect.DeepEqual(kv, step.kv) || !reflect.DeepEqual(entra, step.entra) {
			t.Errorf("changed to %v: keyVaultConnectionId %v, entraTenantId %v; want %v and %v", *step.to, kv, entra, step.kv, step.entra)
		}
	}

	// An Entra connection is the entry's Entra tenant, with no Key Vault
	// connection's ID.
	last = h.lastAuditID()
	res = h.call(o.avery, http.MethodPost, keyVaultsPath, api.RegisterKeyVaultRequest{
		Name: "Other", VaultUri: otherVault, Connection: *entraRef(o.contoso), Sharing: selectedTeams(),
	})
	wantStatus(t, res, http.StatusCreated)
	got := details(last, audit.KeyVaultRegistered)
	if _, ok := got["keyVaultConnectionId"]; ok {
		t.Errorf("registered with an Entra connection: %v", got)
	}
	if e := h.auditEntriesAfter(last)[0]; e.tenant == nil || *e.tenant != o.contoso {
		t.Errorf("registered with an Entra connection, related to Entra tenant %v", e.tenant)
	}
}

// TestVaultSwitchedBetweenKindsInTheSameEntraTenant covers a vault switched
// between an Entra connection and a Key Vault connection in the same Entra
// tenant: they're two identities, so the new one isn't verified until it
// writes, whether the vault is switched between rotations or during one.
func TestVaultSwitchedBetweenKindsInTheSameEntraTenant(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	c, d := o.writer(o.contoso), h.addKeyVaultConnection(o.avery, "Second writer", o.contoso, uuid.New(), "second")
	v := o.paymentsVault(selectedTeams(o.payments.Id))
	b := o.onVault(v)
	if err := o.rotateNow(b.Id); err != nil {
		t.Fatal(err)
	}
	unverified := func() bool { return o.hrBinding().Warning != nil }
	if unverified() {
		t.Fatal("not verified to start with")
	}
	clientOf := map[api.VaultConnectionRef]uuid.UUID{*entraRef(o.contoso): contosoSeed.ClientID, *keyVaultRef(c.Id): c.ClientId, *keyVaultRef(d.Id): d.ClientId}
	change := func(to *api.VaultConnectionRef) {
		t.Helper()
		n, last := len(h.keyVault.Calls()), h.lastAuditID()
		at := o.vaultDetail(v.Id).Vault.Version
		res := o.updateVault(v.Id, api.UpdateRegisteredVaultRequest{Connection: to})
		wantStatus(t, res, http.StatusOK)
		got := decode[api.RegisteredVault](t, res)
		if got.Connection.Kind != to.Kind || got.Connection.Id != to.Id || got.Connection.EntraTenantId != o.contoso || got.Connection.ClientId != clientOf[*to] || got.Version != at+1 {
			t.Errorf("changed to %+v", got)
		}
		if callers := o.vaultCallers(testVault, n); !slices.Equal(callers, []uuid.UUID{clientOf[*to]}) {
			t.Errorf("it was checked as %v", callers)
		}
		if entries := h.auditEntriesAfter(last); !slices.Equal(actions(entries), []audit.Action{audit.KeyVaultConnectionChanged}) {
			t.Errorf("audited %v", actions(entries))
		}
	}
	for _, to := range []*api.VaultConnectionRef{keyVaultRef(c.Id), keyVaultRef(d.Id), entraRef(o.contoso), keyVaultRef(c.Id)} {
		// Between rotations.
		change(to)
		if !unverified() {
			t.Errorf("switched to %v, it shows as verified", to)
		}
		n := len(h.keyVault.Calls())
		if err := o.rotateNow(b.Id); err != nil {
			t.Fatal(err)
		}
		if callers := o.vaultCallers(testVault, n); !slices.Equal(callers, []uuid.UUID{clientOf[*to]}) {
			t.Errorf("rotated as %v, want %v", callers, clientOf[*to])
		}
		if unverified() {
			t.Errorf("a write with %v didn't verify it", to)
		}
	}
	// The same again is no change.
	at := o.vaultDetail(v.Id).Vault.Version
	wantStatus(t, o.updateVault(v.Id, api.UpdateRegisteredVaultRequest{Connection: keyVaultRef(c.Id)}), http.StatusOK)
	if o.vaultDetail(v.Id).Vault.Version != at || unverified() {
		t.Error("the same connection changed it")
	}
	// During one: it wrote with the old one.
	for _, to := range []*api.VaultConnectionRef{entraRef(o.contoso), keyVaultRef(c.Id), keyVaultRef(d.Id)} {
		h.hooks.beforeSetSecret = func() { h.hooks.beforeSetSecret = nil; change(to) }
		if err := o.rotateNow(b.Id); err != nil {
			t.Fatal(err)
		}
		if !unverified() {
			t.Errorf("a write with the old connection verified %v", to)
		}
		if n := h.count(`SELECT count(*) FROM rotation_bindings b JOIN registered_vaults v ON v.id = b.registered_vault_id
			WHERE b.id = $1 AND b.vault_verified_at <= v.connection_changed_at`, b.Id); n != 1 {
			t.Error("a write with the old connection isn't recorded as one, before the new one")
		}
		if err := o.rotateNow(b.Id); err != nil {
			t.Fatal(err)
		}
		if unverified() {
			t.Errorf("a write with %v didn't verify it", to)
		}
	}
	// A new client secret is the same identity: nothing to verify again.
	wantStatus(t, o.patchKeyVaultConnection(d.Id, api.UpdateKeyVaultConnectionRequest{Version: 1, ClientSecret: new("replaced")}), http.StatusOK)
	if unverified() || o.vaultDetail(v.Id).Vault.LastTest == nil {
		t.Error("a new client secret unverified it")
	}
	if err := o.rotateNow(b.Id); err != nil {
		t.Fatal(err)
	}
}

// TestVaultSwitchedBetweenLeaseAndConnection covers a Registered vault switched
// to a connection of the other kind, in the same Entra tenant, once a rotation
// has taken its lease and before it asks which connection to use: it writes
// with the new one, and that's the one the write verifies. Switched back before
// it writes, it verifies neither.
func TestVaultSwitchedBetweenLeaseAndConnection(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		what string
		// from and to are of the two kinds; back switches it back.
		toKeyVault, back bool
	}{
		{"to a Key Vault connection", true, false},
		{"to an Entra connection", false, false},
		{"to a Key Vault connection, and back", true, true},
		{"to an Entra connection, and back", false, true},
	} {
		t.Run(tc.what, func(t *testing.T) {
			parallel(t)
			o := newBindingsOrg(t)
			h := o.h
			c := o.writer(o.contoso)
			from, to, writesAs := entraRef(o.contoso), keyVaultRef(c.Id), c.ClientId
			if !tc.toKeyVault {
				from, to, writesAs = to, from, contosoSeed.ClientID
			}
			v := o.registerOn("Payments production", testVault, from)
			b := o.onVault(v)
			if err := o.rotateNow(b.Id); err != nil {
				t.Fatal(err)
			}
			// Switching it doesn't verify the binding, whichever it wrote with.
			hook := &queryHook{name: "GetRegisteredVaultConnection"}
			rotator, err := bindings.NewRotator(o.poolWith(hook), bindings.RotatorOptions{
				Keys: h.keys, Graph: h.graph, KeyVault: hookKeyVault{KeyVault: h.keyVault, h: h.hooks}, Recorder: h.recorder,
			})
			if err != nil {
				t.Fatal(err)
			}
			switchTo := func(ref *api.VaultConnectionRef) {
				wantStatus(t, o.updateVault(v.Id, api.UpdateRegisteredVaultRequest{Connection: ref}), http.StatusOK)
			}
			switched := false
			hook.do = func() {
				if n := h.count(`SELECT count(*) FROM rotation_bindings WHERE id = $1 AND rotation_lease IS NOT NULL`, b.Id); n != 1 {
					t.Error("it hasn't taken its lease")
				}
				switched = true
				switchTo(to)
			}
			if tc.back {
				h.hooks.beforeSetSecret = func() { h.hooks.beforeSetSecret = nil; switchTo(from) }
			}
			h.exec(`UPDATE rotation_bindings SET rotation_requested_at = now() WHERE id = $1`, b.Id)
			if outcome, err := rotator.Rotate(t.Context(), b.Id); err != nil || outcome != bindings.OutcomeRotated {
				t.Fatalf("%s, %v", outcome, err)
			}
			if !switched {
				t.Fatal("the vault wasn't switched")
			}
			writes := h.keyVault.Calls()
			if got := writes[len(writes)-1]; got.ClientID != writesAs && !tc.back {
				t.Errorf("it wrote as %s, want %s", got.ClientID, writesAs)
			}
			if w := o.detail(o.hr.Id).Bindings[0].Warning; (w != nil) != tc.back {
				t.Errorf("the warning is %s", deref(w))
			}
			if err := o.rotateNow(b.Id); err != nil {
				t.Fatal(err)
			}
			if w := o.detail(o.hr.Id).Bindings[0].Warning; w != nil {
				t.Errorf("once it wrote with its own, the warning is %s", *w)
			}
		})
	}
}

// TestVaultConnectionOfAnotherKindWhileChecked covers a vault given another
// connection, of another kind or with the same client ID, while Lookout tests
// it or changes it: what it checked isn't stored as the new one's.
func TestVaultConnectionOfAnotherKindWhileChecked(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	// The same app registration, signed in to in two Entra tenants.
	client := uuid.New()
	c, d := h.addKeyVaultConnection(o.avery, "First", o.contoso, client, "x"), h.addKeyVaultConnection(o.avery, "Second", o.fabr, client, "x")
	v := o.registerOn("Payments production", testVault, keyVaultRef(c.Id))
	give := func(entra, keyVault *uuid.UUID) func() {
		return func() {
			h.exec(`UPDATE registered_vaults SET entra_tenant_id = $2, key_vault_connection_id = $3, version = version + 1 WHERE id = $1`, v.Id, entra, keyVault)
		}
	}
	now := time.Now()
	h.keyVaults.Now = func() time.Time { return now }
	test := func() *response {
		now = now.Add(time.Minute)
		return h.call(o.avery, http.MethodPost, keyVaultPath(v.Id)+"/test", nil)
	}
	during := func(f func(), call func() *response) *response {
		t.Helper()
		h.hooks.afterCheck = func() { h.hooks.afterCheck = nil; f() }
		return call()
	}
	tested := v.LastTest.TestedAt
	for what, to := range map[string]func(){
		"an Entra connection":                       give(&o.contoso, nil),
		"a Key Vault connection with its client ID": give(nil, &d.Id),
	} {
		wantError(t, during(to, test), http.StatusConflict, "key_vault_changed")
		if n := h.count(`SELECT count(*) FROM registered_vaults WHERE last_tested_at = $1`, tested); n != 1 {
			t.Errorf("%s: a test with another connection was stored", what)
		}
		give(nil, &c.Id)()
	}
	// Reached with one again, it's stored.
	wantStatus(t, test(), http.StatusOK)
	// And a connection that's gone once it was checked isn't saved.
	wantError(t, during(func() { h.exec(`DELETE FROM key_vault_connections WHERE id = $1`, d.Id) }, func() *response {
		return o.updateVault(v.Id, api.UpdateRegisteredVaultRequest{Connection: keyVaultRef(d.Id)})
	}), http.StatusConflict, "key_vault_changed")
	wantError(t, o.updateVault(v.Id, api.UpdateRegisteredVaultRequest{Connection: keyVaultRef(d.Id)}), http.StatusNotFound, "connection_not_found")
	// One kind's ID is no other's.
	for _, ref := range []*api.VaultConnectionRef{keyVaultRef(o.contoso), entraRef(c.Id)} {
		wantError(t, o.updateVault(v.Id, api.UpdateRegisteredVaultRequest{Connection: ref}), http.StatusNotFound, "connection_not_found")
		wantError(t, h.call(o.avery, http.MethodPatch, settingsPath, api.UpdateKeyVaultSettingsRequest{
			UnregisteredVaults: api.UnregisteredVaultsAllowed, UnregisteredVaultConnection: ref, Version: h.keyVaultSettings(o.avery, "contoso").Version,
		}), http.StatusNotFound, "connection_not_found")
	}
}

// TestKeyVaultConnectionForUnregisteredVaults covers the setting naming a Key
// Vault connection: it's recorded on each binding, one whose app registration
// is in the same Entra tenant too, which keeps it whatever the setting says
// later, and its vault is reached with it alone.
func TestKeyVaultConnectionForUnregisteredVaults(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	orders := o.orders()
	c := o.writer(o.contoso)
	last := h.lastAuditID()
	o.setConnection(keyVaultRef(c.Id))
	set := h.keyVaultSettings(o.avery, "contoso").UnregisteredVaultConnection
	if set == nil || *set != (api.VaultConnection{Kind: api.VaultConnectionKindKeyVault, Id: c.Id, EntraTenantId: o.contoso, DisplayName: "Vault writer"}) {
		t.Errorf("the setting names %+v", set)
	}
	entries := h.auditEntriesAfter(last)
	if len(entries) != 1 || entries[0].action != string(audit.KeyVaultSettingsUpdated) {
		t.Errorf("audited %+v", entries)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE id > $1 AND details->'to'->>'keyVaultConnectionId' = $2 AND details->'to'->>'connection' = 'Vault writer'`, last, c.Id.String()); n != 1 {
		t.Error("the entry doesn't name it")
	}

	n := len(h.keyVault.Calls())
	// hr-portal is in the connection's own Entra tenant; orders isn't.
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{KeyVaultSecretName: "hr"})
	wantStatus(t, res, http.StatusCreated)
	hr := decode[api.RotationBinding](t, res)
	res = o.createBinding(o.blake, orders, *orders.ClientSecrets[0].DisplayName, api.CreateRotationBindingRequest{KeyVaultSecretName: "orders"})
	wantStatus(t, res, http.StatusCreated)
	other := decode[api.RotationBinding](t, res)
	o.wantRecordedWriter("in its own Entra tenant", hr.Id, &c.Id)
	o.wantRecordedWriter("in another", other.Id, &c.Id)
	o.mustRotate()
	if got := o.vaultCallers(testVault, n); !slices.Equal(got, []uuid.UUID{c.ClientId}) {
		t.Errorf("the vault was called as %v, want %v alone", got, c.ClientId)
	}
	if got := o.keyVaultConnection(c.Id).Uses; !got.UnregisteredVaults || got.UnregisteredBindingCount != 2 || len(got.Vaults) != 0 {
		t.Errorf("used by %+v", got)
	}
	for _, e := range o.connections().EntraConnections {
		if e.Uses.UnregisteredBindingCount != 0 || e.Uses.UnregisteredVaults {
			t.Errorf("%s's Entra connection is used by %+v", e.DisplayName, e.Uses)
		}
	}
	list := decode[api.UnregisteredVaultList](t, h.get(o.avery.Client, "/api/v1/orgs/contoso/unregistered-vaults"))
	if len(list.Vaults) != 1 || len(list.Vaults[0].Connections) != 1 || list.Vaults[0].Connections[0] != *set {
		t.Errorf("the unregistered vaults: %+v", list)
	}

	// The setting changed, to the Entra connection of the same Entra tenant,
	// the binding keeps it, through an edit and a rotation. One made now
	// doesn't have it.
	o.setConnection(entraRef(o.contoso))
	n = len(h.keyVault.Calls())
	wantStatus(t, o.putHR(o.blake, hr, api.UpdateRotationBindingRequest{VaultUri: new(testVault), KeyVaultSecretName: "hr", Schedule: days{Lifetime: new(90)}.in(hr.Schedule)}), http.StatusOK)
	o.wantRecordedWriter("edited", hr.Id, &c.Id)
	if err := o.rotateNow(hr.Id); err != nil {
		t.Fatal(err)
	}
	if got := o.vaultCallers(testVault, n); !slices.Equal(got, []uuid.UUID{c.ClientId}) {
		t.Errorf("after the setting changed the vault was called as %v", got)
	}
	n = len(h.keyVault.Calls())
	// Moved, it records the setting as it is: nothing, for its own Entra
	// tenant's Entra connection.
	wantStatus(t, o.putHR(o.blake, hr, api.UpdateRotationBindingRequest{VaultUri: new(otherVault), KeyVaultSecretName: "hr"}), http.StatusOK)
	o.wantRecordedWriter("moved", hr.Id, nil)
	o.wantRecorded("moved", hr.Id, nil)
	o.mustRotate()
	if got := o.vaultCallers(otherVault, n); !slices.Equal(got, []uuid.UUID{contosoSeed.ClientID}) {
		t.Errorf("moved, the vault was called as %v", got)
	}
	// Moved onto a Registered vault, it records none either way.
	o.setConnection(keyVaultRef(c.Id))
	v := o.registerOn("Third", thirdVault, entraRef(o.contoso))
	wantStatus(t, h.call(o.blake, http.MethodPut, bindingPath(orders.Id, other.Id), api.UpdateRotationBindingRequest{RegisteredVaultId: &v.Id, KeyVaultSecretName: "orders", Schedule: other.Schedule}), http.StatusOK)
	o.wantRecordedWriter("on a Registered vault", other.Id, nil)
}

// TestSettingSwitchedBetweenKindsInTheSameEntraTenant covers the setting
// changing between an Entra connection and a Key Vault connection of the app
// registration's own Entra tenant while Lookout checks the vault, and a
// binding moved away and back between them while it rotates: each is another
// connection, though both are in one Entra tenant.
func TestSettingSwitchedBetweenKindsInTheSameEntraTenant(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	c, d := o.writer(o.contoso), h.addKeyVaultConnection(o.avery, "Second writer", o.contoso, uuid.New(), "second")
	for _, tc := range []struct {
		what     string
		from, to *api.VaultConnectionRef
		saved    bool
	}{
		{"to a Key Vault connection", entraRef(o.contoso), keyVaultRef(c.Id), false},
		{"to a Key Vault connection, from each one's own", nil, keyVaultRef(c.Id), false},
		{"to the Entra connection", keyVaultRef(c.Id), entraRef(o.contoso), false},
		{"to each one's own", keyVaultRef(c.Id), nil, false},
		{"to another Key Vault connection", keyVaultRef(c.Id), keyVaultRef(d.Id), false},
		{"to nothing else", keyVaultRef(c.Id), keyVaultRef(c.Id), true},
	} {
		o.setConnection(tc.from)
		ran := false
		h.hooks.afterCheck = func() { h.hooks.afterCheck = nil; ran = true; o.setConnection(tc.to) }
		res := o.onHR(o.blake, api.CreateRotationBindingRequest{})
		if !ran {
			t.Fatalf("%s: the vault wasn't checked", tc.what)
		}
		if tc.saved {
			wantStatus(t, res, http.StatusCreated)
			continue
		}
		wantError(t, res, http.StatusConflict, "binding_changed")
		if n := h.count(`SELECT count(*) FROM rotation_bindings`); n != 0 {
			t.Errorf("%s: a binding was saved", tc.what)
		}
	}
	b := o.hrBinding()
	o.wantRecordedWriter("created", b.Id, &c.Id)
	verified := func() bool {
		return h.count(`SELECT count(*) FROM rotation_bindings WHERE id = $1 AND vault_verified_at IS NOT NULL`, b.Id) == 1
	}
	awayAndBack := func(to *api.VaultConnectionRef) func() {
		return func() {
			h.hooks.beforeSetSecret = nil
			wantStatus(t, o.putHR(o.blake, b, api.UpdateRotationBindingRequest{VaultUri: new(thirdVault)}), http.StatusOK)
			o.setConnection(to)
			wantStatus(t, o.putHR(o.blake, b, api.UpdateRotationBindingRequest{VaultUri: new(testVault)}), http.StatusOK)
		}
	}
	for _, to := range []*api.VaultConnectionRef{nil, keyVaultRef(c.Id), keyVaultRef(d.Id), entraRef(o.contoso), keyVaultRef(c.Id)} {
		h.hooks.beforeSetSecret = awayAndBack(to)
		if err := o.rotateNow(b.Id); err != nil {
			t.Fatal(err)
		}
		if verified() {
			t.Errorf("a write with another connection verified %v", to)
		}
		o.mustRotate()
		if !verified() {
			t.Errorf("a write with %v didn't verify it", to)
		}
	}
	// Moved back with the same one, the write counts.
	h.hooks.beforeSetSecret = awayAndBack(keyVaultRef(c.Id))
	if err := o.rotateNow(b.Id); err != nil {
		t.Fatal(err)
	}
	if !verified() {
		t.Error("a write with its own connection didn't verify it")
	}
}

// TestKeyVaultConnectionInUse covers removing a Key Vault connection that
// Lookout reaches vaults with: refused, saying each way and what to do.
func TestKeyVaultConnectionInUse(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	c := o.writer(o.contoso)
	refused := func(what string, says ...string) {
		t.Helper()
		before := h.lastAuditID()
		res := o.removeKeyVaultConnection(c)
		wantError(t, res, http.StatusConflict, "connection_in_use")
		if msg := decode[api.Error](t, res).Message; msg != strings.Join(append(says, "Then remove the Key Vault connection."), " ") {
			t.Errorf("%s: %q", what, msg)
		}
		if h.lastAuditID() != before || h.count(`SELECT count(*) FROM key_vault_connections WHERE id = $1`, c.Id) != 1 {
			t.Errorf("%s: it was removed", what)
		}
	}
	const (
		vault   = "The Registered vault Payments production uses this Key Vault connection. Give it another connection, or remove it, under Administration › Key Vaults."
		vaults  = "Registered vaults use this Key Vault connection: Other, Payments production. Give each another connection, or remove it, under Administration › Key Vaults."
		setting = "The setting for unregistered vaults names this Key Vault connection. Choose another connection for it under Administration › Key Vaults."
		one     = "1 Rotation binding, on the app registration Contoso HR Portal, reaches an unregistered vault with this Key Vault connection. " +
			"Move it to a Registered vault with another connection, or release its app registration, which deletes it."
		two = "2 Rotation bindings, on the app registrations Contoso Build Pipeline, Contoso HR Portal, reach unregistered vaults with this Key Vault connection. By Team: Payments 2. " +
			"Move each to a Registered vault with another connection, or release its app registration, which deletes it."
	)
	v := o.registerOn("Payments production", testVault, keyVaultRef(c.Id))
	refused("a vault", vault)
	w := o.registerOn("Other", otherVault, keyVaultRef(c.Id))
	refused("two vaults", vaults)
	wantStatus(t, o.updateVault(w.Id, api.UpdateRegisteredVaultRequest{Connection: entraRef(o.contoso)}), http.StatusOK)
	o.setConnection(keyVaultRef(c.Id))
	refused("a vault and the setting", vault, setting)
	res := o.onHR(o.blake, api.CreateRotationBindingRequest{VaultUri: new(thirdVault), KeyVaultSecretName: "hr"})
	wantStatus(t, res, http.StatusCreated)
	hr := decode[api.RotationBinding](t, res)
	refused("all three", vault, setting, one)
	wantStatus(t, o.createBinding(o.blake, o.build, *o.build.ClientSecrets[0].DisplayName, api.CreateRotationBindingRequest{
		AdoptCurrentValue: new(true), VaultUri: new(thirdVault), KeyVaultSecretName: "build",
	}), http.StatusCreated)
	wantStatus(t, o.updateVault(v.Id, api.UpdateRegisteredVaultRequest{Connection: entraRef(o.contoso)}), http.StatusOK)
	// It names it as much when it has no effect.
	wantStatus(t, h.call(o.avery, http.MethodPatch, settingsPath, api.UpdateKeyVaultSettingsRequest{
		UnregisteredVaults: api.UnregisteredVaultsRegisteredOnly, UnregisteredVaultConnection: keyVaultRef(c.Id), Version: h.keyVaultSettings(o.avery, "contoso").Version,
	}), http.StatusOK)
	refused("the setting, off, and bindings", setting, two)
	o.setConnection(nil)
	refused("bindings", two)
	// What it says to do works. Then nothing stands in the way, not the Entra
	// tenant's either: removing that leaves the connection.
	wantStatus(t, o.putHR(o.blake, hr, api.UpdateRotationBindingRequest{RegisteredVaultId: &v.Id, KeyVaultSecretName: "hr"}), http.StatusOK)
	wantStatus(t, h.release(o.blake, o.build.Id), http.StatusOK)
	wantStatus(t, o.removeKeyVaultConnection(c), http.StatusNoContent)
}

// TestKeyVaultConnectionOutlivesItsEntraTenant covers removing the Entra
// tenant a Key Vault connection signs in to: it isn't what Lookout reaches the
// vault with, so nothing refuses it, the bindings of its own app registrations
// go with it, and the connection stays.
func TestKeyVaultConnectionOutlivesItsEntraTenant(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	orders := o.orders()
	c := o.writer(o.fabr)
	v := o.registerOn("Payments production", testVault, keyVaultRef(c.Id))
	o.setConnection(keyVaultRef(c.Id))
	wantStatus(t, o.onOrders(orders, api.CreateRotationBindingRequest{VaultUri: new(thirdVault), KeyVaultSecretName: "orders"}), http.StatusCreated)
	res := o.onHR(o.blake, api.CreateRotationBindingRequest{RegisteredVaultId: &v.Id})
	wantStatus(t, res, http.StatusCreated)
	wantStatus(t, o.removeTenant(o.fabr), http.StatusNoContent)
	if n := h.count(`SELECT count(*) FROM rotation_bindings`); n != 1 {
		t.Errorf("%d bindings left, want hr-portal's", n)
	}
	got := o.keyVaultConnection(c.Id)
	if got.EntraTenantName != nil || got.TenantId != o.fabr || len(got.Uses.Vaults) != 1 {
		t.Errorf("the connection: %+v", got)
	}
	if err := o.rotateNow(decode[api.RotationBinding](t, res).Id); err != nil {
		t.Errorf("a rotation with it: %v", err)
	}
}

// TestKeyVaultConnectionUsedSinceItWasChecked covers the database refusing to
// remove a Key Vault connection whose use Lookout's own check missed: it
// answers as it would have.
func TestKeyVaultConnectionUsedSinceItWasChecked(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	c := o.writer(o.contoso)
	v := o.paymentsVault(selectedTeams())
	wantStatus(t, o.onHR(o.blake, api.CreateRotationBindingRequest{VaultUri: new(thirdVault)}), http.StatusCreated)
	for what, hook := range map[string]*connHook{
		"a vault":     {sql: `UPDATE registered_vaults SET entra_tenant_id = NULL, key_vault_connection_id = $1 WHERE id = $2`, args: []any{c.Id, v.Id}},
		"the setting": {sql: `UPDATE organizations SET unregistered_vault_key_vault_connection_id = $1 WHERE id = $2`, args: []any{c.Id, o.orgID}},
		"a binding":   {sql: `UPDATE rotation_bindings SET vault_key_vault_connection_id = $1`, args: []any{c.Id}},
	} {
		hook.name = "DeleteKeyVaultConnection"
		svc := kvconn.New(o.poolWith(hook), h.keys, h.keyVault, h.jobs, slog.New(slog.DiscardHandler))
		err := svc.Remove(t.Context(), tenancy.Membership{OrgID: o.orgID, AccountID: o.avery.accountID, Role: tenancy.RoleAdmin}, c.Id, c.DisplayName)
		if !hook.ran || hook.err != nil {
			t.Fatalf("%s: ran %v, %v", what, hook.ran, hook.err)
		}
		if _, ok := errors.AsType[*kvconn.InUseError](err); !ok {
			t.Errorf("%s: %v, want it in use", what, err)
		}
		if n := h.count(`SELECT count(*) FROM key_vault_connections WHERE id = $1`, c.Id); n != 1 {
			t.Fatalf("%s: it was removed", what)
		}
	}
}

// poolWith is the harness's pool with a tracer, which sees every query.
func (o *bindingsOrg) poolWith(tracer pgx.QueryTracer) *pgxpool.Pool {
	o.h.t.Helper()
	cfg := o.h.pool.Config()
	cfg.MaxConns, cfg.ConnConfig.Tracer = 4, tracer
	pool, err := pgxpool.NewWithConfig(o.h.t.Context(), cfg)
	if err != nil {
		o.h.t.Fatal(err)
	}
	o.h.t.Cleanup(pool.Close)
	return pool
}

// TestKeyVaultConnectionGoneBeforeCheck covers the Key Vault connection the
// setting named being removed once Lookout has read the setting, and before
// it reads the connection: no vault is called, by any connection.
func TestKeyVaultConnectionGoneBeforeCheck(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	c := o.writer(o.contoso)
	o.setConnection(keyVaultRef(c.Id))
	hook := &queryHook{name: "GetKeyVaultConnection"}
	svc := bindings.New(o.poolWith(hook), h.keys, h.keyVault, h.jobs, nil, nil)
	gone := false
	hook.do = func() {
		gone = true
		o.setConnection(nil)
		wantStatus(t, o.removeKeyVaultConnection(c), http.StatusNoContent)
	}
	calls := len(h.keyVault.Calls())
	_, err := svc.Create(t.Context(), tenancy.Membership{OrgID: o.orgID, AccountID: o.blake.accountID, Role: tenancy.RoleMember}, o.hr.Id, bindings.NewBinding{
		Settings: bindings.Settings{VaultURI: new(testVault), KeyVaultSecretName: "hr"}, ClientSecretID: secretID(t, o.hr, "hr-portal"), AdoptCurrentValue: true,
	})
	if !gone || !errors.Is(err, bindings.ErrVaultChanged) {
		t.Errorf("removed: %v; failed with %v", gone, err)
	}
	if len(h.keyVault.Calls()) != calls || h.count(`SELECT count(*) FROM rotation_bindings`) != 0 {
		t.Error("a vault was called, or a binding saved")
	}
}

// TestKeyVaultConnectionLocks covers changes that need a Key Vault connection's
// row, or its app registration's, racing each other, the reseal, a rotation
// recording its outcome, claims and a sync: each waits for the other or doesn't
// need to, and none deadlocks. Each has its own connections to the database, as
// it would in another process.
func TestKeyVaultConnectionLocks(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	log := slog.New(slog.DiscardHandler)
	k := o.addKeyVaultApp(o.contoso, "Vault writer", 90)
	c := k.KeyVaultConnection
	o.setConnection(keyVaultRef(c.Id))
	res := o.createBinding(o.blake, o.build, *o.build.ClientSecrets[0].DisplayName, api.CreateRotationBindingRequest{
		AdoptCurrentValue: new(true), VaultUri: new(thirdVault), KeyVaultSecretName: "build",
	})
	// It records c, so c is always in use.
	wantStatus(t, res, http.StatusCreated)
	v := o.registerOn("Payments production", testVault, keyVaultRef(c.Id))
	b := o.onVault(v)
	rotated, _ := masterKeys(h)
	var keyVersion int32
	var sealed []byte
	if err := h.pool.QueryRow(t.Context(), `SELECT client_secret_key_version, client_secret_ciphertext FROM key_vault_connections WHERE id = $1`, c.Id).Scan(&keyVersion, &sealed); err != nil {
		t.Fatal(err)
	}
	admin := tenancy.Membership{OrgID: o.orgID, AccountID: o.avery.accountID, Role: tenancy.RoleAdmin}
	ctx, process := t.Context(), func() *pgxpool.Pool { return dbtest.OtherProcess(t, h.pool) }
	connections := func(pool *pgxpool.Pool) *kvconn.Service {
		svc := kvconn.New(pool, rotated, h.keyVault, h.jobs, log)
		now := time.Now()
		svc.Now = func() time.Time { now = now.Add(time.Hour); return now }
		return svc
	}

	var done sync.WaitGroup
	fail := make(chan error, 200)
	const rounds = 12
	run := func(what string, f func(i int) error) {
		done.Go(func() {
			for i := range rounds {
				if err := f(i); err != nil {
					fail <- fmt.Errorf("%s, round %d: %w", what, i, err)
					return
				}
			}
		})
	}
	ref := func(i int) *vaultcreds.Ref {
		r := vaultcreds.KeyVaultRef(c.Id)
		if i%2 == 0 {
			r = vaultcreds.EntraRef(o.contoso)
		}
		return &r
	}

	settings := keyvaults.New(process(), rotated, h.keyVault, h.jobs, nil, log)
	run("the setting", func(i int) error {
		set, err := settings.Settings(ctx, admin)
		if err != nil {
			return err
		}
		_, err = settings.UpdateSettings(ctx, admin, keyvaults.SettingsUpdate{Version: set.Version, UnregisteredAllowed: true, Connection: ref(i)})
		return err
	})
	vaults := keyvaults.New(process(), rotated, h.keyVault, h.jobs, nil, log)
	run("the vault's connection", func(i int) error {
		d, err := vaults.Get(ctx, admin, v.Id)
		if err != nil {
			return err
		}
		_, err = vaults.Update(ctx, admin, v.Id, keyvaults.Update{Version: int(d.Version), Connection: ref(i)})
		return err
	})
	renames := connections(process())
	run("the connection's name and client secret", func(i int) error {
		now, err := renames.Get(ctx, admin, c.Id)
		if err != nil {
			return err
		}
		_, err = renames.Update(ctx, admin, c.Id, kvconn.Update{
			Version: int(now.Version), DisplayName: new(fmt.Sprintf("Writer %d", i)), ClientSecret: new(logging.Secret(fmt.Sprintf("secret %d", i))),
		})
		return err
	})
	removals := connections(process())
	run("removing the connection", func(int) error {
		now, err := removals.Get(ctx, admin, c.Id)
		if err != nil {
			return err
		}
		err = removals.Remove(ctx, admin, c.Id, now.DisplayName)
		if _, inUse := errors.AsType[*kvconn.InUseError](err); inUse || errors.Is(err, kvconn.ErrConfirmationMismatch) {
			return nil
		}
		return fmt.Errorf("in use, it answered %w", err)
	})
	resealing := process()
	run("the reseal", func(int) error {
		// Sealed again with the old key, so there's something to do.
		if _, err := resealing.Exec(ctx, `UPDATE key_vault_connections SET client_secret_key_version = $2, client_secret_ciphertext = $3 WHERE id = $1`, c.Id, keyVersion, sealed); err != nil {
			return err
		}
		_, err := kvconn.ResealSecrets(ctx, resealing, rotated, log)
		return err
	})
	working := process()
	jobs, err := river.NewClient(riverpgxv5.New(working), &river.Config{Logger: log})
	if err != nil {
		t.Fatal(err)
	}
	recorder := notify.NewRecorder(jobs)
	rotator, err := bindings.NewRotator(working, bindings.RotatorOptions{Keys: rotated, Graph: h.graph, KeyVault: h.keyVault, Recorder: recorder, Log: log})
	if err != nil {
		t.Fatal(err)
	}
	run("the rotation", func(int) error {
		if _, err := working.Exec(ctx, `UPDATE rotation_bindings SET rotation_requested_at = now() WHERE id = $1`, b.Id); err != nil {
			return err
		}
		outcome, err := rotator.Rotate(ctx, b.Id)
		if err == nil && outcome != bindings.OutcomeRotated {
			err = fmt.Errorf("it's %s", outcome)
		}
		return err
	})

	// Its own client secret rotates, through Contoso's Entra connection, and
	// its self-rotation is turned off and on, while all of that goes on. Its
	// client secret being replaced meanwhile is why a rotation may come to
	// nothing, and turned off, none starts.
	self, err := selfrotation.NewRotator(working, selfrotation.RotatorOptions{Keys: rotated, Graph: h.graph, KeyVault: h.keyVault, Recorder: recorder, Log: log})
	if err != nil {
		t.Fatal(err)
	}
	self.VerifyFor, self.VerifyEvery, self.RemoveWait = h.selfRotator.VerifyFor, h.selfRotator.VerifyEvery, h.selfRotator.RemoveWait
	run("the self-rotation", func(int) error {
		if _, err := selfrotation.Due(ctx, dbq.New(working)); err != nil {
			return err
		}
		outcome, err := self.Check(ctx, k.rotation, true)
		if err == nil && outcome == selfrotation.OutcomeFailed {
			err = errors.New("it failed")
		}
		return err
	})
	toggling := selfrotation.New(process())
	run("turning it off and on", func(i int) error {
		_, err := toggling.SetKeyVaultEnabled(ctx, admin, c.Id, i%2 == 1)
		return err
	})

	// Another connection, of an app registration that a Team claims and
	// releases: whichever's first refuses the other. A sync meanwhile mirrors
	// that app registration, which removing the connection writes to.
	both := func(pool *pgxpool.Pool) error {
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM app_registration_view WHERE is_key_vault_connection AND team_id IS NOT NULL`).Scan(&n); err != nil || n == 0 {
			return err
		}
		return errors.New("a connection's app registration is claimed")
	}
	adding := process()
	added := connections(adding)
	run("adding and removing another", func(int) error {
		other, err := added.Create(ctx, admin, kvconn.Creation{DisplayName: "Other", TenantID: o.contoso, ClientID: o.export.AppId, ClientSecret: "other-secret"})
		if _, claimed := errors.AsType[*kvconn.ClaimedAppError](err); claimed {
			return nil
		}
		if err != nil {
			return err
		}
		if err := both(adding); err != nil {
			return err
		}
		return added.Remove(ctx, admin, other.ID, other.DisplayName)
	})
	claiming := process()
	claimed := claims.New(claiming, entra.New(claiming, rotated, h.graph, log), recorder, h.base, log)
	run("claiming and releasing", func(int) error {
		_, err := claimed.Claim(ctx, admin, o.export.Id, o.ops.Id)
		if errors.Is(err, claims.ErrConnectionApp) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := both(claiming); err != nil {
			return err
		}
		_, err = claimed.Release(ctx, admin, o.export.Id)
		return err
	})
	syncing := process()
	syncer := entra.NewSyncer(syncing, rotated, h.graph, nil, log)
	syncer.SignInClientID, syncer.OnSynced = h.syncer.SignInClientID, worker.AfterSync(syncing, rotator, h.selfRotator)
	run("the sync", func(i int) error {
		// A new client secret, so it writes the app registration's.
		h.graph.AddClientSecret(o.contoso, o.export.ObjectId, azure.FakeCredential{DisplayName: fmt.Sprintf("sync %d", i), Lifetime: 90 * 24 * time.Hour})
		_, err := syncer.Sync(rivertest.WorkContext(ctx, jobs), o.contoso)
		return err
	})
	done.Wait()
	close(fail)
	for err := range fail {
		t.Error(err)
	}
	if err := both(h.pool); err != nil {
		t.Error(err)
	}
	if _, err := kvconn.ResealSecrets(ctx, h.pool, rotated, log); err != nil {
		t.Error(err)
	}
	if _, err := connections(h.pool).Test(ctx, admin, c.Id); err != nil {
		t.Error(err)
	}
	// Once it's quiet, it rotates.
	if _, err := toggling.SetKeyVaultEnabled(ctx, admin, c.Id, true); err != nil {
		t.Error(err)
	}
	if outcome, err := self.Check(ctx, k.rotation, true); err != nil || outcome != selfrotation.OutcomeRotated {
		t.Errorf("a self-rotation afterwards: %s, %v", outcome, err)
	}
}

// TestKeyVaultConnectionUnreadable covers one whose client secret no longer
// decrypts: the worker's start marks it alone, and still starts; its vaults'
// rotations fail, saying so without naming it; and it clears once it's
// entered again, or it's used and decrypts.
func TestKeyVaultConnectionUnreadable(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	c, fine := o.writer(o.contoso), h.addKeyVaultConnection(o.avery, "Fine", o.fabr, uuid.New(), "fine-secret")
	v := o.registerOn("Payments production", testVault, keyVaultRef(c.Id))
	b := o.onVault(v)
	o.setConnection(keyVaultRef(c.Id))
	res := o.createBinding(o.blake, o.build, *o.build.ClientSecrets[0].DisplayName, api.CreateRotationBindingRequest{
		AdoptCurrentValue: new(true), VaultUri: new(thirdVault), KeyVaultSecretName: "build",
	})
	wantStatus(t, res, http.StatusCreated)
	unregistered := decode[api.RotationBinding](t, res)
	var version int32
	var good []byte
	if err := h.pool.QueryRow(t.Context(), `SELECT client_secret_key_version, client_secret_ciphertext FROM key_vault_connections WHERE id = $1`, c.Id).Scan(&version, &good); err != nil {
		t.Fatal(err)
	}
	h.exec(`UPDATE key_vault_connections SET `+tamper+` WHERE id = $1`, c.Id)

	logs := &lockedBuffer{}
	log := logging.New(logs, slog.LevelInfo)
	if err := reseal.Secrets(t.Context(), h.pool, h.keys, log); err != nil {
		t.Fatalf("the start-up reseal failed, so the worker wouldn't start: %v", err)
	}
	for _, want := range []string{`"level":"ERROR"`, "can't decrypt a Key Vault connection's client secret", c.Id.String()} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("the start-up log doesn't contain %q:\n%s", want, logs.String())
		}
	}
	if strings.Contains(logs.String(), vaultWriterSecret) || strings.Contains(logs.String(), "fine-secret") {
		t.Error("the start-up log holds a client secret")
	}
	wantUnreadable(t, o.keyVaultConnection(c.Id).ClientSecretUnreadable, "the Key Vault connection", "Enter the connection's client secret again")
	if u := o.keyVaultConnection(fine.Id).ClientSecretUnreadable; u != nil {
		t.Errorf("the other is marked: %+v", u)
	}

	// Vault tests say so; rotations do, to the Team, without naming it.
	res = h.call(o.avery, http.MethodPost, keyVaultPath(v.Id)+"/test", nil)
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.RegisteredVaultTest](t, res); got.Ok || *got.Problem != api.RegisteredVaultProblemClientSecretUnreadable || !strings.Contains(got.Message, "this Key Vault connection's client secret") {
		t.Errorf("test vault: %+v", got)
	}
	if got := o.vaultDetail(v.Id).Vault.LastTest; got == nil || strings.Contains(got.Message, "Entra tenant") || !strings.Contains(got.Message, "can't get a token for Key Vault") {
		t.Errorf("the vault's last test: %+v", got)
	}
	added := h.graph.PasswordsAdded(o.contoso)
	for what, tc := range map[string]struct {
		app, binding uuid.UUID
		says         string
	}{
		"a Registered vault":    {o.hr.Id, b.Id, `the connection it reaches the Registered vault "Payments production" with`},
		"an unregistered vault": {o.build.Id, unregistered.Id, azure.ChosenThen},
	} {
		if o.rotateNow(tc.binding) == nil {
			t.Fatalf("%s: the rotation succeeded", what)
		}
		msg := o.lastError(tc.app)
		if !strings.Contains(msg, tc.says) || !strings.Contains(msg, "master key") {
			t.Errorf("%s says %q", what, msg)
		}
		for _, leak := range []string{"Vault writer", c.Id.String(), c.ClientId.String(), o.contoso.String(), "Key Vault connection"} {
			if strings.Contains(msg, leak) {
				t.Errorf("%s says %q: %q", what, leak, msg)
			}
		}
	}
	if h.graph.PasswordsAdded(o.contoso) != added {
		t.Error("a client secret was created for nothing")
	}
	// Registering another with it saves nothing.
	res = h.call(o.avery, http.MethodPost, keyVaultsPath, api.RegisterKeyVaultRequest{Name: "Other", VaultUri: otherVault, Connection: *keyVaultRef(c.Id), Sharing: selectedTeams()})
	wantError(t, res, http.StatusBadGateway, "key_vault_connection")
	if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "can't decrypt this Key Vault connection's client secret") {
		t.Errorf("registering another: %q", msg)
	}

	// A start clears it once it decrypts; so do a rotation, and a test.
	restore := func() {
		h.exec(`UPDATE key_vault_connections SET client_secret_ciphertext = $2, client_secret_unreadable_at = now(), client_secret_unreadable_reason = 'unreadable' WHERE id = $1`, c.Id, good)
	}
	now := time.Now()
	h.keyVaultConnections.Now = func() time.Time { return now }
	h.keyVaults.Now = func() time.Time { return now }
	for what, use := range map[string]func(){
		"a start": func() {
			if err := reseal.Secrets(t.Context(), h.pool, h.keys, log); err != nil {
				t.Fatal(err)
			}
		},
		"a rotation": func() {
			if err := o.rotateNow(b.Id); err != nil {
				t.Fatal(err)
			}
		},
		"a rotation to an unregistered vault": func() {
			if err := o.rotateNow(unregistered.Id); err != nil {
				t.Fatal(err)
			}
		},
		"Test connection": func() {
			wantStatus(t, h.call(o.avery, http.MethodPost, keyVaultConnectionPath(c.Id)+"/test", nil), http.StatusOK)
		},
		"a new client secret": func() {
			wantStatus(t, o.patchKeyVaultConnection(c.Id, api.UpdateKeyVaultConnectionRequest{Version: o.keyVaultConnection(c.Id).Version, ClientSecret: new("entered-again")}), http.StatusOK)
			if err := h.pool.QueryRow(t.Context(), `SELECT client_secret_ciphertext FROM key_vault_connections WHERE id = $1`, c.Id).Scan(&good); err != nil {
				t.Fatal(err)
			}
		},
	} {
		now = now.Add(time.Minute)
		restore()
		if o.keyVaultConnection(c.Id).ClientSecretUnreadable == nil {
			t.Fatal("not marked")
		}
		use()
		if u := o.keyVaultConnection(c.Id).ClientSecretUnreadable; u != nil {
			t.Errorf("%s didn't clear the mark: %+v", what, u)
		}
	}
	// A rename doesn't.
	restore()
	wantStatus(t, o.patchKeyVaultConnection(c.Id, api.UpdateKeyVaultConnectionRequest{Version: o.keyVaultConnection(c.Id).Version, DisplayName: new("Renamed")}), http.StatusOK)
	if o.keyVaultConnection(c.Id).ClientSecretUnreadable == nil {
		t.Error("a rename cleared the mark")
	}
	_ = version
}

// TestBindingOnAnUnreadableConnection covers creating a Rotation binding on a
// vault, and moving one to it, whose connection's client secret doesn't open:
// no vault is called, nothing is saved, and Team owners are told so without
// the connection being named.
func TestBindingOnAnUnreadableConnection(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		what string
		// set has thirdVault reached with the connection that doesn't open.
		set func(o *bindingsOrg) (broken string, id uuid.UUID)
		// says is which connection it is, as people are told.
		says string
	}{
		{"a Registered vault's Key Vault connection", func(o *bindingsOrg) (string, uuid.UUID) {
			c := o.writer(o.fabr)
			o.registerOn("Third", thirdVault, keyVaultRef(c.Id))
			return "key_vault_connections", c.Id
		}, `the connection it reaches the Registered vault "Third" with`},
		{"a Registered vault's Entra connection", func(o *bindingsOrg) (string, uuid.UUID) {
			o.registerOn("Third", thirdVault, entraRef(o.fabr))
			return "entra_tenants", o.fabr
		}, `the connection it reaches the Registered vault "Third" with`},
		{"the Key Vault connection for unregistered vaults", func(o *bindingsOrg) (string, uuid.UUID) {
			c := o.writer(o.fabr)
			o.setConnection(keyVaultRef(c.Id))
			return "key_vault_connections", c.Id
		}, "the " + azure.ChosenNow},
		{"the Entra connection for unregistered vaults", func(o *bindingsOrg) (string, uuid.UUID) {
			o.setConnection(entraRef(o.fabr))
			return "entra_tenants", o.fabr
		}, "the " + azure.ChosenNow},
		{"the app registration's own Entra connection", func(o *bindingsOrg) (string, uuid.UUID) {
			return "entra_tenants", o.contoso
		}, "the Entra connection of the app registration's own Entra tenant"},
	} {
		t.Run(tc.what, func(t *testing.T) {
			parallel(t)
			o := newBindingsOrg(t)
			h := o.h
			res := o.onHR(o.blake, api.CreateRotationBindingRequest{})
			wantStatus(t, res, http.StatusCreated)
			b := decode[api.RotationBinding](t, res)
			table, id := tc.set(o)
			key := "id"
			if table == "entra_tenants" {
				key = "tenant_id"
			}
			h.exec(`UPDATE `+table+` SET `+tamper+` WHERE `+key+` = $1`, id)
			state, calls := h.orgState(t, o.orgID), len(h.keyVault.Calls())
			for who, br := range map[string]*browser{"a Team owner": o.blake, "an Organization admin": o.avery} {
				for what, do := range map[string]func() *response{
					"create": func() *response {
						return o.createBinding(br, o.build, *o.build.ClientSecrets[0].DisplayName, api.CreateRotationBindingRequest{
							AdoptCurrentValue: new(true), VaultUri: new(thirdVault), KeyVaultSecretName: "build",
						})
					},
					"move": func() *response {
						return o.putHR(br, b, api.UpdateRotationBindingRequest{VaultUri: new(thirdVault)})
					},
				} {
					res := do()
					wantError(t, res, http.StatusBadGateway, "key_vault_connection")
					msg := decode[api.Error](t, res).Message
					want := "Lookout couldn't check the vault before saving: it can't open, with its master key, the client secret of " + tc.says +
						". Ask an Organization admin to enter it again, or whoever runs Lookout to check that LOOKOUT_MASTER_KEY lists every key version in use."
					if msg != want {
						t.Errorf("%s, %s: %q, want %q", what, who, msg, want)
					}
					for _, leak := range []string{"Vault writer", o.tenantName(o.fabr), o.tenantName(o.contoso), id.String(), o.fabr.String(), o.contoso.String()} {
						if strings.Contains(msg, leak) {
							t.Errorf("%s, %s: %q names the connection: %q", what, who, msg, leak)
						}
					}
				}
			}
			if h.orgState(t, o.orgID) != state || len(h.keyVault.Calls()) != calls {
				t.Error("a vault was called, or something saved")
			}
		})
	}
}

// TestKeyCheckCountsKeyVaultConnections covers the first start after
// upgrading, before any key check value is recorded, in a deployment whose
// only value sealed with a version is a Key Vault connection's: a wrong key
// for that version stops it, and a version it lists nowhere does too.
func TestKeyCheckCountsKeyVaultConnections(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	o.writer(o.contoso)
	log := slog.New(slog.DiscardHandler)
	// The others' are gone, so only the Key Vault connection's counts.
	h.exec(`DELETE FROM rotation_bindings`)
	h.exec(`DELETE FROM claims`)
	h.exec(`DELETE FROM entra_tenants`)
	h.exec(`DELETE FROM mail_connections`)
	h.exec(`DELETE FROM connection_self_rotations`)
	wrong, err := secretbox.Parse(testMasterKey(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := keycheck.Verify(t.Context(), h.pool, wrong, log); !errors.Is(err, keycheck.ErrMismatch) {
		t.Errorf("a wrong version 1 key: %v, want ErrMismatch", err)
	}
	_, onlyNew := masterKeys(h)
	if err := keycheck.Verify(t.Context(), h.pool, onlyNew, log); err == nil || !strings.Contains(err.Error(), "version 1") {
		t.Errorf("without version 1: %v", err)
	}
	if n := h.count(`SELECT count(*) FROM master_key_checks`); n != 0 {
		t.Error("a refused start recorded a key check value")
	}
	if err := keycheck.Verify(t.Context(), h.pool, h.keys, log); err != nil {
		t.Error(err)
	}
}

// TestKeyVaultConnectionIsForAdmins covers everywhere a Team could see which
// Key Vault connection reaches its vault, Registered or not.
func TestKeyVaultConnectionIsForAdmins(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	o.addDana()
	orders := o.orders()
	tenant := uuid.New()
	c := o.writer(tenant)
	// Other words than its vaults': what's looked for is only the connection's.
	wantStatus(t, o.patchKeyVaultConnection(c.Id, api.UpdateKeyVaultConnectionRequest{Version: 1, DisplayName: new("Zebra")}), http.StatusOK)
	o.setConnection(keyVaultRef(c.Id))
	res := o.createBinding(o.blake, orders, *orders.ClientSecrets[0].DisplayName, api.CreateRotationBindingRequest{KeyVaultSecretName: "orders"})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	o.mustRotate()
	v := o.registerOn("Payments production", otherVault, keyVaultRef(c.Id))
	moved := h.call(o.blake, http.MethodPut, bindingPath(orders.Id, b.Id), api.UpdateRotationBindingRequest{RegisteredVaultId: &v.Id, KeyVaultSecretName: "orders", Schedule: b.Schedule})
	wantStatus(t, moved, http.StatusOK)
	o.mustRotate()
	seen := map[string]*response{"created": res, "moved": moved}
	// Its failures, at a pre-check and a rotation, on each.
	for _, tc := range []struct {
		uri string
		req api.UpdateRotationBindingRequest
	}{
		{otherVault, api.UpdateRotationBindingRequest{RegisteredVaultId: &v.Id}},
		{thirdVault, api.UpdateRotationBindingRequest{VaultUri: new(thirdVault)}},
	} {
		for _, p := range []azure.KeyVaultProblem{azure.KeyVaultForbidden, azure.KeyVaultWrongTenant, azure.KeyVaultConnection} {
			h.keyVault.FailVault(vaultURI(t, tc.uri).Name, p)
			req := tc.req
			req.KeyVaultSecretName, req.Schedule = "orders-again", b.Schedule
			res := h.call(o.blake, http.MethodPut, bindingPath(orders.Id, b.Id), req)
			wantStatus(t, res, http.StatusBadGateway)
			if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "sk an Organization admin") || (p == azure.KeyVaultConnection && !strings.Contains(msg, "Ask an Organization admin to test that connection.")) {
				t.Errorf("%s at %s: %q", p, tc.uri, msg)
			}
			seen[fmt.Sprint("pre-check ", tc.uri, p)] = res
			_ = o.rotateNow(b.Id)
			h.keyVault.FailVault(vaultURI(t, tc.uri).Name, "")
		}
	}
	team := teamPath("contoso", o.payments.Id)
	for as, br := range map[string]*browser{"Team owner": o.blake, "Team member": o.dana} {
		for _, path := range []string{
			appPath(orders.Id), appPath(orders.Id) + "/activity?limit=100", team + "/activity?limit=100", team + "/key-vaults",
			"/api/v1/orgs/contoso/app-registrations", "/api/v1/orgs/contoso/app-registration-summary", "/api/v1/orgs/contoso/entra-tenants",
		} {
			got := h.get(br.Client, path)
			wantStatus(t, got, http.StatusOK)
			seen[as+" "+path] = got
		}
		for _, path := range []string{settingsPath, "/api/v1/orgs/contoso/unregistered-vaults", keyVaultConnectionsPath, keyVaultConnectionPath(c.Id), keyVaultsPath} {
			wantError(t, h.get(br.Client, path), http.StatusForbidden, "organization_admin_required")
		}
	}
	for what, got := range seen {
		for _, leak := range []string{c.Id.String(), c.ClientId.String(), tenant.String(), "Zebra", "vaultConnection", "key_vault_connection."} {
			if strings.Contains(string(got.Body), leak) {
				t.Errorf("%s says %q: %s", what, leak, got.Body)
			}
		}
	}
	// The audit log names it, to Organization admins.
	res = h.get(o.avery.Client, "/api/v1/orgs/contoso/audit?limit=100&action="+string(audit.BindingUpdated))
	wantStatus(t, res, http.StatusOK)
	found := false
	for _, e := range decode[api.AuditPage](t, res).Entries {
		for _, side := range []string{"from", "to"} {
			d, _ := e.Details[side].(map[string]any)
			found = found || (d["vaultConnectionKind"] == "key_vault" && d["vaultConnectionId"] == c.Id.String() &&
				d["vaultConnection"] == "Zebra" && d["vaultConnectionEntraTenantId"] == tenant.String())
		}
	}
	if !found {
		t.Errorf("no entry names the connection: %s", res.Body)
	}
	// The emails sent to the Team don't either.
	if n := h.count(`SELECT count(*) FROM notification_events WHERE data::text LIKE '%Zebra%' OR data::text LIKE '%' || $1 || '%'`, c.ClientId.String()); n != 0 {
		t.Error("an email names it")
	}
}

// TestKeyVaultConnectionConstraints covers what the database refuses, whatever
// the code does.
func TestKeyVaultConnectionConstraints(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	c := o.writer(o.contoso)
	res := o.onHR(o.blake, api.CreateRotationBindingRequest{})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	v := o.registerOn("Payments production", otherVault, keyVaultRef(c.Id))
	var org uuid.UUID
	if err := h.pool.QueryRow(t.Context(), `INSERT INTO organizations (name, slug, created_by) VALUES ('Fabrikam', 'fabrikam-kvc', $1) RETURNING id`, o.avery.accountID).Scan(&org); err != nil {
		t.Fatal(err)
	}
	theirs, client := uuid.New(), uuid.New()
	insert := `INSERT INTO key_vault_connections (id, organization_id, display_name, tenant_id, client_id, client_secret_ciphertext, client_secret_key_version) VALUES ($1, $2, $3, $4, $5, '\x00', $6)`
	h.exec(insert, theirs, org, "Vault writer", o.contoso, client, 1)
	// Another Organization may have the same app registration, and name.
	h.exec(insert, uuid.New(), org, "Same app", c.TenantId, c.ClientId, 1)
	const (
		vault   = `UPDATE registered_vaults SET entra_tenant_id = NULL, key_vault_connection_id = $2 WHERE id = $1`
		setting = `UPDATE organizations SET unregistered_vault_key_vault_connection_id = $2 WHERE id = $1`
		record  = `UPDATE rotation_bindings SET vault_key_vault_connection_id = $2 WHERE id = $1`
		remove  = `DELETE FROM key_vault_connections WHERE id = $1`

		vaultKey, settingKey = "registered_vaults_key_vault_connection_fkey", "organizations_unregistered_vault_key_vault_connection_fkey"
		recordKey            = "rotation_bindings_vault_key_vault_connection_fkey"
	)
	type refusal struct {
		what, constraint, sql string
		args                  []any
	}
	refused := func(rs ...refusal) {
		t.Helper()
		for _, q := range rs {
			_, err := h.pool.Exec(t.Context(), q.sql, q.args...)
			if pgErr, ok := errors.AsType[*pgconn.PgError](err); !ok || pgErr.ConstraintName != q.constraint {
				t.Errorf("%s: %v, want %s to refuse it", q.what, err, q.constraint)
			}
		}
	}
	refused(
		refusal{"another Organization's on a vault", vaultKey, vault, []any{v.Id, theirs}},
		refusal{"another Organization's in the setting", settingKey, setting, []any{o.orgID, theirs}},
		refusal{"another Organization's on a binding", recordKey, record, []any{b.Id, theirs}},
		refusal{"one that isn't there", recordKey, record, []any{b.Id, uuid.New()}},
		refusal{"removing one a vault uses", vaultKey, remove, []any{c.Id}},
		refusal{"a vault with both", "registered_vaults_connection_check", `UPDATE registered_vaults SET entra_tenant_id = $2 WHERE id = $1`, []any{v.Id, o.contoso}},
		refusal{"a vault with neither", "registered_vaults_connection_check", `UPDATE registered_vaults SET key_vault_connection_id = NULL WHERE id = $1`, []any{v.Id}},
		refusal{"the same app registration", "key_vault_connections_app_key", insert, []any{uuid.New(), o.orgID, "Other", c.TenantId, c.ClientId, 1}},
		refusal{"the same name, ignoring case", "key_vault_connections_display_name_key", insert, []any{uuid.New(), o.orgID, "VAULT WRITER", c.TenantId, uuid.New(), 1}},
		refusal{"key version 0", "key_vault_connections_client_secret_key_version_check", insert, []any{uuid.New(), o.orgID, "Other", c.TenantId, uuid.New(), 0}},
		refusal{"version 0", "key_vault_connections_version_check", `UPDATE key_vault_connections SET version = 0 WHERE id = $1`, []any{c.Id}},
		refusal{"a mark without a reason", "key_vault_connections_client_secret_unreadable_check", `UPDATE key_vault_connections SET client_secret_unreadable_at = now() WHERE id = $1`, []any{c.Id}},
	)
	h.exec(setting, o.orgID, c.Id)
	h.exec(record, b.Id, c.Id)
	refused(
		refusal{"both in the setting", "organizations_unregistered_vault_connection_check", `UPDATE organizations SET unregistered_vault_entra_tenant_id = $2 WHERE id = $1`, []any{o.orgID, o.contoso}},
		refusal{"both on a binding", "rotation_bindings_vault_connection_check", `UPDATE rotation_bindings SET vault_entra_tenant_id = $2 WHERE id = $1`, []any{b.Id, o.contoso}},
		refusal{"one on a binding on a Registered vault", "rotation_bindings_vault_connection_check", `UPDATE rotation_bindings SET registered_vault_id = $2 WHERE id = $1`, []any{b.Id, v.Id}},
	)
	h.exec(`DELETE FROM registered_vaults`)
	refused(refusal{"removing one the setting names", settingKey, remove, []any{c.Id}})
	h.exec(setting, o.orgID, nil)
	refused(refusal{"removing one a binding records", recordKey, remove, []any{c.Id}})
	// With its bindings and claims gone, deleting the Organization takes the
	// rest with it, one its setting names too.
	h.exec(setting, o.orgID, c.Id)
	h.exec(`DELETE FROM rotation_bindings WHERE organization_id = $1`, o.orgID)
	h.exec(`DELETE FROM claims WHERE organization_id = $1`, o.orgID)
	mine := `SELECT count(*) FROM key_vault_connections WHERE organization_id = $1`
	if n := h.count(mine, o.orgID); n != 1 {
		t.Fatalf("%d of its Key Vault connections before it's deleted", n)
	}
	h.exec(`DELETE FROM organizations WHERE id = $1`, o.orgID)
	if n := h.count(`SELECT count(*) FROM organizations WHERE id = $1`, o.orgID) + h.count(mine, o.orgID); n != 0 {
		t.Errorf("the Organization, or its Key Vault connection, is still there: %d rows", n)
	}
	// Another Organization's stay.
	if n := h.count(mine, org); n != 2 {
		t.Errorf("%d of another Organization's Key Vault connections left", n)
	}
}

// TestKeyVaultConnectionsMigration covers migrating down past Key Vault
// connections, and up again: nothing else changes, and while one is in use it
// refuses, rather than have another connection reach its vaults.
func TestKeyVaultConnectionsMigration(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	c := o.writer(o.contoso)
	v := o.registerOn("Payments production", testVault, keyVaultRef(c.Id))
	res := o.onHR(o.blake, api.CreateRotationBindingRequest{VaultUri: new(thirdVault)})
	wantStatus(t, res, http.StatusCreated)
	hr := decode[api.RotationBinding](t, res)
	apps := `SELECT count(*) FROM app_registration_view`
	before, schema := h.count(apps), schemaOf(t, h.db.Owner)
	for _, use := range []struct{ what, use, stop string }{
		{"a vault", `UPDATE registered_vaults SET key_vault_connection_id = $1, entra_tenant_id = NULL`,
			`UPDATE registered_vaults SET key_vault_connection_id = NULL, entra_tenant_id = '` + o.contoso.String() + `'`},
		{"the setting", `UPDATE organizations SET unregistered_vault_key_vault_connection_id = $1 WHERE slug = 'contoso'`,
			`UPDATE organizations SET unregistered_vault_key_vault_connection_id = NULL`},
		{"a binding", `UPDATE rotation_bindings SET vault_key_vault_connection_id = $1`, `UPDATE rotation_bindings SET vault_key_vault_connection_id = NULL`},
	} {
		h.exec(use.use, c.Id)
		if err := h.tryMigrateTo(44); err == nil || !strings.Contains(err.Error(), "Key Vault connections are in use") {
			t.Errorf("down with %s using one: %v", use.what, err)
		}
		h.exec(use.stop)
	}
	h.migrateTo(44)
	if h.count(apps) != before || h.count(`SELECT count(*) FROM registered_vaults WHERE entra_tenant_id = $1`, o.contoso) != 1 {
		t.Error("migrating down changed something else")
	}
	// Down, the schema is what a database that never had them has; up again,
	// what it was.
	never := dbtest.New(t)
	(&harness{t: t, db: never}).migrateTo(44)
	wantSameSchema(t, "migrated down", schemaOf(t, h.db.Owner), schemaOf(t, never.Owner))
	h.migrateToLatest()
	wantSameSchema(t, "migrated up again", schemaOf(t, h.db.Owner), schema)
	if n := h.count(`SELECT count(*) FROM key_vault_connections`); n != 0 {
		t.Errorf("%d Key Vault connections after migrating up again", n)
	}
	if err := o.rotateNow(hr.Id); err != nil {
		t.Error(err)
	}
	if got := o.vaultDetail(v.Id).Vault.Connection; got.Kind != api.VaultConnectionKindEntra || got.Id != o.contoso {
		t.Errorf("the vault's connection: %+v", got)
	}
}

// schemaOf is the definition of every view, constraint, index, trigger and
// function in the database's public schema, and of each table's columns, by
// what it is. River's own, which it migrates itself, are left out.
func schemaOf(t *testing.T, owner *pgxpool.Pool) map[string]string {
	t.Helper()
	rows, err := owner.Query(t.Context(), `
		SELECT 'view ' || c.relname, pg_get_viewdef(c.oid) || coalesce(array_to_string(c.reloptions, ', '), '')
		FROM pg_class c WHERE c.relnamespace = 'public'::regnamespace AND c.relkind = 'v'
		UNION ALL
		SELECT 'constraint ' || conrelid::regclass || '.' || conname, pg_get_constraintdef(oid)
		FROM pg_constraint WHERE connamespace = 'public'::regnamespace
		UNION ALL
		SELECT 'index ' || indexrelid::regclass, pg_get_indexdef(indexrelid)
		FROM pg_index JOIN pg_class c ON c.oid = indexrelid WHERE c.relnamespace = 'public'::regnamespace
		UNION ALL
		SELECT 'trigger ' || tgrelid::regclass || '.' || tgname, pg_get_triggerdef(oid) FROM pg_trigger WHERE NOT tgisinternal
		UNION ALL
		SELECT 'function ' || p.oid::regprocedure, pg_get_functiondef(p.oid)
		FROM pg_proc p WHERE p.pronamespace = 'public'::regnamespace AND p.prokind = 'f'
		UNION ALL
		SELECT 'column ' || table_name || '.' || column_name, concat_ws(' ', data_type, is_nullable, column_default)
		FROM information_schema.columns WHERE table_schema = 'public'`)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for rows.Next() {
		var what, def string
		if err := rows.Scan(&what, &def); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(what, " river_") {
			out[what] = def
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if out["view app_registration_view"] == "" || out["view attention_orphaned_client_secret_view"] == "" {
		t.Fatal("no views")
	}
	return out
}

func wantSameSchema(t *testing.T, when string, got, want map[string]string) {
	t.Helper()
	for what, def := range want {
		if got[what] != def {
			t.Errorf("%s, %s is\n%s\nwant\n%s", when, what, got[what], def)
		}
	}
	for what, def := range got {
		if _, ok := want[what]; !ok {
			t.Errorf("%s, there's %s:\n%s", when, what, def)
		}
	}
}

// tryMigrateTo migrates down to version, and returns why it can't.
func (h *harness) tryMigrateTo(version int64) error {
	h.t.Helper()
	var failed error
	h.migrate(func(p *goose.Provider) error {
		_, failed = p.DownTo(h.t.Context(), version)
		return nil
	})
	return failed
}

// TestVaultConnectionBodies covers bodies the spec forbids: none is taken for
// a connection nobody named, and an Entra tenant's old field isn't one.
func TestVaultConnectionBodies(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{invalidRequests: true})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	vault := uuid.New().String()
	says := map[string]string{
		"empty":     "connection: the body leaves out kind, id: send each of kind, id",
		"no kind":   "connection: the body leaves out kind: send each of kind, id",
		"no ID":     "connection: the body leaves out id: send each of kind, id",
		"a null ID": "connection: the body leaves out id: send each of kind, id",
	}
	for what, connection := range map[string]any{
		"null":         nil,
		"empty":        map[string]any{},
		"no kind":      map[string]any{"id": uuid.New()},
		"no ID":        map[string]any{"kind": "key_vault"},
		"a null ID":    map[string]any{"kind": "entra", "id": nil},
		"another kind": map[string]any{"kind": "mail", "id": uuid.New()},
		"another field": map[string]any{
			"kind": "entra", "id": uuid.New(), "entraTenantId": uuid.New(),
		},
	} {
		register := map[string]any{"name": "Payments", "vaultUri": testVault, "connection": connection, "sharing": map[string]any{"allTeams": true}}
		res := h.call(avery, http.MethodPost, keyVaultsPath, register)
		if res.StatusCode != http.StatusBadRequest || decode[api.Error](t, res).Code != "bad_request" {
			t.Errorf("registering with %s: status %d\n%s", what, res.StatusCode, res.Body)
		}
		// It's told what's missing, which is neither true nor false.
		if msg := decode[api.Error](t, res).Message; says[what] != "" && !strings.Contains(msg, says[what]) || strings.Contains(msg, "true or false") {
			t.Errorf("registering with %s: %q", what, msg)
		}
		if connection == nil {
			continue
		}
		res = h.call(avery, http.MethodPatch, keyVaultsPath+"/"+vault, map[string]any{"version": 1, "connection": connection})
		if res.StatusCode != http.StatusBadRequest || decode[api.Error](t, res).Code != "bad_request" {
			t.Errorf("changing to %s: status %d\n%s", what, res.StatusCode, res.Body)
		}
	}
	res := h.call(avery, http.MethodPost, keyVaultsPath, map[string]any{
		"name": "Payments", "vaultUri": testVault, "entraTenantId": uuid.New(), "sharing": map[string]any{"allTeams": true},
	})
	if res.StatusCode != http.StatusBadRequest {
		t.Errorf("registering with entraTenantId: status %d\n%s", res.StatusCode, res.Body)
	}
	if n := len(h.keyVault.Calls()); n != 0 {
		t.Errorf("%d vault calls", n)
	}
}

// TestRemovingKeyVaultConnectionWaitsForItsUse covers a vault registered with a
// Key Vault connection while its removal waits for the Organization's lock:
// the removal then finds it in use.
func TestRemovingKeyVaultConnectionWaitsForItsUse(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	c := o.writer(o.contoso)
	process := dbtest.OtherProcess(t, h.pool)
	tx, err := process.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()
	if _, err := tx.Exec(t.Context(), `SELECT id FROM organizations WHERE id = $1 FOR UPDATE`, o.orgID); err != nil {
		t.Fatal(err)
	}
	done := make(chan *response, 1)
	go func() { done <- o.removeKeyVaultConnection(c) }()
	o.waitForLock(process)
	if _, err := tx.Exec(t.Context(), `INSERT INTO registered_vaults (organization_id, name, vault_uri, key_vault_connection_id) VALUES ($1, 'Late', $2, $3)`, o.orgID, testVault, c.Id); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	res := <-done
	wantError(t, res, http.StatusConflict, "connection_in_use")
	if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "The Registered vault Late uses this Key Vault connection.") {
		t.Errorf("message = %q", msg)
	}
}
