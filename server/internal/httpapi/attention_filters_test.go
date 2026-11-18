package httpapi_test

import (
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
)

// The master list filters that open exactly what the Overview's summary
// counts: app registrations with an expired client secret, with an
// unmanaged client secret expiring within some days, with an orphaned
// client secret still in Entra, and with a Rotation binding in a state
// that needs attention.

// total is the master list's total for query, as b reads it.
func (sc *summaryScene) total(b *browser, query string) int {
	sc.h.t.Helper()
	res := sc.h.get(b.Client, "/api/v1/orgs/contoso/app-registrations?limit=1&"+query)
	wantStatus(sc.h.t, res, http.StatusOK)
	return decode[api.AppRegistrationPage](sc.h.t, res).Total
}

// appsWithBindings counts the app registrations, in the Organization or
// one Team, with a Rotation binding in any of states, independently of
// the master list's filters.
func (sc *summaryScene) appsWithBindings(team *uuid.UUID, states ...string) int {
	sc.h.t.Helper()
	var n int
	if err := sc.h.pool.QueryRow(sc.h.t.Context(), `SELECT count(DISTINCT b.app_registration_id)
		FROM rotation_bindings b JOIN app_registration_view a ON a.id = b.app_registration_id
		WHERE a.organization_id = $1 AND ($2::uuid IS NULL OR a.team_id = $2) AND b.state = ANY ($3::text[])`,
		sc.orgID, team, states).Scan(&n); err != nil {
		sc.h.t.Fatal(err)
	}
	return n
}

// addActiveBinding adds a Rotation binding of the app registration that's
// active: neither Broken, failing nor paused.
func (sc *summaryScene) addActiveBinding(appID uuid.UUID, name string) {
	sc.h.t.Helper()
	sc.h.exec(`INSERT INTO rotation_bindings (organization_id, app_registration_id, vault_uri, key_vault_secret_name)
		VALUES ($1, $2, 'https://contoso-payments.vault.azure.net/', $3)`, sc.orgID, appID, name)
}

// seedAttention gives the scene something of every kind the filters keep
// and leave out, each at the edge where a filter that compared wrongly
// would get it wrong, as of sc.now and a horizon of until:
//   - expired: Fabrikam Orders' one client secret, long ago; Legacy CRM's
//     only one, exactly now; and HR Portal's unmanaged "manual", though
//     HR Portal is managed. Build Pipeline's are expiring, not expired.
//   - expiring: Payroll API's first exactly at the horizon, its second a
//     microsecond after; Build Pipeline's ci in 10 days.
//   - neither: HR Portal's managed and superseded ones, expired; Website's
//     only one, expired but orphaned; Data Export's, expired, deleted in
//     Entra; and the Entra connection's, expired.
//   - orphaned, still in Entra: Website's, and Build Pipeline's "orphan".
//     Data Export's and the Entra connection's are orphaned too, but on an
//     app registration deleted in Entra and a connection's. Payroll API's
//     "old-self-rotated" was found orphaned but is superseded, which no
//     binding tracks, as an old self-rotated client secret is once its
//     connection is released: superseded, so not orphaned, and nothing
//     counts it.
//   - Rotation bindings: HR Portal's failing and a second one Broken,
//     Build Pipeline's Broken, Payroll API's and Data Export's paused, and
//     Fabrikam Orders' active. HR Portal's two make the summary's count of
//     Broken and failing bindings more than the app registrations with
//     one.
func (sc *summaryScene) seedAttention(until time.Time) {
	o, h, now := sc.bindingsOrg, sc.h, sc.now
	t := h.t
	sc.expire(o.fabrOrders.Id, o.fabrOrders.ClientSecrets[0].KeyId, now.AddDate(0, 0, -400))
	sc.addClientSecret(o.crm.Id, "crm-now", now)
	sc.addClientSecret(o.hr.Id, "manual", now.Add(-time.Hour))
	sc.expire(o.payroll.Id, o.payroll.ClientSecrets[0].KeyId, until)
	sc.expire(o.payroll.Id, o.payroll.ClientSecrets[1].KeyId, until.Add(time.Microsecond))
	sc.expire(o.build.Id, keyOf(t, o.build, "ci"), now.AddDate(0, 0, 10))
	sc.expire(o.hr.Id, sc.hrCurrent, now.Add(-time.Hour))
	sc.expire(o.hr.Id, sc.hrSuperseded, now.Add(-time.Hour))
	website := o.website.ClientSecrets[0].KeyId
	sc.expire(o.website.Id, website, now.Add(-time.Hour))
	sc.orphan(o.website.Id, website)
	sc.expire(o.export.Id, o.export.ClientSecrets[0].KeyId, now.Add(-time.Hour))
	h.exec(`UPDATE app_registrations SET deleted_in_entra_at = $2 WHERE id = $1`, o.export.Id, now)
	sc.expire(o.conn.Id, o.conn.ClientSecrets[0].KeyId, now.Add(-time.Hour))
	sc.orphan(o.build.Id, sc.addClientSecret(o.build.Id, "orphan", now.AddDate(1, 0, 0)))
	sc.orphan(o.export.Id, o.export.ClientSecrets[0].KeyId)
	sc.orphan(o.conn.Id, o.conn.ClientSecrets[0].KeyId)
	old := sc.addClientSecret(o.payroll.Id, "old-self-rotated", now.Add(-time.Hour))
	h.exec(`UPDATE client_secrets SET superseded = true WHERE app_registration_id = $1 AND key_id = $2`, o.payroll.Id, old)
	sc.orphan(o.payroll.Id, old)

	h.exec(`UPDATE rotation_bindings SET failing_since = now() WHERE id = $1`, sc.binding.Id)
	sc.addBinding(o.hr.Id, "hr-portal-legacy-client-secret", "broken_at")
	sc.addBinding(o.build.Id, "build-pipeline-client-secret", "broken_at")
	sc.addBinding(o.payroll.Id, "payroll-api-client-secret", "paused_at")
	sc.addBinding(o.export.Id, "data-export-client-secret", "paused_at")
	sc.addActiveBinding(o.fabrOrders.Id, "fabrikam-orders-client-secret")
}

// TestMasterListAttentionFilters: each filter keeps the app registrations
// with a client secret or Rotation binding of its kind, comparing times as
// the summary does: expired at or before now, expiring after now and at
// or before the horizon.
func TestMasterListAttentionFilters(t *testing.T) {
	sc := newSummaryScene(t)
	o, now := sc.bindingsOrg, sc.now
	sc.seedAttention(now.AddDate(0, 0, 30))
	const (
		payroll = "contoso/Contoso Payroll API"
		hr      = "contoso/Contoso HR Portal"
		build   = "contoso/Contoso Build Pipeline"
		export  = "contoso/Contoso Data Export"
		crm     = "contoso/Contoso Legacy CRM"
		orders  = "fabrikam/Fabrikam Orders"
		website = "fabrikam/Fabrikam Website"
		conn    = "contoso/" + azure.FakeConnectionAppName
	)
	payments := "&teamId=" + o.payments.Id.String()
	for _, tc := range []struct {
		name, query string
		want        []string
	}{
		{"expired, however long ago, exactly now, and on a managed app registration", "hasExpiredUnmanagedClientSecrets=true", []string{crm, hr, orders}},
		{"no expired client secret", "hasExpiredUnmanagedClientSecrets=false", o.except(crm, hr, orders)},
		{"expired, in a Team", "hasExpiredUnmanagedClientSecrets=true" + payments, []string{hr}},
		{"expiring, up to exactly the horizon", "unmanagedExpiringWithinDays=30", []string{build, payroll}},
		{"expiring, a day short of it", "unmanagedExpiringWithinDays=29", []string{build}},
		// Legacy CRM's, which expires exactly now, has expired, so it's in
		// no horizon.
		{"expiring, a day short of Build Pipeline's", "unmanagedExpiringWithinDays=9", nil},
		{"expiring, exactly at Build Pipeline's", "unmanagedExpiringWithinDays=10", []string{build}},
		{"expiring, in a Team", "unmanagedExpiringWithinDays=30" + payments, []string{build}},
		{"bindings needing attention", "bindingState=attention", []string{build, export, hr, payroll}},
		{"orphaned, still in Entra", "hasOrphanedAttentionClientSecrets=true", []string{build, website}},
		{"no orphaned client secret still in Entra", "hasOrphanedAttentionClientSecrets=false", o.except(build, website)},
		{"orphaned, in a Team", "hasOrphanedAttentionClientSecrets=true" + payments, []string{build}},
		{"orphaned, deleted in Entra and connections' too", "hasOrphanedClientSecrets=true", []string{build, conn, export, website}},
		{"Broken bindings, two on one", "bindingState=broken", []string{build, hr}},
		{"failing bindings", "bindingState=failing", []string{hr}},
		{"paused bindings, deleted in Entra too", "bindingState=paused", []string{export, payroll}},
		{"bindings needing attention, in a Team", "bindingState=attention" + payments, []string{build, hr}},
		{"filters combine", "bindingState=attention&hasExpiredUnmanagedClientSecrets=true", []string{hr}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := sorted(o.names(t, tc.query)); !slices.Equal(got, sorted(tc.want)) {
				t.Errorf("%s: %v, want %v", tc.query, got, sorted(tc.want))
			}
			if total := sc.total(o.blake, tc.query); total != len(tc.want) {
				t.Errorf("%s: total %d, want %d", tc.query, total, len(tc.want))
			}
		})
	}

	// A microsecond after the horizon is past it: Payroll API's second
	// client secret is in a horizon only once its first is gone.
	sc.expire(o.payroll.Id, o.payroll.ClientSecrets[0].KeyId, now.AddDate(0, 0, 31))
	if got := o.names(t, "unmanagedExpiringWithinDays=30"); !slices.Equal(got, []string{build}) {
		t.Errorf("with Payroll API's last a microsecond past the horizon: %v", got)
	}
}

func TestMasterListAttentionFilterValidation(t *testing.T) {
	sc := newSummaryScene(t)
	h := newHarness(t, harnessOptions{invalidRequests: true, pool: sc.h.pool})
	b := h.signedIn("member")
	for _, q := range []string{
		"unmanagedExpiringWithinDays=0", "unmanagedExpiringWithinDays=3651", "unmanagedExpiringWithinDays=soon",
		"bindingState=active", "bindingState=Broken", "hasExpiredUnmanagedClientSecrets=maybe",
		"hasOrphanedAttentionClientSecrets=maybe",
	} {
		res := h.get(b.Client, "/api/v1/orgs/contoso/app-registrations?"+q)
		if res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400\n%s", q, res.StatusCode, res.Body)
		}
	}
}

// TestMasterListOpensWhatTheSummaryCounts: each Overview card opens the
// master list filtered to exactly the app registrations it counts, so for
// the same instant, horizon and scope the list's total is the summary's
// count of app registrations, at every edge seedAttention sets. The
// summary has no count of app registrations with a binding in each one
// state, so those totals are checked against a count made apart.
func TestMasterListOpensWhatTheSummaryCounts(t *testing.T) {
	sc := newSummaryScene(t)
	o, now := sc.bindingsOrg, sc.now
	sc.seedAttention(now.AddDate(0, 0, 30))

	for _, scope := range []struct {
		name, query string
		team        *uuid.UUID
	}{
		{"the Organization", "", nil},
		{"Payments", "teamId=" + o.payments.Id.String(), &o.payments.Id},
		{"Operations", "teamId=" + o.ops.Id.String(), &o.ops.Id},
	} {
		for _, days := range []int{10, 29, 30} {
			t.Run(fmt.Sprintf("%s/%d days", scope.name, days), func(t *testing.T) {
				q := fmt.Sprintf("expiringWithinDays=%d&%s", days, scope.query)
				s := sc.summary(o.blake, q)
				apps := func(states ...string) int { return sc.appsWithBindings(scope.team, states...) }
				for _, c := range []struct {
					query string
					count int
				}{
					{"hasExpiredUnmanagedClientSecrets=true", s.AppRegistrations.WithExpiredUnmanaged},
					{fmt.Sprintf("unmanagedExpiringWithinDays=%d", days), s.AppRegistrations.WithExpiringUnmanaged},
					{"hasOrphanedAttentionClientSecrets=true", s.AppRegistrations.WithOrphaned},
					{"bindingState=attention", s.AppRegistrations.WithBindingAttention},
					{"bindingState=broken", apps("broken")},
					{"bindingState=failing", apps("failing")},
					{"bindingState=paused", apps("paused")},
				} {
					if got := sc.total(o.blake, c.query+"&"+scope.query); got != c.count {
						t.Errorf("%s lists %d app registrations; the card counts %d", c.query, got, c.count)
					}
				}
			})
		}
	}
	// The scene isn't empty, so the comparisons above compare something,
	// and the summary's binding counts aren't app registrations: HR Portal
	// has a failing and a Broken binding, so 5 bindings need attention on 4
	// app registrations.
	if s := sc.summary(o.blake, ""); s.AppRegistrations.WithExpiredUnmanaged != 3 || s.AppRegistrations.WithExpiringUnmanaged != 2 ||
		s.AppRegistrations.WithOrphaned != 2 || s.AppRegistrations.WithBindingAttention != 4 ||
		s.RotationBindings != (api.RotationBindingCounts{Total: 6, Broken: 2, Failing: 1, Paused: 2}) {
		t.Errorf("the scene's summary: %+v", s)
	}
}

// TestAttentionViewsMatchClientSecretView: the attention views read the
// tables that make a client secret managed or orphaned directly, so
// Postgres can plan them (00036), and must keep client_secret_view's
// meaning: for a scene with every kind of client secret, each view holds
// exactly what client_secret_view's managed, superseded and orphaned
// columns say it should. A pending rotation makes one managed, as a
// binding does.
func TestAttentionViewsMatchClientSecretView(t *testing.T) {
	sc := newSummaryScene(t)
	o, h, now := sc.bindingsOrg, sc.h, sc.now
	sc.seedAttention(now.AddDate(0, 0, 30))
	for _, name := range []string{"ci", "orphan"} {
		h.exec(`INSERT INTO rotation_pending_client_secrets (binding_id, app_registration_id, key_id)
			SELECT b.id, s.app_registration_id, s.key_id
			FROM client_secrets s JOIN rotation_bindings b ON b.app_registration_id = s.app_registration_id
			WHERE s.app_registration_id = $1 AND s.display_name = $2`, o.build.Id, name)
	}
	const inEntra = `a.deleted_in_entra_at IS NULL AND NOT a.is_entra_connection AND NOT a.is_mail_connection`
	for _, c := range []struct{ view, want string }{
		{"attention_client_secret_view", `SELECT s.id FROM client_secret_view s JOIN app_registration_view a ON a.id = s.app_registration_id
			WHERE s.end_at IS NOT NULL AND NOT s.managed AND NOT s.superseded AND NOT s.orphaned AND ` + inEntra},
		{"attention_orphaned_client_secret_view", `SELECT s.id FROM client_secret_view s JOIN app_registration_view a ON a.id = s.app_registration_id
			WHERE s.orphaned AND ` + inEntra},
	} {
		var extra, missing, n int
		if err := h.pool.QueryRow(t.Context(), `SELECT
				(SELECT count(*) FROM (SELECT id FROM `+c.view+` EXCEPT `+c.want+`) x),
				(SELECT count(*) FROM (`+c.want+` EXCEPT SELECT id FROM `+c.view+`) x),
				(SELECT count(*) FROM `+c.view+`)`).Scan(&extra, &missing, &n); err != nil {
			t.Fatal(err)
		}
		if extra != 0 || missing != 0 || n == 0 {
			t.Errorf("%s holds %d client secrets: %d that client_secret_view doesn't say it should, and misses %d", c.view, n, extra, missing)
		}
	}
}
