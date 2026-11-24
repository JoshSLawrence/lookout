package httpapi_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
)

// registerVault registers a vault, reached with an Entra tenant's Entra
// connection, straight in the database.
func (o *bindingsOrg) registerVault(name, uri string, entraTenant uuid.UUID) uuid.UUID {
	o.h.t.Helper()
	var id uuid.UUID
	if err := o.h.pool.QueryRow(o.h.t.Context(), `INSERT INTO registered_vaults (organization_id, name, vault_uri, entra_tenant_id)
		VALUES ($1, $2, $3, $4) RETURNING id`, o.orgID, name, uri, entraTenant).Scan(&id); err != nil {
		o.h.t.Fatal(err)
	}
	return id
}

// lastError is why the binding's last rotation failed.
func (o *bindingsOrg) lastError(appID uuid.UUID) string {
	o.h.t.Helper()
	if e := o.detail(appID).Bindings[0].LastError; e != nil {
		return *e
	}
	return ""
}

// TestRegisteredVaultDecidesTheVaultsConnection covers a binding of an app
// registration in one Entra tenant that writes to a vault in another, as
// one in an Entra tenant that holds no vaults must: Microsoft Graph is
// reached as the app registration's tenant, and the vault with its
// Registered vault's connection.
func TestRegisteredVaultDecidesTheVaultsConnection(t *testing.T) {
	o := newBindingsOrg(t)
	h := o.h
	vault := vaultURI(t, testVault)
	h.keyVault.SetVaultTenant(vault.Name, o.contoso)
	wantStatus(t, h.claim(o.avery, o.fabrOrders.Id, o.payments.Id), http.StatusOK)
	orders := o.detail(o.fabrOrders.Id).AppRegistration
	secret := *orders.ClientSecrets[0].DisplayName

	// Unregistered, the vault is reached as the app registration's own
	// Entra tenant, whose tokens it refuses.
	res := o.createBinding(o.avery, orders, secret, api.CreateRotationBindingRequest{})
	wantError(t, res, http.StatusBadGateway, "key_vault_wrong_tenant")
	if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "not in the app registration's Entra tenant") {
		t.Errorf("message = %q", msg)
	}

	// On the Registered vault, its rotation writes there.
	h.keyVault.SetVaultTenant(vault.Name, o.fabr)
	res = o.createBinding(o.avery, orders, secret, api.CreateRotationBindingRequest{KeyVaultSecretName: "orders"})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	h.keyVault.SetVaultTenant(vault.Name, o.contoso)
	registered := o.registerVault("Payments production", testVault, o.contoso)
	h.exec(`UPDATE rotation_bindings SET registered_vault_id = $2 WHERE id = $1`, b.Id, registered)
	inFabrikam, inContoso := h.graph.PasswordsAdded(o.fabr), h.graph.PasswordsAdded(o.contoso)
	o.mustRotate()
	if n := len(h.keyVault.Versions(vault, "orders")); n != 1 {
		t.Errorf("%d versions written, want 1", n)
	}
	if f, c := h.graph.PasswordsAdded(o.fabr)-inFabrikam, h.graph.PasswordsAdded(o.contoso)-inContoso; f != 1 || c != 0 {
		t.Errorf("client secrets created: %d in the app registration's Entra tenant, %d in the vault's; want 1 and 0", f, c)
	}

	// A new Key Vault secret name on it is pre-checked, and rotated, with
	// its connection too.
	put := func(uri, name string) *response {
		return h.call(o.avery, http.MethodPut, bindingPath(orders.Id, b.Id), api.UpdateRotationBindingRequest{VaultUri: uri, KeyVaultSecretName: name})
	}
	wantStatus(t, put(testVault, "orders-renamed"), http.StatusOK)
	o.mustRotate()
	if n := len(h.keyVault.Versions(vault, "orders-renamed")); n != 1 {
		t.Errorf("%d versions written under the new name, want 1", n)
	}

	// Its failures name the Registered vault, and never the connection.
	for _, tc := range []struct {
		problem azure.KeyVaultProblem
		says    string
	}{
		{azure.KeyVaultForbidden, "Key Vault Secrets Officer"},
		{azure.KeyVaultWrongTenant, "a connection from the vault's own Entra tenant"},
		{azure.KeyVaultConnection, "couldn't get a token"},
	} {
		h.keyVault.FailVault(vault.Name, tc.problem)
		res := put(testVault, "orders-again")
		wantStatus(t, res, http.StatusBadGateway)
		h.exec(`UPDATE rotation_bindings SET rotation_requested_at = now() WHERE id = $1`, b.Id)
		_, _ = h.rotator.Rotate(t.Context(), b.Id)
		for what, msg := range map[string]string{"pre-check": decode[api.Error](t, res).Message, "rotation": o.lastError(orders.Id)} {
			if !strings.Contains(msg, `"Payments production"`) || !strings.Contains(msg, tc.says) || !strings.Contains(msg, "Ask an Organization admin") ||
				strings.Contains(msg, "Contoso") || strings.Contains(msg, contosoSeed.ClientID.String()) {
				t.Errorf("%s of %s says %q", what, tc.problem, msg)
			}
		}
	}
	h.keyVault.FailVault(vault.Name, "")

	// Another vault URI leaves the Registered vault, and so is reached as
	// the app registration's own Entra tenant again.
	const other = "https://fabrikam-orders.vault.azure.net/"
	h.keyVault.SetVaultTenant(vaultURI(t, other).Name, o.contoso)
	wantError(t, put(other, "orders"), http.StatusBadGateway, "key_vault_wrong_tenant")
	h.keyVault.SetVaultTenant(vaultURI(t, other).Name, o.fabr)
	wantStatus(t, put(other, "orders"), http.StatusOK)
	if n := h.count(`SELECT count(*) FROM rotation_bindings WHERE id = $1 AND registered_vault_id IS NULL AND vault_uri = $2`, b.Id, other); n != 1 {
		t.Error("moved to another vault URI, the binding is still on the Registered vault")
	}
	o.mustRotate()
	if n := len(h.keyVault.Versions(vaultURI(t, other), "orders")); n != 1 {
		t.Errorf("%d versions written to the other vault, want 1", n)
	}
}

// TestRegisteredVaultUnreadableConnection covers a Registered vault whose
// connection's client secret doesn't open: the rotation fails before it
// asks Graph for anything, saying which vault, and Lookout carries on.
func TestRegisteredVaultUnreadableConnection(t *testing.T) {
	o := newBindingsOrg(t)
	h := o.h
	wantStatus(t, h.claim(o.avery, o.fabrOrders.Id, o.payments.Id), http.StatusOK)
	orders := o.detail(o.fabrOrders.Id).AppRegistration
	res := o.createBinding(o.avery, orders, *orders.ClientSecrets[0].DisplayName, api.CreateRotationBindingRequest{})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	h.exec(`UPDATE rotation_bindings SET registered_vault_id = $2 WHERE id = $1`, b.Id, o.registerVault("Payments production", testVault, o.contoso))
	h.exec(`UPDATE entra_tenants SET client_secret_ciphertext = '\x00' WHERE tenant_id = $1`, o.contoso)
	before := h.graph.PasswordsAdded(o.fabr)
	if err := h.rotateAll()[b.Id]; err == nil {
		t.Fatal("the rotation succeeded")
	}
	if msg := o.lastError(orders.Id); !strings.Contains(msg, `the Registered vault "Payments production"`) || !strings.Contains(msg, "master key") {
		t.Errorf("last error = %q", msg)
	}
	if h.graph.PasswordsAdded(o.fabr) != before {
		t.Error("it created a client secret anyway")
	}
}

// TestRegisteredVaultConstraints covers what the database refuses, whatever
// the code does.
func TestRegisteredVaultConstraints(t *testing.T) {
	o := newBindingsOrg(t)
	h := o.h
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	const other = "https://contoso-shared.vault.azure.net/"
	payments, shared := o.registerVault("Payments production", testVault, o.contoso), o.registerVault("Shared", other, o.contoso)
	if n := h.count(`SELECT count(*) FROM rotation_bindings WHERE registered_vault_id IS NOT NULL`); n != 0 {
		t.Error("registering a vault attached the binding that already writes to it")
	}
	h.exec(`UPDATE rotation_bindings SET registered_vault_id = $2 WHERE id = $1`, b.Id, payments)
	var elsewhere uuid.UUID
	if err := h.pool.QueryRow(t.Context(), `INSERT INTO organizations (name, slug, created_by) VALUES ('Fabrikam', 'fabrikam-vaults', $1) RETURNING id`, o.avery.accountID).Scan(&elsewhere); err != nil {
		t.Fatal(err)
	}
	for what, q := range map[string]struct {
		sql  string
		args []any
	}{
		"a binding whose vault URI isn't its Registered vault's": {`UPDATE rotation_bindings SET registered_vault_id = $2 WHERE id = $1`, []any{b.Id, shared}},
		"a vault URI changing under a binding":                   {`UPDATE registered_vaults SET vault_uri = 'https://contoso-x.vault.azure.net/' WHERE id = $1`, []any{payments}},
		"removing a vault in use":                                {`DELETE FROM registered_vaults WHERE id = $1`, []any{payments}},
		"removing an Entra tenant whose connection is in use":    {`DELETE FROM entra_tenants WHERE tenant_id = $1`, []any{o.contoso}},
		"registering a vault URI twice": {`INSERT INTO registered_vaults (organization_id, name, vault_uri, entra_tenant_id) VALUES ($1, 'Again', $2, $3)`,
			[]any{o.orgID, testVault, o.contoso}},
		"a name that differs only in case": {`INSERT INTO registered_vaults (organization_id, name, vault_uri, entra_tenant_id) VALUES ($1, 'SHARED', 'https://contoso-x.vault.azure.net/', $2)`,
			[]any{o.orgID, o.contoso}},
		"another Organization's Entra connection": {`INSERT INTO registered_vaults (organization_id, name, vault_uri, entra_tenant_id) VALUES ($1, 'Theirs', $2, $3)`,
			[]any{elsewhere, testVault, o.contoso}},
		"a share with another Organization's Team": {`INSERT INTO registered_vault_teams (registered_vault_id, team_id, organization_id) VALUES ($1, $2, $3)`,
			[]any{shared, o.payments.Id, elsewhere}},
	} {
		if _, err := h.pool.Exec(t.Context(), q.sql, q.args...); err == nil {
			t.Errorf("the database allowed %s", what)
		}
	}

	// With its bindings and claims gone, which each refuse it, deleting the
	// Organization takes everything else with it.
	h.exec(`INSERT INTO registered_vault_teams (registered_vault_id, team_id, organization_id) VALUES ($1, $2, $3)`, shared, o.payments.Id, o.orgID)
	h.exec(`DELETE FROM rotation_bindings WHERE organization_id = $1`, o.orgID)
	h.exec(`DELETE FROM claims WHERE organization_id = $1`, o.orgID)
	h.exec(`DELETE FROM organizations WHERE id = $1`, o.orgID)
	if n := h.count(`SELECT (SELECT count(*) FROM registered_vaults) + (SELECT count(*) FROM registered_vault_teams)`); n != 0 {
		t.Errorf("%d Registered vaults and shares left", n)
	}
}
