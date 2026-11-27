package bindings

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rescue"
)

// RereadTimeout bounds one re-read of an Entra tenant's client secrets. It's
// the cleanup run's interval, so a re-read never outlasts the run that
// queues the next one.
const RereadTimeout = ScheduleCleanupsInterval

// RereadArgs are the arguments of the job that re-reads, live from Graph,
// the client secrets of one Entra tenant's app registrations that have a
// Rotation binding, and sweeps the Entra tenant for orphaned client
// secrets: only the Entra tenant's ID.
type RereadArgs struct {
	TenantID uuid.UUID `json:"tenantId"`
}

// Kind implements river.JobArgs.
func (RereadArgs) Kind() string { return "reread_client_secrets" }

// InsertOpts implements river.JobArgsWithInsertOpts. There's at most one
// re-read of an Entra tenant queued or running at a time. It isn't retried:
// the next cleanup run queues another.
func (RereadArgs) InsertOpts() river.InsertOpts {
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

// RereadWorker is the River worker for RereadArgs.
type RereadWorker struct {
	river.WorkerDefaults[RereadArgs]
	Syncer  *entra.Syncer
	Rotator *Rotator
	Log     *slog.Logger
}

// Timeout implements river.Worker: RereadTimeout, and rescue.Margin, so that
// River doesn't rescue a re-read that's still running
// (worker.RescueStuckJobsAfter). Nothing a re-read does goes on after its
// deadline.
func (w *RereadWorker) Timeout(*river.Job[RereadArgs]) time.Duration {
	return RereadTimeout + rescue.Margin
}

// Work implements river.Worker.
func (w *RereadWorker) Work(ctx context.Context, job *river.Job[RereadArgs]) error {
	ctx, cancel := context.WithTimeout(ctx, RereadTimeout)
	defer cancel()
	return Reread(ctx, w.Syncer, w.Rotator, w.Log, job.Args.TenantID)
}

// Reread re-reads the client secrets of the Entra tenant's app
// registrations that have a Rotation binding (entra.Syncer.RereadClientSecrets),
// and then reconciles the tenant's bindings with the mirror, as a sync
// does, so that one whose current client secret has gone from Entra is
// marked broken, and its recipients hear, within a cleanup run, even when
// delta sync never reports the deletion. Each Broken binding is announced
// once, however many syncs and re-reads reconcile it. It reconciles even
// when the re-read stopped part way, since what it did write still counts.
//
// It then sweeps the Entra tenant for orphaned client secrets
// (Rotator.SweepOrphans), from what the re-read read, so the sweep reads
// Graph again only for the other app registrations with an attempt that
// never resolved, such as a connection's own.
func Reread(ctx context.Context, syncer *entra.Syncer, rotator *Rotator, log *slog.Logger, tenantID uuid.UUID) error {
	res, rereadErr := syncer.RereadClientSecrets(ctx, tenantID)
	if rereadErr != nil {
		log.WarnContext(ctx, "couldn't re-read all of an Entra tenant's client secrets", "tenant_id", tenantID, "error", rereadErr)
	}
	log.DebugContext(ctx, "re-read client secrets", "tenant_id", tenantID,
		"read", res.Read, "failed", res.Failed, "not_found", res.NotFound, "removed", res.Removed, "sync_busy", res.SyncBusy)
	if err := rotator.Reconcile(ctx, tenantID); err != nil {
		return errors.Join(rereadErr, fmt.Errorf("reconcile after re-reading: %w", err))
	}
	swept, err := rotator.SweepOrphans(ctx, tenantID, res.Live)
	if err != nil {
		return errors.Join(rereadErr, fmt.Errorf("sweep for orphaned client secrets: %w", err))
	}
	log.DebugContext(ctx, "swept for orphaned client secrets", "tenant_id", tenantID,
		"deleted", swept.Deleted, "reported", swept.Reported, "ambiguous", swept.Ambiguous, "failed", swept.Failed)
	return rereadErr
}
