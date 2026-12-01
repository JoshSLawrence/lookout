package tenancy

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/search"
)

// At 10,000 members in each of two Organizations, and 20 in a third, the
// member search reads only what it needs (lists-at-scale.md §2, §11):
//
//   - A search with a word of 3 letters or more, and close matches, use the
//     trigram index on accounts, and never read every Account.
//   - A search whose words are all shorter, which the index can't narrow,
//     reads the Organization's own members' Accounts, and none of another
//     Organization's: in the Organization of 20, 20 at the most.
//
// It checks the plans, and counts the Accounts read with EXPLAIN ANALYZE,
// not the clock, so it can't flake.
func TestMemberSearchPlansUseTheIndexes(t *testing.T) {
	d := dbtest.Migrated(t)
	ctx := t.Context()
	var creator uuid.UUID
	if err := d.App.QueryRow(ctx, `INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name)
		VALUES (gen_random_uuid(), gen_random_uuid(), 'Avery') RETURNING id`).Scan(&creator); err != nil {
		t.Fatal(err)
	}
	orgs := map[string]uuid.UUID{}
	members := map[string]int{"contoso": 10000, "fabrikam": 10000, "tiny": 20}
	for _, slug := range []string{"contoso", "fabrikam", "tiny"} {
		var org uuid.UUID
		if err := d.App.QueryRow(ctx, `INSERT INTO organizations (slug, name, created_by) VALUES ($1, $1, $2) RETURNING id`,
			slug, creator).Scan(&org); err != nil {
			t.Fatal(err)
		}
		orgs[slug] = org
		// Names, emails and usernames of random hex digits, which never
		// spell "and" or "ers", and, in Contoso, 30 Anderssons.
		if _, err := d.App.Exec(ctx, `
			WITH made AS (
				INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name, email, username)
				SELECT gen_random_uuid(), gen_random_uuid(),
					CASE WHEN $2 AND n <= 30 THEN 'Ana Andersson ' || n ELSE md5($1::uuid::text || n) END,
					md5('e' || $1::uuid::text || n) || '@contoso.example',
					md5('u' || $1::uuid::text || n)
				FROM generate_series(1, $3::int) n
				RETURNING id
			)
			INSERT INTO organization_members (organization_id, account_id, role)
			SELECT $1::uuid, id, 'member' FROM made`, org, slug == "contoso", members[slug]); err != nil {
			t.Fatal(err)
		}
	}
	// As autovacuum would; only the owner role may.
	if _, err := d.Owner.Exec(ctx, `VACUUM ANALYZE accounts, organization_members`); err != nil {
		t.Fatal(err)
	}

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
	// How many Accounts the query reads, as it runs: every row a scan of
	// accounts or of one of its indexes returned or removed, in each loop.
	accountsRead := func(tx pgx.Tx, sql string, args pgx.NamedArgs) int {
		t.Helper()
		var raw []byte
		if err := tx.QueryRow(ctx, "EXPLAIN (ANALYZE, FORMAT JSON) "+sql, args).Scan(&raw); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		var plans []struct {
			Plan planNode `json:"Plan"`
		}
		if err := json.Unmarshal(raw, &plans); err != nil || len(plans) != 1 {
			t.Fatalf("read the plan: %v\n%s", err, raw)
		}
		return plans[0].Plan.accountsRead()
	}

	const index = "accounts_search_trgm_idx"
	for _, tc := range []struct {
		what  string
		org   string
		typed string
		close bool
	}{
		{what: "a search for and", org: "contoso", typed: "and"},
		{what: "a search for two words", org: "contoso", typed: "ana anders"},
		{what: "close matches for andersn", org: "contoso", typed: "andersn", close: true},
		{what: "a search for an", org: "contoso", typed: "an"},
		{what: "a search for e a", org: "contoso", typed: "e a"},
		{what: "a search for an, of 20 members", org: "tiny", typed: "an"},
		{what: "a search for e a, of 20 members", org: "tiny", typed: "e a"},
	} {
		q, err := search.Parse(tc.typed)
		if err != nil {
			t.Fatal(err)
		}
		org := orgs[tc.org]
		err = pgx.BeginFunc(ctx, d.App, func(tx pgx.Tx) error {
			sql, args := memberSearchQuery(org, q, MaxMemberSearchLimit)
			if tc.close {
				sql, args, err = closeMemberQuery(ctx, tx, org, q, []uuid.UUID{uuid.New()}, MaxMemberSearchLimit)
				if err != nil {
					return err
				}
			}
			p := explain(tx, sql, args)
			if strings.Contains(p, "Seq Scan on accounts") {
				t.Errorf("%s reads every Account:\n%s", tc.what, p)
			}
			if q.Narrows() && !strings.Contains(p, index) {
				t.Errorf("%s doesn't use %s:\n%s", tc.what, index, p)
			}
			if !q.Narrows() {
				if n := accountsRead(tx, sql, args); n > members[tc.org] {
					t.Errorf("%s reads %d Accounts, more than the Organization's %d members:\n%s", tc.what, n, members[tc.org], p)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// planNode is a node of EXPLAIN (ANALYZE, FORMAT JSON)'s plan, as far as
// accountsRead needs it.
type planNode struct {
	Relation      string     `json:"Relation Name"`
	Index         string     `json:"Index Name"`
	Rows          float64    `json:"Actual Rows"`
	Loops         float64    `json:"Actual Loops"`
	FilterRemoved float64    `json:"Rows Removed by Filter"`
	RecheckGone   float64    `json:"Rows Removed by Index Recheck"`
	Plans         []planNode `json:"Plans"`
}

// accountsRead is how many rows the scans of accounts, and of its indexes,
// under n read, in all their loops.
func (n planNode) accountsRead() int {
	read := 0.0
	if n.Relation == "accounts" || strings.HasPrefix(n.Index, "accounts_") {
		read = (n.Rows + n.FilterRemoved + n.RecheckGone) * n.Loops
	}
	for _, c := range n.Plans {
		read += float64(c.accountsRead())
	}
	return int(read)
}
