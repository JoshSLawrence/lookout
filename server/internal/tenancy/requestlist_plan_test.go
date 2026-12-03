package tenancy

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/search"
)

// With 2,000 pending and 2,000 decided requests of each kind in one
// Organization, 20 of each in another, and 10,000 of each in a third, every
// page of every tab of the first two, its count, a search and close
// matches read only the Organization's own requests, and only those of the
// tab's status: never another Organization's, for an Organization admin or
// anyone else (lists-at-scale.md §6.4). Where one Organization is most of
// a table, the planner may rightly scan it all, so the third is the large
// one, and isn't asked.
//
// It counts the rows read with EXPLAIN ANALYZE, not the clock, so it can't
// flake.
func TestRequestListPlansReadOnlyTheOrganization(t *testing.T) {
	d := dbtest.Migrated(t)
	ctx := t.Context()
	var creator uuid.UUID
	if err := d.App.QueryRow(ctx, `INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name)
		VALUES (gen_random_uuid(), gen_random_uuid(), 'Avery') RETURNING id`).Scan(&creator); err != nil {
		t.Fatal(err)
	}
	type org struct {
		id    uuid.UUID
		owner uuid.UUID
		teams []uuid.UUID
		// each is how many requests of each kind it has of each status.
		each int
	}
	orgs := map[string]*org{}
	for _, o := range []struct {
		slug                string
		apps, teams, people int
	}{
		// 100 app registrations by 20 Teams, and 100 people by 20 Teams,
		// are 2,000 pending of each kind.
		{"contoso", 100, 20, 100},
		{"fabrikam", 500, 20, 500},
		{"tailspin", 5, 4, 5},
	} {
		g := &org{each: o.apps * o.teams}
		orgs[o.slug] = g
		err := pgx.BeginFunc(ctx, d.App, func(tx pgx.Tx) error {
			if err := tx.QueryRow(ctx, `INSERT INTO organizations (slug, name, created_by) VALUES ($1, $1, $2) RETURNING id`,
				o.slug, creator).Scan(&g.id); err != nil {
				return err
			}
			// People, the first a Team owner of every Team, with names of
			// random hex digits, which never spell "and", and some
			// Anderssons.
			if _, err := tx.Exec(ctx, `
				WITH made AS (
					INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name)
					SELECT gen_random_uuid(), gen_random_uuid(),
						CASE WHEN n % 50 = 1 THEN 'Ana Andersson ' || n ELSE md5($1::uuid::text || n) END
					FROM generate_series(1, $2::integer) n
					RETURNING id
				)
				INSERT INTO organization_members (organization_id, account_id, role)
				SELECT $1::uuid, id, 'member' FROM made`, g.id, o.people); err != nil {
				return err
			}
			if err := tx.QueryRow(ctx, `SELECT account_id FROM organization_members WHERE organization_id = $1 ORDER BY account_id LIMIT 1`,
				g.id).Scan(&g.owner); err != nil {
				return err
			}
			rows, err := tx.Query(ctx, `
				WITH t AS (
					INSERT INTO teams (organization_id, name, created_by)
					SELECT $1, md5($1::uuid::text || 'team' || n), $2 FROM generate_series(1, $3::integer) n
					RETURNING id, organization_id
				)
				INSERT INTO team_members (team_id, organization_id, account_id, role)
				SELECT id, organization_id, $2, 'owner' FROM t RETURNING team_id`, g.id, g.owner, o.teams)
			if err != nil {
				return err
			}
			g.teams, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
			if err != nil {
				return err
			}
			tenant := uuid.New()
			if _, err := tx.Exec(ctx, `INSERT INTO entra_tenants (tenant_id, organization_id, display_name, client_id, client_secret_key_version, client_secret_ciphertext)
				VALUES ($1, $2, 'Tenant', gen_random_uuid(), 1, '\x00')`, tenant, g.id); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO app_registrations (organization_id, entra_tenant_id, object_id, app_id, display_name)
				SELECT $1, $2, gen_random_uuid(), gen_random_uuid(), md5($1::uuid::text || 'app' || n) FROM generate_series(1, $3::integer) n`,
				g.id, tenant, o.apps); err != nil {
				return err
			}
			// Each app registration requested by each Team, pending and
			// decided, by the Team owner; and each person asking to join
			// each Team, pending and decided. A minute apart, from a year
			// ago.
			// A Transfer request is declined, not denied.
			transferStatus := map[string]string{"pending": "pending", "denied": "declined"}
			for _, status := range []string{"pending", "denied"} {
				decided := "NULL::timestamptz"
				if status != "pending" {
					decided = "now() - interval '1 year' + row_number() OVER () * interval '1 minute' + interval '1 hour'"
				}
				if _, err := tx.Exec(ctx, fmt.Sprintf(`
					INSERT INTO claim_requests (organization_id, app_registration_id, team_id, team_name, requested_by, justification, status, created_at, decided_at)
					SELECT $1, a.id, t.team_id, 'Team', $2, 'We run it.', $3, now() - interval '1 year' + row_number() OVER () * interval '1 minute', %s
					FROM app_registrations a CROSS JOIN team_members t
					WHERE a.organization_id = $1 AND t.organization_id = $1`, decided), g.id, g.owner, status); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, fmt.Sprintf(`
					INSERT INTO membership_requests (organization_id, team_id, team_name, requested_by, status, created_at, decided_at)
					SELECT $1, t.team_id, 'Team', om.account_id, $2, now() - interval '1 year' + row_number() OVER () * interval '1 minute', %s
					FROM organization_members om CROSS JOIN team_members t
					WHERE om.organization_id = $1 AND t.organization_id = $1`, decided), g.id, status); err != nil {
					return err
				}
				// Each app registration offered by a Team to the next, by the
				// Team owner: one pending at most, as there can be.
				if _, err := tx.Exec(ctx, fmt.Sprintf(`
					INSERT INTO transfer_requests (organization_id, app_registration_id, from_team_id, from_team_name, to_team_id,
						to_team_name, requested_by, status, created_at, decided_at)
					SELECT $1, a.id, ($3::uuid[])[1 + n %% cardinality($3::uuid[])], 'Team', ($3::uuid[])[1 + (n + 1) %% cardinality($3::uuid[])],
						'Other Team', $2, $4, now() - interval '1 year' + n * interval '1 minute', %s
					FROM (SELECT id, row_number() OVER (ORDER BY id) AS n FROM app_registrations WHERE organization_id = $1) a`,
					strings.ReplaceAll(decided, "row_number() OVER ()", "n")), g.id, g.owner, g.teams, transferStatus[status]); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// As autovacuum would; only the owner role may.
	if _, err := d.Owner.Exec(ctx, `VACUUM ANALYZE accounts, organization_members, teams, team_members, app_registrations, claim_requests, membership_requests,
		transfer_requests`); err != nil {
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

	later := &requestCursor{At: time.Now().Add(-180 * 24 * time.Hour), ID: uuid.New()}
	for _, slug := range []string{"contoso", "tailspin"} {
		g := orgs[slug]
		for _, who := range []struct {
			name  string
			scope requestScope
		}{
			{"an Organization admin", requestScope{org: g.id, account: creator, admin: true, teams: []uuid.UUID{}, owned: []uuid.UUID{}}},
			// The Team owner of every Team, who sees them all.
			{"a Team owner", requestScope{org: g.id, account: g.owner, teams: g.teams, owned: g.teams}},
			// A member of one Team, who owns none.
			{"a Team member", requestScope{org: g.id, account: uuid.New(), teams: g.teams[:1], owned: []uuid.UUID{}}},
		} {
			for _, tc := range []struct {
				what  string
				tab   RequestTab
				kind  RequestKind
				team  bool
				typed string
				after *requestCursor
				close bool
			}{
				{what: "To decide", tab: TabDecide},
				{what: "To decide, a later page", tab: TabDecide, after: later},
				{what: "Yours", tab: TabYours},
				{what: "Teams", tab: TabTeams},
				{what: "Decided", tab: TabDecided},
				{what: "Decided, a later page", tab: TabDecided, after: later},
				{what: "To decide, claim requests", tab: TabDecide, kind: KindClaim},
				{what: "Decided, Membership requests of one Team", tab: TabDecided, kind: KindMembership, team: true},
				{what: "To decide, Transfer requests of one Team", tab: TabDecide, kind: KindTransfer, team: true},
				{what: "To decide, a search for and", tab: TabDecide, typed: "and"},
				{what: "Decided, a search for an", tab: TabDecided, typed: "an"},
				{what: "Teams, a search of two words", tab: TabTeams, typed: "ana anders"},
				{what: "Decided, a later page of a search", tab: TabDecided, typed: "and", after: later},
				{what: "To decide, close matches for andersn", tab: TabDecide, typed: "andersn", close: true},
				{what: "Decided, close matches for andersn", tab: TabDecided, typed: "andersn", close: true},
			} {
				q, err := search.Parse(tc.typed)
				if err != nil {
					t.Fatal(err)
				}
				var team *uuid.UUID
				if tc.team {
					team = &g.teams[0]
				}
				err = pgx.BeginFunc(ctx, d.App, func(tx pgx.Tx) error {
					lq := buildRequestList(who.scope, tc.tab, tc.kind, team, q)
					sql := ""
					if tc.close {
						sql, err = lq.closeQuery(ctx, tx, q)
						if err != nil {
							return err
						}
					} else {
						sql = lq.pageQuery(tc.after, DefaultRequestLimit+1)
					}
					queries := map[string]string{"the page": sql}
					if !tc.close {
						queries["the count"] = lq.countSQL()
					}
					for which, sql := range queries {
						ran, raw := analyze(tx, sql, lq.args)
						// The Organization's own requests of the tab's status.
						for _, table := range []string{"claim_requests", "membership_requests", "transfer_requests"} {
							if n := ran.read(table); n > g.each {
								t.Errorf("%s, %s, %s, %s, reads %d of %s, more than the Organization's %d of its status:\n%s",
									slug, who.name, tc.what, which, n, table, g.each, raw)
							}
						}
					}
					return nil
				})
				if err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}
