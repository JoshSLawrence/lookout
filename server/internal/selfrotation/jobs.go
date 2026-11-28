package selfrotation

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

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// CheckArgs are the arguments of the job that looks at one connection's
// client secret (Rotator.Check): only its self-rotation's ID, never
// anything of a client secret.
type CheckArgs struct {
	SelfRotationID uuid.UUID `json:"selfRotationId"`
}

// Kind implements river.JobArgs.
func (CheckArgs) Kind() string { return "self_rotate_connection" }

// InsertOpts implements river.JobArgsWithInsertOpts. There's at most one
// look at a connection queued or running at a time. One whose rotation
// failed is retried with River's backoff, MaxFailures times in all.
func (CheckArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		MaxAttempts: MaxFailures,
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

// interruptSnooze is how long the job of a rotation that the worker's stop cut
// off waits before it's due again, which leaves the worker time to stop.
const interruptSnooze = 15 * time.Second

// CheckWorker is the River worker for CheckArgs.
type CheckWorker struct {
	river.WorkerDefaults[CheckArgs]
	Rotator *Rotator
}

// Timeout implements river.Worker (JobTimeout).
func (w *CheckWorker) Timeout(*river.Job[CheckArgs]) time.Duration {
	return JobTimeout
}

// Work implements river.Worker. A failed rotation returns its error, so
// River retries it with backoff. Once rotations have failed repeatedly, a
// job tries once: the scheduler tries again every RetryFailingEvery. One that
// the worker's stop cut off is snoozed: it runs again soon, on the next
// worker, without counting as an attempt.
func (w *CheckWorker) Work(ctx context.Context, job *river.Job[CheckArgs]) error {
	// From the job's start, so that what runs after it fits in the job's
	// timeout, however long the look took.
	ctx, cancel := context.WithTimeout(ctx, CheckTimeout)
	defer cancel()
	_, err := w.Rotator.Check(ctx, job.Args.SelfRotationID, false)
	if errors.Is(err, ErrInterrupted) {
		return river.JobSnooze(interruptSnooze)
	}
	var failure *RotationError
	if errors.As(err, &failure) && failure.Failing {
		return river.JobCancel(err)
	}
	return err
}

// ScheduleArgs are the (empty) arguments of the periodic job that queues a
// look at each connection that's due one.
type ScheduleArgs struct{}

// Kind implements river.JobArgs.
func (ScheduleArgs) Kind() string { return "schedule_self_rotations" }

// ScheduleWorker deletes the previous client secrets that Lookout may no longer
// fall back to (ADR-0014), creates the self-rotation of every new connection,
// and queues a CheckArgs job for each one the worker hasn't looked at for
// CheckEvery, that an Organization admin just changed, or whose rotation
// was interrupted.
type ScheduleWorker struct {
	river.WorkerDefaults[ScheduleArgs]
	Queries *dbq.Queries
	Log     *slog.Logger
}

// Work implements river.Worker.
func (w *ScheduleWorker) Work(ctx context.Context, _ *river.Job[ScheduleArgs]) error {
	// Failing at one doesn't stop the other.
	forgetErr := ForgetPrevious(ctx, w.Queries, w.Log)
	return errors.Join(forgetErr, w.queueDue(ctx))
}

// ForgetPrevious deletes the previous client secrets whose hour is over, as the
// scheduler does. Nothing depends on it running: they can't be used any more.
func ForgetPrevious(ctx context.Context, q *dbq.Queries, log *slog.Logger) error {
	n, err := q.DeleteExpiredPreviousClientSecrets(ctx)
	if err != nil {
		return fmt.Errorf("delete connections' previous client secrets: %w", err)
	}
	if n > 0 {
		log.InfoContext(ctx, "deleted connections' previous client secrets, an hour after their self-rotation", "deleted", n)
	}
	return nil
}

func (w *ScheduleWorker) queueDue(ctx context.Context) error {
	ids, err := Due(ctx, w.Queries)
	if err != nil || len(ids) == 0 {
		return err
	}
	params := make([]river.InsertManyParams, len(ids))
	for i, id := range ids {
		params[i] = river.InsertManyParams{Args: CheckArgs{SelfRotationID: id}}
	}
	if _, err := river.ClientFromContext[pgx.Tx](ctx).InsertMany(ctx, params); err != nil {
		return fmt.Errorf("queue self-rotation checks: %w", err)
	}
	w.Log.DebugContext(ctx, "queued self-rotation checks", "connections", len(ids))
	return nil
}

// Due creates the self-rotation of every connection that has none, and
// lists the self-rotations due a look, as the scheduler queues them.
func Due(ctx context.Context, q *dbq.Queries) ([]uuid.UUID, error) {
	if _, err := q.EnsureSelfRotations(ctx); err != nil {
		return nil, fmt.Errorf("create self-rotations: %w", err)
	}
	ids, err := q.ListSelfRotationsDue(ctx, dbq.ListSelfRotationsDueParams{
		CheckEverySecs: int32(CheckEvery / time.Second),
		LeaseSecs:      int32(LeaseTimeout / time.Second),
	})
	if err != nil {
		return nil, fmt.Errorf("list self-rotations due a look: %w", err)
	}
	return ids, nil
}

// QueueAfterSync queues a look at each connection whose app registration
// is in the Entra tenant, if the sync that just succeeded may have changed
// its self-rotation: one the worker hasn't looked at, or that waits for
// the Entra tenant's first sync; one it found had no Entra connection,
// such as a Mail connection set up before its Entra tenant was
// registered; and one whose app registration it didn't mirror at the last
// look, once the mirror has it. So a new Entra tenant's connections show
// their self-rotation as soon as its first sync finishes, rather than
// CheckEvery later. It's for the syncer's OnSynced, which runs in the
// sync's River job, and queues with that job's client. Outside a job, such
// as in a test, it queues nothing: the scheduler looks at those waiting
// for the first sync within ScheduleInterval anyway.
//
// A look already queued or running isn't queued again, since CheckArgs is
// unique while running too. So a look that read the connection before the
// sync committed, and is still running, gets no second look. If it was
// waiting for the first sync, it leaves the self-rotation due, and the
// scheduler looks again within ScheduleInterval; at worst, one that found
// the app registration not mirrored after a failed first sync, or no
// Entra connection, stays blocked until its next look, CheckEvery later.
func QueueAfterSync(q *dbq.Queries) func(ctx context.Context, tenantID uuid.UUID) error {
	return func(ctx context.Context, tenantID uuid.UUID) error {
		client, inJob := jobClient(ctx)
		if !inJob {
			return nil
		}
		ids, err := q.ListSelfRotationsToLookAtAfterSync(ctx, tenantID)
		if err != nil {
			return fmt.Errorf("list the self-rotations to look at after the sync: %w", err)
		}
		if len(ids) == 0 {
			return nil
		}
		params := make([]river.InsertManyParams, len(ids))
		for i, id := range ids {
			params[i] = river.InsertManyParams{Args: CheckArgs{SelfRotationID: id}}
		}
		// A look already queued or running isn't queued again (see above).
		if _, err := client.InsertMany(ctx, params); err != nil {
			return fmt.Errorf("queue self-rotation checks: %w", err)
		}
		return nil
	}
}

// jobClient is the River client of the job ctx belongs to, and whether it
// belongs to one.
func jobClient(ctx context.Context) (*river.Client[pgx.Tx], bool) {
	client, err := river.ClientFromContextSafely[pgx.Tx](ctx)
	return client, err == nil
}
