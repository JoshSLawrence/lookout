package httpapi_test

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// membership is b's membership of the Organization with slug, as the
// authorization layer resolves it.
func (h *harness) membership(slug string, b *browser) tenancy.Membership {
	h.t.Helper()
	m, err := tenancy.New(h.pool, nil, slog.New(slog.DiscardHandler)).Membership(h.t.Context(), b.accountID, slug)
	if err != nil {
		h.t.Fatal(err)
	}
	return m
}

// RefreshAppOwners reaches only the Organization's own app registrations.
func TestRefreshAppOwnersStaysInTheOrganization(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	h.createOrg(avery, "Fabrikam", "fabrikam")
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	h.sync(contosoSeed.TenantID)
	app := h.graph.Applications(contosoSeed.TenantID)[0]

	other := h.membership("fabrikam", avery)
	if _, err := h.entra.RefreshAppOwners(t.Context(), other, contosoSeed.TenantID, app.ObjectID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Errorf("from another Organization: %v, want ErrNotFound", err)
	}
	own := h.membership("contoso", avery)
	if _, err := h.entra.RefreshAppOwners(t.Context(), own, contosoSeed.TenantID, uuid.New()); !errors.Is(err, tenancy.ErrNotFound) {
		t.Errorf("an app registration that doesn't exist: %v, want ErrNotFound", err)
	}
	h.graph.RemoveApplication(contosoSeed.TenantID, app.ObjectID)
	if _, err := h.entra.RefreshAppOwners(t.Context(), own, contosoSeed.TenantID, app.ObjectID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Errorf("an app registration deleted in Entra: %v, want ErrNotFound", err)
	}
}

// stallingGraph is the fake Graph, except that delta queries hang until
// their context ends, as a sync that runs out of time does.
type stallingGraph struct{ azure.Graph }

func (g stallingGraph) Tenant(c azure.Credentials) azure.TenantGraph {
	return stallingTenant{g.Graph.Tenant(c)}
}

type stallingTenant struct{ azure.TenantGraph }

func (stallingTenant) ApplicationsDelta(ctx context.Context, _ string) (azure.Delta, error) {
	<-ctx.Done()
	return azure.Delta{}, ctx.Err()
}

// A sync that times out is recorded as failed, so admins see why and it
// isn't queued again at once.
func TestSyncTimeoutIsRecorded(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")

	syncer := entra.NewSyncer(h.pool, h.keys, stallingGraph{h.graph}, nil, slog.New(slog.DiscardHandler))
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	if _, err := syncer.Sync(ctx, contosoSeed.TenantID); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("sync = %v, want a deadline error", err)
	}
	got := h.entraTenant(avery, "contoso", contosoSeed.TenantID).Sync
	if got.LastFinishedAt == nil || got.LastError == nil || !strings.Contains(*got.LastError, "stopped before it finished") || got.InProgress {
		t.Errorf("after a timed-out sync: %+v", got)
	}
	if due, err := h.syncer.DueTenants(t.Context()); err != nil || len(due) != 0 {
		t.Errorf("due right after a timed-out sync = %v, %v", due, err)
	}
}

// Connection client secrets sealed with an old master key are resealed
// with the current one, so the old one can be retired.
func TestResealSecretsRetiresOldMasterKeys(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	h.registerFakeTenant(avery, "contoso", fabrikamSeed, "Fabrikam")
	h.sync(contosoSeed.TenantID)
	before := h.entraTenant(avery, "contoso", contosoSeed.TenantID)
	log := slog.New(slog.DiscardHandler)

	newKey := testMasterKey(t)
	rotated, err := secretbox.Parse("2:" + newKey + ",1:" + h.masterKey)
	if err != nil {
		t.Fatal(err)
	}
	n, err := entra.ResealSecrets(t.Context(), h.pool, rotated, log)
	if err != nil || n != 2 {
		t.Fatalf("ResealSecrets = %d, %v; want 2", n, err)
	}
	if v := h.count(`SELECT count(*) FROM entra_tenants WHERE client_secret_key_version = 2`); v != 2 {
		t.Errorf("%d of 2 connections are sealed with version 2", v)
	}
	if n, err := entra.ResealSecrets(t.Context(), h.pool, rotated, log); err != nil || n != 0 {
		t.Errorf("a second run resealed %d, %v", n, err)
	}
	// The connection itself is unchanged: no full sync, same write mode.
	after := h.entraTenant(avery, "contoso", contosoSeed.TenantID)
	if !after.Connection.ClientSecretSetAt.Equal(before.Connection.ClientSecretSetAt) || after.WriteMode.Mode == nil {
		t.Errorf("resealing changed the connection: %+v", after)
	}

	// With the old key dropped, the worker still reaches Entra.
	onlyNew, err := secretbox.Parse("2:" + newKey)
	if err != nil {
		t.Fatal(err)
	}
	syncer := entra.NewSyncer(h.pool, onlyNew, h.graph, nil, log)
	if _, err := syncer.Sync(t.Context(), fabrikamSeed.TenantID); err != nil {
		t.Errorf("sync with only the new master key: %v", err)
	}
	// A value sealed with a key that's no longer configured is skipped, and
	// its Entra connection is marked unreadable, naming the version it needs.
	h.exec(`UPDATE entra_tenants SET client_secret_key_version = 7 WHERE tenant_id = $1`, contosoSeed.TenantID)
	if n, err := entra.ResealSecrets(t.Context(), h.pool, onlyNew, log); err != nil || n != 0 {
		t.Errorf("reseal without the key = %d, %v; want 0 and no error", n, err)
	}
	got := h.entraTenant(avery, "contoso", contosoSeed.TenantID).Connection.ClientSecretUnreadable
	if got == nil || got.KeyVersion != 7 || !strings.Contains(got.Message, "master key version 7") {
		t.Errorf("connection after resealing without the key: unreadable = %+v, want marked, naming version 7", got)
	}
}
