package notify_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
)

// With 2,000 deliveries in one Organization and 20 in another, among 20,000
// in a third,
// the delivery log's first page and a later one read a page of deliveries,
// by notification_deliveries_organization_id_idx, starting at the cursor,
// and its count reads no more than the Organization has (lists-at-scale.md
// slice 9). The index orders by time alone, so a page reads up to two more:
// the next, which ends the last time's deliveries, ordered by ID, and the
// cursor's own, which the condition then leaves out. Where one Organization
// is most of the table, the planner may rightly count it by a scan, so the
// third is the large one, and isn't asked.
//
// It counts the rows read with EXPLAIN ANALYZE, not the clock, so it can't
// flake.
func TestDeliveryLogPlansReadAPage(t *testing.T) {
	d := dbtest.Migrated(t)
	ctx := t.Context()
	var creator uuid.UUID
	if err := d.App.QueryRow(ctx, `INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name)
		VALUES (gen_random_uuid(), gen_random_uuid(), 'Avery') RETURNING id`).Scan(&creator); err != nil {
		t.Fatal(err)
	}
	orgs := map[string]uuid.UUID{}
	deliveries := map[string]int{"contoso": 2000, "fabrikam": 20000, "tiny": 20}
	for _, slug := range []string{"contoso", "fabrikam", "tiny"} {
		var org uuid.UUID
		if err := d.App.QueryRow(ctx, `INSERT INTO organizations (slug, name, created_by) VALUES ($1, $1, $2) RETURNING id`,
			slug, creator).Scan(&org); err != nil {
			t.Fatal(err)
		}
		orgs[slug] = org
		// A second apart, over the last few hours.
		if _, err := d.App.Exec(ctx, `
			WITH e AS (
				INSERT INTO notification_events (organization_id, kind, created_at)
				SELECT $1, 'mail_connection_test', now() - make_interval(secs => n) FROM generate_series(1, $2::integer) n
				RETURNING id, created_at
			)
			INSERT INTO notification_deliveries (event_id, organization_id, recipient, recipient_key, subject, created_at)
			SELECT e.id, $1, 'someone@contoso.example', 'someone@contoso.example', 'Test', e.created_at FROM e`,
			org, deliveries[slug]); err != nil {
			t.Fatal(err)
		}
	}
	// As autovacuum would; only the owner role may.
	if _, err := d.Owner.Exec(ctx, `VACUUM ANALYZE notification_deliveries, notification_events`); err != nil {
		t.Fatal(err)
	}

	const index = "notification_deliveries_organization_id_idx"
	const page = notify.DefaultDeliveryLimit + 1
	for _, slug := range []string{"contoso", "tiny"} {
		org := orgs[slug]
		err := pgx.BeginFunc(ctx, d.App, func(tx pgx.Tx) error {
			e := &dbtest.Explaining{Tx: tx}
			q := dbq.New(e)
			check := func(what string, most int) {
				t.Helper()
				p := e.Last()
				if p.Plan.Scans("notification_deliveries") {
					t.Errorf("%s, %s, reads every delivery:\n%s", slug, what, p.Text)
				}
				// Any index on the Organization's deliveries counts them.
				if what != "the count" && !p.Plan.Uses(index) {
					t.Errorf("%s, %s, doesn't use %s:\n%s", slug, what, index, p.Text)
				}
				if n := p.Plan.Read("notification_deliveries"); n > most {
					t.Errorf("%s, %s, reads %d deliveries, more than %d:\n%s", slug, what, n, most, p.Text)
				}
			}
			if _, err := q.CountDeliveries(ctx, org); err != nil {
				return err
			}
			check("the count", deliveries[slug])
			first, err := q.ListDeliveries(ctx, dbq.ListDeliveriesParams{OrganizationID: org, PageSize: page})
			if err != nil {
				return err
			}
			check("the first page", page+2)
			// Far down the list, a page still reads about a page.
			at := first[len(first)-1]
			if slug == "contoso" {
				if err := tx.QueryRow(ctx, `SELECT created_at, id FROM notification_deliveries WHERE organization_id = $1
					ORDER BY created_at DESC, id DESC OFFSET 1500 LIMIT 1`, org).Scan(&at.CreatedAt, &at.ID); err != nil {
					return err
				}
			}
			if _, err := q.ListDeliveriesAfter(ctx, dbq.ListDeliveriesAfterParams{
				OrganizationID: org, AfterAt: at.CreatedAt, AfterID: at.ID, PageSize: page,
			}); err != nil {
				return err
			}
			check("a later page", page+2)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
