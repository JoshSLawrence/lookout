package httpapi_test

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// summaryScene is a bindingsOrg whose Payments Team claims HR Portal,
// rotated by a Rotation binding so it has a current and a superseded
// client secret, and Build Pipeline, with its unmanaged client secrets ci
// and ci-next. Lookout's clock is stopped at now, and every client secret
// expires far beyond any horizon, so nothing is expired or expiring until
// a test says so.
type summaryScene struct {
	*bindingsOrg
	binding api.RotationBinding
	now     time.Time
	// hrCurrent and hrSuperseded are HR Portal's client secrets' key IDs.
	hrCurrent, hrSuperseded uuid.UUID
}

func newSummaryScene(t *testing.T) *summaryScene {
	t.Helper()
	o := newBindingsOrg(t)
	sc := &summaryScene{bindingsOrg: o}
	sc.binding = o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{})
	sc.hrCurrent, sc.hrSuperseded = sc.binding.CurrentClientSecret.KeyId, sc.binding.SupersededClientSecrets[0].KeyId
	sc.now = nowMicro()
	o.h.entra.Now = func() time.Time { return sc.now }
	t.Cleanup(func() { o.h.entra.Now = time.Now })
	o.h.exec(`UPDATE client_secrets SET end_at = $1
		WHERE app_registration_id IN (SELECT id FROM app_registrations WHERE organization_id = $2)`, sc.now.AddDate(1, 1, 0), o.orgID)
	return sc
}

// expire sets when the app registration's client secret with keyID
// expires.
func (sc *summaryScene) expire(appID, keyID uuid.UUID, at time.Time) {
	sc.h.t.Helper()
	sc.h.exec(`UPDATE client_secrets SET end_at = $3 WHERE app_registration_id = $1 AND key_id = $2`, appID, keyID, at)
}

// summary is the Organization's summary, or with query (such as teamId),
// as b reads it.
func (sc *summaryScene) summary(b *browser, query string) api.AppRegistrationSummary {
	sc.h.t.Helper()
	res := sc.h.get(b.Client, "/api/v1/orgs/contoso/app-registration-summary?"+query)
	wantStatus(sc.h.t, res, http.StatusOK)
	return decode[api.AppRegistrationSummary](sc.h.t, res)
}

// TestAppRegistrationSummary: the Overview's counts, for the Organization
// and for one Team, of what any Organization member may see. Expired and
// expiring client secrets are unmanaged ones just sitting there: not
// managed, superseded or orphaned, and not on an app registration deleted
// in Entra or a connection's.
func TestAppRegistrationSummary(t *testing.T) {
	sc := newSummaryScene(t)
	o, h, now := sc.bindingsOrg, sc.h, sc.now
	payments := "teamId=" + o.payments.Id.String()
	build := o.build
	ci, ciNext := keyOf(t, build, "ci"), keyOf(t, build, "ci-next")
	payroll := o.payroll.ClientSecrets[0].KeyId

	// Dana is an Organization member on neither Team that claims anything
	// here, and reads both scopes as anyone does.
	org := sc.summary(o.dana, "")
	if org.AppRegistrations.Total != len(o.apps) || org.AppRegistrations.Unmanaged != len(o.apps)-2 || org.EntraTenants.Total != 2 ||
		org.RotationBindings != (api.RotationBindingCounts{Total: 1}) ||
		org.ClientSecrets.ExpiredUnmanaged != 0 || org.ClientSecrets.ExpiringUnmanaged != 0 || org.ClientSecrets.Orphaned != 0 ||
		org.ClientSecrets.UnmanagedActive != org.ClientSecrets.Total-1 {
		t.Fatalf("the Organization, before anything expires: %+v", org)
	}
	// Payments: HR Portal's current client secret, managed, and Build
	// Pipeline's two, unmanaged. HR Portal's superseded one isn't counted.
	want := api.AppRegistrationSummary{
		ClientSecrets:    api.ClientSecretCounts{Total: 3, UnmanagedActive: 2},
		AppRegistrations: api.AppRegistrationCounts{Total: 2},
		RotationBindings: api.RotationBindingCounts{Total: 1},
		EntraTenants:     api.EntraTenantCounts{Total: 1},
	}
	if got := sc.summary(o.dana, payments); got != want {
		t.Fatalf("Payments, before anything expires: %+v, want %+v", got, want)
	}
	// Operations claims nothing.
	if got := sc.summary(o.blake, "teamId="+o.ops.Id.String()); got != (api.AppRegistrationSummary{}) {
		t.Errorf("Operations: %+v", got)
	}

	// ci expired an hour ago, however long ago doesn't matter; ci-next
	// expires exactly now, so it hasn't expired yet; and Payroll API,
	// which no Team claims, has one that expires in 10 days.
	sc.expire(build.Id, ci, now.Add(-time.Hour))
	sc.expire(build.Id, ciNext, now)
	sc.expire(o.payroll.Id, payroll, now.AddDate(0, 0, 10))
	want.ClientSecrets.ExpiredUnmanaged, want.AppRegistrations.WithExpiredUnmanaged = 1, 1
	want.ClientSecrets.ExpiringUnmanaged, want.AppRegistrations.WithExpiringUnmanaged = 1, 1
	want.ClientSecrets.UnmanagedActive = 1
	if got := sc.summary(o.dana, payments); got != want {
		t.Errorf("Payments: %+v, want %+v", got, want)
	}
	got := sc.summary(o.dana, "")
	if c := got.ClientSecrets; c.ExpiredUnmanaged != 1 || c.ExpiringUnmanaged != 2 || c.UnmanagedActive != org.ClientSecrets.UnmanagedActive-1 ||
		got.AppRegistrations.WithExpiredUnmanaged != 1 || got.AppRegistrations.WithExpiringUnmanaged != 2 {
		t.Errorf("the Organization: %+v", got)
	}
	// The horizon is a parameter. Payroll API's expires exactly 10 days
	// on, at the end of a 10-day horizon, so only a longer one has it.
	for days, want := range map[int]int{7: 1, 10: 1, 11: 2} {
		if c := sc.summary(o.dana, fmt.Sprintf("expiringWithinDays=%d", days)).ClientSecrets; c.ExpiringUnmanaged != want {
			t.Errorf("expiring within %d days: %+v, want %d expiring", days, c, want)
		}
	}

	// Managed and superseded client secrets are left out, expired or not:
	// Lookout rotates the one and cleans up the other.
	sc.expire(o.hr.Id, sc.hrCurrent, now.Add(-time.Minute))
	sc.expire(o.hr.Id, sc.hrSuperseded, now.Add(-time.Minute))
	if got := sc.summary(o.dana, payments); got != want {
		t.Errorf("Payments, with HR Portal's managed and superseded client secrets expired: %+v, want %+v", got, want)
	}

	// So are those of app registrations deleted in Entra, and of Entra
	// connections.
	export := o.export.ClientSecrets[0].KeyId
	sc.expire(o.export.Id, export, now.Add(-time.Minute))
	if c := sc.summary(o.dana, "").ClientSecrets; c.ExpiredUnmanaged != 2 {
		t.Fatalf("with Data Export's client secret expired: %+v", c)
	}
	h.exec(`UPDATE app_registrations SET deleted_in_entra_at = $2 WHERE id = $1`, o.export.Id, now)
	before := sc.summary(o.dana, "")
	if c := before.ClientSecrets; c.ExpiredUnmanaged != 1 || c.Total != org.ClientSecrets.Total-1 || before.AppRegistrations.Total != len(o.apps) {
		t.Errorf("with Data Export deleted in Entra: %+v", before)
	}
	sc.expire(o.conn.Id, o.conn.ClientSecrets[0].KeyId, now.Add(-time.Minute))
	if got := sc.summary(o.dana, ""); got != before {
		t.Errorf("with the Entra connection's client secret expired: %+v, want %+v", got, before)
	}

	// An orphaned client secret isn't an expired one, though it has
	// expired: it's counted as orphaned, under Report only, and not at all
	// under Delete, where Lookout deletes it.
	sc.expire(o.payroll.Id, payroll, now.Add(-time.Minute))
	h.exec(`INSERT INTO orphaned_client_secrets (app_registration_id, organization_id, key_id) VALUES ($1, $2, $3)`,
		o.payroll.Id, o.orgID, payroll)
	got = sc.summary(o.dana, "")
	if c := got.ClientSecrets; c.ExpiredUnmanaged != 1 || c.ExpiringUnmanaged != 1 || c.Orphaned != 0 {
		t.Errorf("with an orphaned client secret, under Delete: %+v", got)
	}
	h.setOrphanHandling(o.avery, api.ReportOnly)
	got = sc.summary(o.dana, "")
	if got.ClientSecrets.Orphaned != 1 || got.AppRegistrations.WithOrphaned != 1 || got.ClientSecrets.ExpiredUnmanaged != 1 {
		t.Errorf("with an orphaned client secret, under Report only: %+v", got)
	}
	if got := sc.summary(o.dana, payments); got != want {
		t.Errorf("Payments, with another Team's orphaned client secret: %+v, want %+v", got, want)
	}

	// Rotation bindings, by state.
	for _, tc := range []struct {
		set  string
		want api.RotationBindingCounts
	}{
		{"failing_since = now()", api.RotationBindingCounts{Total: 1, Failing: 1}},
		{"broken_at = now()", api.RotationBindingCounts{Total: 1, Broken: 1}},
		{"paused_at = now()", api.RotationBindingCounts{Total: 1, Paused: 1}},
	} {
		h.exec(`UPDATE rotation_bindings SET `+tc.set+` WHERE id = $1`, sc.binding.Id)
		if got := sc.summary(o.blake, payments).RotationBindings; got != tc.want {
			t.Errorf("after %s: %+v, want %+v", tc.set, got, tc.want)
		}
	}
}

// TestAppRegistrationSummaryScope: any Organization member reads the
// summary of any of its Teams, as the master list's Team filter lets them;
// a Team of another Organization, or none at all, is 404.
func TestAppRegistrationSummaryScope(t *testing.T) {
	sc := newSummaryScene(t)
	o, h := sc.bindingsOrg, sc.h
	h.createOrg(o.avery, "Northwind", "northwind")
	theirs := h.createTeam(o.avery, "northwind", "Northwind Payments")

	for _, b := range []*browser{o.avery, o.blake, o.dana} {
		if got := sc.summary(b, "teamId="+o.payments.Id.String()); got.AppRegistrations.Total != 2 {
			t.Errorf("Payments' summary: %+v", got)
		}
	}
	// Avery is an Organization admin of both, and still can't count
	// Northwind's Team in Contoso.
	for _, b := range []*browser{o.avery, o.blake} {
		for _, team := range []uuid.UUID{theirs.Id, uuid.New()} {
			wantError(t, h.get(b.Client, "/api/v1/orgs/contoso/app-registration-summary?teamId="+team.String()),
				http.StatusNotFound, "team_not_found")
		}
	}
	// TestRoleMatrix and TestOrganizationIsolation cover those who aren't
	// members of the Organization.
}

func TestAppRegistrationSummaryValidation(t *testing.T) {
	sc := newSummaryScene(t)
	h := newHarness(t, harnessOptions{invalidRequests: true, pool: sc.h.pool})
	b := h.signedIn("member")
	for _, q := range []string{"expiringWithinDays=0", "expiringWithinDays=3651", "teamId=not-a-team"} {
		res := h.get(b.Client, "/api/v1/orgs/contoso/app-registration-summary?"+q)
		if res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400\n%s", q, res.StatusCode, res.Body)
		}
	}
}

// TestSummaryCountsWhatTheDigestNeedsAttentionFor: the Overview's counts
// and the Digest's Needs attention and "Coming up" sections read one
// definition of an unmanaged client secret that needs attention, so for
// the same app registrations, instant and horizon they agree, kind by kind,
// at the edges of the horizon too.
func TestSummaryCountsWhatTheDigestNeedsAttentionFor(t *testing.T) {
	sc := newSummaryScene(t)
	o, h, now := sc.bindingsOrg, sc.h, sc.now
	until := now.AddDate(0, 0, 30)
	h.setOrphanHandling(o.avery, api.ReportOnly)

	// Something of every kind, and things that aren't.
	sc.expire(o.build.Id, keyOf(t, o.build, "ci"), now.Add(-time.Hour))                      // expired
	sc.expire(o.build.Id, keyOf(t, o.build, "ci-next"), now)                                 // expiring, exactly now
	sc.expire(o.payroll.Id, o.payroll.ClientSecrets[0].KeyId, until.Add(-time.Hour))         // expiring
	sc.expire(o.payroll.Id, o.payroll.ClientSecrets[1].KeyId, until)                         // neither, exactly at the horizon
	sc.expire(o.fabrOrders.Id, o.fabrOrders.ClientSecrets[0].KeyId, now.AddDate(0, 0, -400)) // expired, long ago
	sc.expire(o.hr.Id, sc.hrCurrent, now.Add(-time.Hour))                                    // managed
	sc.expire(o.hr.Id, sc.hrSuperseded, now.Add(-time.Hour))                                 // superseded
	sc.expire(o.conn.Id, o.conn.ClientSecrets[0].KeyId, now.Add(-time.Hour))                 // a connection's
	sc.expire(o.export.Id, o.export.ClientSecrets[0].KeyId, now.Add(-time.Hour))             // deleted in Entra
	h.exec(`UPDATE app_registrations SET deleted_in_entra_at = $2 WHERE id = $1`, o.export.Id, now)
	website := o.website.ClientSecrets[0].KeyId
	sc.expire(o.website.Id, website, now.AddDate(0, 0, 5)) // orphaned, so not expiring
	h.exec(`INSERT INTO orphaned_client_secrets (app_registration_id, organization_id, key_id) VALUES ($1, $2, $3)`,
		o.website.Id, o.orgID, website)
	h.exec(`UPDATE rotation_bindings SET failing_since = now() WHERE id = $1`, sc.binding.Id)

	q := dbq.New(h.pool)
	for _, scope := range []struct {
		name  string
		team  *uuid.UUID
		query string
	}{
		{"the Organization", nil, ""},
		{"Payments", &o.payments.Id, "teamId=" + o.payments.Id.String()},
		{"Operations", &o.ops.Id, "teamId=" + o.ops.Id.String()},
	} {
		t.Run(scope.name, func(t *testing.T) {
			s := sc.summary(o.blake, scope.query)
			rows, err := q.ListDigestAttention(t.Context(), dbq.ListDigestAttentionParams{
				OrganizationID: o.orgID, TeamID: scope.team, Now: now, Until: until, MaxRows: 1000,
			})
			if err != nil {
				t.Fatal(err)
			}
			kinds := map[string]int{}
			for _, r := range rows {
				kinds[r.Kind]++
			}
			wantKinds := map[string]int{
				"expired": s.ClientSecrets.ExpiredUnmanaged, "expiring": s.ClientSecrets.ExpiringUnmanaged,
				"broken": s.RotationBindings.Broken, "failing": s.RotationBindings.Failing, "paused": s.RotationBindings.Paused,
				"orphaned": s.ClientSecrets.Orphaned,
			}
			for k, v := range wantKinds {
				if v == 0 {
					delete(wantKinds, k)
				}
			}
			if !mapsEqual(kinds, wantKinds) {
				t.Errorf("the digest needs attention for %v; the summary counts %v", kinds, wantKinds)
			}
			total := 0
			if len(rows) > 0 {
				total = int(rows[0].Total)
			}
			c, b := s.ClientSecrets, s.RotationBindings
			if sum := c.ExpiredUnmanaged + c.ExpiringUnmanaged + b.Broken + b.Failing + b.Paused + c.Orphaned; total != sum {
				t.Errorf("the digest needs attention for %d, the summary counts %d", total, sum)
			}

			upcoming, err := q.ListUpcomingExpiries(t.Context(), dbq.ListUpcomingExpiriesParams{
				OrganizationID: o.orgID, TeamID: scope.team, Now: now, Until: until, MaxRows: 1,
			})
			if err != nil {
				t.Fatal(err)
			}
			expiring := 0
			if len(upcoming) > 0 {
				expiring = int(upcoming[0].Total)
			}
			if expiring != c.ExpiringUnmanaged {
				t.Errorf("the digest has %d unmanaged client secrets coming up, the summary %d expiring", expiring, c.ExpiringUnmanaged)
			}
		})
	}
	// The scene has something of each kind to compare.
	if s := sc.summary(o.blake, ""); s.ClientSecrets.ExpiredUnmanaged != 2 || s.ClientSecrets.ExpiringUnmanaged != 2 ||
		s.ClientSecrets.Orphaned != 1 || s.RotationBindings.Failing != 1 {
		t.Errorf("the Organization's summary: %+v", s)
	}
}
