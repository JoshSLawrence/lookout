package orphans_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/orphans"
)

// TestAttemptCreated covers which client secret an attempt created: the
// display name and expiry it asked for, started within moments of it, or
// the one Lookout knows it created. Nothing else, whatever its name.
func TestAttemptCreated(t *testing.T) {
	asked := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	name := "Lookout: payroll-client-secret 2026-11-16"
	a := orphans.Attempt{ID: uuid.New(), DisplayName: name, End: asked.AddDate(0, 6, 0), CreatedAt: asked}
	secret := func(name string, started time.Duration, end time.Duration) azure.ClientSecret {
		start, e := asked.Add(started), a.End.Add(end)
		return azure.ClientSecret{KeyID: uuid.New(), DisplayName: &name, Start: &start, End: &e}
	}
	noStart := secret(name, 0, 0)
	noStart.Start = nil
	for _, c := range []struct {
		what    string
		s       azure.ClientSecret
		created bool
	}{
		{"its name and expiry, started as it asked", secret(name, time.Second, 0), true},
		{"its expiry rounded by Graph", secret(name, time.Second, 30*time.Minute), true},
		{"started a little before, by another clock", secret(name, -4*time.Minute, 0), true},
		{"another name", secret("Lookout: other 2026-11-16", time.Second, 0), false},
		{"another expiry", secret(name, time.Second, 2*time.Hour), false},
		// Another deployment's, or a person's, named the same way.
		{"started an hour after it asked", secret(name, time.Hour, 0), false},
		{"started a day before it asked", secret(name, -24*time.Hour, 0), false},
		{"with no start", noStart, false},
	} {
		if got := a.Created(c.s); got != c.created {
			t.Errorf("%s: Created = %v, want %v", c.what, got, c.created)
		}
	}

	// Once Lookout knows the key ID, only that one.
	known := secret(name, time.Second, 0)
	a.KeyID = &known.KeyID
	if !a.Created(known) || a.Created(secret(name, time.Second, 0)) {
		t.Error("an attempt whose client secret Lookout knows matched another")
	}
}

// TestMatchExcludes covers Match leaving out the client secrets Lookout
// tracks and those other attempts created.
func TestMatchExcludes(t *testing.T) {
	asked := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	name := "Lookout: payroll-client-secret 2026-11-16"
	a := orphans.Attempt{ID: uuid.New(), DisplayName: name, End: asked.AddDate(0, 6, 0), CreatedAt: asked}
	start, end := asked.Add(time.Second), a.End
	mk := func() azure.ClientSecret {
		return azure.ClientSecret{KeyID: uuid.New(), DisplayName: &name, Start: &start, End: &end}
	}
	tracked, others, orphan := mk(), mk(), mk()
	excluded := orphans.Excluded(a.ID, []uuid.UUID{tracked.KeyID}, []dbq.ListAttemptKeysRow{
		{ID: uuid.New(), KeyID: others.KeyID},
		// Its own known key isn't excluded from itself.
		{ID: a.ID, KeyID: orphan.KeyID},
	})
	got, ok := orphans.Match(a, []azure.ClientSecret{tracked, others, orphan}, excluded)
	if !ok || got.KeyID != orphan.KeyID {
		t.Errorf("Match = %v, %v; want the orphan", got.KeyID, ok)
	}
	if _, ok := orphans.Match(a, []azure.ClientSecret{tracked, others}, excluded); ok {
		t.Error("matched a tracked client secret, or another attempt's")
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
