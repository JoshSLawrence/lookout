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

// At 10,000 members in each of two Organizations, and 20 in a third, each
// page of the member directory, its count, a search and close matches read
// only what they need (lists-at-scale.md §2, §11):
//
//   - By name, or with a search whose words are all shorter than 3
//     letters, the page and its count read the Organization's own
//     memberships and each one's Account: no more Accounts than it has
//     members, and in the Organization of 20, no more than 20 memberships
//     either. The count of the whole list reads no Account.
//   - A search with a word of 3 letters or more, its count, a later page of
//     it and close matches use the trigram index on accounts, and never
//     scan every Account. The index narrows by the term, not by the
//     Organization, so such a search may read other Organizations' matching
//     Accounts: a broad one, "contoso", reads every Account in the
//     deployment that has it, and lists and counts only the Organization's
//     own.
//
// It checks the plans, and counts the rows read with EXPLAIN ANALYZE, not
// the clock, so it can't flake.
func TestMemberListPlansReadOnlyTheOrganization(t *testing.T) {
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
	// The plan as it ran, for counting what it read.
	analyze := func(tx pgx.Tx, sql string, args pgx.NamedArgs) planNode {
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
		return plans[0].Plan
	}

	const index = "accounts_search_trgm_idx"
	later := &listCursor{Name: "8", ID: uuid.New()}
	for _, tc := range []struct {
		what  string
		org   string
		typed string
		after *listCursor
		close bool
	}{
		{what: "the first page, by name", org: "contoso"},
		{what: "a later page, by name", org: "contoso", after: later},
		{what: "the first page of 20 members, by name", org: "tiny"},
		{what: "a later page of 20 members, by name", org: "tiny", after: later},
		{what: "a search for and", org: "contoso", typed: "and"},
		{what: "a search for two words", org: "contoso", typed: "ana anders"},
		{what: "a later page of a search", org: "contoso", typed: "and", after: &listCursor{Tier: 1, Name: "ana andersson 2", ID: uuid.New()}},
		{what: "close matches for andersn", org: "contoso", typed: "andersn", close: true},
		{what: "a search for an", org: "contoso", typed: "an"},
		{what: "a later page of a search for an", org: "contoso", typed: "an", after: &listCursor{Tier: 1, Name: "ana andersson 2", ID: uuid.New()}},
		{what: "a search for e a", org: "contoso", typed: "e a"},
		{what: "a search for an, of 20 members", org: "tiny", typed: "an"},
	} {
		q, err := search.Parse(tc.typed)
		if err != nil {
			t.Fatal(err)
		}
		org := orgs[tc.org]
		err = pgx.BeginFunc(ctx, d.App, func(tx pgx.Tx) error {
			lq := buildMemberList(org, q)
			sql := ""
			if tc.close {
				sql, err = lq.closeQuery(ctx, tx, q)
				if err != nil {
					return err
				}
			} else {
				sql = lq.pageQuery(tc.after, DefaultMemberLimit+1)
			}
			queries := map[string]string{"the page": sql}
			if !tc.close {
				queries["the count"] = lq.countSQL()
			}
			for which, sql := range queries {
				p := explain(tx, sql, lq.args)
				if strings.Contains(p, "Seq Scan on accounts") {
					t.Errorf("%s, %s, reads every Account:\n%s", tc.what, which, p)
				}
				if q.Narrows() {
					if !strings.Contains(p, index) {
						t.Errorf("%s, %s, doesn't use %s:\n%s", tc.what, which, index, p)
					}
					continue
				}
				// Read by the Organization's own memberships: no more
				// Accounts than it has members, and none for the count of
				// the whole list.
				ran := analyze(tx, sql, lq.args)
				most := members[tc.org]
				if q.Empty() && which == "the count" {
					most = 0
				}
				if n := ran.read("accounts"); n > most {
					t.Errorf("%s, %s, reads %d Accounts, more than %d:\n%s", tc.what, which, n, most, p)
				}
				// Nor more memberships, where the Organization is a few of
				// them. Where it's half, as Contoso is, the planner may scan
				// them all, which is no more than the deployment's.
				if n := ran.read("organization_members"); tc.org == "tiny" && n > members[tc.org] {
					t.Errorf("%s, %s, reads %d memberships, more than the Organization's %d:\n%s", tc.what, which, n, members[tc.org], p)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	// A broad search, "contoso", is in every Account's address, in every
	// Organization. In Contoso it uses the trigram index, which narrows by
	// the term and not by the Organization, so it reads every matching
	// Account in the deployment, Fabrikam's and the Organization of 20's
	// too: the planner can't see the folded term, in a subquery, and expects
	// about 100 matches. Only what it lists and counts is checked: Contoso's own.
	err := pgx.BeginFunc(ctx, d.App, func(tx pgx.Tx) error {
		q, err := search.Parse("contoso")
		if err != nil {
			return err
		}
		lq := buildMemberList(orgs["contoso"], q)
		for which, sql := range map[string]string{"the page": lq.pageQuery(nil, DefaultMemberLimit+1), "the count": lq.countSQL()} {
			if p := explain(tx, sql, lq.args); !strings.Contains(p, index) || strings.Contains(p, "Seq Scan on accounts") {
				t.Errorf("a broad search, %s, doesn't use %s, or reads every Account by a scan:\n%s", which, index, p)
			}
		}
		var total int
		if err := tx.QueryRow(ctx, lq.countSQL(), lq.args).Scan(&total); err != nil {
			return err
		}
		if total != members["contoso"] {
			t.Errorf("a broad search counts %d, want the Organization's %d", total, members["contoso"])
		}
		rows, err := tx.Query(ctx, lq.pageQuery(nil, DefaultMemberLimit+1), lq.args)
		if err != nil {
			return err
		}
		found, err := pgx.CollectRows(rows, pgx.RowToStructByName[memberListRow])
		if err != nil {
			return err
		}
		ids := make([]uuid.UUID, len(found))
		for i, r := range found {
			ids[i] = r.ID
		}
		var theirs int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM organization_members WHERE organization_id = $1 AND account_id = ANY($2)`,
			orgs["contoso"], ids).Scan(&theirs); err != nil {
			return err
		}
		if len(found) != DefaultMemberLimit+1 || theirs != len(found) {
			t.Errorf("a broad search lists %d members, %d of them the Organization's; want %d, all its own", len(found), theirs, DefaultMemberLimit+1)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// read is how many rows the scans of relation under n read, in all their
// loops: what each returned, and removed by its filter or recheck. A
// bitmap index scan has no relation of its own; the heap scan over it
// reads its rows, so they're counted once.
func (n planNode) read(relation string) int {
	read := 0.0
	if n.Relation == relation {
		read = (n.Rows + n.FilterRemoved + n.RecheckGone) * n.Loops
	}
	for _, c := range n.Plans {
		read += float64(c.read(relation))
	}
	return int(read)
}
