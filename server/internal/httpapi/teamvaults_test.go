package httpapi_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
)

// A Team's default Key Vault (#336, slice 4): where a new Rotation binding
// of the Team starts, not inherited. Locked, it holds new and moved
// bindings only (D2), and it goes, with its Lock, when the vault is no
// longer one the Team may use (D8).

// setTeamVault saves a Team's default Key Vault, and nothing else, over the
// version there is.
func (o *bindingsOrg) setTeamVault(b *browser, teamID uuid.UUID, vault *api.SetTeamDefaultVault, locked bool) *response {
	o.h.t.Helper()
	return o.h.call(b, http.MethodPut, teamDefaultsPath(teamID), api.SetTeamRotationDefaultsRequest{
		Own: api.TeamDefaultValues{}, Vault: vault, VaultLocked: &locked, Version: o.h.teamDefaultsVersion(teamID),
	})
}

func byID(id uuid.UUID) *api.SetTeamDefaultVault {
	return &api.SetTeamDefaultVault{RegisteredVaultId: &id}
}

func byURI(uri string) *api.SetTeamDefaultVault { return &api.SetTeamDefaultVault{VaultUri: &uri} }

// wantTeamVault checks a Team's default Key Vault: the Registered vault
// named registered, or, if that's "", the vault URI uri, or none if both
// are "".
func wantTeamVault(t *testing.T, what string, got *api.TeamDefaultVault, registered, uri string) {
	t.Helper()
	switch {
	case registered == "" && uri == "":
		if got != nil {
			t.Errorf("%s: default vault %+v, want none", what, *got)
		}
	case got == nil:
		t.Errorf("%s: no default vault, want %s%s", what, registered, uri)
	case registered != "" && (got.RegisteredVault == nil || got.RegisteredVault.Name != registered):
		t.Errorf("%s: default vault %+v, want the Registered vault %s", what, *got, registered)
	case registered == "" && (got.RegisteredVault != nil || got.VaultUri != uri):
		t.Errorf("%s: default vault %+v, want the vault URI %s", what, *got, uri)
	}
}

// teamVaults is the Key Vault list a Team's binding dialog loads.
func (o *bindingsOrg) teamVaults(b *browser, teamID uuid.UUID) api.TeamKeyVaultList {
	o.h.t.Helper()
	res := o.h.get(b.Client, teamPath("contoso", teamID)+"/key-vaults")
	wantStatus(o.h.t, res, http.StatusOK)
	return decode[api.TeamKeyVaultList](o.h.t, res)
}

// TestTeamDefaultVault covers choosing a Team's default Key Vault: a
// Registered vault shared with the Team, whoever chooses it, or a vault URI
// where the Organization allows those, which is the Registered vault if one
// is there. Anything else is refused as a binding's vault is, and a Lock
// needs a vault. The Team's members see it with the vaults they may choose
// from, and each change is audited.
func TestTeamDefaultVault(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	v := o.paymentsVault(selectedTeams(o.payments.Id))
	other := o.otherRegisteredVault(selectedTeams(o.ops.Id))
	theirs := o.elsewhere("https://fabrikam-theirs.vault.azure.net/")

	// What the Team may not bind to, it may not make its default.
	wantError(t, o.setTeamVault(o.blake, o.payments.Id, byID(other.Id), false), http.StatusForbidden, "vault_not_available")
	wantError(t, o.setTeamVault(o.avery, o.payments.Id, byID(other.Id), false), http.StatusForbidden, "vault_not_available")
	wantError(t, o.setTeamVault(o.blake, o.payments.Id, byURI(otherVault), false), http.StatusForbidden, "vault_not_available")
	wantError(t, o.setTeamVault(o.blake, o.payments.Id, byID(theirs), false), http.StatusForbidden, "vault_not_available")
	wantError(t, o.setTeamVault(o.blake, o.payments.Id, byURI("https://contoso.example.com/"), false), http.StatusBadRequest, "invalid_vault_uri")
	wantError(t, o.setTeamVault(o.blake, o.payments.Id, &api.SetTeamDefaultVault{}, false), http.StatusBadRequest, "invalid_vault")
	res := o.setTeamVault(o.blake, o.payments.Id, nil, true)
	wantStatus(t, res, http.StatusUnprocessableEntity)
	if e := decode[api.ValidationError](t, res); len(e.Violations) != 1 || e.Violations[0].Field != "vault" || e.Violations[0].Rule != api.LockNeedsValue {
		t.Errorf("a Lock of no vault = %+v", e)
	}
	if n := h.teamDefaultsVersion(o.payments.Id); n != 0 {
		t.Errorf("a refused vault saved version %d", n)
	}

	// A Registered vault shared with the Team.
	res = o.setTeamVault(o.blake, o.payments.Id, byID(v.Id), true)
	wantStatus(t, res, http.StatusOK)
	got := decode[api.TeamRotationDefaults](t, res)
	wantTeamVault(t, "saved", got.Vault, "Payments production", "")
	if !got.VaultLocked || got.Vault.VaultUri != testVault {
		t.Errorf("saved = %+v", got)
	}
	o.addDana()
	list := o.teamVaults(o.dana, o.payments.Id)
	wantTeamVault(t, "the Team's Key Vault list", list.DefaultVault, "Payments production", "")
	if !list.VaultLocked {
		t.Error("the Team's Key Vault list doesn't say the default is Locked")
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'team.rotation_defaults_changed' AND team_id = $1
		AND details->'to'->'vault' = jsonb_build_object('registeredVaultId', $2::text, 'name', 'Payments production', 'vaultUri', $3::text)
		AND details->'to'->'vaultLocked' = 'true' AND NOT details->'from' ? 'vault'`, o.payments.Id, v.Id, testVault); n != 1 {
		t.Errorf("%d entries record the default vault", n)
	}
	// The vault's page says whose default it is.
	if got := o.vaultDetail(v.Id).TeamDefaults; len(got) != 1 || got[0].TeamId != o.payments.Id || got[0].Team != "Payments" || !got[0].Locked {
		t.Errorf("the vault's Team defaults = %+v", got)
	}

	// Its URI means it, the Registered vault, and saving the same again
	// records nothing.
	before := h.teamDefaultsVersion(o.payments.Id)
	wantStatus(t, o.setTeamVault(o.blake, o.payments.Id, byURI(strings.ToUpper(testVault)), true), http.StatusOK)
	if n := h.teamDefaultsVersion(o.payments.Id); n != before {
		t.Errorf("the same vault by its URI made version %d", n)
	}

	// An unregistered vault, where the Organization allows those.
	res = o.setTeamVault(o.avery, o.payments.Id, byURI("https://contoso-unregistered.vault.azure.net"), false)
	wantStatus(t, res, http.StatusOK)
	got = decode[api.TeamRotationDefaults](t, res)
	wantTeamVault(t, "an unregistered vault", got.Vault, "", "https://contoso-unregistered.vault.azure.net/")
	if got.VaultLocked {
		t.Error("the Lock stayed")
	}
	o.set(api.UnregisteredVaultsRegisteredOnly, nil)
	wantError(t, o.setTeamVault(o.blake, o.payments.Id, byURI("https://contoso-elsewhere.vault.azure.net/"), false),
		http.StatusForbidden, "unregistered_vaults_not_allowed")

	// None.
	res = o.setTeamVault(o.blake, o.payments.Id, nil, false)
	wantStatus(t, res, http.StatusOK)
	wantTeamVault(t, "none", decode[api.TeamRotationDefaults](t, res).Vault, "", "")
	if list := o.teamVaults(o.blake, o.payments.Id); list.DefaultVault != nil || list.VaultLocked {
		t.Errorf("the Team's Key Vault list with no default = %+v, %t", list.DefaultVault, list.VaultLocked)
	}
}

// TestTeamVaultLockHoldsNewAndMovedBindings covers a Locked default Key
// Vault: a new binding of the Team must use it, and so must one that moves
// to another vault, whoever asks; one already elsewhere stays, and may be
// edited, even given another Key Vault secret name, where it is (D2).
func TestTeamVaultLockHoldsNewAndMovedBindings(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	v := o.paymentsVault(selectedTeams(o.payments.Id))
	// Before the Lock, hr-portal goes on an unregistered vault.
	res := o.onHR(o.blake, api.CreateRotationBindingRequest{VaultUri: new(otherVault)})
	wantStatus(t, res, http.StatusCreated)
	hr := decode[api.RotationBinding](t, res)

	wantStatus(t, o.setTeamVault(o.blake, o.payments.Id, byID(v.Id), true), http.StatusOK)

	// It stays where it is, and may be edited there.
	wantStatus(t, o.putHR(o.blake, hr, api.UpdateRotationBindingRequest{VaultUri: new(otherVault),
		ExtraRecipients: &api.ExtraRecipients{"oncall@contoso.example"}}), http.StatusOK)
	renamed := hr.KeyVaultSecretName + "-renamed"
	res = o.putHR(o.blake, hr, api.UpdateRotationBindingRequest{VaultUri: new(otherVault), KeyVaultSecretName: renamed})
	wantStatus(t, res, http.StatusOK)
	hr = decode[api.RotationBinding](t, res)

	// Moving it, or creating one, elsewhere is refused, naming the vault,
	// before Lookout calls any vault; an Organization admin is held too.
	calls := len(h.keyVault.Calls())
	for _, b := range []*browser{o.blake, o.avery} {
		res = o.putHR(b, hr, api.UpdateRotationBindingRequest{VaultUri: new("https://contoso-third.vault.azure.net/")})
		wantError(t, res, http.StatusConflict, "vault_locked_by_team")
	}
	if e := decode[api.Error](t, res); e.Message != "The Payments Team's defaults Lock the Key Vault to Payments production: every new or moved Rotation binding of the Team writes there. Choose it, or ask a Team owner to unlock it on the Team's Defaults tab." {
		t.Errorf("the refusal says %q", e.Message)
	}
	res = o.createBinding(o.blake, o.build, "ci", api.CreateRotationBindingRequest{VaultUri: new(otherVault), AdoptCurrentValue: new(true)})
	wantError(t, res, http.StatusConflict, "vault_locked_by_team")
	if n := len(h.keyVault.Calls()) - calls; n != 0 {
		t.Errorf("a refused vault was called %d times", n)
	}

	// The Locked vault is fine, new or moved.
	wantStatus(t, o.createBinding(o.blake, o.build, "ci", api.CreateRotationBindingRequest{RegisteredVaultId: &v.Id, AdoptCurrentValue: new(true)}),
		http.StatusCreated)
	res = o.putHR(o.blake, hr, api.UpdateRotationBindingRequest{RegisteredVaultId: &v.Id})
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.RotationBinding](t, res); got.RegisteredVault == nil || got.RegisteredVault.Id != v.Id {
		t.Errorf("moved to %+v", got.RegisteredVault)
	}

	// A Lock to a vault URI holds the same.
	wantStatus(t, o.setTeamVault(o.blake, o.payments.Id, byURI("https://contoso-third.vault.azure.net/"), true), http.StatusOK)
	wantError(t, o.putHR(o.blake, o.hrBinding(), api.UpdateRotationBindingRequest{VaultUri: new(otherVault)}),
		http.StatusConflict, "vault_locked_by_team")
	wantStatus(t, o.putHR(o.blake, o.hrBinding(), api.UpdateRotationBindingRequest{VaultUri: new("https://contoso-third.vault.azure.net/")}),
		http.StatusOK)
}

// TestRemovingTeamDefaultVault covers removing a Registered vault that's a
// Team's Locked default (D8). The foreign key refuses removing it while the
// default names it, so removing it clears the default and its Lock first,
// in the same transaction, and audits that in the Team's Activity.
func TestRemovingTeamDefaultVault(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	v := o.paymentsVault(allTeams())
	wantStatus(t, o.setTeamVault(o.blake, o.payments.Id, byID(v.Id), true), http.StatusOK)
	version := h.teamDefaultsVersion(o.payments.Id)

	// Without the clearing, the database refuses it.
	_, err := h.pool.Exec(t.Context(), `DELETE FROM registered_vaults WHERE id = $1`, v.Id)
	if err == nil || !strings.Contains(err.Error(), "team_rotation_defaults_registered_vault_id_organization_id_fkey") {
		t.Fatalf("removing a Team's default vault without clearing it: %v", err)
	}

	o.removeVault(v)
	got := o.teamDefaults(o.blake, o.payments.Id)
	if got.Vault != nil || got.VaultLocked || got.Version != version+1 {
		t.Errorf("after removing it, the Team's default = %+v, Locked %t, version %d", got.Vault, got.VaultLocked, got.Version)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'team.rotation_defaults_cleared' AND team_id = $1
		AND acting_role = 'organization_admin' AND details->>'reason' = 'vault_removed' AND details->'vaultLocked' = 'true'
		AND details->'clearedVault' = jsonb_build_object('registeredVaultId', $2::text, 'name', 'Payments production', 'vaultUri', $3::text)`,
		o.payments.Id, v.Id, testVault); n != 1 {
		t.Errorf("%d entries record the default the removal cleared", n)
	}
	res := h.get(o.blake.Client, teamPath("contoso", o.payments.Id)+"/activity")
	wantStatus(t, res, http.StatusOK)
	found := false
	for _, e := range decode[api.AuditPage](t, res).Entries {
		found = found || e.Action == "team.rotation_defaults_cleared"
	}
	if !found {
		t.Error("the Team's Activity doesn't show the cleared default")
	}
	// Another Team's defaults, and its own values, stay.
	if n := h.count(`SELECT count(*) FROM team_rotation_defaults WHERE registered_vault_id IS NOT NULL OR vault_uri IS NOT NULL`); n != 0 {
		t.Errorf("%d default vaults left", n)
	}
}

// TestUnsharingTeamDefaultVault covers a Team's default Key Vault no longer
// being shared with it, by unselecting it or by All Teams ending: the
// default goes, with its Lock, audited (D8). A Team it's still shared with
// keeps it.
func TestUnsharingTeamDefaultVault(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	v := o.paymentsVault(allTeams())
	wantStatus(t, o.setTeamVault(o.blake, o.payments.Id, byID(v.Id), true), http.StatusOK)
	wantStatus(t, o.setTeamVault(o.dana, o.ops.Id, byID(v.Id), false), http.StatusOK)

	// All Teams ends, and only Operations is selected.
	o.share(v.Id, selectedTeams(o.ops.Id))
	if got := o.teamDefaults(o.blake, o.payments.Id); got.Vault != nil || got.VaultLocked {
		t.Errorf("Payments, which lost it, keeps %+v", got.Vault)
	}
	wantTeamVault(t, "Operations, which keeps it", o.teamDefaults(o.dana, o.ops.Id).Vault, "Payments production", "")
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'team.rotation_defaults_cleared' AND team_id = $1
		AND details->>'reason' = 'vault_unshared' AND details->'vaultLocked' = 'true'`, o.payments.Id); n != 1 {
		t.Errorf("%d entries record Payments' cleared default", n)
	}

	// Unselected.
	o.share(v.Id, selectedTeams())
	if got := o.teamDefaults(o.dana, o.ops.Id); got.Vault != nil {
		t.Errorf("Operations keeps %+v", got.Vault)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'team.rotation_defaults_cleared' AND details->>'reason' = 'vault_unshared'`); n != 2 {
		t.Errorf("%d entries for cleared defaults, want 2", n)
	}
}

// TestTeamDefaultVaultURIFollowsTheVaults covers a default that's a vault
// URI. Registering a vault there that's shared with the Team makes the
// default that Registered vault; one that isn't clears it. And allowing
// only Registered vaults clears it too, with its Lock, audited.
func TestTeamDefaultVaultURIFollowsTheVaults(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	wantStatus(t, o.setTeamVault(o.blake, o.payments.Id, byURI(testVault), true), http.StatusOK)
	wantStatus(t, o.setTeamVault(o.dana, o.ops.Id, byURI(testVault), false), http.StatusOK)
	wantStatus(t, o.setTeamVault(o.avery, o.payments.Id, byURI(otherVault), true), http.StatusOK)

	// The setting for unregistered vaults lists them, for its dialogs to say
	// what a change clears.
	got := h.keyVaultSettings(o.avery, "contoso").TeamDefaultVaultUris
	if want := []api.TeamDefaultVaultUri{
		{TeamId: o.ops.Id, Team: "Operations", VaultUri: testVault},
		{TeamId: o.payments.Id, Team: "Payments", VaultUri: otherVault, Locked: true},
	}; !slices.Equal(got, want) {
		t.Errorf("the Teams' default vault URIs = %+v, want %+v", got, want)
	}

	// Registered at testVault, shared with Operations only.
	opsBefore := h.teamDefaultsVersion(o.ops.Id)
	registered := o.paymentsVault(selectedTeams(o.ops.Id))
	ops := o.teamDefaults(o.dana, o.ops.Id)
	wantTeamVault(t, "Operations, which it's shared with", ops.Vault, "Payments production", "")
	// That changed Operations' defaults, so it's audited in its Activity,
	// and the Organization admin who registered it changed them last.
	if ops.UpdatedBy == nil || ops.UpdatedBy.Id != o.avery.accountID || ops.Version != opsBefore+1 {
		t.Errorf("Operations' defaults were last changed by %+v, at version %d", ops.UpdatedBy, ops.Version)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'team.rotation_defaults_changed' AND team_id = $1
		AND acting_role = 'organization_admin' AND actor_account_id = $2 AND details->>'reason' = 'vault_registered'
		AND details->'from'->'vault' = jsonb_build_object('vaultUri', $3::text)
		AND details->'to'->'vault' = jsonb_build_object('registeredVaultId', $4::text, 'name', 'Payments production', 'vaultUri', $3::text)`,
		o.ops.Id, o.avery.accountID, testVault, registered.Id); n != 1 {
		t.Errorf("%d entries record the registered vault taking over Operations' default", n)
	}
	res := h.get(o.dana.Client, teamPath("contoso", o.ops.Id)+"/activity")
	wantStatus(t, res, http.StatusOK)
	if !activityHas(t, res, "team.rotation_defaults_changed") {
		t.Error("Operations' Activity doesn't show the change")
	}
	wantTeamVault(t, "Payments, at another URI", o.teamDefaults(o.blake, o.payments.Id).Vault, "", otherVault)

	// Registered at otherVault, shared with nobody.
	o.otherRegisteredVault(selectedTeams())
	if got := o.teamDefaults(o.blake, o.payments.Id); got.Vault != nil || got.VaultLocked {
		t.Errorf("Payments keeps %+v, a vault registered without sharing it", got.Vault)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'team.rotation_defaults_cleared' AND team_id = $1
		AND details->>'reason' = 'vault_registered' AND details->'clearedVault' = jsonb_build_object('vaultUri', $2::text)`,
		o.payments.Id, otherVault); n != 1 {
		t.Errorf("%d entries record the default registering cleared", n)
	}

	// Allowing only Registered vaults clears a vault URI.
	wantStatus(t, o.setTeamVault(o.blake, o.payments.Id, byURI("https://contoso-third.vault.azure.net/"), true), http.StatusOK)
	o.set(api.UnregisteredVaultsRegisteredOnly, nil)
	if got := o.teamDefaults(o.blake, o.payments.Id); got.Vault != nil || got.VaultLocked {
		t.Errorf("Payments keeps %+v, an unregistered vault no longer allowed", got.Vault)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'team.rotation_defaults_cleared' AND team_id = $1
		AND details->>'reason' = 'unregistered_vaults_not_allowed' AND details->'vaultLocked' = 'true'`, o.payments.Id); n != 1 {
		t.Errorf("%d entries record the default the setting cleared", n)
	}
	// A Registered vault stays.
	wantTeamVault(t, "Operations' Registered vault", o.teamDefaults(o.dana, o.ops.Id).Vault, "Payments production", "")
}

// TestRemovingAVaultRacesTeamDefault covers an Organization admin removing
// a Registered vault while a Team owner makes it the Team's default, each
// waiting for the other's lock. Whichever goes first, the vault is removed
// and no Team default names it: a save first is cleared by the removal,
// and a removal first refuses the save.
func TestRemovingAVaultRacesTeamDefault(t *testing.T) {
	t.Parallel()
	for _, saveFirst := range []bool{true, false} {
		t.Run(map[bool]string{true: "the save first", false: "the removal first"}[saveFirst], func(t *testing.T) {
			parallel(t)
			o := newRacingBindingsOrg(t)
			h := o.h
			v := o.paymentsVault(selectedTeams(o.payments.Id))
			save := func() *response { return o.setTeamVault(o.blake, o.payments.Id, byID(v.Id), true) }
			remove := func() *response {
				return h.call(o.avery, http.MethodDelete, keyVaultPath(v.Id)+"?confirm=Payments+production", nil)
			}
			if saveFirst {
				saved, removed := o.race(save, remove)
				wantStatus(t, saved, http.StatusOK)
				wantStatus(t, removed, http.StatusNoContent)
				if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'team.rotation_defaults_cleared'
					AND details->>'reason' = 'vault_removed'`); n != 1 {
					t.Errorf("%d entries record the default the removal cleared", n)
				}
			} else {
				removed, saved := o.race(remove, save)
				wantStatus(t, removed, http.StatusNoContent)
				wantError(t, saved, http.StatusForbidden, "vault_not_available")
			}
			if n := h.count(`SELECT count(*) FROM registered_vaults`); n != 0 {
				t.Errorf("%d vaults left", n)
			}
			if got := o.teamDefaults(o.blake, o.payments.Id); got.Vault != nil || got.VaultLocked {
				t.Errorf("the Team's default names the removed vault: %+v", got.Vault)
			}
		})
	}
}

// TestTeamVaultLockRacesBindingSaves covers a Team owner Locking the
// Team's default Key Vault while a binding is created on another vault, or
// moved to one, each waiting for the other's lock. The binding's own check
// of the Lock, before it takes the Organization's lock, can't see a Lock
// that commits while it waits, so it checks again under the lock: a Lock
// first refuses the binding, and nothing is created or moved onto another
// vault after it. A binding saved first was saved before the Lock, which
// holds only bindings created or moved after it (D2), so it stays.
func TestTeamVaultLockRacesBindingSaves(t *testing.T) {
	t.Parallel()
	third := "https://contoso-third.vault.azure.net/"
	for _, c := range []struct {
		name string
		save func(o *bindingsOrg, hr api.RotationBinding) *response
	}{
		{"a new binding", func(o *bindingsOrg, _ api.RotationBinding) *response {
			return o.createBinding(o.blake, o.build, "ci", api.CreateRotationBindingRequest{VaultUri: new(third), AdoptCurrentValue: new(true)})
		}},
		{"a move", func(o *bindingsOrg, hr api.RotationBinding) *response {
			return o.putHR(o.blake, hr, api.UpdateRotationBindingRequest{VaultUri: new(third)})
		}},
	} {
		for _, lockFirst := range []bool{true, false} {
			t.Run(c.name+map[bool]string{true: ", the Lock first", false: ", the save first"}[lockFirst], func(t *testing.T) {
				parallel(t)
				o := newRacingBindingsOrg(t)
				h := o.h
				v := o.paymentsVault(selectedTeams(o.payments.Id))
				res := o.onHR(o.blake, api.CreateRotationBindingRequest{VaultUri: new(otherVault)})
				wantStatus(t, res, http.StatusCreated)
				hr := decode[api.RotationBinding](t, res)
				lock := func() *response { return o.setTeamVault(o.avery, o.payments.Id, byID(v.Id), true) }
				save := func() *response { return c.save(o, hr) }
				if lockFirst {
					locked, saved := o.race(lock, save)
					wantStatus(t, locked, http.StatusOK)
					wantError(t, saved, http.StatusConflict, "vault_locked_by_team")
					if n := h.count(`SELECT count(*) FROM rotation_bindings WHERE vault_uri = $1`, third); n != 0 {
						t.Errorf("%d bindings on another vault than the Locked one, saved after the Lock", n)
					}
					if got := o.hrBinding(); got.VaultUri != otherVault {
						t.Errorf("hr-portal's binding moved to %s", got.VaultUri)
					}
				} else {
					saved, locked := o.race(save, lock)
					wantStatus(t, saved, map[bool]int{true: http.StatusCreated, false: http.StatusOK}[c.name == "a new binding"])
					wantStatus(t, locked, http.StatusOK)
					if n := h.count(`SELECT count(*) FROM rotation_bindings WHERE vault_uri = $1`, third); n != 1 {
						t.Errorf("%d bindings saved before the Lock on the other vault, want 1", n)
					}
				}
				if got := o.teamDefaults(o.blake, o.payments.Id); !got.VaultLocked {
					t.Error("the Team's vault isn't Locked")
				}
			})
		}
	}
}
