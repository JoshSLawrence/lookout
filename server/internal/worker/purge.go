package worker

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/riverqueue/river"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/lifecycle"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/orphans"
)

// PurgeSignInAttemptsInterval is how often expired sign-in attempts are
// deleted. Each GET /auth/login also deletes them, so this only matters
// while nobody signs in.
const PurgeSignInAttemptsInterval = 15 * time.Minute

// PurgeSignInAttemptsArgs are the (empty) arguments of the job that deletes
// expired sign-in attempts.
type PurgeSignInAttemptsArgs struct{}

// Kind implements river.JobArgs.
func (PurgeSignInAttemptsArgs) Kind() string { return "purge_sign_in_attempts" }

// PurgeSignInAttemptsWorker deletes sign-in attempts that have expired, so
// abandoned sign-ins don't pile up.
type PurgeSignInAttemptsWorker struct {
	river.WorkerDefaults[PurgeSignInAttemptsArgs]
	Queries *dbq.Queries
	Log     *slog.Logger
}

// Work implements river.Worker.
func (w *PurgeSignInAttemptsWorker) Work(ctx context.Context, _ *river.Job[PurgeSignInAttemptsArgs]) error {
	n, err := w.Queries.DeleteExpiredSignInAttempts(ctx)
	if err != nil {
		return fmt.Errorf("delete expired sign-in attempts: %w", err)
	}
	w.Log.DebugContext(ctx, "purged expired sign-in attempts", "deleted", n)
	return nil
}

// PurgeNotificationsInterval is how often notification maintenance runs:
// marking deliveries left claimed by an interrupted attempt as unknown, and
// deleting events, and their deliveries, older than notify.RetentionPeriod.
const PurgeNotificationsInterval = time.Hour

// PurgeNotificationsArgs are the (empty) arguments of the job that deletes
// old notification events.
type PurgeNotificationsArgs struct{}

// Kind implements river.JobArgs.
func (PurgeNotificationsArgs) Kind() string { return "purge_notifications" }

// PurgeNotificationsWorker marks deliveries claimed for longer than
// notify.InterruptedAfter as unknown, then deletes notification events, and
// their deliveries, once they're older than notify.RetentionPeriod, the
// scheduled-event occurrences lifecycle.Purge deletes, and the addPassword
// attempts orphans.PurgeAttempts deletes.
type PurgeNotificationsWorker struct {
	river.WorkerDefaults[PurgeNotificationsArgs]
	Queries *dbq.Queries
	Log     *slog.Logger
}

// Work implements river.Worker.
func (w *PurgeNotificationsWorker) Work(ctx context.Context, _ *river.Job[PurgeNotificationsArgs]) error {
	stale, err := notify.MarkStaleClaims(ctx, w.Queries)
	if err != nil {
		return err
	}
	if stale > 0 {
		w.Log.WarnContext(ctx, "marked notification emails whose send was interrupted as unknown; they may have been sent", "deliveries", stale)
	}
	n, err := notify.Purge(ctx, w.Queries, time.Now())
	if err != nil {
		return err
	}
	w.Log.DebugContext(ctx, "purged old notification events", "deleted", n)
	occurrences, err := lifecycle.Purge(ctx, w.Queries, time.Now())
	if err != nil {
		return err
	}
	w.Log.DebugContext(ctx, "purged old scheduled notification occurrences", "deleted", occurrences)
	attempts, err := orphans.PurgeAttempts(ctx, w.Queries, time.Now())
	if err != nil {
		return err
	}
	w.Log.DebugContext(ctx, "purged old addPassword attempts", "deleted", attempts)
	return nil
}
