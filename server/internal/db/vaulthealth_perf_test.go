package db_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/perftest"
)

// TestVaultHealthQueriesPerformance times what health checks read, of far more
// vaults than any deployment has: 11,000 of them, 1,000 Key Vault connections
// and ten Entra connections, over ten Organizations.
func TestVaultHealthQueriesPerformance(t *testing.T) {
	d := dbtest.Migrated(t)
	ctx := t.Context()
	for _, stmt := range []string{
		`INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name) VALUES (gen_random_uuid(), gen_random_uuid(), 'Avery')`,
		`INSERT INTO organizations (slug, name, created_by) SELECT 'org-' || n, 'Org ' || n, a.id FROM accounts a, generate_series(1, 10) n`,
		`INSERT INTO entra_tenants (tenant_id, organization_id, display_name, client_id, client_secret_key_version, client_secret_ciphertext)
			SELECT gen_random_uuid(), o.id, o.name, gen_random_uuid(), 1, '\x00' FROM organizations o`,
		`INSERT INTO key_vault_connections (organization_id, display_name, tenant_id, client_id, client_secret_key_version, client_secret_ciphertext, last_checked_at, last_check_problem, failing_since)
			SELECT o.id, 'Writer ' || n, gen_random_uuid(), gen_random_uuid(), 1, '\x00', now() - n * interval '4 minutes',
				CASE WHEN n % 10 = 0 THEN 'invalid_secret' END, CASE WHEN n % 10 = 0 THEN now() - interval '1 day' END
			FROM organizations o, generate_series(1, 100) n`,
		// Each Organization's Entra connection reaches 100 vaults, and its Key
		// Vault token was last checked 7 hours ago, so it's due.
		`INSERT INTO registered_vaults (organization_id, name, vault_uri, entra_tenant_id)
			SELECT t.organization_id, 'Entra-' || n, 'https://kv-' || t.tenant_id || '-' || n || '.vault.azure.net/', t.tenant_id
			FROM entra_tenants t, generate_series(1, 100) n`,
		`UPDATE entra_tenants SET key_vault_checked_at = now() - interval '7 hours'`,
		`INSERT INTO registered_vaults (organization_id, name, vault_uri, key_vault_connection_id, last_tested_at, last_tested_client_id, last_test_problem, failing_since)
			SELECT k.organization_id, k.display_name || '-' || n, 'https://kv-' || k.id || '-' || n || '.vault.azure.net/', k.id,
				now() - n * interval '40 minutes', k.client_id,
				CASE WHEN n = 1 THEN 'forbidden' WHEN n = 2 THEN 'connection' END, CASE WHEN n <= 2 THEN now() - interval '1 day' END
			FROM key_vault_connections k, generate_series(1, 10) n`,
	} {
		if _, err := d.App.Exec(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	// As autovacuum would; only the owner role may vacuum the tables.
	if _, err := d.Owner.Exec(ctx, `VACUUM ANALYZE`); err != nil {
		t.Fatal(err)
	}
	var org uuid.UUID
	if err := d.App.QueryRow(ctx, `SELECT id FROM organizations ORDER BY slug LIMIT 1`).Scan(&org); err != nil {
		t.Fatal(err)
	}
	q, now := dbq.New(d.App), time.Now()
	for _, tc := range []struct {
		what   string
		budget time.Duration
		run    func() (int, error)
	}{
		{"the Registered vaults due a check", 50 * time.Millisecond, func() (int, error) {
			ids, err := q.ListRegisteredVaultsDueCheck(ctx, dbq.ListRegisteredVaultsDueCheckParams{Now: now, CheckEverySecs: 6 * 3600, RetrySecs: 600, RecheckFailingSecs: 3600, JustSavedSecs: 720, MaxRows: 200})
			return len(ids), err
		}},
		{"the Key Vault connections due a check", 20 * time.Millisecond, func() (int, error) {
			ids, err := q.ListKeyVaultConnectionsDueCheck(ctx, dbq.ListKeyVaultConnectionsDueCheckParams{Now: now, CheckEverySecs: 6 * 3600, RetrySecs: 600, RecheckFailingSecs: 3600, JustSavedSecs: 720, MaxRows: 200})
			return len(ids), err
		}},
		{"the Entra connections whose Key Vault token is due a check", 20 * time.Millisecond, func() (int, error) {
			ids, err := q.ListEntraConnectionsDueKeyVaultCheck(ctx, dbq.ListEntraConnectionsDueKeyVaultCheckParams{Now: now, CheckEverySecs: 6 * 3600, RetrySecs: 600, RecheckFailingSecs: 3600, JustSavedSecs: 720, MaxRows: 200})
			return len(ids), err
		}},
		{"what's wrong with an Organization's connections and vaults", 50 * time.Millisecond, func() (int, error) {
			rows, err := q.ListConnectionAttention(ctx, dbq.ListConnectionAttentionParams{OrganizationID: org, Now: now, Until: now})
			return len(rows), err
		}},
		{"how many there are", 20 * time.Millisecond, func() (int, error) {
			n, err := q.CountConnections(ctx, org)
			return int(n), err
		}},
	} {
		best := time.Hour
		for range 3 {
			start := time.Now()
			n, err := tc.run()
			if err != nil {
				t.Fatal(err)
			}
			if n == 0 {
				t.Errorf("%s: none", tc.what)
			}
			best = min(best, time.Since(start))
		}
		t.Logf("%s: %s", tc.what, best)
		perftest.CheckBudget(t, tc.what, best, tc.budget)
	}
}
