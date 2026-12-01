package bulk

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/ratelimit"
)

// WritesPerMinute is each Entra tenant's budget for bulk writes (§8.6, D28):
// at most this many in any minute, a quarter of the 1,200 a minute Entra
// allows one connection, leaving the rest to rotations, cleanups and
// self-rotation, which don't take from it.
const WritesPerMinute = 300

// BudgetBurst is how many writes a full budget holds: what may go at once
// after a quiet spell.
const BudgetBurst = 30

// Budget is the shape of each Entra tenant's bulk write budget. A token
// bucket lets through its burst and then its rate, so in any minute at most
// the burst and a minute's refill: the refill is what's left of
// WritesPerMinute after the burst, 270 a minute, one every 222 ms, so no
// minute has more than 300, whatever the rows, up to 300 writes each. A
// single row of more than 300 can't be split, so the minute it's taken in
// may have more than 300.
var Budget = ratelimit.Limit{Every: time.Minute / (WritesPerMinute - BudgetBurst), Burst: BudgetBurst}

// Estimate is about how long writes to one Entra tenant take at the pace
// of its bulk write budget, from empty: a full budget's burst goes at once,
// but an estimate shouldn't promise that the budget is full, so it counts
// every write at the budget's pace.
func Estimate(writes int) time.Duration {
	return time.Duration(writes) * Budget.Every
}

// takeBudget takes n writes from an Entra tenant's bulk write budget, in
// q's transaction, which holds the budget's row locked until it ends. If
// there aren't n, it takes none and returns how long until there will be,
// which is never 0. It goes by the clock at, or by Postgres's clock if at
// is zero.
func takeBudget(ctx context.Context, q *dbq.Queries, tenantID uuid.UUID, n int, at time.Time) (time.Duration, error) {
	cur, err := q.LockBulkWriteBudget(ctx, tenantID)
	if err != nil {
		return 0, fmt.Errorf("read the Entra tenant's bulk write budget: %w", err)
	}
	now := cur.Now
	if !at.IsZero() {
		now = at
	}
	next, ok, wait := ratelimit.Bucket{FullAt: cur.FullAt}.TakeN(Budget, n, now)
	if !ok {
		return wait, nil
	}
	if err := q.SetBulkWriteBudget(ctx, dbq.SetBulkWriteBudgetParams{EntraTenantID: tenantID, FullAt: next.FullAt}); err != nil {
		return 0, fmt.Errorf("take from the Entra tenant's bulk write budget: %w", err)
	}
	return 0, nil
}

// pauseBudget empties an Entra tenant's bulk write budget for wait, when
// Entra has throttled Lookout there and asked it to wait that long, so the
// rows of that tenant wait rather than each find out. Other tenants' rows go
// on. It goes by the clock at, or by Postgres's clock if at is zero.
func pauseBudget(ctx context.Context, q *dbq.Queries, tenantID uuid.UUID, at time.Time, wait time.Duration) error {
	p := dbq.PauseBulkWriteBudgetParams{
		EntraTenantID: tenantID, WaitSecs: wait.Seconds(), RefillSecs: (Budget.Every * time.Duration(Budget.Burst)).Seconds(),
	}
	if !at.IsZero() {
		p.At = &at
	}
	if err := q.PauseBulkWriteBudget(ctx, p); err != nil {
		return fmt.Errorf("pause the Entra tenant's bulk write budget: %w", err)
	}
	return nil
}
