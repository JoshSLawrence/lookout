package tenancy

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/search"
)

// With 2,000 Invitations in one Organization and 20 in another, among
// 20,000 in a third, the Invitations tab's pages, its counts, a search and
// close matches read only what they need (lists-at-scale.md slice 9):
//
//   - The first page, and a later one far down, by newest first, read about
//     a page of Invitations, by invitations_organization_created_idx,
//     starting at the cursor.
//   - The counts, a search, its count, a later page of it and close matches
//     read the Organization's own Invitations, and never another's: no more
//     than it has. There's no trigram index on Invitations, so a search
//     compares them one by one.
//
// Where one Organization is most of the table, the planner may rightly scan
// it all to search it, so the third is the large one, and isn't asked.
//
// It checks the plans, and counts the rows read with EXPLAIN ANALYZE, not
// the clock, so it can't flake.
func TestInvitationListPlansReadOnlyTheOrganization(t *testing.T) {
	d := dbtest.Migrated(t)
	ctx := t.Context()
	var creator uuid.UUID
	if err := d.App.QueryRow(ctx, `INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name)
		VALUES (gen_random_uuid(), gen_random_uuid(), 'Avery') RETURNING id`).Scan(&creator); err != nil {
		t.Fatal(err)
	}
	orgs := map[string]uuid.UUID{}
	invitations := map[string]int{"contoso": 2000, "fabrikam": 20000, "tiny": 20}
	for _, slug := range []string{"contoso", "fabrikam", "tiny"} {
		var org uuid.UUID
		if err := d.App.QueryRow(ctx, `INSERT INTO organizations (slug, name, created_by) VALUES ($1, $1, $2) RETURNING id`,
			slug, creator).Scan(&org); err != nil {
			t.Fatal(err)
		}
		orgs[slug] = org
		// Addresses of random hex digits, which never spell "and", and, in
		// Contoso, 30 Anderssons; a tenth still pending, a second apart.
		if _, err := d.App.Exec(ctx, `
			INSERT INTO invitations (organization_id, email, status, invited_by, created_at, expires_at, responded_at)
			SELECT $1,
				CASE WHEN $2 AND n <= 30 THEN 'ana.andersson' || n ELSE md5($1::uuid::text || n) END || '@contoso.example',
				CASE WHEN n % 10 = 0 THEN 'pending' ELSE 'accepted' END, $3,
				now() - make_interval(secs => n), now() + interval '14 days',
				CASE WHEN n % 10 = 0 THEN NULL ELSE now() END
			FROM generate_series(1, $4::int) n`, org, slug == "contoso", creator, invitations[slug]); err != nil {
			t.Fatal(err)
		}
	}
	// As autovacuum would; only the owner role may.
	if _, err := d.Owner.Exec(ctx, `VACUUM ANALYZE invitations`); err != nil {
		t.Fatal(err)
	}

	explain := func(tx pgx.Tx, sql string, args ...any) (planNode, string) {
		t.Helper()
		var raw []byte
		if err := tx.QueryRow(ctx, "EXPLAIN (ANALYZE, FORMAT JSON) "+sql, args...).Scan(&raw); err != nil {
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

	const index = "invitations_organization_created_idx"
	const page = DefaultInvitationLimit + 1
	for _, tc := range []struct {
		what  string
		org   string
		typed string
		// far is a cursor far down the list, at the 1,500th Invitation.
		far   bool
		close bool
	}{
		{what: "the first page", org: "contoso"},
		{what: "a later page", org: "contoso", far: true},
		{what: "the first page of 20", org: "tiny"},
		{what: "a search for and", org: "contoso", typed: "and"},
		{what: "a later page of a search", org: "contoso", typed: "and", far: true},
		{what: "a search for e a", org: "contoso", typed: "e a"},
		{what: "close matches for andersn", org: "contoso", typed: "andersn", close: true},
		{what: "a search of 20", org: "tiny", typed: "contoso"},
	} {
		q, err := search.Parse(tc.typed)
		if err != nil {
			t.Fatal(err)
		}
		org := orgs[tc.org]
		err = pgx.BeginFunc(ctx, d.App, func(tx pgx.Tx) error {
			lq := buildInvitationList(org, q)
			var after *invitationCursor
			if tc.far {
				c := invitationCursor{Tier: search.TierPrefix}
				if err := tx.QueryRow(ctx, `SELECT created_at, id FROM invitations WHERE organization_id = $1
					ORDER BY created_at DESC, id DESC OFFSET 1500 LIMIT 1`, org).Scan(&c.At, &c.ID); err != nil {
					return err
				}
				after = &c
			}
			queries := map[string]capturedQuery{}
			if tc.close {
				sql, err := lq.closeQuery(ctx, tx, q)
				if err != nil {
					return err
				}
				queries["close matches"] = capturedQuery{sql, []any{lq.args}}
			} else {
				queries["the page"] = capturedQuery{lq.pageQuery(after, page), []any{lq.args}}
				queries["the count"] = capturedQuery{lq.countSQL(), []any{lq.args}}
				pending := &capturedQuery{}
				if _, err := dbq.New(pending).CountPendingInvitations(ctx, org); err != nil {
					return err
				}
				queries["the pending count"] = *pending
			}
			for which, query := range queries {
				ran, text := explain(tx, query.sql, query.args...)
				most := invitations[tc.org]
				if q.Empty() && which == "the page" {
					// By the index, from the cursor: a page, not the list.
					most = page
					if !strings.Contains(text, index) {
						t.Errorf("%s, %s, doesn't use %s:\n%s", tc.what, which, index, text)
					}
				}
				// A scan of every Organization's would read 22,020.
				if n := ran.read("invitations"); n > most {
					t.Errorf("%s, %s, reads %d Invitations, more than %d:\n%s", tc.what, which, n, most, text)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// capturedQuery is a query and its arguments. As a dbq.DBTX, it keeps the
// query that a dbq method runs through QueryRow, without running it, so
// that a test can explain it.
type capturedQuery struct {
	sql  string
	args []any
}

func (c *capturedQuery) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	c.sql, c.args = sql, args
	return capturedRow{}
}

func (c *capturedQuery) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return nil, errors.New("capturedQuery keeps only QueryRow's query")
}

func (c *capturedQuery) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, errors.New("capturedQuery keeps only QueryRow's query")
}

// capturedRow is the row of a query that capturedQuery kept: it scans
// nothing.
type capturedRow struct{}

func (capturedRow) Scan(...any) error { return nil }
