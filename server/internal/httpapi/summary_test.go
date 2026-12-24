package httpapi_test

import (
	"fmt"
	"maps"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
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

// addClientSecret mirrors a new client secret on the app registration,
// expiring at end, as a sync would, and returns its key ID.
func (sc *summaryScene) addClientSecret(appID uuid.UUID, name string, end time.Time) uuid.UUID {
	sc.h.t.Helper()
	key := uuid.New()
	sc.h.exec(`INSERT INTO client_secrets (app_registration_id, key_id, display_name, end_at) VALUES ($1, $2, $3, $4)`,
		appID, key, name, end)
	return key
}

// orphan records the app registration's client secret with keyID as one
// Lookout found orphaned.
func (sc *summaryScene) orphan(appID, keyID uuid.UUID) {
	sc.h.t.Helper()
	sc.h.exec(`INSERT INTO orphaned_client_secrets (app_registration_id, organization_id, key_id) VALUES ($1, $2, $3)`,
		appID, sc.orgID, keyID)
}

// addBinding adds a Rotation binding of the app registration, with set
// (such as broken_at) now: what the counts read of it, without a client
// secret.
func (sc *summaryScene) addBinding(appID uuid.UUID, name, set string) {
	sc.h.t.Helper()
	sc.h.exec(`INSERT INTO rotation_bindings (organization_id, app_registration_id, vault_uri, key_vault_secret_name, `+set+`,
			lifetime_days, heads_up_offset_days, rotation_threshold_days, deletion_warning_offset_days, grace_period_days)
		VALUES ($1, $2, 'https://contoso-payments.vault.azure.net/', $3, now(), 180, 40, 30, 15, 0)`, sc.orgID, appID, name)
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
// in Entra or a connection's. Times compare as the master list's filters
// do, so each count matches the list it opens.
func TestAppRegistrationSummary(t *testing.T) {
	parallel(t)
	sc := newSummaryScene(t)
	o, h, now := sc.bindingsOrg, sc.h, sc.now
	payments := "teamId=" + o.payments.Id.String()
	build := o.build
	ci, ciNext := keyOf(t, build, "ci"), keyOf(t, build, "ci-next")
	payroll := o.payroll.ClientSecrets[0].KeyId

	// Dana is an Organization member on neither Team that claims anything
	// here, and reads both scopes as anyone does.
	// Four are managed: Payments' two, and the two Entra connections', by
	// self-rotation.
	org := sc.summary(o.dana, "")
	if org.AppRegistrations.Total != len(o.apps) || org.AppRegistrations.Unmanaged != len(o.apps)-4 || org.EntraTenants.Total != 2 ||
		org.RotationBindings != (api.RotationBindingCounts{Total: 1}) ||
		org.ClientSecrets.ExpiredUnmanaged != 0 || org.ClientSecrets.ExpiringUnmanaged != 0 || org.ClientSecrets.Orphaned != 0 ||
		org.ClientSecrets.Active != org.ClientSecrets.Total || org.ClientSecrets.UnmanagedActive != org.ClientSecrets.Total-1 {
		t.Fatalf("the Organization, before anything expires: %+v", org)
	}
	// Payments: HR Portal's current client secret, managed, and Build
	// Pipeline's two, unmanaged, so it's Partially managed, and the two
	// unmanaged ones are on one app registration. HR Portal's superseded
	// one isn't counted.
	want := api.AppRegistrationSummary{
		ClientSecrets:    api.ClientSecretCounts{Total: 3, Active: 3, UnmanagedActive: 2, Superseded: 1},
		AppRegistrations: api.AppRegistrationCounts{Total: 2, PartiallyManaged: 1, WithUnmanagedActive: 1, WithSuperseded: 1},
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

	// ci expired an hour ago, and however long ago doesn't matter; ci-next
	// expires exactly now, so it has expired too, as the master list's
	// hasExpiredClientSecrets has it; and Payroll API, which no Team
	// claims, has one that expires exactly 10 days on.
	sc.expire(build.Id, ci, now.Add(-time.Hour))
	sc.expire(build.Id, ciNext, now)
	sc.expire(o.payroll.Id, payroll, now.AddDate(0, 0, 10))
	want.ClientSecrets.ExpiredUnmanaged, want.AppRegistrations.WithExpiredUnmanaged = 2, 1
	// Expired ones are neither active nor unmanaged and active, so that one
	// stays a share of the other; total still has them. Nor do they make an
	// app registration Partially managed (D7), so Build Pipeline isn't now.
	want.ClientSecrets.Active, want.ClientSecrets.UnmanagedActive = 1, 0
	want.AppRegistrations.PartiallyManaged, want.AppRegistrations.WithUnmanagedActive = 0, 0
	if got := sc.summary(o.dana, payments); got != want {
		t.Errorf("Payments: %+v, want %+v", got, want)
	}
	got := sc.summary(o.dana, "")
	if c := got.ClientSecrets; c.ExpiredUnmanaged != 2 || c.ExpiringUnmanaged != 1 || c.UnmanagedActive != org.ClientSecrets.UnmanagedActive-2 ||
		c.Active != org.ClientSecrets.Active-2 || c.Total != org.ClientSecrets.Total ||
		got.AppRegistrations.WithExpiredUnmanaged != 1 || got.AppRegistrations.WithExpiringUnmanaged != 1 {
		t.Errorf("the Organization: %+v", got)
	}
	// The horizon is a parameter, and includes its end, as the master
	// list's expiringWithinDays does: Payroll API's, exactly 10 days on, is
	// in a 10-day horizon but not a 9-day one.
	for days, want := range map[int]int{9: 0, 10: 1, 30: 1} {
		if c := sc.summary(o.dana, fmt.Sprintf("expiringWithinDays=%d", days)).ClientSecrets; c.ExpiringUnmanaged != want {
			t.Errorf("expiring within %d days: %+v, want %d expiring", days, c, want)
		}
	}
	sc.expire(o.payroll.Id, payroll, now.AddDate(0, 0, 10).Add(time.Microsecond))
	if c := sc.summary(o.dana, "expiringWithinDays=10").ClientSecrets; c.ExpiringUnmanaged != 0 {
		t.Errorf("expiring within 10 days, a microsecond after: %+v", c)
	}
	sc.expire(o.payroll.Id, payroll, now.AddDate(0, 0, 10))

	// Managed and superseded client secrets are left out, expired or not:
	// Lookout rotates the one and cleans up the other.
	sc.expire(o.hr.Id, sc.hrCurrent, now.Add(-time.Minute))
	sc.expire(o.hr.Id, sc.hrSuperseded, now.Add(-time.Minute))
	want.ClientSecrets.Active, want.ClientSecrets.Superseded, want.AppRegistrations.WithSuperseded = 0, 0, 0
	if got := sc.summary(o.dana, payments); got != want {
		t.Errorf("Payments, with HR Portal's managed and superseded client secrets expired: %+v, want %+v", got, want)
	}

	// So are those of app registrations deleted in Entra, and of Entra
	// connections.
	export := o.export.ClientSecrets[0].KeyId
	sc.expire(o.export.Id, export, now.Add(-time.Minute))
	if c := sc.summary(o.dana, "").ClientSecrets; c.ExpiredUnmanaged != 3 {
		t.Fatalf("with Data Export's client secret expired: %+v", c)
	}
	h.exec(`UPDATE app_registrations SET deleted_in_entra_at = $2 WHERE id = $1`, o.export.Id, now)
	before := sc.summary(o.dana, "")
	if c := before.ClientSecrets; c.ExpiredUnmanaged != 2 || c.Total != org.ClientSecrets.Total-1 || before.AppRegistrations.Total != len(o.apps) {
		t.Errorf("with Data Export deleted in Entra: %+v", before)
	}
	conn := o.conn.ClientSecrets[0].KeyId
	sc.expire(o.conn.Id, conn, now.Add(-time.Minute))
	if got := sc.summary(o.dana, ""); got != before {
		t.Errorf("with the Entra connection's client secret expired: %+v, want %+v", got, before)
	}

	// An orphaned client secret isn't an expired one, though it has
	// expired: it's counted as orphaned, whatever the Orphan handling.
	// Under Delete, it's one Lookout couldn't delete. Orphans on Data
	// Export, deleted in Entra, and on the connection aren't counted.
	sc.expire(o.payroll.Id, payroll, now.Add(-time.Minute))
	sc.orphan(o.payroll.Id, payroll)
	sc.orphan(o.export.Id, export)
	sc.orphan(o.conn.Id, conn)
	for _, handling := range []api.OrphanHandlingHandling{api.Delete, api.ReportOnly} {
		h.setOrphanHandling(o.avery, handling)
		got = sc.summary(o.dana, "")
		if c := got.ClientSecrets; c.ExpiredUnmanaged != 2 || c.ExpiringUnmanaged != 0 || c.Orphaned != 1 || got.AppRegistrations.WithOrphaned != 1 {
			t.Errorf("with an orphaned client secret, under %s: %+v", handling, got)
		}
		if got := sc.summary(o.dana, payments); got != want {
			t.Errorf("Payments, with another Team's orphaned client secret, under %s: %+v, want %+v", handling, got, want)
		}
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
	parallel(t)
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
	parallel(t)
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

// summaryKinds is what s counts that a Digest's Needs attention lists, by
// the digest's kind of line, leaving out kinds it counts none of.
func summaryKinds(s api.AppRegistrationSummary) map[string]int {
	out := map[string]int{
		"expired": s.ClientSecrets.ExpiredUnmanaged, "expiring": s.ClientSecrets.ExpiringUnmanaged,
		"broken": s.RotationBindings.Broken, "failing": s.RotationBindings.Failing, "paused": s.RotationBindings.Paused,
		"orphaned": s.ClientSecrets.Orphaned,
	}
	maps.DeleteFunc(out, func(_ string, n int) bool { return n == 0 })
	return out
}

// TestSummaryCountsWhatTheDigestNeedsAttentionFor: the Overview's counts
// and the Digest's Needs attention and "Coming up" sections read one
// definition of what needs attention, so for the same app registrations,
// instant and horizon they agree, kind by kind, under either Orphan
// handling, and at the edges of the horizon too. Each count is also what
// the scene holds, so a definition that changes on both sides at once
// fails here too.
func TestSummaryCountsWhatTheDigestNeedsAttentionFor(t *testing.T) {
	parallel(t)
	sc := newSummaryScene(t)
	o, h, now := sc.bindingsOrg, sc.h, sc.now
	until := now.AddDate(0, 0, 30)

	// Something of every kind, and things that aren't.
	sc.expire(o.build.Id, keyOf(t, o.build, "ci"), now.Add(-time.Hour))                      // expired
	sc.expire(o.build.Id, keyOf(t, o.build, "ci-next"), now)                                 // expired, exactly now
	sc.expire(o.payroll.Id, o.payroll.ClientSecrets[0].KeyId, until.Add(-time.Hour))         // expiring
	sc.expire(o.payroll.Id, o.payroll.ClientSecrets[1].KeyId, until)                         // expiring, exactly at the horizon
	sc.addClientSecret(o.payroll.Id, "later", until.Add(time.Microsecond))                   // neither, just past it
	sc.expire(o.fabrOrders.Id, o.fabrOrders.ClientSecrets[0].KeyId, now.AddDate(0, 0, -400)) // expired, long ago
	sc.expire(o.hr.Id, sc.hrCurrent, now.Add(-time.Hour))                                    // managed
	sc.expire(o.hr.Id, sc.hrSuperseded, now.Add(-time.Hour))                                 // superseded
	conn := o.conn.ClientSecrets[0].KeyId
	sc.expire(o.conn.Id, conn, now.Add(-time.Hour)) // a connection's
	export := o.export.ClientSecrets[0].KeyId
	sc.expire(o.export.Id, export, now.Add(-time.Hour)) // deleted in Entra
	h.exec(`UPDATE app_registrations SET deleted_in_entra_at = $2 WHERE id = $1`, o.export.Id, now)
	// Orphans: Website's expiring and Build Pipeline's expired are neither
	// expiring nor expired, but orphaned; the connection's and Data
	// Export's aren't counted at all.
	website := o.website.ClientSecrets[0].KeyId
	sc.expire(o.website.Id, website, now.AddDate(0, 0, 5))
	sc.orphan(o.website.Id, website)
	sc.orphan(o.build.Id, sc.addClientSecret(o.build.Id, "orphan", now.Add(-time.Hour)))
	sc.orphan(o.conn.Id, conn)
	sc.orphan(o.export.Id, export)
	// HR Portal's binding is failing; Build Pipeline has a Broken one, and
	// Payroll API, which no Team claims, a paused one.
	h.exec(`UPDATE rotation_bindings SET failing_since = now() WHERE id = $1`, sc.binding.Id)
	sc.addBinding(o.build.Id, "build-pipeline-client-secret", "broken_at")
	sc.addBinding(o.payroll.Id, "payroll-api-client-secret", "paused_at")

	q := dbq.New(h.pool)
	for _, handling := range []api.OrphanHandlingHandling{api.Delete, api.ReportOnly} {
		h.setOrphanHandling(o.avery, handling)
		for _, scope := range []struct {
			name  string
			team  *uuid.UUID
			query string
			want  map[string]int
		}{
			{"the Organization", nil, "", map[string]int{"expired": 3, "expiring": 2, "broken": 1, "failing": 1, "paused": 1, "orphaned": 2}},
			{"Payments", &o.payments.Id, "teamId=" + o.payments.Id.String(), map[string]int{"expired": 2, "broken": 1, "failing": 1, "orphaned": 1}},
			{"Operations", &o.ops.Id, "teamId=" + o.ops.Id.String(), map[string]int{}},
		} {
			t.Run(string(handling)+"/"+scope.name, func(t *testing.T) {
				s := sc.summary(o.blake, scope.query)
				if got := summaryKinds(s); !mapsEqual(got, scope.want) {
					t.Errorf("the summary counts %v, want %v", got, scope.want)
				}
				rows, err := q.ListDigestAttention(t.Context(), dbq.ListDigestAttentionParams{
					OrganizationID: o.orgID, TeamID: scope.team, Now: now, Until: until, MaxRows: 1000,
					AttentionStates: entra.AttentionBindingStates(),
				})
				if err != nil {
					t.Fatal(err)
				}
				kinds := map[string]int{}
				for _, r := range rows {
					kinds[r.Kind]++
				}
				if got := summaryKinds(s); !mapsEqual(kinds, got) {
					t.Errorf("the digest needs attention for %v; the summary counts %v", kinds, got)
				}
				total, sum := 0, 0
				if len(rows) > 0 {
					total = int(rows[0].Total)
				}
				for _, n := range summaryKinds(s) {
					sum += n
				}
				if total != sum {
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
				if expiring != s.ClientSecrets.ExpiringUnmanaged {
					t.Errorf("the digest has %d unmanaged client secrets coming up, the summary %d expiring", expiring, s.ClientSecrets.ExpiringUnmanaged)
				}
			})
		}
	}
}
