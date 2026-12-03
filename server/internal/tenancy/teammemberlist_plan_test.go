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

// At 10,000 members in each of two Organizations, with a Team of 5,000 and
// a Team of 20 in one of them, each page of a Team's members, its count, a
// search and close matches read only the Team: its own memberships, and
// each one's Account, so no more Accounts than the Team has members, and,
// for the Team of 20, no more than 20 memberships either. The count of the
// whole list reads no Account (lists-at-scale.md §6.2).
//
// It counts the rows read with EXPLAIN ANALYZE, not the clock, so it can't
// flake.
func TestTeamMemberListPlansReadOnlyTheTeam(t *testing.T) {
	d := dbtest.Migrated(t)
	ctx := t.Context()
	var creator uuid.UUID
	if err := d.App.QueryRow(ctx, `INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name)
		VALUES (gen_random_uuid(), gen_random_uuid(), 'Avery') RETURNING id`).Scan(&creator); err != nil {
		t.Fatal(err)
	}
	orgs := map[string]uuid.UUID{}
	for _, slug := range []string{"contoso", "fabrikam"} {
		var org uuid.UUID
		if err := d.App.QueryRow(ctx, `INSERT INTO organizations (slug, name, created_by) VALUES ($1, $1, $2) RETURNING id`,
			slug, creator).Scan(&org); err != nil {
			t.Fatal(err)
		}
		orgs[slug] = org
		// Names, emails and usernames of random hex digits, which never
		// spell "and" or "ers", and 30 Anderssons in each.
		if _, err := d.App.Exec(ctx, `
			WITH made AS (
				INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name, email, username)
				SELECT gen_random_uuid(), gen_random_uuid(),
					CASE WHEN n <= 30 THEN 'Ana Andersson ' || n ELSE md5($1::uuid::text || n) END,
					md5('e' || $1::uuid::text || n) || '@contoso.example',
					md5('u' || $1::uuid::text || n)
				FROM generate_series(1, 10000) n
				RETURNING id
			)
			INSERT INTO organization_members (organization_id, account_id, role)
			SELECT $1::uuid, id, 'member' FROM made`, org); err != nil {
			t.Fatal(err)
		}
	}
	teams := map[string]uuid.UUID{}
	size := map[string]int{"large": 5000, "small": 20}
	for _, name := range []string{"large", "small"} {
		// The Team and its members together, as every Team keeps a Team
		// owner. Every tenth is one; the Anderssons are among the first.
		err := pgx.BeginFunc(ctx, d.App, func(tx pgx.Tx) error {
			var team uuid.UUID
			if err := tx.QueryRow(ctx, `INSERT INTO teams (organization_id, name, created_by) VALUES ($1, $2, $3) RETURNING id`,
				orgs["contoso"], name, creator).Scan(&team); err != nil {
				return err
			}
			teams[name] = team
			_, err := tx.Exec(ctx, `
				INSERT INTO team_members (team_id, organization_id, account_id, role)
				SELECT $1, om.organization_id, om.account_id, CASE WHEN row_number() OVER () % 10 = 0 THEN 'owner' ELSE 'member' END
				FROM (SELECT om.* FROM organization_members om JOIN accounts a ON a.id = om.account_id
					WHERE om.organization_id = $2 ORDER BY a.display_name LIKE 'Ana Andersson%' DESC, om.account_id LIMIT $3) om`,
				team, orgs["contoso"], size[name])
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// As autovacuum would; only the owner role may.
	if _, err := d.Owner.Exec(ctx, `VACUUM ANALYZE accounts, organization_members, team_members`); err != nil {
		t.Fatal(err)
	}

	analyze := func(tx pgx.Tx, sql string, args pgx.NamedArgs) (planNode, string) {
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
		return plans[0].Plan, string(raw)
	}

	later := &listCursor{Role: roleRankMember, Name: "8", ID: uuid.New()}
	for _, tc := range []struct {
		what  string
		team  string
		typed string
		after *listCursor
		close bool
	}{
		{what: "the first page", team: "large"},
		{what: "a later page", team: "large", after: later},
		{what: "the first page of 20", team: "small"},
		{what: "a later page of 20", team: "small", after: later},
		{what: "a search for and", team: "large", typed: "and"},
		{what: "a search for and, of 20", team: "small", typed: "and"},
		{what: "a search for two words", team: "large", typed: "ana anders"},
		{what: "a later page of a search", team: "large", typed: "and", after: &listCursor{Tier: 1, Role: roleRankMember, Name: "ana andersson 2", ID: uuid.New()}},
		{what: "a search for an", team: "large", typed: "an"},
		{what: "a search for e a", team: "small", typed: "e a"},
		{what: "close matches for andersn", team: "large", typed: "andersn", close: true},
		{what: "close matches for andersn, of 20", team: "small", typed: "andersn", close: true},
	} {
		q, err := search.Parse(tc.typed)
		if err != nil {
			t.Fatal(err)
		}
		err = pgx.BeginFunc(ctx, d.App, func(tx pgx.Tx) error {
			lq := buildTeamMemberList(orgs["contoso"], teams[tc.team], q)
			sql := ""
			if tc.close {
				sql, err = lq.closeQuery(ctx, tx, q)
				if err != nil {
					return err
				}
			} else {
				sql = lq.pageQuery(tc.after, DefaultTeamMemberLimit+1)
			}
			queries := map[string]string{"the page": sql}
			if !tc.close {
				queries["the count"] = lq.countSQL()
			}
			for which, sql := range queries {
				ran, raw := analyze(tx, sql, lq.args)
				most := size[tc.team]
				if q.Empty() && which == "the count" {
					most = 0
				}
				if n := ran.read("accounts"); n > most {
					t.Errorf("%s, %s, reads %d Accounts, more than %d:\n%s", tc.what, which, n, most, raw)
				}
				if strings.Contains(raw, `"Relation Name": "organization_members"`) {
					t.Errorf("%s, %s, reads the Organization's memberships:\n%s", tc.what, which, raw)
				}
				// Nor more memberships than the Team's, where the Team is
				// few of them. Where it's half the deployment's, the planner
				// may scan them all.
				if n := ran.read("team_members"); tc.team == "small" && n > size[tc.team] {
					t.Errorf("%s, %s, reads %d Team memberships, more than the Team's %d:\n%s", tc.what, which, n, size[tc.team], raw)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
