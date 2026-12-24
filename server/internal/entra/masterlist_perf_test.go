package entra_test

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/perftest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// The size of the seeded Organization: ADR-0001's "thousands of app
// registrations, tens of thousands of client secrets".
const (
	perfAppRegistrations = 5000
	perfClientSecrets    = 20000
	// perfBudget is how long one master list request may take: its count
	// and page queries, reading the page's client secrets and
	// certificates, and counting its Rotation bindings.
	perfBudget = 200 * time.Millisecond
)

// seedPerfOrganization adds an Organization with two Entra tenants, one
// Tenant-wide and one Owned-only, apps app registrations
// split between them, and about four times as many client secrets: 0 to 8
// per app registration, expiring from 60 days ago to 700 days on.
func seedPerfOrganization(t *testing.T, pool *pgxpool.Pool, slug string, apps int) tenancy.Membership {
	t.Helper()
	ctx := t.Context()
	var accountID, orgID uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name)
		VALUES (gen_random_uuid(), gen_random_uuid(), 'Perf') RETURNING id`).Scan(&accountID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO organizations (slug, name, created_by) VALUES ($1, $1, $2) RETURNING id`,
		slug, accountID).Scan(&orgID); err != nil {
		t.Fatal(err)
	}
	sp := uuid.New()
	tenantWide, ownedOnly := uuid.New(), uuid.New()
	for _, q := range []string{
		`INSERT INTO organization_members (organization_id, account_id, role) VALUES (@org, @account, 'admin')`,
		`INSERT INTO entra_tenants (tenant_id, organization_id, display_name, client_id, client_secret_key_version,
			client_secret_ciphertext, write_mode, service_principal_id)
		VALUES (@tenant_wide, @org, 'Tenant-wide', gen_random_uuid(), 1, '\x00', 'tenant_wide', gen_random_uuid()),
			(@owned_only, @org, 'Owned-only', gen_random_uuid(), 1, '\x00', 'owned_only', @sp)`,
		// Every tenth is a payroll app; every third in the Owned-only
		// tenant is owned by Lookout.
		`INSERT INTO app_registrations (organization_id, entra_tenant_id, object_id, app_id, display_name, owner_object_ids)
		SELECT @org, CASE WHEN i % 2 = 0 THEN @tenant_wide ELSE @owned_only END::uuid, gen_random_uuid(), gen_random_uuid(),
			md5(i::text) || CASE WHEN i % 10 = 0 THEN ' Payroll' ELSE '' END,
			CASE WHEN i % 3 = 0 THEN ARRAY[@sp::uuid] ELSE '{}' END
		FROM generate_series(1, @apps::integer) AS i`,
		`INSERT INTO client_secrets (app_registration_id, key_id, display_name, hint, start_at, end_at)
		SELECT a.id, gen_random_uuid(), 'secret ' || s, 'abc', now() - interval '1 year',
			now() + (random() * 760 - 60) * interval '1 day'
		FROM (SELECT id, row_number() OVER (ORDER BY id) AS n FROM app_registrations WHERE organization_id = @org) AS a
		CROSS JOIN LATERAL generate_series(1, (a.n % 9)::integer) AS s`,
		`INSERT INTO certificates (app_registration_id, key_id, display_name, end_at)
		SELECT id, gen_random_uuid(), 'CN=perf', now() + interval '1 year'
		FROM app_registrations WHERE organization_id = @org AND display_name LIKE '%Payroll'`,
		// Each Entra connection's own app registration, which no Team claims,
		// self-rotated in one Entra tenant and not in the other.
		`UPDATE app_registrations a SET app_id = t.client_id
		FROM entra_tenants t
		WHERE a.entra_tenant_id = t.tenant_id AND t.organization_id = @org
			AND a.id = (SELECT x.id FROM (
				SELECT id, entra_tenant_id, row_number() OVER (ORDER BY id) AS n FROM app_registrations WHERE organization_id = @org
			) x WHERE x.entra_tenant_id = t.tenant_id AND x.n % 7 <> 0 ORDER BY x.n LIMIT 1)`,
		`INSERT INTO connection_self_rotations (organization_id, connection, entra_tenant_id, enabled)
		SELECT @org, 'entra', tenant_id, write_mode = 'tenant_wide' FROM entra_tenants WHERE organization_id = @org`,
		// One Team, with the Perf Account as its Team owner, claims every
		// seventh app registration.
		`WITH team AS (
			INSERT INTO teams (organization_id, name, created_by) VALUES (@org, 'Perf Team', @account) RETURNING id
		)
		INSERT INTO team_members (team_id, organization_id, account_id, role) SELECT id, @org, @account, 'owner' FROM team`,
		`INSERT INTO claims (app_registration_id, organization_id, team_id, method)
		SELECT a.id, @org, (SELECT id FROM teams WHERE organization_id = @org), 'organization_admin'
		FROM (SELECT id, row_number() OVER (ORDER BY id) AS n FROM app_registrations WHERE organization_id = @org) AS a
		WHERE a.n % 7 = 0`,
		// Each claimed app registration has a Rotation binding, whose
		// soonest-to-expire client secret is superseded and the next one
		// current, so the expiry columns and filters leave superseded ones
		// out at scale.
		`INSERT INTO rotation_bindings (organization_id, app_registration_id, vault_uri, key_vault_secret_name,
			lifetime_days, heads_up_offset_days, rotation_threshold_days, deletion_warning_offset_days, grace_period_days)
		SELECT @org, c.app_registration_id, 'https://perf.vault.azure.net/', 'perf-' || row_number() OVER (ORDER BY c.app_registration_id),
			180, 40, 30, 15, 0
		FROM claims c WHERE c.organization_id = @org`,
		`INSERT INTO binding_client_secrets (binding_id, app_registration_id, key_id, role, end_at, superseded_at)
		SELECT b.id, s.app_registration_id, s.key_id, CASE WHEN s.n = 1 THEN 'superseded' ELSE 'current' END, s.end_at,
			CASE WHEN s.n = 1 THEN now() END
		FROM rotation_bindings b
		CROSS JOIN LATERAL (
			SELECT x.app_registration_id, x.key_id, x.end_at, row_number() OVER (ORDER BY x.end_at, x.key_id) AS n
			FROM client_secrets x WHERE x.app_registration_id = b.app_registration_id
			ORDER BY x.end_at, x.key_id LIMIT 2
		) s
		WHERE b.organization_id = @org`,
		// The Team's app registrations are managed, and most of their client
		// secrets too, so random expiries may leave it none that has expired
		// unmanaged: ten of their unmanaged client secrets expired yesterday,
		// so its summary always counts some.
		`UPDATE client_secrets SET end_at = now() - interval '1 day'
		WHERE (app_registration_id, key_id) IN (
			SELECT s.app_registration_id, s.key_id
			FROM claims c JOIN client_secrets s ON s.app_registration_id = c.app_registration_id
			WHERE c.organization_id = @org AND NOT s.superseded AND NOT EXISTS (
				SELECT 1 FROM binding_client_secrets m WHERE m.app_registration_id = s.app_registration_id AND m.key_id = s.key_id)
			ORDER BY s.app_registration_id, s.key_id
			LIMIT 10)`,
		// Every third claimed app registration is exempt as a whole, and
		// every second's unmanaged client secrets each by itself, half of
		// them with expiry warnings off, so the management filters, the
		// next expiry and the summary read exemptions at scale.
		`INSERT INTO exemptions (organization_id, app_registration_id, key_id, team_id, reason)
		SELECT @org, a.id, NULL, c.team_id, 'Rotated by hand'
		FROM (SELECT id, row_number() OVER (ORDER BY id) AS n FROM app_registrations WHERE organization_id = @org) AS a
		JOIN claims c ON c.app_registration_id = a.id
		WHERE a.n % 21 = 0`,
		`INSERT INTO exemptions (organization_id, app_registration_id, key_id, team_id, reason, expiry_warnings)
		SELECT @org, a.id, s.key_id, c.team_id, 'Pasted into a vendor portal', a.n % 28 <> 0
		FROM (SELECT id, row_number() OVER (ORDER BY id) AS n FROM app_registrations WHERE organization_id = @org) AS a
		JOIN claims c ON c.app_registration_id = a.id
		JOIN client_secrets s ON s.app_registration_id = a.id
		WHERE a.n % 14 = 0 AND NOT EXISTS (
			SELECT 1 FROM binding_client_secrets m WHERE m.app_registration_id = s.app_registration_id AND m.key_id = s.key_id)`,
		// Every fifth binding is paused and every sixth Broken, and every
		// eleventh unclaimed app registration has an orphaned client
		// secret, so the filters for what needs attention time lists that
		// hold some.
		`UPDATE rotation_bindings SET
			paused_at = CASE WHEN split_part(key_vault_secret_name, '-', 2)::integer % 5 = 0 THEN now() END,
			broken_at = CASE WHEN split_part(key_vault_secret_name, '-', 2)::integer % 6 = 0 THEN now() END
		WHERE organization_id = @org`,
		`INSERT INTO orphaned_client_secrets (app_registration_id, organization_id, key_id)
		SELECT DISTINCT ON (s.app_registration_id) s.app_registration_id, @org, s.key_id
		FROM (SELECT id, row_number() OVER (ORDER BY id) AS n FROM app_registrations WHERE organization_id = @org) AS a
		JOIN client_secrets s ON s.app_registration_id = a.id
		WHERE a.n % 11 = 0 AND a.n % 7 <> 0
		ORDER BY s.app_registration_id, s.key_id`,
	} {
		if _, err := pool.Exec(ctx, q, pgx.NamedArgs{
			"org": orgID, "account": accountID, "tenant_wide": tenantWide, "owned_only": ownedOnly, "sp": sp,
			"apps": apps,
		}); err != nil {
			t.Fatalf("seed: %v\n%s", err, q)
		}
	}
	return tenancy.Membership{AccountID: accountID, OrgID: orgID, Slug: slug, Role: tenancy.RoleAdmin}
}

// TestMasterListPerformance seeds an Organization of ADR-0001's size, and
// another three times as large beside it, and checks that every filter and
// sort of the master list answers within perfBudget, and that the page
// queries use their indexes rather than scanning tables.
func TestMasterListPerformance(t *testing.T) {
	d := dbtest.Migrated(t)
	pool := d.App
	ctx := t.Context()
	m := seedPerfOrganization(t, pool, "perf", perfAppRegistrations)
	// Other Organizations hold three times as much, so reading only this
	// one's rows takes an index.
	seedPerfOrganization(t, pool, "neighbour", 3*perfAppRegistrations)
	// Fresh statistics and a visibility map, as autovacuum keeps them. Only
	// the owner role may vacuum the tables.
	if _, err := d.Owner.Exec(ctx, `VACUUM ANALYZE`); err != nil {
		t.Fatal(err)
	}
	var apps, secrets int
	if err := pool.QueryRow(ctx, `SELECT count(DISTINCT a.id), count(s.id) FROM app_registrations a
		LEFT JOIN client_secrets s ON s.app_registration_id = a.id WHERE a.organization_id = $1`, m.OrgID).Scan(&apps, &secrets); err != nil {
		t.Fatal(err)
	}
	if apps != perfAppRegistrations || secrets < perfClientSecrets*99/100 {
		t.Fatalf("seeded %d app registrations and %d client secrets, want %d and about %d", apps, secrets, perfAppRegistrations, perfClientSecrets)
	}
	t.Logf("seeded %d app registrations with %d client secrets, and three times as many in another Organization", apps, secrets)

	svc := entra.New(pool, nil, nil, slog.New(slog.DiscardHandler))
	bindingsSvc := bindings.New(pool, nil, nil, nil, nil, nil)
	// list is one master list request: its page and the Rotation bindings of
	// each app registration on it, in one snapshot, as the API reads them.
	list := func(o entra.ListOptions) (entra.AppRegistrationPage, map[uuid.UUID]bindings.Counts) {
		t.Helper()
		var page entra.AppRegistrationPage
		counts, err := bindingsSvc.CountsWith(ctx, m, func(db dbq.DBTX) ([]uuid.UUID, error) {
			var err error
			if page, err = svc.AppRegistrationsIn(ctx, db, m, o); err != nil {
				return nil, err
			}
			ids := make([]uuid.UUID, len(page.Items))
			for i, a := range page.Items {
				ids[i] = a.ID
			}
			return ids, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return page, counts
	}
	yes, no := true, false
	days, five, zero := 30, 5, 0
	var team uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM teams WHERE organization_id = $1`, m.OrgID).Scan(&team); err != nil {
		t.Fatal(err)
	}
	// The filters for what needs attention, which the seed gives some of
	// each, so they time a list that isn't empty.
	populated := map[string]bool{
		"has expired unmanaged client secrets": true, "unmanaged expiring within 30 days": true,
		"has orphaned client secrets needing attention": true, "bindings needing attention": true,
		"superseded client secrets still working": true, "rotating within 30 days": true,
		"Managed": true, "Partially managed": true, "has exempt client secrets": true,
		"has client secrets without expiry warnings": true,
		"search": true, "search, by name": true, "search of two words": true, "search of one letter": true,
		"search by application ID": true,
	}
	// The index each filter that starts from a small table must read it by,
	// and a search of 3 letters or more, the trigram index on search_text.
	startsFrom := map[string]string{
		"has client secrets without expiry warnings": "exemptions_without_warnings_idx",
		"no client secrets without expiry warnings":  "exemptions_without_warnings_idx",
		"search":                   "app_registrations_search_trgm_idx",
		"search, by name":          "app_registrations_search_trgm_idx",
		"search of two words":      "app_registrations_search_trgm_idx",
		"search by application ID": "app_registrations_search_trgm_idx",
	}
	for _, tc := range []struct {
		name string
		o    entra.ListOptions
		// byName means the page query must walk app_registrations_list_idx
		// in order and stop after a page, rather than read and sort all of
		// the Organization's app registrations. Sorts by client secrets
		// must read them all anyway, and Postgres rightly reads a table this
		// small whole for those.
		byName bool
	}{
		{"by name", entra.ListOptions{}, true},
		{"by name, descending", entra.ListOptions{Descending: true}, true},
		{"by next expiry", entra.ListOptions{Sort: entra.SortNextExpiry}, false},
		{"by next expiry, descending", entra.ListOptions{Sort: entra.SortNextExpiry, Descending: true}, false},
		{"by client secret count", entra.ListOptions{Sort: entra.SortClientSecretCount, Descending: true}, false},
		// A search is best match first, so it sorts its matches rather than
		// walk the names in order; with a sort chosen, the planner may do
		// either. A search of one letter matches nearly every one, the most
		// a ranked list sorts.
		{"search", entra.ListOptions{Filter: entra.Filter{Name: "payroll"}}, false},
		{"search, by name", entra.ListOptions{Sort: entra.SortName, Filter: entra.Filter{Name: "payroll"}}, false},
		{"search of two words", entra.ListOptions{Filter: entra.Filter{Name: "payroll 1f"}}, false},
		{"search of one letter", entra.ListOptions{Filter: entra.Filter{Name: "a"}}, false},
		{"search by application ID", entra.ListOptions{Filter: entra.Filter{Name: perfAppID(t, pool, m)[:13]}}, false},
		{"Entra tenant", entra.ListOptions{Filter: entra.Filter{EntraTenantID: new(firstTenant(t, pool, m))}}, false},
		{"Team", entra.ListOptions{Filter: entra.Filter{TeamID: &team}}, false},
		{"unclaimed", entra.ListOptions{Filter: entra.Filter{Claimed: &no}}, true},
		{"claimed", entra.ListOptions{Filter: entra.Filter{Claimed: &yes}}, false},
		{"managed", entra.ListOptions{Filter: entra.Filter{Managed: &yes}}, false},
		{"unmanaged", entra.ListOptions{Filter: entra.Filter{Managed: &no}}, true},
		{"has unmanaged client secrets", entra.ListOptions{Filter: entra.Filter{HasUnmanagedClientSecrets: &yes}}, false},
		{"no unmanaged client secrets", entra.ListOptions{Filter: entra.Filter{HasUnmanagedClientSecrets: &no}}, false},
		{"Managed", entra.ListOptions{Filter: entra.Filter{Management: []entra.Management{entra.ManagementManaged}}}, false},
		{"Partially managed", entra.ListOptions{Filter: entra.Filter{Management: []entra.Management{entra.ManagementPartiallyManaged}}}, false},
		{"Unmanaged", entra.ListOptions{Filter: entra.Filter{Management: []entra.Management{entra.ManagementUnmanaged}}}, true},
		{"Exempt", entra.ListOptions{Filter: entra.Filter{Management: []entra.Management{entra.ManagementExempt}}}, false},
		{"Managed or Exempt", entra.ListOptions{Filter: entra.Filter{Management: []entra.Management{
			entra.ManagementManaged, entra.ManagementExempt,
		}}}, false},
		{"all but Managed", entra.ListOptions{Filter: entra.Filter{Management: []entra.Management{
			entra.ManagementPartiallyManaged, entra.ManagementExempt, entra.ManagementUnmanaged,
		}}}, false},
		{"has exempt client secrets", entra.ListOptions{Filter: entra.Filter{HasExemptClientSecrets: &yes}}, false},
		{"has client secrets without expiry warnings", entra.ListOptions{Filter: entra.Filter{HasClientSecretsWithoutExpiryWarnings: &yes}}, false},
		{"no client secrets without expiry warnings", entra.ListOptions{Filter: entra.Filter{HasClientSecretsWithoutExpiryWarnings: &no}}, true},
		{"Managed or Partially managed", entra.ListOptions{Filter: entra.Filter{Management: []entra.Management{
			entra.ManagementManaged, entra.ManagementPartiallyManaged,
		}}}, false},
		{"Partially managed or Unmanaged", entra.ListOptions{Filter: entra.Filter{Management: []entra.Management{
			entra.ManagementPartiallyManaged, entra.ManagementUnmanaged,
		}}}, false},
		{"Managed or Unmanaged", entra.ListOptions{Filter: entra.Filter{Management: []entra.Management{
			entra.ManagementManaged, entra.ManagementUnmanaged,
		}}}, false},
		{"at least 5 client secrets", entra.ListOptions{Filter: entra.Filter{MinClientSecrets: &five}}, false},
		{"no client secrets", entra.ListOptions{Filter: entra.Filter{MaxClientSecrets: &zero}}, false},
		{"expiring within 30 days", entra.ListOptions{Filter: entra.Filter{ExpiringWithinDays: &days}}, false},
		{"has expired client secrets", entra.ListOptions{Filter: entra.Filter{HasExpiredClientSecrets: &yes}}, false},
		{"has no expired client secrets", entra.ListOptions{Filter: entra.Filter{HasExpiredClientSecrets: &no}}, false},
		{"has expired unmanaged client secrets", entra.ListOptions{Filter: entra.Filter{HasExpiredUnmanagedClientSecrets: &yes}}, false},
		{"has no expired unmanaged client secrets", entra.ListOptions{Filter: entra.Filter{HasExpiredUnmanagedClientSecrets: &no}}, false},
		{"unmanaged expiring within 30 days", entra.ListOptions{Filter: entra.Filter{UnmanagedExpiringWithinDays: &days}}, false},
		{"has orphaned client secrets needing attention", entra.ListOptions{Filter: entra.Filter{HasOrphanedAttentionClientSecrets: &yes}}, false},
		{"bindings needing attention", entra.ListOptions{Filter: entra.Filter{BindingState: entra.BindingStateAttention}}, false},
		{"superseded client secrets still working", entra.ListOptions{Filter: entra.Filter{HasSupersededClientSecrets: &yes}}, false},
		{"no superseded client secrets still working", entra.ListOptions{Filter: entra.Filter{HasSupersededClientSecrets: &no}}, false},
		{"rotating within 30 days", entra.ListOptions{Filter: entra.Filter{RotatingWithinDays: &days}}, false},
		{"no write access", entra.ListOptions{Filter: entra.Filter{WriteAccess: &no}}, true},
		{"combined, by next expiry", entra.ListOptions{Sort: entra.SortNextExpiry, Filter: entra.Filter{
			ExpiringWithinDays: &days, WriteAccess: &yes, HasUnmanagedClientSecrets: &yes, Name: "a",
		}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.o.Size = entra.DefaultPageSize
			var page entra.AppRegistrationPage
			elapsed := bestOf(3, func() {
				page, _ = list(tc.o)
			})
			t.Logf("%d of %d in %s", len(page.Items), page.Total, elapsed)
			if populated[tc.name] && page.Total == 0 {
				t.Error("it lists nothing, so this times nothing")
			}
			perftest.CheckBudget(t, "the first page", elapsed, perfBudget)
			// The next page is as quick.
			if page.Next != "" {
				next := tc.o
				next.After = page.Next
				elapsed := bestOf(3, func() { list(next) })
				perftest.CheckBudget(t, "the second page", elapsed, perfBudget)
			}

			pageSQL, _, args := entra.ListSQL(m.OrgID, time.Now(), tc.o)
			plan := explain(ctx, t, pool, pageSQL, args)
			// Client secrets are only ever read per app registration,
			// through their index, never all of them.
			if strings.Contains(plan, "Seq Scan on client_secrets") ||
				strings.Contains(plan, " on client_secrets") && !strings.Contains(plan, "client_secrets_app_registration_end_at_idx") {
				t.Errorf("the page query doesn't read client secrets through client_secrets_app_registration_end_at_idx:\n%s", plan)
			}
			if tc.byName && (strings.Contains(plan, "Seq Scan on app_registrations") || !strings.Contains(plan, "app_registrations_list_idx")) {
				t.Errorf("the page query doesn't walk app_registrations_list_idx:\n%s", plan)
			}
			// A filter that starts from a small table reads it through its
			// own index, rather than every row of it.
			if index := startsFrom[tc.name]; index != "" && !strings.Contains(plan, index) {
				t.Errorf("the page query doesn't read %s:\n%s", index, plan)
			}
		})
	}

	// The largest page there is, of app registrations that each have a
	// Rotation binding, is as quick.
	t.Run("the largest page, all with Rotation bindings", func(t *testing.T) {
		var page entra.AppRegistrationPage
		var counts map[uuid.UUID]bindings.Counts
		elapsed := bestOf(3, func() {
			page, counts = list(entra.ListOptions{Filter: entra.Filter{Claimed: &yes}, Size: entra.MaxPageSize})
		})
		attention := 0
		for _, c := range counts {
			attention += c.NeedingAttention
		}
		t.Logf("%d of %d, %d with Rotation bindings and %d needing attention, in %s", len(page.Items), page.Total, len(counts), attention, elapsed)
		if len(page.Items) != entra.MaxPageSize || len(counts) != entra.MaxPageSize || attention == 0 {
			t.Error("it isn't a full page with Rotation bindings, some needing attention, so this times too little")
		}
		perftest.CheckBudget(t, "the page", elapsed, perfBudget)
	})

	// A search nothing matches lists the closest instead, as quickly.
	t.Run("close matches", func(t *testing.T) {
		var page entra.AppRegistrationPage
		elapsed := bestOf(3, func() {
			page, _ = list(entra.ListOptions{Filter: entra.Filter{Name: "payrolk"}, Size: entra.DefaultPageSize})
		})
		t.Logf("%d close matches in %s", len(page.Items), elapsed)
		if !page.CloseMatches || len(page.Items) != 20 || page.Total != 0 {
			t.Errorf("close matches %v, %d of %d; want 20 close matches, of none", page.CloseMatches, len(page.Items), page.Total)
		}
		perftest.CheckBudget(t, "close matches", elapsed, perfBudget)
	})

	// The Overview's summary, which counts every client secret, of the
	// Organization and of its Team, answers within the same budget, with a
	// plan that it stays within as the Organization grows.
	for _, tc := range []struct {
		name string
		team *uuid.UUID
	}{{"summary", nil}, {"summary of a Team", &team}} {
		t.Run(tc.name, func(t *testing.T) {
			var sum entra.Summary
			elapsed := bestOf(3, func() {
				var err error
				if sum, err = svc.Summary(ctx, m, tc.team, entra.DefaultSummaryExpiryDays); err != nil {
					t.Fatal(err)
				}
			})
			t.Logf("%+v in %s", sum, elapsed)
			if sum.ClientSecrets.Total == 0 || sum.ClientSecrets.ExpiredUnmanaged == 0 || sum.RotationBindings.Total == 0 {
				t.Errorf("the summary counts nothing, so this checks nothing: %+v", sum)
			}
			perftest.CheckBudget(t, "the summary", elapsed, perfBudget)
			checkSummaryPlan(ctx, t, pool, m, tc.team)
		})
	}
}

// perfAppID is an application (client) ID of one of the Organization's
// app registrations.
func perfAppID(t *testing.T, pool *pgxpool.Pool, m tenancy.Membership) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(t.Context(), `SELECT app_id::text FROM app_registrations WHERE organization_id = $1 ORDER BY id LIMIT 1`,
		m.OrgID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func firstTenant(t *testing.T, pool *pgxpool.Pool, m tenancy.Membership) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := pool.QueryRow(t.Context(), `SELECT tenant_id FROM entra_tenants WHERE organization_id = $1 ORDER BY display_name LIMIT 1`,
		m.OrgID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// bestOf runs fn n times and returns its quickest run, so a busy machine
// doesn't fail the budget.
func bestOf(n int, fn func()) time.Duration {
	best := time.Duration(1<<63 - 1)
	for range n {
		start := time.Now()
		fn()
		best = min(best, time.Since(start))
	}
	return best
}

// explain returns Postgres's plan for query, as text.
func explain(ctx context.Context, t *testing.T, pool *pgxpool.Pool, query string, args pgx.NamedArgs) string {
	t.Helper()
	rows, err := pool.Query(ctx, "EXPLAIN "+query, args)
	if err != nil {
		t.Fatalf("explain: %v\n%s", err, query)
	}
	lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	return strings.Join(lines, "\n")
}
