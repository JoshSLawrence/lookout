package entra_test

import (
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
)

// takeRefresh takes one refresh from a refresh budget in a transaction of
// its own, as a refresh does, and returns how long to wait if it's spent.
func takeRefresh(t *testing.T, pool *pgxpool.Pool, limit entra.RefreshLimit, subject uuid.UUID) time.Duration {
	t.Helper()
	var wait time.Duration
	err := pgx.BeginFunc(t.Context(), pool, func(tx pgx.Tx) error {
		var err error
		wait, err = entra.TakeRefreshBudget(t.Context(), dbq.New(tx), limit, subject)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return wait
}

// passTime moves a refresh budget on by d, as if d had passed.
func passTime(t *testing.T, pool *pgxpool.Pool, limit entra.RefreshLimit, subject uuid.UUID, d time.Duration) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `UPDATE refresh_budgets SET full_at = full_at - make_interval(secs => $3)
		WHERE scope = $1 AND subject_id = $2`, string(limit), subject, d.Seconds()); err != nil {
		t.Fatal(err)
	}
}

var budgets = []struct {
	limit entra.RefreshLimit
	n     int
}{
	{entra.LimitEntraTenant, entra.RefreshesPerTenant},
	{entra.LimitAccount, entra.RefreshesPerAccount},
}

// TestRefreshBudgetHoldsAcrossAMinute covers what a fixed one-minute
// window got wrong: the whole budget spent at the end of one minute and
// again at the start of the next, about twice the budget within moments.
// A token bucket gives back one refresh every minute / budget, so moments
// later only that one more is allowed.
func TestRefreshBudgetHoldsAcrossAMinute(t *testing.T) {
	pool := dbtest.Pool(t)
	for _, b := range budgets {
		t.Run(string(b.limit), func(t *testing.T) {
			subject := uuid.New()
			every := time.Minute / time.Duration(b.n)
			for i := range b.n {
				if wait := takeRefresh(t, pool, b.limit, subject); wait != 0 {
					t.Fatalf("refresh %d of a full budget of %d was refused", i+1, b.n)
				}
			}
			if wait := takeRefresh(t, pool, b.limit, subject); wait == 0 {
				t.Fatalf("refresh %d was allowed", b.n+1)
			}

			// A minute boundary passes moments later: one refresh is back,
			// not the whole budget.
			passTime(t, pool, b.limit, subject, every)
			allowed := 0
			for range b.n {
				if takeRefresh(t, pool, b.limit, subject) == 0 {
					allowed++
				}
			}
			if allowed != 1 {
				t.Errorf("%s after a spent budget, %d refreshes were allowed, want 1", every, allowed)
			}

			// A whole minute on, the whole budget is back.
			passTime(t, pool, b.limit, subject, time.Minute)
			for i := range b.n {
				if wait := takeRefresh(t, pool, b.limit, subject); wait != 0 {
					t.Fatalf("a minute on, refresh %d was refused", i+1)
				}
			}
			if wait := takeRefresh(t, pool, b.limit, subject); wait == 0 {
				t.Fatalf("a minute on, refresh %d was allowed", b.n+1)
			}
		})
	}
}

// TestRefreshBudgetWait covers the wait a spent budget gives: how long
// until a refresh comes back, so a retry after it is allowed.
func TestRefreshBudgetWait(t *testing.T) {
	pool := dbtest.Pool(t)
	for _, b := range budgets {
		t.Run(string(b.limit), func(t *testing.T) {
			subject := uuid.New()
			every := time.Minute / time.Duration(b.n)
			for range b.n {
				takeRefresh(t, pool, b.limit, subject)
			}
			// Spent just now: a refresh is back in every, less the moments
			// the refreshes took.
			wait := takeRefresh(t, pool, b.limit, subject)
			if wait <= every-time.Second || wait > every {
				t.Errorf("wait = %s, want just under %s", wait, every)
			}
			// 1.5s from the next refresh coming back.
			if _, err := pool.Exec(t.Context(), `UPDATE refresh_budgets SET full_at = now() + make_interval(secs => $3)
				WHERE scope = $1 AND subject_id = $2`, string(b.limit), subject, (time.Minute - every + 1500*time.Millisecond).Seconds()); err != nil {
				t.Fatal(err)
			}
			wait = takeRefresh(t, pool, b.limit, subject)
			if wait <= 1400*time.Millisecond || wait > 1500*time.Millisecond {
				t.Errorf("wait = %s, want just under 1.5s", wait)
			}
			if got := (&entra.RefreshLimitedError{Limit: b.limit, RetryAfter: wait}).RetryAfterSeconds(); got != 2 {
				t.Errorf("Retry-After = %d, want 2: rounded up", got)
			}
			// After the wait, it's allowed.
			passTime(t, pool, b.limit, subject, wait)
			if wait := takeRefresh(t, pool, b.limit, subject); wait != 0 {
				t.Errorf("after the wait, the refresh was refused: wait %s", wait)
			}
		})
	}
}

// TestRefreshBudgetUnderConcurrency covers many refreshes at once, as from
// several API replicas: each budget hands out exactly its size.
func TestRefreshBudgetUnderConcurrency(t *testing.T) {
	pool := dbtest.Pool(t)
	for _, b := range budgets {
		t.Run(string(b.limit), func(t *testing.T) {
			subject := uuid.New()
			const tries = 50
			var (
				wg      sync.WaitGroup
				start   = make(chan struct{})
				mu      sync.Mutex
				allowed int
			)
			for range tries {
				wg.Go(func() {
					<-start
					var wait time.Duration
					err := pgx.BeginFunc(t.Context(), pool, func(tx pgx.Tx) error {
						var err error
						wait, err = entra.TakeRefreshBudget(t.Context(), dbq.New(tx), b.limit, subject)
						return err
					})
					if err != nil {
						t.Error(err)
						return
					}
					if wait == 0 {
						mu.Lock()
						allowed++
						mu.Unlock()
					}
				})
			}
			close(start)
			wg.Wait()
			if allowed != b.n {
				t.Errorf("%d of %d concurrent refreshes were allowed, want %d", allowed, tries, b.n)
			}
		})
	}
}

func TestRetryAfterSeconds(t *testing.T) {
	for _, tc := range []struct {
		wait time.Duration
		want int
	}{
		{0, 1},
		{time.Nanosecond, 1},
		{time.Second, 1},
		{time.Second + time.Microsecond, 2},
		{5500 * time.Millisecond, 6},
		{6 * time.Second, 6},
	} {
		if got := (&entra.RefreshLimitedError{RetryAfter: tc.wait}).RetryAfterSeconds(); got != tc.want {
			t.Errorf("RetryAfterSeconds(%s) = %d, want %d", tc.wait, got, tc.want)
		}
	}
}
