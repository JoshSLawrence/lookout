package tenancy

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/search"
)

// At 10,000 members in an Organization, and as many in another, a member
// search of 3 letters or more, of two words, and a close-match search use
// the trigram index on accounts, and none reads every Account
// (lists-at-scale.md §2, §11). It checks the plan, not the clock, so it
// can't flake.
func TestMemberSearchPlansUseTheIndexes(t *testing.T) {
	d := dbtest.Migrated(t)
	ctx := t.Context()
	var creator uuid.UUID
	if err := d.App.QueryRow(ctx, `INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name)
		VALUES (gen_random_uuid(), gen_random_uuid(), 'Avery') RETURNING id`).Scan(&creator); err != nil {
		t.Fatal(err)
	}
	var orgs [2]uuid.UUID
	for i, slug := range []string{"contoso", "fabrikam"} {
		if err := d.App.QueryRow(ctx, `INSERT INTO organizations (slug, name, created_by) VALUES ($1, $1, $2) RETURNING id`,
			slug, creator).Scan(&orgs[i]); err != nil {
			t.Fatal(err)
		}
		// Names, emails and usernames of random hex digits, which never
		// spell "and" or "ers", and, in Contoso, 30 Anderssons.
		if _, err := d.App.Exec(ctx, `
			WITH made AS (
				INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name, email, username)
				SELECT gen_random_uuid(), gen_random_uuid(),
					CASE WHEN $2 AND n <= 30 THEN 'Ana Andersson ' || n ELSE md5($1::uuid::text || n) END,
					md5('e' || $1::uuid::text || n) || '@contoso.example',
					md5('u' || $1::uuid::text || n)
				FROM generate_series(1, 10000) n
				RETURNING id
			)
			INSERT INTO organization_members (organization_id, account_id, role)
			SELECT $1::uuid, id, 'member' FROM made`, orgs[i], i == 0); err != nil {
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
	const index = "accounts_search_trgm_idx"
	for _, tc := range []struct {
		what  string
		typed string
		close bool
	}{
		{what: "a search for and", typed: "and"},
		{what: "a search for two words", typed: "ana anders"},
		{what: "close matches for andersn", typed: "andersn", close: true},
	} {
		q, err := search.Parse(tc.typed)
		if err != nil {
			t.Fatal(err)
		}
		err = pgx.BeginFunc(ctx, d.App, func(tx pgx.Tx) error {
			sql, args := memberSearchQuery(orgs[0], q, MaxMemberSearchLimit)
			if tc.close {
				sql, args, err = closeMemberQuery(ctx, tx, orgs[0], q, []uuid.UUID{uuid.New()}, MaxMemberSearchLimit)
				if err != nil {
					return err
				}
			}
			if p := explain(tx, sql, args); !strings.Contains(p, index) || strings.Contains(p, "Seq Scan on accounts") {
				t.Errorf("%s doesn't use %s, or reads every Account:\n%s", tc.what, index, p)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
