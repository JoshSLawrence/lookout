package httpapi_test

import (
	"errors"
	"fmt"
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
		// check checks the Entra tenant once both are done; the sync
		// started after since.
		check func(t *testing.T, o *bindingsOrg, since time.Time)
	}{
		{"renaming it", func(_ *testing.T, o *bindingsOrg) func() *response {
			return func() *response {
				return o.h.call(o.avery, http.MethodPatch, "/api/v1/orgs/contoso/entra-tenants/"+o.contoso.String(),
					api.UpdateEntraTenantRequest{DisplayName: new("Contoso Ltd")})
			}
		}, false, func(t *testing.T, o *bindingsOrg, since time.Time) {
			// The name stays, and the sync, through the same connection,
			// records that it passed.
			if n := o.h.count(`SELECT count(*) FROM entra_tenants WHERE tenant_id = $1
				AND display_name = 'Contoso Ltd' AND last_sync_succeeded_at > $2`, o.contoso, since); n != 1 {
				t.Error("the new name was lost, or the sync wasn't recorded")
			}
		}},
		{"replacing its client secret", func(_ *testing.T, o *bindingsOrg) func() *response {
			return func() *response {
				// Once the sync has read Entra through the old one.
				o.h.graph.AddTenant(azure.FakeTenantSeed{
					TenantID: o.contoso, DisplayName: "Contoso", ClientID: o.conn.AppId, ClientSecret: newSecret, WriteMode: azure.WriteModeTenantWide,
				})
				return o.h.call(o.avery, http.MethodPatch, "/api/v1/orgs/contoso/entra-tenants/"+o.contoso.String(),
					api.UpdateEntraTenantRequest{ClientSecret: new(newSecret)})
			}
		}, false, func(t *testing.T, o *bindingsOrg, since time.Time) {
			// The sync ran through the old connection, so it records
			// nothing: the next sync, due at once, is a full one through the
			// new connection.
			if n := o.h.count(`SELECT count(*) FROM entra_tenants WHERE tenant_id = $1
				AND delta_link IS NULL AND last_sync_finished_at IS NULL`, o.contoso); n != 1 {
				t.Error("a sync through the old connection was recorded on the new one")
			}
		}},
		{"turning its self-rotation off", func(_ *testing.T, o *bindingsOrg) func() *response {
			return func() *response {
				return o.h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/entra-tenants/"+o.contoso.String()+"/self-rotation",
					api.SetSelfRotationRequest{Enabled: false})
			}
		}, false, func(t *testing.T, o *bindingsOrg, since time.Time) {
			wantSelfRotation(t, o, false, since)
		}},
		{"turning on its self-rotation for the first time", func(_ *testing.T, o *bindingsOrg) func() *response {
			// It has none yet, so turning it on creates it.
			o.h.exec(`DELETE FROM connection_self_rotations WHERE entra_tenant_id = $1`, o.contoso)
			return func() *response {
				return o.h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/entra-tenants/"+o.contoso.String()+"/self-rotation",
					api.SetSelfRotationRequest{Enabled: true})
			}
		}, false, func(t *testing.T, o *bindingsOrg, since time.Time) {
			wantSelfRotation(t, o, true, since)
		}},
		{"changing its client ID", func(_ *testing.T, o *bindingsOrg) func() *response {
			return func() *response {
				// Once the sync has read Entra through the old one.
				o.h.graph.AddTenant(azure.FakeTenantSeed{
					TenantID: o.contoso, DisplayName: "Contoso", ClientID: o.crm.AppId, ClientSecret: newSecret, WriteMode: azure.WriteModeTenantWide,
				})
				return o.h.call(o.avery, http.MethodPatch, "/api/v1/orgs/contoso/entra-tenants/"+o.contoso.String(),
					api.UpdateEntraTenantRequest{ClientId: &o.crm.AppId, ClientSecret: new(newSecret)})
			}
		}, true, func(t *testing.T, o *bindingsOrg, _ time.Time) {
			// It waited for the sync, then replaced the connection.
			if n := o.h.count(`SELECT count(*) FROM entra_tenants WHERE tenant_id = $1
				AND client_id = $2 AND delta_link IS NULL AND last_sync_finished_at IS NULL`, o.contoso, o.crm.AppId); n != 1 {
				t.Error("the connection wasn't replaced after the sync")
			}
		}},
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
			var since time.Time
			if err := h.pool.QueryRow(t.Context(), `SELECT now()`).Scan(&since); err != nil {
				t.Fatal(err)
			}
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
			tc.check(t, o, since)
		})
	}
}

// wantSelfRotation fails the test unless the Entra connection's self-rotation
// is enabled, or not, and the sync, which started after since, was recorded.
func wantSelfRotation(t *testing.T, o *bindingsOrg, enabled bool, since time.Time) {
	t.Helper()
	if n := o.h.count(`SELECT count(*) FROM connection_self_rotations WHERE entra_tenant_id = $1 AND enabled = $2`, o.contoso, enabled); n != 1 {
		t.Errorf("%d self-rotations of the Entra connection with enabled %v, want 1", n, enabled)
	}
	if n := o.h.count(`SELECT count(*) FROM entra_tenants WHERE tenant_id = $1 AND last_sync_succeeded_at > $2`, o.contoso, since); n != 1 {
		t.Error("the sync wasn't recorded")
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

// TestSyncWaitsToRecordForAnEditInFlight covers an edit that has locked the
// Entra tenant for no key update, and not yet committed, when the sync comes to
// record what it found (#319). The sync waits for it, then records, and the
// edit stays.
func TestSyncWaitsToRecordForAnEditInFlight(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	h.exec(`UPDATE entra_tenants SET delta_link = NULL WHERE tenant_id = $1`, o.contoso)
	var since time.Time
	if err := h.pool.QueryRow(t.Context(), `SELECT now()`).Scan(&since); err != nil {
		t.Fatal(err)
	}
	hook := &afterQuery{name: "DropRemovedClientSecretsOfTenant"}
	r := newRotators(t, h, hook)
	process := dbtest.OtherProcess(t, h.pool)
	waited := make(chan error, 1)
	hook.once(func() {
		// An edit, as GetEntraTenantForNoKeyUpdate locks it, made and not
		// yet committed.
		tx, err := process.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, sql := range []string{
			`SELECT tenant_id FROM entra_tenants WHERE tenant_id = $1 FOR NO KEY UPDATE`,
			`UPDATE entra_tenants SET display_name = 'Contoso Ltd' WHERE tenant_id = $1`,
		} {
			if _, err := tx.Exec(t.Context(), sql, o.contoso); err != nil {
				t.Fatal(err)
			}
		}
		// It commits once the sync waits for it.
		go func() {
			err := waitForWaiter(t.Context(), process)
			if cerr := tx.Commit(t.Context()); err == nil {
				err = cerr
			}
			waited <- err
		}()
	})
	if _, err := r.sync.Sync(t.Context(), o.contoso); err != nil {
		t.Fatalf("the sync: %v", err)
	}
	switch err := <-waited; {
	case errors.Is(err, errNeverWaited):
		t.Fatal("the sync recorded what it found without waiting for the edit")
	case err != nil:
		t.Fatal(err)
	}
	if n := h.count(`SELECT count(*) FROM entra_tenants WHERE tenant_id = $1
		AND display_name = 'Contoso Ltd' AND last_sync_succeeded_at > $2`, o.contoso, since); n != 1 {
		t.Error("the edit was lost, or the sync wasn't recorded")
	}
}

// TestEntraConnectionChangedWhileSaving covers an Organization admin's save
// of the Entra connection, naming the client ID it read, after someone else
// changed the client ID and before the save locks the Entra tenant (#319). The
// save took the lock that keeps a sync's write to the mirror going, for no key
// update, as it didn't change the client ID as read: it must not change it now.
// It fails as the connection changed, with or without a client secret, and
// leaves the other change.
func TestEntraConnectionChangedWhileSaving(t *testing.T) {
	t.Parallel()
	const newSecret = "fake-contoso-new-connection-value"
	for _, withSecret := range []bool{true, false} {
		t.Run(fmt.Sprintf("with a client secret: %v", withSecret), func(t *testing.T) {
			parallel(t)
			// The API's pool, traced, so the other change comes just after
			// the save reads the Entra tenant, before its transaction.
			hook := &afterQuery{name: "GetEntraTenant"}
			cfg := dbtest.Migrated(t).App.Config()
			cfg.ConnConfig.Tracer = hook
			pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(pool.Close)
			o := newBindingsOrgWith(t, harnessOptions{pool: pool})
			h := o.h
			read := o.conn.AppId
			req := api.UpdateEntraTenantRequest{ClientId: &read}
			if withSecret {
				h.graph.AddTenant(azure.FakeTenantSeed{
					TenantID: o.contoso, DisplayName: "Contoso", ClientID: read, ClientSecret: newSecret, WriteMode: azure.WriteModeTenantWide,
				})
				req.ClientSecret = new(newSecret)
			}
			// Another process: the API's pool may have no connection to spare.
			other := dbtest.OtherProcess(t, h.pool)
			hook.once(func() {
				if _, err := other.Exec(t.Context(), `UPDATE entra_tenants SET client_id = $2 WHERE tenant_id = $1`, o.contoso, o.crm.AppId); err != nil {
					t.Error(err)
				}
			})
			res := h.call(o.avery, http.MethodPatch, "/api/v1/orgs/contoso/entra-tenants/"+o.contoso.String(), req)
			if !hook.ran.Load() {
				t.Fatal("the save never read the Entra tenant")
			}
			wantError(t, res, http.StatusConflict, "connection_changed")
			if n := h.count(`SELECT count(*) FROM entra_tenants WHERE tenant_id = $1 AND client_id = $2`, o.contoso, o.crm.AppId); n != 1 {
				t.Error("the save changed the client ID back")
			}
		})
	}
}
