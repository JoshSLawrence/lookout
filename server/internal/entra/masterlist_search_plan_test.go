package entra_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/search"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// searchPlanNode is a node of a plan as it ran, from EXPLAIN (ANALYZE,
// FORMAT JSON).
type searchPlanNode struct {
	Relation      string           `json:"Relation Name"`
	Rows          float64          `json:"Actual Rows"`
	Loops         float64          `json:"Actual Loops"`
	FilterRemoved float64          `json:"Rows Removed by Filter"`
	RecheckGone   float64          `json:"Rows Removed by Index Recheck"`
	Plans         []searchPlanNode `json:"Plans"`
}

// mostRead is the most rows any one scan of relation under n read, in all
// its loops: what it returned, and removed by its filter or recheck. A
// bitmap index scan has no relation of its own; the heap scan over it
// reads its rows.
func (n searchPlanNode) mostRead(relation string) int {
	most := 0.0
	if n.Relation == relation {
		most = (n.Rows + n.FilterRemoved + n.RecheckGone) * n.Loops
	}
	for _, c := range n.Plans {
		most = max(most, float64(c.mostRead(relation)))
	}
	return int(most)
}

// At 10,000 app registrations in each of two Organizations, and 20 in a
// third, the master list's search reads only what it needs
// (lists-at-scale.md §2, §11, "As built: slice 8"):
//
//   - A search with a word of 3 letters or more, ranked or by a sort
//     chosen, its count, a later page of it, a bulk action's selection of
//     it, and close matches use the trigram index on app_registrations,
//     and never scan every app registration. The index narrows by the
//     term; the Organization narrows it further where the planner chooses.
//   - A search whose words are all shorter than 3 letters, which the index
//     can't narrow, reads the Organization's own app registrations, and
//     each one's own row by its key: in the Organization of 20, no scan
//     reads more than 20. Where the Organization is half the app
//     registrations, as Contoso is here, the planner may scan them all,
//     which the test allows, as slices 4 to 7's do of memberships.
//
// It checks the plans, and counts the rows read with EXPLAIN ANALYZE, not
// the clock, so it can't flake.
func TestMasterListSearchPlansReadOnlyTheOrganization(t *testing.T) {
	d := dbtest.Migrated(t)
	ctx := t.Context()
	pool := d.App
	sizes := map[string]int{"contoso": 10000, "fabrikam": 10000, "tiny": 20}
	members := map[string]tenancy.Membership{}
	for _, slug := range []string{"contoso", "fabrikam", "tiny"} {
		members[slug] = seedPerfOrganization(t, pool, slug, sizes[slug])
	}
	// As autovacuum would; only the owner role may.
	if _, err := d.Owner.Exec(ctx, `VACUUM ANALYZE`); err != nil {
		t.Fatal(err)
	}
	appID := perfAppID(t, pool, members["contoso"])
	now := time.Now()

	explain := func(tx pgx.Tx, sql string, args pgx.NamedArgs) string {
		t.Helper()
		rows, err := tx.Query(ctx, "EXPLAIN "+sql, args)
		if err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(lines, "\n")
	}
	analyze := func(tx pgx.Tx, sql string, args pgx.NamedArgs) searchPlanNode {
		t.Helper()
		var raw []byte
		if err := tx.QueryRow(ctx, "EXPLAIN (ANALYZE, FORMAT JSON) "+sql, args).Scan(&raw); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		var plans []struct {
			Plan searchPlanNode `json:"Plan"`
		}
		if err := json.Unmarshal(raw, &plans); err != nil || len(plans) != 1 {
			t.Fatalf("read the plan: %v\n%s", err, raw)
		}
		return plans[0].Plan
	}

	const index = "app_registrations_search_trgm_idx"
	for _, tc := range []struct {
		what  string
		org   string
		o     entra.ListOptions
		after *entra.ListAfter
		close bool
	}{
		{what: "a search for payroll", org: "contoso", o: entra.ListOptions{Filter: entra.Filter{Name: "payroll"}}},
		{what: "a search for payroll, by name", org: "contoso", o: entra.ListOptions{Sort: entra.SortName, Filter: entra.Filter{Name: "payroll"}}},
		{what: "a search for payroll, by next expiry", org: "contoso", o: entra.ListOptions{Sort: entra.SortNextExpiry, Filter: entra.Filter{Name: "payroll"}}},
		{what: "a search for two words", org: "contoso", o: entra.ListOptions{Filter: entra.Filter{Name: "payroll 1f"}}},
		{what: "a later page of a search", org: "contoso", o: entra.ListOptions{Filter: entra.Filter{Name: "payroll"}},
			after: &entra.ListAfter{Tier: search.TierWordPrefix, Name: "8 payroll", ID: uuid.New()}},
		{what: "a search by application ID", org: "contoso", o: entra.ListOptions{Filter: entra.Filter{Name: appID[:13]}}},
		{what: "a search for payroll, unclaimed", org: "contoso", o: entra.ListOptions{Filter: entra.Filter{Name: "payroll", Claimed: new(false)}}},
		{what: "a search for payroll, of 20", org: "tiny", o: entra.ListOptions{Filter: entra.Filter{Name: "payroll"}}},
		{what: "close matches for payrolk", org: "contoso", o: entra.ListOptions{Filter: entra.Filter{Name: "payrolk"}}, close: true},
		{what: "a search for a", org: "contoso", o: entra.ListOptions{Filter: entra.Filter{Name: "a"}}},
		{what: "a search for 1 f", org: "contoso", o: entra.ListOptions{Filter: entra.Filter{Name: "1 f"}}},
		{what: "a later page of a search for a", org: "contoso", o: entra.ListOptions{Filter: entra.Filter{Name: "a"}},
			after: &entra.ListAfter{Tier: search.TierPrefix, Name: "a8", ID: uuid.New()}},
		{what: "a search for a, by name", org: "contoso", o: entra.ListOptions{Sort: entra.SortName, Filter: entra.Filter{Name: "a"}}},
		{what: "a search for a, of 20", org: "tiny", o: entra.ListOptions{Filter: entra.Filter{Name: "a"}}},
		{what: "a search for 1 f, of 20", org: "tiny", o: entra.ListOptions{Filter: entra.Filter{Name: "1 f"}}},
		{what: "a later page of a search for a, of 20", org: "tiny", o: entra.ListOptions{Filter: entra.Filter{Name: "a"}},
			after: &entra.ListAfter{Tier: search.TierPrefix, Name: "a8", ID: uuid.New()}},
		{what: "a search for a, by name, of 20", org: "tiny", o: entra.ListOptions{Sort: entra.SortName, Filter: entra.Filter{Name: "a"}}},
	} {
		q, err := search.Parse(tc.o.Filter.Name)
		if err != nil {
			t.Fatal(err)
		}
		m := members[tc.org]
		tc.o.Size = entra.DefaultPageSize
		err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			queries := map[string]string{}
			var args pgx.NamedArgs
			if tc.close {
				sql, a, err := entra.CloseSQL(ctx, tx, m.OrgID, now, tc.o)
				if err != nil {
					return err
				}
				queries["the close matches"], args = sql, a
			} else {
				page, count, a := entra.ListSQLAfter(m.OrgID, now, tc.o, tc.after)
				queries["the page"], queries["the count"], args = page, count, a
				if tc.after == nil {
					matching, a, err := entra.MatchingSQL(m.OrgID, tc.o.Filter, tc.o.Sort, tc.o.Descending, now)
					if err != nil {
						return err
					}
					queries["a bulk action's selection"] = matching
					for k, v := range a {
						args[k] = v
					}
				}
			}
			for which, sql := range queries {
				p := explain(tx, sql, args)
				if q.Narrows() {
					if !strings.Contains(p, index) || strings.Contains(p, "Seq Scan on app_registrations") {
						t.Errorf("%s, %s, doesn't use %s, or reads every app registration:\n%s", tc.what, which, index, p)
					}
					continue
				}
				if tc.org != "tiny" {
					continue
				}
				// Short words: the Organization's own app registrations,
				// each read once by each scan.
				if strings.Contains(p, "Seq Scan on app_registrations") {
					t.Errorf("%s, %s, reads every app registration:\n%s", tc.what, which, p)
				}
				if n := analyze(tx, sql, args).mostRead("app_registrations"); n > sizes[tc.org] {
					t.Errorf("%s, %s, reads %d app registrations in one scan, more than the Organization's %d:\n%s",
						tc.what, which, n, sizes[tc.org], p)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
