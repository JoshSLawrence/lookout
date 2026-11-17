package orphans_test

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/orphans"
)

// TestDisplayName covers the display name an attempt asks for: its base,
// and part of its own ID, so it names that one attempt, well within
// Entra's limit even with the longest Key Vault secret name.
func TestDisplayName(t *testing.T) {
	id := uuid.MustParse("3f9a1c2e-0000-4000-8000-000000000001")
	if got := orphans.DisplayName("Lookout: billing-api-client-secret 2026-11-16", id); got != "Lookout: billing-api-client-secret 2026-11-16 · 3f9a1c2e" {
		t.Errorf("DisplayName = %q", got)
	}
	long := orphans.DisplayName("Lookout: "+strings.Repeat("a", 127)+" 2026-11-16", uuid.New())
	if n := len([]rune(long)); n > 200 {
		t.Errorf("a display name for the longest Key Vault secret name has %d characters", n)
	}
}

// TestAttemptCreated covers which client secret an attempt created: the
// one with exactly the display name it asked for, about the expiry it
// asked for, or the one Lookout knows it created. A name and a time alone
// are never enough.
func TestAttemptCreated(t *testing.T) {
	asked := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	id := uuid.New()
	base := "Lookout: payroll-client-secret 2026-11-16"
	a := orphans.Attempt{ID: id, DisplayName: orphans.DisplayName(base, id), End: asked.AddDate(0, 6, 0), CreatedAt: asked}
	secret := func(name string, end time.Duration) azure.ClientSecret {
		start, e := asked.Add(time.Second), a.End.Add(end)
		return azure.ClientSecret{KeyID: uuid.New(), DisplayName: &name, Start: &start, End: &e}
	}
	for _, c := range []struct {
		what    string
		s       azure.ClientSecret
		created bool
	}{
		{"its display name and expiry", secret(a.DisplayName, 0), true},
		{"its expiry rounded by Graph", secret(a.DisplayName, 30*time.Minute), true},
		// Another deployment's, or another Organization's, at the same time.
		{"the same base name, started at the same moment", secret(base, 0), false},
		{"another attempt's display name", secret(orphans.DisplayName(base, uuid.New()), 0), false},
		{"another expiry", secret(a.DisplayName, 2*time.Hour), false},
	} {
		if got := a.Created(c.s); got != c.created {
			t.Errorf("%s: Created = %v, want %v", c.what, got, c.created)
		}
	}

	// Once Lookout knows the key ID, only that one.
	known := secret(a.DisplayName, 0)
	a.KeyID = &known.KeyID
	if !a.Created(known) || a.Created(secret(a.DisplayName, 0)) {
		t.Error("an attempt whose client secret Lookout knows matched another")
	}
}

// TestMatch covers Match: it leaves out the client secrets Lookout tracks
// and those other attempts created, and returns every candidate, so a
// finder acts only when there's exactly one.
func TestMatch(t *testing.T) {
	asked := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	id := uuid.New()
	a := orphans.Attempt{ID: id, DisplayName: orphans.DisplayName("Lookout: payroll-client-secret 2026-11-16", id), End: asked.AddDate(0, 6, 0), CreatedAt: asked}
	end := a.End
	mk := func() azure.ClientSecret {
		return azure.ClientSecret{KeyID: uuid.New(), DisplayName: &a.DisplayName, End: &end}
	}
	tracked, others, orphan, twin := mk(), mk(), mk(), mk()
	excluded := orphans.Excluded(a.ID, []uuid.UUID{tracked.KeyID}, []dbq.ListAttemptKeysRow{
		{ID: uuid.New(), KeyID: others.KeyID},
		// Its own known key isn't excluded from itself.
		{ID: a.ID, KeyID: orphan.KeyID},
	})
	if got := orphans.Match(a, []azure.ClientSecret{tracked, others, orphan}, excluded); len(got) != 1 || got[0].KeyID != orphan.KeyID {
		t.Errorf("Match = %v, want only the orphan", got)
	}
	if got := orphans.Match(a, []azure.ClientSecret{tracked, others}, excluded); len(got) != 0 {
		t.Errorf("matched a tracked client secret, or another attempt's: %v", got)
	}
	if got := orphans.Match(a, []azure.ClientSecret{orphan, twin}, excluded); len(got) != 2 {
		t.Errorf("Match of two with the same display name = %v, want both, so neither is acted on", got)
	}
}

// TestHandlingValid covers the two Orphan handlings.
func TestHandlingValid(t *testing.T) {
	for h, want := range map[orphans.Handling]bool{orphans.Delete: true, orphans.ReportOnly: true, "": false, "ignore": false} {
		if h.Valid() != want {
			t.Errorf("%q.Valid() = %v", h, !want)
		}
	}
}
