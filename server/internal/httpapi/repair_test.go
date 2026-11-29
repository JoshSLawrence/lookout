package httpapi_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
)

// TestRepairRefusesAPendingClientSecret covers repairing a Broken binding
// A while another binding B on the same app registration is rotating:
// B's new client secret is pending, shown as managed, and adopting it is
// refused, since B's failed Key Vault write then removes it from Entra.
func TestRepairRefusesAPendingClientSecret(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	a := o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{})
	o.breakBinding(o.hr, a)
	h.graph.AddClientSecret(o.contoso, o.hr.ObjectId, azure.FakeCredential{DisplayName: "b-start", Lifetime: 100 * 24 * time.Hour})
	h.sync(o.contoso)
	res := o.createBinding(o.blake, o.detail(o.hr.Id).AppRegistration, "b-start", api.CreateRotationBindingRequest{
		VaultUri: new("https://contoso-other.vault.azure.net/"), KeyVaultSecretName: "b-secret", AdoptCurrentValue: new(true),
	})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/rotate", nil), http.StatusAccepted)

	// B's Key Vault write fails. Just before it, B's new client secret is
	// in Entra, and pending; a sync mirrors it, and someone tries to
	// repair A with it.
	h.keyVault.FailWrites("contoso-other", azure.KeyVaultForbidden)
	var pending api.ClientSecret
	var repair *response
	h.hooks.beforeSetSecret = func() {
		h.hooks.beforeSetSecret = nil
		h.sync(o.contoso)
		for _, s := range o.detail(o.hr.Id).AppRegistration.ClientSecrets {
			if s.DisplayName != nil && strings.HasPrefix(*s.DisplayName, "Lookout: b-secret") {
				pending = s
			}
		}
		if pending.Id == uuid.Nil {
			t.Fatal("B's new client secret isn't mirrored")
		}
		repair = h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, a.Id)+"/repair", api.RepairRotationBindingRequest{ClientSecretId: pending.Id})
	}
	if out, err := h.rotator.Rotate(t.Context(), b.Id); out != bindings.OutcomeFailed || err == nil {
		t.Fatalf("B's rotation: %s, %v", out, err)
	}
	if !pending.Managed {
		t.Error("B's pending client secret isn't shown as managed")
	}
	wantError(t, repair, http.StatusConflict, "client_secret_managed")
	if slices.Contains(o.inEntra(o.hr.ObjectId), pending.KeyId) {
		t.Error("B's failed rotation didn't remove its client secret")
	}
	if got := o.binding(o.hr.Id, a.Id); got.State != api.Broken || got.CurrentClientSecret.KeyId == pending.KeyId {
		t.Errorf("A after B's failed rotation: %+v", got)
	}
	// Its own superseded client secret is refused too: only unmanaged ones.
	wantError(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, a.Id)+"/repair",
		api.RepairRotationBindingRequest{ClientSecretId: secretID(t, o.hr, "hr-portal")}), http.StatusConflict, "client_secret_managed")
}

// TestFalseBrokenClearsItself covers a binding marked broken whose current
// client secret is in Entra after all: the next sync clears it, audited;
// and a mirror that lost a client secret Graph still has never breaks one.
func TestFalseBrokenClearsItself(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	b := o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{})
	current := b.CurrentClientSecret.KeyId

	h.exec(`UPDATE rotation_bindings SET broken_at = now() WHERE id = $1`, b.Id)
	h.sync(o.contoso)
	if got := o.binding(o.hr.Id, b.Id); got.State != api.Active || got.BrokenAt != nil {
		t.Fatalf("a binding whose current client secret is in Entra stayed broken: %+v", got)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'rotation_binding.recovered' AND acting_role = 'system'
		AND details->>'currentKeyId' = $1`, current.String()); n != 1 {
		t.Errorf("%d recoveries audited", n)
	}

	// The mirror loses it, past the grace period, but Graph has it.
	h.exec(`DELETE FROM client_secrets WHERE key_id = $1`, current)
	h.exec(`UPDATE binding_client_secrets SET added_at = now() - interval '1 hour' WHERE binding_id = $1`, b.Id)
	if err := h.rotator.Reconcile(t.Context(), o.contoso); err != nil {
		t.Fatal(err)
	}
	if got := o.binding(o.hr.Id, b.Id); got.State != api.Active {
		t.Errorf("a stale mirror broke the binding: %+v", got)
	}
	// What Graph had goes back into the mirror, so it isn't read again.
	if n := h.count(`SELECT count(*) FROM client_secrets WHERE key_id = $1`, current); n != 1 {
		t.Error("the mirror didn't get back the client secret Graph has")
	}
	if n := len(h.mailTo("Broken binding:")); n != 0 {
		t.Errorf("%d Broken binding emails", n)
	}
}

// TestReconcileKeepsOutATombstonedClientSecret covers the reconcile's read of
// a binding's current client secret the mirror lost: a key Lookout removed
// from Entra lately isn't written back, though Graph, a lagging replica of
// it, still lists it.
func TestReconcileKeepsOutATombstonedClientSecret(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	b := o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{})
	current := b.CurrentClientSecret.KeyId

	// The mirror lost it, past the grace period, and Lookout removed it.
	h.exec(`DELETE FROM client_secrets WHERE key_id = $1`, current)
	h.exec(`UPDATE binding_client_secrets SET added_at = now() - interval '1 hour' WHERE binding_id = $1`, b.Id)
	h.exec(`INSERT INTO removed_client_secrets (app_registration_id, key_id) VALUES ($1, $2)`, o.hr.Id, current)
	if !slices.Contains(o.inEntra(o.hr.ObjectId), current) {
		t.Fatal("Graph doesn't list the current client secret: the reconcile wouldn't read it")
	}
	if err := h.rotator.Reconcile(t.Context(), o.contoso); err != nil {
		t.Fatal(err)
	}
	if got := o.binding(o.hr.Id, b.Id); got.State != api.Active {
		t.Errorf("a binding whose current client secret Graph lists: %+v", got)
	}
	if n := h.count(`SELECT count(*) FROM client_secrets WHERE key_id = $1`, current); n != 0 {
		t.Error("the reconcile put a client secret Lookout removed lately back in the mirror")
	}
}

// TestCleanupOfADeletedBindingIsAudited covers a binding deleted while its
// cleanup deletes a client secret from Entra: the deletion is still
// audited, against the app registration, and dropped from the mirror.
func TestCleanupOfADeletedBindingIsAudited(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	b := o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{})
	old := b.SupersededClientSecrets[0].KeyId
	wantStatus(t, h.call(o.blake, http.MethodPost, cleanupPath(o.hr.Id, b.Id, old),
		api.ForceCleanupRequest{ConfirmAppRegistrationName: o.hr.DisplayName}), http.StatusAccepted)
	h.hooks.beforeRemovePassword = func(uuid.UUID) {
		h.hooks.beforeRemovePassword = nil
		h.exec(`DELETE FROM rotation_bindings WHERE id = $1`, b.Id)
	}
	for id, out := range h.cleanAll() {
		if out.err != nil || out.Removed != 1 {
			t.Fatalf("cleanup of %s: %+v, %v", id, out.CleanupResult, out.err)
		}
	}
	if slices.Contains(o.inEntra(o.hr.ObjectId), old) {
		t.Fatal("the client secret is still in Entra")
	}
	if n := h.count(`SELECT count(*) FROM client_secrets WHERE key_id = $1`, old); n != 0 {
		t.Error("the mirror still has the deleted client secret")
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'rotation_binding.cleaned_up' AND acting_role = 'system'
		AND target_type = 'app_registration' AND target_id = $1 AND details->>'keyId' = $2 AND details->>'bindingGone' = 'true'`,
		o.hr.Id.String(), old.String()); n != 1 {
		t.Errorf("%d cleanups of a deleted binding audited", n)
	}
}
