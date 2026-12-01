package bulk

import (
	"testing"
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/ratelimit"
)

// The phrase is the verb, the count and the noun, and matching it forgives
// capitals, extra spaces and the comma in a number, but not the words or
// the number (§7.3).
func TestConfirmPhrase(t *testing.T) {
	t.Parallel()
	for n, want := range map[int]string{
		2: "clean up 2 expired client secrets", 668: "clean up 668 expired client secrets",
		9112: "clean up 9,112 expired client secrets", 1234567: "clean up 1,234,567 expired client secrets",
	} {
		if got := confirmPhrase(CleanUpExpired, n, n); got != want {
			t.Errorf("confirmPhrase(%d) = %q, want %q", n, got, want)
		}
	}
	phrase := normalizePhrase("clean up 9,112 expired client secrets")
	for _, typed := range []string{"Clean Up 9112 Expired Client Secrets", "  clean up   9,112 expired client secrets ", "CLEAN UP 9,112 EXPIRED CLIENT SECRETS"} {
		if normalizePhrase(typed) != phrase {
			t.Errorf("%q doesn't match, want it to", typed)
		}
	}
	for _, typed := range []string{"", "clean up 9,113 expired client secrets", "clean up 9112 client secrets", "delete 9,112 expired client secrets"} {
		if normalizePhrase(typed) == phrase {
			t.Errorf("%q matches, want it refused", typed)
		}
	}
}

// The estimate is the writes at the budget's pace, 270 a minute: §8.6's
// examples, a little longer.
func TestEstimate(t *testing.T) {
	t.Parallel()
	for writes, want := range map[int]time.Duration{0: 0, 668: 148 * time.Second, 11300: 2511 * time.Second} {
		if got := Estimate(writes).Truncate(time.Second); got != want {
			t.Errorf("Estimate(%d) = %s, want %s", writes, got, want)
		}
	}
}

// No minute ever has more than 300 writes to one Entra tenant (D28), however
// fast they're asked for, from a full budget on.
func TestBudgetCapsEveryMinute(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	var b ratelimit.Bucket
	var taken []time.Time
	for now := start; now.Before(start.Add(5 * time.Minute)); now = now.Add(10 * time.Millisecond) {
		for {
			next, ok, _ := b.Take(Budget, now)
			if !ok {
				break
			}
			b = next
			taken = append(taken, now)
		}
	}
	most := 0
	for i, at := range taken {
		j := i
		for j < len(taken) && taken[j].Sub(at) < time.Minute {
			j++
		}
		most = max(most, j-i)
	}
	if most > WritesPerMinute {
		t.Errorf("%d writes in one minute, want at most %d", most, WritesPerMinute)
	}
	if most < WritesPerMinute-1 {
		t.Errorf("at most %d writes in a minute, want about %d: the budget is the most, not much less", most, WritesPerMinute)
	}
}

// A row whose work may pass is tried again after 1, 5, then 15 minutes.
func TestRetryWait(t *testing.T) {
	t.Parallel()
	for attempts, want := range map[int]time.Duration{0: time.Minute, 1: time.Minute, 2: 5 * time.Minute, 3: 15 * time.Minute, 9: 15 * time.Minute} {
		if got := retryWait(attempts); got != want {
			t.Errorf("retryWait(%d) = %s, want %s", attempts, got, want)
		}
	}
}
