package httpapi_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/keyvaults"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Registered vaults. TestRoleMatrix, TestOrganizationIsolation and
// TestEveryChangeIsAudited cover who may reach each endpoint, with which
// Organization's objects, and the audit entries each change writes.

const keyVaultsPath = "/api/v1/orgs/contoso/key-vaults"

func keyVaultPath(id uuid.UUID) string { return keyVaultsPath + "/" + id.String() }

func selectedTeams(ids ...uuid.UUID) api.SetRegisteredVaultSharing {
	if ids == nil {
		ids = []uuid.UUID{}
	}
	return api.SetRegisteredVaultSharing{TeamIds: &ids}
}

// entraRef names the Entra connection of an Entra tenant.
func entraRef(tenantID uuid.UUID) *api.VaultConnectionRef {
	return &api.VaultConnectionRef{Kind: api.VaultConnectionKindEntra, Id: tenantID}
}

// keyVaultRef names a Key Vault connection.
func keyVaultRef(id uuid.UUID) *api.VaultConnectionRef {
	return &api.VaultConnectionRef{Kind: api.VaultConnectionKindKeyVault, Id: id}
}

// paymentsVault registers testVault as "Payments production", reached with
// Contoso's Entra connection.
func (o *bindingsOrg) paymentsVault(sharing api.SetRegisteredVaultSharing) api.RegisteredVault {
	o.h.t.Helper()
	res := o.h.call(o.avery, http.MethodPost, keyVaultsPath, api.RegisterKeyVaultRequest{
		Name: "Payments production", VaultUri: testVault, Connection: *entraRef(o.contoso), Sharing: sharing,
	})
	wantStatus(o.h.t, res, http.StatusCreated)
	return decode[api.RegisteredVault](o.h.t, res)
}

func (o *bindingsOrg) vaultDetail(id uuid.UUID) api.RegisteredVaultDetail {
	o.h.t.Helper()
	res := o.h.get(o.avery.Client, keyVaultPath(id))
	wantStatus(o.h.t, res, http.StatusOK)
	return decode[api.RegisteredVaultDetail](o.h.t, res)
}

// vaultBindings is a page of the Rotation bindings that write to a
// Registered vault, as Avery, an Organization admin, asks for it.
func (o *bindingsOrg) vaultBindings(id uuid.UUID, query string) api.RegisteredVaultBindingList {
	o.h.t.Helper()
	res := o.h.get(o.avery.Client, keyVaultPath(id)+"/bindings?"+query)
	wantStatus(o.h.t, res, http.StatusOK)
	return decode[api.RegisteredVaultBindingList](o.h.t, res)
}

func (o *bindingsOrg) tenantName(id uuid.UUID) string {
	o.h.t.Helper()
	var name string
	if err := o.h.pool.QueryRow(o.h.t.Context(), `SELECT display_name FROM entra_tenants WHERE tenant_id = $1`, id).Scan(&name); err != nil {
		o.h.t.Fatal(err)
	}
	return name
}

func (o *bindingsOrg) vaultNamed(name string) uuid.UUID {
	o.h.t.Helper()
	var id uuid.UUID
	if err := o.h.pool.QueryRow(o.h.t.Context(), `SELECT id FROM registered_vaults WHERE organization_id = $1 AND name = $2`, o.orgID, name).Scan(&id); err != nil {
		o.h.t.Fatal(err)
	}
	return id
}

// waitForLock waits until a query is waiting for a lock.
func (o *bindingsOrg) waitForLock(other *pgxpool.Pool) {
	o.h.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var waiting int
		if err := other.QueryRow(o.h.t.Context(), `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting); err != nil {
			o.h.t.Fatal(err)
		}
		if waiting > 0 {
			return
		}
		if time.Now().After(deadline) {
			o.h.t.Fatal("nothing waited for a lock")
		}
	}
}

// updateVault changes the vault from the version it's at.
func (o *bindingsOrg) updateVault(id uuid.UUID, req api.UpdateRegisteredVaultRequest) *response {
	o.h.t.Helper()
	// A vault that isn't there is at none.
	_ = o.h.pool.QueryRow(o.h.t.Context(), `SELECT version FROM registered_vaults WHERE id = $1`, id).Scan(&req.Version)
	return o.updateVaultAt(id, req)
}

// updateVaultAt changes the vault from req.Version.
func (o *bindingsOrg) updateVaultAt(id uuid.UUID, req api.UpdateRegisteredVaultRequest) *response {
	o.h.t.Helper()
	return o.h.call(o.avery, http.MethodPatch, keyVaultPath(id), req)
}

// onVault is a binding of hr-portal, adopted so that it isn't due, on the
// Registered vault, which must be shared with Payments.
func (o *bindingsOrg) onVault(v api.RegisteredVault) api.RotationBinding {
	o.h.t.Helper()
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true), RegisteredVaultId: &v.Id})
	wantStatus(o.h.t, res, http.StatusCreated)
	return decode[api.RotationBinding](o.h.t, res)
}

func TestRegisterVault(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	checks := h.keyVault.Checks()
	res := h.call(o.avery, http.MethodPost, keyVaultsPath, api.RegisterKeyVaultRequest{
		Name: "  Payments production ", VaultUri: "https://CONTOSO-payments.vault.azure.net", Connection: *entraRef(o.fabr), Sharing: selectedTeams(o.payments.Id),
	})
	wantStatus(t, res, http.StatusCreated)
	v := decode[api.RegisteredVault](t, res)
	if v.Name != "Payments production" || v.VaultUri != testVault || v.Connection.EntraTenantId != o.fabr || v.Connection.ClientId != fabrikamSeed.ClientID ||
		v.Connection.Kind != api.VaultConnectionKindEntra || v.Sharing.AllTeams || len(v.Sharing.Teams) != 1 || v.Sharing.Teams[0].Name != "Payments" {
		t.Errorf("registered %+v", v)
	}
	if v.LastTest == nil || !v.LastTest.Ok || h.keyVault.Checks() != checks+1 {
		t.Errorf("registering it wasn't a test: %+v", v.LastTest)
	}
	if n := len(h.keyVault.AllValues()); n != 0 {
		t.Errorf("registering it wrote %d Key Vault secrets", n)
	}

	base := api.RegisterKeyVaultRequest{Name: "Other", VaultUri: "https://contoso-other.vault.azure.net/", Connection: *entraRef(o.contoso), Sharing: selectedTeams()}
	checks = h.keyVault.Checks()
	for _, tc := range []struct {
		what   string
		change func(*api.RegisterKeyVaultRequest)
		status int
		code   string
	}{
		{"the same vault URI", func(r *api.RegisterKeyVaultRequest) { r.VaultUri = "https://contoso-payments.vault.azure.net" }, http.StatusConflict, "key_vault_registered"},
		{"the same name, ignoring case", func(r *api.RegisterKeyVaultRequest) { r.Name = "PAYMENTS production" }, http.StatusConflict, "key_vault_name_taken"},
		{"no name", func(r *api.RegisterKeyVaultRequest) { r.Name = "   " }, http.StatusBadRequest, "invalid_key_vault_name"},
		{"plain http", func(r *api.RegisterKeyVaultRequest) { r.VaultUri = "http://contoso-other.vault.azure.net/" }, http.StatusBadRequest, "invalid_vault_uri"},
		{"a port", func(r *api.RegisterKeyVaultRequest) { r.VaultUri = "https://contoso-other.vault.azure.net:8443/" }, http.StatusBadRequest, "invalid_vault_uri"},
		{"another host", func(r *api.RegisterKeyVaultRequest) { r.VaultUri = "https://vault.contoso.example/" }, http.StatusBadRequest, "invalid_vault_uri"},
		{"a host that only starts like one", func(r *api.RegisterKeyVaultRequest) {
			r.VaultUri = "https://contoso-other.vault.azure.net.contoso.example/"
		}, http.StatusBadRequest, "invalid_vault_uri"},
		{"a suffix the deployment doesn't allow", func(r *api.RegisterKeyVaultRequest) { r.VaultUri = "https://contoso-other.vault.azure.cn/" }, http.StatusBadRequest, "invalid_vault_uri"},
		{"a path", func(r *api.RegisterKeyVaultRequest) { r.VaultUri += "secrets/x" }, http.StatusBadRequest, "invalid_vault_uri"},
		{"an Entra tenant it doesn't have", func(r *api.RegisterKeyVaultRequest) { r.Connection = *entraRef(uuid.New()) }, http.StatusNotFound, "connection_not_found"},
		{"all Teams and some", func(r *api.RegisterKeyVaultRequest) {
			r.Sharing = api.SetRegisteredVaultSharing{AllTeams: true, TeamIds: &[]uuid.UUID{o.payments.Id}}
		}, http.StatusBadRequest, "invalid_sharing"},
	} {
		req := base
		tc.change(&req)
		wantError(t, h.call(o.avery, http.MethodPost, keyVaultsPath, req), tc.status, tc.code)
		if n := h.count(`SELECT count(*) FROM registered_vaults`); n != 1 {
			t.Fatalf("%s: registered anyway", tc.what)
		}
	}
	if h.keyVault.Checks() != checks {
		t.Error("Lookout called a vault it was going to refuse")
	}
	req := base
	req.Sharing = selectedTeams(o.payments.Id, uuid.New())
	wantError(t, h.call(o.avery, http.MethodPost, keyVaultsPath, req), http.StatusNotFound, "team_not_found")

	// Under a suffix the deployment allows, and shared with no Team, or all.
	req = base
	req.VaultUri = "https://contoso-other." + sovereignSuffix + "/"
	wantStatus(t, h.call(o.avery, http.MethodPost, keyVaultsPath, req), http.StatusCreated)
	req = base
	req.Name, req.Sharing = "Another", api.SetRegisteredVaultSharing{AllTeams: true}
	wantStatus(t, h.call(o.avery, http.MethodPost, keyVaultsPath, req), http.StatusCreated)

	res = h.get(o.avery.Client, keyVaultsPath)
	wantStatus(t, res, http.StatusOK)
	var names []string
	for _, v := range decode[api.RegisteredVaultList](t, res).Vaults {
		names = append(names, v.Name)
	}
	if !slices.Equal(names, []string{"Another", "Other", "Payments production"}) {
		t.Errorf("listed %v", names)
	}
	wantError(t, h.get(o.avery.Client, keyVaultPath(uuid.New())), http.StatusNotFound, "not_found")
}

// TestRegisterVaultCheckFails covers a vault Lookout can't use with the
// connection: nothing is saved, and the admin is told what to do about that
// connection.
func TestRegisterVaultCheckFails(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	name := vaultURI(t, testVault).Name
	req := api.RegisterKeyVaultRequest{Name: "Payments production", VaultUri: testVault, Connection: *entraRef(o.contoso), Sharing: selectedTeams(o.payments.Id)}
	connection := "Entra connection (client ID " + contosoSeed.ClientID.String() + ")"
	before := h.lastAuditID()
	for _, tc := range []struct {
		problem azure.KeyVaultProblem
		code    string
		says    string
	}{
		{azure.KeyVaultUnreachable, "key_vault_unreachable", "private endpoint"},
		{azure.KeyVaultFirewall, "key_vault_firewall", "firewall"},
		{azure.KeyVaultForbidden, "key_vault_forbidden", connection + " Key Vault Secrets Officer"},
		{azure.KeyVaultConnection, "key_vault_connection", connection + " couldn't get a token"},
		{azure.KeyVaultWrongTenant, "key_vault_wrong_tenant", connection},
		{azure.KeyVaultFailed, "key_vault_failed", "unexpected error"},
	} {
		h.keyVault.FailVault(name, tc.problem)
		res := h.call(o.avery, http.MethodPost, keyVaultsPath, req)
		wantError(t, res, http.StatusBadGateway, tc.code)
		if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, tc.says) || !strings.Contains(msg, "before saving") {
			t.Errorf("%s: %q", tc.problem, msg)
		}
	}
	h.keyVault.FailVault(name, "")
	h.exec(`UPDATE entra_tenants SET client_secret_ciphertext = '\x00' WHERE tenant_id = $1`, o.contoso)
	res := h.call(o.avery, http.MethodPost, keyVaultsPath, req)
	wantError(t, res, http.StatusBadGateway, "key_vault_connection")
	if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "can't decrypt") || strings.Contains(msg, "checked the vault") {
		t.Errorf("unreadable: %q", msg)
	}
	if n := h.count(`SELECT (SELECT count(*) FROM registered_vaults) + (SELECT count(*) FROM registered_vault_teams)`); n != 0 {
		t.Error("a vault whose check failed was saved")
	}
	if h.lastAuditID() != before {
		t.Error("a refused registration was audited")
	}
}

// TestRegisteredVaultAdminRecheckedUnderLock covers an Organization admin
// demoted while Lookout checks the vault: nothing is saved.
func TestRegisteredVaultAdminRecheckedUnderLock(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	v := o.paymentsVault(selectedTeams())
	wantStatus(t, h.setRole(o.avery, "contoso", o.dana.accountID, api.RoleAdmin), http.StatusOK)
	demote := func() {
		h.exec(`UPDATE organization_members SET role = 'member' WHERE account_id = $1`, o.avery.accountID)
	}
	restore := func() {
		h.hooks.afterCheck = nil
		h.exec(`UPDATE organization_members SET role = 'admin' WHERE account_id = $1`, o.avery.accountID)
	}
	for what, call := range map[string]func() *response{
		"register": func() *response {
			return h.call(o.avery, http.MethodPost, keyVaultsPath, api.RegisterKeyVaultRequest{
				Name: "Other", VaultUri: "https://contoso-other.vault.azure.net/", Connection: *entraRef(o.contoso), Sharing: selectedTeams(),
			})
		},
		"change the connection": func() *response {
			return o.updateVault(v.Id, api.UpdateRegisteredVaultRequest{Connection: entraRef(o.fabr)})
		},
		"test": func() *response { return h.call(o.avery, http.MethodPost, keyVaultPath(v.Id)+"/test", nil) },
	} {
		h.hooks.afterCheck = demote
		res := call()
		restore()
		if res.StatusCode != http.StatusForbidden {
			t.Errorf("%s: status %d, want 403\n%s", what, res.StatusCode, res.Body)
		}
	}
	after := o.vaultDetail(v.Id).Vault
	if n := h.count(`SELECT count(*) FROM registered_vaults`); n != 1 || after.Connection.EntraTenantId != o.contoso || !after.LastTest.TestedAt.Equal(v.LastTest.TestedAt) {
		t.Error("something was saved")
	}

	// The service refuses on its own, whatever the routes let through.
	m := tenancy.Membership{OrgID: o.orgID, AccountID: o.blake.accountID, Role: tenancy.RoleMember}
	_, errList := h.keyVaults.List(t.Context(), m)
	_, errGet := h.keyVaults.Get(t.Context(), m, v.Id)
	_, errRegister := h.keyVaults.Register(t.Context(), m, keyvaults.Registration{})
	_, errUpdate := h.keyVaults.Update(t.Context(), m, v.Id, keyvaults.Update{})
	_, errTest := h.keyVaults.Test(t.Context(), m, v.Id)
	for what, err := range map[string]error{
		"List": errList, "Get": errGet, "Register": errRegister, "Update": errUpdate, "Test": errTest,
		"Remove": h.keyVaults.Remove(t.Context(), m, v.Id, v.Name),
	} {
		if !errors.Is(err, tenancy.ErrForbidden) {
			t.Errorf("%s as a member: %v, want ErrForbidden", what, err)
		}
	}
}

// TestRegisteredVaultSharing covers who a vault is shared with, the audit
// entries of each change, and what Teams see of them.
func TestRegisteredVaultSharing(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	before := h.lastAuditID()
	v := o.paymentsVault(selectedTeams(o.payments.Id))

	// entry is an audit entry as "action team", with All Teams for none.
	entries := func() []string {
		t.Helper()
		var out []string
		for _, e := range h.auditEntriesAfter(before) {
			who := "nobody"
			switch {
			case e.team != nil && *e.team == o.payments.Id:
				who = "Payments"
			case e.team != nil && *e.team == o.ops.Id:
				who = "Operations"
			case strings.Contains(string(e.details), "allTeams"):
				who = "All Teams"
			}
			out = append(out, e.action+" "+who)
		}
		before = h.lastAuditID()
		return out
	}
	if got := entries(); !slices.Equal(got, []string{"key_vault.registered nobody", "key_vault.shared Payments"}) {
		t.Errorf("registering wrote %v", got)
	}
	for _, tc := range []struct {
		to      api.SetRegisteredVaultSharing
		teams   []string
		entries []string
	}{
		// Nothing changed.
		{selectedTeams(o.payments.Id, o.payments.Id), []string{"Payments"}, nil},
		{selectedTeams(o.payments.Id, o.ops.Id), []string{"Operations", "Payments"}, []string{"key_vault.shared Operations"}},
		{selectedTeams(o.ops.Id), []string{"Operations"}, []string{"key_vault.unshared Payments"}},
		{selectedTeams(o.payments.Id), []string{"Payments"}, []string{"key_vault.unshared Operations", "key_vault.shared Payments"}},
		// Payments still has it: only All Teams is recorded.
		{api.SetRegisteredVaultSharing{AllTeams: true}, nil, []string{"key_vault.shared All Teams"}},
		{api.SetRegisteredVaultSharing{AllTeams: true}, nil, nil},
		// It's remembered, so it's recorded as losing it only now.
		{selectedTeams(o.ops.Id), []string{"Operations"}, []string{"key_vault.unshared All Teams", "key_vault.unshared Payments", "key_vault.shared Operations"}},
		{api.SetRegisteredVaultSharing{AllTeams: true}, nil, []string{"key_vault.shared All Teams"}},
		// Operations had it all along.
		{selectedTeams(o.ops.Id, o.payments.Id), []string{"Operations", "Payments"}, []string{"key_vault.unshared All Teams", "key_vault.shared Payments"}},
		{selectedTeams(o.ops.Id), []string{"Operations"}, []string{"key_vault.unshared Payments"}},
		{selectedTeams(), nil, []string{"key_vault.unshared Operations"}},
		{selectedTeams(o.payments.Id), []string{"Payments"}, []string{"key_vault.shared Payments"}},
		{api.SetRegisteredVaultSharing{AllTeams: true}, nil, []string{"key_vault.shared All Teams"}},
	} {
		res := o.updateVault(v.Id, api.UpdateRegisteredVaultRequest{Sharing: &tc.to})
		wantStatus(t, res, http.StatusOK)
		got := decode[api.RegisteredVault](t, res).Sharing
		var names []string
		for _, team := range got.Teams {
			names = append(names, team.Name)
		}
		if got.AllTeams != tc.to.AllTeams || !slices.Equal(names, tc.teams) {
			t.Errorf("shared with %+v, want %v", got, tc.teams)
		}
		if got := entries(); !slices.Equal(got, tc.entries) {
			t.Errorf("sharing with %v wrote %v, want %v", tc.teams, got, tc.entries)
		}
	}
	wantError(t, o.updateVault(v.Id, api.UpdateRegisteredVaultRequest{Sharing: new(selectedTeams(uuid.New()))}), http.StatusNotFound, "team_not_found")
	wantError(t, o.updateVault(v.Id, api.UpdateRegisteredVaultRequest{Sharing: &api.SetRegisteredVaultSharing{AllTeams: true, TeamIds: &[]uuid.UUID{o.ops.Id}}}),
		http.StatusBadRequest, "invalid_sharing")

	// A Team's Activity shows sharing with that Team, and never the
	// connection, whatever changes it. Removing it while it's shared with All
	// Teams ends what Payments was last selected for.
	wantStatus(t, o.updateVault(v.Id, api.UpdateRegisteredVaultRequest{Name: new("Payments prod"), Connection: entraRef(o.fabr)}), http.StatusOK)
	wantStatus(t, h.call(o.avery, http.MethodDelete, keyVaultPath(v.Id)+"?confirm="+url.QueryEscape("Payments prod"), nil), http.StatusNoContent)
	if got := entries(); !slices.Equal(got, []string{
		"key_vault.updated nobody", "key_vault.connection_changed nobody", "key_vault.unshared Payments", "key_vault.removed nobody",
	}) {
		t.Errorf("wrote %v", got)
	}
	for _, p := range []string{"", "&group=key_vaults"} {
		res := h.get(o.blake.Client, teamPath("contoso", o.payments.Id)+"/activity?limit=100"+p)
		wantStatus(t, res, http.StatusOK)
		var actions []audit.Action
		for _, e := range decode[api.AuditPage](t, res).Entries {
			if !strings.HasPrefix(e.Action, "key_vault.") {
				continue
			}
			actions = append(actions, audit.Action(e.Action))
			if e.EntraTenantId != nil {
				t.Errorf("%s names an Entra tenant", e.Action)
			}
			text := fmt.Sprint(e.Details)
			for _, leak := range []string{o.contoso.String(), o.fabr.String(), contosoSeed.ClientID.String(), fabrikamSeed.ClientID.String(), "onnection", "lient"} {
				if strings.Contains(text, leak) {
					t.Errorf("%s leaks the connection, %q: %s", e.Action, leak, text)
				}
			}
			if e.Details["name"] == nil || e.Details["vaultUri"] != testVault {
				t.Errorf("%s doesn't say which vault: %s", e.Action, text)
			}
		}
		for _, a := range actions {
			if a != audit.KeyVaultShared && a != audit.KeyVaultUnshared {
				t.Errorf("a Team's Activity shows %s", a)
			}
		}
		if len(actions) != 8 {
			t.Errorf("a Team's Activity shows %v", actions)
		}
	}
}

// TestRegisteredVaultConnectionChange covers giving a vault another
// connection: it must reach the vault first, and the vault's bindings show
// as not verified until they write with it, without losing what arms the
// untagged-secret refusal.
func TestRegisteredVaultConnectionChange(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	v := o.paymentsVault(selectedTeams(o.payments.Id))
	vault := vaultURI(t, testVault)
	b := o.onVault(v)
	warning := func() string {
		t.Helper()
		if w := o.detail(o.hr.Id).Bindings[0].Warning; w != nil {
			return *w
		}
		return ""
	}
	if w := warning(); !strings.Contains(w, "hasn't written to this Key Vault secret yet") {
		t.Errorf("before a rotation the warning is %q", w)
	}
	if err := o.rotateNow(b.Id); err != nil {
		t.Fatal(err)
	}
	if w := warning(); w != "" {
		t.Errorf("after a rotation the warning is %q", w)
	}
	verifiedAt := func() time.Time {
		t.Helper()
		var at time.Time
		if err := h.pool.QueryRow(t.Context(), `SELECT vault_verified_at FROM rotation_bindings WHERE id = $1`, b.Id).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	verified := verifiedAt()

	// Refused while the new connection can't reach it.
	h.keyVault.SetVaultTenant(vault.Name, o.contoso)
	before := h.lastAuditID()
	wantError(t, o.updateVault(v.Id, api.UpdateRegisteredVaultRequest{Name: new("Renamed"), Connection: entraRef(o.fabr)}), http.StatusBadGateway, "key_vault_wrong_tenant")
	wantError(t, o.updateVault(v.Id, api.UpdateRegisteredVaultRequest{Connection: entraRef(uuid.New())}), http.StatusNotFound, "connection_not_found")
	if got := o.vaultDetail(v.Id).Vault; got.Connection.EntraTenantId != o.contoso || got.Name != v.Name || h.lastAuditID() != before {
		t.Errorf("a refused change was saved: %+v", got)
	}
	// Naming the connection it already has checks, and changes, nothing.
	checks := h.keyVault.Checks()
	wantStatus(t, o.updateVault(v.Id, api.UpdateRegisteredVaultRequest{Connection: entraRef(o.contoso)}), http.StatusOK)
	if h.keyVault.Checks() != checks || h.lastAuditID() != before || warning() != "" {
		t.Error("the same connection changed something")
	}

	// Its last test, with the old connection, failed.
	h.keyVault.SetVaultTenant(vault.Name, o.fabr)
	res := h.call(o.avery, http.MethodPost, keyVaultPath(v.Id)+"/test", nil)
	wantStatus(t, res, http.StatusOK)
	if decode[api.RegisteredVaultTest](t, res).Ok {
		t.Fatal("the test with the old connection passed")
	}
	res = o.updateVault(v.Id, api.UpdateRegisteredVaultRequest{Connection: entraRef(o.fabr)})
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.RegisteredVault](t, res); got.Connection.EntraTenantId != o.fabr || got.LastTest == nil || !got.LastTest.Ok || !got.LastTest.TestedAt.After(v.LastTest.TestedAt) {
		t.Errorf("changed to %+v", got)
	}
	w := warning()
	if !strings.Contains(w, "since an Organization admin changed how it reaches the vault") {
		t.Errorf("after the change the warning is %q", w)
	}
	for _, leak := range []string{"abrikam", "ontoso", fabrikamSeed.ClientID.String()} {
		if strings.Contains(w, leak) {
			t.Errorf("the warning names the connection: %q", w)
		}
	}
	if !verifiedAt().Equal(verified) {
		t.Error("the change cleared, or moved, vault_verified_at")
	}
	entries := h.auditEntriesAfter(before)
	if len(entries) != 1 || entries[0].action != string(audit.KeyVaultConnectionChanged) || entries[0].tenant == nil || *entries[0].tenant != o.fabr || entries[0].team != nil {
		t.Errorf("audited %+v", entries)
	}
	was, is := o.tenantName(o.contoso), o.tenantName(o.fabr)
	if got := string(entries[0].details); !strings.Contains(got, fmt.Sprintf(`"connection": {"to": %q, "from": %q}`, is, was)) ||
		!strings.Contains(got, fmt.Sprintf(`"clientId": {"to": %q, "from": %q}`, fabrikamSeed.ClientID, contosoSeed.ClientID)) {
		t.Errorf("details = %s", got)
	}

	// So it still refuses to write over an untagged version.
	h.keyVault.SeedSecret(vault, b.KeyVaultSecretName, nil)
	if err := o.rotateNow(b.Id); err == nil || !strings.Contains(o.lastError(o.hr.Id), "has no "+azure.TagAppID+" tag") {
		t.Errorf("a rotation over an untagged version: %v", err)
	}
	if warning() == "" {
		t.Error("a refused rotation verified the new connection")
	}
	h.keyVault.SeedSecret(vault, b.KeyVaultSecretName, map[string]string{azure.TagAppID: o.hr.AppId.String()})
	if err := o.rotateNow(b.Id); err != nil {
		t.Fatal(err)
	}
	if w := warning(); w != "" {
		t.Errorf("once it wrote with the new connection the warning is %q", w)
	}
}

// TestRegisteredVaultConnectionChangedDuringRotation covers a vault whose
// connection changes while a binding on it rotates: it wrote with the old
// one, so the new one isn't verified.
func TestRegisteredVaultConnectionChangedDuringRotation(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	v := o.paymentsVault(selectedTeams(o.payments.Id))
	b := o.onVault(v)
	change := func(to uuid.UUID) func() {
		return func() {
			h.hooks.beforeSetSecret = nil
			wantStatus(t, o.updateVault(v.Id, api.UpdateRegisteredVaultRequest{Connection: entraRef(to)}), http.StatusOK)
		}
	}
	unverified := func() bool { return o.detail(o.hr.Id).Bindings[0].Warning != nil }

	h.hooks.beforeSetSecret = change(o.fabr)
	if err := o.rotateNow(b.Id); err != nil {
		t.Fatal(err)
	}
	// It wrote here, so the refusal to write over an untagged version is
	// armed, but not with the new connection.
	if n := h.count(`SELECT count(*) FROM rotation_bindings b JOIN registered_vaults v ON v.id = b.registered_vault_id
		WHERE b.id = $1 AND b.vault_verified_at < v.connection_changed_at`, b.Id); n != 1 {
		t.Error("a write with the old connection isn't recorded as one, before the new one")
	}
	if w := o.detail(o.hr.Id).Bindings[0].Warning; w == nil || !strings.Contains(*w, "since an Organization admin changed how it reaches the vault") {
		t.Errorf("after a write with the old connection the warning is %v", w)
	}
	if o.vaultDetail(v.Id).Vault.LastWrittenAt == nil {
		t.Error("a write with the old connection isn't the vault's last write")
	}
	h.keyVault.SeedSecret(vaultURI(t, testVault), b.KeyVaultSecretName, nil)
	if err := o.rotateNow(b.Id); err == nil || !strings.Contains(o.lastError(o.hr.Id), "has no "+azure.TagAppID+" tag") {
		t.Errorf("a rotation over an untagged version: %v", err)
	}
	h.keyVault.SeedSecret(vaultURI(t, testVault), b.KeyVaultSecretName, map[string]string{azure.TagAppID: o.hr.AppId.String()})
	if err := o.rotateNow(b.Id); err != nil {
		t.Fatal(err)
	}
	if unverified() {
		t.Error("a write with the new connection didn't verify it")
	}

	// And one already verified stays verified only for the connection it
	// wrote with.
	at := func() time.Time {
		t.Helper()
		var at time.Time
		if err := h.pool.QueryRow(t.Context(), `SELECT vault_verified_at FROM rotation_bindings WHERE id = $1`, b.Id).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	before := at()
	h.hooks.beforeSetSecret = change(o.contoso)
	if err := o.rotateNow(b.Id); err != nil {
		t.Fatal(err)
	}
	if at().Before(before) {
		t.Error("a write with the old connection moved vault_verified_at back")
	}
	if !unverified() {
		t.Error("a write with the old connection verified the new one")
	}
	if err := o.rotateNow(b.Id); err != nil {
		t.Fatal(err)
	}
	if unverified() {
		t.Error("a write with the new connection didn't verify it")
	}

	// What counts is the connection it wrote with, not the one the vault had
	// when the rotation started: it reads an interrupted rotation's app
	// registration before it asks which connection to use.
	h.exec(`UPDATE rotation_bindings SET rotation_lease = gen_random_uuid(), rotation_started_at = now() - interval '1 hour', rotation_lease_secs = $2,
		rotation_attempt_name = 'Lookout: crashed', rotation_attempt_end = now() + interval '180 days' WHERE id = $1`, b.Id, bindings.LeaseSecs(h.rotator.PropagationWait()))
	var end time.Time
	if err := h.pool.QueryRow(t.Context(), `SELECT rotation_attempt_end FROM rotation_bindings WHERE id = $1`, b.Id).Scan(&end); err != nil {
		t.Fatal(err)
	}
	h.recordAttempt(o.hr.Id, "Lookout: crashed", end, time.Now().Add(-time.Hour))
	changed := false
	h.hooks.beforeApplication = func() {
		if !changed {
			changed = true
			change(o.fabr)()
		}
	}
	if err := o.rotateNow(b.Id); err != nil {
		t.Fatal(err)
	}
	if !changed || unverified() {
		t.Errorf("changed: %v; a write with the new connection didn't verify it", changed)
	}
}

// TestRegisteredVaultConnectionChangeWaitsForRotation covers a rotation that
// records, under the Organization's lock, that it wrote with the old
// connection, while the change waits for that lock: the change is later, so
// the new connection isn't verified.
func TestRegisteredVaultConnectionChangeWaitsForRotation(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	v := o.paymentsVault(selectedTeams(o.payments.Id))
	b := o.onVault(v)
	// The rotation is the worker's.
	other := dbtest.OtherProcess(t, h.pool)
	tx, err := other.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if _, err := tx.Exec(t.Context(), `SELECT id FROM organizations WHERE id = $1 FOR KEY SHARE`, o.orgID); err != nil {
		t.Fatal(err)
	}
	done := make(chan *response, 1)
	go func() { done <- o.updateVault(v.Id, api.UpdateRegisteredVaultRequest{Connection: entraRef(o.fabr)}) }()
	o.waitForLock(other)
	if _, err := tx.Exec(t.Context(), `UPDATE rotation_bindings SET vault_verified_at = clock_timestamp() WHERE id = $1`, b.Id); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	wantStatus(t, <-done, http.StatusOK)
	if o.detail(o.hr.Id).Bindings[0].Warning == nil {
		t.Error("a write recorded before the connection changed verified the new one")
	}
}

// TestRegisteredVaultChangedWhileChecked covers what changes while Lookout
// checks a vault, outside any transaction: nothing unchecked is saved.
func TestRegisteredVaultChangedWhileChecked(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	v := o.paymentsVault(selectedTeams())
	during := func(f func(), call func() *response) *response {
		t.Helper()
		h.hooks.afterCheck = func() { h.hooks.afterCheck = nil; f() }
		return call()
	}
	newClient := func(tenant uuid.UUID) func() {
		return func() { h.exec(`UPDATE entra_tenants SET client_id = gen_random_uuid() WHERE tenant_id = $1`, tenant) }
	}
	toFabrikam := func() *response {
		return o.updateVault(v.Id, api.UpdateRegisteredVaultRequest{Connection: entraRef(o.fabr)})
	}
	register := func() *response {
		return h.call(o.avery, http.MethodPost, keyVaultsPath, api.RegisterKeyVaultRequest{
			Name: "Other", VaultUri: "https://contoso-other.vault.azure.net/", Connection: *entraRef(o.contoso), Sharing: selectedTeams(),
		})
	}
	setConnection := func(to uuid.UUID) func() {
		return func() {
			h.exec(`UPDATE registered_vaults SET entra_tenant_id = $2, version = version + 1 WHERE id = $1`, v.Id, to)
		}
	}

	wantError(t, during(newClient(o.contoso), register), http.StatusConflict, "key_vault_changed")
	// It's the connection that changed, not another admin's edit of the vault.
	res := during(newClient(o.fabr), toFabrikam)
	wantError(t, res, http.StatusConflict, "key_vault_changed")
	if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "The connection changed while") {
		t.Errorf("message = %q", msg)
	}
	// Another admin gave it the same connection meanwhile.
	wantError(t, during(setConnection(o.fabr), toFabrikam), http.StatusConflict, "key_vault_changed")
	setConnection(o.contoso)()
	if n := h.count(`SELECT count(*) FROM registered_vaults WHERE connection_changed_at IS NOT NULL OR name = 'Other'`); n != 0 {
		t.Error("something unchecked was saved")
	}

	// A test with a connection the vault no longer has isn't stored.
	test := func() *response { return h.call(o.avery, http.MethodPost, keyVaultPath(v.Id)+"/test", nil) }
	wantError(t, during(setConnection(o.fabr), test), http.StatusConflict, "key_vault_changed")
	if n := h.count(`SELECT count(*) FROM registered_vaults WHERE last_tested_at = $1`, v.LastTest.TestedAt); n != 1 {
		t.Error("a test with another connection was stored")
	}
	now := time.Now().Add(keyvaults.TestInterval)
	h.keyVaults.Now = func() time.Time { return now }
	wantError(t, during(func() { h.exec(`DELETE FROM registered_vaults`) }, test), http.StatusNotFound, "not_found")

	// Someone registered it first.
	first := func() {
		h.exec(`INSERT INTO registered_vaults (organization_id, name, vault_uri, entra_tenant_id) VALUES ($1, 'First', 'https://contoso-other.vault.azure.net/', $2)`,
			o.orgID, o.contoso)
	}
	wantError(t, during(first, register), http.StatusConflict, "key_vault_registered")
	h.exec(`UPDATE registered_vaults SET vault_uri = 'https://contoso-first.vault.azure.net/'`)
	wantError(t, during(func() { h.exec(`UPDATE registered_vaults SET name = 'OTHER'`) }, register), http.StatusConflict, "key_vault_name_taken")
}

func TestRenameRegisteredVault(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	v := o.paymentsVault(selectedTeams())
	o.registerVault("Shared", "https://contoso-shared.vault.azure.net/", o.contoso)
	checks := h.keyVault.Checks()
	wantError(t, o.updateVault(v.Id, api.UpdateRegisteredVaultRequest{Name: new("SHARED")}), http.StatusConflict, "key_vault_name_taken")
	wantError(t, o.updateVault(v.Id, api.UpdateRegisteredVaultRequest{Name: new("  ")}), http.StatusBadRequest, "invalid_key_vault_name")
	wantError(t, o.updateVault(uuid.New(), api.UpdateRegisteredVaultRequest{Name: new("Payments")}), http.StatusNotFound, "not_found")
	res := o.updateVault(v.Id, api.UpdateRegisteredVaultRequest{Name: new(" payments PRODUCTION ")})
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.RegisteredVault](t, res); got.Name != "payments PRODUCTION" || got.VaultUri != testVault {
		t.Errorf("renamed to %+v", got)
	}
	if h.keyVault.Checks() != checks {
		t.Error("renaming it called the vault")
	}
}

// TestRemoveRegisteredVault covers removing one: never while a binding is
// on it, and one that only writes to the same vault URI isn't.
func TestRemoveRegisteredVault(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	res := o.createBinding(o.blake, o.build, *o.build.ClientSecrets[0].DisplayName, api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	build := decode[api.RotationBinding](t, res)
	v := o.paymentsVault(selectedTeams(o.payments.Id))
	remove := func(confirm string) *response {
		return h.call(o.avery, http.MethodDelete, keyVaultPath(v.Id)+"?confirm="+url.QueryEscape(confirm), nil)
	}
	b := o.onVault(v)

	wantError(t, remove("payments production"), http.StatusBadRequest, "confirmation_mismatch")
	res = remove(v.Name)
	wantError(t, res, http.StatusConflict, "key_vault_in_use")
	if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "1 Rotation binding writes to this vault, the Payments Team's") {
		t.Errorf("message = %q", msg)
	}
	wantStatus(t, h.call(o.blake, http.MethodPut, bindingPath(o.build.Id, build.Id),
		api.UpdateRotationBindingRequest{RegisteredVaultId: &v.Id, KeyVaultSecretName: build.KeyVaultSecretName, Schedule: build.Schedule}), http.StatusOK)
	wantStatus(t, o.updateVault(v.Id, api.UpdateRegisteredVaultRequest{Sharing: new(selectedTeams(o.payments.Id, o.ops.Id))}), http.StatusOK)
	wantStatus(t, h.claim(o.avery, o.fabrOrders.Id, o.ops.Id), http.StatusOK)
	orders := o.detail(o.fabrOrders.Id).AppRegistration
	wantStatus(t, o.createBinding(o.avery, orders, *orders.ClientSecrets[0].DisplayName, api.CreateRotationBindingRequest{
		AdoptCurrentValue: new(true), RegisteredVaultId: &v.Id,
	}), http.StatusCreated)
	res = remove(v.Name)
	wantError(t, res, http.StatusConflict, "key_vault_in_use")
	if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "3 Rotation bindings write to this vault: Payments 2, Operations 1.") {
		t.Errorf("message = %q", msg)
	}
	if n := h.count(`SELECT count(*) FROM registered_vaults`); n != 1 {
		t.Fatal("removed while in use")
	}

	h.exec(`UPDATE rotation_bindings SET registered_vault_id = NULL`)
	wantStatus(t, remove(v.Name), http.StatusNoContent)
	wantError(t, remove(v.Name), http.StatusNotFound, "not_found")
	if n := h.count(`SELECT count(*) FROM rotation_bindings WHERE id = $1 AND vault_uri = $2`, b.Id, testVault); n != 1 {
		t.Error("removing the vault changed a binding")
	}
}

// TestEntraTenantUsedByRegisteredVault covers removing an Entra tenant whose
// Entra connection a vault is reached with.
func TestEntraTenantUsedByRegisteredVault(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	one := o.registerVault("Payments production", testVault, o.fabr)
	remove := func() *response {
		var name string
		if err := h.pool.QueryRow(t.Context(), `SELECT display_name FROM entra_tenants WHERE tenant_id = $1`, o.fabr).Scan(&name); err != nil {
			t.Fatal(err)
		}
		return h.call(o.avery, http.MethodDelete, "/api/v1/orgs/contoso/entra-tenants/"+o.fabr.String()+"?confirm="+url.QueryEscape(name), nil)
	}
	res := remove()
	wantError(t, res, http.StatusConflict, "connection_in_use")
	if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "The Registered vault Payments production uses") || !strings.Contains(msg, "Administration › Key Vaults") {
		t.Errorf("message = %q", msg)
	}
	two := o.registerVault("Shared", "https://contoso-shared.vault.azure.net/", o.fabr)
	res = remove()
	wantError(t, res, http.StatusConflict, "connection_in_use")
	if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "Payments production, Shared.") {
		t.Errorf("message = %q", msg)
	}
	if n := h.count(`SELECT count(*) FROM entra_tenants WHERE tenant_id = $1`, o.fabr); n != 1 {
		t.Fatal("removed while in use")
	}
	wantStatus(t, o.updateVault(one, api.UpdateRegisteredVaultRequest{Connection: entraRef(o.contoso)}), http.StatusOK)
	wantStatus(t, h.call(o.avery, http.MethodDelete, keyVaultPath(two)+"?confirm=Shared", nil), http.StatusNoContent)
	wantStatus(t, remove(), http.StatusNoContent)
}

func TestTestRegisteredVault(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	now := time.Now()
	h.keyVaults.Now = func() time.Time { return now }
	v := o.paymentsVault(selectedTeams())
	other := o.registerVault("Shared", "https://contoso-shared.vault.azure.net/", o.contoso)
	name := vaultURI(t, testVault).Name
	test := func(id uuid.UUID) api.RegisteredVaultTest {
		t.Helper()
		res := h.call(o.avery, http.MethodPost, keyVaultPath(id)+"/test", nil)
		wantStatus(t, res, http.StatusOK)
		return decode[api.RegisteredVaultTest](t, res)
	}
	if got := o.vaultDetail(other).Vault.LastTest; got != nil {
		t.Errorf("never tested, its last test is %+v", got)
	}
	before := h.lastAuditID()
	if got := test(v.Id); !got.Ok || got.Problem != nil || !strings.Contains(got.Message, "Only a rotation proves it may write") {
		t.Errorf("tested %+v", got)
	}
	res := h.call(o.avery, http.MethodPost, keyVaultPath(v.Id)+"/test", nil)
	wantError(t, res, http.StatusTooManyRequests, "rate_limited")
	if res.Header.Get("Retry-After") == "" {
		t.Error("no Retry-After")
	}
	// Per vault.
	test(other)

	connection := "Entra connection (client ID " + contosoSeed.ClientID.String() + ")"
	for _, tc := range []struct {
		problem azure.KeyVaultProblem
		says    string
	}{
		{azure.KeyVaultForbidden, connection + " Key Vault Secrets Officer"},
		{azure.KeyVaultFirewall, "firewall"},
		{azure.KeyVaultWrongTenant, connection},
		{azure.KeyVaultConnection, connection},
	} {
		now = now.Add(keyvaults.TestInterval)
		h.keyVault.FailVault(name, tc.problem)
		got := test(v.Id)
		if got.Ok || got.Problem == nil || string(*got.Problem) != string(tc.problem) || !strings.Contains(got.Message, tc.says) {
			t.Errorf("tested %+v", got)
		}
		stored := o.vaultDetail(v.Id).Vault.LastTest
		if stored == nil || stored.Ok || *stored.Problem != *got.Problem || !strings.Contains(stored.Message, tc.says) || !stored.TestedAt.Equal(got.TestedAt) {
			t.Errorf("stored %+v", stored)
		}
	}
	h.keyVault.FailVault(name, "")

	// A client secret Lookout can't decrypt is a result, not an error.
	var sealed []byte
	if err := h.pool.QueryRow(t.Context(), `SELECT client_secret_ciphertext FROM entra_tenants WHERE tenant_id = $1`, o.contoso).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	h.exec(`UPDATE entra_tenants SET client_secret_ciphertext = '\x00' WHERE tenant_id = $1`, o.contoso)
	now = now.Add(keyvaults.TestInterval)
	if got := test(v.Id); got.Ok || *got.Problem != api.RegisteredVaultProblemClientSecretUnreadable || !strings.Contains(got.Message, "can't decrypt") {
		t.Errorf("tested %+v", got)
	}
	if got := o.vaultDetail(v.Id).Vault.LastTest; got.Ok || *got.Problem != api.RegisteredVaultProblemClientSecretUnreadable {
		t.Errorf("stored %+v", got)
	}
	h.exec(`UPDATE entra_tenants SET client_secret_ciphertext = $2 WHERE tenant_id = $1`, o.contoso, sealed)
	now = now.Add(keyvaults.TestInterval)
	test(v.Id)
	if got := o.vaultDetail(v.Id).Vault.LastTest; !got.Ok || got.Problem != nil {
		t.Errorf("a passing test left %+v", got)
	}
	if h.lastAuditID() != before {
		t.Error("a test was audited")
	}
	wantError(t, h.call(o.avery, http.MethodPost, keyVaultPath(uuid.New())+"/test", nil), http.StatusNotFound, "not_found")

	// A vault under a suffix the deployment no longer allows isn't called.
	checks := h.keyVault.Checks()
	gone := o.registerVault("Elsewhere", "https://contoso-cn.vault.azure.cn/", o.contoso)
	for _, res := range []*response{
		h.call(o.avery, http.MethodPost, keyVaultPath(gone)+"/test", nil),
		o.updateVault(gone, api.UpdateRegisteredVaultRequest{Connection: entraRef(o.fabr)}),
	} {
		wantError(t, res, http.StatusBadRequest, "invalid_vault_uri")
		if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "no longer allows this vault URI") ||
			!strings.Contains(msg, "LOOKOUT_KEY_VAULT_EXTRA_SUFFIXES") || strings.Contains(msg, "Enter the vault's URI") {
			t.Errorf("message = %q", msg)
		}
	}
	if h.keyVault.Checks() != checks {
		t.Error("Lookout called a vault it doesn't allow")
	}
}

// TestRegisteredVaultTestIsOfItsConnection covers a last test once the
// Entra connection it was made with has another client ID: it says nothing
// of the new one.
func TestRegisteredVaultTestIsOfItsConnection(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	now := time.Now()
	h.keyVaults.Now = func() time.Time { return now }
	newClient := func() {
		h.hooks.afterCheck = nil
		h.exec(`UPDATE entra_tenants SET client_id = gen_random_uuid() WHERE tenant_id = $1`, o.contoso)
	}
	test := func() *response {
		now = now.Add(keyvaults.TestInterval)
		return h.call(o.avery, http.MethodPost, keyVaultsPath+"/"+o.vaultNamed("Payments production").String()+"/test", nil)
	}
	v := o.paymentsVault(selectedTeams())
	newClient()
	if got := o.vaultDetail(v.Id).Vault.LastTest; got != nil {
		t.Errorf("with another client ID, its last test is %+v", got)
	}
	wantStatus(t, test(), http.StatusOK)
	if o.vaultDetail(v.Id).Vault.LastTest == nil {
		t.Error("a test with the new client ID isn't its last test")
	}
	h.hooks.afterCheck = newClient
	wantError(t, test(), http.StatusConflict, "key_vault_changed")
	if got := o.vaultDetail(v.Id).Vault.LastTest; got != nil {
		t.Errorf("a test with the old client ID was stored: %+v", got)
	}
	// Another connection's test is of its own client ID.
	wantStatus(t, o.updateVault(v.Id, api.UpdateRegisteredVaultRequest{Connection: entraRef(o.fabr)}), http.StatusOK)
	if got := o.vaultDetail(v.Id).Vault.LastTest; got == nil || !got.Ok {
		t.Errorf("after a connection change its last test is %+v", got)
	}
}

// TestRegisteredVaultLastTestClock covers a test that waits for the
// Organization's lock: it's stored as of when it's stored, after whatever it
// waited for.
func TestRegisteredVaultLastTestClock(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	v := o.paymentsVault(selectedTeams())
	other := dbtest.OtherProcess(t, h.pool)
	tx, err := other.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if _, err := tx.Exec(t.Context(), `SELECT id FROM organizations WHERE id = $1 FOR KEY SHARE`, o.orgID); err != nil {
		t.Fatal(err)
	}
	done := make(chan *response, 1)
	go func() { done <- h.call(o.avery, http.MethodPost, keyVaultPath(v.Id)+"/test", nil) }()
	o.waitForLock(other)
	var released time.Time
	if err := tx.QueryRow(t.Context(), `SELECT clock_timestamp()`).Scan(&released); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	res := <-done
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.RegisteredVaultTest](t, res); got.TestedAt.Before(released) {
		t.Errorf("tested at %s, before the lock was released at %s", got.TestedAt, released)
	}
}

// TestVaultCheckTimesOut covers a vault that never answers: the check ends
// in time to say so.
func TestVaultCheckTimesOut(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	v := o.paymentsVault(selectedTeams())
	wantStatus(t, o.updateVault(v.Id, api.UpdateRegisteredVaultRequest{Sharing: new(selectedTeams(o.payments.Id))}), http.StatusOK)
	h.keyVaults.CheckTimeout, h.bindings.CheckTimeout = 50*time.Millisecond, 50*time.Millisecond
	h.hooks.beforeCheck = func(ctx context.Context) { <-ctx.Done() }
	res := h.call(o.avery, http.MethodPost, keyVaultsPath, api.RegisterKeyVaultRequest{
		Name: "Other", VaultUri: "https://contoso-other.vault.azure.net/", Connection: *entraRef(o.contoso), Sharing: selectedTeams(),
	})
	wantError(t, res, http.StatusBadGateway, "key_vault_unreachable")
	res = h.call(o.avery, http.MethodPost, keyVaultPath(v.Id)+"/test", nil)
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.RegisteredVaultTest](t, res); got.Ok || *got.Problem != api.RegisteredVaultProblemUnreachable {
		t.Errorf("tested %+v", got)
	}
	// As a binding's pre-check does, of an unregistered vault or a
	// Registered one.
	wantError(t, o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{VaultUri: new("https://contoso-other.vault.azure.net/")}),
		http.StatusBadGateway, "key_vault_unreachable")
	wantError(t, o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{RegisteredVaultId: &v.Id}),
		http.StatusBadGateway, "key_vault_unreachable")
}

// TestRegisteredVaultVersion covers a change made from a stale copy of the
// vault: it's refused, and undoes nothing.
func TestRegisteredVaultVersion(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	v := o.paymentsVault(selectedTeams(o.payments.Id))
	version := func() int {
		t.Helper()
		return o.vaultDetail(v.Id).Vault.Version
	}
	stale := v.Version

	// Every change counts, and only a change.
	for _, tc := range []struct {
		what    string
		change  api.UpdateRegisteredVaultRequest
		changes bool
	}{
		{"a new name", api.UpdateRegisteredVaultRequest{Name: new("Payments prod")}, true},
		{"the same name", api.UpdateRegisteredVaultRequest{Name: new("Payments prod")}, false},
		{"another Team", api.UpdateRegisteredVaultRequest{Sharing: new(selectedTeams(o.payments.Id, o.ops.Id))}, true},
		{"one Team fewer", api.UpdateRegisteredVaultRequest{Sharing: new(selectedTeams(o.ops.Id))}, true},
		{"the same Teams", api.UpdateRegisteredVaultRequest{Sharing: new(selectedTeams(o.ops.Id))}, false},
		{"All Teams", api.UpdateRegisteredVaultRequest{Sharing: &api.SetRegisteredVaultSharing{AllTeams: true}}, true},
		{"the remembered Teams", api.UpdateRegisteredVaultRequest{Sharing: new(selectedTeams(o.ops.Id))}, true},
		{"another connection", api.UpdateRegisteredVaultRequest{Connection: entraRef(o.fabr)}, true},
		{"all of them", api.UpdateRegisteredVaultRequest{
			Name: new("Payments production"), Connection: entraRef(o.contoso), Sharing: new(selectedTeams(o.payments.Id)),
		}, true},
		{"nothing", api.UpdateRegisteredVaultRequest{}, false},
	} {
		at := version()
		want := at
		if tc.changes {
			want++
		}
		res := o.updateVault(v.Id, tc.change)
		wantStatus(t, res, http.StatusOK)
		if got := decode[api.RegisteredVault](t, res).Version; got != want || version() != want {
			t.Errorf("%s: version %d, then %d, want %d", tc.what, at, got, want)
		}
	}
	at := version()
	wantStatus(t, h.call(o.avery, http.MethodPost, keyVaultPath(v.Id)+"/test", nil), http.StatusOK)
	if version() != at {
		t.Error("a test counts as a change")
	}

	// From the stale version, nothing changes, and no vault is called.
	before, checks, audited := o.vaultDetail(v.Id).Vault, h.keyVault.Checks(), h.lastAuditID()
	for what, req := range map[string]api.UpdateRegisteredVaultRequest{
		"name":             {Name: new("Renamed")},
		"connection":       {Connection: entraRef(o.fabr)},
		"same connection":  {Connection: entraRef(o.contoso)},
		"sharing":          {Sharing: &api.SetRegisteredVaultSharing{AllTeams: true}},
		"nothing":          {},
		"a future version": {Name: new("Renamed")},
	} {
		req.Version = stale
		if what == "a future version" {
			req.Version = at + 1
		}
		res := o.updateVaultAt(v.Id, req)
		wantError(t, res, http.StatusConflict, "key_vault_changed")
		if msg := decode[api.Error](t, res).Message; msg != "Another Organization admin changed this vault since you opened it. Reload it, check it, and make your change again." {
			t.Errorf("%s: message = %q", what, msg)
		}
	}
	after := o.vaultDetail(v.Id).Vault
	if after.Name != before.Name || after.Connection != before.Connection || after.Sharing.AllTeams || len(after.Sharing.Teams) != 1 || after.Version != at {
		t.Errorf("a stale change was saved: %+v", after)
	}
	if h.keyVault.Checks() != checks || h.lastAuditID() != audited {
		t.Error("a stale change called the vault, or was audited")
	}

	// Two admins edit its sharing from the same version: the second is
	// refused, and the first's change stays.
	first := api.UpdateRegisteredVaultRequest{Version: at, Sharing: new(selectedTeams(o.payments.Id, o.ops.Id))}
	second := api.UpdateRegisteredVaultRequest{Version: at, Sharing: new(selectedTeams())}
	wantStatus(t, o.updateVaultAt(v.Id, first), http.StatusOK)
	wantError(t, o.updateVaultAt(v.Id, second), http.StatusConflict, "key_vault_changed")
	if got := o.vaultDetail(v.Id).Vault.Sharing.Teams; len(got) != 2 {
		t.Errorf("the first admin's sharing was undone: %+v", got)
	}

	// It's compared again under the lock, whatever it changes, and whatever
	// changed while the vault was checked.
	for what, req := range map[string]api.UpdateRegisteredVaultRequest{
		"a name":       {Name: new("Renamed")},
		"a connection": {Connection: entraRef(o.fabr)},
	} {
		req.Version = version()
		other := dbtest.OtherProcess(t, h.pool)
		tx, err := other.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, sql := range []string{
			`SELECT id FROM organizations WHERE id = $1 FOR UPDATE`,
			`UPDATE registered_vaults SET version = version + 1 WHERE organization_id = $1`,
		} {
			if _, err := tx.Exec(t.Context(), sql, o.orgID); err != nil {
				t.Fatal(err)
			}
		}
		done := make(chan *response, 1)
		go func() { done <- o.updateVaultAt(v.Id, req) }()
		o.waitForLock(other)
		if err := tx.Commit(t.Context()); err != nil {
			t.Fatal(err)
		}
		if res := <-done; res.StatusCode != http.StatusConflict {
			t.Errorf("%s: status %d, want 409\n%s", what, res.StatusCode, res.Body)
		}
	}
}

// TestRegisteredVaultConnectionChangeUncommitted covers a rotation that
// starts once a change of its vault's connection has been made, but not
// committed, and so writes with the old one: the change is dated before the
// rotation started, and the new connection still isn't verified.
func TestRegisteredVaultConnectionChangeUncommitted(t *testing.T) {
	t.Parallel()
	for _, written := range []bool{false, true} {
		t.Run(fmt.Sprintf("written before: %v", written), func(t *testing.T) {
			parallel(t)
			o := newBindingsOrg(t)
			h := o.h
			v := o.paymentsVault(selectedTeams(o.payments.Id))
			b := o.onVault(v)
			if written {
				if err := o.rotateNow(b.Id); err != nil {
					t.Fatal(err)
				}
			}
			h.exec(`UPDATE rotation_bindings SET rotation_requested_at = now() WHERE id = $1`, b.Id)
			other := dbtest.OtherProcess(t, h.pool)
			tx, err := other.Begin(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()
			// Sharing it with the Team, after its connection changes, waits.
			if _, err := tx.Exec(t.Context(), `SELECT id FROM teams WHERE id = $1 FOR UPDATE`, o.ops.Id); err != nil {
				t.Fatal(err)
			}
			done := make(chan *response, 1)
			go func() {
				done <- o.updateVault(v.Id, api.UpdateRegisteredVaultRequest{Connection: entraRef(o.fabr), Sharing: new(selectedTeams(o.payments.Id, o.ops.Id))})
			}()
			o.waitForLock(other)
			// The worker, a process of its own.
			worker, err := bindings.NewRotator(other, bindings.RotatorOptions{
				Keys: h.keys, Graph: h.graph, KeyVault: hookKeyVault{KeyVault: h.keyVault, h: h.hooks}, Recorder: h.recorder,
			})
			if err != nil {
				t.Fatal(err)
			}
			h.hooks.beforeSetSecret = func() {
				h.hooks.beforeSetSecret = nil
				if err := tx.Commit(t.Context()); err != nil {
					t.Error(err)
				}
				wantStatus(t, <-done, http.StatusOK)
			}
			if _, err := worker.Rotate(t.Context(), b.Id); err != nil {
				t.Fatal(err)
			}
			if n := h.count(`SELECT count(*) FROM rotation_bindings b JOIN registered_vaults v ON v.id = b.registered_vault_id
				WHERE b.id = $1 AND b.last_rotated_at > v.connection_changed_at AND b.vault_verified_at IS NOT NULL`, b.Id); n != 1 {
				t.Error("the rotation didn't write after the change, or isn't recorded as having written")
			}
			if w := o.detail(o.hr.Id).Bindings[0].Warning; w == nil || !strings.Contains(*w, "since an Organization admin changed") {
				t.Errorf("a write with the old connection verified the new one: %v", w)
			}
			if err := o.rotateNow(b.Id); err != nil {
				t.Fatal(err)
			}
			if o.detail(o.hr.Id).Bindings[0].Warning != nil {
				t.Error("a write with the new connection didn't verify it")
			}
		})
	}
}

// TestRegisteredVaultRenamedDuringRotation covers a binding on a Registered
// vault whose Key Vault secret name changes while it rotates, with the same
// connection: the write was to the old name, so says nothing of the new one.
func TestRegisteredVaultRenamedDuringRotation(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	v := o.paymentsVault(selectedTeams(o.payments.Id))
	b := o.onVault(v)
	h.hooks.beforeSetSecret = func() {
		h.hooks.beforeSetSecret = nil
		h.exec(`UPDATE rotation_bindings SET key_vault_secret_name = 'renamed', vault_verified_at = NULL WHERE id = $1`, b.Id)
	}
	if err := o.rotateNow(b.Id); err != nil {
		t.Fatal(err)
	}
	if n := h.count(`SELECT count(*) FROM rotation_bindings WHERE id = $1 AND vault_verified_at IS NULL AND last_rotated_at IS NOT NULL`, b.Id); n != 1 {
		t.Error("a write under the old name verified the new one")
	}
	if err := o.rotateNow(b.Id); err != nil {
		t.Fatal(err)
	}
	if o.detail(o.hr.Id).Bindings[0].Warning != nil {
		t.Error("a write under the new name didn't verify it")
	}
}

// TestRemoveRegisteredVaultRechecksAdmin covers an Organization admin
// demoted between asking to remove a vault and the lock.
func TestRemoveRegisteredVaultRechecksAdmin(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	v := o.paymentsVault(selectedTeams())
	// Blake is a member, whatever the membership read earlier said.
	m := tenancy.Membership{OrgID: o.orgID, AccountID: o.blake.accountID, Role: tenancy.RoleAdmin}
	if err := h.keyVaults.Remove(t.Context(), m, v.Id, v.Name); !errors.Is(err, tenancy.ErrForbidden) {
		t.Errorf("removed as a member: %v, want ErrForbidden", err)
	}
	if n := h.count(`SELECT count(*) FROM registered_vaults`); n != 1 {
		t.Error("a member removed it")
	}
}

// TestRegisteredVaultDetail covers the bindings a vault's page shows: those
// on it, and those that still write to its vault URI without being on it.
func TestRegisteredVaultDetail(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	// It's registered once a binding already writes there.
	res := o.createBinding(o.blake, o.build, *o.build.ClientSecrets[0].DisplayName, api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	unregistered := decode[api.RotationBinding](t, res)
	v := o.paymentsVault(selectedTeams(o.payments.Id, o.ops.Id))
	emptyID := o.registerVault("Empty", "https://contoso-empty.vault.azure.net/", o.contoso)
	empty := o.vaultDetail(emptyID)
	if len(empty.TeamBindings) != 0 || empty.Vault.LastWrittenAt != nil {
		t.Errorf("with no bindings: %+v", empty)
	}
	if got := o.vaultBindings(emptyID, ""); got.Total != 0 || len(got.Bindings) != 0 || got.NextCursor != nil {
		t.Errorf("with no bindings, lists %+v", got)
	}
	b := o.onVault(v)
	wantStatus(t, h.claim(o.avery, o.fabrOrders.Id, o.ops.Id), http.StatusOK)
	orders := o.detail(o.fabrOrders.Id).AppRegistration
	res = o.createBinding(o.avery, orders, *orders.ClientSecrets[0].DisplayName, api.CreateRotationBindingRequest{VaultUri: new("https://contoso-old.vault.azure.net/")})
	wantStatus(t, res, http.StatusCreated)
	failing := decode[api.RotationBinding](t, res)
	// It wrote to its vault before it was moved to this one, not since.
	o.mustRotate()
	wantStatus(t, h.call(o.avery, http.MethodPut, bindingPath(orders.Id, failing.Id),
		api.UpdateRotationBindingRequest{RegisteredVaultId: &v.Id, KeyVaultSecretName: failing.KeyVaultSecretName, Schedule: failing.Schedule}), http.StatusOK)
	h.exec(`UPDATE rotation_bindings SET failing_since = now() WHERE id = $1`, failing.Id)
	// A binding on another vault isn't there.
	wantStatus(t, h.claim(o.avery, o.payroll.Id, o.ops.Id), http.StatusOK)
	wantStatus(t, o.createBinding(o.avery, o.payroll, *o.payroll.ClientSecrets[0].DisplayName, api.CreateRotationBindingRequest{
		AdoptCurrentValue: new(true), VaultUri: new("https://contoso-other.vault.azure.net/"), KeyVaultSecretName: "elsewhere",
	}), http.StatusCreated)

	d := o.vaultDetail(v.Id)
	listed := o.vaultBindings(v.Id, "")
	if d.Vault.BindingCount != 2 || d.Vault.FailingBindingCount != 1 || d.Vault.UnregisteredBindingCount != 1 || listed.Total != 3 || d.Vault.LastWrittenAt != nil {
		t.Errorf("counted %+v of %d", d.Vault, listed.Total)
	}
	var order []uuid.UUID
	for _, b := range listed.Bindings {
		order = append(order, b.Id)
	}
	if !slices.Equal(order, []uuid.UUID{unregistered.Id, failing.Id, b.Id}) || listed.NextCursor != nil {
		t.Errorf("order is %v, next %v", order, listed.NextCursor)
	}
	first, second := listed.Bindings[0], listed.Bindings[1]
	if first.Registered || *first.TeamName != "Payments" || first.AppRegistrationName != o.build.DisplayName || first.State != api.Active {
		t.Errorf("unregistered is %+v", first)
	}
	if !second.Registered || second.State != api.Failing || second.EntraTenantId != o.fabr || second.EntraTenantName == "" || second.KeyVaultSecretName != failing.KeyVaultSecretName {
		t.Errorf("failing is %+v", second)
	}
	if len(d.TeamBindings) != 2 || d.TeamBindings[0].Bindings != 1 || d.TeamBindings[0].TeamName != "Operations" || d.TeamBindings[1].TeamName != "Payments" {
		t.Errorf("per Team %+v", d.TeamBindings)
	}

	if err := o.rotateNow(b.Id); err != nil {
		t.Fatal(err)
	}
	if got := o.vaultDetail(v.Id).Vault.LastWrittenAt; got == nil || time.Since(*got) > time.Minute {
		t.Errorf("last written %v", got)
	}
	// Broken counts with failing in the order, not in the count.
	h.exec(`UPDATE rotation_bindings SET broken_at = now() WHERE id = $1`, b.Id)
	if got := o.vaultDetail(v.Id).Vault; got.FailingBindingCount != 1 {
		t.Errorf("%d failing", got.FailingBindingCount)
	}
	// A failing binding that reaches the vault URI unregistered counts too:
	// failing is a part of the total the page shows (#491).
	h.exec(`UPDATE rotation_bindings SET failing_since = now() WHERE id = $1`, unregistered.Id)
	if got := o.vaultDetail(v.Id).Vault; got.FailingBindingCount != 2 || got.BindingCount != 2 || got.UnregisteredBindingCount != 1 {
		t.Errorf("with an unregistered one failing, counted %+v", got)
	}

	// 25 a page unless asked, the unregistered first, and every one is
	// reached once, in order, page by page.
	h.exec(`INSERT INTO rotation_bindings (organization_id, app_registration_id, vault_uri, key_vault_secret_name, registered_vault_id,
			lifetime_days, heads_up_offset_days, rotation_threshold_days, deletion_warning_offset_days, grace_period_days)
		SELECT organization_id, app_registration_id, vault_uri, 'more-' || n, $2, 180, 40, 30, 15, 0 FROM rotation_bindings, generate_series(1, 250) n WHERE id = $1`, b.Id, v.Id)
	first25 := o.vaultBindings(v.Id, "")
	if len(first25.Bindings) != keyvaults.DefaultLimit || first25.Total != 253 || first25.NextCursor == nil || first25.Bindings[0].Id != unregistered.Id {
		t.Errorf("listed %d of %d, first %s", len(first25.Bindings), first25.Total, first25.Bindings[0].Id)
	}
	var all []api.RegisteredVaultBinding
	cursor := ""
	for pages := 0; ; pages++ {
		if pages > 10 {
			t.Fatal("more pages than bindings")
		}
		page := o.vaultBindings(v.Id, "limit=30"+cursor)
		if page.Total != 253 {
			t.Errorf("page %d counts %d", pages, page.Total)
		}
		all = append(all, page.Bindings...)
		if page.NextCursor == nil {
			break
		}
		cursor = "&cursor=" + *page.NextCursor
	}
	seen := map[uuid.UUID]bool{}
	for i, got := range all {
		if seen[got.Id] {
			t.Errorf("%s listed twice", got.KeyVaultSecretName)
		}
		seen[got.Id] = true
		if i > 0 && bindingOrder(all[i-1]) > bindingOrder(got) {
			t.Errorf("%s comes after %s", got.KeyVaultSecretName, all[i-1].KeyVaultSecretName)
		}
	}
	if len(all) != 253 || all[0].Id != unregistered.Id {
		t.Errorf("reached %d of 253, the first %s", len(all), all[0].KeyVaultSecretName)
	}
}

// bindingOrder is where a Registered vault lists a Rotation binding, as
// text that sorts as they do: unregistered first, then failing and broken,
// then by app registration and Key Vault secret name. The names here are
// ASCII, so they sort the same in Go as in the database.
func bindingOrder(b api.RegisteredVaultBinding) string {
	rank := func(v bool) string {
		if v {
			return "1"
		}
		return "0"
	}
	healthy := b.State != api.Failing && b.State != api.Broken
	return rank(b.Registered) + rank(healthy) + strings.ToLower(b.AppRegistrationName) + "\x00" + b.KeyVaultSecretName
}

// TestRegisteredVaultBindingSchedules covers when a vault's page says each
// binding next rotates, and how its rotations go: as its own app
// registration says it, whichever Entra tenant that's in.
func TestRegisteredVaultBindingSchedules(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	v := o.paymentsVault(selectedTeams(o.payments.Id, o.ops.Id))
	on := func(br *browser, app api.AppRegistration, name string, req api.CreateRotationBindingRequest) api.RotationBinding {
		t.Helper()
		req.RegisteredVaultId, req.KeyVaultSecretName, req.AdoptCurrentValue = &v.Id, name, new(true)
		res := o.createBinding(br, app, *app.ClientSecrets[0].DisplayName, req)
		wantStatus(t, res, http.StatusCreated)
		return decode[api.RotationBinding](t, res)
	}
	waiting := on(o.blake, o.hr, "waiting", api.CreateRotationBindingRequest{
		Schedule: days{Rotation: new(21)}.in(builtinSchedule()),
	})
	if err := o.rotateNow(waiting.Id); err != nil {
		t.Fatal(err)
	}
	failing := on(o.blake, o.build, "failing", api.CreateRotationBindingRequest{})
	o.failRotations(failing.Id, 1)
	h.exec(`UPDATE rotation_bindings SET failing_since = now() WHERE id = $1`, failing.Id)
	// In another Entra tenant, whose policy no longer allows its values.
	wantStatus(t, h.claim(o.avery, o.fabrOrders.Id, o.ops.Id), http.StatusOK)
	invalid := on(o.avery, o.detail(o.fabrOrders.Id).AppRegistration, "invalid", api.CreateRotationBindingRequest{})
	h.exec(`UPDATE entra_tenants SET password_lifetime_status = 'set', password_lifetime_days = 10 WHERE tenant_id = $1`, o.fabr)
	// A rotation that waits to write, which Blake hurries.
	h.exec(`UPDATE rotation_bindings SET rotation_requested_at = now(), rotation_lease = gen_random_uuid(), rotation_started_at = now(), rotation_attempt_name = 'waiting',
		rotation_attempt_end = now() + interval '180 days', rotation_created_at = now(), rotation_writes_at = now() + interval '10 minutes' WHERE id = $1`, waiting.Id)
	wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, waiting.Id)+"/write-now", nil), http.StatusAccepted)

	got := map[uuid.UUID]api.RegisteredVaultBinding{}
	for _, b := range o.vaultBindings(v.Id, "").Bindings {
		got[b.Id] = b
	}
	if len(got) != 3 {
		t.Fatalf("%d bindings, want 3", len(got))
	}
	for _, b := range []api.RotationBinding{waiting, failing, invalid} {
		want := o.detail(b.AppRegistrationId).Bindings[0]
		have := got[b.Id]
		if !reflect.DeepEqual(have.FailingSince, want.FailingSince) || have.ConsecutiveFailures != want.ConsecutiveFailures ||
			have.RotationQueued != want.RotationQueued || !reflect.DeepEqual(have.Rotation, want.Rotation) ||
			have.Schedule != want.Schedule || !reflect.DeepEqual(have.InvalidReason, want.InvalidReason) || !reflect.DeepEqual(have.CurrentClientSecret, want.CurrentClientSecret) {
			t.Errorf("%s is listed as %+v, and its app registration says %+v", b.KeyVaultSecretName, have, want)
		}
	}
	if b := got[waiting.Id]; b.Rotation == nil || b.Rotation.WriteNow == nil || !b.RotationQueued || b.Schedule.RotationThresholdDays != 21 || b.CurrentClientSecret == nil {
		t.Errorf("waiting is %+v", b)
	}
	if b := got[failing.Id]; b.State != api.Failing || b.ConsecutiveFailures != 1 || b.FailingSince == nil {
		t.Errorf("failing is %+v", b)
	}
	if b := got[invalid.Id]; b.InvalidReason == nil || b.Schedule != builtinSchedule() {
		t.Errorf("invalid is %+v", b)
	}
}

// TestSchedulesAreForAdmins covers package bindings' own checks of who may
// list the schedules of bindings across app registrations, and of which.
func TestSchedulesAreForAdmins(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	res := o.onHR(o.blake, api.CreateRotationBindingRequest{})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	svc := o.h.bindings
	admin := tenancy.Membership{OrgID: o.orgID, AccountID: o.avery.accountID, Role: tenancy.RoleAdmin}
	got, err := svc.Schedules(t.Context(), admin, []uuid.UUID{b.Id, uuid.New()})
	if _, ok := got[b.Id]; err != nil || len(got) != 1 || !ok {
		t.Errorf("an admin gets %v, %v", got, err)
	}
	member := tenancy.Membership{OrgID: o.orgID, AccountID: o.blake.accountID, Role: tenancy.RoleMember}
	if _, err := svc.Schedules(t.Context(), member, []uuid.UUID{b.Id}); !errors.Is(err, tenancy.ErrForbidden) {
		t.Errorf("a member gets %v", err)
	}
	// Another Organization's admin, naming this one's binding.
	elsewhere := tenancy.Membership{OrgID: uuid.New(), AccountID: o.avery.accountID, Role: tenancy.RoleAdmin}
	if got, err := svc.Schedules(t.Context(), elsewhere, []uuid.UUID{b.Id}); err != nil || len(got) != 0 {
		t.Errorf("another Organization's admin gets %v, %v", got, err)
	}
}
