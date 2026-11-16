package worker

import (
	"context"
	"log/slog"
	"time"

	"github.com/riverqueue/river"

	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
)

// DropDeletedInterval is how often the worker drops app registrations
// deleted in Entra more than entra.DeletedRetention ago. One can outlive
// its retention by up to this long.
const DropDeletedInterval = time.Hour

// DropDeletedArgs are the (empty) arguments of the job that drops app
// registrations deleted in Entra long enough ago.
type DropDeletedArgs struct{}

// Kind implements river.JobArgs.
func (DropDeletedArgs) Kind() string { return "drop_deleted_app_registrations" }

// DropDeletedWorker drops app registrations deleted in Entra more than
// entra.DeletedRetention ago, with an audit entry for each.
type DropDeletedWorker struct {
	river.WorkerDefaults[DropDeletedArgs]
	Syncer *entra.Syncer
	Log    *slog.Logger
}

// Work implements river.Worker.
func (w *DropDeletedWorker) Work(ctx context.Context, _ *river.Job[DropDeletedArgs]) error {
	n, err := w.Syncer.DropDeleted(ctx)
	if err != nil {
		return err
	}
	if n > 0 {
		w.Log.InfoContext(ctx, "dropped app registrations deleted in Entra", "dropped", n, "after", entra.DeletedRetention)
	}
	return nil
}
