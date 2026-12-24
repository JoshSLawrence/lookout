package bulk

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/claims"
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
// fast they're asked for, from a full budget on: rows of one write, of 5, of
// 50, more than a full budget holds, a mix, or many singles and then a large
// row just as the budget fills again. Rows of one reach the cap exactly.
func TestBudgetCapsEveryMinute(t *testing.T) {
	t.Parallel()
	singlesThen := func(singles, big int) []int {
		rows := make([]int, 0, singles+1)
		for range singles {
			rows = append(rows, 1)
		}
		return append(rows, big)
	}
	for _, c := range []struct {
		rows   []int
		repeat bool
		least  int
	}{
		{rows: []int{1}, repeat: true, least: WritesPerMinute - 1},
		{rows: []int{5}, repeat: true, least: WritesPerMinute - 50},
		// A row over the burst waits, from full, for the writes it's over
		// by: rows of 50 alone go at 50 every 70 writes' time, 193 a minute.
		{rows: []int{50}, repeat: true, least: 190},
		{rows: []int{50, 1, 1, 5}, repeat: true, least: 220},
		{rows: singlesThen(250, 50)}, {rows: singlesThen(260, 50)}, {rows: singlesThen(265, 50)},
		{rows: singlesThen(260, 40)}, {rows: singlesThen(250, 100)},
	} {
		start := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
		var b ratelimit.Bucket
		var taken []time.Time
		next := 0
		for now := start; now.Before(start.Add(5*time.Minute)) && (c.repeat || next < len(c.rows)); now = now.Add(10 * time.Millisecond) {
			for c.repeat || next < len(c.rows) {
				n := c.rows[next%len(c.rows)]
				after, ok, _ := b.TakeN(Budget, n, now)
				if !ok {
					break
				}
				b, next = after, next+1
				for range n {
					taken = append(taken, now)
				}
			}
		}
		if !c.repeat && next < len(c.rows) {
			t.Errorf("rows of %d: only %d taken in 5 minutes", len(c.rows), next)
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
			t.Errorf("rows of %d (%d, …, %d): %d writes in one minute, want at most %d", len(c.rows), c.rows[0], c.rows[len(c.rows)-1], most, WritesPerMinute)
		}
		if most < c.least {
			t.Errorf("rows of %v: at most %d writes in a minute, want at least %d: the budget is the most, not much less", c.rows, most, c.least)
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

// Reasons names every code a row can be skipped for: each one preparing
// writes, and each one a run writes, so the rows endpoint refuses no real
// one.
func TestReasonsAreEveryReasonWritten(t *testing.T) {
	t.Parallel()
	var written []string
	for _, m := range regexp.MustCompile(`THEN '([a-z_]+)'`).FindAllStringSubmatch(cleanUpExpiredItems+claimItems+requestItems+decideItems+teamMemberItems+memberItems+invitationItems+updateItems, -1) {
		if m[1] != "waiting" {
			written = append(written, m[1])
		}
	}
	run, err := os.ReadFile("run.go")
	if err != nil {
		t.Fatal(err)
	}
	members, err := os.ReadFile("members.go")
	if err != nil {
		t.Fatal(err)
	}
	updates, err := os.ReadFile("bindings.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range regexp.MustCompile(`reason: "([a-z_]+)"|StateSkipped, "([a-z_]+)"|skipped\("([a-z_]+)"\)`).FindAllStringSubmatch(string(run)+string(members)+string(updates), -1) {
		written = append(written, m[1]+m[2]+m[3])
	}
	if len(written) < 10 {
		t.Fatalf("found %d reasons written, want at least 10: %v", len(written), written)
	}
	for _, r := range written {
		if !slices.Contains(Reasons, r) {
			t.Errorf("reason %q is written to a row, but isn't in Reasons", r)
		}
	}
	for _, r := range Reasons {
		if !slices.Contains(written, r) {
			t.Errorf("Reasons has %q, which no row is given", r)
		}
	}
}

// A row skipped as a Team already claims its app registration names the
// Team when the error does, and is skipped all the same when it doesn't: a
// plain claims.ErrAlreadyClaimed isn't a failure (#451).
func TestAlreadyClaimed(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		err  error
		want string
	}{
		{&claims.ClaimedByError{Team: "Payments"}, "Already claimed by Payments."},
		{fmt.Errorf("claim: %w", &claims.ClaimedByError{Team: "Payments"}), "Already claimed by Payments."},
		{claims.ErrAlreadyClaimed, "Already claimed by another Team."},
		{fmt.Errorf("insert the claim: %w", claims.ErrAlreadyClaimed), "Already claimed by another Team."},
	} {
		got := alreadyClaimed(tc.err)
		if got.state != StateSkipped || got.reason != "already_claimed" || got.message != tc.want {
			t.Errorf("alreadyClaimed(%v) = %+v, want skipped, already_claimed, %q", tc.err, got, tc.want)
		}
	}
}
