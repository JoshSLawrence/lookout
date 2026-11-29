package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/riverqueue/river/rivertest"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/lifecycle"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// List sync: an Entra tenant that has no delta queries, such as an Azure AD
// B2C tenant, is synced by reading every app registration (#299).

// syncMode is how the Entra tenant is synced, as its row says.
func (h *harness) syncMode(tenantID uuid.UUID) string {
	h.t.Helper()
	var mode string
	if err := h.pool.QueryRow(h.t.Context(), `SELECT sync_mode FROM entra_tenants WHERE tenant_id = $1`, tenantID).Scan(&mode); err != nil {
		h.t.Fatal(err)
	}
	return mode
}

// switchedToListSync returns the audit entries since last that say the Entra
// tenant switched to list sync.
func (h *harness) switchedToListSync(last int64) []auditEntry {
	h.t.Helper()
	var out []auditEntry
	for _, e := range h.auditEntriesAfter(last) {
		if e.action == string(audit.EntraTenantSwitchedToListSync) {
			out = append(out, e)
		}
	}
	return out
}

// mirroredSecret reports whether the mirror has the client secret.
func (h *harness) mirroredSecret(tenantID, objectID, keyID uuid.UUID) bool {
	h.t.Helper()
	var ok bool
	if err := h.pool.QueryRow(h.t.Context(), `
		SELECT EXISTS (SELECT 1 FROM client_secrets s JOIN app_registrations a ON a.id = s.app_registration_id
			WHERE a.entra_tenant_id = $1 AND a.object_id = $2 AND s.key_id = $3)`, tenantID, objectID, keyID).Scan(&ok); err != nil {
		h.t.Fatal(err)
	}
	return ok
}

// mirrorSecret puts a client secret in the mirror, first mirrored ago ago, as a
// rotation that just created it does (by the database's clock), or a sync
// long since.
func (h *harness) mirrorSecret(tenantID, objectID, keyID uuid.UUID, ago time.Duration) {
	h.t.Helper()
	h.exec(`INSERT INTO client_secrets (app_registration_id, key_id, display_name, first_synced_at)
		SELECT id, $3, 'mirrored', now() - make_interval(secs => $4) FROM app_registrations WHERE entra_tenant_id = $1 AND object_id = $2`,
		tenantID, objectID, keyID, ago.Seconds())
}

// ageMirror makes everything the mirror holds of the Entra tenant look first
// mirrored long ago, past entra.ListSyncGrace.
func (h *harness) ageMirror(tenantID uuid.UUID) {
	h.t.Helper()
	h.exec(`UPDATE client_secrets SET first_synced_at = now() - interval '1 day'
		WHERE app_registration_id IN (SELECT id FROM app_registrations WHERE entra_tenant_id = $1)`, tenantID)
}

func (h *harness) mirroredApp(b *browser, name string) *api.AppRegistration {
	h.t.Helper()
	return findApp(h.appRegistrations(b, "contoso", ""), name)
}

func TestListSyncWhenDeltaQueriesAreRefused(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	clock := h.useSyncClock()
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	tid := contosoSeed.TenantID
	h.graph.SetDeltaUnsupported(tid, true)

	// The first sync falls back in the same run, and passes.
	last := h.lastAuditID()
	first := h.sync(tid)
	if first.Kind != entra.KindList || first.Upserted != len(h.graph.Applications(tid)) {
		t.Fatalf("first sync = %+v, want a list sync of %d", first, len(h.graph.Applications(tid)))
	}
	if got := h.graph.DeltaQueries(tid); got != 1 {
		t.Errorf("the first sync sent %d delta queries, want 1", got)
	}
	if mode := h.syncMode(tid); mode != "list" {
		t.Errorf("sync_mode = %q, want list", mode)
	}
	tenant := h.entraTenant(avery, "contoso", tid)
	if tenant.Sync.LastSucceededAt == nil || tenant.Sync.LastError != nil || tenant.Sync.LastFullSyncAt == nil ||
		tenant.AppRegistrationCount != len(h.graph.Applications(tid)) {
		t.Errorf("after the first sync: %+v, %d app registrations", tenant.Sync, tenant.AppRegistrationCount)
	}
	// The nightly checks ran: the policy was read.
	if p := tenant.PasswordLifetime; p.Status != "set" || p.Days == nil || *p.Days != 365 {
		t.Errorf("password lifetime = %+v, want read", p)
	}
	payroll := h.mirroredApp(avery, "Contoso Payroll API")
	if payroll == nil || len(payroll.ClientSecrets) != 2 || len(payroll.OwnerObjectIds) != 1 {
		t.Fatalf("Contoso Payroll API = %+v", payroll)
	}
	// Recorded once, by Lookout, on the Entra tenant.
	entries := h.switchedToListSync(last)
	if len(entries) != 1 {
		t.Fatalf("wrote %d switch entries, want 1", len(entries))
	}
	if e := entries[0]; e.role != string(audit.RoleSystem) || e.actor != nil || e.targetType != audit.TargetEntraTenant ||
		e.targetID != tid.String() || !sameID(e.tenant, &tid) || !strings.Contains(string(e.details), `"displayName": "Contoso"`) {
		t.Errorf("switch entry = %s", e)
	}

	// Changes arrive at the next list sync, which sends no delta query.
	hr := h.mirroredApp(avery, "Contoso HR Portal")
	added := h.graph.AddApplication(tid, azure.FakeApp{
		DisplayName: "Contoso New Service", Owners: []uuid.UUID{uuid.New()},
		ClientSecrets: []azure.FakeCredential{{DisplayName: "new", Lifetime: 30 * day}},
	})
	newSecret := h.graph.AddClientSecret(tid, hr.ObjectId, azure.FakeCredential{DisplayName: "rotated", Lifetime: 90 * day})
	h.graph.RemoveClientSecret(tid, hr.ObjectId, hr.ClientSecrets[0].KeyId)
	h.graph.RemoveApplication(tid, payroll.ObjectId)
	h.graph.RenameApplication(tid, added.ObjectID, "Contoso Newer Service")
	// An owner change waits for the owners refresh, as with delta queries.
	export := h.mirroredApp(avery, "Contoso Data Export")
	owner := uuid.New()
	h.graph.SetOwners(tid, export.ObjectId, []uuid.UUID{owner})
	h.ageMirror(tid)

	last = h.lastAuditID()
	if res := h.sync(tid); res.Kind != entra.KindList || res.Deleted != 1 {
		t.Errorf("second sync = %+v, want a list sync that deletes 1", res)
	}
	if got := h.graph.DeltaQueries(tid); got != 1 {
		t.Errorf("after the second sync, %d delta queries in all, want still 1", got)
	}
	if n := len(h.switchedToListSync(last)); n != 0 {
		t.Errorf("the second sync wrote %d switch entries, want none", n)
	}
	if a := h.mirroredApp(avery, "Contoso Newer Service"); a == nil || a.ObjectId != added.ObjectID || len(a.ClientSecrets) != 1 || len(a.OwnerObjectIds) != 1 {
		t.Errorf("added app registration = %+v, want it with its client secret and owner", a)
	}
	if a := h.mirroredApp(avery, "Contoso Payroll API"); a == nil || a.DeletedInEntraAt == nil {
		t.Errorf("deleted app registration = %+v, want deletedInEntraAt", a)
	}
	if a := h.mirroredApp(avery, "Contoso HR Portal"); a == nil || len(a.ClientSecrets) != 1 || a.ClientSecrets[0].KeyId != newSecret.KeyID {
		t.Errorf("HR Portal = %+v, want only the new client secret", a)
	}
	if a := h.mirroredApp(avery, "Contoso Data Export"); a == nil || slices.Contains(a.OwnerObjectIds, owner) {
		t.Errorf("Data Export's owners = %+v, want them as they were until the owners refresh", a)
	}

	// Once the owners refresh is due, a list sync reads them all.
	clock.Set(clock.Now().Add(entra.OwnersRefreshInterval + time.Minute))
	if res := h.sync(tid); res.Kind != entra.KindList || res.OwnersChanged != 1 {
		t.Errorf("sync after the owners refresh interval = %+v, want 1 owner change", res)
	}
	if a := h.mirroredApp(avery, "Contoso Data Export"); a == nil || !slices.Equal(a.OwnerObjectIds, []uuid.UUID{owner}) {
		t.Errorf("Data Export after the owners refresh = %+v", a)
	}

	// Restored, it's back.
	h.graph.RestoreApplication(tid, payroll.ObjectId)
	h.sync(tid)
	if a := h.mirroredApp(avery, "Contoso Payroll API"); a == nil || a.DeletedInEntraAt != nil {
		t.Errorf("restored app registration = %+v", a)
	}

	// The nightly one is a list sync too, which checks everything.
	h.graph.SetPasswordLifetime(tid, azure.PasswordLifetime{Status: azure.PasswordLifetimeSet, MaxLifetime: "P90D", Days: 90})
	h.exec(`UPDATE entra_tenants SET last_full_sync_at = $2 WHERE tenant_id = $1`, tid, clock.Now().Add(-2*day))
	if res := h.sync(tid); res.Kind != entra.KindList {
		t.Errorf("the nightly sync was %s, want list", res.Kind)
	}
	if got := h.entraTenant(avery, "contoso", tid); got.PasswordLifetime.Days == nil || *got.PasswordLifetime.Days != 90 ||
		got.Sync.LastFullSyncAt == nil || !got.Sync.LastFullSyncAt.Equal(clock.Now()) {
		t.Errorf("after the nightly list sync: %+v, %+v", got.PasswordLifetime, got.Sync)
	}
	if got := h.graph.DeltaQueries(tid); got != 1 {
		t.Errorf("%d delta queries in all, want still 1", got)
	}

	// A tenant that doesn't offer the app management policy syncs, and says
	// so, rather than advise a permission.
	h.graph.SetPasswordLifetime(tid, azure.PasswordLifetime{Status: azure.PasswordLifetimeUnsupported})
	h.exec(`UPDATE entra_tenants SET last_full_sync_at = $2 WHERE tenant_id = $1`, tid, clock.Now().Add(-2*day))
	h.sync(tid)
	if p := h.entraTenant(avery, "contoso", tid).PasswordLifetime; p.Status != api.PasswordLifetimeStatusUnsupported || p.Days != nil {
		t.Errorf("password lifetime = %+v, want unsupported", p)
	}
}

// deltaFailingGraph is the fake Graph, except that delta queries fail with
// err.
type deltaFailingGraph struct {
	azure.Graph
	err error
}

func (g deltaFailingGraph) Tenant(c azure.Credentials) azure.TenantGraph {
	return deltaFailingTenant{g.Graph.Tenant(c), g.err}
}

type deltaFailingTenant struct {
	azure.TenantGraph
	err error
}

func (t deltaFailingTenant) ApplicationsDelta(context.Context, string) (azure.Delta, error) {
	return azure.Delta{}, t.err
}

// Only a refusal of delta queries as unsupported switches an Entra tenant to
// list sync: any other failure is an ordinary failed sync.
func TestOtherDeltaFailuresDontSwitchToListSync(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	tid := contosoSeed.TenantID

	for name, err := range map[string]error{
		"another 400": &azure.GraphError{Status: http.StatusBadRequest, Code: "Request_BadRequest", Message: "Invalid filter clause"},
		"a 5xx": &azure.ConnectionError{Problem: azure.ProblemUnreachable, Err: &azure.GraphError{
			Status: http.StatusServiceUnavailable, Code: "Request_UnsupportedQuery", Message: "Change enumeration is not supported for requested tenant.",
		}},
		"a 429": &azure.GraphError{Status: http.StatusTooManyRequests, Code: "TooManyRequests"},
	} {
		t.Run(name, func(t *testing.T) {
			syncer := entra.NewSyncer(h.pool, h.keys, deltaFailingGraph{h.graph, err}, nil, slog.New(slog.DiscardHandler))
			last := h.lastAuditID()
			if _, got := syncer.Sync(rivertest.WorkContext(t.Context(), h.jobs), tid); !errors.Is(got, err) {
				t.Errorf("sync = %v, want it to fail with %v", got, err)
			}
			if mode := h.syncMode(tid); mode != "delta" {
				t.Errorf("sync_mode = %q, want delta", mode)
			}
			if n := len(h.switchedToListSync(last)); n != 0 {
				t.Errorf("wrote %d switch entries, want none", n)
			}
			if s := h.entraTenant(avery, "contoso", tid).Sync; s.LastError == nil || s.LastSucceededAt != nil {
				t.Errorf("sync status = %+v, want failed", s)
			}
		})
	}
}

// Saving the connection makes Lookout try a delta query again: an Entra tenant
// that has none switches back to list sync at its next sync, and says so.
func TestSavingTheConnectionRetriesDeltaQueries(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	h.useSyncClock()
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	tid := contosoSeed.TenantID
	h.graph.SetDeltaUnsupported(tid, true)
	h.sync(tid)
	if mode := h.syncMode(tid); mode != "list" {
		t.Fatalf("sync_mode = %q, want list", mode)
	}

	wantStatus(t, h.call(avery, http.MethodPatch, "/api/v1/orgs/contoso/entra-tenants/"+tid.String(),
		api.UpdateEntraTenantRequest{ClientSecret: new(contosoSeed.ClientSecret)}), http.StatusOK)
	if mode := h.syncMode(tid); mode != "delta" {
		t.Errorf("after saving the connection, sync_mode = %q, want delta", mode)
	}
	last := h.lastAuditID()
	if res := h.sync(tid); res.Kind != entra.KindList {
		t.Errorf("sync after saving = %+v, want a list sync", res)
	}
	if got := h.graph.DeltaQueries(tid); got != 2 {
		t.Errorf("%d delta queries in all, want 2: one after saving", got)
	}
	if n := len(h.switchedToListSync(last)); n != 1 || h.syncMode(tid) != "list" {
		t.Errorf("after saving and syncing: %d switch entries and sync_mode %q, want 1 and list", n, h.syncMode(tid))
	}

	// One that has delta queries again keeps them.
	wantStatus(t, h.call(avery, http.MethodPatch, "/api/v1/orgs/contoso/entra-tenants/"+tid.String(),
		api.UpdateEntraTenantRequest{ClientSecret: new(contosoSeed.ClientSecret)}), http.StatusOK)
	h.graph.SetDeltaUnsupported(tid, false)
	if res := h.sync(tid); res.Kind != entra.KindFull || h.syncMode(tid) != "delta" {
		t.Errorf("sync with delta queries back = %+v, sync_mode %q; want a full sync, delta", res, h.syncMode(tid))
	}
}

// A list isn't a snapshot, so a list sync trusts what it lacks only so far.
func TestListSyncGuards(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	h.useSyncClock()
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	tid := contosoSeed.TenantID
	h.graph.SetDeltaUnsupported(tid, true)
	h.sync(tid)
	h.ageMirror(tid)
	payroll := h.mirroredApp(avery, "Contoso Payroll API")
	hr := h.mirroredApp(avery, "Contoso HR Portal")
	conn := h.mirroredApp(avery, azure.FakeConnectionAppName)

	t.Run("an app registration the list lacks is deleted only once a read of it answers 404", func(t *testing.T) {
		h.graph.HideFromList(tid, payroll.ObjectId, true)
		defer h.graph.HideFromList(tid, payroll.ObjectId, false)
		h.graph.RenameApplication(tid, payroll.ObjectId, "Contoso Payroll API v2")
		if res := h.sync(tid); res.Deleted != 0 {
			t.Errorf("sync = %+v, want nothing deleted", res)
		}
		// It's mirrored as the read found it.
		if a := h.mirroredApp(avery, "Contoso Payroll API v2"); a == nil || a.DeletedInEntraAt != nil || len(a.ClientSecrets) != 2 {
			t.Errorf("an app registration the list lacked but a read found = %+v", a)
		}

		// A read that fails fails the sync, which writes nothing.
		h.graph.FailApplicationReads(tid, payroll.ObjectId, true)
		defer h.graph.FailApplicationReads(tid, payroll.ObjectId, false)
		h.graph.RenameApplication(tid, hr.ObjectId, "Contoso HR Portal v2")
		if _, err := h.syncer.Sync(t.Context(), tid); err == nil || azure.ProblemOf(err) != azure.ProblemUnreachable {
			t.Errorf("sync with a read failing = %v, want it to fail as unreachable", err)
		}
		if a := h.mirroredApp(avery, "Contoso Payroll API v2"); a == nil || a.DeletedInEntraAt != nil {
			t.Errorf("after a read failed: %+v, want it still there", a)
		}
		if a := h.mirroredApp(avery, "Contoso HR Portal v2"); a != nil {
			t.Errorf("a sync that failed wrote %+v", a)
		}
		h.graph.FailApplicationReads(tid, payroll.ObjectId, false)

		// Gone, it's deleted.
		h.graph.RemoveApplication(tid, payroll.ObjectId)
		if res := h.sync(tid); res.Deleted != 1 {
			t.Errorf("sync = %+v, want 1 deleted", res)
		}
		if a := h.mirroredApp(avery, "Contoso Payroll API v2"); a == nil || a.DeletedInEntraAt == nil {
			t.Errorf("deleted app registration = %+v", a)
		}
	})

	t.Run("a list without the connection's own app registration is discarded", func(t *testing.T) {
		h.graph.HideFromList(tid, conn.ObjectId, true)
		defer h.graph.HideFromList(tid, conn.ObjectId, false)
		h.graph.RenameApplication(tid, hr.ObjectId, "Contoso HR Portal v3")
		before := h.appRegistrations(avery, "contoso", "")
		if _, err := h.syncer.Sync(t.Context(), tid); err == nil {
			t.Fatal("a sync of an incomplete list passed")
		}
		if after := h.appRegistrations(avery, "contoso", ""); len(after) != len(before) || findApp(after, "Contoso HR Portal v3") != nil {
			t.Errorf("a discarded list changed the mirror")
		}
		s := h.entraTenant(avery, "contoso", tid).Sync
		if s.LastError == nil || !strings.Contains(*s.LastError, "without this connection's own") {
			t.Errorf("last error = %v, want what to do about an incomplete list", s.LastError)
		}
		// It may pass: one failure doesn't make the connection failing.
		var failingSince *time.Time
		var problem *string
		if err := h.pool.QueryRow(t.Context(), `SELECT sync_failing_since, last_sync_problem FROM entra_tenants WHERE tenant_id = $1`, tid).
			Scan(&failingSince, &problem); err != nil {
			t.Fatal(err)
		}
		if failingSince != nil || problem == nil || *problem != string(azure.ProblemFailed) {
			t.Errorf("failing since %v, problem %v; want not failing, for what may pass", failingSince, problem)
		}
		h.graph.HideFromList(tid, conn.ObjectId, false)
		h.sync(tid)
		if findApp(h.appRegistrations(avery, "contoso", ""), "Contoso HR Portal v3") == nil {
			t.Error("the next complete list wasn't mirrored")
		}
	})

	t.Run("a client secret first mirrored under 10 minutes ago is never dropped", func(t *testing.T) {
		recent, old := uuid.New(), uuid.New()
		h.mirrorSecret(tid, hr.ObjectId, recent, time.Minute)
		h.mirrorSecret(tid, hr.ObjectId, old, entra.ListSyncGrace+time.Minute)
		h.sync(tid)
		if !h.mirroredSecret(tid, hr.ObjectId, recent) {
			t.Error("a list sync dropped a client secret first mirrored a minute before it")
		}
		if h.mirroredSecret(tid, hr.ObjectId, old) {
			t.Error("a list sync kept a client secret Entra doesn't have, first mirrored 11 minutes before it")
		}
	})
}

// racingGraph is the fake Graph, except that each time a sync has read the
// app registrations, the hook runs, as a rotation that creates a client
// secret meanwhile would.
type racingGraph struct {
	azure.Graph
	after func()
}

func (g racingGraph) Tenant(c azure.Credentials) azure.TenantGraph {
	return racingTenant{g.Graph.Tenant(c), g.after}
}

type racingTenant struct {
	azure.TenantGraph
	after func()
}

func (t racingTenant) Applications(ctx context.Context) ([]azure.Application, error) {
	apps, err := t.TenantGraph.Applications(ctx)
	t.after()
	return apps, err
}

func (t racingTenant) ApplicationsDelta(ctx context.Context, link string) (azure.Delta, error) {
	d, err := t.TenantGraph.ApplicationsDelta(ctx, link)
	t.after()
	return d, err
}

// A rotation mirrors the client secret it creates at once. A sync that read
// Entra before the rotation created it, and writes after, must not drop it:
// a list sync, which reads every app registration every few minutes, would
// otherwise do so often, and the nightly full sync now and then.
func TestSyncKeepsAClientSecretCreatedWhileItRead(t *testing.T) {
	parallel(t)
	for _, delta := range []bool{false, true} {
		name := "list sync"
		if delta {
			name = "full sync"
		}
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, harnessOptions{})
			avery := h.signedIn("operator")
			h.createOrg(avery, "Contoso", "contoso")
			h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
			tid := contosoSeed.TenantID
			h.graph.SetDeltaUnsupported(tid, !delta)
			h.sync(tid)
			h.ageMirror(tid)
			hr := h.mirroredApp(avery, "Contoso HR Portal")

			var created azure.ClientSecret
			race := func() {
				if created.KeyID != uuid.Nil {
					return
				}
				// What a rotation does: addPassword, then the mirror, at once.
				created = h.graph.AddClientSecret(tid, hr.ObjectId, azure.FakeCredential{DisplayName: "rotated", Lifetime: 90 * day})
				h.mirrorSecret(tid, hr.ObjectId, created.KeyID, 0)
			}
			syncer := entra.NewSyncer(h.pool, h.keys, racingGraph{h.graph, race}, nil, slog.New(slog.DiscardHandler))
			if delta {
				h.exec(`UPDATE entra_tenants SET delta_link = NULL WHERE tenant_id = $1`, tid)
			}
			res, err := syncer.Sync(rivertest.WorkContext(t.Context(), h.jobs), tid)
			if err != nil || (delta && res.Kind != entra.KindFull) || (!delta && res.Kind != entra.KindList) {
				t.Fatalf("sync = %+v, %v", res, err)
			}
			if !h.mirroredSecret(tid, hr.ObjectId, created.KeyID) {
				t.Errorf("the %s dropped a client secret a rotation created and mirrored while it read Entra", name)
			}
			// The next sync reads it, and it stays.
			h.sync(tid)
			if !h.mirroredSecret(tid, hr.ObjectId, created.KeyID) {
				t.Error("the next sync dropped it")
			}
		})
	}
}

// An Entra tenant with a list sync is due every list sync interval, 5
// minutes to start with, whatever its Organization's sync interval.
func TestListSyncSchedule(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	org := h.createOrg(avery, "Contoso", "contoso")
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	tid := contosoSeed.TenantID
	h.graph.SetDeltaUnsupported(tid, true)
	h.sync(tid)

	due := func() bool {
		ids, err := h.syncer.DueTenants(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return slices.Contains(ids, tid)
	}
	if got := h.defaults(avery, "contoso").ListSyncIntervalSeconds; got != tenancy.DefaultListSyncIntervalSeconds {
		t.Errorf("a new Organization's list sync interval = %d, want 300", got)
	}
	h.exec(`UPDATE entra_tenants SET last_sync_finished_at = now() - interval '61 seconds' WHERE tenant_id = $1`, tid)
	if due() {
		t.Error("a list sync tenant was due 61 seconds after its last sync")
	}
	h.exec(`UPDATE entra_tenants SET last_sync_finished_at = now() - interval '290 seconds' WHERE tenant_id = $1`, tid)
	if due() {
		t.Error("a list sync tenant was due before its 5-minute list sync interval")
	}
	h.exec(`UPDATE entra_tenants SET last_sync_finished_at = now() - interval '301 seconds' WHERE tenant_id = $1`, tid)
	if !due() {
		t.Error("a list sync tenant wasn't due after its 5-minute list sync interval")
	}
	// Not held back by a longer Organization sync interval.
	h.exec(`UPDATE organizations SET sync_interval_seconds = 1800 WHERE id = $1`, org.Id)
	if !due() {
		t.Error("a list sync tenant waited for its Organization's 30-minute sync interval")
	}
}

// listFailingGraph is the fake Graph, except that listing app registrations,
// or with owners, reading every app registration's Entra owners, fails as
// Graph unavailable does. during, if set, runs as the list is read.
type listFailingGraph struct {
	azure.Graph
	owners bool
	during func()
}

func (g listFailingGraph) Tenant(c azure.Credentials) azure.TenantGraph {
	return listFailingTenant{g.Graph.Tenant(c), g.owners, g.during}
}

type listFailingTenant struct {
	azure.TenantGraph
	owners bool
	during func()
}

var errGraphUnavailable = &azure.ConnectionError{Problem: azure.ProblemUnreachable, Err: &azure.GraphError{
	Status: http.StatusServiceUnavailable, Code: "serviceUnavailable", Message: "fake: try again later",
}}

func (t listFailingTenant) Applications(ctx context.Context) ([]azure.Application, error) {
	if t.during != nil {
		t.during()
	}
	if t.owners {
		return t.TenantGraph.Applications(ctx)
	}
	return nil, errGraphUnavailable
}

func (t listFailingTenant) AllOwners(ctx context.Context) (map[uuid.UUID][]uuid.UUID, error) {
	if t.owners {
		return nil, errGraphUnavailable
	}
	return t.TenantGraph.AllOwners(ctx)
}

// A sync that falls back to a list sync and then fails still records the
// switch, so the tenant's Sync row says list sync, and when it switched, as
// soon as Graph refuses a delta query: the Entra tenant has list syncs, and the
// list sync interval, from then on, and one audit entry says so. The next sync
// is a list sync, with no delta query, and records no second switch.
func TestAFailedFallbackRecordsTheSwitch(t *testing.T) {
	parallel(t)
	for name, owners := range map[string]bool{"the list fails": false, "reading the owners fails": true} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, harnessOptions{})
			avery := h.signedIn("operator")
			h.createOrg(avery, "Contoso", "contoso")
			h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
			tid := contosoSeed.TenantID
			h.graph.SetDeltaUnsupported(tid, true)

			syncer := entra.NewSyncer(h.pool, h.keys, listFailingGraph{Graph: h.graph, owners: owners}, nil, slog.New(slog.DiscardHandler))
			last := h.lastAuditID()
			res, err := syncer.Sync(rivertest.WorkContext(t.Context(), h.jobs), tid)
			if !errors.Is(err, errGraphUnavailable) || res.Kind != entra.KindList {
				t.Errorf("sync = %+v, %v; want a list sync that fails as Graph unavailable", res, err)
			}
			s := h.entraTenant(avery, "contoso", tid).Sync
			if s.Mode != api.List || s.ModeChangedAt == nil {
				t.Errorf("sync mode %q, switched at %v; want list, with when", s.Mode, s.ModeChangedAt)
			}
			if s.LastError == nil || s.LastSucceededAt != nil || s.LastErrorAt == nil {
				t.Errorf("sync status = %+v, want failed", s)
			}
			if n := len(h.switchedToListSync(last)); n != 1 {
				t.Errorf("wrote %d switch entries, want 1", n)
			}
			if n := len(h.appRegistrations(avery, "contoso", "")); n != 0 {
				t.Errorf("a failed sync mirrored %d app registrations", n)
			}

			// The next sync is a list sync, which, passing, records no second
			// switch, and keeps when it switched.
			h.sync(tid)
			if got := h.graph.DeltaQueries(tid); got != 1 {
				t.Errorf("%d delta queries in all, want only the refused one", got)
			}
			after := h.entraTenant(avery, "contoso", tid).Sync
			if n := len(h.switchedToListSync(last)); n != 1 || after.Mode != api.List || after.LastSucceededAt == nil {
				t.Errorf("after a sync that passed: %d switch entries, sync %+v; want 1, list, passed", n, after)
			}
			if after.ModeChangedAt == nil || s.ModeChangedAt == nil || !after.ModeChangedAt.Equal(*s.ModeChangedAt) {
				t.Errorf("after a sync that passed: switched at %v, want %v still", after.ModeChangedAt, s.ModeChangedAt)
			}
		})
	}
}

// A sync that falls back to a list sync and fails records no switch if the
// connection was saved meanwhile, which sets the tenant back to delta queries:
// the next sync tries a delta query with the new connection.
func TestAFailedFallbackRecordsNoSwitchOverASavedConnection(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	tid := contosoSeed.TenantID
	h.graph.SetDeltaUnsupported(tid, true)

	// As saving the connection does, for what the sync stores.
	saved := func() { h.exec(`UPDATE entra_tenants SET client_secret_set_at = now() WHERE tenant_id = $1`, tid) }
	syncer := entra.NewSyncer(h.pool, h.keys, listFailingGraph{Graph: h.graph, during: saved}, nil, slog.New(slog.DiscardHandler))
	last := h.lastAuditID()
	if _, err := syncer.Sync(rivertest.WorkContext(t.Context(), h.jobs), tid); !errors.Is(err, errGraphUnavailable) {
		t.Fatalf("sync: %v, want it to fail as Graph unavailable", err)
	}
	if s := h.entraTenant(avery, "contoso", tid).Sync; s.Mode != api.Delta || s.ModeChangedAt != nil {
		t.Errorf("sync mode %q, switched at %v; want delta, never switched", s.Mode, s.ModeChangedAt)
	}
	if n := len(h.switchedToListSync(last)); n != 0 {
		t.Errorf("wrote %d switch entries, want none", n)
	}
}

// A tenant that has had delta queries, and so has a delta link, never switches
// to list sync, even when Graph refuses a delta query from the start, at its
// nightly full sync or once its delta link has expired: the sync fails as any
// other. Only a tenant that has never had a delta link switches.
func TestADeltaTenantNeverSwitchesByAccident(t *testing.T) {
	parallel(t)
	for name, refuse := range map[string]func(h *harness, tid uuid.UUID){
		"the nightly full sync": func(h *harness, tid uuid.UUID) {
			h.exec(`UPDATE entra_tenants SET last_full_sync_at = now() - interval '2 days' WHERE tenant_id = $1`, tid)
		},
		"after its delta link expired": func(h *harness, tid uuid.UUID) { h.graph.ExpireDeltaLinks(tid) },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, harnessOptions{})
			avery := h.signedIn("operator")
			h.createOrg(avery, "Contoso", "contoso")
			h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
			tid := contosoSeed.TenantID
			h.sync(tid)
			h.sync(tid)
			before := h.graph.DeltaQueries(tid)

			h.graph.SetDeltaUnsupported(tid, true)
			refuse(h, tid)
			last := h.lastAuditID()
			res, err := h.syncer.Sync(rivertest.WorkContext(t.Context(), h.jobs), tid)
			if !errors.Is(err, azure.ErrDeltaUnsupported) || res.Kind != entra.KindFull {
				t.Errorf("sync = %+v, %v; want a full sync that fails, refused", res, err)
			}
			if got := h.graph.DeltaQueries(tid) - before; got < 1 {
				t.Errorf("sent %d delta queries, want the one from the start", got)
			}
			if mode := h.syncMode(tid); mode != "delta" {
				t.Errorf("sync_mode = %q, want delta", mode)
			}
			if n := len(h.switchedToListSync(last)); n != 0 {
				t.Errorf("wrote %d switch entries, want none", n)
			}
			if s := h.entraTenant(avery, "contoso", tid).Sync; s.LastError == nil || !strings.Contains(*s.LastError, "Request_UnsupportedQuery") {
				t.Errorf("sync status = %+v, want Graph's refusal as the last error", s)
			}
		})
	}
}

// laggingGraph is the fake Graph, except that, once lagging is set, every
// read of the app registration objectID still lists ghost, a client secret
// Lookout removed, as a Graph replica that hasn't caught up with the removal
// would. listed counts the reads that listed it.
type laggingGraph struct {
	azure.Graph
	objectID uuid.UUID
	ghost    azure.ClientSecret
	lagging  *bool
	listed   *int
}

func (g laggingGraph) Tenant(c azure.Credentials) azure.TenantGraph {
	return laggingTenant{TenantGraph: g.Graph.Tenant(c), g: g}
}

type laggingTenant struct {
	azure.TenantGraph
	g laggingGraph
}

func (t laggingTenant) haunt(a azure.Application) azure.Application {
	if *t.g.lagging && a.ObjectID == t.g.objectID && !slices.ContainsFunc(a.ClientSecrets, func(s azure.ClientSecret) bool { return s.KeyID == t.g.ghost.KeyID }) {
		a.ClientSecrets = append(a.ClientSecrets, t.g.ghost)
		*t.g.listed++
	}
	return a
}

func (t laggingTenant) Applications(ctx context.Context) ([]azure.Application, error) {
	apps, err := t.TenantGraph.Applications(ctx)
	for i := range apps {
		apps[i] = t.haunt(apps[i])
	}
	return apps, err
}

func (t laggingTenant) ApplicationsDelta(ctx context.Context, link string) (azure.Delta, error) {
	d, err := t.TenantGraph.ApplicationsDelta(ctx, link)
	for i := range d.Changed {
		d.Changed[i] = t.haunt(d.Changed[i])
	}
	return d, err
}

func (t laggingTenant) Application(ctx context.Context, objectID uuid.UUID) (azure.Application, error) {
	a, err := t.TenantGraph.Application(ctx, objectID)
	return t.haunt(a), err
}

// cleanupScene is a Rotation binding on Contoso Build Pipeline, rotated once,
// whose superseded client secret ci an Organization admin asked to clean up.
// With list, its Entra tenant has list syncs.
func cleanupScene(t *testing.T, list bool) (*bindingsOrg, api.RotationBinding, uuid.UUID) {
	t.Helper()
	o := newBindingsOrg(t)
	h := o.h
	tid := o.build.EntraTenantId
	b := o.rotatedBinding(o.build, "ci", api.CreateRotationBindingRequest{})
	if list {
		h.graph.SetDeltaUnsupported(tid, true)
		h.exec(`UPDATE entra_tenants SET delta_link = NULL WHERE tenant_id = $1`, tid)
		h.sync(tid)
		if mode := h.syncMode(tid); mode != "list" {
			t.Fatalf("sync_mode = %q, want list", mode)
		}
	}
	ci := b.SupersededClientSecrets[0].KeyId
	wantStatus(t, h.call(o.blake, http.MethodPost, cleanupPath(o.build.Id, b.Id, ci),
		api.ForceCleanupRequest{ConfirmAppRegistrationName: o.build.DisplayName}), http.StatusAccepted)
	return o, b, ci
}

// cleanedUp returns the details of the cleaned-up audit entries since last.
func (h *harness) cleanedUp(last int64) []map[string]any {
	h.t.Helper()
	var out []map[string]any
	for _, e := range h.auditEntriesAfter(last) {
		if e.action != string(audit.ClientSecretCleanedUp) {
			continue
		}
		var d map[string]any
		if err := json.Unmarshal(e.details, &d); err != nil {
			h.t.Fatal(err)
		}
		out = append(out, d)
	}
	return out
}

// dueExpired reports whether the lifecycle scheduler would announce the
// client secret as Expired now.
func (h *harness) dueExpired(keyID uuid.UUID) bool {
	h.t.Helper()
	rows, err := dbq.New(h.pool).ListDueExpired(h.t.Context(), dbq.ListDueExpiredParams{
		Now: time.Now(), CatchUpSecs: int32(lifecycle.CatchUpWindow / time.Second), MaxRows: 1000,
	})
	if err != nil {
		h.t.Fatal(err)
	}
	return slices.ContainsFunc(rows, func(r dbq.ListDueExpiredRow) bool { return r.KeyID == keyID })
}

// A cleanup that deletes a superseded client secret from Entra while a list
// sync of the Entra tenant is between its read and its write records at once,
// and the sync doesn't put the client secret back: the cleanup's tombstone
// keeps it out (#299).
func TestASyncThatReadBeforeACleanupPutsNothingBack(t *testing.T) {
	parallel(t)
	o, b, ci := cleanupScene(t, true)
	h := o.h
	tid := o.build.EntraTenantId
	last := h.lastAuditID()
	var during bindings.CleanupResult
	var duringErr error
	ran := false
	race := func() {
		if ran {
			return
		}
		ran = true
		// The sync has read Entra, ci among it; the cleanup deletes ci.
		during, duringErr = h.rotator.Cleanup(t.Context(), b.Id)
	}
	syncer := entra.NewSyncer(h.pool, h.keys, racingGraph{h.graph, race}, nil, slog.New(slog.DiscardHandler))
	if res, err := syncer.Sync(rivertest.WorkContext(t.Context(), h.jobs), tid); err != nil || res.Kind != entra.KindList {
		t.Fatalf("sync = %+v, %v", res, err)
	}
	if !ran {
		t.Fatal("the cleanup didn't run during the sync")
	}
	if duringErr != nil || during.Busy || during.Removed != 1 {
		t.Errorf("a cleanup during the sync = %+v, %v; want 1 removed", during, duringErr)
	}
	if o.mirrored(o.build.Id, ci) {
		t.Error("a sync that read Entra before the cleanup put the deleted client secret back in the mirror")
	}
	if n := h.count(`SELECT count(*) FROM removed_client_secrets WHERE app_registration_id = $1 AND key_id = $2`, o.build.Id, ci); n != 1 {
		t.Errorf("%d tombstones of the deleted client secret, want 1", n)
	}
	// The tombstone hides that key only.
	if !o.mirrored(o.build.Id, b.CurrentClientSecret.KeyId) {
		t.Error("the binding's current client secret is gone from the mirror")
	}
	// Recorded as it happened: forced by a person, and deleted by Lookout.
	entries := h.cleanedUp(last)
	if len(entries) != 1 || entries[0]["forced"] != true || entries[0]["alreadyGone"] != false {
		t.Errorf("cleaned-up entries = %v, want one, forced and not already gone", entries)
	}
	h.sync(tid)
	if o.mirrored(o.build.Id, ci) {
		t.Error("the next sync put it back")
	}
}

// A sync that starts after a cleanup has recorded, and reads a Graph replica
// that still lists the deleted client secret, doesn't put it back either, so
// the lifecycle scheduler never announces it as Expired; in every kind of
// sync (#299).
func TestASyncThatReadsALaggingReplicaPutsNothingBack(t *testing.T) {
	parallel(t)
	for _, kind := range []entra.Kind{entra.KindList, entra.KindFull, entra.KindDelta} {
		t.Run(string(kind), func(t *testing.T) {
			o, b, ci := cleanupScene(t, kind == entra.KindList)
			h := o.h
			tid := o.build.EntraTenantId
			if res, err := h.rotator.Cleanup(t.Context(), b.Id); err != nil || res.Removed != 1 {
				t.Fatalf("cleanup = %+v, %v", res, err)
			}
			// What a lagging replica lists: ci, as if it had expired just now.
			name, start, end := "ci", time.Now().Add(-90*24*time.Hour), time.Now().Add(-5*time.Minute)
			lagging, listed := true, 0
			g := laggingGraph{Graph: h.graph, objectID: o.build.ObjectId, lagging: &lagging, listed: &listed,
				ghost: azure.ClientSecret{KeyID: ci, DisplayName: &name, Start: &start, End: &end}}
			switch kind {
			case entra.KindFull:
				h.exec(`UPDATE entra_tenants SET delta_link = NULL WHERE tenant_id = $1`, tid)
			case entra.KindDelta:
				// So the delta reports it changed, and the sync reads it.
				h.graph.RenameApplication(tid, o.build.ObjectId, o.build.DisplayName+" ")
			}
			// An old tombstone of another key, which the sync purges.
			h.exec(`INSERT INTO removed_client_secrets (app_registration_id, key_id, removed_at) VALUES ($1, $2, now() - interval '2 hours')`,
				o.build.Id, uuid.New())
			syncer := entra.NewSyncer(h.pool, h.keys, g, nil, slog.New(slog.DiscardHandler))
			res, err := syncer.Sync(rivertest.WorkContext(t.Context(), h.jobs), tid)
			if err != nil || res.Kind != kind {
				t.Fatalf("sync = %+v, %v; want a %s sync", res, err, kind)
			}
			if listed == 0 {
				t.Fatal("the sync never read the lagging app registration")
			}
			if o.mirrored(o.build.Id, ci) {
				t.Errorf("a %s sync put back a client secret Lookout deleted, which a lagging replica listed", kind)
			}
			if h.dueExpired(ci) {
				t.Errorf("after a %s sync, the deleted client secret is due an Expired announcement", kind)
			}
			if n := h.count(`SELECT count(*) FROM removed_client_secrets WHERE app_registration_id = $1`, o.build.Id); n != 1 {
				t.Errorf("%d tombstones left, want only the recent one", n)
			}
		})
	}
}

// A tombstoned client secret that got into the mirror anyway, as a write
// racing the removal's own would put it, is dropped by the next sync even
// though Graph doesn't list it and it's too new for a list sync to drop on its
// own: only the drop of tombstoned client secrets removes it.
func TestASyncDropsATombstonedClientSecretThatGotBackIn(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	tid := contosoSeed.TenantID
	h.graph.SetDeltaUnsupported(tid, true)
	h.sync(tid)
	hr := h.mirroredApp(avery, "Contoso HR Portal")

	key := uuid.New()
	h.mirrorSecret(tid, hr.ObjectId, key, 0)
	h.exec(`INSERT INTO removed_client_secrets (app_registration_id, key_id) VALUES ($1, $2)`, hr.Id, key)
	h.sync(tid)
	if h.mirroredSecret(tid, hr.ObjectId, key) {
		t.Error("a list sync left a tombstoned client secret in the mirror")
	}
}

// Refreshing an app registration drops a tombstoned client secret that got
// into the mirror anyway, though Graph, a lagging replica of it, still lists
// it: only the refresh's drop of tombstoned client secrets removes it.
func TestARefreshDropsATombstonedClientSecretThatGotBackIn(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	tid := contosoSeed.TenantID
	h.sync(tid)
	hr := h.mirroredApp(avery, "Contoso HR Portal")
	key := hr.ClientSecrets[0].KeyId

	h.exec(`INSERT INTO removed_client_secrets (app_registration_id, key_id) VALUES ($1, $2)`, hr.Id, key)
	wantStatus(t, h.call(avery, http.MethodPost, appPath(hr.Id)+"/refresh", nil), http.StatusOK)
	if h.mirroredSecret(tid, hr.ObjectId, key) {
		t.Error("a refresh left a tombstoned client secret in the mirror")
	}
}

// MirrorClientSecret alone never writes a client secret Lookout removed lately,
// whatever a lagging read says, nor anything once its tombstone is old.
func TestMirrorClientSecretSkipsTombstonedKeys(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	tid := contosoSeed.TenantID
	h.sync(tid)
	hr := h.mirroredApp(avery, "Contoso HR Portal")
	q := dbq.New(h.pool)
	window := int32(entra.RemovedWindow / time.Second)

	recent, old, other := uuid.New(), uuid.New(), uuid.New()
	h.exec(`INSERT INTO removed_client_secrets (app_registration_id, key_id) VALUES ($1, $2)`, hr.Id, recent)
	h.exec(`INSERT INTO removed_client_secrets (app_registration_id, key_id, removed_at) VALUES ($1, $2, now() - make_interval(secs => $3))`,
		hr.Id, old, (entra.RemovedWindow + time.Minute).Seconds())
	for _, key := range []uuid.UUID{recent, old, other} {
		if err := q.MirrorClientSecret(t.Context(), dbq.MirrorClientSecretParams{AppRegistrationID: hr.Id, KeyID: key, RemovedWindowSecs: window}); err != nil {
			t.Fatal(err)
		}
	}
	if h.mirroredSecret(tid, hr.ObjectId, recent) {
		t.Error("MirrorClientSecret wrote a client secret Lookout removed a moment ago")
	}
	if !h.mirroredSecret(tid, hr.ObjectId, old) || !h.mirroredSecret(tid, hr.ObjectId, other) {
		t.Error("MirrorClientSecret skipped a client secret with no recent tombstone")
	}
}

// Writing a tombstone locks the app registration before the client secret,
// as removing the Entra tenant does, by cascade, so the two never deadlock:
// with the app registration locked for update, as a removal holds it, the
// tombstone's writer waits holding nothing the removal goes on to lock. Both
// writers are checked: by the app registration's ID, as a Rotation binding's
// cleanup and the orphan sweep write it, and by its object ID, as a
// connection's self-rotation cleanup does.
func TestATombstoneWriterLocksTheAppRegistrationFirst(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	tid := contosoSeed.TenantID
	h.sync(tid)
	hr := h.mirroredApp(avery, "Contoso HR Portal")
	byObject := uuid.New()
	h.mirrorSecret(tid, hr.ObjectId, byObject, time.Hour)
	for _, w := range []struct {
		name  string
		key   uuid.UUID
		write func(context.Context, *dbq.Queries) error
	}{
		{"DeleteMirroredClientSecret", hr.ClientSecrets[0].KeyId, func(ctx context.Context, q *dbq.Queries) error {
			return q.DeleteMirroredClientSecret(ctx, dbq.DeleteMirroredClientSecretParams{AppRegistrationID: hr.Id, KeyID: hr.ClientSecrets[0].KeyId})
		}},
		{"DeleteMirroredClientSecretByObject", byObject, func(ctx context.Context, q *dbq.Queries) error {
			return q.DeleteMirroredClientSecretByObject(ctx, dbq.DeleteMirroredClientSecretByObjectParams{TenantID: tid, ObjectID: hr.ObjectId, KeyID: byObject})
		}},
	} {
		tombstoneWriterWaitsForTheAppRegistration(t, h, hr.Id, w.name, w.key, w.write)
	}
}

// tombstoneWriterWaitsForTheAppRegistration holds the app registration locked
// for update, as a removal of its Entra tenant does, until write, called
// name, waits on a lock, then deletes the client secret keyed key, as the
// removal's cascade would: that fails if write locked the client secret
// first.
func tombstoneWriterWaitsForTheAppRegistration(t *testing.T, h *harness, appID uuid.UUID, name string, key uuid.UUID,
	write func(context.Context, *dbq.Queries) error) {
	t.Helper()
	ctx := t.Context()
	// The removal and the writer are other processes, each with a connection.
	remover := dbtest.OtherProcess(t, h.pool)
	writer, err := dbtest.OtherProcess(t, h.pool).Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Release()
	var writerPID uint32
	if err := writer.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&writerPID); err != nil {
		t.Fatal(err)
	}

	removal, err := remover.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = removal.Rollback(ctx) }()
	if _, err := removal.Exec(ctx, `SELECT 1 FROM app_registrations WHERE id = $1 FOR UPDATE`, appID); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		done <- write(ctx, dbq.New(writer))
	}()
	// Run before writer.Release, if the test fails partway: ending the removal
	// lets the writer's query finish, so its connection is released idle.
	defer func() {
		_ = removal.Rollback(ctx)
		<-finished
	}()
	// Once the writer waits on a lock, the removal deletes the client secret,
	// as its cascade would. Only the writer's own connection, in this test's
	// database, counts: another test's query that waits isn't this one.
	deadline := time.Now().Add(10 * time.Second)
	for {
		var waiting bool
		if err := h.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
			WHERE datname = current_database() AND pid = $1 AND wait_event_type = 'Lock')`, writerPID).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("%s finished without waiting for the app registration: %v", name, err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s never waited for the app registration", name)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := removal.Exec(ctx, `SET LOCAL lock_timeout = '5s'`); err != nil {
		t.Fatal(err)
	}
	if _, err := removal.Exec(ctx, `DELETE FROM client_secrets WHERE app_registration_id = $1 AND key_id = $2`, appID, key); err != nil {
		t.Fatalf("the removal couldn't delete the client secret: %s locked it first: %v", name, err)
	}
	if err := removal.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Errorf("%s failed: %v", name, err)
	}
}
