package digest

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
)

// TestCountsHaveTones: every count a digest section shows has a pill tone
// of its own in the email, so a renamed count can't turn neutral unnoticed.
func TestCountsHaveTones(t *testing.T) {
	var labels []string
	for _, k := range sinceKinds {
		labels = append(labels, k.count)
	}
	for _, c := range upcomingCounts {
		labels = append(labels, c.count)
	}
	for _, l := range labels {
		if _, ok := notify.DigestCountTone(l); !ok {
			t.Errorf("the count %q has no pill tone: add it to notify's digestCountTones", l)
		}
	}
}

// TestOrphanKeys: a digest counts each orphaned client secret once, by
// its key ID within its app registration, found and left in Entra or
// deleted from it.
func TestOrphanKeys(t *testing.T) {
	raw, err := json.Marshal(notify.OrphanData{
		OrganizationName: "Contoso", AppRegistrationName: "Payroll API", TeamName: "Payments",
		KeyID: "5f0c1d2e-3a4b-4c5d-8e9f-0a1b2c3d4e5f", DisplayName: "Lookout: payroll 2026-11-14",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []notify.Kind{notify.KindOrphanReported, notify.KindOrphanDeleted} {
		app, disc, err := sinceKey(kind, raw)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if app != "Payroll API" || disc != "5f0c1d2e-3a4b-4c5d-8e9f-0a1b2c3d4e5f" {
			t.Errorf("%s: counted by %q and %q, want its app registration and key ID", kind, app, disc)
		}
	}
	if _, _, err := sinceKey(notify.KindHeadsUp, raw); err == nil {
		t.Error("a digest counts Heads-ups")
	}
}

// TestSinceLinks covers where "Since the last digest" links, for each
// count and to see everything: a Team digest's counts to the Team's
// Activity, and an Organization admin's to the audit log, each filtered to
// the count's action and exactly the period, whatever the reader's time
// zone; both to the master list for expiries, which the audit log doesn't
// record; a plain member's to the master list, filtered as closely as
// fits: expiries to app registrations with an expired client secret, and
// Broken and paused bindings to those with one in that state. A Team
// digest's link to see everything is its unfiltered Activity.
func TestSinceLinks(t *testing.T) {
	const base = "https://lookout.contoso.example"
	s := &Scheduler{baseURL: base}
	team := uuid.New()
	period := func(tg target) target {
		tg.periodStart = time.Date(2026, 11, 15, 20, 0, 0, 123456000, time.UTC)
		tg.periodEnd = time.Date(2026, 11, 16, 20, 0, 0, 0, time.FixedZone("JST", 9*3600)).Add(9 * time.Hour)
		return tg
	}
	const exactly = "since=2026-11-15T20%3A00%3A00.123Z&until=2026-11-16T20%3A00%3A00.000Z"
	teamDigest := period(target{orgSlug: "contoso", teamID: &team, teamName: "Payments"})
	admin := period(target{orgSlug: "contoso", admin: true})
	member := period(target{orgSlug: "contoso"})
	rotations, failures, expired, broken, paused := sinceKinds[0], sinceKinds[2], sinceKinds[3], sinceKinds[4], sinceKinds[5]
	activity := base + "/o/contoso/teams/" + team.String() + "?tab=activity"
	for _, c := range []struct {
		what string
		got  string
		want string
	}{
		{"a Team digest's rotations", s.sinceCountURL(teamDigest, rotations), activity + "&action=rotation_binding.rotated&" + exactly},
		{"a Team digest's rotation failures", s.sinceCountURL(teamDigest, failures), activity + "&action=rotation_binding.rotation_failed&" + exactly},
		{"a Team digest's expiries", s.sinceCountURL(teamDigest, expired),
			base + "/o/contoso/app-registrations?hasExpiredUnmanagedClientSecrets=true&sort=nextExpiry&teamId=" + team.String()},
		{"an admin's rotations", s.sinceCountURL(admin, rotations),
			base + "/o/contoso/audit?action=rotation_binding.rotated&" + exactly},
		{"an admin's expiries", s.sinceCountURL(admin, expired),
			base + "/o/contoso/app-registrations?hasExpiredUnmanagedClientSecrets=true&sort=nextExpiry"},
		{"a member's rotations", s.sinceCountURL(member, rotations),
			base + "/o/contoso/app-registrations?claimed=true&sort=nextExpiry"},
		{"a member's rotation failures", s.sinceCountURL(member, failures),
			base + "/o/contoso/app-registrations?claimed=true&sort=nextExpiry"},
		{"a member's Broken bindings", s.sinceCountURL(member, broken),
			base + "/o/contoso/app-registrations?bindingState=broken&sort=nextExpiry"},
		{"a member's bindings paused, deleted in Entra", s.sinceCountURL(member, paused),
			base + "/o/contoso/app-registrations?bindingState=paused&sort=nextExpiry"},
		{"a Team digest's Broken bindings", s.sinceCountURL(teamDigest, broken), activity + "&action=rotation_binding.broken&" + exactly},
	} {
		if c.got != c.want {
			t.Errorf("%s: links to %q, want %q", c.what, c.got, c.want)
		}
	}
	if got, label := s.sinceListURL(teamDigest, nil, nil, false); got != activity || label != "See the Payments Team’s Activity" {
		t.Errorf("a Team digest sees everything at %q, %q", got, label)
	}
	if got, label := s.sinceListURL(admin, nil, nil, false); got != base+"/o/contoso/audit?"+exactly || label != "See the audit log" {
		t.Errorf("an admin sees everything at %q, %q", got, label)
	}
	onlyExpired := []notify.DigestCount{{Label: expiredCount, Count: 2}}
	if got, _ := s.sinceListURL(member, onlyExpired, nil, true); got != base+"/o/contoso/app-registrations?hasExpiredUnmanagedClientSecrets=true&sort=nextExpiry" {
		t.Errorf("a member sees only expiries at %q", got)
	}
}

// TestPeriodFiltersCoverThePeriod: a link's period, to the millisecond,
// covers the digest's, to the microsecond, as an on-demand digest's is:
// since rounds down and until up, and an exact millisecond stays as it is.
func TestPeriodFiltersCoverThePeriod(t *testing.T) {
	tg := target{
		periodStart: time.Date(2026, 11, 16, 8, 0, 0, 123_456_000, time.UTC),
		periodEnd:   time.Date(2026, 11, 17, 9, 30, 15, 987_654_321, time.UTC),
	}
	v := periodFilters(tg, nil)
	if got, want := v.Get("since"), "2026-11-16T08:00:00.123Z"; got != want {
		t.Errorf("since %q, want %q", got, want)
	}
	if got, want := v.Get("until"), "2026-11-17T09:30:15.988Z"; got != want {
		t.Errorf("until %q, want %q", got, want)
	}
	tg.periodEnd = time.Date(2026, 11, 17, 9, 30, 0, 0, time.UTC)
	if got, want := periodFilters(tg, nil).Get("until"), "2026-11-17T09:30:00.000Z"; got != want {
		t.Errorf("until %q, want %q", got, want)
	}
}

// TestOrphanListURL covers where a plain member's "Since the last digest"
// links to see everything when it counts orphaned client secrets: to those
// with orphaned client secrets when that's all it counts, and never to
// managed app registrations when one is on a connection's app
// registration, which no Team claims.
func TestOrphanListURL(t *testing.T) {
	s := &Scheduler{baseURL: "https://lookout.contoso.example"}
	team := uuid.New()
	org := target{orgSlug: "contoso"}
	found := notify.DigestCount{Label: orphanedCount, Count: 1}
	rotated := notify.DigestCount{Label: "Rotations", Count: 1}
	for _, c := range []struct {
		what      string
		counts    []notify.DigestCount
		unclaimed bool
		want      string
	}{
		{"only orphans found", []notify.DigestCount{found}, true,
			"https://lookout.contoso.example/o/contoso/app-registrations?hasOrphanedClientSecrets=true&sort=nextExpiry"},
		{"an orphan on a connection's app registration, and a rotation", []notify.DigestCount{rotated, found}, true,
			"https://lookout.contoso.example/o/contoso/teams"},
		{"an orphan on a claimed app registration, and a rotation", []notify.DigestCount{rotated, found}, false,
			"https://lookout.contoso.example/o/contoso/app-registrations?claimed=true&sort=nextExpiry&teamId=" + team.String()},
	} {
		teams := map[uuid.UUID]bool{}
		if !c.unclaimed {
			teams[team] = true
		}
		if got, _ := s.sinceListURL(org, c.counts, teams, c.unclaimed); got != c.want {
			t.Errorf("%s: links to %q, want %q", c.what, got, c.want)
		}
	}
}

// TestConnectionOrphanSinceLinks: "Orphaned client secrets found" counts
// orphan_reported events, which include those on a connection's app
// registration, so a plain member's count and see-everything link open
// every app registration with an orphaned client secret, not only those
// Needs attention counts, which leave the connections out: one found on a
// connection would otherwise open an empty list.
func TestConnectionOrphanSinceLinks(t *testing.T) {
	s := &Scheduler{baseURL: "https://lookout.contoso.example"}
	member := target{orgSlug: "contoso"}
	const want = "https://lookout.contoso.example/o/contoso/app-registrations?hasOrphanedClientSecrets=true&sort=nextExpiry"
	var orphans sinceKind
	for _, k := range sinceKinds {
		if k.kind == notify.KindOrphanReported {
			orphans = k
		}
	}
	if got := s.sinceCountURL(member, orphans); got != want {
		t.Errorf("a member's orphaned client secrets found link to %q, want %q", got, want)
	}
	// Found only on the Entra connection's app registration, which no Team
	// claims.
	found := []notify.DigestCount{{Label: orphanedCount, Count: 1}}
	if got, _ := s.sinceListURL(member, found, map[uuid.UUID]bool{}, true); got != want {
		t.Errorf("a member sees a connection's orphan at %q, want %q", got, want)
	}
}

// TestConnectionItemWords: an Organization admin's digest names a
// connection's or a Registered vault's problem with the words the pages
// use: the pill's Failing, with the cause in a word where that tells one
// from another, and the Glossary's "can't sync" for Write mode
// Insufficient.
func TestConnectionItemWords(t *testing.T) {
	s := &Scheduler{}
	vault, conn := uuid.New(), uuid.New()
	unreachable, forbidden := string(azure.KeyVaultUnreachable), string(azure.KeyVaultForbidden)
	for _, c := range []struct {
		row  dbq.ListConnectionAttentionRow
		want string
	}{
		{dbq.ListConnectionAttentionRow{Connection: "entra", Name: "Contoso", Problem: "write_insufficient"}, "Can’t sync (Write mode Insufficient)"},
		{dbq.ListConnectionAttentionRow{Connection: "entra", Name: "Contoso", Problem: "sync_failed"}, "Sync failing"},
		{dbq.ListConnectionAttentionRow{Connection: "entra", Name: "Contoso", Problem: "check_failing"}, "No Key Vault token"},
		{dbq.ListConnectionAttentionRow{Name: "Payments production", Problem: "check_failing", RegisteredVaultID: &vault, CheckProblem: &unreachable}, "Failing (unreachable)"},
		{dbq.ListConnectionAttentionRow{Name: "Payments production", Problem: "check_failing", RegisteredVaultID: &vault, CheckProblem: &forbidden}, "Failing (lacks permissions)"},
		{dbq.ListConnectionAttentionRow{Name: "Vault writer", Problem: "check_failing", KeyVaultConnectionID: &conn}, "Failing"},
	} {
		if got := s.connectionItem(target{orgSlug: "contoso"}, c.row).What; got != c.want {
			t.Errorf("%s, %s: %q, want %q", c.row.Name, c.row.Problem, got, c.want)
		}
	}
}

// TestConnectionItemLinks: a connection's or a Registered vault's row opens
// its own page: an Entra connection's Entra tenant's, a Key Vault
// connection's and a Registered vault's own, and the Email page for the Mail
// connection, which lives there.
func TestConnectionItemLinks(t *testing.T) {
	s := &Scheduler{baseURL: "https://lookout.contoso.example"}
	tenant, vault, conn := uuid.New(), uuid.New(), uuid.New()
	org := "https://lookout.contoso.example/o/contoso"
	for _, c := range []struct {
		row  dbq.ListConnectionAttentionRow
		want string
	}{
		{dbq.ListConnectionAttentionRow{Connection: "entra", Name: "Contoso", TenantID: &tenant, Problem: "sync_failed"}, org + "/entra-tenants/" + tenant.String()},
		{dbq.ListConnectionAttentionRow{Connection: "entra", Name: "Contoso", TenantID: &tenant, Problem: "write_insufficient"}, org + "/entra-tenants/" + tenant.String()},
		{dbq.ListConnectionAttentionRow{Connection: "entra", Name: "Contoso", TenantID: &tenant, Problem: "self_rotation_failing"}, org + "/entra-tenants/" + tenant.String()},
		// Its Key Vault token, which the Entra tenant's page doesn't show: the
		// Key Vaults page shows the vaults it leaves out of reach.
		{dbq.ListConnectionAttentionRow{Connection: "entra", Name: "Contoso", TenantID: &tenant, Problem: "check_failing"}, org + "/key-vaults"},
		{dbq.ListConnectionAttentionRow{Connection: "mail", Name: "Lookout Mail", TenantID: &tenant, Problem: "client_secret_expired"}, org + "/email"},
		{dbq.ListConnectionAttentionRow{Connection: "key_vault", Name: "Vault writer", TenantID: &tenant, KeyVaultConnectionID: &conn, Problem: "check_failing"},
			org + "/key-vaults/connections/" + conn.String()},
		{dbq.ListConnectionAttentionRow{Connection: "vault", Name: "Payments production", RegisteredVaultID: &vault, Problem: "check_failing"},
			org + "/key-vaults/" + vault.String()},
	} {
		if got := s.connectionItem(target{orgSlug: "contoso"}, c.row).URL; got != c.want {
			t.Errorf("%s %s links to %s, want %s", c.row.Connection, c.row.Name, got, c.want)
		}
	}
}
