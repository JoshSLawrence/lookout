package bulk

import (
	"testing"
	"time"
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

// The estimate is the writes at 300 a minute: §8.6's examples.
func TestEstimate(t *testing.T) {
	t.Parallel()
	for writes, want := range map[int]time.Duration{0: 0, 668: 133600 * time.Millisecond, 11300: 2260 * time.Second, 54000: 3 * time.Hour} {
		if got := Estimate(writes); got != want {
			t.Errorf("Estimate(%d) = %s, want %s", writes, got, want)
		}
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
