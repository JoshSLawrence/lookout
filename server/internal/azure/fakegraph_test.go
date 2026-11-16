package azure_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/JoshSLawrence/lookout-v3/server/internal/auth"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
)

// The fake Entra tenants are the fake sign-in identities' home tenants, so
// registering one with "users may sign in" lets its people in.
func TestFakeTenantsAreTheFakeIdentitiesTenants(t *testing.T) {
	homes := map[uuid.UUID]bool{}
	for _, id := range auth.FakeIdentities {
		homes[id.TenantID] = true
	}
	for _, s := range azure.FakeTenants {
		if !homes[s.TenantID] {
			t.Errorf("fake tenant %s (%s) is no fake identity's home tenant", s.DisplayName, s.TenantID)
		}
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
