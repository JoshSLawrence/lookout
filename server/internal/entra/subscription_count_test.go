package entra_test

import (
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/perftest"
)

// countBudget is how long counting what one Subscription's rule matches may
// take. The Subscriptions page counts every rule on it, up to 50.
const countBudget = 20 * time.Millisecond

// TestSubscriptionCountPerformance counts what Subscription rules match in
// an Organization of ADR-0001's size, beside one three times as large,
// through the master list's count query: each within countBudget, and
// without reading client secrets unless the rule is on one.
func TestSubscriptionCountPerformance(t *testing.T) {
	d := dbtest.Migrated(t)
	pool := d.App
	ctx := t.Context()
	m := seedPerfOrganization(t, pool, "perf", perfAppRegistrations)
	seedPerfOrganization(t, pool, "neighbour", 3*perfAppRegistrations)
	// As autovacuum would; only the owner role may vacuum the tables.
	if _, err := d.Owner.Exec(ctx, `VACUUM ANALYZE`); err != nil {
		t.Fatal(err)
	}
	svc := entra.New(pool, nil, nil, slog.New(slog.DiscardHandler))
	var team, app, key uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM teams WHERE organization_id = $1`, m.OrgID).Scan(&team); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT a.id, s.key_id FROM app_registrations a JOIN client_secrets s ON s.app_registration_id = a.id
		WHERE a.organization_id = $1 LIMIT 1`, m.OrgID).Scan(&app, &key); err != nil {
		t.Fatal(err)
	}
	tenant := firstTenant(t, pool, m)
	yes, no := true, false
	payroll := perfAppRegistrations / 10
	for _, tc := range []struct {
		name string
		f    entra.Filter
		want int
	}{
		{"everything", entra.Filter{}, perfAppRegistrations},
		{"name pattern", entra.Filter{NamePattern: "* payroll"}, payroll},
		{"name pattern, no match", entra.Filter{NamePattern: "*%*"}, 0},
		{"Entra tenant", entra.Filter{EntraTenantIDs: []uuid.UUID{tenant}}, perfAppRegistrations / 2},
		{"Team", entra.Filter{TeamIDs: []uuid.UUID{team}}, perfAppRegistrations / 7},
		{"Team pattern", entra.Filter{TeamNamePattern: "perf *"}, perfAppRegistrations / 7},
		// And the self-rotated connection's.
		{"managed", entra.Filter{Managed: &yes}, perfAppRegistrations/7 + 1},
		{"unmanaged payroll", entra.Filter{Managed: &no, NamePattern: "*payroll"}, -1},
		{"app registrations", entra.Filter{AppRegistrationIDs: []uuid.UUID{app, uuid.New()}}, 1},
		{"client secret", entra.Filter{ClientSecret: &entra.ClientSecretRef{AppRegistrationID: app, KeyID: key}}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var n int
			elapsed := bestOf(3, func() {
				var err error
				if n, err = svc.CountAppRegistrations(ctx, m.OrgID, tc.f); err != nil {
					t.Fatal(err)
				}
			})
			t.Logf("%d in %s", n, elapsed)
			if tc.want >= 0 && n != tc.want {
				t.Errorf("counted %d, want %d", n, tc.want)
			}
			perftest.CheckBudget(t, "the count", elapsed, countBudget)
			_, count, args := entra.ListSQL(m.OrgID, time.Now(), entra.ListOptions{Filter: tc.f})
			plan := explain(ctx, t, pool, count, args)
			if tc.f.ClientSecret == nil && strings.Contains(plan, "client_secrets") {
				t.Errorf("the count reads client secrets:\n%s", plan)
			}
		})
	}

	// A rule never matches a connection's, so its managed ones are claimed,
	// and its unmanaged ones leave out both connections'.
	claimed := perfAppRegistrations / 7
	for managed, want := range map[*bool]int{&yes: claimed, &no: perfAppRegistrations - claimed - 2} {
		n, err := svc.CountAppRegistrations(ctx, m.OrgID, entra.Filter{Managed: managed, WithoutConnectionApps: true})
		if err != nil {
			t.Fatal(err)
		}
		if n != want {
			t.Errorf("a rule's managed %v: counted %d, want %d", *managed, n, want)
		}
	}
}

// TestSubscriptionPatterns checks that a rule's name pattern has * as its
// only wildcard and ignores case: LIKE's own % and _, and its escape
// character, match only themselves.
func TestSubscriptionPatterns(t *testing.T) {
	pool := dbtest.Pool(t)
	for _, tc := range []struct {
		pattern, name string
		want          bool
	}{
		{"payments-*", "Payments-Prod", true},
		{"payments-*", "payments-", true},
		{"payments-*", "my payments-prod", false},
		{"*-prod", "Billing-PROD", true},
		{"a*b*c", "aXXbYYc", true},
		{"a*b*c", "aXXcYYb", false},
		{"100%", "100%", true},
		{"100%", "1000", false},
		{"a_c", "a_c", true},
		{"a_c", "abc", false},
		{`a\c`, `a\c`, true},
		{`a\*`, `a\bc`, true},
		{`a\%`, `a\%`, true},
		{`a\%`, `a\x`, false},
		{"a.c", "abc", false},
		{"[ab]c", "ac", false},
		{"(a|b)", "a", false},
		{"^a$", "a", false},
		{"*", "", true},
		{"", "", true},
	} {
		var got bool
		if err := pool.QueryRow(t.Context(), `SELECT lower($2::text) LIKE subscription_like_pattern($1::text) ESCAPE '\'`,
			tc.pattern, tc.name).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != tc.want {
			t.Errorf("%q matches %q: %v, want %v", tc.pattern, tc.name, got, tc.want)
		}
	}
}
