package httpapi_test

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/riverqueue/river"

	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/worker"
)

// TestRescueLeavesAWaitingRotation runs the real River worker while a rotation
// waits, and a worker that died left another rotation running. River can't
// tell a job whose worker died from one that's still at work, so it rescues
// neither while it's within its job's timeout. The rotation that waits for
// longer than the rescue window, as rotations do, is left to write, once; the
// one past its timeout is rescued and runs again.
func TestRescueLeavesAWaitingRotation(t *testing.T) {
	parallel(t)
	o := newWaitingOrg(t)
	h := o.h
	timeout := (&bindings.RotateWorker{Rotator: h.rotator}).Timeout(nil)
	if timeout < worker.RescueStuckJobsAfter+time.Minute {
		t.Fatalf("a rotation's job may run for %s, so its wait tells nothing of the rescue after %s", timeout, worker.RescueStuckJobsAfter)
	}
	var waits atomic.Int32
	waiting, release := make(chan struct{}), make(chan struct{})
	var released sync.Once
	t.Cleanup(func() { released.Do(func() { close(release) }) })
	o.during = func(func() bool) bool {
		if waits.Add(1) == 1 {
			close(waiting)
		}
		<-release
		return false
	}

	client, err := worker.New(h.pool, slog.New(slog.DiscardHandler), prometheus.NewRegistry(), h.deliverer, nil, h.rotator, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	completed, cancel := client.Subscribe(river.EventKindJobCompleted)
	defer cancel()
	if err := client.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		released.Do(func() { close(release) })
		stopCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := client.Stop(stopCtx); err != nil {
			t.Errorf("stop worker: %v", err)
		}
	})
	ctx := t.Context()

	wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, o.b.Id)+"/rotate", nil), http.StatusAccepted)
	select {
	case <-waiting:
	case <-time.After(20 * time.Second):
		t.Fatal("the rotation never waited")
	}
	var live int64
	if err := h.pool.QueryRow(ctx, `SELECT id FROM river_job WHERE kind = 'rotate_binding' AND state = 'running'`).Scan(&live); err != nil {
		t.Fatal(err)
	}
	// It has waited for longer than the rescue window, as it would have
	// with the default propagation wait.
	h.exec(`UPDATE river_job SET attempted_at = now() - make_interval(secs => $2) WHERE id = $1`,
		live, (worker.RescueStuckJobsAfter + 15*time.Second).Seconds())

	// A worker that died left a rotation of another binding running, for
	// longer than its job may run.
	crashed, err := client.Insert(ctx, bindings.RotateArgs{BindingID: uuid.New()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	h.exec(`UPDATE river_job SET state = 'running', attempt = 1, attempted_at = now() - make_interval(secs => $2),
		attempted_by = ARRAY['a-worker-that-died'] WHERE id = $1`, crashed.Job.ID, (timeout + 15*time.Second).Seconds())

	await := func(what string, id int64) *river.Event {
		t.Helper()
		deadline := time.After(30 * time.Second)
		for {
			select {
			case ev := <-completed:
				if ev.Job.ID == id {
					return ev
				}
			case <-deadline:
				t.Fatalf("%s didn't complete within 30s", what)
			}
		}
	}
	if ev := await("the crashed rotation", crashed.Job.ID); ev.Job.Attempt != 2 {
		t.Errorf("the crashed rotation ran on attempt %d, want 2: rescued, then run again", ev.Job.Attempt)
	}
	// The rescue that took it looked at the waiting one too, and left it.
	var state string
	var attempt int
	if err := h.pool.QueryRow(ctx, `SELECT state::text, attempt FROM river_job WHERE id = $1`, live).Scan(&state, &attempt); err != nil {
		t.Fatal(err)
	}
	if state != "running" || attempt != 1 || waits.Load() != 1 {
		t.Errorf("the waiting rotation is %s on attempt %d, after %d waits", state, attempt, waits.Load())
	}

	before := o.versions()
	released.Do(func() { close(release) })
	if ev := await("the waiting rotation", live); ev.Job.Attempt != 1 {
		t.Errorf("the waiting rotation completed on attempt %d", ev.Job.Attempt)
	}
	if o.versions() != before+1 || waits.Load() != 1 || h.graph.PasswordsAdded(o.contoso) != 1 {
		t.Errorf("%d versions written, after %d waits and %d client secrets created; want 1, 1 and 1",
			o.versions()-before, waits.Load(), h.graph.PasswordsAdded(o.contoso))
	}
	if n := o.leftover(); n != 0 {
		t.Errorf("%d left over", n)
	}
}
