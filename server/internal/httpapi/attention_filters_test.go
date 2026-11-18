package httpapi_test

import (
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
)

// The master list filters that open exactly what the Overview's summary
// counts: app registrations with an expired client secret, with an
// unmanaged client secret expiring within some days, and with a Rotation
// binding in a state that needs attention.

// total is the master list's total for query, as b reads it.
func (sc *summaryScene) total(b *browser, query string) int {
	sc.h.t.Helper()
	res := sc.h.get(b.Client, "/api/v1/orgs/contoso/app-registrations?limit=1&"+query)
	wantStatus(sc.h.t, res, http.StatusOK)
	return decode[api.AppRegistrationPage](sc.h.t, res).Total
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
//   - Rotation bindings: HR Portal's failing, Build Pipeline's Broken,
//     Payroll API's and Data Export's paused, and Fabrikam Orders' active.
//     One per app registration, so the summary's count of bindings is a
//     count of app registrations too.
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

	h.exec(`UPDATE rotation_bindings SET failing_since = now() WHERE id = $1`, sc.binding.Id)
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
		{"Broken bindings", "bindingState=broken", []string{build}},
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
// count, at every edge seedAttention sets.
func TestMasterListOpensWhatTheSummaryCounts(t *testing.T) {
	sc := newSummaryScene(t)
	o, now := sc.bindingsOrg, sc.now
	sc.seedAttention(now.AddDate(0, 0, 30))

	for _, scope := range []struct{ name, query string }{
		{"the Organization", ""},
		{"Payments", "teamId=" + o.payments.Id.String()},
		{"Operations", "teamId=" + o.ops.Id.String()},
	} {
		for _, days := range []int{10, 29, 30} {
			t.Run(fmt.Sprintf("%s/%d days", scope.name, days), func(t *testing.T) {
				q := fmt.Sprintf("expiringWithinDays=%d&%s", days, scope.query)
				s := sc.summary(o.blake, q)
				b := s.RotationBindings
				for _, c := range []struct {
					query string
					count int
				}{
					{"hasExpiredUnmanagedClientSecrets=true", s.AppRegistrations.WithExpiredUnmanaged},
					{fmt.Sprintf("unmanagedExpiringWithinDays=%d", days), s.AppRegistrations.WithExpiringUnmanaged},
					{"bindingState=attention", b.Broken + b.Failing + b.Paused},
					{"bindingState=broken", b.Broken},
					{"bindingState=failing", b.Failing},
					{"bindingState=paused", b.Paused},
				} {
					if got := sc.total(o.blake, c.query+"&"+scope.query); got != c.count {
						t.Errorf("%s lists %d app registrations; the summary counts %d", c.query, got, c.count)
					}
				}
			})
		}
	}
	// The scene isn't empty, so the comparisons above compare something.
	if s := sc.summary(o.blake, ""); s.AppRegistrations.WithExpiredUnmanaged != 3 || s.AppRegistrations.WithExpiringUnmanaged != 2 ||
		s.RotationBindings != (api.RotationBindingCounts{Total: 5, Broken: 1, Failing: 1, Paused: 2}) {
		t.Errorf("the scene's summary: %+v", s)
	}
}
