package bulk

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// SweepInterval is how often the sweep runs. It's the purge of §8.3, more
// often than daily so that a prepared bulk action that was never started
// goes about PreparedFor after it was prepared, rather than up to a day
// later: each is one small DELETE.
const SweepInterval = 15 * time.Minute

// SweepArgs are the (empty) arguments of the periodic job that purges bulk
// actions and queues a job for any running one that has none.
type SweepArgs struct{}

// Kind implements river.JobArgs.
func (SweepArgs) Kind() string { return "sweep_bulk_actions" }

// SweepWorker deletes, with their rows, the bulk actions prepared more than
// PreparedFor ago and never started, and those that ended more than
// KeptFor ago; then queues a job for each running bulk action, which River
// adds only if it has none (RunArgs is unique), such as after its job ran
// out of attempts.
type SweepWorker struct {
	river.WorkerDefaults[SweepArgs]
	Queries *dbq.Queries
	Log     *slog.Logger
	// Now is the clock; tests replace it.
	Now func() time.Time
}

// Work implements river.Worker.
func (w *SweepWorker) Work(ctx context.Context, _ *river.Job[SweepArgs]) error {
	now := time.Now()
	if w.Now != nil {
		now = w.Now()
	}
	n, err := Purge(ctx, w.Queries, now)
	if err != nil {
		return err
	}
	if n > 0 {
		w.Log.InfoContext(ctx, "purged bulk actions", "deleted", n)
	}
	ids, err := w.Queries.ListRunningBulkActionIDs(ctx)
	if err != nil {
		return fmt.Errorf("list the running bulk actions: %w", err)
	}
	client := river.ClientFromContext[pgx.Tx](ctx)
	for _, id := range ids {
		if _, err := client.Insert(ctx, RunArgs{BulkActionID: id}, nil); err != nil {
			return fmt.Errorf("queue a running bulk action's job: %w", err)
		}
	}
	return nil
}

// Purge deletes, with their rows, the bulk actions prepared before
// PreparedFor ago and never started, and those that ended before KeptFor
// ago, and returns how many.
func Purge(ctx context.Context, q *dbq.Queries, now time.Time) (int64, error) {
	n, err := q.PurgeBulkActions(ctx, dbq.PurgeBulkActionsParams{PreparedBefore: now.Add(-PreparedFor), EndedBefore: now.Add(-KeptFor)})
	if err != nil {
		return 0, fmt.Errorf("purge bulk actions: %w", err)
	}
	return n, nil
}
