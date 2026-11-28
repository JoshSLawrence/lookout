package worker

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

// LeftTimeout bounds the look at which jobs a worker that ran out of time to
// stop leaves running.
const LeftTimeout = 5 * time.Second

// Stop stops client, as New made it, and waits up to timeout for its jobs:
// StopTimeout, in a deployment. Those running get the client's soft stop
// timeout to finish, and then the rest of timeout to return once their
// contexts are cancelled. If some still haven't, it logs which, taking up to
// LeftTimeout more, and returns an error: they're left running in River until
// it rescues them (RescueStuckJobsAfter). So it returns within timeout +
// LeftTimeout.
func Stop(ctx context.Context, client *river.Client[pgx.Tx], timeout time.Duration, log *slog.Logger) error {
	stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()
	err := client.Stop(stopCtx)
	if err == nil {
		return nil
	}
	leftCtx, cancelLeft := context.WithTimeout(context.WithoutCancel(ctx), LeftTimeout)
	defer cancelLeft()
	left, listErr := running(leftCtx, client)
	if listErr != nil {
		log.WarnContext(leftCtx, "couldn't list the jobs the worker left running", "error", listErr)
	}
	for _, j := range left {
		log.WarnContext(leftCtx, "the worker stopped with a job still running: River runs it again once it rescues it",
			"job_id", j.ID, "kind", j.Kind, "attempted_at", j.AttemptedAt)
	}
	return fmt.Errorf("stop the worker: its jobs didn't return within %s, so it stopped without them: %w", timeout, err)
}

// running lists the jobs that client is running, as the job table has them:
// running, and last attempted by it.
func running(ctx context.Context, client *river.Client[pgx.Tx]) ([]*rivertype.JobRow, error) {
	var left []*rivertype.JobRow
	params := river.NewJobListParams().States(rivertype.JobStateRunning).First(100)
	for {
		res, err := client.JobList(ctx, params)
		if err != nil {
			return left, err
		}
		for _, j := range res.Jobs {
			if n := len(j.AttemptedBy); n > 0 && j.AttemptedBy[n-1] == client.ID() {
				left = append(left, j)
			}
		}
		if len(res.Jobs) < 100 || res.LastCursor == nil {
			return left, nil
		}
		params = params.After(res.LastCursor)
	}
}
