package worker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rescue"
)

// ScheduleEntraSyncsInterval is how often the worker looks for Entra
// tenants due a sync. An Entra tenant's sync can start up to this long
// after its Organization's sync interval has passed.
const ScheduleEntraSyncsInterval = 10 * time.Second

// EntraSyncTimeout bounds one sync of an Entra tenant.
const EntraSyncTimeout = entra.SyncTimeout

// ScheduleEntraSyncsArgs are the (empty) arguments of the periodic job that
// queues a sync of each Entra tenant that's due one.
type ScheduleEntraSyncsArgs struct{}

// Kind implements river.JobArgs.
func (ScheduleEntraSyncsArgs) Kind() string { return "schedule_entra_syncs" }

// ScheduleEntraSyncsWorker queues a SyncEntraTenant job for each Entra
// tenant due a sync, and updates the sync lag metric.
type ScheduleEntraSyncsWorker struct {
	river.WorkerDefaults[ScheduleEntraSyncsArgs]
	Syncer *entra.Syncer
	Log    *slog.Logger
}

// Work implements river.Worker.
func (w *ScheduleEntraSyncsWorker) Work(ctx context.Context, _ *river.Job[ScheduleEntraSyncsArgs]) error {
	if err := w.Syncer.UpdateLag(ctx); err != nil {
		w.Log.WarnContext(ctx, "couldn't update the sync lag metric", "error", err)
	}
	due, err := w.Syncer.DueTenants(ctx)
	if err != nil {
		return err
	}
	if len(due) == 0 {
		return nil
	}
	params := make([]river.InsertManyParams, len(due))
	for i, id := range due {
		params[i] = river.InsertManyParams{Args: SyncEntraTenantArgs{TenantID: id}}
	}
	// A tenant whose sync is still queued or running is skipped: the job is
	// unique per tenant until it finishes.
	if _, err := river.ClientFromContext[pgx.Tx](ctx).InsertMany(ctx, params); err != nil {
		return fmt.Errorf("queue Entra tenant syncs: %w", err)
	}
	return nil
}

// SyncEntraTenantArgs are the arguments of the job that syncs one Entra
// tenant.
type SyncEntraTenantArgs struct {
	TenantID uuid.UUID `json:"tenant_id"`
}

// Kind implements river.JobArgs.
func (SyncEntraTenantArgs) Kind() string { return "sync_entra_tenant" }

// InsertOpts implements river.JobArgsWithInsertOpts. There's at most one
// sync of an Entra tenant queued or running at a time. It isn't retried:
// the next one is scheduled when its interval comes round.
func (SyncEntraTenantArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		MaxAttempts: 1,
		UniqueOpts: river.UniqueOpts{
			ByArgs: true,
			ByState: []rivertype.JobState{
				rivertype.JobStateAvailable,
				rivertype.JobStatePending,
				rivertype.JobStateRunning,
				rivertype.JobStateRetryable,
				rivertype.JobStateScheduled,
			},
		},
	}
}

// SyncEntraTenantWorker syncs one Entra tenant.
type SyncEntraTenantWorker struct {
	river.WorkerDefaults[SyncEntraTenantArgs]
	Syncer *entra.Syncer
	Log    *slog.Logger
}

// Timeout implements river.Worker. A sync that runs out of time still records
// that, for up to its syncer's RecordingTimeout, so its job outlasts it by as
// long, and rescue.Margin, and River doesn't rescue it as it records
// (RescueStuckJobsAfter).
func (w *SyncEntraTenantWorker) Timeout(*river.Job[SyncEntraTenantArgs]) time.Duration {
	return EntraSyncTimeout + w.Syncer.RecordingTimeout() + rescue.Margin
}

// Work implements river.Worker. A failed sync is recorded on the Entra
// tenant, where Organization admins see it, so it isn't a failed job. One
// stopped as the worker stops records nothing (entra.ErrSyncStopped), and
// returns its context's error, so that River gives the job to the next worker,
// without counting its only attempt (SoftStopTimeout). One that failed, and
// recorded that, before the stop came is done, like any other.
func (w *SyncEntraTenantWorker) Work(ctx context.Context, job *river.Job[SyncEntraTenantArgs]) error {
	ctx, cancel := context.WithTimeout(ctx, EntraSyncTimeout)
	defer cancel()
	res, err := w.Syncer.Sync(ctx, job.Args.TenantID)
	if errors.Is(err, entra.ErrSyncStopped) {
		w.Log.InfoContext(ctx, "Entra tenant sync stopped as the worker stops: the next worker syncs it", "tenant_id", job.Args.TenantID, "kind", res.Kind, "error", err)
		return fmt.Errorf("sync Entra tenant %s: %w", job.Args.TenantID, ctx.Err())
	}
	if err != nil {
		w.Log.WarnContext(ctx, "Entra tenant sync failed", "tenant_id", job.Args.TenantID, "kind", res.Kind, "error", err)
		return nil
	}
	w.Log.DebugContext(ctx, "synced Entra tenant", "tenant_id", job.Args.TenantID, "kind", res.Kind,
		"upserted", res.Upserted, "deleted", res.Deleted)
	return nil
}
