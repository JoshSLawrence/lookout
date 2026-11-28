package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/riverqueue/river/rivertest"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// List sync, slice 2 (#299): which sync an Entra tenant gets, Test the
// connection's way back to delta queries, and the List sync interval on the
// Defaults page, apart from the sync interval.

// auditEntriesOf returns the audit entries since last with the action.
func (h *harness) auditEntriesOf(last int64, action audit.Action) []auditEntry {
	h.t.Helper()
	var out []auditEntry
	for _, e := range h.auditEntriesAfter(last) {
		if e.action == string(action) {
			out = append(out, e)
		}
	}
	return out
}

// deltaLink is the Entra tenant's stored delta link, or nil.
func (h *harness) deltaLink(tenantID uuid.UUID) *string {
	h.t.Helper()
	var link *string
	if err := h.pool.QueryRow(h.t.Context(), `SELECT delta_link FROM entra_tenants WHERE tenant_id = $1`, tenantID).Scan(&link); err != nil {
		h.t.Fatal(err)
	}
	return link
}

func TestEntraTenantSaysWhichSyncItGets(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	h.registerFakeTenant(avery, "contoso", fabrikamSeed, "Fabrikam")
	list, delta := contosoSeed.TenantID, fabrikamSeed.TenantID
	h.graph.SetDeltaUnsupported(list, true)

	// Before its first sync, every tenant is a delta query.
	if s := h.entraTenant(avery, "contoso", list).Sync; s.Mode != api.Delta || s.IntervalSeconds != 60 || s.ModeChangedAt != nil {
		t.Errorf("before its first sync: mode %s, every %ds, changed at %v; want delta, 60, never", s.Mode, s.IntervalSeconds, s.ModeChangedAt)
	}
	h.sync(list)
	h.sync(delta)

	check := func(when string, tenants []api.EntraTenant, listEvery, deltaEvery int) {
		t.Helper()
		for _, x := range tenants {
			s := x.Sync
			switch x.TenantId {
			case list:
				if s.Mode != api.List || s.IntervalSeconds != listEvery || s.ModeChangedAt == nil {
					t.Errorf("%s: list sync tenant: mode %s, every %ds, changed at %v; want list, %d, set", when, s.Mode, s.IntervalSeconds, s.ModeChangedAt, listEvery)
				}
			case delta:
				if s.Mode != api.Delta || s.IntervalSeconds != deltaEvery || s.ModeChangedAt != nil {
					t.Errorf("%s: delta tenant: mode %s, every %ds, changed at %v; want delta, %d, never", when, s.Mode, s.IntervalSeconds, s.ModeChangedAt, deltaEvery)
				}
			}
		}
	}
	all := func() []api.EntraTenant {
		res := h.get(avery.Client, "/api/v1/orgs/contoso/entra-tenants")
		wantStatus(t, res, http.StatusOK)
		return decode[api.EntraTenantList](t, res).EntraTenants
	}
	one := func() []api.EntraTenant {
		return []api.EntraTenant{h.entraTenant(avery, "contoso", list), h.entraTenant(avery, "contoso", delta)}
	}
	check("the list", all(), 300, 60)
	check("each page", one(), 300, 60)
	switched := h.entraTenant(avery, "contoso", list).Sync.ModeChangedAt

	// Each interval is the Organization's, and neither follows the other: a
	// list sync interval shorter than the sync interval is fine.
	d := builtinDefaults()
	d.SyncIntervalSeconds, d.ListSyncIntervalSeconds = 1800, 600
	wantStatus(t, h.setDefaults(avery, "contoso", d), http.StatusOK)
	check("after the Defaults changed", all(), 600, 1800)
	check("each page, after the Defaults changed", one(), 600, 1800)

	// Saving the connection sets it back to delta queries, and says when.
	res := h.call(avery, http.MethodPatch, "/api/v1/orgs/contoso/entra-tenants/"+list.String(),
		api.UpdateEntraTenantRequest{ClientSecret: new(contosoSeed.ClientSecret)})
	wantStatus(t, res, http.StatusOK)
	s := decode[api.EntraTenant](t, res).Sync
	if s.Mode != api.Delta || s.IntervalSeconds != 1800 || s.ModeChangedAt == nil || !s.ModeChangedAt.After(*switched) {
		t.Errorf("after saving the connection: mode %s, every %ds, changed at %v; want delta, 1800, after %v", s.Mode, s.IntervalSeconds, s.ModeChangedAt, switched)
	}
	// And saving a delta tenant's changes nothing of when.
	res = h.call(avery, http.MethodPatch, "/api/v1/orgs/contoso/entra-tenants/"+delta.String(),
		api.UpdateEntraTenantRequest{ClientSecret: new(fabrikamSeed.ClientSecret)})
	wantStatus(t, res, http.StatusOK)
	if s := decode[api.EntraTenant](t, res).Sync; s.Mode != api.Delta || s.ModeChangedAt != nil {
		t.Errorf("after saving a delta tenant's connection: mode %s, changed at %v; want delta, never", s.Mode, s.ModeChangedAt)
	}
}

// The List sync interval: its bounds, apart from the sync interval's, who
// can change it, its audit entry, and that the worker's schedule follows it.
func TestListSyncInterval(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{invalidRequests: true})
	avery := h.signedIn("operator")
	org := h.createOrg(avery, "Contoso", "contoso")
	if got := h.defaults(avery, "contoso").ListSyncIntervalSeconds; got != 300 {
		t.Fatalf("a new Organization's list sync interval = %d, want 300", got)
	}

	// 5 minutes to an hour. The spec forbids anything else, but the API
	// mustn't rely on that, nor take the sync interval's bounds for its own.
	for _, seconds := range []int{-1, 0, 30, 60, 299, 3601, 86400} {
		d := builtinDefaults()
		d.ListSyncIntervalSeconds = seconds
		wantError(t, h.setDefaults(avery, "contoso", d), http.StatusBadRequest, "invalid_list_sync_interval")
	}
	if got := h.auditActions(org.Id); !slices.Equal(got, []string{"organization.created"}) {
		t.Fatalf("refused list sync intervals were audited: %v", got)
	}
	// The database refuses them too.
	for _, seconds := range []int{299, 3601} {
		if _, err := h.pool.Exec(t.Context(), `UPDATE organizations SET list_sync_interval_seconds = $2 WHERE id = $1`, org.Id, seconds); err == nil {
			t.Errorf("the database accepted a %d-second list sync interval", seconds)
		}
	}

	// Neither interval bounds the other: a short sync interval with an
	// hour's list sync interval, and an hour's sync interval with 5 minutes'.
	for _, c := range [][2]int{{30, 3600}, {3600, 300}, {60, 900}} {
		d := builtinDefaults()
		d.SyncIntervalSeconds, d.ListSyncIntervalSeconds = c[0], c[1]
		wantStatus(t, h.setDefaults(avery, "contoso", d), http.StatusOK)
		got := h.defaults(avery, "contoso")
		if got.SyncIntervalSeconds != c[0] || got.ListSyncIntervalSeconds != c[1] {
			t.Errorf("saved %v, got sync interval %d and list sync interval %d", c, got.SyncIntervalSeconds, got.ListSyncIntervalSeconds)
		}
	}
	// A sync interval out of range is refused as itself, whatever the list
	// sync interval.
	d := builtinDefaults()
	d.SyncIntervalSeconds, d.ListSyncIntervalSeconds = 3601, 900
	wantError(t, h.setDefaults(avery, "contoso", d), http.StatusBadRequest, "invalid_sync_interval")

	// Each change is audited with the old and new values; saving the same
	// ones again records nothing.
	d = builtinDefaults()
	d.ListSyncIntervalSeconds = 900
	wantStatus(t, h.setDefaults(avery, "contoso", d), http.StatusOK)
	if got := h.listSyncIntervalChanges(org.Id); !slices.Equal(got, [][2]int{{300, 3600}, {3600, 300}, {300, 900}}) {
		t.Errorf("audited list sync interval changes = %v, want 300 to 3600 to 300 to 900", got)
	}
	n := len(h.auditActions(org.Id))
	wantStatus(t, h.setDefaults(avery, "contoso", d), http.StatusOK)
	if got := len(h.auditActions(org.Id)); got != n {
		t.Errorf("saving the same list sync interval again wrote %d audit entries", got-n)
	}

	// A member reads it but can't change it.
	blake := h.join(avery, "contoso", "member")
	if got := h.defaults(blake, "contoso").ListSyncIntervalSeconds; got != 900 {
		t.Errorf("a member reads a list sync interval of %d, want 900", got)
	}
	member := builtinDefaults()
	member.ListSyncIntervalSeconds = 600
	wantError(t, h.setDefaults(blake, "contoso", member), http.StatusForbidden, "organization_admin_required")
	if got := h.defaults(avery, "contoso").ListSyncIntervalSeconds; got != 900 {
		t.Errorf("a member changed the list sync interval to %d", got)
	}

	// The worker's schedule follows it for a tenant with list syncs, and the
	// sync interval for one with delta queries.
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	h.registerFakeTenant(avery, "contoso", fabrikamSeed, "Fabrikam")
	h.graph.SetDeltaUnsupported(contosoSeed.TenantID, true)
	h.sync(contosoSeed.TenantID)
	h.sync(fabrikamSeed.TenantID)
	due := func(ago int) []uuid.UUID {
		t.Helper()
		h.exec(`UPDATE entra_tenants SET last_sync_finished_at = now() - make_interval(secs => $1)`, ago)
		ids, err := h.syncer.DueTenants(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		slices.SortFunc(ids, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
		return ids
	}
	both := []uuid.UUID{contosoSeed.TenantID, fabrikamSeed.TenantID}
	slices.SortFunc(both, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	if got := due(301); !slices.Equal(got, []uuid.UUID{fabrikamSeed.TenantID}) {
		t.Errorf("due 301s after a sync, with a 15-minute list sync interval = %v, want only the delta tenant", got)
	}
	if got := due(901); !slices.Equal(got, both) {
		t.Errorf("due 901s after a sync = %v, want both", got)
	}
	d.SyncIntervalSeconds, d.ListSyncIntervalSeconds = 3600, 300
	d.Lifetime.AllowedDays = []api.LifetimeDays{90, 180, 365} // Contoso's policy allows 365 days.
	wantStatus(t, h.setDefaults(avery, "contoso", d), http.StatusOK)
	if got := due(301); !slices.Equal(got, []uuid.UUID{contosoSeed.TenantID}) {
		t.Errorf("due 301s after a sync, with an hour's sync interval and 5 minutes' list sync interval = %v, want only the list sync tenant", got)
	}
}

// listSyncIntervalChanges are the old and new list sync interval of each
// audited change to the Organization defaults, oldest first.
func (h *harness) listSyncIntervalChanges(orgID uuid.UUID) [][2]int {
	h.t.Helper()
	rows, err := h.pool.Query(h.t.Context(), `SELECT details FROM audit_entries
		WHERE organization_id = $1 AND action = 'organization_defaults.changed' ORDER BY id`, orgID)
	if err != nil {
		h.t.Fatal(err)
	}
	defer rows.Close()
	var out [][2]int
	for rows.Next() {
		var details struct{ From, To api.OrganizationDefaults }
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			h.t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &details); err != nil {
			h.t.Fatal(err)
		}
		if details.From.ListSyncIntervalSeconds != details.To.ListSyncIntervalSeconds {
			out = append(out, [2]int{details.From.ListSyncIntervalSeconds, details.To.ListSyncIntervalSeconds})
		}
	}
	if err := rows.Err(); err != nil {
		h.t.Fatal(err)
	}
	return out
}

// Test the connection tries a delta query of a tenant with list syncs: still
// refused, it stays on list sync and passes; answered, it switches back to
// delta queries, audited as the admin's, and its next sync is a full sync.
func TestTestConnectionRetriesDeltaQueries(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	org := h.createOrg(avery, "Contoso", "contoso")
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	now := time.Now()
	h.entra.Now = func() time.Time { return now }
	tid := contosoSeed.TenantID
	h.graph.SetDeltaUnsupported(tid, true)
	h.sync(tid)
	switched := h.entraTenant(avery, "contoso", tid).Sync.ModeChangedAt
	if switched == nil {
		t.Fatal("no time for the switch to list sync")
	}

	// Still refused: it stays on list sync, and the test passes.
	last := h.lastAuditID()
	queries := h.graph.DeltaQueries(tid)
	res := h.testConnection(avery, "contoso", tid)
	if !res.Ok || res.Problem != nil || !strings.Contains(res.Message, "The connection works.") ||
		!strings.Contains(res.Message, "still refuses delta queries for this Entra tenant, so Lookout keeps a list sync") {
		t.Errorf("still refused: %+v", res)
	}
	if strings.Contains(res.Message, "B2C") {
		t.Errorf("the test names B2C: %s", res.Message)
	}
	if got := h.graph.DeltaQueries(tid) - queries; got != 1 {
		t.Errorf("the test sent %d delta queries, want 1", got)
	}
	if s := h.entraTenant(avery, "contoso", tid).Sync; s.Mode != api.List || !s.ModeChangedAt.Equal(*switched) {
		t.Errorf("still refused: mode %s, changed at %v; want list, still %v", s.Mode, s.ModeChangedAt, switched)
	}
	if got := h.auditEntriesAfter(last); len(got) != 0 {
		t.Errorf("a test that found delta queries still refused wrote %v", got)
	}

	// Answered: back to delta queries, recorded as the admin's.
	h.graph.SetDeltaUnsupported(tid, false)
	now = now.Add(entra.TestInterval)
	res = h.testConnection(avery, "contoso", tid)
	if !res.Ok || res.Problem != nil ||
		!strings.Contains(res.Message, "Microsoft Graph accepted a delta query, so Lookout switched this Entra tenant back to delta query.") {
		t.Errorf("answered: %+v", res)
	}
	if mode := h.syncMode(tid); mode != "delta" {
		t.Errorf("sync_mode = %q after Graph answered a delta query, want delta", mode)
	}
	if link := h.deltaLink(tid); link != nil {
		t.Errorf("delta link = %q after switching back, want none", *link)
	}
	entries := h.auditEntriesOf(last, audit.EntraTenantSwitchedToDeltaSync)
	if len(entries) != 1 || len(h.auditEntriesAfter(last)) != 1 {
		t.Fatalf("switching back wrote %v, want one %s", h.auditEntriesAfter(last), audit.EntraTenantSwitchedToDeltaSync)
	}
	e := entries[0]
	if e.role != string(audit.RoleOrganizationAdmin) || !sameID(e.actor, &avery.accountID) || !sameID(e.org, &org.Id) ||
		!sameID(e.tenant, &tid) || e.targetType != audit.TargetEntraTenant || e.targetID != tid.String() {
		t.Errorf("want Avery, as Organization admin, in Contoso, on the Entra tenant: %s", e)
	}
	var details struct{ DisplayName string }
	if err := json.Unmarshal(e.details, &details); err != nil || details.DisplayName != "Contoso" {
		t.Errorf("details = %s, want its display name", e.details)
	}
	back := h.entraTenant(avery, "contoso", tid).Sync
	if back.Mode != api.Delta || back.IntervalSeconds != 60 || back.ModeChangedAt == nil || !back.ModeChangedAt.After(*switched) {
		t.Errorf("after switching back: mode %s, every %ds, changed at %v", back.Mode, back.IntervalSeconds, back.ModeChangedAt)
	}

	// Its next sync is a full sync from a delta query, and it stays delta.
	last = h.lastAuditID()
	if r := h.sync(tid); r.Kind != entra.KindFull {
		t.Errorf("the sync after switching back = %s, want full", r.Kind)
	}
	if mode := h.syncMode(tid); mode != "delta" || h.deltaLink(tid) == nil {
		t.Errorf("after the full sync: sync_mode %q, delta link %v; want delta, set", mode, h.deltaLink(tid))
	}
	if got := h.auditEntriesOf(last, audit.EntraTenantSwitchedToListSync); len(got) != 0 {
		t.Errorf("the full sync recorded a switch to list sync: %v", got)
	}

	// A delta tenant's test tries no delta query and records nothing.
	now = now.Add(entra.TestInterval)
	queries, last = h.graph.DeltaQueries(tid), h.lastAuditID()
	res = h.testConnection(avery, "contoso", tid)
	if !res.Ok || strings.Contains(res.Message, "delta") {
		t.Errorf("a delta tenant's test: %+v", res)
	}
	if got := h.graph.DeltaQueries(tid) - queries; got != 0 {
		t.Errorf("a delta tenant's test sent %d delta queries", got)
	}
	if got := h.auditEntriesAfter(last); len(got) != 0 {
		t.Errorf("a delta tenant's test wrote %v", got)
	}
}

// A tenant switched back that Graph refuses again, with no delta link yet,
// switches to list sync again at its next sync, and says so.
func TestSwitchedBackTenantFallsBackAgain(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	tid := contosoSeed.TenantID
	h.graph.SetDeltaUnsupported(tid, true)
	h.sync(tid)
	h.graph.SetDeltaUnsupported(tid, false)
	h.testConnection(avery, "contoso", tid)
	if mode := h.syncMode(tid); mode != "delta" {
		t.Fatalf("sync_mode = %q, want delta", mode)
	}

	h.graph.SetDeltaUnsupported(tid, true)
	last := h.lastAuditID()
	if r := h.sync(tid); r.Kind != entra.KindList {
		t.Errorf("the sync = %s, want list", r.Kind)
	}
	if mode := h.syncMode(tid); mode != "list" {
		t.Errorf("sync_mode = %q, want list", mode)
	}
	if got := h.auditEntriesOf(last, audit.EntraTenantSwitchedToListSync); len(got) != 1 {
		t.Errorf("recorded %d switches to list sync, want 1", len(got))
	}
}

// A list sync that began before Test the connection switched the tenant back
// doesn't write list sync over it, nor record a switch to list sync.
func TestListSyncDoesNotUndoASwitchBackToDelta(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	tid := contosoSeed.TenantID
	h.graph.SetDeltaUnsupported(tid, true)
	h.sync(tid)
	h.exec(`UPDATE entra_tenants SET sync_mode_changed_at = now() - interval '1 hour' WHERE tenant_id = $1`, tid)

	last := h.lastAuditID()
	var once sync.Once
	race := func() {
		once.Do(func() {
			// While the list sync is between its read and its write.
			h.graph.SetDeltaUnsupported(tid, false)
			if res := h.testConnection(avery, "contoso", tid); !res.Ok {
				t.Errorf("test = %+v", res)
			}
		})
	}
	syncer := entra.NewSyncer(h.pool, h.keys, racingGraph{h.graph, race}, nil, slog.New(slog.DiscardHandler))
	res, err := syncer.Sync(rivertest.WorkContext(t.Context(), h.jobs), tid)
	if err != nil || res.Kind != entra.KindList {
		t.Fatalf("sync = %+v, %v; want a list sync", res, err)
	}
	if mode := h.syncMode(tid); mode != "delta" {
		t.Errorf("sync_mode = %q after a list sync that began before the switch back, want delta", mode)
	}
	if got := h.auditEntriesOf(last, audit.EntraTenantSwitchedToListSync); len(got) != 0 {
		t.Errorf("the list sync recorded a switch to list sync: %v", got)
	}
	if got := h.auditEntriesOf(last, audit.EntraTenantSwitchedToDeltaSync); len(got) != 1 {
		t.Errorf("recorded %d switches back to delta, want 1", len(got))
	}
	// The sync it raced still counts: the tenant synced.
	if s := h.entraTenant(avery, "contoso", tid).Sync; s.LastError != nil || s.LastSucceededAt == nil {
		t.Errorf("after the raced sync: %+v", s)
	}
}

// A sync that read a tenant with list syncs, and only then started, while
// Test the connection switched it back to delta queries in between, doesn't
// write list sync over the switch, nor record a switch to list sync: the
// guard is on what the sync read, not on when it started.
func TestSyncDoesNotUndoASwitchBackBetweenItsReadAndStart(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	tid := contosoSeed.TenantID
	h.graph.SetDeltaUnsupported(tid, true)
	h.sync(tid)

	last := h.lastAuditID()
	var once sync.Once
	h.syncer.BeforeStart = func(uuid.UUID) {
		once.Do(func() {
			h.graph.SetDeltaUnsupported(tid, false)
			if res := h.testConnection(avery, "contoso", tid); !res.Ok {
				t.Errorf("test = %+v", res)
			}
		})
	}
	t.Cleanup(func() { h.syncer.BeforeStart = nil })
	// It read list sync, so it runs as one, and passes.
	if r := h.sync(tid); r.Kind != entra.KindList {
		t.Fatalf("sync = %s, want a list sync, as it read", r.Kind)
	}
	if mode := h.syncMode(tid); mode != "delta" {
		t.Errorf("sync_mode = %q after a sync that read the tenant before the switch back, want delta", mode)
	}
	if link := h.deltaLink(tid); link != nil {
		t.Errorf("delta link = %q, want none until a delta sync", *link)
	}
	if got := h.auditEntriesOf(last, audit.EntraTenantSwitchedToListSync); len(got) != 0 {
		t.Errorf("the sync recorded a switch to list sync: %v", got)
	}
	if got := h.auditEntriesOf(last, audit.EntraTenantSwitchedToDeltaSync); len(got) != 1 {
		t.Errorf("recorded %d switches back to delta, want 1", len(got))
	}
	// The next sync, a full sync from a delta query, keeps delta.
	h.syncer.BeforeStart = nil
	if r := h.sync(tid); r.Kind != entra.KindFull {
		t.Errorf("the next sync = %s, want full", r.Kind)
	}
	if mode := h.syncMode(tid); mode != "delta" || h.deltaLink(tid) == nil {
		t.Errorf("after the next sync: sync_mode %q, delta link %v; want delta, set", mode, h.deltaLink(tid))
	}
}

// probeHookGraph is a fake Graph whose delta probe runs hook, while set,
// before it answers.
type probeHookGraph struct {
	azure.Graph
	hook *atomic.Pointer[func()]
}

func (g probeHookGraph) Tenant(c azure.Credentials) azure.TenantGraph {
	return probeHookTenant{g.Graph.Tenant(c), g.hook}
}

type probeHookTenant struct {
	azure.TenantGraph
	hook *atomic.Pointer[func()]
}

func (t probeHookTenant) ProbeDelta(ctx context.Context) error {
	if hook := t.hook.Load(); hook != nil {
		(*hook)()
	}
	return t.TenantGraph.ProbeDelta(ctx)
}

// When the tenant changes between Graph answering the delta query and the
// switch, Test the connection claims no switch it didn't make: it says what
// the tenant is now, or that it's gone, and records nothing.
func TestTestConnectionSaysWhenTheTenantChangedMeanwhile(t *testing.T) {
	parallel(t)
	fake := azure.NewFakeGraph()
	var hook atomic.Pointer[func()]
	h := newHarness(t, harnessOptions{liveGraph: probeHookGraph{fake, &hook}})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	now := time.Now()
	h.entra.Now = func() time.Time { return now }
	tid := contosoSeed.TenantID
	toList := func() {
		t.Helper()
		h.exec(`UPDATE entra_tenants SET sync_mode = 'list', delta_link = NULL, sync_mode_changed_at = now() WHERE tenant_id = $1`, tid)
	}
	during := func(sql string) {
		f := func() { h.exec(sql, tid) }
		hook.Store(&f)
	}

	for _, c := range []struct {
		name, sql, want, mode string
	}{
		// As saving the connection does: back to delta, by itself.
		{"switched back meanwhile", `UPDATE entra_tenants SET sync_mode = 'delta', sync_mode_changed_at = now() WHERE tenant_id = $1`,
			"This Entra tenant had already switched back to delta query while the test ran.", "delta"},
		// A connection changed and found list sync again.
		{"connection changed", `UPDATE entra_tenants SET client_secret_set_at = now() WHERE tenant_id = $1`,
			"this Entra tenant's connection changed while the test ran, so Lookout left it on list sync", "list"},
	} {
		t.Run(c.name, func(t *testing.T) {
			toList()
			during(c.sql)
			now = now.Add(entra.TestInterval)
			last := h.lastAuditID()
			res := h.testConnection(avery, "contoso", tid)
			if !res.Ok || !strings.Contains(res.Message, c.want) || strings.Contains(res.Message, "so Lookout switched") {
				t.Errorf("test = %+v, want it to say %q", res, c.want)
			}
			if mode := h.syncMode(tid); mode != c.mode {
				t.Errorf("sync_mode = %q, want %s", mode, c.mode)
			}
			if got := h.auditEntriesAfter(last); len(got) != 0 {
				t.Errorf("a test that switched nothing wrote %v", got)
			}
		})
	}

	// Removed meanwhile: not found.
	toList()
	during(`DELETE FROM entra_tenants WHERE tenant_id = $1`)
	now = now.Add(entra.TestInterval)
	res := h.call(avery, http.MethodPost, "/api/v1/orgs/contoso/entra-tenants/"+tid.String()+"/test", nil)
	wantError(t, res, http.StatusNotFound, "not_found")
}

// probeFailingGraph is a fake Graph whose delta probe fails with err, while
// set.
type probeFailingGraph struct {
	azure.Graph
	err *atomic.Pointer[error]
}

func (g probeFailingGraph) Tenant(c azure.Credentials) azure.TenantGraph {
	return probeFailingTenant{g.Graph.Tenant(c), g.err}
}

type probeFailingTenant struct {
	azure.TenantGraph
	err *atomic.Pointer[error]
}

func (t probeFailingTenant) ProbeDelta(ctx context.Context) error {
	if err := t.err.Load(); err != nil {
		return *err
	}
	return t.TenantGraph.ProbeDelta(ctx)
}

// Any other failure of the delta query fails the test, as any other read
// would, and the tenant stays on list sync.
func TestTestConnectionReportsOtherDeltaFailures(t *testing.T) {
	parallel(t)
	fake := azure.NewFakeGraph()
	var probeErr atomic.Pointer[error]
	h := newHarness(t, harnessOptions{liveGraph: probeFailingGraph{fake, &probeErr}})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	now := time.Now()
	h.entra.Now = func() time.Time { return now }
	tid := contosoSeed.TenantID
	fake.SetDeltaUnsupported(tid, true)
	h.sync(tid)
	// Graph would answer, but for the failure.
	fake.SetDeltaUnsupported(tid, false)

	for name, err := range map[string]error{
		"unavailable": &azure.GraphError{Status: http.StatusServiceUnavailable, Code: "ServiceUnavailable", Message: "Service unavailable."},
		"refused":     &azure.ConnectionError{Problem: azure.ProblemConsentMissing, Err: errors.New("403 Authorization_RequestDenied")},
		"another 400": &azure.GraphError{Status: http.StatusBadRequest, Code: "Request_BadRequest", Message: "Bad request."},
	} {
		t.Run(name, func(t *testing.T) {
			probeErr.Store(&err)
			now = now.Add(entra.TestInterval)
			last := h.lastAuditID()
			res := h.testConnection(avery, "contoso", tid)
			if res.Ok || res.Message == "" || strings.Contains(res.Message, "delta") {
				t.Errorf("test = %+v, want a failure, said as any other", res)
			}
			if want := azure.ProblemOf(err); res.Problem == nil || string(*res.Problem) != string(want) {
				t.Errorf("problem = %v, want %s", res.Problem, want)
			}
			if res.WriteMode == nil || *res.WriteMode != api.WriteMode(azure.WriteModeTenantWide) {
				t.Errorf("write mode = %v, want the one the test read", res.WriteMode)
			}
			if mode := h.syncMode(tid); mode != "list" {
				t.Errorf("sync_mode = %q, want list", mode)
			}
			if got := h.auditEntriesAfter(last); len(got) != 0 {
				t.Errorf("a failed delta query wrote %v", got)
			}
		})
	}

	// Once the failure passes, the same test switches it back.
	probeErr.Store(nil)
	now = now.Add(entra.TestInterval)
	if res := h.testConnection(avery, "contoso", tid); !res.Ok {
		t.Errorf("test = %+v", res)
	}
	if mode := h.syncMode(tid); mode != "delta" {
		t.Errorf("sync_mode = %q, want delta", mode)
	}
}

// The list sync interval's bounds are the database's too.
func TestListSyncIntervalBoundsMatchTheDatabase(t *testing.T) {
	t.Parallel()
	if tenancy.MinListSyncIntervalSeconds != 300 || tenancy.MaxListSyncIntervalSeconds != 3600 ||
		tenancy.DefaultListSyncIntervalSeconds != 300 {
		t.Errorf("list sync interval bounds = %d to %d, default %d; migration 00056 has 300 to 3600, default 300",
			tenancy.MinListSyncIntervalSeconds, tenancy.MaxListSyncIntervalSeconds, tenancy.DefaultListSyncIntervalSeconds)
	}
}

// An Organization admin demoted, or removed, while Graph answered the delta
// query switches nothing: the switch locks the Organization and checks the
// admin again, as every admin write does, so the audit log never records a
// switch by someone who wasn't an Organization admin.
func TestTestConnectionSwitchesBackOnlyForAnAdmin(t *testing.T) {
	parallel(t)
	fake := azure.NewFakeGraph()
	var hook atomic.Pointer[func()]
	h := newHarness(t, harnessOptions{liveGraph: probeHookGraph{fake, &hook}})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	now := time.Now()
	h.entra.Now = func() time.Time { return now }
	tid := contosoSeed.TenantID
	fake.SetDeltaUnsupported(tid, true)
	h.sync(tid)
	// Graph answers delta queries again.
	fake.SetDeltaUnsupported(tid, false)
	blake := h.join(avery, "contoso", "member")
	wantStatus(t, h.setRole(avery, "contoso", blake.accountID, api.RoleAdmin), http.StatusOK)
	path := "/api/v1/orgs/contoso/entra-tenants/" + tid.String() + "/test"

	for _, c := range []struct {
		name   string
		change func()
	}{
		{"demoted", func() {
			wantStatus(t, h.setRole(avery, "contoso", blake.accountID, api.RoleMember), http.StatusOK)
		}},
		{"removed", func() {
			wantStatus(t, h.call(avery, http.MethodDelete, "/api/v1/orgs/contoso/members/"+blake.accountID.String(), nil), http.StatusNoContent)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			hook.Store(&c.change)
			now = now.Add(entra.TestInterval)
			last := h.lastAuditID()
			// Past the route's check, so the switch's lock refuses it, with
			// tenancy.ErrForbidden, as every admin write's does.
			wantError(t, h.call(blake, http.MethodPost, path, nil), http.StatusForbidden, "forbidden")
			if mode := h.syncMode(tid); mode != "list" {
				t.Errorf("sync_mode = %q after a test by someone no longer an Organization admin, want list", mode)
			}
			if got := h.auditEntriesOf(last, audit.EntraTenantSwitchedToDeltaSync); len(got) != 0 {
				t.Errorf("recorded a switch back to delta: %v", got)
			}
			hook.Store(nil)
			if c.name == "demoted" {
				wantStatus(t, h.setRole(avery, "contoso", blake.accountID, api.RoleAdmin), http.StatusOK)
			}
		})
	}

	// An admin who stays one still switches it back.
	now = now.Add(entra.TestInterval)
	if res := h.testConnection(avery, "contoso", tid); !res.Ok || !strings.Contains(res.Message, "switched this Entra tenant back") {
		t.Errorf("test = %+v", res)
	}
	if mode := h.syncMode(tid); mode != "delta" {
		t.Errorf("sync_mode = %q, want delta", mode)
	}
}
