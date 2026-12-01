package tenancy

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/search"
)

// Its plans are checked with the server's settings (dbtest.Main isn't
// called in this package).
func TestTeamListServerSettings(t *testing.T) {
	dbtest.CheckServerSettings(t)
}

// At 10,000 Teams in an Organization, and as many in another, each page of
// the Teams list, its count, a search of 3 letters or more and a
// close-match search use an index: the name's for the list by name, any of
// the Organization's for its count, the trigram index for a search (lists-at-scale.md §2, §11). It checks the
// plan, not the clock, so it can't flake.
func TestTeamListPlansUseTheIndexes(t *testing.T) {
	d := dbtest.Migrated(t)
	ctx := t.Context()
	// Owen owns every Team, as every Team keeps a Team owner; Avery, who
	// asks, is on 50 of Contoso's, for Your Teams.
	var account, owner uuid.UUID
	for name, id := range map[string]*uuid.UUID{"Avery": &account, "Owen": &owner} {
		if err := d.App.QueryRow(ctx, `INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name)
			VALUES (gen_random_uuid(), gen_random_uuid(), $1) RETURNING id`, name).Scan(id); err != nil {
			t.Fatal(err)
		}
	}
	var orgs [2]uuid.UUID
	for i, slug := range []string{"contoso", "fabrikam"} {
		if err := d.App.QueryRow(ctx, `INSERT INTO organizations (slug, name, created_by) VALUES ($1, $1, $2) RETURNING id`,
			slug, account).Scan(&orgs[i]); err != nil {
			t.Fatal(err)
		}
		if _, err := d.App.Exec(ctx, `INSERT INTO organization_members (organization_id, account_id, role) VALUES ($1, $2, 'admin'), ($1, $3, 'member')`,
			orgs[i], account, owner); err != nil {
			t.Fatal(err)
		}
		// Names of random hex digits, which never spell "pay", and, in
		// Contoso, 30 Payments Teams.
		if _, err := d.App.Exec(ctx, `
			WITH made AS (
				INSERT INTO teams (organization_id, name, created_by)
				SELECT $1::uuid, CASE WHEN $3 AND n <= 30 THEN 'Payments ' || n ELSE md5($1::uuid::text || n) END, $2
				FROM generate_series(1, 10000) n
				RETURNING id, organization_id
			)
			INSERT INTO team_members (team_id, organization_id, account_id, role)
			SELECT id, organization_id, $2, 'owner' FROM made`, orgs[i], owner, i == 0); err != nil {
			t.Fatal(err)
		}
	}
	// Avery is on 20 of the Payments Teams and 30 others.
	if _, err := d.App.Exec(ctx, `
		INSERT INTO team_members (team_id, organization_id, account_id, role)
		SELECT id, organization_id, $2, 'member' FROM (
			(SELECT id, organization_id FROM teams WHERE organization_id = $1 AND name LIKE 'Payments %' ORDER BY name LIMIT 20)
			UNION ALL
			(SELECT id, organization_id FROM teams WHERE organization_id = $1 AND name NOT LIKE 'Payments %' ORDER BY id LIMIT 30)
		) mine`, orgs[0], account); err != nil {
		t.Fatal(err)
	}
	// As autovacuum would; only the owner role may.
	if _, err := d.Owner.Exec(ctx, `VACUUM ANALYZE teams, team_members`); err != nil {
		t.Fatal(err)
	}
	m := Membership{AccountID: account, OrgID: orgs[0], Role: RoleAdmin}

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
	// Your Teams reads the asking Account's memberships, by its index,
	// and only their Teams.
	const yours = "team_members_organization_account_idx"
	for _, tc := range []struct {
		what  string
		typed string
		mine  bool
		after *teamCursor
		close bool
		index string
	}{
		{what: "the first page of Your Teams", mine: true, index: yours},
		{what: "a later page of Your Teams", mine: true, after: &teamCursor{Name: "8", ID: uuid.New()}, index: yours},
		{what: "a search of Your Teams", typed: "pay", mine: true, index: yours},
		{what: "close matches among Your Teams", typed: "paymnts", mine: true, close: true, index: yours},
		{what: "the first page, by name", index: "teams_organization_lower_name_key"},
		{what: "a later page, by name", after: &teamCursor{Name: "8", ID: uuid.New()}, index: "teams_organization_lower_name_key"},
		{what: "a search for pay", typed: "pay", index: "teams_search_trgm_idx"},
		{what: "a search for two words", typed: "payments 2", index: "teams_search_trgm_idx"},
		{what: "a later page of a search", typed: "pay", after: &teamCursor{Tier: 1, Name: "payments 2", ID: uuid.New()}, index: "teams_search_trgm_idx"},
		{what: "close matches for paymnts", typed: "paymnts", close: true, index: "teams_search_trgm_idx"},
	} {
		q, err := search.Parse(tc.typed)
		if err != nil {
			t.Fatal(err)
		}
		err = pgx.BeginFunc(ctx, d.App, func(tx pgx.Tx) error {
			lq := buildTeamList(m, q, TeamFilter{Query: tc.typed, Mine: tc.mine})
			sql := ""
			if tc.close {
				sql, err = lq.closeQuery(ctx, tx, q)
				if err != nil {
					return err
				}
			} else {
				sql = lq.pageQuery(tc.after, DefaultTeamLimit+1)
			}
			if p := explain(tx, sql, lq.args); !strings.Contains(p, tc.index) || strings.Contains(p, "Seq Scan on team") {
				t.Errorf("%s doesn't use %s, or reads every Team:\n%s", tc.what, tc.index, p)
			}
			// The total, too, unless it's close matches', which have none: a
			// search's with the trigram index, and the list's with any of
			// the Organization's; Your Teams', through the Account's
			// memberships, by either of team_members' indexes.
			if !tc.close {
				p := explain(tx, lq.countSQL(), lq.args)
				uses := strings.Contains(p, tc.index)
				switch {
				case tc.mine:
					uses = strings.Contains(p, yours) || strings.Contains(p, "team_members_pkey")
				case q.Empty():
					uses = strings.Contains(p, "Index Cond: (organization_id =")
				}
				if strings.Contains(p, "Seq Scan on team") || !uses {
					t.Errorf("the count of %s reads every Team, or no index of %s:\n%s", tc.what, tc.index, p)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
