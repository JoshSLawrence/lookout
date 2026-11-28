package worker_test

import (
	"bytes"
	"context"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/worker"
)

// holdArgs is a job that runs until it's let go, or, unless it ignores that,
// its context ends. Like a sync, it has one attempt.
type holdArgs struct{}

func (holdArgs) Kind() string { return "test_hold" }

func (holdArgs) InsertOpts() river.InsertOpts { return river.InsertOpts{MaxAttempts: 1} }

type holdWorker struct {
	river.WorkerDefaults[holdArgs]
	started chan struct{}
	release chan struct{}
	// ignoreCancel has it run on once its context ends, until it's let go.
	ignoreCancel bool
}

func (w *holdWorker) Work(ctx context.Context, _ *river.Job[holdArgs]) error {
	close(w.started)
	if w.ignoreCancel {
		<-w.release
		return nil
	}
	select {
	case <-w.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func newHoldClient(t *testing.T, pool *pgxpool.Pool, w *holdWorker, softStop time.Duration, log *slog.Logger) *river.Client[pgx.Tx] {
	t.Helper()
	workers := river.NewWorkers()
	river.AddWorker(workers, w)
	client, err := river.NewClient(riverpgxv5.New(pool), &river.Config{
		Logger:            log,
		Workers:           workers,
		Queues:            map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 1}},
		FetchCooldown:     20 * time.Millisecond,
		FetchPollInterval: 50 * time.Millisecond,
		SoftStopTimeout:   softStop,
	})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func newHold() *holdWorker {
	return &holdWorker{started: make(chan struct{}), release: make(chan struct{})}
}

// startHeld starts client, as `lookout worker` does, with a context that a
// signal ends, inserts a holdArgs job, and waits for it to start. It returns
// the job's ID and the signal.
func startHeld(t *testing.T, client *river.Client[pgx.Tx], w *holdWorker) (int64, context.CancelFunc) {
	t.Helper()
	ctx, signal := context.WithCancel(t.Context())
	t.Cleanup(signal)
	if err := client.Start(ctx); err != nil {
		t.Fatal(err)
	}
	res, err := client.Insert(t.Context(), holdArgs{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-w.started:
	case <-time.After(20 * time.Second):
		t.Fatal("the job never started")
	}
	return res.Job.ID, signal
}

type jobState struct {
	state   string
	attempt int
	errors  int
}

func jobRow(t *testing.T, pool *pgxpool.Pool, id int64) jobState {
	t.Helper()
	var s jobState
	if err := pool.QueryRow(t.Context(), `SELECT state, attempt, coalesce(array_length(errors, 1), 0) FROM river_job WHERE id = $1`, id).
		Scan(&s.state, &s.attempt, &s.errors); err != nil {
		t.Fatal(err)
	}
	return s
}

// A job running when the worker is told to stop finishes, if it can within
// the soft stop timeout: its context isn't cancelled.
func TestSoftStopLetsJobsFinish(t *testing.T) {
	t.Parallel()
	pool := dbtest.Pool(t)
	w := newHold()
	client := newHoldClient(t, pool, w, 10*time.Second, slog.New(slog.DiscardHandler))
	id, signal := startHeld(t, client, w)
	signal()
	time.Sleep(200 * time.Millisecond)
	close(w.release)
	if err := worker.Stop(t.Context(), client, 20*time.Second, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	if got := jobRow(t, pool, id); got.state != "completed" {
		t.Errorf("a job that finished within the soft stop: %+v, want completed", got)
	}
}

// One still running at the soft stop timeout has its context cancelled, and
// returning its context's error makes it available to the next worker, with
// its only attempt unused and no error recorded: River tells a stop from a
// failure, as the sync relies on (docs/design/proposals/graceful-shutdown.md).
func TestSoftStopTimeoutGivesTheJobBack(t *testing.T) {
	t.Parallel()
	pool := dbtest.Pool(t)
	w := newHold()
	client := newHoldClient(t, pool, w, 200*time.Millisecond, slog.New(slog.DiscardHandler))
	id, signal := startHeld(t, client, w)
	signal()
	if err := worker.Stop(t.Context(), client, 20*time.Second, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	if got := jobRow(t, pool, id); got != (jobState{state: "available", attempt: 0, errors: 0}) {
		t.Fatalf("a job cancelled at the soft stop timeout: %+v, want available, with no attempt or error counted", got)
	}

	// The next worker runs it at once, and it completes.
	next := newHold()
	close(next.release)
	nextClient := newHoldClient(t, pool, next, 200*time.Millisecond, slog.New(slog.DiscardHandler))
	completed, cancel := nextClient.Subscribe(river.EventKindJobCompleted)
	defer cancel()
	if err := nextClient.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := worker.Stop(context.Background(), nextClient, 10*time.Second, slog.New(slog.DiscardHandler)); err != nil {
			t.Error(err)
		}
	})
	select {
	case ev := <-completed:
		if ev.Job.ID != id || ev.Job.Attempt != 1 {
			t.Errorf("the next worker completed job %d at attempt %d, want job %d at its first", ev.Job.ID, ev.Job.Attempt, id)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the next worker never ran the job")
	}
}

// A job that ignores its cancelled context doesn't keep the worker from
// stopping: Stop gives up after its timeout, and logs the job it left.
func TestStopNamesTheJobsItLeaves(t *testing.T) {
	t.Parallel()
	pool := dbtest.Pool(t)
	w := newHold()
	w.ignoreCancel = true
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	client := newHoldClient(t, pool, w, 100*time.Millisecond, slog.New(slog.DiscardHandler))
	id, signal := startHeld(t, client, w)
	signal()
	start := time.Now()
	err := worker.Stop(t.Context(), client, time.Second, log)
	if err == nil || !strings.Contains(err.Error(), "didn't return within 1s") {
		t.Errorf("Stop = %v, want it to say the jobs didn't return in time", err)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("Stop took %s, want about its timeout, 1s", took)
	}
	if out := logs.String(); !strings.Contains(out, `"job_id":`+strconv.FormatInt(id, 10)) || !strings.Contains(out, `"kind":"test_hold"`) {
		t.Errorf("Stop didn't log the job it left running:\n%s", out)
	}
	// Let it go, and let the client finish stopping, before the database goes.
	close(w.release)
	select {
	case <-client.Stopped():
	case <-time.After(10 * time.Second):
		t.Error("the client didn't stop once its job returned")
	}
}
