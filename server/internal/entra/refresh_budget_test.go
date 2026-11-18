package entra_test

import (
	"context"
	"errors"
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
	return takeRefreshAt(t, pool, limit, subject, time.Time{})
}

// takeRefreshAt is takeRefresh by the clock at, or by Postgres's clock if
// at is zero.
func takeRefreshAt(t *testing.T, pool *pgxpool.Pool, limit entra.RefreshLimit, subject uuid.UUID, at time.Time) time.Duration {
	t.Helper()
	var wait time.Duration
	err := pgx.BeginFunc(t.Context(), pool, func(tx pgx.Tx) error {
		var err error
		wait, err = entra.TakeRefreshBudgetAt(t.Context(), dbq.New(tx), limit, subject, at)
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

// fixedClock is a clock for tests whose counts and waits mustn't depend on
// how long the test takes, as a slow run would give refreshes back partway
// through. It's a minute past
// Postgres's clock, so budgets the test creates, which start full by
// Postgres's clock, are full by it too.
func fixedClock(t *testing.T, pool *pgxpool.Pool) time.Time {
	t.Helper()
	var now time.Time
	if err := pool.QueryRow(t.Context(), `SELECT clock_timestamp()`).Scan(&now); err != nil {
		t.Fatal(err)
	}
	return now.Add(time.Minute)
}

// lacks is how long a refresh budget is short of full at the clock at,
// which is a refresh for every minute / budget.
func lacks(t *testing.T, pool *pgxpool.Pool, limit entra.RefreshLimit, subject uuid.UUID, at time.Time) time.Duration {
	t.Helper()
	var fullAt time.Time
	err := pool.QueryRow(t.Context(), `SELECT full_at FROM refresh_budgets WHERE scope = $1 AND subject_id = $2`,
		string(limit), subject).Scan(&fullAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return max(fullAt.Sub(at), 0)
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
			at := fixedClock(t, pool)
			every := time.Minute / time.Duration(b.n)
			for i := range b.n {
				if wait := takeRefreshAt(t, pool, b.limit, subject, at); wait != 0 {
					t.Fatalf("refresh %d of a full budget of %d was refused", i+1, b.n)
				}
			}
			// Spent just now: a refresh is back in every.
			wait := takeRefreshAt(t, pool, b.limit, subject, at)
			if wait != every {
				t.Errorf("wait = %s, want %s", wait, every)
			}
			// 1.5s from the next refresh coming back.
			if _, err := pool.Exec(t.Context(), `UPDATE refresh_budgets SET full_at = $3
				WHERE scope = $1 AND subject_id = $2`, string(b.limit), subject, at.Add(time.Minute-every+1500*time.Millisecond)); err != nil {
				t.Fatal(err)
			}
			wait = takeRefreshAt(t, pool, b.limit, subject, at)
			if wait != 1500*time.Millisecond {
				t.Errorf("wait = %s, want 1.5s", wait)
			}
			if got := (&entra.RefreshLimitedError{Limit: b.limit, RetryAfter: wait}).RetryAfterSeconds(); got != 2 {
				t.Errorf("Retry-After = %d, want 2: rounded up", got)
			}
			// Just before the wait is up, it's still refused; after it,
			// it's allowed.
			if wait := takeRefreshAt(t, pool, b.limit, subject, at.Add(1500*time.Millisecond-time.Microsecond)); wait != time.Microsecond {
				t.Errorf("a microsecond before the wait was up, wait = %s, want 1µs", wait)
			}
			if wait := takeRefreshAt(t, pool, b.limit, subject, at.Add(1500*time.Millisecond)); wait != 0 {
				t.Errorf("after the wait, the refresh was refused: wait %s", wait)
			}
		})
	}
}

// TestRefreshBudgetReadsTheClockOnceLocked covers a refresh whose
// transaction began before the refreshes that took from the budget ahead of
// it, as when it waits on the budget's lock: it's judged by the clock once
// it holds the lock, not as of when its transaction began, so it gets the
// budget's last refresh rather than being refused one the budget has.
func TestRefreshBudgetReadsTheClockOnceLocked(t *testing.T) {
	pool := dbtest.Pool(t)
	for _, b := range budgets {
		t.Run(string(b.limit), func(t *testing.T) {
			subject := uuid.New()
			// The early refresh runs in another process: its transaction
			// stays open while this one's pool takes the others.
			early, err := dbtest.OtherProcess(t, pool).Begin(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = early.Rollback(context.Background()) }()
			for i := range b.n - 1 {
				if wait := takeRefresh(t, pool, b.limit, subject); wait != 0 {
					t.Fatalf("refresh %d of a full budget of %d was refused", i+1, b.n)
				}
			}
			wait, err := entra.TakeRefreshBudget(t.Context(), dbq.New(early), b.limit, subject)
			if err != nil {
				t.Fatal(err)
			}
			if wait != 0 {
				t.Errorf("refresh %d of a full budget of %d, in a transaction begun before the others, was refused: wait %s",
					b.n, b.n, wait)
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
			at := fixedClock(t, pool)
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
						wait, err = entra.TakeRefreshBudgetAt(t.Context(), dbq.New(tx), b.limit, subject, at)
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

// TestTenantAndAccountBudgetsUnderConcurrency covers many refreshes at
// once by several Accounts in one Entra tenant, each taking from both
// budgets in one transaction, as a refresh does: the tenant's budget caps
// them all, each Account's caps its own, and a refresh one budget refuses
// takes nothing from the other.
func TestTenantAndAccountBudgetsUnderConcurrency(t *testing.T) {
	pool := dbtest.Pool(t)
	at := fixedClock(t, pool)
	tenant := uuid.New()
	accounts := make([]uuid.UUID, 4)
	for i := range accounts {
		accounts[i] = uuid.New()
	}
	// 4 Accounts × 15 tries: each Account's budget would allow 40, but the
	// tenant's allows 30.
	const triesEach = 15
	var (
		wg      sync.WaitGroup
		start   = make(chan struct{})
		mu      sync.Mutex
		allowed = map[uuid.UUID]int{}
		total   int
	)
	for _, account := range accounts {
		for range triesEach {
			wg.Go(func() {
				<-start
				err := pgx.BeginFunc(t.Context(), pool, func(tx pgx.Tx) error {
					return entra.TakeRefreshBudgetsAt(t.Context(), dbq.New(tx), tenant, account, at)
				})
				if _, ok := errors.AsType[*entra.RefreshLimitedError](err); ok {
					return
				}
				if err != nil {
					t.Error(err)
					return
				}
				mu.Lock()
				allowed[account]++
				total++
				mu.Unlock()
			})
		}
	}
	close(start)
	wg.Wait()
	if total != entra.RefreshesPerTenant {
		t.Errorf("%d concurrent refreshes were allowed, want the Entra tenant's %d", total, entra.RefreshesPerTenant)
	}
	for _, account := range accounts {
		if allowed[account] > entra.RefreshesPerAccount {
			t.Errorf("an Account had %d refreshes, over its %d", allowed[account], entra.RefreshesPerAccount)
		}
	}
	// What each budget lacks is exactly what was allowed: refused refreshes
	// took nothing.
	everyTenant := time.Minute / entra.RefreshesPerTenant
	if got, want := lacks(t, pool, entra.LimitEntraTenant, tenant, at), time.Duration(total)*everyTenant; got != want {
		t.Errorf("the Entra tenant's budget lacks %s, %.2f refreshes, want %d", got, got.Seconds()/everyTenant.Seconds(), total)
	}
	everyAccount := time.Minute / entra.RefreshesPerAccount
	for _, account := range accounts {
		if got, want := lacks(t, pool, entra.LimitAccount, account, at), time.Duration(allowed[account])*everyAccount; got != want {
			t.Errorf("an Account's budget lacks %s, %.2f refreshes, want the %d it was allowed",
				got, got.Seconds()/everyAccount.Seconds(), allowed[account])
		}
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
