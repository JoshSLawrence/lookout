package digest

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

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

// TestOrphanItems covers how a digest lists orphaned client secrets: found
// and left in Entra, or deleted from it, each once by key ID, saying which
// and what to do.
func TestOrphanItems(t *testing.T) {
	raw, err := json.Marshal(notify.OrphanData{
		OrganizationName: "Contoso", AppRegistrationName: "Payroll API", TeamName: "Payments",
		KeyID: "5f0c1d2e-3a4b-4c5d-8e9f-0a1b2c3d4e5f", DisplayName: "Lookout: payroll 2026-11-14",
	})
	if err != nil {
		t.Fatal(err)
	}
	for kind, want := range map[notify.Kind]struct{ what, says string }{
		notify.KindOrphanReported: {"Orphaned client secret", "still in Entra: delete it there"},
		notify.KindOrphanDeleted:  {"Orphan deleted", "Deleted the orphaned client secret"},
	} {
		disc, item, err := sinceItem(kind, raw)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if item.What != want.what || item.AppRegistrationName != "Payroll API" || item.TeamName != "Payments" ||
			!strings.Contains(item.Detail, want.says) || !strings.Contains(item.Detail, "Lookout: payroll 2026-11-14 (key ID 5f0c1d2e-3a4b-4c5d-8e9f-0a1b2c3d4e5f)") {
			t.Errorf("%s: %+v", kind, item)
		}
		if !strings.HasSuffix(disc, "|5f0c1d2e-3a4b-4c5d-8e9f-0a1b2c3d4e5f") {
			t.Errorf("%s: an item is told apart by %q, not its key ID", kind, disc)
		}
	}
}

// TestOrphanListURL covers where "Since the last digest" links when it
// lists orphaned client secrets: to those with orphaned client secrets when
// that's all it lists, and never to managed app registrations when one is
// on a connection's app registration, which no Team claims.
func TestOrphanListURL(t *testing.T) {
	s := &Scheduler{baseURL: "https://lookout.contoso.example"}
	team := uuid.New()
	org := target{orgSlug: "contoso", admin: true}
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
			"https://lookout.contoso.example/o/contoso/audit"},
		{"an orphan on a claimed app registration, and a rotation", []notify.DigestCount{rotated, found}, false,
			"https://lookout.contoso.example/o/contoso/app-registrations?managed=true&sort=nextExpiry&teamId=" + team.String()},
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
