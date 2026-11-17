package orphans_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/orphans"
)

// TestLookoutName covers which display names follow Lookout's naming
// pattern: a Rotation binding's and a self-rotation's, and nothing else.
func TestLookoutName(t *testing.T) {
	for name, want := range map[string]bool{
		"Lookout: payroll-client-secret 2026-11-14": true,
		"Lookout: self-rotation 2026-11-14":         true,
		"Lookout: payroll 2026-11-14 extra":         false,
		"lookout: payroll 2026-11-14":               false,
		"Lookout: two words 2026-11-14":             false,
		"Lookout: payroll 14 November 2026":         false,
		"Lookout connection":                        false,
	} {
		if got := orphans.LookoutName(&name); got != want {
			t.Errorf("LookoutName(%q) = %v, want %v", name, got, want)
		}
	}
	if orphans.LookoutName(nil) {
		t.Error("a client secret with no display name is Lookout's")
	}
}

// TestOrphaned covers which client secrets the sweep counts as orphaned:
// Lookout's by name, untracked, more than an hour old, and not older than
// the app registration's Rotation bindings.
func TestOrphaned(t *testing.T) {
	now := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	bound := now.Add(-72 * time.Hour)
	name, other := "Lookout: payroll-client-secret 2026-11-16", "payroll-manual"
	secret := func(name string, startedAgo time.Duration) azure.ClientSecret {
		start := now.Add(-startedAgo)
		return azure.ClientSecret{KeyID: uuid.New(), DisplayName: &name, Start: &start}
	}
	tracked := secret(name, 2*time.Hour)
	noStart := secret(name, 2*time.Hour)
	noStart.Start = nil
	for _, c := range []struct {
		what   string
		s      azure.ClientSecret
		bound  time.Time
		orphan bool
	}{
		{"Lookout's, untracked, two hours old", secret(name, 2*time.Hour), bound, true},
		{"just over an hour old", secret(name, 61*time.Minute), bound, true},
		{"just under an hour old", secret(name, 59*time.Minute), bound, false},
		{"tracked", tracked, bound, false},
		{"named otherwise", secret(other, 2*time.Hour), bound, false},
		{"with no start", noStart, bound, false},
		{"older than the app registration's Rotation bindings", secret(name, 80*time.Hour), bound, false},
		{"on a connection's app registration, with no Rotation binding", secret(name, 80*time.Hour), time.Unix(0, 0), true},
		{"started just before the binding, within clock skew", secret(name, 72*time.Hour+time.Minute), bound, true},
	} {
		if got := orphans.Orphaned(c.s, []uuid.UUID{tracked.KeyID}, c.bound, now); got != c.orphan {
			t.Errorf("%s: Orphaned = %v, want %v", c.what, got, c.orphan)
		}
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
