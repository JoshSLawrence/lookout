package optout_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/optout"
)

// With 10,000 members in Contoso, most of them Organization admins, as in
// the Organization this was built for, 10,000 in Fabrikam and 20 in a
// third, a page of the Organization admins' choices about Organization
// admin email, the first or a later one, and the counts beside it read the
// Organization's own memberships and each one's Account by its key: never
// every Account, nor more Accounts than the Organization has members
// (admin-email.md §13; lists-at-scale.md §4). It sorts the Organization's
// admins for each page, as the member directory does with no search.
//
// It counts the rows read with EXPLAIN ANALYZE, not the clock, so it can't
// flake.
func TestAdminChoicesPlansReadOnlyTheOrganization(t *testing.T) {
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
		// Two in three are Organization admins, and one in ten of them has
		// turned Needs attention off.
		if _, err := d.App.Exec(ctx, `
			WITH made AS (
				INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name, email)
				SELECT gen_random_uuid(), gen_random_uuid(), md5($1::uuid::text || n), md5('e' || $1::uuid::text || n) || '@contoso.example'
				FROM generate_series(1, $2::int) n
				RETURNING id
			), joined AS (
				INSERT INTO organization_members (organization_id, account_id, role)
				SELECT $1::uuid, id, CASE WHEN row_number() OVER () % 3 = 0 THEN 'member' ELSE 'admin' END FROM made
				RETURNING account_id, role
			)
			INSERT INTO organization_admin_email_opt_outs (organization_id, account_id, email_group)
			SELECT $1::uuid, account_id, 'attention' FROM joined WHERE role = 'admin' AND get_byte(uuid_send(account_id), 15) % 10 = 0`,
			org, members[slug]); err != nil {
			t.Fatal(err)
		}
	}
	// As autovacuum would; only the owner role may.
	if _, err := d.Owner.Exec(ctx, `VACUUM ANALYZE accounts, organization_members, organization_admin_email_opt_outs`); err != nil {
		t.Fatal(err)
	}

	const page = optout.DefaultAdminChoiceLimit + 1
	for _, slug := range []string{"contoso", "tiny"} {
		org := orgs[slug]
		err := pgx.BeginFunc(ctx, d.App, func(tx pgx.Tx) error {
			e := &dbtest.Explaining{Tx: tx}
			q := dbq.New(e)
			check := func(what string) {
				t.Helper()
				p := e.Last()
				if p.Plan.Scans("accounts") {
					t.Errorf("%s, %s, reads every Account:\n%s", slug, what, p.Text)
				}
				if n := p.Plan.Read("accounts"); n > members[slug] {
					t.Errorf("%s, %s, reads %d Accounts, more than its %d members:\n%s", slug, what, n, members[slug], p.Text)
				}
				if n := p.Plan.Read("organization_members"); slug == "tiny" && n > members[slug] {
					t.Errorf("%s, %s, reads %d memberships, more than its %d:\n%s", slug, what, n, members[slug], p.Text)
				}
			}
			first, err := q.ListOrganizationAdminEmailChoices(ctx, dbq.ListOrganizationAdminEmailChoicesParams{OrganizationID: org, PageSize: page})
			if err != nil {
				return err
			}
			check("the first page")
			last := first[len(first)-1]
			if _, err := q.ListOrganizationAdminEmailChoicesAfter(ctx, dbq.ListOrganizationAdminEmailChoicesAfterParams{
				OrganizationID: org, AfterName: last.SortName, AfterID: last.ID, PageSize: page,
			}); err != nil {
				return err
			}
			check("a later page")
			if _, err := q.CountOrganizationAdminEmailReceiving(ctx, org); err != nil {
				return err
			}
			check("the counts")
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
