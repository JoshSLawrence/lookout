package azure_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/JoshSLawrence/lookout-v3/server/internal/auth"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tokenerr"
)

// The seeded tenants' connections can read service principals, as their
// Application.Read.All lets them: Contoso and Fabrikam have approved the
// fake sign-in app registration, and Tailspin hasn't.
func TestFakeGraphSignInApproval(t *testing.T) {
	g := azure.NewFakeGraph()
	signIn := uuid.MustParse(config.FakeSignInClientID)
	contoso, fabrikam, tailspin := azure.FakeTenants[0], azure.FakeTenants[1], azure.FakeTenants[2]
	has := func(s azure.FakeTenantSeed, appID uuid.UUID) (bool, error) {
		return g.Tenant(azure.FakeConnection(s.TenantID)).HasServicePrincipal(t.Context(), appID)
	}
	if ok, err := has(contoso, signIn); err != nil || !ok {
		t.Errorf("Contoso: %v, %v; want a service principal", ok, err)
	}
	if ok, err := has(tailspin, signIn); err != nil || ok {
		t.Errorf("Tailspin: %v, %v; want none", ok, err)
	}
	// Owned-only has Application.Read.All too.
	if ok, err := has(fabrikam, signIn); err != nil || !ok {
		t.Errorf("Fabrikam: %v, %v; want a service principal", ok, err)
	}
	// The connection's own app registration always has one.
	if ok, err := has(tailspin, tailspin.ClientID); err != nil || !ok {
		t.Errorf("Tailspin's connection: %v, %v; want a service principal", ok, err)
	}

	g.SetServicePrincipal(tailspin.TenantID, signIn, true)
	g.SetServicePrincipal(contoso.TenantID, signIn, false)
	g.DenyServicePrincipalReads(fabrikam.TenantID, true)
	if ok, err := has(tailspin, signIn); err != nil || !ok {
		t.Errorf("Tailspin, approved: %v, %v", ok, err)
	}
	if ok, err := has(contoso, signIn); err != nil || ok {
		t.Errorf("Contoso, removed: %v, %v", ok, err)
	}
	if _, err := has(fabrikam, signIn); azure.ProblemOf(err) != azure.ProblemConsentMissing {
		t.Errorf("Fabrikam, denied: err = %v, want consent_missing", err)
	}
	// Without Application.Read.All, Graph refuses the read.
	g.SetWriteMode(tailspin.TenantID, azure.WriteModeInsufficient)
	if _, err := has(tailspin, signIn); azure.ProblemOf(err) != azure.ProblemConsentMissing {
		t.Errorf("Tailspin, insufficient: err = %v, want consent_missing", err)
	}
}

// The fake Entra tenants with delta queries are the fake sign-in identities'
// home tenants, so registering one with "users may sign in" lets its people
// in. The one without, which shows a list sync, is nobody's: sign-in from
// such a tenant is out of scope (docs/design/proposals/b2c-sync.md §13).
func TestFakeTenantsAreTheFakeIdentitiesTenants(t *testing.T) {
	homes := map[uuid.UUID]bool{}
	for _, id := range auth.FakeIdentities {
		homes[id.TenantID] = true
	}
	noDelta := 0
	for _, s := range azure.FakeTenants {
		if s.NoDelta {
			noDelta++
			continue
		}
		if !homes[s.TenantID] {
			t.Errorf("fake tenant %s (%s) is no fake identity's home tenant", s.DisplayName, s.TenantID)
		}
	}
	// Fake mode and the e2e screenshots show one tenant with list syncs.
	if noDelta != 1 {
		t.Errorf("%d fake tenants have no delta queries, want 1", noDelta)
	}
}

// The fake tenant without delta queries refuses them as Graph refuses an
// Azure AD B2C tenant's, from the seed and in a copy of it, and the others
// answer them.
func TestFakeTenantWithoutDeltaQueries(t *testing.T) {
	g := azure.NewFakeGraph()
	for _, s := range azure.FakeTenants {
		tg := g.Tenant(azure.FakeConnection(s.TenantID))
		_, err := tg.ApplicationsDelta(t.Context(), "")
		probe := tg.ProbeDelta(t.Context())
		if s.NoDelta {
			if !errors.Is(err, azure.ErrDeltaUnsupported) || !errors.Is(probe, azure.ErrDeltaUnsupported) {
				t.Errorf("%s: delta query err = %v, probe err = %v, want ErrDeltaUnsupported", s.DisplayName, err, probe)
			}
			apps, err := tg.Applications(t.Context())
			if err != nil || len(apps) == 0 {
				t.Errorf("%s: Applications = %d, %v, want its app registrations", s.DisplayName, len(apps), err)
			}
			continue
		}
		if err != nil || probe != nil {
			t.Errorf("%s: delta query err = %v, probe err = %v, want nil", s.DisplayName, err, probe)
		}
	}
	customers := azure.FakeTenants[3]
	copied := azure.FakeConnection(customers.TenantID)
	copied.TenantID = uuid.New()
	if err := g.Tenant(copied).ProbeDelta(t.Context()); !errors.Is(err, azure.ErrDeltaUnsupported) {
		t.Errorf("a copy of %s: probe err = %v, want ErrDeltaUnsupported", customers.DisplayName, err)
	}
}

func TestFakeGraphIsDeterministic(t *testing.T) {
	a, b := azure.NewFakeGraph(), azure.NewFakeGraph()
	for _, s := range azure.FakeTenants {
		ids := func(g *azure.FakeGraph) []uuid.UUID {
			var out []uuid.UUID
			for _, app := range g.Applications(s.TenantID) {
				out = append(out, app.ObjectID)
			}
			return out
		}
		if !slices.Equal(ids(a), ids(b)) {
			t.Errorf("%s: two fakes seed different app registrations", s.DisplayName)
		}
	}
}

func TestFakeGraphChecksCredentials(t *testing.T) {
	g := azure.NewFakeGraph()
	good := azure.FakeConnection(azure.FakeTenants[0].TenantID)
	if err := g.Tenant(good).CheckToken(t.Context()); err != nil {
		t.Fatalf("seeded connection: %v", err)
	}
	for name, tc := range map[string]struct {
		mutate func(*azure.Credentials)
		want   azure.ConnectionProblem
	}{
		"wrong secret": {func(c *azure.Credentials) { c.ClientSecret = logging.Secret("nope") }, azure.ProblemInvalidSecret},
		"wrong client": {func(c *azure.Credentials) { c.ClientID = uuid.New() }, azure.ProblemAppNotFound},
		"wrong tenant": {func(c *azure.Credentials) { c.TenantID, c.ClientID = uuid.New(), uuid.New() }, azure.ProblemTenantNotFound},
	} {
		c := good
		tc.mutate(&c)
		if err := g.Tenant(c).CheckToken(t.Context()); azure.ProblemOf(err) != tc.want {
			t.Errorf("%s: problem = %s, want %s (%v)", name, azure.ProblemOf(err), tc.want, err)
		}
	}
}

// Any other tenant ID works with a seeded connection, as a copy of its
// tenant, the same in every process.
func TestFakeGraphCopiesTenantsForSeededConnections(t *testing.T) {
	c := azure.FakeConnection(azure.FakeTenants[1].TenantID)
	c.TenantID = uuid.New()
	names := func(g *azure.FakeGraph) []string {
		d, err := g.Tenant(c).ApplicationsDelta(t.Context(), "")
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, a := range d.Changed {
			out = append(out, a.ObjectID.String()+" "+a.DisplayName)
		}
		return out
	}
	a, b := names(azure.NewFakeGraph()), names(azure.NewFakeGraph())
	if len(a) != len(azure.NewFakeGraph().Applications(azure.FakeTenants[1].TenantID)) || !slices.Equal(a, b) {
		t.Errorf("copies differ or aren't Fabrikam's: %v / %v", a, b)
	}
	p, err := azure.NewFakeGraph().Tenant(c).Permissions(t.Context())
	if err != nil || p.WriteMode != azure.WriteModeOwnedOnly {
		t.Errorf("the copy's write mode = %v, %v", p.WriteMode, err)
	}
}

func TestFakeGraphDelta(t *testing.T) {
	g := azure.NewFakeGraph()
	tid := azure.FakeTenants[0].TenantID
	tg := g.Tenant(azure.FakeConnection(tid))

	full, err := tg.ApplicationsDelta(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(full.Changed) != len(g.Applications(tid)) || len(full.Removed) != 0 {
		t.Fatalf("full = %d changed, %d removed", len(full.Changed), len(full.Removed))
	}
	none, err := tg.ApplicationsDelta(t.Context(), full.DeltaLink)
	if err != nil || len(none.Changed)+len(none.Removed) != 0 {
		t.Fatalf("no changes: %+v, %v", none, err)
	}

	added := g.AddApplication(tid, azure.FakeApp{DisplayName: "New"})
	g.RemoveApplication(tid, full.Changed[0].ObjectID)
	d, err := tg.ApplicationsDelta(t.Context(), none.DeltaLink)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Changed) != 1 || d.Changed[0].ObjectID != added.ObjectID {
		t.Errorf("changed = %+v, want the new app registration", d.Changed)
	}
	if !slices.Equal(d.Removed, []uuid.UUID{full.Changed[0].ObjectID}) {
		t.Errorf("removed = %v", d.Removed)
	}
	if _, err := tg.Application(t.Context(), full.Changed[0].ObjectID); !errors.Is(err, azure.ErrNotFound) {
		t.Errorf("reading a deleted app registration: %v", err)
	}

	g.ExpireDeltaLinks(tid)
	if _, err := tg.ApplicationsDelta(t.Context(), d.DeltaLink); !errors.Is(err, azure.ErrDeltaExpired) {
		t.Errorf("expired delta link: %v", err)
	}
}

func TestFakeGraphThrottlingCounts(t *testing.T) {
	reg := prometheus.NewRegistry()
	m, err := azure.NewMetrics(reg)
	if err != nil {
		t.Fatal(err)
	}
	g := azure.NewFakeGraph()
	g.Metrics = m
	tid := azure.FakeTenants[0].TenantID
	g.ThrottleNext(tid, 2)
	tg := g.Tenant(azure.FakeConnection(tid))
	for range 3 {
		if err := tg.CheckToken(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := testutil.GatherAndCount(reg, "lookout_graph_throttled_total"); err != nil || n != 1 {
		t.Fatalf("series = %d, %v", n, err)
	}
	families, _ := reg.Gather()
	for _, f := range families {
		if f.GetName() == "lookout_graph_throttled_total" {
			if got := f.GetMetric()[0].GetCounter().GetValue(); got != 2 {
				t.Errorf("throttled = %v, want 2", got)
			}
		}
	}
}

// An addPassword for a rotation into FakeGraphRefusingName is refused
// as Graph refuses one, whatever else the test has set, and creates nothing.
func TestFakeGraphRefusingNameByName(t *testing.T) {
	g := azure.NewFakeGraph()
	tid := azure.FakeTenants[0].TenantID
	app := g.AddApplication(tid, azure.FakeApp{DisplayName: "Refused"})
	tg := g.Tenant(azure.FakeConnection(tid))
	_, err := tg.AddPassword(t.Context(), app.ObjectID, "Lookout: "+azure.FakeGraphRefusingName+" 2026-11-29 · 0123abcd", time.Now().Add(time.Hour))
	ge := azure.GraphErrorOf(err)
	if ge == nil || ge.Status != 400 || ge.Code != "Fake_AddPasswordRefused" || ge.Message != azure.FakeAddPasswordRefusal().Message {
		t.Fatalf("addPassword: %v, want the fake's refusal", err)
	}
	if n := g.PasswordsAdded(tid); n != 0 {
		t.Errorf("%d client secrets added", n)
	}
	if _, err := tg.AddPassword(t.Context(), app.ObjectID, "Lookout: another-name 2026-11-29 · 0123abcd", time.Now().Add(time.Hour)); err != nil {
		t.Errorf("another name: %v", err)
	}
}

// The fake's client secret values are shaped like Entra's, so never like an
// error code, unless the test chooses them.
func TestFakeGraphClientSecretValues(t *testing.T) {
	g := azure.NewFakeGraph()
	tid := azure.FakeTenants[0].TenantID
	app := g.AddApplication(tid, azure.FakeApp{DisplayName: "Values"})
	add := func() string {
		t.Helper()
		s, err := g.Tenant(azure.FakeConnection(tid)).AddPassword(t.Context(), app.ObjectID, "v", time.Now().Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		return s.Value.Reveal()
	}
	seen := map[string]bool{}
	for range 200 {
		v := add()
		if len(v) != 40 || v[3:6] != "8Q~" || tokenerr.SafeCode(v) != "" || seen[v] {
			t.Fatalf("%q isn't a new value shaped like Entra's", v)
		}
		seen[v] = true
	}
	g.SetNewClientSecretValues(func(n int) string { return fmt.Sprintf("chosen%d", n) })
	if a, b := add(), add(); a != "chosen1" || b != "chosen2" {
		t.Errorf("%q, %q; want the chosen values", a, b)
	}
	g.SetNewClientSecretValues(nil)
	if v := add(); v[3:6] != "8Q~" {
		t.Errorf("%q, once values aren't chosen", v)
	}
	// It refuses a value it can't make, or made before, whoever chose it,
	// saying which it was by its number, not the value, which a leak sweep
	// would find.
	random := add()
	for name, tc := range map[string]struct{ value, says string }{
		"too short":             {"ab", "value 1 is 2 characters"},
		"chosen before":         {"chosen1", "value 1 was made before"},
		"made at random before": {random, "value 1 was made before"},
	} {
		g.SetNewClientSecretValues(func(int) string { return tc.value })
		func() {
			defer func() {
				r := fmt.Sprint(recover())
				if !strings.Contains(r, tc.says) || strings.Contains(r, tc.value) {
					t.Errorf("%s: %q panicked with %s", name, tc.value, r)
				}
			}()
			add()
		}()
	}
}
