package httpapi_test

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/vaultcreds"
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

// fabrikamOrders creates a binding of an app registration in the Fabrikam
// Entra tenant, adopted so that it isn't due, and puts it on a Registered
// vault reached with Contoso's Entra connection.
func (o *bindingsOrg) fabrikamOrders() (api.AppRegistration, api.RotationBinding, uuid.UUID) {
	o.h.t.Helper()
	wantStatus(o.h.t, o.h.claim(o.avery, o.fabrOrders.Id, o.payments.Id), http.StatusOK)
	orders := o.detail(o.fabrOrders.Id).AppRegistration
	res := o.createBinding(o.avery, orders, *orders.ClientSecrets[0].DisplayName, api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(o.h.t, res, http.StatusCreated)
	b := decode[api.RotationBinding](o.h.t, res)
	vault := o.registerVault("Payments production", testVault, o.contoso)
	o.h.exec(`UPDATE rotation_bindings SET registered_vault_id = $2 WHERE id = $1`, b.Id, vault)
	return orders, b, vault
}

// rotateNow asks for a rotation of the binding and runs it.
func (o *bindingsOrg) rotateNow(id uuid.UUID) error {
	o.h.t.Helper()
	o.h.exec(`UPDATE rotation_bindings SET rotation_requested_at = now() WHERE id = $1`, id)
	_, err := o.h.rotator.Rotate(o.h.t.Context(), id)
	return err
}

// TestRegisteredVaultFailsAfterCreatingTheClientSecret covers a Registered
// vault that fails once Graph has created the new client secret: it's
// removed from the app registration's Entra tenant again, and the binding,
// and the worker's log, say what to do about the Registered vault.
func TestRegisteredVaultFailsAfterCreatingTheClientSecret(t *testing.T) {
	for what, fail := range map[string]func(h *harness, vault string){
		"it may not write": func(h *harness, vault string) { h.keyVault.FailWrites(vault, azure.KeyVaultForbidden) },
		"its role went":    func(h *harness, vault string) { h.keyVault.FailVault(vault, azure.KeyVaultForbidden) },
	} {
		t.Run(what, func(t *testing.T) {
			o := newBindingsOrg(t)
			h := o.h
			orders, b, _ := o.fabrikamOrders()
			h.hooks.afterAddPassword = func(string) { fail(h, vaultURI(t, testVault).Name) }
			added, removed := h.graph.PasswordsAdded(o.fabr), h.graph.PasswordsRemoved(o.fabr)
			err := o.rotateNow(b.Id)
			if err == nil {
				t.Fatal("the rotation succeeded")
			}
			if a, r := h.graph.PasswordsAdded(o.fabr)-added, h.graph.PasswordsRemoved(o.fabr)-removed; a != 1 || r != 1 {
				t.Errorf("%d client secrets created and %d removed, want 1 and 1", a, r)
			}
			msg := o.lastError(orders.Id)
			if !strings.Contains(msg, `the Registered vault "Payments production"`) || !strings.Contains(msg, "Ask an Organization admin") {
				t.Errorf("last error = %q", msg)
			}
			// What's logged has the same advice, and no other.
			if !strings.Contains(err.Error(), msg) || strings.Contains(err.Error(), "Grant Lookout's Entra connection") {
				t.Errorf("error = %q", err)
			}
		})
	}
}

// TestRegisteredVaultChangedDuringRotation covers a binding put on a
// Registered vault, at the same vault URI, while it rotates: the write
// proves nothing about the new connection.
func TestRegisteredVaultChangedDuringRotation(t *testing.T) {
	o := newBindingsOrg(t)
	h := o.h
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	vault := o.registerVault("Payments production", testVault, o.fabr)
	h.hooks.beforeSetSecret = func() {
		h.exec(`UPDATE rotation_bindings SET registered_vault_id = $2, vault_verified_at = NULL WHERE id = $1`, b.Id, vault)
	}
	if err := o.rotateNow(b.Id); err != nil {
		t.Fatal(err)
	}
	if n := h.count(`SELECT count(*) FROM rotation_bindings WHERE id = $1 AND vault_verified_at IS NULL AND last_rotated_at IS NOT NULL`, b.Id); n != 1 {
		t.Error("a write with another connection verified the vault")
	}
	h.hooks.beforeSetSecret = nil
	if err := o.rotateNow(b.Id); err != nil {
		t.Fatal(err)
	}
	if n := h.count(`SELECT count(*) FROM rotation_bindings WHERE id = $1 AND vault_verified_at IS NOT NULL`, b.Id); n != 1 {
		t.Error("a write with its own connection didn't verify the vault")
	}
}

// TestRegisteredVaultChangedDuringPrecheck covers a binding that ends up on
// another Registered vault than the pre-check used: the edit is refused, so
// no binding is saved with a connection nothing checked.
func TestRegisteredVaultChangedDuringPrecheck(t *testing.T) {
	o := newBindingsOrg(t)
	h := o.h
	orders, b, vault := o.fabrikamOrders()
	h.exec(`UPDATE rotation_bindings SET registered_vault_id = NULL WHERE id = $1`, b.Id)
	h.hooks.afterCheck = func() { h.exec(`UPDATE rotation_bindings SET registered_vault_id = $2 WHERE id = $1`, b.Id, vault) }
	res := h.call(o.avery, http.MethodPut, bindingPath(orders.Id, b.Id), api.UpdateRotationBindingRequest{VaultUri: testVault, KeyVaultSecretName: "orders-renamed"})
	wantStatus(t, res, http.StatusConflict)
	if n := h.count(`SELECT count(*) FROM rotation_bindings WHERE key_vault_secret_name = 'orders-renamed'`); n != 0 {
		t.Error("the edit was saved")
	}
}

// TestRegisteredVaultUnreadableConnection covers a Registered vault whose
// connection's client secret doesn't open: the rotation fails before it
// asks Graph for anything, saying which vault, and Lookout carries on.
func TestRegisteredVaultUnreadableConnection(t *testing.T) {
	o := newBindingsOrg(t)
	h := o.h
	orders, b, _ := o.fabrikamOrders()
	h.exec(`UPDATE entra_tenants SET client_secret_ciphertext = '\x00' WHERE tenant_id = $1`, o.contoso)
	// An earlier rotation was interrupted once Graph had created its client
	// secret, whose value may be in use.
	crashed := h.graph.AddClientSecret(o.fabr, orders.ObjectId, azure.FakeCredential{DisplayName: "Lookout: crashed", Lifetime: 180 * 24 * time.Hour})
	h.exec(`UPDATE rotation_bindings SET rotation_lease = gen_random_uuid(), rotation_started_at = now() - interval '1 hour',
		rotation_attempt_name = 'Lookout: crashed', rotation_attempt_end = $2 WHERE id = $1`, b.Id, *crashed.End)
	h.recordAttempt(orders.Id, "Lookout: crashed", *crashed.End, time.Now().Add(-time.Hour))
	h.graph.SetClientSecretStart(o.fabr, orders.ObjectId, crashed.KeyID, time.Now().Add(-time.Hour))
	before := h.graph.PasswordsAdded(o.fabr)
	if err := o.rotateNow(b.Id); err == nil {
		t.Fatal("the rotation succeeded")
	}
	if n := h.count(`SELECT count(*) FROM rotation_pending_client_secrets WHERE binding_id = $1 AND key_id = $2`, b.Id, crashed.KeyID); n != 1 {
		t.Error("the interrupted rotation's client secret isn't tracked")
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
	theirTenant, theirTeam := uuid.New(), uuid.New()
	h.exec(`INSERT INTO entra_tenants SELECT (jsonb_populate_record(t, jsonb_build_object('tenant_id', $1::uuid, 'organization_id', $2::uuid, 'client_id', gen_random_uuid()))).*
		FROM entra_tenants t WHERE tenant_id = $3`, theirTenant, elsewhere, o.contoso)
	h.exec(`INSERT INTO organization_members (organization_id, account_id, role) VALUES ($1, $2, 'admin')`, elsewhere, o.avery.accountID)
	h.exec(`WITH team AS (INSERT INTO teams (id, organization_id, name, created_by) VALUES ($1, $2, 'Theirs', $3) RETURNING id, organization_id)
		INSERT INTO team_members (team_id, organization_id, account_id, role) SELECT id, organization_id, $3, 'owner' FROM team`,
		theirTeam, elsewhere, o.avery.accountID)
	var theirs uuid.UUID
	if err := h.pool.QueryRow(t.Context(), `INSERT INTO registered_vaults (organization_id, name, vault_uri, entra_tenant_id)
		VALUES ($1, 'Theirs', $2, $3) RETURNING id`, elsewhere, testVault, theirTenant).Scan(&theirs); err != nil {
		t.Fatal(err)
	}
	const (
		bind     = `UPDATE rotation_bindings SET registered_vault_id = $2 WHERE id = $1`
		register = `INSERT INTO registered_vaults (organization_id, name, vault_uri, entra_tenant_id) VALUES ($1, $2, $3, $4)`
		share    = `INSERT INTO registered_vault_teams (registered_vault_id, team_id, organization_id) VALUES ($1, $2, $3)`

		bindingKey, tenantKey = "rotation_bindings_registered_vault_fkey", "registered_vaults_entra_tenant_fkey"
	)
	for _, q := range []struct {
		what, constraint, sql string
		args                  []any
	}{
		{"a binding whose vault URI isn't its Registered vault's", bindingKey, bind, []any{b.Id, shared}},
		{"a binding on another Organization's vault", bindingKey, bind, []any{b.Id, theirs}},
		{"a vault URI changing under a binding", bindingKey, `UPDATE registered_vaults SET vault_uri = 'https://contoso-x.vault.azure.net/' WHERE id = $1`, []any{payments}},
		{"removing a vault in use", bindingKey, `DELETE FROM registered_vaults WHERE id = $1`, []any{payments}},
		{"removing an Entra tenant whose connection is in use", tenantKey, `DELETE FROM entra_tenants WHERE tenant_id = $1`, []any{theirTenant}},
		{"another Organization's Entra connection", tenantKey, register, []any{elsewhere, "Mine", other, o.contoso}},
		{"registering a vault URI twice", "registered_vaults_vault_uri_key", register, []any{o.orgID, "Again", testVault, o.contoso}},
		{"a name that differs only in case", "registered_vaults_name_key", register, []any{o.orgID, "SHARED", "https://contoso-x.vault.azure.net/", o.contoso}},
		{"a share with another Organization's Team", "registered_vault_teams_team_fkey", share, []any{shared, theirTeam, o.orgID}},
		{"a share of another Organization's vault", "registered_vault_teams_vault_fkey", share, []any{theirs, o.payments.Id, o.orgID}},
	} {
		_, err := h.pool.Exec(t.Context(), q.sql, q.args...)
		if pgErr, ok := errors.AsType[*pgconn.PgError](err); !ok || pgErr.ConstraintName != q.constraint {
			t.Errorf("%s: %v, want %s to refuse it", q.what, err, q.constraint)
		}
	}

	// Nor does the resolver cross Organizations.
	if _, err := vaultcreds.For(t.Context(), dbqOf(h), h.keys, vaultcreds.Target{OrganizationID: elsewhere, RegisteredVaultID: &payments}); !errors.Is(err, vaultcreds.ErrNotFound) {
		t.Errorf("another Organization's Registered vault resolved: %v", err)
	}
	if got, err := vaultcreds.For(t.Context(), dbqOf(h), h.keys, vaultcreds.Target{OrganizationID: o.orgID, RegisteredVaultID: &payments}); err != nil ||
		got.Credentials.TenantID != o.contoso || got.Credentials.ClientID != contosoSeed.ClientID || got.RegisteredVault != "Payments production" {
		t.Errorf("resolved %s %s %q, %v", got.Credentials.TenantID, got.Credentials.ClientID, got.RegisteredVault, err)
	}

	// With its bindings on Registered vaults, and its claims, gone, deleting the
	// Organization takes everything else with it.
	h.exec(`INSERT INTO registered_vault_teams (registered_vault_id, team_id, organization_id) VALUES ($1, $2, $3)`, shared, o.payments.Id, o.orgID)
	h.exec(`DELETE FROM rotation_bindings WHERE organization_id = $1`, o.orgID)
	h.exec(`DELETE FROM claims WHERE organization_id = $1`, o.orgID)
	h.exec(`DELETE FROM organizations WHERE id = $1`, o.orgID)
	if n := h.count(`SELECT (SELECT count(*) FROM registered_vaults WHERE organization_id = $1) + (SELECT count(*) FROM registered_vault_teams)`, o.orgID); n != 0 {
		t.Errorf("%d Registered vaults and shares left", n)
	}
}
