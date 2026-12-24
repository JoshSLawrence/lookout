package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/keyvaults"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Unregistered vaults: the Organization's setting, the connection it records
// on each Rotation binding, and the list of those in use (ADR-0013).
// TestRoleMatrix, TestOrganizationIsolation and TestEveryChangeIsAudited
// cover who may reach each endpoint, and with which Organization's objects.

const (
	settingsPath = "/api/v1/orgs/contoso/key-vault-settings"
	thirdVault   = "https://contoso-third.vault.azure.net/"
)

// notAllowedBody is the whole answer to naming a vault by URI, where only
// Registered vaults are allowed, that isn't one shared with Payments.
const notAllowedBody = `{"code":"unregistered_vaults_not_allowed","message":"Contoso only allows Rotation bindings to be created on, or moved to, ` +
	`Registered vaults shared with the Team. Choose one shared with Payments, or ask an Organization admin to register this vault or share it."}`

func wantNotAllowed(t *testing.T, res *response) {
	t.Helper()
	wantError(t, res, http.StatusForbidden, "unregistered_vaults_not_allowed")
	if got := strings.TrimSpace(string(res.Body)); got != notAllowedBody {
		t.Errorf("answered %s, want %s", got, notAllowedBody)
	}
}

// set changes the Organization's setting for unregistered vaults.
func (o *bindingsOrg) set(setting api.UnregisteredVaults, connection *uuid.UUID) api.KeyVaultSettings {
	o.h.t.Helper()
	return o.h.setKeyVaultSettings(o.avery, "contoso", setting, connection)
}

// recorded is the Entra tenant recorded on the binding, or nil.
func (o *bindingsOrg) recorded(id uuid.UUID) *uuid.UUID {
	o.h.t.Helper()
	var tenant *uuid.UUID
	if err := o.h.pool.QueryRow(o.h.t.Context(), `SELECT vault_entra_tenant_id FROM rotation_bindings WHERE id = $1`, id).Scan(&tenant); err != nil {
		o.h.t.Fatal(err)
	}
	return tenant
}

func (o *bindingsOrg) wantRecorded(what string, id uuid.UUID, want *uuid.UUID) {
	o.h.t.Helper()
	got := o.recorded(id)
	if (got == nil) != (want == nil) || (got != nil && *got != *want) {
		o.h.t.Errorf("%s: it records %v, want %v", what, got, want)
	}
}

// orders claims Fabrikam Orders for Payments, and returns it.
func (o *bindingsOrg) orders() api.AppRegistration {
	o.h.t.Helper()
	wantStatus(o.h.t, o.h.claim(o.avery, o.fabrOrders.Id, o.payments.Id), http.StatusOK)
	return o.detail(o.fabrOrders.Id).AppRegistration
}

// onOrders creates a binding of Fabrikam Orders, adopted so that it isn't
// due.
func (o *bindingsOrg) onOrders(orders api.AppRegistration, req api.CreateRotationBindingRequest) *response {
	o.h.t.Helper()
	req.AdoptCurrentValue = new(true)
	return o.createBinding(o.blake, orders, *orders.ClientSecrets[0].DisplayName, req)
}

// sameKeyVaultSettings reports whether got and want are the same in every
// field, a want with no Teams' default vault URIs meaning an empty list, as
// the API sends it.
func sameKeyVaultSettings(got, want api.KeyVaultSettings) bool {
	if want.TeamDefaultVaultUris == nil {
		want.TeamDefaultVaultUris = []api.TeamDefaultVaultUri{}
	}
	return reflect.DeepEqual(got, want)
}

// TestNewOrganizationStartsWithRegisteredVaultsOnly covers the setting a new
// Organization starts with, and what it does, whoever asks.
func TestNewOrganizationStartsWithRegisteredVaultsOnly(t *testing.T) {
	parallel(t)
	o := &bindingsOrg{claimsOrg: newClaimsOrg(t)}
	h := o.h
	wantStatus(t, h.claim(o.blake, o.hr.Id, o.payments.Id), http.StatusOK)
	if got := h.keyVaultSettings(o.avery, "contoso"); !sameKeyVaultSettings(got, api.KeyVaultSettings{UnregisteredVaults: api.UnregisteredVaultsRegisteredOnly, Version: 1}) {
		t.Errorf("a new Organization starts with %+v", got)
	}
	if list := decode[api.TeamKeyVaultList](t, h.get(o.blake.Client, teamPath("contoso", o.payments.Id)+"/key-vaults")); list.UnregisteredVaultsAllowed {
		t.Error("its Teams are told they may use unregistered vaults")
	}
	checks := h.keyVault.Checks()
	for _, br := range []*browser{o.blake, o.avery} {
		wantNotAllowed(t, o.onHR(br, api.CreateRotationBindingRequest{}))
	}
	if h.keyVault.Checks() != checks || h.count(`SELECT count(*) FROM rotation_bindings`) != 0 {
		t.Error("a refusal called a vault, or saved a binding")
	}
}

// TestMigrationLeavesExistingOrganizationsAsTheyWere covers rows from before
// migration 00044: every Organization still allows unregistered vaults, with
// each app registration's own Entra tenant's connection, and its bindings
// still rotate with it.
func TestMigrationLeavesExistingOrganizationsAsTheyWere(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	orders := o.orders()
	h.keyVault.SetVaultTenant(vaultURI(t, testVault).Name, o.contoso)
	h.keyVault.SetVaultTenant(vaultURI(t, otherVault).Name, o.fabr)
	res := o.onHR(o.blake, api.CreateRotationBindingRequest{})
	wantStatus(t, res, http.StatusCreated)
	hr := decode[api.RotationBinding](t, res)
	res = o.onOrders(orders, api.CreateRotationBindingRequest{VaultUri: new(otherVault)})
	wantStatus(t, res, http.StatusCreated)
	fabr := decode[api.RotationBinding](t, res)
	// Even one that had chosen otherwise: before 00044, nobody had.
	o.set(api.UnregisteredVaultsRegisteredOnly, &o.fabr)

	h.migrateTo(43)
	h.migrateToLatest()
	if got := h.keyVaultSettings(o.avery, "contoso"); !sameKeyVaultSettings(got, api.KeyVaultSettings{UnregisteredVaults: api.UnregisteredVaultsAllowed, Version: 1, UnregisteredBindingCount: 2}) {
		t.Errorf("an Organization from before has %+v", got)
	}
	for what, b := range map[string]api.RotationBinding{"hr": hr, "orders": fabr} {
		o.wantRecorded(what, b.Id, nil)
		if err := o.rotateNow(b.Id); err != nil {
			t.Errorf("%s: %v", what, err)
		}
	}
	// Only the API's code says otherwise for a new one.
	h.exec(`INSERT INTO organizations (name, slug, created_by) VALUES ('Fabrikam', 'fabrikam-default', $1)`, o.avery.accountID)
	if n := h.count(`SELECT count(*) FROM organizations WHERE slug = 'fabrikam-default' AND unregistered_vaults = 'allowed'
		AND unregistered_vault_entra_tenant_id IS NULL AND unregistered_vaults_version = 1`); n != 1 {
		t.Error("the columns' defaults aren't what an Organization from before keeps")
	}
}

// TestKeyVaultSettings covers reading and changing the setting.
func TestKeyVaultSettings(t *testing.T) {
	parallel(t)
	o := &bindingsOrg{claimsOrg: newClaimsOrg(t)}
	h := o.h
	patch := func(req any) *response {
		t.Helper()
		return h.call(o.avery, http.MethodPatch, settingsPath, req)
	}
	ref := func(id uuid.UUID) *api.VaultConnectionRef {
		return &api.VaultConnectionRef{Kind: api.VaultConnectionKindEntra, Id: id}
	}
	contoso := &api.VaultConnection{Kind: api.VaultConnectionKindEntra, Id: o.contoso, EntraTenantId: o.contoso, DisplayName: o.tenantName(o.contoso)}
	same := sameKeyVaultSettings
	before := h.lastAuditID()
	res := patch(api.UpdateKeyVaultSettingsRequest{UnregisteredVaults: api.UnregisteredVaultsAllowed, UnregisteredVaultConnection: ref(o.contoso), Version: 1})
	wantStatus(t, res, http.StatusOK)
	want := api.KeyVaultSettings{UnregisteredVaults: api.UnregisteredVaultsAllowed, UnregisteredVaultConnection: contoso, Version: 2}
	if got := decode[api.KeyVaultSettings](t, res); !same(got, want) {
		t.Errorf("answered %+v", got)
	}
	if got := h.keyVaultSettings(o.avery, "contoso"); !same(got, want) {
		t.Errorf("read back %+v", got)
	}
	entries := h.auditEntriesAfter(before)
	if len(entries) != 1 || entries[0].action != string(audit.KeyVaultSettingsUpdated) {
		t.Fatalf("audited %+v", entries)
	}
	for _, says := range []string{
		`"from": {"connection": null, "entraTenantId": null, "unregisteredVaults": "registered_only"}`,
		`"to": {"connection": "` + contoso.DisplayName + `", "entraTenantId": "` + o.contoso.String() + `", "unregisteredVaults": "allowed"}`,
	} {
		if !strings.Contains(string(entries[0].details), says) {
			t.Errorf("the entry doesn't say %s: %s", says, entries[0].details)
		}
	}

	// Saving the same again changes and records nothing.
	before = h.lastAuditID()
	wantStatus(t, patch(api.UpdateKeyVaultSettingsRequest{UnregisteredVaults: api.UnregisteredVaultsAllowed, UnregisteredVaultConnection: ref(o.contoso), Version: 2}), http.StatusOK)
	if got := h.keyVaultSettings(o.avery, "contoso"); !same(got, want) || h.lastAuditID() != before {
		t.Errorf("saving the same again: %+v, audited: %v", got, h.lastAuditID() != before)
	}

	// A change from a stale copy, or from none, is refused.
	for _, version := range []int{0, 1, 3} {
		res := patch(api.UpdateKeyVaultSettingsRequest{UnregisteredVaults: api.UnregisteredVaultsRegisteredOnly, Version: version})
		wantError(t, res, http.StatusConflict, "settings_changed")
		if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "Another Organization admin changed this setting") {
			t.Errorf("message = %q", msg)
		}
	}
	// So is an Entra tenant the Organization doesn't have: its connection
	// isn't the Organization's to use.
	theirs := uuid.New()
	var org uuid.UUID
	if err := h.pool.QueryRow(t.Context(), `INSERT INTO organizations (name, slug, created_by) VALUES ('Fabrikam', 'fabrikam-vaults', $1) RETURNING id`,
		o.avery.accountID).Scan(&org); err != nil {
		t.Fatal(err)
	}
	h.exec(`INSERT INTO entra_tenants SELECT (jsonb_populate_record(t, jsonb_build_object('tenant_id', $1::uuid, 'organization_id', $2::uuid, 'client_id', gen_random_uuid()))).*
		FROM entra_tenants t WHERE tenant_id = $3`, theirs, org, o.contoso)
	for _, id := range []uuid.UUID{uuid.New(), theirs, uuid.Nil} {
		wantError(t, patch(api.UpdateKeyVaultSettingsRequest{
			UnregisteredVaults: api.UnregisteredVaultsAllowed, UnregisteredVaultConnection: ref(id), Version: 2,
		}), http.StatusNotFound, "connection_not_found")
	}
	if got := h.keyVaultSettings(o.avery, "contoso"); !same(got, want) || h.lastAuditID() != before {
		t.Errorf("a refusal changed it to %+v, or was audited", got)
	}

	// Registered vaults only keeps the connection, with no effect, and its
	// own Entra tenant's is null.
	o.set(api.UnregisteredVaultsRegisteredOnly, &o.contoso)
	if got := h.keyVaultSettings(o.avery, "contoso"); !same(got, api.KeyVaultSettings{
		UnregisteredVaults: api.UnregisteredVaultsRegisteredOnly, UnregisteredVaultConnection: contoso, Version: 3,
	}) {
		t.Errorf("turned off, it's %+v", got)
	}
	o.set(api.UnregisteredVaultsAllowed, nil)
	if got := h.keyVaultSettings(o.avery, "contoso"); !same(got, api.KeyVaultSettings{UnregisteredVaults: api.UnregisteredVaultsAllowed, Version: 4}) {
		t.Errorf("with no connection, it's %+v", got)
	}
}

// TestKeyVaultSettingsBody covers bodies the spec forbids: none is taken for
// a setting nobody sent.
func TestKeyVaultSettingsBody(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{invalidRequests: true})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	for what, body := range map[string]map[string]any{
		"no connection":           {"unregisteredVaults": "allowed", "version": 1},
		"no setting":              {"unregisteredVaultConnection": nil, "version": 1},
		"another setting":         {"unregisteredVaults": "maybe", "unregisteredVaultConnection": nil, "version": 1},
		"another kind":            {"unregisteredVaults": "allowed", "version": 1, "unregisteredVaultConnection": map[string]any{"kind": "mail", "id": uuid.New()}},
		"no kind":                 {"unregisteredVaults": "allowed", "version": 1, "unregisteredVaultConnection": map[string]any{"id": uuid.New()}},
		"no ID":                   {"unregisteredVaults": "allowed", "version": 1, "unregisteredVaultConnection": map[string]any{"kind": "key_vault"}},
		"a field of one kind":     {"unregisteredVaults": "allowed", "version": 1, "unregisteredVaultConnection": map[string]any{"kind": "entra", "id": uuid.New(), "entraTenantId": uuid.New()}},
		"a connection not a UUID": {"unregisteredVaults": "allowed", "version": 1, "unregisteredVaultConnection": map[string]any{"kind": "entra", "id": "contoso"}},
	} {
		res := h.call(avery, http.MethodPatch, settingsPath, body)
		if res.StatusCode != http.StatusBadRequest || decode[api.Error](t, res).Code != "bad_request" {
			t.Errorf("%s: status %d\n%s", what, res.StatusCode, res.Body)
		}
	}
	// An explicit null is the app registration's own Entra tenant's.
	wantStatus(t, h.call(avery, http.MethodPatch, settingsPath, map[string]any{"unregisteredVaults": "allowed", "unregisteredVaultConnection": nil, "version": 1}), http.StatusOK)
	if n := h.count(`SELECT count(*) FROM organizations WHERE unregistered_vaults = 'allowed' AND unregistered_vaults_version = 2`); n != 1 {
		t.Error("the one allowed body didn't save, or another did")
	}
}

// TestKeyVaultSettingsRecheckAdmin covers an Organization admin demoted while
// their change waits for the Organization's lock, and package keyvaults
// deciding on its own who may use it.
func TestKeyVaultSettingsRecheckAdmin(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	m := tenancy.Membership{OrgID: o.orgID, AccountID: o.avery.accountID, Role: tenancy.RoleAdmin}
	process := dbtest.OtherProcess(t, h.pool)
	tx, err := process.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()
	if _, err := tx.Exec(t.Context(), `SELECT id FROM organizations WHERE id = $1 FOR UPDATE`, o.orgID); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := h.keyVaults.UpdateSettings(t.Context(), m, keyvaults.SettingsUpdate{Version: 2})
		done <- err
	}()
	o.waitForLock(process)
	if _, err := tx.Exec(t.Context(), `UPDATE organization_members SET role = 'member' WHERE account_id = $1`, o.avery.accountID); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, tenancy.ErrForbidden) {
		t.Errorf("a demoted admin's change: %v", err)
	}
	if n := h.count(`SELECT count(*) FROM organizations WHERE id = $1 AND unregistered_vaults = 'allowed'`, o.orgID); n != 1 {
		t.Error("it was saved")
	}

	member := tenancy.Membership{OrgID: o.orgID, AccountID: o.blake.accountID, Role: tenancy.RoleMember}
	_, read := h.keyVaults.Settings(t.Context(), member)
	_, changed := h.keyVaults.UpdateSettings(t.Context(), member, keyvaults.SettingsUpdate{Version: 2})
	_, listed := h.keyVaults.Unregistered(t.Context(), member, keyvaults.Page{Limit: keyvaults.DefaultLimit})
	for what, err := range map[string]error{"read": read, "changed": changed, "listed": listed} {
		if !errors.Is(err, tenancy.ErrForbidden) {
			t.Errorf("a Team owner %s them: %v", what, err)
		}
	}
}

// TestUnregisteredVaultsSetting covers both settings against every way to
// name a vault, for a binding that's created, moved by its vault or by its
// Key Vault secret name, or edited without moving. A refusal calls no vault,
// saves nothing and says nothing else, whoever asks.
func TestUnregisteredVaultsSetting(t *testing.T) {
	t.Parallel()
	const name = "contoso-hr-portal-client-secret"
	// The vault the request names: shared with the Team, registered but not
	// shared with it, or not registered; by its URI, or by its ID.
	type outcome int
	const (
		saved outcome = iota
		notAllowed
		notAvailable
	)
	vaults := []struct {
		what           string
		uri            string
		id             bool
		allowed, only  outcome
		registeredName string
	}{
		{"shared, its URI typed", testVault, false, saved, saved, "Payments production"},
		{"shared, by its ID", testVault, true, saved, saved, "Payments production"},
		{"not shared, its URI typed", otherVault, false, notAvailable, notAllowed, ""},
		{"not shared, by its ID", otherVault, true, notAvailable, notAvailable, ""},
		{"not registered", thirdVault, false, saved, notAllowed, ""},
	}
	for _, allowed := range []bool{true, false} {
		setting := api.UnregisteredVaultsRegisteredOnly
		if allowed {
			setting = api.UnregisteredVaultsAllowed
		}
		t.Run(string(setting), func(t *testing.T) {
			parallel(t)
			o := newBindingsOrg(t)
			h := o.h
			shared := o.paymentsVault(selectedTeams(o.payments.Id))
			unshared := o.otherRegisteredVault(selectedTeams(o.ops.Id))
			// Where each move starts: an unregistered vault, which exists
			// whatever the setting is now.
			const start = "https://contoso-start.vault.azure.net/"
			begin := func() api.RotationBinding {
				t.Helper()
				h.exec(`DELETE FROM rotation_bindings`)
				o.set(api.UnregisteredVaultsAllowed, nil)
				res := o.onHR(o.blake, api.CreateRotationBindingRequest{VaultUri: new(start), KeyVaultSecretName: name})
				wantStatus(t, res, http.StatusCreated)
				b := decode[api.RotationBinding](t, res)
				if err := o.rotateNow(b.Id); err != nil {
					t.Fatal(err)
				}
				o.set(setting, nil)
				return o.hrBinding()
			}
			for _, v := range vaults {
				want := v.only
				if allowed {
					want = v.allowed
				}
				var uri *string
				var id *uuid.UUID
				switch {
				case !v.id:
					uri = &v.uri
				case v.uri == testVault:
					id = &shared.Id
				default:
					id = &unshared.Id
				}
				for as, br := range map[string]*browser{"Team owner": o.blake, "Organization admin": o.avery} {
					for _, move := range []bool{false, true} {
						what := fmt.Sprintf("%s, %s, move %v", v.what, as, move)
						var before api.RotationBinding
						if move {
							before = begin()
						} else {
							o.set(setting, nil)
							h.exec(`DELETE FROM rotation_bindings`)
						}
						checks, audited := h.keyVault.Checks(), h.lastAuditID()
						var res *response
						if move {
							res = o.putHR(br, before, api.UpdateRotationBindingRequest{VaultUri: uri, RegisteredVaultId: id})
						} else {
							res = o.onHR(br, api.CreateRotationBindingRequest{VaultUri: uri, RegisteredVaultId: id})
						}
						switch want {
						case saved:
							if res.StatusCode != http.StatusCreated && res.StatusCode != http.StatusOK {
								t.Fatalf("%s: status %d\n%s", what, res.StatusCode, res.Body)
							}
							got := o.hrBinding()
							on := ""
							if got.RegisteredVault != nil {
								on = got.RegisteredVault.Name
							}
							if got.VaultUri != v.uri || on != v.registeredName || (move && !got.RotationQueued) {
								t.Errorf("%s: it's at %s on %q, queued %v", what, got.VaultUri, on, got.RotationQueued)
							}
							o.wantRecorded(what, got.Id, nil)
							continue
						case notAllowed:
							wantNotAllowed(t, res)
						case notAvailable:
							wantNotAvailable(t, res)
						}
						if t.Failed() {
							t.Fatal(what)
						}
						if h.keyVault.Checks() != checks || h.lastAuditID() != audited {
							t.Errorf("%s: a refusal called a vault, or was audited", what)
						}
						if n := h.count(`SELECT count(*) FROM rotation_bindings WHERE vault_uri <> $1`, start); n != 0 {
							t.Errorf("%s: a refusal was saved", what)
						}
					}
				}
			}

			// A new Key Vault secret name is a move too, to the vault it's at.
			b := begin()
			rename := api.UpdateRotationBindingRequest{VaultUri: new(start), KeyVaultSecretName: "renamed"}
			res := o.putHR(o.blake, b, rename)
			if allowed {
				wantStatus(t, res, http.StatusOK)
			} else {
				wantNotAllowed(t, res)
				// Unless that has since been registered, and shared: it moves
				// there.
				reg := h.call(o.avery, http.MethodPost, keyVaultsPath, api.RegisterKeyVaultRequest{
					Name: "Start", VaultUri: start, Connection: *entraRef(o.contoso), Sharing: selectedTeams(),
				})
				wantStatus(t, reg, http.StatusCreated)
				wantNotAllowed(t, o.putHR(o.blake, b, rename))
				o.share(decode[api.RegisteredVault](t, reg).Id, selectedTeams(o.payments.Id))
				wantStatus(t, o.putHR(o.blake, b, rename), http.StatusOK)
				if got := o.hrBinding(); got.RegisteredVault == nil || got.RegisteredVault.Name != "Start" || got.KeyVaultSecretName != "renamed" {
					t.Errorf("renamed at a URI now registered, it's %+v", got)
				}
				h.exec(`DELETE FROM rotation_bindings`)
				o.removeVault(decode[api.RegisteredVault](t, reg))
			}

			// An edit that moves nothing works whatever the setting is, and
			// calls no vault, as does a forced rotation.
			b = begin()
			checks := h.keyVault.Checks()
			for _, edit := range []api.UpdateRotationBindingRequest{
				{VaultUri: new(start), Schedule: days{Rotation: new(21)}.in(builtinSchedule())},
				{VaultUri: new("https://CONTOSO-start.vault.azure.net"), KeyVaultSecretName: strings.ToUpper(name)},
			} {
				wantStatus(t, o.putHR(o.blake, b, edit), http.StatusOK)
			}
			got := o.hrBinding()
			if got.VaultUri != start || got.RegisteredVault != nil || got.RotationQueued || got.KeyVaultSecretName != strings.ToUpper(name) || h.keyVault.Checks() != checks {
				t.Errorf("an edit that moved nothing left %+v", got)
			}
			wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/rotate", nil), http.StatusAccepted)
			o.mustRotate()
		})
	}
}

// TestRegisteredOnlySaysNothingOfRegistration covers what a Team can learn by
// typing a vault's URI where only Registered vaults are allowed: the same
// answer, to the byte, whether or not it's registered, however it's typed.
func TestRegisteredOnlySaysNothingOfRegistration(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	o.paymentsVault(selectedTeams(o.ops.Id))
	o.set(api.UnregisteredVaultsRegisteredOnly, &o.fabr)
	answers := map[string][]string{}
	for _, uri := range []string{testVault, "HTTPS://CONTOSO-Payments.vault.azure.net", otherVault, thirdVault} {
		res := o.onHR(o.blake, api.CreateRotationBindingRequest{VaultUri: &uri})
		headers := maps.Clone(res.Header)
		headers.Del("Date")
		key := fmt.Sprint(res.StatusCode, string(res.Body), headers)
		answers[key] = append(answers[key], uri)
	}
	if len(answers) != 1 {
		t.Errorf("a registered vault's URI is told from others: %v", answers)
	}
	for key := range answers {
		for _, leak := range []string{o.tenantName(o.contoso) + "'s", o.tenantName(o.fabr), "Payments production", o.fabr.String()} {
			if strings.Contains(key, leak) {
				t.Errorf("it says %q: %s", leak, key)
			}
		}
	}
	// Nor does the queries' order tell: an extra address that's refused is
	// refused first, for both.
	for _, uri := range []string{testVault, otherVault} {
		res := o.onHR(o.blake, api.CreateRotationBindingRequest{VaultUri: &uri, ExtraRecipients: &api.ExtraRecipients{"x@elsewhere.example"}})
		if got := decode[api.Error](t, res).Code; got != "domain_not_allowed" {
			t.Errorf("%s with a refused extra address: %s", uri, got)
		}
	}
	if n := h.count(`SELECT count(*) FROM rotation_bindings`); n != 0 {
		t.Error("a binding was saved")
	}
}

// TestRecordedConnection covers the connection chosen for unregistered
// vaults, end to end: a binding of an app registration in Fabrikam writes to
// a vault in Contoso's Entra tenant, with Contoso's connection, and keeps it
// whatever the setting becomes.
func TestRecordedConnection(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	orders := o.orders()
	vault := vaultURI(t, testVault)
	h.keyVault.SetVaultTenant(vault.Name, o.contoso)

	// With its own Entra tenant's connection, the vault refuses it.
	wantError(t, o.onOrders(orders, api.CreateRotationBindingRequest{}), http.StatusBadGateway, "key_vault_wrong_tenant")

	o.set(api.UnregisteredVaultsAllowed, &o.contoso)
	res := o.createBinding(o.blake, orders, *orders.ClientSecrets[0].DisplayName, api.CreateRotationBindingRequest{KeyVaultSecretName: "orders"})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	o.wantRecorded("created", b.Id, &o.contoso)
	if b.RegisteredVault != nil || b.VaultUri != testVault {
		t.Errorf("created on %+v, %s", b.RegisteredVault, b.VaultUri)
	}
	inFabrikam, inContoso := h.graph.PasswordsAdded(o.fabr), h.graph.PasswordsAdded(o.contoso)
	o.mustRotate()
	versions := 1
	wrote := func(what string) {
		t.Helper()
		if n := len(h.keyVault.Versions(vault, "orders")); n != versions {
			t.Errorf("%s: %d versions written, want %d", what, n, versions)
		}
		if n := h.count(`SELECT count(*) FROM rotation_bindings WHERE id = $1 AND vault_verified_at = last_rotated_at AND last_error IS NULL`, b.Id); n != 1 {
			t.Errorf("%s: the write didn't verify its vault", what)
		}
		if got := o.detail(orders.Id).Bindings[0]; got.Warning != nil {
			t.Errorf("%s: warned %q", what, *got.Warning)
		}
	}
	wrote("created")
	if f, c := h.graph.PasswordsAdded(o.fabr)-inFabrikam, h.graph.PasswordsAdded(o.contoso)-inContoso; f != 1 || c != 0 {
		t.Errorf("client secrets created: %d in the app registration's Entra tenant, %d in the vault's; want 1 and 0", f, c)
	}

	// Changing the setting, or turning it off, changes nothing about it, and
	// neither does an edit that moves nothing.
	put := func(uri, name string) *response {
		t.Helper()
		return h.call(o.blake, http.MethodPut, bindingPath(orders.Id, b.Id), api.UpdateRotationBindingRequest{VaultUri: &uri, KeyVaultSecretName: name, Schedule: b.Schedule})
	}
	for _, to := range []struct {
		setting    api.UnregisteredVaults
		connection *uuid.UUID
	}{
		{api.UnregisteredVaultsAllowed, &o.fabr},
		{api.UnregisteredVaultsAllowed, nil},
		{api.UnregisteredVaultsRegisteredOnly, nil},
		{api.UnregisteredVaultsRegisteredOnly, &o.fabr},
	} {
		what := fmt.Sprintf("%s, %v", to.setting, to.connection)
		o.set(to.setting, to.connection)
		if err := o.rotateNow(b.Id); err != nil {
			t.Errorf("%s: %v", what, err)
		}
		versions++
		wrote(what)
		wantStatus(t, put(testVault, "Orders"), http.StatusOK)
		wantStatus(t, put(testVault, "orders"), http.StatusOK)
		o.wantRecorded(what, b.Id, &o.contoso)
	}

	// Moved, it records what the setting names now, by its Key Vault secret
	// name or its vault.
	o.set(api.UnregisteredVaultsAllowed, nil)
	wantError(t, put(testVault, "orders-2"), http.StatusBadGateway, "key_vault_wrong_tenant")
	o.wantRecorded("a move that failed", b.Id, &o.contoso)
	h.keyVault.SetVaultTenant(vault.Name, o.fabr)
	wantStatus(t, put(testVault, "orders-2"), http.StatusOK)
	o.wantRecorded("renamed", b.Id, nil)
	o.mustRotate()
	if n := len(h.keyVault.Versions(vault, "orders-2")); n != 1 {
		t.Errorf("%d versions written with the new connection, want 1", n)
	}
	o.set(api.UnregisteredVaultsAllowed, &o.contoso)
	h.keyVault.SetVaultTenant(vaultURI(t, thirdVault).Name, o.contoso)
	wantStatus(t, put(thirdVault, "orders-2"), http.StatusOK)
	o.wantRecorded("moved", b.Id, &o.contoso)
	o.mustRotate()
	if n := len(h.keyVault.Versions(vaultURI(t, thirdVault), "orders-2")); n != 1 {
		t.Errorf("%d versions written to the other vault, want 1", n)
	}

	// On a Registered vault, the vault has the connection.
	h.keyVault.SetVaultTenant(vault.Name, o.contoso)
	v := o.paymentsVault(selectedTeams(o.payments.Id))
	wantStatus(t, h.call(o.blake, http.MethodPut, bindingPath(orders.Id, b.Id),
		api.UpdateRotationBindingRequest{RegisteredVaultId: &v.Id, KeyVaultSecretName: "orders-2", Schedule: b.Schedule}), http.StatusOK)
	o.wantRecorded("on a Registered vault", b.Id, nil)
}

// TestOwnTenantIsNeverRecorded covers a setting that names an app
// registration's own Entra tenant: the binding records nothing, which means
// the same, so removing that Entra tenant takes the binding with it.
func TestOwnTenantIsNeverRecorded(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	orders := o.orders()
	o.set(api.UnregisteredVaultsAllowed, &o.fabr)
	res := o.onOrders(orders, api.CreateRotationBindingRequest{KeyVaultSecretName: "orders"})
	wantStatus(t, res, http.StatusCreated)
	fabr := decode[api.RotationBinding](t, res)
	o.wantRecorded("created", fabr.Id, nil)
	// Moved there from a vault another connection reaches, too.
	o.set(api.UnregisteredVaultsAllowed, &o.contoso)
	wantStatus(t, h.call(o.blake, http.MethodPut, bindingPath(orders.Id, fabr.Id),
		api.UpdateRotationBindingRequest{VaultUri: new(otherVault), KeyVaultSecretName: "orders", Schedule: fabr.Schedule}), http.StatusOK)
	o.wantRecorded("moved", fabr.Id, &o.contoso)
	o.set(api.UnregisteredVaultsAllowed, &o.fabr)
	wantStatus(t, h.call(o.blake, http.MethodPut, bindingPath(orders.Id, fabr.Id),
		api.UpdateRotationBindingRequest{VaultUri: new(testVault), KeyVaultSecretName: "orders", Schedule: fabr.Schedule}), http.StatusOK)
	o.wantRecorded("moved back", fabr.Id, nil)

	o.set(api.UnregisteredVaultsAllowed, nil)
	wantStatus(t, o.removeTenant(o.fabr), http.StatusNoContent)
	if n := h.count(`SELECT count(*) FROM rotation_bindings`); n != 0 {
		t.Error("its binding outlived the Entra tenant")
	}
}

func (o *bindingsOrg) removeTenant(id uuid.UUID) *response {
	o.h.t.Helper()
	return o.h.call(o.avery, http.MethodDelete, "/api/v1/orgs/contoso/entra-tenants/"+id.String()+"?confirm="+url.QueryEscape(o.tenantName(id)), nil)
}

// TestEntraTenantUsedByUnregisteredVaults covers removing an Entra tenant
// whose Entra connection the setting names, or bindings of other Entra
// tenants' app registrations record: refused, saying which and what to do.
func TestEntraTenantUsedByUnregisteredVaults(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	refused := func(what string, says ...string) {
		t.Helper()
		before := h.lastAuditID()
		res := o.removeTenant(o.fabr)
		wantError(t, res, http.StatusConflict, "connection_in_use")
		if msg := decode[api.Error](t, res).Message; msg != strings.Join(append(says, "Then remove the Entra tenant."), " ") {
			t.Errorf("%s: %q", what, msg)
		}
		if h.lastAuditID() != before || h.count(`SELECT count(*) FROM entra_tenants WHERE tenant_id = $1`, o.fabr) != 1 {
			t.Errorf("%s: it was removed", what)
		}
	}
	const (
		setting = "The setting for unregistered vaults names this Entra tenant's Entra connection. Choose another connection for it under Administration › Key Vaults."
		vault   = "The Registered vault Payments production uses this Entra tenant's Entra connection. Give it another connection, or remove it, under Administration › Key Vaults."
		one     = "1 Rotation binding on an app registration in another Entra tenant, Contoso HR Portal, reaches an unregistered vault with this Entra tenant's Entra connection. " +
			"Move it to a Registered vault with another connection, or release its app registration, which deletes it."
		three = "3 Rotation bindings on app registrations in other Entra tenants, Contoso Build Pipeline, Contoso Data Export, Contoso HR Portal, " +
			"reach unregistered vaults with this Entra tenant's Entra connection. By Team: Payments 2, Operations 1. " +
			"Move each to a Registered vault with another connection, or release its app registration, which deletes it."
	)
	o.set(api.UnregisteredVaultsAllowed, &o.fabr)
	refused("the setting", setting)
	// It names it as much when it has no effect.
	o.set(api.UnregisteredVaultsRegisteredOnly, &o.fabr)
	refused("the setting, off", setting)

	// One of its own app registrations' bindings doesn't count, whatever else
	// refuses it; another's does.
	o.set(api.UnregisteredVaultsAllowed, &o.fabr)
	wantStatus(t, o.onOrders(o.orders(), api.CreateRotationBindingRequest{KeyVaultSecretName: "orders"}), http.StatusCreated)
	refused("its own binding", setting)
	// Even one that recorded it, which none does.
	h.exec(`UPDATE rotation_bindings SET vault_entra_tenant_id = $1`, o.fabr)
	refused("its own binding, recording it", setting)
	h.exec(`UPDATE rotation_bindings SET vault_entra_tenant_id = NULL`)
	res := o.onHR(o.blake, api.CreateRotationBindingRequest{})
	wantStatus(t, res, http.StatusCreated)
	hr := decode[api.RotationBinding](t, res)
	o.wantRecorded("hr", hr.Id, &o.fabr)
	refused("both", setting, one)
	registered := o.registerVault("Payments production", testVault, o.fabr)
	refused("all three", vault, setting, one)
	h.exec(`DELETE FROM registered_vaults WHERE id = $1`, registered)
	wantStatus(t, o.createBinding(o.blake, o.build, *o.build.ClientSecrets[0].DisplayName,
		api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)}), http.StatusCreated)
	wantStatus(t, h.claim(o.avery, o.export.Id, o.ops.Id), http.StatusOK)
	export := o.detail(o.export.Id).AppRegistration
	wantStatus(t, o.createBinding(o.avery, export, *export.ClientSecrets[0].DisplayName,
		api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)}), http.StatusCreated)
	o.set(api.UnregisteredVaultsAllowed, nil)
	refused("bindings of two Teams", three)

	// Only the first few app registrations and Teams are named, and the rest
	// counted. (These claim no app registration Entra has.)
	h.exec(`WITH apps AS (
			INSERT INTO app_registrations (organization_id, entra_tenant_id, object_id, app_id, display_name, last_synced_at)
			SELECT $1, $2, gen_random_uuid(), gen_random_uuid(), 'Extra ' || chr(64 + n), now() FROM generate_series(1, 6) n
			RETURNING id, display_name
		), owned AS (
			INSERT INTO teams (organization_id, name, created_by) SELECT $1, 'Team of ' || display_name, $3 FROM apps RETURNING id, name
		), members AS (
			INSERT INTO team_members (team_id, organization_id, account_id, role) SELECT id, $1, $3, 'owner' FROM owned
		), claimed AS (
			INSERT INTO claims (organization_id, app_registration_id, team_id, method, claimed_by)
			SELECT $1, apps.id, owned.id, 'organization_admin', $3 FROM apps JOIN owned ON owned.name = 'Team of ' || apps.display_name
		)
		INSERT INTO rotation_bindings (organization_id, app_registration_id, vault_uri, vault_entra_tenant_id, key_vault_secret_name, extra_recipients, created_by,
			lifetime_days, heads_up_offset_days, rotation_threshold_days, deletion_warning_offset_days, grace_period_days)
		SELECT $1, id, $4, $5, replace(display_name, ' ', '-'), '{}', $3, 180, 40, 30, 15, 0 FROM apps`,
		o.orgID, o.contoso, o.avery.accountID, thirdVault, o.fabr)
	refused("bindings of many Teams", "9 Rotation bindings on app registrations in other Entra tenants, Contoso Build Pipeline, Contoso Data Export, Contoso HR Portal, Extra A, Extra B and 4 more, "+
		"reach unregistered vaults with this Entra tenant's Entra connection. By Team: Payments 2, Operations 1, Team of Extra A 1, Team of Extra B 1, Team of Extra C 1 and 3 more. "+
		"Move each to a Registered vault with another connection, or release its app registration, which deletes it.")
	h.exec(`DELETE FROM rotation_bindings WHERE vault_uri = $1`, thirdVault)
	h.exec(`DELETE FROM claims WHERE app_registration_id IN (SELECT id FROM app_registrations WHERE display_name LIKE 'Extra %')`)
	h.exec(`DELETE FROM app_registrations WHERE display_name LIKE 'Extra %'`)

	// What it says to do works: move them, or release their app
	// registrations.
	v := o.registerVault("Contoso's", testVault, o.contoso)
	o.share(v, allTeams())
	wantStatus(t, o.putHR(o.blake, hr, api.UpdateRotationBindingRequest{RegisteredVaultId: &v}), http.StatusOK)
	wantStatus(t, h.release(o.blake, o.build.Id), http.StatusOK)
	wantStatus(t, h.release(o.avery, o.export.Id), http.StatusOK)
	wantStatus(t, o.removeTenant(o.fabr), http.StatusNoContent)
	if n := h.count(`SELECT count(*) FROM rotation_bindings WHERE id <> $1`, hr.Id); n != 0 {
		t.Error("its own binding outlived it")
	}
}

// connHook runs sql just before the query that sqlc calls name, once, in its
// transaction.
type connHook struct {
	name, sql string
	args      []any
	ran       bool
	err       error
}

func (c *connHook) TraceQueryStart(ctx context.Context, conn *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	if !c.ran && strings.HasPrefix(d.SQL, "-- name: "+c.name+" ") {
		c.ran = true
		_, c.err = conn.Exec(ctx, c.sql, c.args...)
	}
	return ctx
}

func (*connHook) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// TestEntraTenantUsedSinceItWasChecked covers the database refusing to remove
// an Entra tenant whose connection Lookout's own check missed: it answers as
// it would have.
func TestEntraTenantUsedSinceItWasChecked(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	wantStatus(t, o.onHR(o.blake, api.CreateRotationBindingRequest{}), http.StatusCreated)
	for what, hook := range map[string]*connHook{
		"the setting": {sql: `UPDATE organizations SET unregistered_vault_entra_tenant_id = $1 WHERE id = $2`, args: []any{o.fabr, o.orgID}},
		"a binding":   {sql: `UPDATE rotation_bindings SET vault_entra_tenant_id = $1`, args: []any{o.fabr}},
	} {
		hook.name = "DeleteEntraTenant"
		cfg := h.pool.Config()
		cfg.MaxConns, cfg.ConnConfig.Tracer = 4, hook
		pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		svc := entra.New(pool, h.keys, h.graph, slog.New(slog.DiscardHandler))
		err = svc.Remove(t.Context(), tenancy.Membership{OrgID: o.orgID, AccountID: o.avery.accountID, Role: tenancy.RoleAdmin}, o.fabr, o.tenantName(o.fabr))
		pool.Close()
		if !hook.ran || hook.err != nil {
			t.Fatalf("%s: ran %v, %v", what, hook.ran, hook.err)
		}
		if _, ok := errors.AsType[*entra.ConnectionInUseError](err); !ok {
			t.Errorf("%s: %v, want it in use", what, err)
		}
		if n := h.count(`SELECT count(*) FROM entra_tenants WHERE tenant_id = $1`, o.fabr); n != 1 {
			t.Fatalf("%s: it was removed", what)
		}
	}
}

// TestUnregisteredSettingChangedWhileBinding covers the setting changing
// while Lookout checks the vault, outside any transaction: nothing is saved
// with a connection that wasn't checked, or where it's no longer allowed.
func TestUnregisteredSettingChangedWhileBinding(t *testing.T) {
	t.Parallel()
	const changed = "How Lookout reaches this vault changed while Lookout was checking it, so nothing was saved. Check the vault, and save again."
	for _, tc := range []struct {
		what string
		// from and to are the connection the setting names, "" for none.
		from, to string
		// off turns it to Registered vaults only.
		off bool
		// code is how it's refused, or "" if it's saved, with recorded.
		code, recorded string
	}{
		{"another connection", "contoso", "fabrikam", false, "binding_changed", ""},
		{"the own Entra tenant's, after another", "fabrikam", "", false, "binding_changed", ""},
		{"another, after the own Entra tenant's", "", "fabrikam", false, "binding_changed", ""},
		{"the same, by name", "", "contoso", false, "", ""},
		{"the same, no longer by name", "contoso", "", false, "", ""},
		{"turned off", "fabrikam", "fabrikam", true, "unregistered_vaults_not_allowed", ""},
		{"turned off, and changed", "", "fabrikam", true, "unregistered_vaults_not_allowed", ""},
		{"nothing", "fabrikam", "fabrikam", false, "", "fabrikam"},
	} {
		for _, update := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, update %v", tc.what, update), func(t *testing.T) {
				parallel(t)
				o := newBindingsOrg(t)
				h := o.h
				// hr-portal is Contoso's.
				tenant := func(name string) *uuid.UUID {
					return map[string]*uuid.UUID{"": nil, "contoso": &o.contoso, "fabrikam": &o.fabr}[name]
				}
				var b api.RotationBinding
				if update {
					res := o.onHR(o.blake, api.CreateRotationBindingRequest{VaultUri: new(thirdVault)})
					wantStatus(t, res, http.StatusCreated)
					b = decode[api.RotationBinding](t, res)
				}
				o.set(api.UnregisteredVaultsAllowed, tenant(tc.from))
				setting := api.UnregisteredVaultsAllowed
				if tc.off {
					setting = api.UnregisteredVaultsRegisteredOnly
				}
				ran := false
				h.hooks.afterCheck = func() { h.hooks.afterCheck = nil; ran = true; o.set(setting, tenant(tc.to)) }
				var res *response
				if update {
					res = o.putHR(o.blake, b, api.UpdateRotationBindingRequest{VaultUri: new(testVault)})
				} else {
					res = o.onHR(o.blake, api.CreateRotationBindingRequest{})
				}
				if !ran {
					t.Fatal("the vault wasn't checked")
				}
				switch tc.code {
				case "":
					if res.StatusCode != http.StatusCreated && res.StatusCode != http.StatusOK {
						t.Fatalf("status %d\n%s", res.StatusCode, res.Body)
					}
					o.wantRecorded("saved", o.hrBinding().Id, tenant(tc.recorded))
					return
				case "unregistered_vaults_not_allowed":
					wantNotAllowed(t, res)
				default:
					wantError(t, res, http.StatusConflict, tc.code)
					if msg := decode[api.Error](t, res).Message; msg != changed {
						t.Errorf("message = %q", msg)
					}
				}
				if !update {
					if n := h.count(`SELECT count(*) FROM rotation_bindings`); n != 0 {
						t.Error("a binding was saved")
					}
					return
				}
				if got := o.hrBinding(); got.VaultUri != thirdVault || got.RotationQueued || !got.UpdatedAt.Equal(b.UpdatedAt) {
					t.Errorf("the move was saved: %+v", got)
				}
				o.wantRecorded("refused", b.Id, nil)
			})
		}
	}
}

// TestUnregisteredSettingReadUnderLock covers a binding that's checked its
// vault and waits for the Organization's lock while the setting changes under
// it: it's the setting it then finds that counts.
func TestUnregisteredSettingReadUnderLock(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	process := dbtest.OtherProcess(t, h.pool)
	tx, err := process.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()
	// Another process turns it off, under the lock the binding waits for.
	if _, err := tx.Exec(t.Context(), `SELECT id FROM organizations WHERE id = $1 FOR UPDATE`, o.orgID); err != nil {
		t.Fatal(err)
	}
	done := make(chan *response, 1)
	go func() { done <- o.onHR(o.blake, api.CreateRotationBindingRequest{}) }()
	o.waitForLock(process)
	if _, err := tx.Exec(t.Context(), `UPDATE organizations SET unregistered_vaults = 'registered_only', unregistered_vaults_version = unregistered_vaults_version + 1 WHERE id = $1`, o.orgID); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	wantNotAllowed(t, <-done)
	if n := h.count(`SELECT count(*) FROM rotation_bindings`); n != 0 {
		t.Error("a binding was saved")
	}
}

// TestChosenConnectionGoneBeforeCheck covers the Entra tenant the setting
// named being removed once Lookout has read the setting, and before it reads
// the connection: no vault is called, by any connection.
func TestChosenConnectionGoneBeforeCheck(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	o.set(api.UnregisteredVaultsAllowed, &o.fabr)
	hook := &queryHook{name: "GetEntraTenant"}
	cfg := h.pool.Config()
	cfg.MaxConns, cfg.ConnConfig.Tracer = 4, hook
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	svc := bindings.New(pool, h.keys, h.keyVault, h.jobs, nil, nil)
	gone := false
	hook.do = func() {
		gone = true
		o.set(api.UnregisteredVaultsAllowed, nil)
		wantStatus(t, o.removeTenant(o.fabr), http.StatusNoContent)
	}
	checks := h.keyVault.Checks()
	_, err = svc.Create(t.Context(), tenancy.Membership{OrgID: o.orgID, AccountID: o.blake.accountID, Role: tenancy.RoleMember}, o.hr.Id, bindings.NewBinding{
		Settings: bindings.Settings{VaultURI: new(testVault), KeyVaultSecretName: "hr"}, ClientSecretID: secretID(t, o.hr, "hr-portal"), AdoptCurrentValue: true,
	})
	if !gone || !errors.Is(err, bindings.ErrVaultChanged) {
		t.Errorf("removed: %v; failed with %v", gone, err)
	}
	if h.keyVault.Checks() != checks || h.count(`SELECT count(*) FROM rotation_bindings`) != 0 {
		t.Error("a vault was called, or a binding saved")
	}
}

// TestRecordedConnectionChangedDuringRotation covers a binding moved away and
// back while it rotates, with another connection recorded the second time:
// the write was made with the first, so it proves nothing about the second.
func TestRecordedConnectionChangedDuringRotation(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	o.set(api.UnregisteredVaultsAllowed, &o.fabr)
	res := o.onHR(o.blake, api.CreateRotationBindingRequest{})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	verified := func() bool {
		t.Helper()
		return h.count(`SELECT count(*) FROM rotation_bindings WHERE id = $1 AND vault_verified_at IS NOT NULL`, b.Id) == 1
	}
	awayAndBack := func(to *uuid.UUID) func() {
		return func() {
			h.hooks.beforeSetSecret = nil
			wantStatus(t, o.putHR(o.blake, b, api.UpdateRotationBindingRequest{VaultUri: new(thirdVault)}), http.StatusOK)
			o.set(api.UnregisteredVaultsAllowed, to)
			// What this rotation writes may not be there yet to overwrite.
			wantStatus(t, o.putHR(o.blake, b, api.UpdateRotationBindingRequest{VaultUri: new(testVault)}), http.StatusOK)
		}
	}
	for _, to := range []*uuid.UUID{nil, &o.fabr} {
		h.hooks.beforeSetSecret = awayAndBack(to)
		if err := o.rotateNow(b.Id); err != nil {
			t.Fatal(err)
		}
		o.wantRecorded("moved back", b.Id, to)
		if verified() {
			t.Errorf("a write with another connection verified %v's", to)
		}
		if w := o.hrBinding().Warning; w == nil {
			t.Error("it isn't warned about")
		}
		// The rotation that moving it asked for is still to come.
		o.mustRotate()
		if !verified() {
			t.Errorf("a write with its own connection didn't verify it")
		}
	}
	// Moved back with the same connection, the write counts.
	h.hooks.beforeSetSecret = awayAndBack(&o.fabr)
	if err := o.rotateNow(b.Id); err != nil {
		t.Fatal(err)
	}
	if !verified() {
		t.Error("a write with its own connection didn't verify it")
	}
}

// TestChosenConnectionAdvice covers what Teams are told when a vault reached
// with the connection chosen for unregistered vaults fails: that it's that
// connection, and never whose it is.
func TestChosenConnectionAdvice(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	orders := o.orders()
	vault := vaultURI(t, testVault)
	o.set(api.UnregisteredVaultsAllowed, &o.contoso)
	res := o.onOrders(orders, api.CreateRotationBindingRequest{KeyVaultSecretName: "orders"})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	const chosen = "connection an Organization admin chose for unregistered vaults"
	// The binding keeps the connection it recorded, whatever the setting names
	// now.
	const then = "connection an Organization admin had chosen for unregistered vaults when this Rotation binding was created or last moved"
	leaks := []string{o.contoso.String(), contosoSeed.ClientID.String(), o.tenantName(o.contoso), "Contoso", "app registration's Entra tenant", "app registration's own"}
	check := func(what, msg, connection, says string) {
		t.Helper()
		if !strings.Contains(msg, connection) || !strings.Contains(msg, says) {
			t.Errorf("%s says %q", what, msg)
		}
		for _, leak := range leaks {
			if strings.Contains(msg, leak) {
				t.Errorf("%s says %q: %q", what, leak, msg)
			}
		}
	}
	for _, tc := range []struct {
		problem azure.KeyVaultProblem
		says    string
	}{
		{azure.KeyVaultForbidden, "Key Vault Secrets Officer"},
		{azure.KeyVaultWrongTenant, "a connection from the vault's own Entra tenant"},
		{azure.KeyVaultConnection, "couldn't get a token"},
	} {
		h.keyVault.FailVault(vault.Name, tc.problem)
		res := h.call(o.blake, http.MethodPut, bindingPath(orders.Id, b.Id), api.UpdateRotationBindingRequest{VaultUri: new(testVault), KeyVaultSecretName: "again", Schedule: b.Schedule})
		wantStatus(t, res, http.StatusBadGateway)
		check("the pre-check of "+string(tc.problem), decode[api.Error](t, res).Message, chosen, tc.says)
		// And from the first call of a rotation, or the last.
		if o.rotateNow(b.Id) == nil {
			t.Fatal("the rotation succeeded")
		}
		check("a rotation refused "+string(tc.problem), o.lastError(orders.Id), then, tc.says)
		h.keyVault.FailVault(vault.Name, "")
		h.hooks.afterAddPassword = func(string) { h.keyVault.FailWrites(vault.Name, tc.problem) }
		if o.rotateNow(b.Id) == nil {
			t.Fatal("the rotation succeeded")
		}
		h.hooks.afterAddPassword = nil
		h.keyVault.FailWrites(vault.Name, "")
		check("a write refused "+string(tc.problem), o.lastError(orders.Id), then, tc.says)
	}
	// One reached with its own Entra tenant's connection is told to move to a
	// Registered vault: it may not be able to move to another URI. Only the
	// pre-check of a vault being chosen suggests one.
	res = o.onHR(o.blake, api.CreateRotationBindingRequest{VaultUri: new(otherVault)})
	wantStatus(t, res, http.StatusCreated)
	o.set(api.UnregisteredVaultsRegisteredOnly, nil)
	h.keyVault.FailVault(vaultURI(t, otherVault).Name, azure.KeyVaultWrongTenant)
	if o.rotateNow(decode[api.RotationBinding](t, res).Id) == nil {
		t.Fatal("the rotation succeeded")
	}
	if msg := o.lastError(o.hr.Id); !strings.Contains(msg, "Move this Rotation binding to a Registered vault. Ask an Organization admin to register this one with a connection from the vault's own Entra tenant.") ||
		strings.Contains(msg, "se a vault in that tenant") {
		t.Errorf("a rotation refused by its vault's Entra tenant says %q", msg)
	}

	h.exec(`UPDATE entra_tenants SET client_secret_ciphertext = '\x00' WHERE tenant_id = $1`, o.contoso)
	if o.rotateNow(b.Id) == nil {
		t.Fatal("the rotation succeeded")
	}
	check("a connection that doesn't open", o.lastError(orders.Id), then, "master key")

	// Someone who isn't the Team's sees only that there's an error, as for
	// every vault.
	got := h.appRegistration(o.dana, "contoso", orders.Id).Bindings[0]
	if got.LastError == nil || *got.LastError != bindings.WithheldError {
		t.Errorf("another Team's owner sees %v", got.LastError)
	}
}

// TestRecordedConnectionIsForAdmins covers everywhere a Team could see which
// connection reaches its unregistered vault.
func TestRecordedConnectionIsForAdmins(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	o.addDana()
	orders := o.orders()
	o.set(api.UnregisteredVaultsAllowed, &o.contoso)
	res := o.createBinding(o.blake, orders, *orders.ClientSecrets[0].DisplayName, api.CreateRotationBindingRequest{KeyVaultSecretName: "orders"})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	o.mustRotate()
	o.set(api.UnregisteredVaultsAllowed, &o.contoso)
	moved := h.call(o.blake, http.MethodPut, bindingPath(orders.Id, b.Id), api.UpdateRotationBindingRequest{VaultUri: new(otherVault), KeyVaultSecretName: "orders", Schedule: b.Schedule})
	wantStatus(t, moved, http.StatusOK)
	h.keyVault.FailVault(vaultURI(t, otherVault).Name, azure.KeyVaultForbidden)
	if o.rotateNow(b.Id) == nil {
		t.Fatal("the rotation succeeded")
	}
	team := teamPath("contoso", o.payments.Id)
	seen := map[string]*response{"created": res, "moved": moved}
	for as, br := range map[string]*browser{"Team owner": o.blake, "Team member": o.dana} {
		for _, path := range []string{
			appPath(orders.Id), appPath(orders.Id) + "/activity?limit=100", team + "/activity?limit=100", team + "/key-vaults",
		} {
			got := h.get(br.Client, path)
			wantStatus(t, got, http.StatusOK)
			seen[as+" "+path] = got
		}
		for _, path := range []string{settingsPath, "/api/v1/orgs/contoso/unregistered-vaults"} {
			wantError(t, h.get(br.Client, path), http.StatusForbidden, "organization_admin_required")
		}
	}
	for what, got := range seen {
		body := string(got.Body)
		if strings.HasPrefix(body, `{"entries":`) {
			// The Team's other app registrations are Contoso's, and say so.
			page := decode[api.AuditPage](t, got)
			page.Entries = slices.DeleteFunc(page.Entries, func(e api.AuditEntry) bool {
				return e.AppRegistrationId != nil && *e.AppRegistrationId != orders.Id
			})
			if len(page.Entries) < 4 {
				t.Errorf("%s has %d entries", what, len(page.Entries))
			}
			b, err := json.Marshal(page)
			if err != nil {
				t.Fatal(err)
			}
			body = string(b)
		}
		// This one is Fabrikam's: nothing it says is Contoso's, but the vault
		// URIs the Team typed.
		body = strings.NewReplacer(testVault, "", otherVault, "").Replace(body)
		for _, leak := range []string{o.contoso.String(), contosoSeed.ClientID.String(), `"` + o.tenantName(o.contoso) + `"`, o.tenantName(o.contoso) + "'s", "vaultEntraTenant", "key_vault_settings"} {
			if strings.Contains(body, leak) {
				t.Errorf("%s says %q: %s", what, leak, body)
			}
		}
	}
	// The Organization's audit log has the setting's entry.
	res = h.get(o.avery.Client, "/api/v1/orgs/contoso/audit?action="+string(audit.KeyVaultSettingsUpdated))
	wantStatus(t, res, http.StatusOK)
	for _, e := range decode[api.AuditPage](t, res).Entries {
		to, _ := e.Details["to"].(map[string]any)
		if to["connection"] == o.tenantName(o.contoso) {
			return
		}
	}
	t.Errorf("no entry names the connection: %s", res.Body)
}

// TestBindingConnectionAudit covers the connection that the audit log records
// a binding's vault is reached with, as it's created and as it changes:
// Organization admins see it wherever they read the entry, and nobody else
// does, not even the Team's own members.
func TestBindingConnectionAudit(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	o.addDana()
	orders := o.orders()
	put := func(req api.UpdateRotationBindingRequest, b api.RotationBinding) {
		t.Helper()
		req.KeyVaultSecretName, req.Schedule = "orders", b.Schedule
		wantStatus(t, h.call(o.blake, http.MethodPut, bindingPath(orders.Id, b.Id), req), http.StatusOK)
	}
	// Reached with its own Entra tenant's connection, then the one chosen,
	// and then a Registered vault's.
	res := o.onOrders(orders, api.CreateRotationBindingRequest{VaultUri: new(thirdVault), KeyVaultSecretName: "orders"})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	o.set(api.UnregisteredVaultsAllowed, &o.contoso)
	put(api.UpdateRotationBindingRequest{VaultUri: new(otherVault)}, b)
	v := o.registerVault("Payments production", testVault, o.fabr)
	o.share(v, allTeams())
	put(api.UpdateRotationBindingRequest{RegisteredVaultId: &v}, b)
	// An edit that moves nothing records it too, unchanged.
	put(api.UpdateRotationBindingRequest{RegisteredVaultId: &v}, b)

	const id, name = "vaultConnectionEntraTenantId", "vaultConnection"
	is := func(d any, tenant uuid.UUID) bool {
		m, _ := d.(map[string]any)
		return m[id] == tenant.String() && m[name] == o.tenantName(tenant)
	}
	read := func(br *browser, path string) (entries []api.AuditEntry, body string) {
		t.Helper()
		res := h.get(br.Client, path)
		wantStatus(t, res, http.StatusOK)
		for _, e := range decode[api.AuditPage](t, res).Entries {
			if e.AppRegistrationId != nil && *e.AppRegistrationId == orders.Id &&
				slices.Contains([]string{string(audit.BindingCreated), string(audit.BindingUpdated)}, e.Action) {
				entries = append(entries, e)
			}
		}
		j, err := json.Marshal(entries)
		if err != nil {
			t.Fatal(err)
		}
		return entries, string(j)
	}
	activities := []string{teamPath("contoso", o.payments.Id) + "/activity?limit=100", appPath(orders.Id) + "/activity?limit=100"}
	for _, path := range append(activities, "/api/v1/orgs/contoso/audit?limit=100") {
		got, body := read(o.avery, path)
		if len(got) != 4 || !is(got[3].Details, o.fabr) ||
			!is(got[2].Details["from"], o.fabr) || !is(got[2].Details["to"], o.contoso) ||
			!is(got[1].Details["from"], o.contoso) || !is(got[1].Details["to"], o.fabr) ||
			!is(got[0].Details["from"], o.fabr) || !is(got[0].Details["to"], o.fabr) {
			t.Errorf("an Organization admin reads, at %s, %s", path, body)
		}
	}
	res = h.get(o.avery.Client, "/api/v1/orgs/contoso/audit/export?format=json")
	wantStatus(t, res, http.StatusOK)
	if !strings.Contains(string(res.Body), id) {
		t.Error("the download doesn't have it")
	}
	for as, br := range map[string]*browser{"Team owner": o.blake, "Team member": o.dana} {
		for _, path := range activities {
			got, body := read(br, path)
			if len(got) != 4 {
				t.Errorf("a %s reads %d entries at %s", as, len(got), path)
			}
			for _, leak := range []string{id, name, o.contoso.String(), contosoSeed.ClientID.String()} {
				if strings.Contains(body, leak) {
					t.Errorf("a %s reads %q at %s: %s", as, leak, path, body)
				}
			}
			// It's still told the rest.
			if to, _ := got[0].Details["to"].(map[string]any); to["registeredVault"] != "Payments production" {
				t.Errorf("a %s reads, at %s, %s", as, path, body)
			}
		}
	}
	// Nor can a filter find it: they read only their own Activity.
	wantError(t, h.get(o.blake.Client, "/api/v1/orgs/contoso/audit"), http.StatusForbidden, "organization_admin_required")
}

// TestUnregisteredVaults covers the list of unregistered vaults in use.
func TestUnregisteredVaults(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	page := func(query string) api.UnregisteredVaultList {
		t.Helper()
		res := h.get(o.avery.Client, "/api/v1/orgs/contoso/unregistered-vaults?"+query)
		wantStatus(t, res, http.StatusOK)
		return decode[api.UnregisteredVaultList](t, res)
	}
	list := func() api.UnregisteredVaultList {
		t.Helper()
		return page("")
	}
	if got := list(); len(got.Vaults) != 0 || got.Total != 0 || got.BindingsTotal != 0 || got.NextCursor != nil {
		t.Errorf("with none in use: %+v", got)
	}
	orders := o.orders()
	wantStatus(t, h.claim(o.avery, o.export.Id, o.ops.Id), http.StatusOK)
	export := o.detail(o.export.Id).AppRegistration
	bind := func(app api.AppRegistration, uri string) {
		t.Helper()
		wantStatus(t, o.createBinding(o.avery, app, *app.ClientSecrets[0].DisplayName,
			api.CreateRotationBindingRequest{VaultUri: &uri, AdoptCurrentValue: new(true)}), http.StatusCreated)
	}
	// Two Teams' on one vault, of two Entra tenants; one that records the
	// connection it shares with another that doesn't; and one on a vault
	// registered since.
	bind(o.hr, testVault)
	bind(export, testVault)
	bind(orders, testVault)
	o.set(api.UnregisteredVaultsAllowed, &o.fabr)
	bind(o.build, otherVault)
	v := o.otherRegisteredVault(selectedTeams())
	// On a Registered vault, so not listed.
	w := o.registerVault("Third", thirdVault, o.contoso)
	o.share(w, allTeams())
	wantStatus(t, h.claim(o.avery, o.payroll.Id, o.ops.Id), http.StatusOK)
	payroll := o.detail(o.payroll.Id).AppRegistration
	wantStatus(t, o.createBinding(o.avery, payroll, *payroll.ClientSecrets[0].DisplayName,
		api.CreateRotationBindingRequest{RegisteredVaultId: &w, AdoptCurrentValue: new(true)}), http.StatusCreated)
	got := list()
	if got.Total != 2 || got.BindingsTotal != 4 || len(got.Vaults) != 2 {
		t.Fatalf("%d vaults of %d, %d bindings", len(got.Vaults), got.Total, got.BindingsTotal)
	}
	if n := h.keyVaultSettings(o.avery, "contoso").UnregisteredBindingCount; n != 4 {
		t.Errorf("the setting counts %d bindings, want 4", n)
	}
	names := func(list []api.VaultConnection) []string {
		out := []string{}
		for _, c := range list {
			if c.Kind != api.VaultConnectionKindEntra || o.tenantName(c.EntraTenantId) != c.DisplayName {
				t.Errorf("connection %+v", c)
			}
			out = append(out, c.DisplayName)
		}
		return out
	}
	teams := func(list []api.RegisteredVaultTeam) []string {
		out := []string{}
		for _, team := range list {
			out = append(out, team.Name)
		}
		return out
	}
	both := []string{o.tenantName(o.contoso), o.tenantName(o.fabr)}
	slices.SortFunc(both, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	first, second := got.Vaults[0], got.Vaults[1]
	if first.VaultUri != testVault || first.Bindings != 3 || first.RegisteredVault != nil ||
		!slices.Equal(names(first.Connections), both) || !slices.Equal(teams(first.Teams), []string{"Operations", "Payments"}) {
		t.Errorf("first: %+v", first)
	}
	if second.VaultUri != otherVault || second.Bindings != 1 || second.RegisteredVault == nil ||
		*second.RegisteredVault != (api.BindingRegisteredVault{Id: v.Id, Name: "Other"}) ||
		!slices.Equal(names(second.Connections), []string{o.tenantName(o.fabr)}) || !slices.Equal(teams(second.Teams), []string{"Payments"}) {
		t.Errorf("second: %+v", second)
	}

	// One connection, recorded by some and others' own, is listed once.
	h.exec(`UPDATE rotation_bindings SET vault_entra_tenant_id = $1 WHERE app_registration_id = $2`, o.fabr, o.hr.Id)
	if c := list().Vaults[0].Connections; !slices.Equal(names(c), both) {
		t.Errorf("connections %+v", c)
	}

	// Another Organization registering a vault URI says nothing here.
	o.elsewhere(testVault)
	if got := list().Vaults[0]; got.RegisteredVault != nil {
		t.Errorf("another Organization's vault is listed: %+v", got.RegisteredVault)
	}

	// 25 a page unless asked, the most used first and then by URI, with the
	// totals of them all on every page; every one is reached once, in
	// order, page by page.
	h.exec(`INSERT INTO rotation_bindings (organization_id, app_registration_id, vault_uri, key_vault_secret_name, extra_recipients, created_by,
			lifetime_days, heads_up_offset_days, rotation_threshold_days, deletion_warning_offset_days, grace_period_days)
		SELECT organization_id, app_registration_id, 'https://kv-' || lpad(n::text, 3, '0') || '.vault.azure.net/', 's', '{}', created_by, 180, 40, 30, 15, 0
		FROM rotation_bindings, generate_series(1, 250) n WHERE app_registration_id = $1`, o.hr.Id)
	got = list()
	if len(got.Vaults) != keyvaults.DefaultLimit || got.Total != 252 || got.BindingsTotal != 254 || got.NextCursor == nil {
		t.Fatalf("%d vaults of %d, %d bindings", len(got.Vaults), got.Total, got.BindingsTotal)
	}
	var all []api.UnregisteredVault
	cursor := ""
	for pages := 0; ; pages++ {
		if pages > 10 {
			t.Fatal("more pages than vaults")
		}
		p := page("limit=40" + cursor)
		if p.Total != 252 || p.BindingsTotal != 254 {
			t.Errorf("page %d counts %d vaults, %d bindings", pages, p.Total, p.BindingsTotal)
		}
		all = append(all, p.Vaults...)
		if p.NextCursor == nil {
			break
		}
		cursor = "&cursor=" + *p.NextCursor
	}
	if len(all) != 252 || all[0].VaultUri != testVault || all[1].VaultUri != otherVault ||
		all[2].VaultUri != "https://kv-001.vault.azure.net/" || all[251].VaultUri != "https://kv-250.vault.azure.net/" {
		t.Errorf("reached %d: %s, %s, %s, … %s", len(all), all[0].VaultUri, all[1].VaultUri, all[2].VaultUri, all[len(all)-1].VaultUri)
	}
	seen := map[string]bool{}
	for _, v := range all {
		if seen[v.VaultUri] {
			t.Errorf("%s listed twice", v.VaultUri)
		}
		seen[v.VaultUri] = true
		if len(v.Connections) == 0 || len(v.Teams) == 0 {
			t.Fatalf("%s has no connection, or no Team", v.VaultUri)
		}
	}
}

// TestUnregisteredVaultConstraints covers what the database refuses, whatever
// the code does.
func TestUnregisteredVaultConstraints(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	res := o.onHR(o.blake, api.CreateRotationBindingRequest{})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	payments := o.registerVault("Payments production", testVault, o.contoso)
	theirs := uuid.New()
	var org uuid.UUID
	if err := h.pool.QueryRow(t.Context(), `INSERT INTO organizations (name, slug, created_by) VALUES ('Fabrikam', 'fabrikam-vaults', $1) RETURNING id`, o.avery.accountID).Scan(&org); err != nil {
		t.Fatal(err)
	}
	h.exec(`INSERT INTO entra_tenants SELECT (jsonb_populate_record(t, jsonb_build_object('tenant_id', $1::uuid, 'organization_id', $2::uuid, 'client_id', gen_random_uuid()))).*
		FROM entra_tenants t WHERE tenant_id = $3`, theirs, org, o.contoso)
	h.exec(`UPDATE organizations SET unregistered_vault_entra_tenant_id = $2 WHERE id = $1`, org, theirs)
	h.exec(`UPDATE rotation_bindings SET vault_entra_tenant_id = $2 WHERE id = $1`, b.Id, o.fabr)
	const (
		setting = `UPDATE organizations SET unregistered_vault_entra_tenant_id = $2 WHERE id = $1`
		record  = `UPDATE rotation_bindings SET vault_entra_tenant_id = $2 WHERE id = $1`

		settingKey, recordKey = "organizations_unregistered_vault_entra_tenant_fkey", "rotation_bindings_vault_entra_tenant_fkey"
	)
	for _, q := range []struct {
		what, constraint, sql string
		args                  []any
	}{
		{"another Organization's Entra connection in the setting", settingKey, setting, []any{o.orgID, theirs}},
		{"one that isn't there", settingKey, setting, []any{o.orgID, uuid.New()}},
		{"removing an Entra tenant the setting names", settingKey, `DELETE FROM entra_tenants WHERE tenant_id = $1`, []any{theirs}},
		{"another Organization's Entra connection on a binding", recordKey, record, []any{b.Id, theirs}},
		{"removing an Entra tenant a binding records", recordKey, `DELETE FROM entra_tenants WHERE tenant_id = $1`, []any{o.fabr}},
		{"a connection on a binding on a Registered vault", "rotation_bindings_vault_connection_check", `UPDATE rotation_bindings SET registered_vault_id = $2 WHERE id = $1`, []any{b.Id, payments}},
		{"another setting", "organizations_unregistered_vaults_check", `UPDATE organizations SET unregistered_vaults = 'maybe' WHERE id = $1`, []any{o.orgID}},
		{"version 0", "organizations_unregistered_vaults_version_check", `UPDATE organizations SET unregistered_vaults_version = 0 WHERE id = $1`, []any{o.orgID}},
	} {
		_, err := h.pool.Exec(t.Context(), q.sql, q.args...)
		if pgErr, ok := errors.AsType[*pgconn.PgError](err); !ok || pgErr.ConstraintName != q.constraint {
			t.Errorf("%s: %v, want %s to refuse it", q.what, err, q.constraint)
		}
	}
	// With its claims, and its bindings that record one, gone, deleting the
	// Organization takes the rest with it, the Entra tenant its setting names
	// too.
	h.exec(`UPDATE organizations SET unregistered_vault_entra_tenant_id = $2 WHERE id = $1`, o.orgID, o.contoso)
	h.exec(`DELETE FROM rotation_bindings WHERE organization_id = $1`, o.orgID)
	h.exec(`DELETE FROM claims WHERE organization_id = $1`, o.orgID)
	h.exec(`DELETE FROM organizations WHERE id = $1`, o.orgID)
}
