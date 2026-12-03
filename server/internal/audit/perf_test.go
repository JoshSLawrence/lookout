package audit_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/perftest"
)

const (
	// perfEntries is a year of audit log for an Organization of ADR-0001's
	// size: thousands of app registrations, each rotated and cleaned up
	// every few months, with Teams, claims and settings changing around
	// them.
	perfEntries = 100000
	// perfAppRegistrations, perfTeams and perfAccounts are what its
	// entries relate to.
	perfAppRegistrations = 5000
	perfTeams            = 40
	perfAccounts         = 60
	// perfBudget is how long one page of the audit log may take, whatever
	// the filters, as for the master list.
	perfBudget = 200 * time.Millisecond
)

// perfKeyVaultConnections is how many Key Vault connections the seeded
// entries target, one entry in 200 between them, as an Organization has a
// few, each changed and rotated now and then.
const perfKeyVaultConnections = 5

// perfRegisteredVaults is how many Registered vaults the Organization has,
// whose bindings, one for each app registration, write to them.
const perfRegisteredVaults = 100

// perfObjects are the IDs the seeded entries relate to, and the Key Vault
// connections some target.
type perfObjects struct {
	accounts, teams, apps []uuid.UUID
	tenants               [2]uuid.UUID
	kvConnections         []uuid.UUID
	// bindings are the app registrations' Rotation bindings, one each, in
	// the same order, which entries about an app registration name in
	// their details.
	bindings, vaults []uuid.UUID
	// secrets are the app registrations' client secrets, by key ID,
	// perfClientSecrets of each, so secrets[i] is apps[i % len(apps)]'s. The
	// rest are what slice 6 of #294 links: requests, Invitations, extra
	// addresses and the first Account's Subscriptions.
	secrets, claims, memberships, invitations, teamExtras, orgExtras, adminExtras, subscriptions, transfers []uuid.UUID
}

// perfClientSecrets is how many client secrets each app registration has:
// its current one, and the superseded ones waiting for cleanup.
const perfClientSecrets = 3

// newIDs is n new IDs.
func newIDs(n int) []uuid.UUID {
	out := make([]uuid.UUID, n)
	for i := range out {
		out[i] = uuid.New()
	}
	return out
}

// seedPerfAuditLog makes the Organization org, with the objects its entries
// name as rows, so the objects of a page are found among an Organization's
// worth, and writes n entries to its audit log, spread evenly over the year
// before end. Rotation and cleanup, which the worker writes for
// every Rotation binding, outnumber the rest, as they would. Half are the
// system's, and the rest spread over perfAccounts Accounts; most relate to
// one of perfAppRegistrations app registrations, in one of two Entra
// tenants, and most of those to one of perfTeams Teams.
func seedPerfAuditLog(t *testing.T, pool *pgxpool.Pool, org uuid.UUID, end time.Time, n int) perfObjects {
	t.Helper()
	var o perfObjects
	for range perfAccounts {
		o.accounts = append(o.accounts, uuid.New())
	}
	for range perfTeams {
		o.teams = append(o.teams, uuid.New())
	}
	for range perfAppRegistrations {
		o.apps = append(o.apps, uuid.New())
	}
	o.tenants = [2]uuid.UUID{uuid.New(), uuid.New()}
	for range perfKeyVaultConnections {
		o.kvConnections = append(o.kvConnections, uuid.New())
	}
	for range perfAppRegistrations {
		o.bindings = append(o.bindings, uuid.New())
	}
	for range perfRegisteredVaults {
		o.vaults = append(o.vaults, uuid.New())
	}
	o.secrets = newIDs(perfClientSecrets * perfAppRegistrations)
	o.claims, o.memberships, o.invitations, o.transfers = newIDs(2000), newIDs(500), newIDs(300), newIDs(300)
	o.teamExtras, o.orgExtras, o.adminExtras, o.subscriptions = newIDs(2*perfTeams), newIDs(20), newIDs(20), newIDs(100)
	insertOrganization(t, pool, org, "perf-"+org.String()[:8])
	insertObjectRows(t, pool, org, objectRows{
		members: o.accounts, teams: o.teams, tenants: o.tenants[:], apps: o.apps, bindings: o.bindings,
		kvConnections: o.kvConnections, vaults: o.vaults, mail: true,
		secrets: o.secrets, claims: o.claims, memberships: o.memberships, invitations: o.invitations,
		teamExtras: o.teamExtras, orgExtras: o.orgExtras, adminExtras: o.adminExtras, subscriptions: o.subscriptions, transfers: o.transfers,
	})
	// Every action at least once in every 1000 entries; rotation and
	// cleanup most of the rest.
	var actions []string
	for _, g := range audit.Groups(false) {
		for _, a := range g.Actions {
			actions = append(actions, string(a))
		}
	}
	for len(actions) < 1000 {
		for _, a := range append(audit.ActionsIn(audit.GroupRotation), audit.ActionsIn(audit.GroupCleanup)...) {
			actions = append(actions, string(a))
		}
	}
	_, err := pool.Exec(t.Context(), `
		INSERT INTO audit_entries (organization_id, actor_account_id, acting_role, action, target_type, target_id,
			created_at, app_registration_id, entra_tenant_id, team_id, other_team_id, details)
		SELECT @org, actor, CASE WHEN actor IS NULL THEN 'system' ELSE 'team_owner' END, action,
			CASE WHEN i % 200 = 7 THEN @kv_target::text ELSE 'perf' END,
			CASE WHEN i % 200 = 7 THEN ((@kv_connections::uuid[])[1 + (i / 200) % @kv_count::integer])::text ELSE i::text END,
			@end::timestamptz - interval '1 year' + (i * interval '1 year' / @n::integer),
			app, CASE WHEN app IS NOT NULL THEN (@tenants::uuid[])[1 + app_n % 2] END,
			CASE WHEN app IS NOT NULL AND app_n % 3 <> 0 THEN (@teams::uuid[])[1 + app_n % @team_count::integer] END,
			-- A transfer's entry is its giving Team's too (Related.OtherTeam).
			CASE WHEN action = @transferred AND app IS NOT NULL AND app_n % 3 <> 0
				THEN (@teams::uuid[])[1 + (app_n + 1) % @team_count::integer] END,
			CASE WHEN app IS NOT NULL THEN jsonb_build_object('bindingId', (@bindings::uuid[])[1 + app_n]) ELSE '{}' END
		FROM generate_series(1, @n::integer) AS i
		CROSS JOIN LATERAL (SELECT
			CASE WHEN i % 2 = 0 THEN NULL ELSE (@accounts::uuid[])[1 + (i / 2) % @account_count::integer] END AS actor,
			(@actions::text[])[1 + i % @action_count::integer] AS action,
			(i * 7919) % @app_count::integer AS app_n) AS x
		CROSS JOIN LATERAL (SELECT CASE WHEN i % 10 <> 0 THEN (@apps::uuid[])[1 + x.app_n] END AS app) AS y`,
		pgx.NamedArgs{
			"org": org, "end": end, "n": n, "tenants": o.tenants[:], "teams": o.teams, "team_count": len(o.teams),
			"accounts": o.accounts, "account_count": len(o.accounts), "actions": actions, "action_count": len(actions),
			"apps": o.apps, "app_count": len(o.apps), "bindings": o.bindings,
			"transferred": string(audit.AppRegistrationTransferred), "kv_target": audit.TargetKeyVaultConnection, "kv_connections": o.kvConnections, "kv_count": len(o.kvConnections),
		})
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	return o
}

// TestAuditLogPerformance seeds a year of audit log for an Organization of
// ADR-0001's size, and twice as much for another beside it, and checks
// that every filter, alone and combined, answers a page, and the next
// page, within perfBudget, without scanning the table: in the
// Organization's audit log, and in a Team's and an app registration's
// Activity.
func TestAuditLogPerformance(t *testing.T) {
	d := dbtest.Migrated(t)
	pool := d.App
	ctx := t.Context()
	org, neighbour := uuid.New(), uuid.New()
	end := time.Now()
	o := seedPerfAuditLog(t, pool, org, end, perfEntries)
	theirs := seedPerfAuditLog(t, pool, neighbour, end, 2*perfEntries)
	// Fresh statistics and a visibility map, as autovacuum keeps them. Only
	// the owner role may vacuum the table.
	if _, err := d.Owner.Exec(ctx, `VACUUM ANALYZE audit_entries, app_registrations, rotation_bindings, teams,
		organization_members, entra_tenants, key_vault_connections, registered_vaults, mail_connections,
		client_secrets, claim_requests, membership_requests, invitations, team_extra_addresses,
		organization_digest_extra_addresses, team_members, organizations, subscriptions`); err != nil {
		t.Fatal(err)
	}
	t.Run("the objects a page names", func(t *testing.T) { checkObjectsPerformance(t, pool, org, o, theirs) })

	lastWeek, lastMonth := end.AddDate(0, 0, -7), end.AddDate(0, -1, 0)
	monthAgo, elevenMonthsAgo := end.AddDate(0, -1, 0), end.AddDate(0, -11, 0)
	aMarch, aMarchEnd := end.AddDate(0, -6, 0), end.AddDate(0, -6, 1)
	app, team, account := &o.apps[42], &o.teams[3], &o.accounts[5]
	for _, tc := range []struct {
		name string
		f    audit.Filter
	}{
		{"none", audit.Filter{}},
		{"the last week", audit.Filter{From: &lastWeek}},
		{"before eleven months ago", audit.Filter{To: &elevenMonthsAgo}},
		{"one day six months ago", audit.Filter{From: &aMarch, To: &aMarchEnd}},
		{"the system", audit.Filter{System: true}},
		{"an Account", audit.Filter{Actor: account}},
		{"a common action", audit.Filter{Action: audit.BindingRotated}},
		{"a rare action", audit.Filter{Action: audit.EntraTenantRegistered}},
		{"a common group", audit.Filter{Group: audit.GroupRotation}},
		{"a rare group", audit.Filter{Group: audit.GroupMembership}},
		{"a Team", audit.Filter{Team: team}},
		{"an app registration", audit.Filter{AppRegistration: app}},
		{"an Entra tenant", audit.Filter{EntraTenant: &o.tenants[0]}},
		{"a Team's rotations", audit.Filter{Team: team, Group: audit.GroupRotation}},
		{"a Team's claims last month", audit.Filter{Team: team, Group: audit.GroupClaims, From: &lastMonth}},
		{"a Team's transfers", audit.Filter{Team: team, Action: audit.AppRegistrationTransferred}},
		{"an Account's rare actions", audit.Filter{Actor: account, Group: audit.GroupMembership}},
		{"the system on an app registration", audit.Filter{System: true, AppRegistration: app}},
		{"an Entra tenant until a month ago", audit.Filter{EntraTenant: &o.tenants[1], To: &monthAgo}},
		{"a Key Vault connection", audit.Filter{KeyVaultConnection: &o.kvConnections[2]}},
		{"a Key Vault connection's rare actions", audit.Filter{KeyVaultConnection: &o.kvConnections[2], Group: audit.GroupMembership}},
		{"a Key Vault connection last week", audit.Filter{KeyVaultConnection: &o.kvConnections[2], From: &lastWeek}},
		{"everything", audit.Filter{
			From: &elevenMonthsAgo, To: &monthAgo, Actor: account, Group: audit.GroupRotation, Team: team,
			AppRegistration: app, EntraTenant: &o.tenants[0],
		}},
	} {
		// The Organization's audit log, and each filter within a Team's and
		// an app registration's Activity, which fix one filter each.
		for _, scope := range []struct {
			name string
			f    audit.Filter
		}{
			{"audit log", tc.f},
			{"Team's Activity", tc.f.ForTeamActivity(o.teams[7])},
			{"app registration's Activity", tc.f.ForAppRegistrationActivity(o.apps[1234])},
			{"app registration's Activity for a member", memberView(tc.f.ForAppRegistrationActivity(o.apps[1234]), o)},
		} {
			t.Run(scope.name+"/"+tc.name, func(t *testing.T) {
				checkPagePerformance(t, pool, org, scope.f)
				// A Team's entries as the other Team, a transfer's giving Team,
				// come from their own index too, where no other object's index,
				// such as a Key Vault connection's, narrows the page more.
				narrower := scope.f.KeyVaultConnection != nil || scope.f.AppRegistration != nil || scope.f.EntraTenant != nil ||
					scope.f.Actor != nil || scope.f.System
				if scope.f.Team != nil && !narrower {
					query, args := audit.ListSQL(org, scope.f, 0, audit.DefaultPageSize+1)
					if plan := explain(t, pool, query, args); !strings.Contains(plan, "audit_entries_other_team_idx") {
						t.Errorf("the page query doesn't read the other Team's index:\n%s", plan)
					}
				}
				// A Key Vault connection's own entries are few, so its page is
				// found from its index, not by reading the Organization's.
				if scope.name == "audit log" && tc.f.KeyVaultConnection != nil {
					query, args := audit.ListSQL(org, scope.f, 0, audit.DefaultPageSize+1)
					if plan := explain(t, pool, query, args); !strings.Contains(plan, "audit_entries_key_vault_connection_idx") {
						t.Errorf("the page query doesn't use the Key Vault connection's index:\n%s", plan)
					}
				}
			})
		}
	}
}

// memberView is f as a member on two of the Teams sees it, who isn't an
// Organization admin.
func memberView(f audit.Filter, o perfObjects) audit.Filter {
	f.ClaimRequestsSeenBy = &audit.Viewer{Account: o.accounts[1], Teams: o.teams[:2]}
	return f
}

// checkPagePerformance checks that a page of org's audit log that f keeps,
// and the next page, each take no longer than perfBudget, and that neither
// reads other Organizations' entries to find them.
func checkPagePerformance(t *testing.T, pool *pgxpool.Pool, org uuid.UUID, f audit.Filter) {
	ctx := t.Context()
	var page audit.Page
	elapsed := bestOf(3, func() {
		var err error
		if page, err = audit.ListOrganization(ctx, pool, org, f, 0, audit.DefaultPageSize); err != nil {
			t.Fatal(err)
		}
	})
	t.Logf("%d entries in %s", len(page.Entries), elapsed)
	perftest.CheckBudget(t, "the first page", elapsed, perfBudget)
	if page.Next != 0 {
		elapsed := bestOf(3, func() {
			if _, err := audit.ListOrganization(ctx, pool, org, f, page.Next, audit.DefaultPageSize); err != nil {
				t.Fatal(err)
			}
		})
		perftest.CheckBudget(t, "the second page", elapsed, perfBudget)
	}
	// The page's IDs come from an index that leads with the Organization,
	// never from the whole table or the primary key, which hold every
	// Organization's entries. (The primary key then reads the page's rows,
	// as audit_entries a.)
	query, args := audit.ListSQL(org, f, 0, audit.DefaultPageSize+1)
	plan := explain(t, pool, query, args)
	if strings.Contains(plan, "Seq Scan on audit_entries") || strings.Contains(plan, "using audit_entries_pkey on audit_entries e") {
		t.Errorf("the page query reads other Organizations' entries to find this one's:\n%s", plan)
	}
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
func explain(t *testing.T, pool *pgxpool.Pool, query string, args pgx.NamedArgs) string {
	t.Helper()
	rows, err := pool.Query(t.Context(), "EXPLAIN "+query, args)
	if err != nil {
		t.Fatalf("explain: %v\n%s", err, query)
	}
	lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	return strings.Join(lines, "\n")
}

// queryCapture keeps the last query a pool ran, and its arguments.
type queryCapture struct {
	sql  string
	args []any
}

func (c *queryCapture) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	c.sql, c.args = d.SQL, d.Args
	return ctx
}

func (c *queryCapture) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// checkObjectsPerformance checks the lookup of a page's objects, for a
// full page naming a full page of each kind, half of them ours and half
// the neighbour's, for an Organization admin and for a member on a few
// Teams: it takes no longer than perfBudget, reads the large tables, the
// app registrations, Rotation bindings, client secrets and claim requests,
// by their indexes, and has an index for every one of its lookups, the
// reader's Teams among them, which Postgres uses once it must, rather than
// reading a table, as it may choose to for a small one.
func checkObjectsPerformance(t *testing.T, pool *pgxpool.Pool, org uuid.UUID, ours, theirs perfObjects) {
	ctx := t.Context()
	page := func(a, b []uuid.UUID) []uuid.UUID {
		n := min(audit.MaxPageSize/2, len(a), len(b))
		return append(slices.Clone(a[:n]), b[:n]...)
	}
	params := dbq.ListAuditObjectsParams{
		OrganizationID:        org,
		AppRegistrationIds:    page(ours.apps, theirs.apps),
		RotationBindingIds:    page(ours.bindings, theirs.bindings),
		TeamIds:               page(ours.teams, theirs.teams),
		AccountIds:            page(ours.accounts, theirs.accounts),
		EntraTenantIds:        page(ours.tenants[:], theirs.tenants[:]),
		KeyVaultConnectionIds: page(ours.kvConnections, theirs.kvConnections),
		KeyVaultIds:           page(ours.vaults, theirs.vaults),
		MailConnection:        true,
		// A client secret of each of a page of app registrations.
		ClientSecretAppRegistrationIds: page(ours.apps, theirs.apps),
		ClientSecretKeyIds:             page(ours.secrets, theirs.secrets),
		ClaimRequestIds:                page(ours.claims, theirs.claims),
		TransferRequestIds:             page(ours.transfers, theirs.transfers),
		MembershipRequestIds:           page(ours.memberships, theirs.memberships),
		InvitationIds:                  page(ours.invitations, theirs.invitations),
		ExtraAddressIds: slices.Concat(page(ours.teamExtras, theirs.teamExtras), page(ours.orgExtras, theirs.orgExtras),
			page(ours.adminExtras, theirs.adminExtras)),
		TeamSettingsIds: page(ours.teams, theirs.teams),
		SubscriptionIds: page(ours.subscriptions, theirs.subscriptions),
		// The first Account, whose Subscriptions they are, and who owns
		// every Team.
		Reader: ours.accounts[0],
		Admin:  true,
	}
	cfg := pool.Config().Copy()
	capture := &queryCapture{}
	cfg.ConnConfig.Tracer = capture
	traced, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(traced.Close)
	var rows []dbq.ListAuditObjectsRow
	elapsed := bestOf(3, func() {
		if rows, err = dbq.New(traced).ListAuditObjects(ctx, params); err != nil {
			t.Fatal(err)
		}
	})
	adminSQL, adminArgs := capture.sql, capture.args
	t.Logf("%d of the objects named, in %s", len(rows), elapsed)
	perftest.CheckBudget(t, "the objects", elapsed, perfBudget)
	// Ours, and none of the neighbour's.
	if want := len(params.AppRegistrationIds)/2 + len(params.RotationBindingIds)/2 + len(params.TeamIds)/2 +
		len(params.AccountIds)/2 + len(params.EntraTenantIds)/2 + len(params.KeyVaultConnectionIds)/2 +
		len(params.KeyVaultIds)/2 + 1 + len(params.ClientSecretKeyIds)/2 + len(params.ClaimRequestIds)/2 +
		len(params.TransferRequestIds)/2 + len(params.MembershipRequestIds)/2 + len(params.InvitationIds)/2 + len(params.ExtraAddressIds)/2 +
		len(params.TeamSettingsIds)/2 + len(params.SubscriptionIds)/2; len(rows) != want {
		t.Errorf("%d objects, want our %d", len(rows), want)
	}
	// A member who isn't an Organization admin, whose Teams it reads, takes no
	// longer.
	member := params
	member.Admin, member.Reader = false, ours.accounts[1]
	elapsed = bestOf(3, func() {
		if _, err = dbq.New(traced).ListAuditObjects(ctx, member); err != nil {
			t.Fatal(err)
		}
	})
	traced.Close()
	memberSQL, memberArgs := capture.sql, capture.args
	t.Logf("a member's objects, in %s", elapsed)
	perftest.CheckBudget(t, "a member's objects", elapsed, perfBudget)

	// Each reader's plan: an Organization admin's folds away the checks of
	// the reader's Teams, which a member's must make.
	for _, reader := range []struct {
		name string
		sql  string
		args []any
	}{
		{"an Organization admin's", adminSQL, adminArgs},
		{"a member's", memberSQL, memberArgs},
	} {
		t.Run(reader.name, func(t *testing.T) { checkObjectsPlan(t, pool, reader.sql, reader.args) })
	}
}

// checkObjectsPlan checks the plan of a lookup of a page's objects, query
// with args: it reads the large tables by their indexes, and has an index
// for every one of its lookups, which Postgres uses once it must.
func checkObjectsPlan(t *testing.T, pool *pgxpool.Pool, query string, args []any) {
	ctx := t.Context()
	explainObjects := func(t *testing.T, seqScanOff bool) string {
		t.Helper()
		var plan []string
		err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			if seqScanOff {
				if _, err := tx.Exec(ctx, `SET LOCAL enable_seqscan = off`); err != nil {
					return err
				}
			}
			r, err := tx.Query(ctx, "EXPLAIN "+query, args...)
			if err != nil {
				return err
			}
			plan, err = pgx.CollectRows(r, pgx.RowTo[string])
			return err
		})
		if err != nil {
			t.Fatalf("explain: %v\n%s", err, query)
		}
		return strings.Join(plan, "\n")
	}
	plan := explainObjects(t, false)
	for _, table := range []string{"app_registrations", "rotation_bindings", "client_secrets", "claim_requests"} {
		if strings.Contains(plan, "Seq Scan on "+table) {
			t.Errorf("the objects' lookup reads all of %s:\n%s", table, plan)
		}
	}
	if plan := explainObjects(t, true); strings.Contains(plan, "Seq Scan") {
		t.Errorf("a lookup of the objects has no index to use:\n%s", plan)
	}
}
