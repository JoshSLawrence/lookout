package httpapi_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Rotation bindings on Registered vaults: which vaults a Team may create a
// binding on, or move one to (ADR-0013). registered_vaults_test.go covers
// the connection each is then reached with.

const otherVault = "https://contoso-other.vault.azure.net/"

// notAvailableBody is the whole answer to binding to a vault that isn't
// available to Payments, whatever the reason.
const notAvailableBody = `{"code":"vault_not_available","message":"Payments can't bind to this vault. Ask an Organization admin."}`

// wantNotAvailable checks that a Team can't bind to a vault, and is told
// nothing else.
func wantNotAvailable(t *testing.T, res *response) {
	t.Helper()
	wantError(t, res, http.StatusForbidden, "vault_not_available")
	if got := strings.TrimSpace(string(res.Body)); got != notAvailableBody {
		t.Errorf("answered %s, want %s", got, notAvailableBody)
	}
}

func allTeams() api.SetRegisteredVaultSharing { return api.SetRegisteredVaultSharing{AllTeams: true} }

// share shares the vault with sh, and with nobody else.
func (o *bindingsOrg) share(id uuid.UUID, sh api.SetRegisteredVaultSharing) {
	o.h.t.Helper()
	wantStatus(o.h.t, o.updateVault(id, api.UpdateRegisteredVaultRequest{Sharing: &sh}), http.StatusOK)
}

// otherRegisteredVault registers otherVault as "Other", reached with
// Contoso's Entra connection.
func (o *bindingsOrg) otherRegisteredVault(sharing api.SetRegisteredVaultSharing) api.RegisteredVault {
	o.h.t.Helper()
	res := o.h.call(o.avery, http.MethodPost, keyVaultsPath, api.RegisterKeyVaultRequest{
		Name: "Other", VaultUri: otherVault, Connection: *entraRef(o.contoso), Sharing: sharing,
	})
	wantStatus(o.h.t, res, http.StatusCreated)
	return decode[api.RegisteredVault](o.h.t, res)
}

func (o *bindingsOrg) removeVault(v api.RegisteredVault) {
	o.h.t.Helper()
	wantStatus(o.h.t, o.h.call(o.avery, http.MethodDelete, keyVaultPath(v.Id)+"?confirm="+url.QueryEscape(v.Name), nil), http.StatusNoContent)
}

// elsewhere registers a vault in another Organization, shared with all its
// Teams.
func (o *bindingsOrg) elsewhere(uri string) uuid.UUID {
	h := o.h
	h.t.Helper()
	var org, vault uuid.UUID
	if err := h.pool.QueryRow(h.t.Context(), `INSERT INTO organizations (name, slug, created_by) VALUES ('Fabrikam', 'fabrikam-vaults', $1) RETURNING id`,
		o.avery.accountID).Scan(&org); err != nil {
		h.t.Fatal(err)
	}
	tenant := uuid.New()
	h.exec(`INSERT INTO entra_tenants SELECT (jsonb_populate_record(t, jsonb_build_object('tenant_id', $1::uuid, 'organization_id', $2::uuid, 'client_id', gen_random_uuid()))).*
		FROM entra_tenants t WHERE tenant_id = $3`, tenant, org, o.contoso)
	if err := h.pool.QueryRow(h.t.Context(), `INSERT INTO registered_vaults (organization_id, name, vault_uri, entra_tenant_id, shared_with_all_teams)
		VALUES ($1, 'Theirs', $2, $3, true) RETURNING id`, org, uri, tenant).Scan(&vault); err != nil {
		h.t.Fatal(err)
	}
	return vault
}

// onHR creates a binding of hr-portal, adopted so that it isn't due.
func (o *bindingsOrg) onHR(b *browser, req api.CreateRotationBindingRequest) *response {
	o.h.t.Helper()
	req.AdoptCurrentValue = new(true)
	return o.createBinding(b, o.hr, "hr-portal", req)
}

// putHR changes hr-portal's binding, keeping its Key Vault secret name
// and its schedule unless req has one.
func (o *bindingsOrg) putHR(br *browser, b api.RotationBinding, req api.UpdateRotationBindingRequest) *response {
	o.h.t.Helper()
	if req.KeyVaultSecretName == "" {
		req.KeyVaultSecretName = b.KeyVaultSecretName
	}
	if req.Schedule == (api.RotationSchedule{}) {
		req.Schedule = b.Schedule
	}
	return o.h.call(br, http.MethodPut, bindingPath(o.hr.Id, b.Id), req)
}

// hrBinding is hr-portal's binding as it is now.
func (o *bindingsOrg) hrBinding() api.RotationBinding {
	o.h.t.Helper()
	got := o.detail(o.hr.Id).Bindings
	if len(got) != 1 {
		o.h.t.Fatalf("%d bindings, want 1", len(got))
	}
	return got[0]
}

func onID(b api.RotationBinding, id *uuid.UUID) bool {
	return (b.RegisteredVault == nil && id == nil) || (b.RegisteredVault != nil && id != nil && b.RegisteredVault.Id == *id)
}

// TestCreateBindingOnVault covers which vaults a binding may be created on:
// only those shared with the Team that claims the app registration, whoever
// asks, and whether the vault is named by its ID or typed. A refusal calls
// no vault, saves nothing, and says nothing else.
func TestCreateBindingOnVault(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	v := o.paymentsVault(selectedTeams())
	theirs := o.elsewhere(otherVault)
	// Blake owns Operations too: what counts is which Team claims the app
	// registration.
	wantStatus(t, h.addTeamMember(o.dana, "contoso", o.ops.Id, o.blake.accountID, api.TeamRoleOwner), http.StatusCreated)

	named := func(id uuid.UUID) api.CreateRotationBindingRequest {
		return api.CreateRotationBindingRequest{RegisteredVaultId: &id}
	}
	typed := func(uri string) api.CreateRotationBindingRequest {
		return api.CreateRotationBindingRequest{VaultUri: &uri}
	}
	requests := map[string]api.CreateRotationBindingRequest{
		"its ID":              named(v.Id),
		"its URI":             typed(testVault),
		"its URI in capitals": typed("HTTPS://CONTOSO-Payments.Vault.Azure.NET/"),
		"its URI, no slash":   typed("https://contoso-payments.vault.azure.net"),
		"its URI, spaced":     typed("  https://contoso-payments.vault.azure.net/ "),
	}
	// Shared with a Team while All Teams was on, and then not: remembered
	// only.
	remembered := func() {
		o.share(v.Id, selectedTeams(o.payments.Id))
		o.share(v.Id, allTeams())
	}
	for _, tc := range []struct {
		what    string
		share   func()
		allowed bool
	}{
		{"nobody", func() { o.share(v.Id, selectedTeams()) }, false},
		{"another Team", func() { o.share(v.Id, selectedTeams(o.ops.Id)) }, false},
		{"all Teams, once", func() { o.share(v.Id, allTeams()); o.share(v.Id, selectedTeams()) }, false},
		{"all Teams, then another Team", func() { o.share(v.Id, allTeams()); o.share(v.Id, selectedTeams(o.ops.Id)) }, false},
		{"all Teams over this Team, then nobody", func() { remembered(); o.share(v.Id, selectedTeams()) }, false},
		{"this Team", func() { o.share(v.Id, selectedTeams(o.payments.Id)) }, true},
		{"this Team and another", func() { o.share(v.Id, selectedTeams(o.ops.Id, o.payments.Id)) }, true},
		{"all Teams", func() { o.share(v.Id, allTeams()) }, true},
		{"all Teams, over another Team", func() { o.share(v.Id, selectedTeams(o.ops.Id)); o.share(v.Id, allTeams()) }, true},
		{"all Teams over this Team, then this Team", func() { remembered(); o.share(v.Id, selectedTeams(o.payments.Id)) }, true},
	} {
		tc.share()
		checks, audited := h.keyVault.Checks(), h.lastAuditID()
		for as, br := range map[string]*browser{"Team owner": o.blake, "Organization admin": o.avery} {
			for how, req := range requests {
				res := o.onHR(br, req)
				what := "shared with " + tc.what + ", " + as + ", by " + how
				if !tc.allowed {
					wantNotAvailable(t, res)
					if t.Failed() {
						t.Fatal(what)
					}
					continue
				}
				if res.StatusCode != http.StatusCreated {
					t.Fatalf("%s: status %d\n%s", what, res.StatusCode, res.Body)
				}
				b := decode[api.RotationBinding](t, res)
				if !onID(b, &v.Id) || b.RegisteredVault.Name != v.Name || b.VaultUri != testVault {
					t.Errorf("%s: created on %+v, %s", what, b.RegisteredVault, b.VaultUri)
				}
				h.exec(`DELETE FROM rotation_bindings`)
			}
		}
		if !tc.allowed && (h.keyVault.Checks() != checks || h.lastAuditID() != audited || h.count(`SELECT count(*) FROM rotation_bindings`) != 0) {
			t.Errorf("shared with %s: a refusal called the vault, was audited, or was saved", tc.what)
		}
	}

	// No other vault: not one that doesn't exist, nor another
	// Organization's, even shared with all its Teams.
	checks := h.keyVault.Checks()
	for _, br := range []*browser{o.blake, o.avery} {
		wantNotAvailable(t, o.onHR(br, named(uuid.New())))
		wantNotAvailable(t, o.onHR(br, named(theirs)))
	}
	if h.keyVault.Checks() != checks {
		t.Error("a refusal called a vault")
	}
	// A vault URI that only another Organization registered is an
	// unregistered vault here, whatever it's shared with there.
	res := o.onHR(o.blake, typed(otherVault))
	wantStatus(t, res, http.StatusCreated)
	if b := decode[api.RotationBinding](t, res); b.RegisteredVault != nil {
		t.Errorf("created on another Organization's vault: %+v", b.RegisteredVault)
	}

	// The refusal comes after everything else that says who may ask.
	wantError(t, o.createBinding(o.dana, o.hr, "", api.CreateRotationBindingRequest{ClientSecretId: new(uuid.New()), RegisteredVaultId: &theirs}),
		http.StatusForbidden, "forbidden")
	wantError(t, o.createBinding(o.avery, o.export, "export", named(v.Id)), http.StatusConflict, "not_claimed")
}

// TestBindingNamesOneVault covers naming a vault twice, or not at all.
func TestBindingNamesOneVault(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	v := o.paymentsVault(allTeams())
	b := o.onVault(v)
	build := *o.build.ClientSecrets[0].DisplayName
	checks := h.keyVault.Checks()
	for what, res := range map[string]*response{
		"create with both": o.createBinding(o.blake, o.build, build, api.CreateRotationBindingRequest{VaultUri: new(testVault), RegisteredVaultId: &v.Id}),
		"create with neither": h.call(o.blake, http.MethodPost, bindingsPath(o.build.Id), map[string]any{
			"clientSecretId": o.build.ClientSecrets[0].Id, "keyVaultSecretName": "ci", "schedule": builtinSchedule(),
		}),
		"update with both":    o.putHR(o.blake, b, api.UpdateRotationBindingRequest{VaultUri: new(testVault), RegisteredVaultId: &v.Id}),
		"update with neither": o.putHR(o.blake, b, api.UpdateRotationBindingRequest{}),
	} {
		if res.StatusCode != http.StatusBadRequest || decode[api.Error](t, res).Code != "invalid_vault" {
			t.Errorf("%s: status %d, want 400 invalid_vault\n%s", what, res.StatusCode, res.Body)
		}
	}
	if h.keyVault.Checks() != checks || h.count(`SELECT count(*) FROM rotation_bindings`) != 1 {
		t.Error("a vault was called, or a binding saved")
	}
	// A blank vault URI is one, and not a vault's.
	wantError(t, o.createBinding(o.blake, o.build, build, api.CreateRotationBindingRequest{VaultUri: new(" ")}), http.StatusBadRequest, "invalid_vault_uri")
}

// TestMoveBindingToVault covers what a change to a binding's vault or Key
// Vault secret name does: it needs a vault shared with the Team, as creating
// one does, and it clears what the binding knows of the vault and rotates.
// Any other edit leaves it on the vault it's on.
func TestMoveBindingToVault(t *testing.T) {
	t.Parallel()
	const name = "contoso-hr-portal-client-secret"
	type setup struct {
		// on is whether the binding starts on the Registered vault
		// "Payments production", rather than unregistered at its URI.
		on bool
		// shared and otherShared are whether that vault, and "Other", are
		// then shared with the Team.
		shared, otherShared bool
	}
	type want struct {
		status int
		moves  bool
		// at is the vault URI it ends up at, and on the Registered vault:
		// "" for none.
		at, on string
	}
	refused := want{status: http.StatusForbidden}
	for _, tc := range []struct {
		what  string
		setup setup
		// uri or vault names the vault; secret is the Key Vault secret
		// name, if it's another.
		uri, vault, secret string
		want               want
	}{
		// Unregistered, at a URI that's since been registered.
		{"nothing moved", setup{shared: true}, testVault, "", "", want{200, false, testVault, ""}},
		{"nothing moved, not shared", setup{}, testVault, "", "", want{200, false, testVault, ""}},
		{"nothing moved, its URI typed oddly", setup{}, "https://CONTOSO-payments.vault.azure.net", "", "", want{200, false, testVault, ""}},
		{"only the name's case", setup{}, testVault, "", strings.ToUpper(name), want{200, false, testVault, ""}},
		{"onto the Registered vault", setup{shared: true}, "", "Payments production", "", want{200, true, testVault, "Payments production"}},
		{"onto the Registered vault, not shared", setup{}, "", "Payments production", "", refused},
		{"a new name", setup{shared: true}, testVault, "", "renamed", want{200, true, testVault, "Payments production"}},
		{"a new name, not shared", setup{}, testVault, "", "renamed", refused},
		{"another registered URI", setup{otherShared: true}, otherVault, "", "", want{200, true, otherVault, "Other"}},
		{"another registered URI, not shared", setup{shared: true}, otherVault, "", "", refused},
		{"an unregistered URI", setup{}, "https://contoso-third.vault.azure.net/", "", "", want{200, true, "https://contoso-third.vault.azure.net/", ""}},

		// On the Registered vault.
		{"nothing moved", setup{on: true, shared: true}, "", "Payments production", "", want{200, false, testVault, "Payments production"}},
		{"nothing moved, no longer shared", setup{on: true}, "", "Payments production", "", want{200, false, testVault, "Payments production"}},
		{"nothing moved, its URI typed", setup{on: true}, testVault, "", "", want{200, false, testVault, "Payments production"}},
		{"nothing moved, its URI typed oddly", setup{on: true}, "https://CONTOSO-payments.vault.azure.net", "", "", want{200, false, testVault, "Payments production"}},
		{"only the name's case, no longer shared", setup{on: true}, "", "Payments production", strings.ToUpper(name), want{200, false, testVault, "Payments production"}},
		{"a new name", setup{on: true, shared: true}, "", "Payments production", "renamed", want{200, true, testVault, "Payments production"}},
		{"a new name, no longer shared", setup{on: true}, "", "Payments production", "renamed", refused},
		{"a new name, its URI typed, no longer shared", setup{on: true}, testVault, "", "renamed", refused},
		{"another Registered vault", setup{on: true, otherShared: true}, "", "Other", "", want{200, true, otherVault, "Other"}},
		{"another Registered vault, not shared", setup{on: true, shared: true}, "", "Other", "", refused},
		{"another Registered vault's URI, not shared", setup{on: true, shared: true}, otherVault, "", "", refused},
		{"an unregistered URI", setup{on: true}, "https://contoso-third.vault.azure.net/", "", "", want{200, true, "https://contoso-third.vault.azure.net/", ""}},
	} {
		from := "unregistered: "
		if tc.setup.on {
			from = "registered: "
		}
		t.Run(from+tc.what, func(t *testing.T) {
			parallel(t)
			o := newBindingsOrg(t)
			h := o.h
			var b api.RotationBinding
			if !tc.setup.on {
				res := o.onHR(o.blake, api.CreateRotationBindingRequest{})
				wantStatus(t, res, http.StatusCreated)
				b = decode[api.RotationBinding](t, res)
			}
			v := o.paymentsVault(selectedTeams(o.payments.Id))
			if tc.setup.on {
				b = o.onVault(v)
			}
			if err := o.rotateNow(b.Id); err != nil {
				t.Fatal(err)
			}
			if !tc.setup.shared {
				o.share(v.Id, selectedTeams(o.ops.Id))
			}
			sharing := selectedTeams()
			if tc.setup.otherShared {
				sharing = selectedTeams(o.payments.Id)
			}
			o.otherRegisteredVault(sharing)
			before, checks, audited := o.hrBinding(), h.keyVault.Checks(), h.lastAuditID()

			req := api.UpdateRotationBindingRequest{KeyVaultSecretName: tc.secret, Schedule: days{Rotation: new(21)}.in(builtinSchedule())}
			if tc.uri != "" {
				req.VaultUri = &tc.uri
			}
			if tc.vault != "" {
				req.RegisteredVaultId = new(o.vaultNamed(tc.vault))
			}
			// Organization admins get what Team owners do.
			if tc.want.status == http.StatusForbidden {
				wantNotAvailable(t, o.putHR(o.avery, b, req))
			}
			res := o.putHR(o.blake, b, req)
			got := o.hrBinding()
			if tc.want.status == http.StatusForbidden {
				wantNotAvailable(t, res)
				if h.keyVault.Checks() != checks || h.lastAuditID() != audited || !got.UpdatedAt.Equal(before.UpdatedAt) || got.RotationQueued {
					t.Errorf("a refusal called the vault, was audited, or was saved: %+v", got)
				}
				return
			}
			wantStatus(t, res, tc.want.status)
			var on *uuid.UUID
			if tc.want.on != "" {
				on = new(o.vaultNamed(tc.want.on))
			}
			if !onID(got, on) || got.VaultUri != tc.want.at || got.Schedule.RotationThresholdDays != 21 || (tc.secret != "" && got.KeyVaultSecretName != tc.secret) {
				t.Errorf("saved %+v at %s as %s", got.RegisteredVault, got.VaultUri, got.KeyVaultSecretName)
			}
			// Only a move is checked, rotated, and no longer verified.
			if moved := h.keyVault.Checks() != checks; moved != tc.want.moves || got.RotationQueued != tc.want.moves || (got.Warning != nil) != tc.want.moves {
				t.Errorf("checked %v, queued %v, warning %v; want each %v", moved, got.RotationQueued, got.Warning, tc.want.moves)
			}
			if !tc.want.moves {
				return
			}
			o.mustRotate()
			if got := o.hrBinding(); got.Warning != nil || got.RotationQueued {
				t.Errorf("after rotating: %+v", got)
			}
			if n := len(h.keyVault.Versions(vaultURI(t, tc.want.at), got.KeyVaultSecretName)); n == 0 {
				t.Error("it rotated elsewhere")
			}
		})
	}
}

// TestMoveChecksWhoseSecretItIs covers moving a binding onto a Registered
// vault at the URI it's at: the Key Vault secret there must still be its
// app registration's, as for any move.
func TestMoveChecksWhoseSecretItIs(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	res := o.onHR(o.blake, api.CreateRotationBindingRequest{})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	v := o.paymentsVault(selectedTeams(o.payments.Id))
	vault := vaultURI(t, testVault)
	move := api.UpdateRotationBindingRequest{RegisteredVaultId: &v.Id}

	h.keyVault.SeedSecret(vault, b.KeyVaultSecretName, map[string]string{azure.TagAppID: o.build.AppId.String()})
	wantError(t, o.putHR(o.blake, b, move), http.StatusConflict, "key_vault_secret_in_use")
	confirmed := move
	confirmed.OverwriteExisting = new(true)
	wantError(t, o.putHR(o.blake, b, confirmed), http.StatusConflict, "key_vault_secret_in_use")
	h.keyVault.SeedSecret(vault, b.KeyVaultSecretName, nil)
	wantError(t, o.putHR(o.blake, b, move), http.StatusConflict, "key_vault_secret_exists")
	if got := o.hrBinding(); got.RegisteredVault != nil {
		t.Fatalf("moved to %+v", got.RegisteredVault)
	}
	wantStatus(t, o.putHR(o.blake, b, confirmed), http.StatusOK)
	if got := o.hrBinding(); !onID(got, &v.Id) {
		t.Errorf("moved to %+v", got.RegisteredVault)
	}

	// Creating one on it is checked too.
	h.keyVault.SeedSecret(vault, "ci", map[string]string{azure.TagAppID: o.hr.AppId.String()})
	wantError(t, o.createBinding(o.blake, o.build, "ci", api.CreateRotationBindingRequest{RegisteredVaultId: &v.Id, KeyVaultSecretName: "ci"}),
		http.StatusConflict, "key_vault_secret_in_use")
	// And one binding writes to a Key Vault secret, registered or not.
	wantError(t, o.createBinding(o.blake, o.build, "ci", api.CreateRotationBindingRequest{
		RegisteredVaultId: &v.Id, KeyVaultSecretName: strings.ToUpper(b.KeyVaultSecretName), OverwriteExisting: new(true),
	}), http.StatusConflict, "key_vault_secret_taken")
}

// TestUnsharedVaultKeepsRotating covers a vault unshared from a Team: the
// binding the Team has there keeps rotating, on schedule and forced, and its
// settings may change, but it can't move there, or be joined by another.
func TestUnsharedVaultKeepsRotating(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	v := o.paymentsVault(selectedTeams(o.payments.Id))
	b := o.onVault(v)
	o.share(v.Id, selectedTeams(o.ops.Id))

	if err := o.rotateNow(b.Id); err != nil {
		t.Fatal(err)
	}
	wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/rotate", nil), http.StatusAccepted)
	o.mustRotate()
	if n := len(h.keyVault.Versions(vaultURI(t, testVault), b.KeyVaultSecretName)); n != 2 {
		t.Errorf("%d versions written since it was unshared, want 2", n)
	}
	// Due by its threshold, rather than asked for.
	h.exec(`UPDATE binding_client_secrets SET end_at = now() + interval '1 day' WHERE binding_id = $1 AND role = 'current'`, b.Id)
	if out, err := h.rotator.Rotate(t.Context(), b.Id); err != nil || out == bindings.OutcomeSkipped {
		t.Errorf("due, it's %s, %v", out, err)
	}

	checks := h.keyVault.Checks()
	wantStatus(t, o.putHR(o.blake, b, api.UpdateRotationBindingRequest{RegisteredVaultId: &v.Id, ExtraRecipients: &api.ExtraRecipients{"oncall@contoso.example"}}), http.StatusOK)
	wantNotAvailable(t, o.putHR(o.blake, b, api.UpdateRotationBindingRequest{RegisteredVaultId: &v.Id, KeyVaultSecretName: "moved"}))
	wantNotAvailable(t, o.createBinding(o.blake, o.build, "ci", api.CreateRotationBindingRequest{RegisteredVaultId: &v.Id}))
	if h.keyVault.Checks() != checks {
		t.Error("a refusal, or an edit that moves nothing, called the vault")
	}
	if got := o.hrBinding(); !onID(got, &v.Id) || got.RotationQueued || len(got.ExtraRecipients) != 1 {
		t.Errorf("edited to %+v", got)
	}
}

// TestVaultChangedWhileBinding covers what becomes of the vault while
// Lookout pre-checks it, outside any transaction: no binding is saved on a
// vault that isn't shared with the Team any more, or with a connection that
// nothing checked.
func TestVaultChangedWhileBinding(t *testing.T) {
	t.Parallel()
	type vaults struct {
		o        *bindingsOrg
		payments api.RegisteredVault
	}
	unshare := func(v vaults) { v.o.share(v.payments.Id, selectedTeams(v.o.ops.Id)) }
	remove := func(v vaults) { v.o.removeVault(v.payments) }
	register := func(sharing func(o *bindingsOrg) api.SetRegisteredVaultSharing) func(v vaults) {
		return func(v vaults) { v.o.otherRegisteredVault(sharing(v.o)) }
	}
	withPayments := func(o *bindingsOrg) api.SetRegisteredVaultSharing { return selectedTeams(o.payments.Id) }
	withNobody := func(*bindingsOrg) api.SetRegisteredVaultSharing { return selectedTeams() }
	const changed = "How Lookout reaches this vault changed while Lookout was checking it, so nothing was saved. Check the vault, and save again."
	for _, tc := range []struct {
		what string
		// id names "Payments production" by its ID, rather than uri.
		id      bool
		uri     string
		during  func(v vaults)
		status  int
		code    string
		message string
	}{
		{"unshared", true, "", unshare, 403, "vault_not_available", ""},
		{"unshared, its URI typed", false, testVault, unshare, 403, "vault_not_available", ""},
		{"removed", true, "", remove, 403, "vault_not_available", ""},
		// The vault URI now means an unregistered vault, which another
		// connection reaches.
		{"removed, its URI typed", false, testVault, remove, 409, "binding_changed", changed},
		{"registered again, its URI typed", false, testVault, func(v vaults) {
			remove(v)
			v.o.paymentsVault(selectedTeams(v.o.payments.Id))
		}, 409, "binding_changed", changed},
		{"registered again, by its old ID", true, "", func(v vaults) {
			remove(v)
			v.o.paymentsVault(selectedTeams(v.o.payments.Id))
		}, 403, "vault_not_available", ""},
		{"registered", false, otherVault, register(withPayments), 409, "binding_changed", changed},
		{"registered for nobody", false, otherVault, register(withNobody), 403, "vault_not_available", ""},
	} {
		for _, update := range []bool{false, true} {
			what := "create: "
			if update {
				what = "move: "
			}
			t.Run(what+tc.what, func(t *testing.T) {
				parallel(t)
				o := newBindingsOrg(t)
				h := o.h
				v := vaults{o, o.paymentsVault(selectedTeams(o.payments.Id))}
				var b api.RotationBinding
				if update {
					// It starts on a third vault, so moves to either.
					res := o.onHR(o.blake, api.CreateRotationBindingRequest{VaultUri: new("https://contoso-third.vault.azure.net/")})
					wantStatus(t, res, http.StatusCreated)
					b = decode[api.RotationBinding](t, res)
				}
				var uri *string
				var id *uuid.UUID
				if tc.id {
					id = &v.payments.Id
				} else {
					uri = &tc.uri
				}
				ran := false
				h.hooks.afterCheck = func() { h.hooks.afterCheck = nil; ran = true; tc.during(v) }
				var res *response
				if update {
					res = o.putHR(o.blake, b, api.UpdateRotationBindingRequest{VaultUri: uri, RegisteredVaultId: id})
				} else {
					res = o.onHR(o.blake, api.CreateRotationBindingRequest{VaultUri: uri, RegisteredVaultId: id})
				}
				if !ran {
					t.Fatal("the vault wasn't checked")
				}
				if tc.code == "vault_not_available" {
					wantNotAvailable(t, res)
				} else {
					wantError(t, res, tc.status, tc.code)
					if msg := decode[api.Error](t, res).Message; msg != tc.message {
						t.Errorf("message = %q", msg)
					}
				}
				if !update {
					if n := h.count(`SELECT count(*) FROM rotation_bindings`); n != 0 {
						t.Error("a binding was saved")
					}
					return
				}
				if got := o.hrBinding(); got.VaultUri != b.VaultUri || got.RegisteredVault != nil || got.RotationQueued || !got.UpdatedAt.Equal(b.UpdatedAt) {
					t.Errorf("the move was saved: %+v", got)
				}
			})
		}
	}
}

// TestBindingMovedWhileMoving covers a binding that someone else moves while
// an edit of it is checked.
func TestBindingMovedWhileMoving(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	res := o.onHR(o.blake, api.CreateRotationBindingRequest{})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	v := o.paymentsVault(selectedTeams(o.payments.Id))

	// An edit that moves nothing, from before it was moved onto the
	// Registered vault: its vault URI is still that vault's, so it stays
	// there.
	wantStatus(t, o.putHR(o.avery, b, api.UpdateRotationBindingRequest{RegisteredVaultId: &v.Id}), http.StatusOK)
	wantStatus(t, o.putHR(o.blake, b, api.UpdateRotationBindingRequest{VaultUri: new(testVault), Schedule: days{Rotation: new(21)}.in(b.Schedule)}), http.StatusOK)
	if got := o.hrBinding(); !onID(got, &v.Id) {
		t.Errorf("an edit that moved nothing took it off its vault: %+v", got.RegisteredVault)
	}

	// Someone else moves it there first: it isn't moved again.
	other := o.otherRegisteredVault(selectedTeams(o.payments.Id))
	toOther := api.UpdateRotationBindingRequest{RegisteredVaultId: &other.Id}
	h.hooks.afterCheck = func() {
		h.hooks.afterCheck = nil
		wantStatus(t, o.putHR(o.avery, b, toOther), http.StatusOK)
	}
	before := h.lastAuditID()
	wantStatus(t, o.putHR(o.blake, b, toOther), http.StatusOK)
	var queued []bool
	for _, e := range h.auditEntriesAfter(before) {
		queued = append(queued, strings.Contains(string(e.details), `"rotationQueued": true`))
	}
	if !slices.Equal(queued, []bool{true, false}) {
		t.Errorf("moved %v, want it moved once", queued)
	}

	// Someone moves it under an edit that moves nothing, so wasn't checked.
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
	go func() { done <- o.putHR(o.blake, b, toOther) }()
	o.waitForLock(process)
	if _, err := tx.Exec(t.Context(), `UPDATE rotation_bindings SET vault_uri = $2, registered_vault_id = $3 WHERE id = $1`, b.Id, testVault, v.Id); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	res = <-done
	wantError(t, res, http.StatusConflict, "binding_changed")
	if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "Someone changed this Rotation binding's vault") {
		t.Errorf("message = %q", msg)
	}
	if got := o.hrBinding(); !onID(got, &v.Id) {
		t.Errorf("it's on %+v", got.RegisteredVault)
	}
}

// TestVaultConnectionChangedWhileBinding covers a vault whose connection
// changes while Lookout checks it with the old one. The new one passed a
// check of its own, so the binding is saved, but not as verified: its first
// rotation writes with the new one.
func TestVaultConnectionChangedWhileBinding(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	vault := vaultURI(t, testVault)
	v := o.paymentsVault(selectedTeams(o.payments.Id))
	// The vault is in whichever Entra tenant its connection is: it accepts
	// no other.
	h.keyVault.SetVaultTenant(vault.Name, o.contoso)
	to := func(tenant uuid.UUID) {
		h.hooks.afterCheck = func() {
			h.hooks.afterCheck = nil
			h.keyVault.SetVaultTenant(vault.Name, tenant)
			wantStatus(t, o.updateVault(v.Id, api.UpdateRegisteredVaultRequest{Connection: entraRef(tenant)}), http.StatusOK)
		}
	}
	unverified := func(what string) api.RotationBinding {
		t.Helper()
		b := o.hrBinding()
		if b.Warning == nil || !strings.Contains(*b.Warning, "hasn't written to this Key Vault secret yet") {
			t.Errorf("%s: warning = %v", what, b.Warning)
		}
		return b
	}
	verified := func(what string) {
		t.Helper()
		if w := o.hrBinding().Warning; w != nil {
			t.Errorf("%s: warning = %q", what, *w)
		}
	}

	to(o.fabr)
	wantStatus(t, o.onHR(o.blake, api.CreateRotationBindingRequest{RegisteredVaultId: &v.Id}), http.StatusCreated)
	b := unverified("created")
	if err := o.rotateNow(b.Id); err != nil {
		t.Fatal(err)
	}
	verified("rotated with the new connection")

	// And moved, though it was verified where it was.
	to(o.contoso)
	wantStatus(t, o.putHR(o.blake, b, api.UpdateRotationBindingRequest{RegisteredVaultId: &v.Id, KeyVaultSecretName: "moved"}), http.StatusOK)
	unverified("moved")
	o.mustRotate()
	verified("rotated with the newest connection")
}

// TestVaultSuffixNoLongerAllowed covers a Registered vault under a DNS
// suffix the deployment no longer allows: nothing new goes there, and no
// vault is called, but a binding there may still be edited.
func TestVaultSuffixNoLongerAllowed(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	const uri = "https://contoso-cn.vault.azure.cn/"
	gone := o.registerVault("Elsewhere", uri, o.contoso)
	h.exec(`UPDATE registered_vaults SET shared_with_all_teams = true WHERE id = $1`, gone)
	checks := h.keyVault.Checks()
	res := o.onHR(o.blake, api.CreateRotationBindingRequest{RegisteredVaultId: &gone})
	wantError(t, res, http.StatusBadRequest, "invalid_vault_uri")
	if msg := decode[api.Error](t, res).Message; msg != "Lookout no longer allows this vault's URI. Ask whoever runs Lookout to check LOOKOUT_KEY_VAULT_EXTRA_SUFFIXES, or choose another vault." {
		t.Errorf("message = %q", msg)
	}
	res = o.onHR(o.blake, api.CreateRotationBindingRequest{})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	h.exec(`UPDATE rotation_bindings SET registered_vault_id = $2, vault_uri = $3 WHERE id = $1`, b.Id, gone, uri)
	wantStatus(t, o.putHR(o.blake, b, api.UpdateRotationBindingRequest{RegisteredVaultId: &gone, Schedule: days{Rotation: new(21)}.in(b.Schedule)}), http.StatusOK)
	if h.keyVault.Checks() != checks+1 {
		t.Errorf("%d vault calls, want only the unregistered one's", h.keyVault.Checks()-checks)
	}
}

// TestBindingVaultAudit covers what the audit log says of a binding's
// Registered vault, which its Team sees: its ID and name, and never its
// connection.
func TestBindingVaultAudit(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	v := o.paymentsVault(selectedTeams(o.payments.Id))
	b := o.onVault(v)
	wantStatus(t, o.putHR(o.blake, b, api.UpdateRotationBindingRequest{VaultUri: new(otherVault)}), http.StatusOK)
	wantStatus(t, o.putHR(o.blake, b, api.UpdateRotationBindingRequest{RegisteredVaultId: &v.Id}), http.StatusOK)

	res := h.get(o.blake.Client, teamPath("contoso", o.payments.Id)+"/activity?limit=100")
	wantStatus(t, res, http.StatusOK)
	var got []api.AuditEntry
	for _, e := range decode[api.AuditPage](t, res).Entries {
		if e.Action == string(audit.BindingCreated) || e.Action == string(audit.BindingUpdated) {
			got = append(got, e)
		}
	}
	if len(got) != 3 {
		t.Fatalf("%d entries", len(got))
	}
	names := func(d map[string]any) bool {
		return d["registeredVaultId"] == v.Id.String() && d["registeredVault"] == v.Name && d["vaultUri"] == testVault
	}
	none := func(d map[string]any) bool {
		id, hasID := d["registeredVaultId"]
		name, hasName := d["registeredVault"]
		return hasID && hasName && id == nil && name == nil && d["vaultUri"] == otherVault
	}
	if d := got[2].Details; !names(d) {
		t.Errorf("created: %v", d)
	}
	for i, want := range []struct{ from, to func(map[string]any) bool }{{none, names}, {names, none}} {
		from, _ := got[i].Details["from"].(map[string]any)
		to, _ := got[i].Details["to"].(map[string]any)
		if !want.from(from) || !want.to(to) {
			t.Errorf("updated from %v to %v", from, to)
		}
	}
	for _, leak := range []string{contosoSeed.ClientID.String(), o.contoso.String(), o.tenantName(o.contoso) + "'s", "onnection"} {
		for _, e := range got {
			if text := fmt.Sprint(e.Details); strings.Contains(text, leak) {
				t.Errorf("%s leaks the connection, %q: %s", e.Action, leak, text)
			}
		}
	}
}

// TestTeamKeyVaults covers which Registered vaults a Team sees, and who sees
// them.
func TestTeamKeyVaults(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	list := func(br *browser, team uuid.UUID) *response {
		t.Helper()
		return h.get(br.Client, teamPath("contoso", team)+"/key-vaults")
	}
	names := func(br *browser, team uuid.UUID) []string {
		t.Helper()
		res := list(br, team)
		wantStatus(t, res, http.StatusOK)
		out := []string{}
		for _, v := range decode[api.TeamKeyVaultList](t, res).Vaults {
			if v.AllTeams {
				v.Name += " (All Teams)"
			}
			out = append(out, v.Name)
		}
		return out
	}
	want := func(what string, team uuid.UUID, want ...string) {
		t.Helper()
		if got := names(o.avery, team); !slices.Equal(got, want) && len(got)+len(want) > 0 {
			t.Errorf("%s: %v, want %v", what, got, want)
		}
	}
	if body := string(list(o.blake, o.payments.Id).Body); strings.TrimSpace(body) != `{"defaultVault":null,"unregisteredVaultsAllowed":true,"vaultLocked":false,"vaults":[]}` {
		t.Errorf("with none shared: %s", body)
	}
	v := o.paymentsVault(selectedTeams(o.payments.Id))
	other := o.otherRegisteredVault(allTeams())
	o.elsewhere("https://contoso-elsewhere.vault.azure.net/")
	want("Payments", o.payments.Id, "Other (All Teams)", "Payments production")
	want("Operations", o.ops.Id, "Other (All Teams)")

	res := list(o.blake, o.payments.Id)
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.TeamKeyVaultList](t, res).Vaults; got[0] != (api.TeamKeyVault{Id: other.Id, Name: "Other", VaultUri: otherVault, AllTeams: true}) ||
		got[1] != (api.TeamKeyVault{Id: v.Id, Name: "Payments production", VaultUri: testVault}) {
		t.Errorf("listed %+v", got)
	}
	for _, leak := range []string{o.contoso.String(), contosoSeed.ClientID.String(), o.tenantName(o.contoso), "onnection", "Operations", "Theirs"} {
		if strings.Contains(string(res.Body), leak) {
			t.Errorf("the list says %q: %s", leak, res.Body)
		}
	}

	// What All Teams remembers shares with nobody once it's off.
	o.share(other.Id, selectedTeams(o.ops.Id))
	want("Payments, after All Teams", o.payments.Id, "Payments production")
	o.share(v.Id, allTeams())
	want("Operations, with All Teams", o.ops.Id, "Other", "Payments production (All Teams)")
	o.share(v.Id, selectedTeams(o.ops.Id))
	want("Payments, with All Teams off again", o.payments.Id)

	// Its Team members and Organization admins, and nobody else.
	res = list(o.dana, o.payments.Id)
	wantError(t, res, http.StatusForbidden, "team_member_required")
	if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "Key Vaults shared with it") {
		t.Errorf("message = %q", msg)
	}
	o.addDana()
	wantStatus(t, list(o.dana, o.payments.Id), http.StatusOK)
	wantError(t, list(o.avery, uuid.New()), http.StatusNotFound, "team_not_found")
	wantError(t, list(o.blake, uuid.New()), http.StatusNotFound, "team_not_found")

	// The service decides on its own, whatever the routes let through.
	m := tenancy.Membership{OrgID: uuid.New(), AccountID: o.avery.accountID, Role: tenancy.RoleAdmin}
	if _, err := h.keyVaults.SharedWith(t.Context(), m, o.payments.Id); err == nil {
		t.Error("an admin of another Organization listed the Team's vaults")
	}
}

// queryHook runs do just before the query that sqlc calls name, once.
type queryHook struct {
	name string
	do   func()
}

func (q *queryHook) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	if do := q.do; do != nil && strings.HasPrefix(d.SQL, "-- name: "+q.name+" ") {
		q.do = nil
		do()
	}
	return ctx
}

func (*queryHook) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// TestVaultRemovedBeforeCheck covers a vault removed once Lookout has found
// it's shared with the Team, and before it reads the vault's connection: no
// vault is called, by any connection.
func TestVaultRemovedBeforeCheck(t *testing.T) {
	t.Parallel()
	for _, update := range []bool{false, true} {
		for _, typed := range []bool{false, true} {
			t.Run(fmt.Sprintf("update %v, typed %v", update, typed), func(t *testing.T) {
				parallel(t)
				o := newBindingsOrg(t)
				h := o.h
				hook := &queryHook{name: "GetRegisteredVaultConnection"}
				cfg := h.pool.Config()
				cfg.MaxConns, cfg.ConnConfig.Tracer = 4, hook
				pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(pool.Close)
				svc := bindings.New(pool, h.keys, h.keyVault, h.jobs, nil, nil)

				res := o.onHR(o.blake, api.CreateRotationBindingRequest{VaultUri: new(otherVault)})
				wantStatus(t, res, http.StatusCreated)
				b := decode[api.RotationBinding](t, res)
				v := o.paymentsVault(selectedTeams(o.payments.Id))
				set := bindings.Settings{RegisteredVaultID: &v.Id, KeyVaultSecretName: "moved"}
				if typed {
					set.RegisteredVaultID, set.VaultURI = nil, new(testVault)
				}
				m := tenancy.Membership{OrgID: o.orgID, AccountID: o.blake.accountID, Role: tenancy.RoleMember}
				removed, checks := false, 0
				hook.do = func() { removed = true; o.removeVault(v); checks = h.keyVault.Checks() }
				if update {
					_, err = svc.Update(t.Context(), m, o.hr.Id, b.Id, set)
				} else {
					_, err = svc.Create(t.Context(), m, o.build.Id, bindings.NewBinding{
						Settings: set, ClientSecretID: o.build.ClientSecrets[0].Id, AdoptCurrentValue: true,
					})
				}
				if !removed {
					t.Fatal("the vault's connection wasn't read")
				}
				no, isNo := errors.AsType[*bindings.VaultNotAvailableError](err)
				if typed != errors.Is(err, bindings.ErrVaultChanged) || typed == isNo || (isNo && no.Team != "Payments") {
					t.Errorf("failed with %v", err)
				}
				if h.keyVault.Checks() != checks || h.count(`SELECT count(*) FROM rotation_bindings`) != 1 || h.count(`SELECT count(*) FROM rotation_bindings WHERE vault_uri = $1`, otherVault) != 1 {
					t.Error("a vault was called, or something saved")
				}
			})
		}
	}
}
