package httpapi_test

import (
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
)

// TestEntraTenantEditsDontWaitForASyncsMirrorWrite covers an Organization
// admin's change to an Entra tenant while a sync writes the mirror (#319). The
// sync holds the Entra tenant for key share from its first write to its
// commit, which, for a large tenant, can take longer than the API answers
// within. A change that leaves the row's key alone locks it for no key update,
// which doesn't wait for that.
//
// A change of the connection's client ID still waits: releasing the old
// connection's app registration writes its row, which the sync may hold, so it
// locks the tenant for update first, and the sync's own lock makes it wait.
// Locked for no key update, it would deadlock: the sync would wait for the
// tenant to record what it found.
func TestEntraTenantEditsDontWaitForASyncsMirrorWrite(t *testing.T) {
	t.Parallel()
	const newSecret = "fake-contoso-new-connection-value"
	for _, tc := range []struct {
		what string
		// prepare readies the edit, before the sync starts.
		prepare func(t *testing.T, o *bindingsOrg) func() *response
		// waits is whether the edit waits for the sync to commit.
		waits bool
	}{
		{"renaming it", func(_ *testing.T, o *bindingsOrg) func() *response {
			return func() *response {
				return o.h.call(o.avery, http.MethodPatch, "/api/v1/orgs/contoso/entra-tenants/"+o.contoso.String(),
					api.UpdateEntraTenantRequest{DisplayName: new("Contoso Ltd")})
			}
		}, false},
		{"replacing its client secret", func(_ *testing.T, o *bindingsOrg) func() *response {
			return func() *response {
				// Once the sync has read Entra through the old one.
				o.h.graph.AddTenant(azure.FakeTenantSeed{
					TenantID: o.contoso, DisplayName: "Contoso", ClientID: o.conn.AppId, ClientSecret: newSecret, WriteMode: azure.WriteModeTenantWide,
				})
				return o.h.call(o.avery, http.MethodPatch, "/api/v1/orgs/contoso/entra-tenants/"+o.contoso.String(),
					api.UpdateEntraTenantRequest{ClientSecret: new(newSecret)})
			}
		}, false},
		{"turning its self-rotation off", func(_ *testing.T, o *bindingsOrg) func() *response {
			return func() *response {
				return o.h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/entra-tenants/"+o.contoso.String()+"/self-rotation",
					api.SetSelfRotationRequest{Enabled: false})
			}
		}, false},
		{"changing its client ID", func(_ *testing.T, o *bindingsOrg) func() *response {
			return func() *response {
				// Once the sync has read Entra through the old one.
				o.h.graph.AddTenant(azure.FakeTenantSeed{
					TenantID: o.contoso, DisplayName: "Contoso", ClientID: o.crm.AppId, ClientSecret: newSecret, WriteMode: azure.WriteModeTenantWide,
				})
				return o.h.call(o.avery, http.MethodPatch, "/api/v1/orgs/contoso/entra-tenants/"+o.contoso.String(),
					api.UpdateEntraTenantRequest{ClientId: &o.crm.AppId, ClientSecret: new(newSecret)})
			}
		}, true},
	} {
		t.Run(tc.what, func(t *testing.T) {
			parallel(t)
			o := newBindingsOrg(t)
			h := o.h
			// A full sync, which writes every app registration the mirror
			// has, the connection's own among them.
			h.exec(`UPDATE entra_tenants SET delta_link = NULL WHERE tenant_id = $1`, o.contoso)
			edit := tc.prepare(t, o)
			// After the last write to the mirror, before the sync records
			// what it found: it holds every app registration and the Entra
			// tenant for key share.
			hook := &afterQuery{name: "DropRemovedClientSecretsOfTenant"}
			r := newRotators(t, h, hook)
			process := dbtest.OtherProcess(t, h.pool)
			var res *response
			var done sync.WaitGroup
			hook.once(func() {
				edited := make(chan struct{})
				done.Go(func() {
					defer close(edited)
					res = edit()
				})
				if waited := editOrWait(t, process, edited); waited != tc.waits {
					t.Errorf("the edit waited for the sync: %v, want %v", waited, tc.waits)
				}
			})
			_, err := r.sync.Sync(t.Context(), o.contoso)
			done.Wait()
			if !hook.ran.Load() {
				t.Fatal("the sync never wrote the mirror")
			}
			r.noDeadlock(t, h, err)
			if err != nil {
				t.Errorf("the sync: %v", err)
			}
			wantStatus(t, res, http.StatusOK)
		})
	}
}

// editOrWait waits until the edit is done, and returns false, or until a
// session waits for a lock, and returns true.
func editOrWait(t *testing.T, process *pgxpool.Pool, edited <-chan struct{}) bool {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		select {
		case <-edited:
			return false
		default:
		}
		var waiting bool
		if err := process.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock')`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			return true
		}
		if time.Now().After(deadline) {
			t.Fatal("the edit neither finished nor waited for a lock")
		}
	}
}

// TestSyncOfAnEntraTenantRegisteredAgainElsewhere covers an Entra tenant
// removed from its Organization and registered in another while it syncs
// (#319). The sync read it as the first Organization's: it finds it gone, and
// writes nothing into the other's mirror, which was never synced.
func TestSyncOfAnEntraTenantRegisteredAgainElsewhere(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	h.createOrg(avery, "Northwind", "northwind")
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	h.sync(contosoSeed.TenantID)
	// A full sync, which writes every app registration.
	h.exec(`UPDATE entra_tenants SET delta_link = NULL WHERE tenant_id = $1`, contosoSeed.TenantID)

	hook := &afterQuery{name: "RecordSyncStarted"}
	r := newRotators(t, h, hook)
	hook.once(func() {
		h.exec(`DELETE FROM entra_tenants WHERE tenant_id = $1`, contosoSeed.TenantID)
		h.registerFakeTenant(avery, "northwind", contosoSeed, "Contoso")
	})
	if _, err := r.sync.Sync(t.Context(), contosoSeed.TenantID); err != nil {
		t.Fatalf("the sync: %v", err)
	}
	if !hook.ran.Load() {
		t.Fatal("the sync never started")
	}
	if n := h.count(`SELECT count(*) FROM app_registrations a JOIN organizations o ON o.id = a.organization_id
		WHERE o.slug = 'northwind'`); n != 0 {
		t.Errorf("Contoso's sync wrote %d app registrations into Northwind's mirror", n)
	}
}
