package httpapi_test

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
)

// A Key Vault secret's name is unique only within its vault, so the web app
// names a Rotation binding vault first, "contoso-prod / test-secret"
// (ui-review-at-scale.md §5.8, #398). These cover what it needs from the API
// to do so: every audit entry that names a binding records its Registered
// vault, and the overrides a Lock would clear say each binding's vault.

// teamActivity is every entry of the Team's Activity that br may read, by
// action, with its target's ID.
func (o *bindingsOrg) teamActivity(br *browser, team uuid.UUID) map[audit.Action][]api.AuditEntry {
	o.h.t.Helper()
	res := o.h.get(br.Client, teamPath("contoso", team)+"/activity?limit=100")
	wantStatus(o.h.t, res, http.StatusOK)
	out := map[audit.Action][]api.AuditEntry{}
	for _, e := range decode[api.AuditPage](o.h.t, res).Entries {
		out[audit.Action(e.Action)] = append(out[audit.Action(e.Action)], e)
	}
	return out
}

// TestBindingEntriesRecordTheirVault covers every audit entry that names a
// binding and isn't its creation, move or deletion, whose own words name its
// vault already: each records the Registered vault it's on, by ID and name,
// or null for both on an unregistered vault, and its vault URI, so that its
// sentence can name it vault first.
func TestBindingEntriesRecordTheirVault(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	v := o.paymentsVault(selectedTeams(o.payments.Id))

	// On the Registered vault: hr-portal's, with an extra address, a Note,
	// a forced rotation and one that fails.
	hr := o.onVault(v)
	wantStatus(t, o.putHR(o.blake, hr, api.UpdateRotationBindingRequest{
		RegisteredVaultId: &v.Id, ExtraRecipients: &api.ExtraRecipients{"oncall@contoso.example"},
	}), http.StatusOK)
	wantStatus(t, h.call(o.blake, http.MethodPut, bindingPath(o.hr.Id, hr.Id)+"/note",
		api.SetNoteRequest{Body: "Read by the payroll job.", Version: 0}), http.StatusOK)
	wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, hr.Id)+"/rotate", nil), http.StatusAccepted)
	o.mustRotate()
	o.failRotations(hr.Id, 1)
	// Build Pipeline's, which breaks and is repaired.
	build := o.detail(o.build.Id).AppRegistration
	ci := o.rotatedBinding(build, "ci", api.CreateRotationBindingRequest{RegisteredVaultId: &v.Id, KeyVaultSecretName: "ci"})
	o.breakBinding(build, ci)
	h.graph.AddClientSecret(o.contoso, build.ObjectId, azure.FakeCredential{DisplayName: "restored-by-hand", Lifetime: 100 * 24 * time.Hour})
	h.sync(o.contoso)
	wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.build.Id, ci.Id)+"/repair",
		api.RepairRotationBindingRequest{ClientSecretId: secretID(t, o.detail(o.build.Id).AppRegistration, "restored-by-hand")}), http.StatusOK)
	// And one on a vault that isn't registered.
	res := o.createBinding(o.blake, o.hr, "", api.CreateRotationBindingRequest{
		StartFrom: new(api.New), VaultUri: new(otherVault), KeyVaultSecretName: "elsewhere",
	})
	wantStatus(t, res, http.StatusCreated)
	elsewhere := decode[api.RotationBinding](t, res)
	o.mustRotate()
	wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, elsewhere.Id)+"/rotate", nil), http.StatusAccepted)

	onVault := map[uuid.UUID]bool{hr.Id: true, ci.Id: true, elsewhere.Id: false}
	got := o.teamActivity(o.blake, o.payments.Id)
	for _, action := range []audit.Action{
		audit.BindingExtraAddressAdded, audit.NoteEdited, audit.RotationForced, audit.BindingRotated,
		audit.RotationFailed, audit.BindingBroken, audit.BindingRepaired,
	} {
		seen := 0
		for _, e := range got[action] {
			if e.Target.Type != audit.TargetRotationBinding {
				continue
			}
			id := uuid.MustParse(e.Target.Id)
			registered, ok := onVault[id]
			if !ok {
				t.Errorf("%s targets %s, which isn't one of the bindings", action, id)
				continue
			}
			seen++
			d := e.Details
			if registered {
				if d["registeredVault"] != v.Name || d["registeredVaultId"] != v.Id.String() || d["vaultUri"] != testVault {
					t.Errorf("%s on the Registered vault records %v", action, d)
				}
				continue
			}
			vault, hasVault := d["registeredVault"]
			vaultID, hasID := d["registeredVaultId"]
			if !hasVault || !hasID || vault != nil || vaultID != nil || d["vaultUri"] != otherVault {
				t.Errorf("%s on an unregistered vault records %v", action, d)
			}
		}
		if seen == 0 {
			t.Errorf("no %s entry names a binding", action)
		}
	}
	// The unregistered one's rotation, forced and done, says so too.
	for _, action := range []audit.Action{audit.RotationForced, audit.BindingRotated} {
		if !slices.ContainsFunc(got[action], func(e api.AuditEntry) bool { return e.Target.Id == elsewhere.Id.String() }) {
			t.Errorf("no %s of the binding on an unregistered vault", action)
		}
	}

	// Once Operations claims them, its Team owner reads each app
	// registration's Activity with every entry, and nothing of the
	// Registered vault: its vault URI's host names the binding instead.
	for _, app := range []uuid.UUID{o.hr.Id, o.build.Id} {
		wantStatus(t, h.release(o.blake, app), http.StatusOK)
		wantStatus(t, h.claim(o.avery, app, o.ops.Id), http.StatusOK)
		res := h.get(o.dana.Client, appPath(app)+"/activity?limit=100")
		wantStatus(t, res, http.StatusOK)
		wantNoTells(t, "the later Team's Activity", string(res.Body), v)
		for _, e := range decode[api.AuditPage](t, res).Entries {
			if e.Target.Type == audit.TargetRotationBinding && e.Details["vaultUri"] == nil {
				t.Errorf("%s has no vault URI for the later Team: %v", e.Action, e.Details)
			}
		}
	}
}

// TestLockedOverridesNameTheirVault covers the overrides a Lock would clear,
// which the Defaults page and a Team's Defaults tab list, and the audit
// entry for those it cleared: each names its binding's vault, and the entry
// on the app registration leaves its Registered vault out for a later Team,
// as it does every binding's (audit.TeamDetails).
func TestLockedOverridesNameTheirVault(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	v := o.paymentsVault(selectedTeams(o.payments.Id))
	threshold := 20
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{
		AdoptCurrentValue: new(true), RegisteredVaultId: &v.Id,
		Overrides: &api.BindingOverrides{RotationThresholdDays: &threshold},
	})
	wantStatus(t, res, http.StatusCreated)
	build := o.detail(o.build.Id).AppRegistration
	res = o.createBinding(o.blake, build, "ci", api.CreateRotationBindingRequest{
		AdoptCurrentValue: new(true), VaultUri: new(otherVault),
		Overrides: &api.BindingOverrides{RotationThresholdDays: &threshold},
	})
	wantStatus(t, res, http.StatusCreated)

	wantVaults := func(what string, os []api.RotationOverride) {
		t.Helper()
		if len(os) != 2 {
			t.Fatalf("%s: %d overrides, want 2: %+v", what, len(os), os)
		}
		for _, x := range os {
			switch x.AppRegistrationId {
			case o.hr.Id:
				if x.VaultUri != testVault || x.RegisteredVault == nil || *x.RegisteredVault != (api.BindingRegisteredVault{Id: v.Id, Name: v.Name}) {
					t.Errorf("%s: hr-portal's is %+v", what, x)
				}
			case o.build.Id:
				if x.VaultUri != otherVault || x.RegisteredVault != nil {
					t.Errorf("%s: ci's is %+v", what, x)
				}
			default:
				t.Errorf("%s: %+v", what, x)
			}
		}
	}
	res = h.get(o.avery.Client, "/api/v1/orgs/contoso/defaults/overrides")
	wantStatus(t, res, http.StatusOK)
	wantVaults("the Organization's", decode[api.RotationOverrides](t, res).Overrides)
	res = h.get(o.blake.Client, teamPath("contoso", o.payments.Id)+"/rotation-defaults/overrides")
	wantStatus(t, res, http.StatusOK)
	wantVaults("the Team's", decode[api.TeamRotationOverrides](t, res).Overrides)

	// Locking the Organization's threshold clears both, and the entry on
	// each app registration records the binding's vault.
	d := h.defaults(o.avery, "contoso")
	d.RotationThreshold = api.DaysDefault{Days: d.RotationThreshold.Days, Locked: true}
	wantStatus(t, h.setDefaults(o.avery, "contoso", d), http.StatusOK)
	cleared := func(br *browser, app uuid.UUID) map[string]any {
		t.Helper()
		res := h.get(br.Client, appPath(app)+"/activity?limit=100")
		wantStatus(t, res, http.StatusOK)
		for _, e := range decode[api.AuditPage](t, res).Entries {
			if audit.Action(e.Action) != audit.AppRegistrationOverridesCleared {
				continue
			}
			list, _ := e.Details["cleared"].([]any)
			if len(list) != 1 {
				t.Fatalf("cleared: %v", e.Details)
			}
			one, _ := list[0].(map[string]any)
			return one
		}
		t.Fatal("no entry for the overrides the Lock cleared")
		return nil
	}
	if got := cleared(o.blake, o.hr.Id); got["vaultUri"] != testVault || got["registeredVault"] != v.Name || got["registeredVaultId"] != v.Id.String() {
		t.Errorf("hr-portal's cleared override: %v", got)
	}
	// On an unregistered vault, null for both, as other entries record it.
	got := cleared(o.blake, o.build.Id)
	vault, hasVault := got["registeredVault"]
	vaultID, hasID := got["registeredVaultId"]
	if got["vaultUri"] != otherVault || !hasVault || !hasID || vault != nil || vaultID != nil {
		t.Errorf("ci's cleared override: %v", got)
	}

	// Once Operations claims HR Portal, its Team owner reads the entry
	// without the Registered vault, and with the rest.
	wantStatus(t, h.release(o.blake, o.hr.Id), http.StatusOK)
	wantStatus(t, h.claim(o.avery, o.hr.Id, o.ops.Id), http.StatusOK)
	got = cleared(o.dana, o.hr.Id)
	if _, ok := got["registeredVault"]; ok {
		t.Errorf("the later Team reads the Registered vault: %v", got)
	}
	if _, ok := got["registeredVaultId"]; ok {
		t.Errorf("the later Team reads the Registered vault's ID: %v", got)
	}
	if got["vaultUri"] != testVault || got["keyVaultSecretName"] != "contoso-hr-portal-client-secret" {
		t.Errorf("the later Team reads %v", got)
	}
}
