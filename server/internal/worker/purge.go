package worker

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/riverqueue/river"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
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
