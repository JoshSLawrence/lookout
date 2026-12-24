package tenancy

import (
	"context"
	"maps"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/perftest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy"
)

const (
	// differingBudget is how long a page of the Rotation bindings that
	// differ from the current defaults, or a footer's counts, may take.
	differingBudget = 200 * time.Millisecond
	// rotationsBudget is how long the count of those that would rotate
	// straight away may take, for a bulk action of every one.
	rotationsBudget = 400 * time.Millisecond

	differingBindings = 10000
	differingTeams    = 300
)

// seedDiffering makes an Organization with n Rotation bindings, two to an
// app registration, claimed by differingTeams Teams, each with a current
// client secret. Two in five Teams Lock a Lifetime of their own, and every
// binding differs from the current defaults somewhere, as in an Organization
// that has just changed them, which is the most the list ever holds. Its first Team owner owns 3 of the Teams.
func seedDiffering(ctx context.Context, t *testing.T, d *dbtest.DB, slug string, n int) (admin, owner Membership, team uuid.UUID) {
	t.Helper()
	admin = Membership{Role: RoleAdmin, Slug: slug}
	owner = Membership{Role: RoleMember, Slug: slug}
	for _, m := range []*Membership{&admin, &owner} {
		if err := d.App.QueryRow(ctx, `INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name)
			VALUES (gen_random_uuid(), gen_random_uuid(), 'Someone') RETURNING id`).Scan(&m.AccountID); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.App.QueryRow(ctx, `INSERT INTO organizations (slug, name, created_by) VALUES ($1, $1, $2) RETURNING id`,
		slug, admin.AccountID).Scan(&admin.OrgID); err != nil {
		t.Fatal(err)
	}
	owner.OrgID = admin.OrgID
	args := pgx.NamedArgs{"org": admin.OrgID, "admin": admin.AccountID, "owner": owner.AccountID, "n": n, "teams": differingTeams, "tenant": uuid.New()}
	for _, q := range []string{
		`INSERT INTO organization_members (organization_id, account_id, role) VALUES (@org, @admin, 'admin'), (@org, @owner, 'member')`,
		`INSERT INTO organization_defaults (organization_id, lifetime_days, lifetime_locked, max_lifetime_days, rotation_threshold_days,
			rotation_threshold_locked, heads_up_offset_days, heads_up_offset_locked, deletion_warning_offset_days, deletion_warning_offset_locked,
			grace_period_days, grace_period_locked, unmanaged_expiry_warning_offset_days)
		VALUES (@org, 90, false, 365, 45, false, 60, false, 15, false, 0, false, '{30}')`,
		`WITH made AS (
			INSERT INTO teams (organization_id, name, created_by) SELECT @org, 'Team ' || i, @admin FROM generate_series(1, @teams::integer) i
			RETURNING id, organization_id, name
		)
		INSERT INTO team_members (team_id, organization_id, account_id, role)
		SELECT id, organization_id, CASE WHEN name IN ('Team 1', 'Team 2', 'Team 3') THEN @owner::uuid ELSE @admin END, 'owner' FROM made`,
		`INSERT INTO team_rotation_defaults (team_id, organization_id, lifetime_days, lifetime_locked)
		SELECT id, organization_id, 180, true FROM teams WHERE organization_id = @org AND split_part(name, ' ', 2)::integer % 5 < 2`,
		`INSERT INTO entra_tenants (tenant_id, organization_id, display_name, client_id, client_secret_key_version, client_secret_ciphertext)
		VALUES (@tenant, @org, 'Tenant', gen_random_uuid(), 1, '\x00')`,
		`INSERT INTO registered_vaults (organization_id, name, vault_uri, entra_tenant_id, created_by)
		SELECT @org, 'vault-' || i, 'https://` + slug + `-kv-' || i || '.vault.azure.net/', @tenant, @admin FROM generate_series(1, 100) i`,
		`INSERT INTO app_registrations (organization_id, entra_tenant_id, object_id, app_id, display_name)
		SELECT @org, @tenant, gen_random_uuid(), gen_random_uuid(), 'app-' || i || '-' || md5(@org::uuid::text || i)
		FROM generate_series(1, @n::integer / 2) i`,
		`INSERT INTO claims (app_registration_id, organization_id, team_id, method, claimed_by)
		SELECT a.id, @org, t.id, 'organization_admin', @admin
		FROM app_registrations a JOIN teams t ON t.organization_id = @org
			AND t.name = 'Team ' || (1 + split_part(a.display_name, '-', 2)::integer % @teams::integer)
		WHERE a.organization_id = @org`,
		`INSERT INTO rotation_bindings (organization_id, app_registration_id, vault_uri, registered_vault_id, key_vault_secret_name, extra_recipients,
			created_by, lifetime_days, heads_up_offset_days, rotation_threshold_days, deletion_warning_offset_days, grace_period_days)
		SELECT @org, a.id, coalesce(v.vault_uri, 'https://elsewhere-' || a.i % 40 || '.vault.azure.net/'), v.id,
			CASE WHEN a.i % 100 = 0 THEN 'payments-' ELSE 'secret-' END || a.i || '-' || k, '{}', @admin,
			CASE WHEN a.i % 20 = 0 THEN 730 ELSE 180 END, 40, 30, 15, 0
		FROM (SELECT id, split_part(display_name, '-', 2)::integer AS i FROM app_registrations WHERE organization_id = @org) a
		CROSS JOIN generate_series(1, 2) k
		LEFT JOIN registered_vaults v ON v.organization_id = @org AND v.name = 'vault-' || (a.i % 125)`,
		`INSERT INTO binding_client_secrets (binding_id, app_registration_id, key_id, role, end_at)
		SELECT id, app_registration_id, gen_random_uuid(), 'current', now() + make_interval(days => 5 + (random() * 170)::integer)
		FROM rotation_bindings WHERE organization_id = @org`,
	} {
		if _, err := d.App.Exec(ctx, q, args); err != nil {
			t.Fatalf("seed: %v\n%s", err, q)
		}
	}
	if err := d.App.QueryRow(ctx, `SELECT id FROM teams WHERE organization_id = $1 AND name = 'Team 1'`, admin.OrgID).Scan(&team); err != nil {
		t.Fatal(err)
	}
	return admin, owner, team
}

// TestDifferingBindingsPerformance covers the Rotation bindings that differ
// from the current defaults at 10,000 bindings and 300 Teams, beside another
// Organization three times as large: every page, the footers' counts and
// the rotations a bulk action of them all would start answer within their
// budgets; none reads the bindings more than once, and a Team's list, or a
// Team owner's, reads only those Teams'.
func TestDifferingBindingsPerformance(t *testing.T) {
	d := dbtest.Migrated(t)
	ctx := t.Context()
	admin, owner, team := seedDiffering(ctx, t, d, "contoso", differingBindings)
	seedDiffering(ctx, t, d, "fabrikam", 3*differingBindings)
	// As autovacuum would; only the owner role may.
	if _, err := d.Owner.Exec(ctx, `VACUUM ANALYZE`); err != nil {
		t.Fatal(err)
	}
	s := New(d.App, nil, nil)
	best := func(fn func()) time.Duration {
		took := time.Duration(1<<63 - 1)
		for range 3 {
			start := time.Now()
			fn()
			took = min(took, time.Since(start))
		}
		return took
	}
	// reads fails the test if the last query e ran read more than most
	// bindings.
	reads := func(t *testing.T, what string, e *dbtest.Explaining, most int) {
		t.Helper()
		if p := e.Last(); p.Plan.Read("rotation_bindings") > most {
			t.Errorf("%s reads %d Rotation bindings, more than %d:\n%s", what, p.Plan.Read("rotation_bindings"), most, p.Text)
		}
	}
	// The Organization's are a quarter of the table, so the planner may
	// rightly scan it, once.
	const everyBinding = 4 * differingBindings
	ofTeam := differingBindings / differingTeams * 2

	for _, tc := range []struct {
		name  string
		m     Membership
		f     DifferingFilter
		most  int
		close bool
	}{
		{name: "any value", m: admin, most: everyBinding},
		{name: "the Lifetime", m: admin, f: DifferingFilter{Differs: Differs(rotationpolicy.FieldLifetime)}, most: everyBinding},
		{name: "the Grace period, which none does", m: admin, f: DifferingFilter{Differs: Differs(rotationpolicy.FieldGracePeriod)}, most: everyBinding},
		{name: "over the longest allowed", m: admin, f: DifferingFilter{Differs: DiffersOverLongest}, most: everyBinding},
		{name: "one Team's", m: admin, f: DifferingFilter{TeamID: &team}, most: ofTeam},
		{name: "a Team owner's", m: owner, most: 3 * ofTeam},
		{name: "a search", m: admin, f: DifferingFilter{Query: "payments"}, most: everyBinding},
		{name: "a search for a vault", m: admin, f: DifferingFilter{Query: "vault-12"}, most: everyBinding},
		{name: "a search every one matches", m: admin, f: DifferingFilter{Query: "vault"}, most: everyBinding},
		{name: "a search of two words nearly every one matches", m: admin, f: DifferingFilter{Query: "secret vault"}, most: everyBinding},
		{name: "close matches", m: admin, f: DifferingFilter{Query: "paymentss"}, most: everyBinding, close: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.f.Limit = DefaultDifferingLimit
			list := func(f DifferingFilter) (out DifferingList) {
				t.Helper()
				out, err := s.ListDifferingBindings(ctx, tc.m, f)
				if err != nil {
					t.Fatal(err)
				}
				return out
			}
			var page DifferingList
			took := best(func() { page = list(tc.f) })
			t.Logf("the first page: %d of %d in %s", len(page.Bindings), page.Total, took)
			if (len(page.Bindings) == 0) != (tc.f.Differs == Differs(rotationpolicy.FieldGracePeriod)) || page.CloseMatches != tc.close {
				t.Errorf("listed %d, close matches %t: this times the wrong thing", len(page.Bindings), page.CloseMatches)
			}
			perftest.CheckBudget(t, "the first page", took, differingBudget)
			next := tc.f
			if next.After = page.Next; next.After != "" {
				took := best(func() { list(next) })
				t.Logf("the second page in %s", took)
				perftest.CheckBudget(t, "the second page", took, differingBudget)
			}

			f, q, err := tc.f.parse()
			if err != nil {
				t.Fatal(err)
			}
			if err := pgx.BeginFunc(ctx, d.App, func(tx pgx.Tx) error {
				e, err := readBindingEditor(ctx, dbq.New(tx), tc.m, f.TeamID)
				if err != nil {
					return err
				}
				lq := buildDiffering(e, q, f)
				x := &dbtest.Explaining{Tx: tx}
				var total int
				if err := x.QueryRow(ctx, lq.countSQL(), lq.args).Scan(&total); err != nil {
					return err
				}
				reads(t, "the count", x, tc.most)
				rows, err := x.Query(ctx, lq.pageQuery(nil, f.Limit+1), lq.args)
				if err != nil {
					return err
				}
				rows.Close()
				reads(t, "the first page", x, tc.most)
				return rows.Err()
			}); err != nil {
				t.Fatal(err)
			}
		})
	}

	t.Run("the counts", func(t *testing.T) {
		for what, team := range map[string]*uuid.UUID{"the Organization's": nil, "a Team's": &team} {
			var n DifferingCount
			took := best(func() {
				var err error
				if n, err = s.CountDifferingBindings(ctx, admin, team); err != nil {
					t.Fatal(err)
				}
			})
			t.Logf("%s counts: %d of %d in %s", what, n.Differing, n.Total, took)
			if n.Differing == 0 || (team == nil) != (n.Total == differingBindings) {
				t.Errorf("%s counts: %+v", what, n)
			}
			perftest.CheckBudget(t, what+" counts", took, differingBudget)
		}
	})

	t.Run("a bulk action of them all", func(t *testing.T) {
		var id uuid.UUID
		if err := d.App.QueryRow(ctx, `INSERT INTO bulk_actions (id, organization_id, account_id, action, selection, expired_before)
			VALUES (gen_random_uuid(), $1, $2, 'rotation_bindings.update_to_defaults', '{}', now()) RETURNING id`,
			admin.OrgID, admin.AccountID).Scan(&id); err != nil {
			t.Fatal(err)
		}
		matching, args, err := DifferingMatchingSQL(ctx, s.q, admin, DifferingSelection{Filter: &DifferingFilter{}})
		if err != nil {
			t.Fatal(err)
		}
		args = maps.Clone(args)
		args["bulk_action"] = id
		start := time.Now()
		tag, err := d.App.Exec(ctx, `INSERT INTO bulk_action_items (bulk_action_id, position, object_id, name, state)
			SELECT @bulk_action, m.position, m.id, m.name, 'waiting' FROM (`+matching+`) m`, args)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("storing its %d rows took %s", tag.RowsAffected(), time.Since(start))
		var counts []RotationCount
		took := best(func() {
			if counts, err = CountRotationsIfUpdated(ctx, d.App, admin.OrgID, id); err != nil {
				t.Fatal(err)
			}
		})
		t.Logf("the rotations it'd start, for %d choices of values, in %s", len(counts), took)
		if len(counts) == 0 {
			t.Error("none would rotate, so this times nothing")
		}
		perftest.CheckBudget(t, "the rotations", took, rotationsBudget)
	})
}
