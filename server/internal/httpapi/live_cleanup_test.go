package httpapi_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
)

// Opting in to the live cleanup test, which writes: it deletes
// lookout-test-07's original client secret, adds and removes client
// secrets on it, and writes a Key Vault secret named lookout-e2e-*, which
// it deletes again.
const (
	envLiveCleanup = "LOOKOUT_TEST_LIVE_CLEANUP"
	liveCleanupApp = "lookout-test-07"
)

// TestLiveCleanupAndBrokenBinding runs the rest of a binding's lifecycle
// against a real Entra tenant and Key Vault. It binds lookout-test-07,
// rotating at once, so its original client secret is superseded; forces a
// cleanup of that one and checks it's gone from Entra; then deletes the
// binding's current client secret directly through Graph, as something
// outside Lookout might, syncs, and checks the binding is broken; and
// repairs it by rotating. It removes every client secret it created and
// soft-deletes its Key Vault secret afterwards. lookout-test-07's original
// client secret is gone for good. It never prints a value.
func TestLiveCleanupAndBrokenBinding(t *testing.T) {
	if os.Getenv(envLiveCleanup) == "" || os.Getenv(envLiveGraph) == "" {
		t.Skip(envLiveCleanup + " and " + envLiveGraph + " aren't both set: set them to 1, with " + envLiveTenantID + ", " + envLiveClientID +
			", LOOKOUT_DEV_CONN_CLIENT_SECRET and " + envLiveVault + ", to clean up and break a real binding of " + liveCleanupApp +
			", deleting its original client secret")
	}
	tenantID, err1 := uuid.Parse(os.Getenv(envLiveTenantID))
	clientID, err2 := uuid.Parse(os.Getenv(envLiveClientID))
	secret := os.Getenv("LOOKOUT_DEV_CONN_CLIENT_SECRET")
	vaultURI, err3 := azure.ParseVaultURI(os.Getenv(envLiveVault), nil)
	if err1 != nil || err2 != nil || err3 != nil || secret == "" {
		t.Fatalf("set %s and %s to GUIDs, LOOKOUT_DEV_CONN_CLIENT_SECRET to the connection's client secret, and %s to the vault's URI",
			envLiveTenantID, envLiveClientID, envLiveVault)
	}
	conn := azure.Credentials{TenantID: tenantID, ClientID: clientID, ClientSecret: logging.Secret(secret)}
	var liveGraph azure.Graph = azure.NewGraphClient(azure.GraphOptions{})
	graph := &recordingGraph{Graph: liveGraph, created: map[uuid.UUID]uuid.UUID{}}
	vault := newLiveVault(vaultURI, tenantID, clientID, secret)
	suffix := make([]byte, 4)
	if _, err := rand.Read(suffix); err != nil {
		t.Fatal(err)
	}
	name := "lookout-e2e-test-07-" + hex.EncodeToString(suffix)

	h := newHarness(t, harnessOptions{liveGraph: graph, liveKeyVault: azure.NewKeyVaultClient(azure.KeyVaultOptions{})})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Live", "live")
	h.allowUnregisteredVaults(avery, "live")
	wantStatus(t, h.call(avery, http.MethodPost, "/api/v1/orgs/live/entra-tenants", api.RegisterEntraTenantRequest{
		TenantId: tenantID, DisplayName: "Live test tenant", ClientId: clientID, ClientSecret: &secret,
	}), http.StatusCreated)
	h.sync(tenantID)
	app := findApp(h.appRegistrations(avery, "live", "name="+liveCleanupApp), liveCleanupApp)
	if app == nil || !app.WriteAccess {
		t.Fatalf("the live tenant has no writable %s: %+v", liveCleanupApp, app)
	}
	tg := liveGraph.Tenant(conn)

	// Clean up whatever happens: every client secret this test created,
	// by key ID or by its lookout-e2e- name, so an earlier run's leftovers
	// go too, and the Key Vault secret.
	cleanUp := func(ctx context.Context) int {
		graph.mu.Lock()
		created := maps.Clone(graph.created)
		graph.mu.Unlock()
		a, err := tg.Application(ctx, app.ObjectId)
		if err != nil {
			t.Errorf("cleanup: couldn't read %s: %v", liveCleanupApp, err)
			return 0
		}
		removed := 0
		for _, s := range a.ClientSecrets {
			_, ours := created[s.KeyID]
			if !ours && (s.DisplayName == nil || !strings.HasPrefix(*s.DisplayName, "Lookout: lookout-e2e-")) {
				continue
			}
			err := tg.RemovePassword(ctx, app.ObjectId, s.KeyID)
			if err != nil && strings.Contains(err.Error(), "No password credential found") {
				continue
			}
			if err != nil {
				t.Errorf("cleanup: couldn't remove client secret %s from %s: %v", s.KeyID, liveCleanupApp, err)
				continue
			}
			removed++
		}
		return removed
	}
	if n := cleanUp(t.Context()); n > 0 {
		t.Logf("removed %d client secrets an earlier run left on %s", n, liveCleanupApp)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		n := cleanUp(ctx)
		if err := vault.delete(ctx, name); err != nil {
			t.Errorf("cleanup: couldn't delete the Key Vault secret %s: %v", name, err)
		}
		t.Logf("cleanup: removed %d client secrets from %s, deleted the Key Vault secret %s (soft-delete)", n, liveCleanupApp, name)
	})
	if len(app.ClientSecrets) == 0 {
		// An earlier run deleted its original client secret: give it one to
		// start from. Its value is dropped at once; nothing needs it.
		s, err := graph.Tenant(conn).AddPassword(t.Context(), app.ObjectId, "Lookout: lookout-e2e-start", time.Now().AddDate(0, 0, 30))
		if err != nil {
			t.Fatalf("add a client secret to start from: %v", err)
		}
		s.Value = ""
		if !waitForEntra(t, tg, app.ObjectId, func(a azure.Application) bool { return len(a.ClientSecrets) > 0 }) {
			t.Fatal("the client secret to start from never showed up in Entra")
		}
		wantStatus(t, h.call(avery, http.MethodPost, "/api/v1/orgs/live/app-registrations/"+app.Id.String()+"/refresh", nil), http.StatusOK)
		app = findApp(h.appRegistrations(avery, "live", "name="+liveCleanupApp), liveCleanupApp)
		t.Logf("%s had no client secret: added %s to start from", liveCleanupApp, s.KeyID)
	}
	team := h.createTeam(avery, "live", "Platform")
	appPath := "/api/v1/orgs/live/app-registrations/" + app.Id.String()
	wantStatus(t, h.call(avery, http.MethodPost, appPath+"/claim", api.ClaimAppRegistrationRequest{TeamId: team.Id}), http.StatusOK)
	original := app.ClientSecrets[0]
	has := func(key uuid.UUID) func(azure.Application) bool {
		return func(a azure.Application) bool {
			return slices.ContainsFunc(a.ClientSecrets, func(s azure.ClientSecret) bool { return s.KeyID == key })
		}
	}
	gone := func(key uuid.UUID) func(azure.Application) bool {
		return func(a azure.Application) bool { return !has(key)(a) }
	}
	binding := func(id uuid.UUID) api.RotationBinding {
		t.Helper()
		for _, b := range h.appRegistration(avery, "live", app.Id).Bindings {
			if b.Id == id {
				return b
			}
		}
		t.Fatalf("binding %s is gone", id)
		return api.RotationBinding{}
	}

	// Bind it, rotating at once: the original client secret is superseded.
	res := h.call(avery, http.MethodPost, appPath+"/bindings", api.CreateRotationBindingRequest{
		ClientSecretId: original.Id, VaultUri: new(vaultURI.String()), KeyVaultSecretName: name,
	})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	if out, err := h.rotator.Rotate(t.Context(), b.Id); out != bindings.OutcomeRotated || err != nil {
		t.Fatalf("rotation: %s, %v", out, err)
	}
	b = binding(b.Id)
	if len(b.SupersededClientSecrets) != 1 || b.SupersededClientSecrets[0].KeyId != original.KeyId || b.CurrentClientSecret == nil {
		t.Fatalf("after rotating: %+v", b)
	}
	current := b.CurrentClientSecret.KeyId
	t.Logf("rotated: %s is current, the original %s superseded", current, original.KeyId)

	// Force the cleanup of the original, typing the app registration's
	// name, and the worker deletes it from Entra.
	res = h.call(avery, http.MethodPost, appPath+"/bindings/"+b.Id.String()+"/client-secrets/"+original.KeyId.String()+"/cleanup",
		api.ForceCleanupRequest{ConfirmAppRegistrationName: app.DisplayName})
	wantStatus(t, res, http.StatusAccepted)
	for id, out := range h.cleanAll() {
		if out.err != nil || out.Removed != 1 {
			t.Fatalf("cleanup of %s: %+v, %v", id, out.CleanupResult, out.err)
		}
	}
	if !waitForEntra(t, tg, app.ObjectId, gone(original.KeyId)) {
		t.Fatalf("the original client secret %s is still in Entra after the forced cleanup", original.KeyId)
	}
	if !waitForEntra(t, tg, app.ObjectId, has(current)) {
		t.Fatal("the forced cleanup took the current client secret with it")
	}
	if got := binding(b.Id); len(got.SupersededClientSecrets) != 0 {
		t.Errorf("still superseded: %+v", got.SupersededClientSecrets)
	}
	t.Logf("forced cleanup: the original client secret %s is gone from Entra", original.KeyId)
	// Removing it again is what Graph says when a client secret is already
	// gone; a cleanup takes that as done.
	if err := tg.RemovePassword(t.Context(), app.ObjectId, original.KeyId); err == nil {
		t.Error("Graph removed a client secret that was already gone")
	} else {
		t.Logf("removing it again: %v", err)
	}

	// Something outside Lookout deletes the current client secret. Once a
	// sync starts past the grace period after the rotation, the binding is
	// broken.
	if err := tg.RemovePassword(t.Context(), app.ObjectId, current); err != nil {
		t.Fatalf("delete the current client secret through Graph: %v", err)
	}
	if !waitForEntra(t, tg, app.ObjectId, gone(current)) {
		t.Fatal("the current client secret is still in Entra")
	}
	h.exec(`UPDATE binding_client_secrets SET added_at = now() - make_interval(secs => $2) WHERE binding_id = $1`,
		b.Id, int((bindings.BrokenGrace + time.Minute).Seconds()))
	// Graph's delta queries can take a while to report a change, so after
	// the first delta sync each one is a full sync.
	var broken api.RotationBinding
	for i, deadline := 0, time.Now().Add(3*time.Minute); ; i++ {
		if i > 0 {
			time.Sleep(10 * time.Second)
			h.exec(`UPDATE entra_tenants SET delta_link = NULL WHERE tenant_id = $1`, tenantID)
		}
		res := h.sync(tenantID)
		broken = binding(b.Id)
		t.Logf("%s sync: binding %s, current client secret mirrored: %v", res.Kind, broken.State,
			h.count(`SELECT count(*) FROM client_secrets WHERE key_id = $1`, current) == 1)
		if broken.State == api.Broken || time.Now().After(deadline) {
			break
		}
	}
	if broken.State != api.Broken || broken.BrokenAt == nil || broken.CurrentClientSecret == nil || broken.CurrentClientSecret.KeyId != current {
		t.Fatalf("after the current client secret was deleted and a sync: %+v", broken)
	}
	t.Logf("broken: the sync found %s gone at %s", current, broken.BrokenAt.Format(time.RFC3339))

	// Repair it by rotating.
	wantStatus(t, h.call(avery, http.MethodPost, appPath+"/bindings/"+b.Id.String()+"/rotate", nil), http.StatusAccepted)
	if out, err := h.rotator.Rotate(t.Context(), b.Id); out != bindings.OutcomeRotated || err != nil {
		t.Fatalf("repairing rotation: %s, %v", out, err)
	}
	repaired := binding(b.Id)
	if repaired.State != api.Active || repaired.BrokenAt != nil || repaired.CurrentClientSecret == nil || repaired.CurrentClientSecret.KeyId == current ||
		len(repaired.SupersededClientSecrets) != 0 {
		t.Fatalf("after repairing by rotating: %+v", repaired)
	}
	if !waitForEntra(t, tg, app.ObjectId, has(repaired.CurrentClientSecret.KeyId)) {
		t.Error("Entra doesn't have the repairing rotation's client secret")
	}
	kv, err := vault.get(t.Context(), name)
	if err != nil {
		t.Fatal(err)
	}
	if kv.Tags[azure.TagKeyID] != repaired.CurrentClientSecret.KeyId.String() {
		t.Errorf("the Key Vault secret is tagged %v, want key ID %s", kv.Tags, repaired.CurrentClientSecret.KeyId)
	}
	if strings.Contains(h.logs.String(), kv.Value.Reveal()) {
		t.Error("the value appears in Lookout's logs")
	}
	t.Logf("repaired: %s is current, in Entra and in the Key Vault secret", repaired.CurrentClientSecret.KeyId)
}
