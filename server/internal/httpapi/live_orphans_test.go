package httpapi_test

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/orphans"
)

// Opting in to the live display-name test, which writes: it adds one client
// secret to lookout-test-11 and removes it again at once.
const (
	envLiveDisplayName = "LOOKOUT_TEST_LIVE_DISPLAY_NAME"
	liveDisplayNameApp = "lookout-test-11"
	// liveDisplayNamePrefix starts every Key Vault secret name this test
	// uses, so a run's leftovers are recognized and removed.
	liveDisplayNamePrefix = "lookout-e2e-name-"
)

// TestLiveLongestDisplayName checks, against a real Entra tenant, that the
// longest display name Lookout asks addPassword for, a Rotation binding's
// with a 127-character Key Vault secret name, its date, " · " and its
// attempt's part of its ID (orphans.DisplayName), comes back from Graph
// unchanged, in addPassword's answer and when the app registration is read
// back: the sweep matches attempts by it exactly. The client secret's value
// is dropped at once and never printed, and the client secret is removed.
func TestLiveLongestDisplayName(t *testing.T) {
	if os.Getenv(envLiveDisplayName) == "" || os.Getenv(envLiveGraph) == "" {
		t.Skip(envLiveDisplayName + " and " + envLiveGraph + " aren't both set: set them to 1, with " + envLiveTenantID + ", " + envLiveClientID +
			" and LOOKOUT_DEV_CONN_CLIENT_SECRET, to add a client secret with the longest display name to " + liveDisplayNameApp + " and remove it")
	}
	tenantID, err1 := uuid.Parse(os.Getenv(envLiveTenantID))
	clientID, err2 := uuid.Parse(os.Getenv(envLiveClientID))
	secret := os.Getenv("LOOKOUT_DEV_CONN_CLIENT_SECRET")
	if err1 != nil || err2 != nil || secret == "" {
		t.Fatalf("set %s and %s to GUIDs, and LOOKOUT_DEV_CONN_CLIENT_SECRET to the connection's client secret", envLiveTenantID, envLiveClientID)
	}
	tg := azure.NewGraphClient(azure.GraphOptions{}).Tenant(azure.Credentials{TenantID: tenantID, ClientID: clientID, ClientSecret: logging.Secret(secret)})
	all, err := tg.ApplicationsDelta(t.Context(), "")
	if err != nil {
		t.Fatalf("list the live tenant's app registrations: %v", err)
	}
	i := slices.IndexFunc(all.Changed, func(a azure.Application) bool { return a.DisplayName == liveDisplayNameApp })
	if i < 0 {
		t.Fatalf("the live tenant has no %s", liveDisplayNameApp)
	}
	objectID := all.Changed[i].ObjectID

	removeOurs := func(ctx context.Context) int {
		a, err := tg.Application(ctx, objectID)
		if err != nil {
			t.Errorf("cleanup: couldn't read %s: %v", liveDisplayNameApp, err)
			return 0
		}
		removed := 0
		for _, s := range a.ClientSecrets {
			if s.DisplayName == nil || !strings.HasPrefix(*s.DisplayName, "Lookout: "+liveDisplayNamePrefix) {
				continue
			}
			if err := tg.RemovePassword(ctx, objectID, s.KeyID); err != nil && !strings.Contains(err.Error(), "No password credential found") {
				t.Errorf("cleanup: couldn't remove client secret %s from %s: %v", s.KeyID, liveDisplayNameApp, err)
				continue
			}
			removed++
		}
		return removed
	}
	if n := removeOurs(t.Context()); n > 0 {
		t.Logf("removed %d client secrets an earlier run left on %s", n, liveDisplayNameApp)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		removeOurs(ctx)
	})

	keyVaultName := liveDisplayNamePrefix + strings.Repeat("x", 127-len(liveDisplayNamePrefix))
	name := orphans.DisplayName("Lookout: "+keyVaultName+" "+time.Now().UTC().Format(time.DateOnly), uuid.New())
	t.Logf("asking for a display name of %d characters (%d bytes)", len([]rune(name)), len(name))
	created, err := tg.AddPassword(t.Context(), objectID, name, time.Now().Add(24*time.Hour))
	if err != nil {
		t.Fatalf("addPassword with the longest display name: %v", err)
	}
	created.Value = ""
	key := created.KeyID
	if created.DisplayName == nil || *created.DisplayName != name {
		t.Errorf("addPassword answered with display name %v, want it unchanged", created.DisplayName)
	}
	if !waitForEntra(t, tg, objectID, func(a azure.Application) bool {
		return slices.ContainsFunc(a.ClientSecrets, func(s azure.ClientSecret) bool { return s.KeyID == key })
	}) {
		t.Fatal("the client secret never showed up in Entra")
	}
	a, err := tg.Application(t.Context(), objectID)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range a.ClientSecrets {
		if s.KeyID == key && (s.DisplayName == nil || *s.DisplayName != name) {
			t.Errorf("Graph reads the display name back as %v, want it unchanged", s.DisplayName)
		}
	}
	if err := tg.RemovePassword(t.Context(), objectID, key); err != nil {
		t.Errorf("remove the client secret: %v", err)
	}
}
