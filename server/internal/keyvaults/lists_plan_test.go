package keyvaults_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/keyvaults"
)

// With 4,000 Rotation bindings in one Organization and 40 in another, half
// of them at one vault URI and the rest two to a URI, among 20,000 in a
// third, a page of the bindings at a vault URI, a later page and their
// count read only the bindings at that URI, by
// rotation_bindings_vault_secret_key; and the unregistered vaults in use, a
// later page and their count read no more bindings than the Organization
// has (lists-at-scale.md slice 9). Where a vault URI or an Organization is
// much of the table, the planner may rightly scan it all, so the third is
// the large one, and isn't asked, and the unregistered vaults, which read
// every one of an Organization's, are asked of the small one only.
//
// It counts the rows read with EXPLAIN ANALYZE, not the clock, so it can't
// flake.
func TestListPlansReadOnlyTheirBindings(t *testing.T) {
	d := dbtest.Migrated(t)
	ctx := t.Context()
	var creator uuid.UUID
	if err := d.App.QueryRow(ctx, `INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name)
		VALUES (gen_random_uuid(), gen_random_uuid(), 'Avery') RETURNING id`).Scan(&creator); err != nil {
		t.Fatal(err)
	}
	const busy = "https://contoso-busy.vault.azure.net/"
	orgs := map[string]uuid.UUID{}
	bindings := map[string]int{"contoso": 4000, "fabrikam": 20000, "tiny": 40}
	for _, slug := range []string{"contoso", "fabrikam", "tiny"} {
		n := bindings[slug]
		err := pgx.BeginFunc(ctx, d.App, func(tx pgx.Tx) error {
			var org uuid.UUID
			if err := tx.QueryRow(ctx, `INSERT INTO organizations (slug, name, created_by) VALUES ($1, $1, $2) RETURNING id`,
				slug, creator).Scan(&org); err != nil {
				return err
			}
			orgs[slug] = org
			tenant := uuid.New()
			if _, err := tx.Exec(ctx, `INSERT INTO entra_tenants (tenant_id, organization_id, display_name, client_id, client_secret_key_version, client_secret_ciphertext)
				VALUES ($1, $2, 'Tenant', gen_random_uuid(), 1, '\x00')`, tenant, org); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO app_registrations (organization_id, entra_tenant_id, object_id, app_id, display_name)
				SELECT $1, $2, gen_random_uuid(), gen_random_uuid(), md5($1::uuid::text || 'app' || n) FROM generate_series(1, 20) n`,
				org, tenant); err != nil {
				return err
			}
			// Half at the busy vault URI, the rest two to a URI, each on one
			// of the 20 app registrations.
			_, err := tx.Exec(ctx, `
				INSERT INTO rotation_bindings (organization_id, app_registration_id, vault_uri, key_vault_secret_name, extra_recipients, created_by,
					lifetime_days, heads_up_offset_days, rotation_threshold_days, deletion_warning_offset_days, grace_period_days)
				SELECT $1, a.id,
					CASE WHEN n <= $2::integer / 2 THEN $3 ELSE 'https://kv-' || (n / 2) || '.vault.azure.net/' END,
					'secret-' || n, '{}', $4, 180, 40, 30, 15, 0
				FROM generate_series(1, $2::integer) n
				JOIN LATERAL (SELECT id FROM app_registrations WHERE organization_id = $1 ORDER BY id OFFSET n % 20 LIMIT 1) a ON true`,
				org, n, busy, creator)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// As autovacuum would; only the owner role may.
	if _, err := d.Owner.Exec(ctx, `VACUUM ANALYZE rotation_bindings, app_registrations`); err != nil {
		t.Fatal(err)
	}

	const index = "rotation_bindings_vault_secret_key"
	for _, slug := range []string{"contoso", "tiny"} {
		org := orgs[slug]
		atBusy := bindings[slug] / 2
		err := pgx.BeginFunc(ctx, d.App, func(tx pgx.Tx) error {
			e := &dbtest.Explaining{Tx: tx}
			q := dbq.New(e)
			check := func(what string, most int) {
				t.Helper()
				p := e.Last()
				if p.Plan.Scans("rotation_bindings") {
					t.Errorf("%s, %s, reads every Rotation binding:\n%s", slug, what, p.Text)
				}
				if !p.Plan.Uses(index) {
					t.Errorf("%s, %s, doesn't use %s:\n%s", slug, what, index, p.Text)
				}
				if n := p.Plan.Read("rotation_bindings"); n > most {
					t.Errorf("%s, %s, reads %d Rotation bindings, more than %d:\n%s", slug, what, n, most, p.Text)
				}
			}
			if _, err := q.CountBindingsAtVaultURI(ctx, dbq.CountBindingsAtVaultURIParams{OrganizationID: org, VaultUri: busy}); err != nil {
				return err
			}
			check("the count at a vault URI", atBusy)
			page, err := q.ListBindingsAtVaultURI(ctx, dbq.ListBindingsAtVaultURIParams{OrganizationID: org, VaultUri: busy, PageSize: keyvaults.DefaultLimit + 1})
			if err != nil {
				return err
			}
			check("the first page at a vault URI", atBusy)
			last := page[len(page)-1]
			if _, err := q.ListBindingsAtVaultURI(ctx, dbq.ListBindingsAtVaultURIParams{
				OrganizationID: org, VaultUri: busy, PageSize: keyvaults.DefaultLimit + 1,
				AfterID: &last.ID, AfterRegistered: &last.Registered, AfterHealthy: &last.Healthy,
				AfterName: &last.SortName, AfterSecret: &last.KeyVaultSecretName,
			}); err != nil {
				return err
			}
			check("a later page at a vault URI", atBusy)

			// The unregistered vaults group every one of the
			// Organization's unregistered bindings, and read no other's.
			// Where those are a sixth of the table, as in Contoso, the
			// planner rightly scans it, so that's checked in the small one.
			if slug != "tiny" {
				return nil
			}
			unregistered := func(what string) {
				t.Helper()
				p := e.Last()
				if n := p.Plan.Read("rotation_bindings"); n > bindings[slug] {
					t.Errorf("%s, %s, reads %d Rotation bindings, more than the Organization's %d:\n%s", slug, what, n, bindings[slug], p.Text)
				}
			}
			if _, err := q.CountUnregisteredVaults(ctx, org); err != nil {
				return err
			}
			unregistered("the count of unregistered vaults")
			vaults, err := q.ListUnregisteredVaults(ctx, dbq.ListUnregisteredVaultsParams{OrganizationID: org, PageSize: 3})
			if err != nil {
				return err
			}
			unregistered("the first page of unregistered vaults")
			v := vaults[len(vaults)-1]
			if _, err := q.ListUnregisteredVaults(ctx, dbq.ListUnregisteredVaultsParams{
				OrganizationID: org, PageSize: 3, AfterUri: &v.VaultUri, AfterBindings: &v.Bindings,
			}); err != nil {
				return err
			}
			unregistered("a later page of unregistered vaults")
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
