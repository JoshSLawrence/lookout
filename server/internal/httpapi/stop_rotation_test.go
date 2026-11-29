package httpapi_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/riverqueue/river"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/worker"
)

// rotationWorker is a worker that runs o's rotations, as `lookout worker`
// does: worker.New's client, started with a context that a signal ends, which
// also tells its rotations to stop (bindings.RotatorOptions.Stopping).
type rotationWorker struct {
	t        *testing.T
	client   *river.Client[pgx.Tx]
	signal   context.CancelFunc
	softStop time.Duration
}

// startWorker starts a rotationWorker whose River client lets running jobs
// finish for softStop once it's told to stop, then cancels them.
func (o *waitingOrg) startWorker(softStop time.Duration) *rotationWorker {
	h := o.h
	t := h.t
	t.Helper()
	ctx, signal := context.WithCancel(t.Context())
	t.Cleanup(signal)
	rotator := o.rotatorStopping(h.pool, propagationWait, ctx)
	client, err := worker.New(h.pool, slog.New(slog.DiscardHandler), prometheus.NewRegistry(), h.deliverer, nil, rotator, nil, nil, nil, nil,
		worker.WithSoftStopTimeout(softStop))
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Start(ctx); err != nil {
		t.Fatal(err)
	}
	w := &rotationWorker{t: t, client: client, signal: signal, softStop: softStop}
	t.Cleanup(func() {
		_ = worker.Stop(context.Background(), client, softStop+worker.TidyUpTimeout, slog.New(slog.DiscardHandler))
	})
	return w
}

// stop tells w to stop, as a signal does, waits for its jobs, and says how long
// that took.
func (w *rotationWorker) stop() time.Duration {
	w.t.Helper()
	start := time.Now()
	w.signal()
	if err := worker.Stop(w.t.Context(), w.client, w.softStop+worker.TidyUpTimeout, slog.New(slog.DiscardHandler)); err != nil {
		w.t.Fatalf("the worker didn't stop in time: %v", err)
	}
	return time.Since(start)
}

// rotateOnWorker asks for a rotation of o's binding, through the API, as a Team
// owner does, so that w's River client runs its job.
func (o *waitingOrg) rotateOnWorker() {
	o.h.t.Helper()
	wantStatus(o.h.t, o.h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, o.b.Id)+"/rotate", nil), http.StatusAccepted)
}

// rotationJob is the state of the binding's rotation job, and whether it's due
// again soon, with no attempt or error counted.
func (o *waitingOrg) rotationJob() (state string, again bool) {
	h := o.h
	h.t.Helper()
	if err := h.pool.QueryRow(h.t.Context(), `SELECT state::text, state IN ('scheduled', 'available') AND attempt = 0
		AND coalesce(jsonb_array_length(to_jsonb(errors)), 0) = 0 AND scheduled_at < now() + interval '1 minute'
		FROM river_job WHERE kind = 'rotate_binding' ORDER BY id DESC LIMIT 1`).Scan(&state, &again); err != nil {
		h.t.Fatal(err)
	}
	return state, again
}

// nextWorker runs the binding's rotation job on a worker that isn't stopping,
// at once rather than once its snooze is over, and waits for it to finish.
func (o *waitingOrg) nextWorker() {
	h := o.h
	h.t.Helper()
	h.exec(`UPDATE river_job SET state = 'available', scheduled_at = now() WHERE kind = 'rotate_binding' AND state IN ('scheduled', 'available')`)
	w := o.startWorker(worker.SoftStopTimeout)
	for deadline := time.Now().Add(30 * time.Second); ; {
		if state, _ := o.rotationJob(); state == "completed" {
			break
		}
		if time.Now().After(deadline) {
			h.t.Fatal("the next worker didn't finish the rotation within 30s")
		}
		time.Sleep(50 * time.Millisecond)
	}
	w.stop()
}

// TestWorkerStopDuringARotation covers a worker told to stop at each phase of a
// rotation, as `lookout worker` is by a signal: what River's soft stop lets
// finish does, and what it cuts off is interrupted, never failed. Either way,
// no failure is counted, nothing says the rotation failed, its lease ends, no
// client secret is left in Entra but the pending one of a cut-off write, and
// the next worker finishes the rotation.
func TestWorkerStopDuringARotation(t *testing.T) {
	t.Parallel()
	// held is how long River lets a rotation that holds up the stop run, before
	// it cancels it: as worker.SoftStopTimeout, only shorter.
	const held = 300 * time.Millisecond
	for name, tc := range map[string]struct {
		// arm sets where the stop comes: stop tells the worker to stop, and the
		// rotation is cut off where it then waits for its context to end.
		arm func(o *waitingOrg, stop func())
		// pending is whether the client secret the rotation created stays
		// pending, and rotated whether the rotation finishes all the same.
		pending, rotated bool
	}{
		"before the first tag check": {arm: func(o *waitingOrg, stop func()) {
			first := true
			o.h.hooks.beforeCheck = func(ctx context.Context) {
				if first {
					first = false
					stop()
					<-ctx.Done()
				}
			}
		}},
		"as Graph creates the client secret": {arm: func(o *waitingOrg, stop func()) {
			// It's created, and the wait that follows ends at once.
			o.h.hooks.afterAddPassword = func(string) { stop() }
		}},
		"as Graph creates the client secret, cutting off its answer": {arm: func(o *waitingOrg, stop func()) {
			// Graph created it, but the answer is lost: an orphan, which the
			// rotation finds and removes.
			o.h.hooks.addPassword = func(ctx context.Context, add func(context.Context) (azure.NewClientSecret, error)) (azure.NewClientSecret, error) {
				if _, err := add(ctx); err != nil {
					return azure.NewClientSecret{}, err
				}
				stop()
				<-ctx.Done()
				return azure.NewClientSecret{}, ctx.Err()
			}
		}},
		"in the wait": {arm: func(o *waitingOrg, stop func()) {
			o.during = func(func() bool) bool {
				stop()
				<-o.stopping
				return false
			}
		}},
		"at the second tag check": {arm: func(o *waitingOrg, stop func()) {
			checks := 0
			o.h.hooks.beforeCheck = func(ctx context.Context) {
				if checks++; checks == 2 {
					stop()
					<-ctx.Done()
				}
			}
		}},
		"during the write": {pending: true, arm: func(o *waitingOrg, stop func()) {
			o.h.hooks.setSecret = func(ctx context.Context, _ func(context.Context) error) error {
				stop()
				<-ctx.Done()
				return ctx.Err()
			}
		}},
		"during the write, which Key Vault made": {rotated: true, arm: func(o *waitingOrg, stop func()) {
			o.h.hooks.setSecret = func(ctx context.Context, write func(context.Context) error) error {
				if err := write(ctx); err != nil {
					return err
				}
				stop()
				<-ctx.Done()
				return ctx.Err()
			}
		}},
		"after the write": {rotated: true, arm: func(o *waitingOrg, stop func()) {
			o.h.hooks.afterSetSecret = func() error {
				stop()
				return nil
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			parallel(t)
			o := newWaitingOrg(t)
			h := o.h
			before := o.inEntra()
			old := o.binding().CurrentClientSecret.KeyId
			w := o.startWorker(held)
			reached := make(chan struct{})
			var once sync.Once
			tc.arm(o, func() {
				once.Do(func() {
					w.signal()
					close(reached)
				})
			})
			o.rotateOnWorker()
			select {
			case <-reached:
			case <-time.After(30 * time.Second):
				t.Fatal("the rotation never reached the stop")
			}
			if took := w.stop(); took > held+worker.TidyUpTimeout {
				t.Errorf("the worker took %s to stop, longer than it gives its jobs", took)
			}
			h.hooks.beforeCheck, h.hooks.afterAddPassword, h.hooks.addPassword, h.hooks.setSecret, h.hooks.afterSetSecret = nil, nil, nil, nil, nil
			o.during = nil

			if o.failures() != 0 || h.count(`SELECT count(*) FROM rotation_bindings WHERE consecutive_failures <> 0 OR last_error IS NOT NULL OR failing_since IS NOT NULL`) != 0 ||
				h.count(`SELECT count(*) FROM notification_events WHERE kind = 'rotation_failed'`) != 0 {
				t.Error("the stop counts as a failed rotation")
			}
			state, again := o.rotationJob()
			if tc.rotated {
				if b := o.binding(); b.CurrentClientSecret.KeyId == old || o.versions() != 2 || o.leftover() != 0 || o.inEntra() != before+1 || state != "completed" {
					t.Errorf("current %s (was %s), %d versions, %d left over, %d in Entra (were %d), job %s; want it rotated",
						b.CurrentClientSecret.KeyId, old, o.versions(), o.leftover(), o.inEntra(), before, state)
				}
				return
			}
			o.untold()
			pending := map[bool]int{true: 1}[tc.pending]
			if o.leftover() != pending || o.pending() != pending || o.inEntra() != before+pending || o.versions() != 1 {
				t.Errorf("%d left over, %d pending, %d client secrets in Entra (were %d), %d versions in Key Vault; want %d pending, and nothing else left",
					o.leftover(), o.pending(), o.inEntra(), before, o.versions(), pending)
			}
			if !again {
				t.Errorf("the job is %s, not waiting to run again soon with no attempt counted", state)
			}

			o.nextWorker()
			b := o.binding()
			if b.CurrentClientSecret.KeyId == old || o.versions() != 2 || o.leftover() != 0 || o.failures() != 0 {
				t.Errorf("after the next worker: current %s (was %s), %d versions, %d left over, %d failures; want it rotated",
					b.CurrentClientSecret.KeyId, old, o.versions(), o.leftover(), o.failures())
			}
			// The pending one is tracked as superseded, beside the old current
			// one: Key Vault may have had it.
			if n := len(b.SupersededClientSecrets); n != 1+pending || o.inEntra() != before+1+pending {
				t.Errorf("%d superseded client secrets, %d in Entra (were %d); want %d and %d", n, o.inEntra(), before, 1+pending, before+1+pending)
			}
		})
	}
}

// TestRotationStopsBeforeItBegins covers a rotation whose job starts once the
// worker has been told to stop, as one fetched just before: it takes no lease
// and creates nothing, and is interrupted, for the next worker.
func TestRotationStopsBeforeItBegins(t *testing.T) {
	parallel(t)
	o := newWaitingOrg(t)
	stopping, stop := context.WithCancel(t.Context())
	stop()
	before, attempts := o.inEntra(), o.h.count(`SELECT count(*) FROM client_secret_attempts`)
	o.requestRotation()
	out, err := o.rotatorStopping(o.h.pool, propagationWait, stopping).Rotate(t.Context(), o.b.Id)
	if out != bindings.OutcomeInterrupted || !errors.Is(err, bindings.ErrInterrupted) {
		t.Fatalf("%s, %v; want it interrupted", out, err)
	}
	if o.inEntra() != before || o.leftover() != 0 || o.h.count(`SELECT count(*) FROM client_secret_attempts`) != attempts {
		t.Errorf("%d client secrets in Entra (were %d), %d left over; want nothing begun", o.inEntra(), before, o.leftover())
	}
	o.untold()
	o.rotate(bindings.OutcomeRotated)
}

// TestRemoteJobCancelIsNoStop covers a rotation whose job someone cancels, which
// River does by cancelling its context with river.ErrJobCancelledRemotely: that
// isn't the worker stopping, so what it cuts off fails, as it would have before
// stops were told apart.
func TestRemoteJobCancelIsNoStop(t *testing.T) {
	parallel(t)
	o := newWaitingOrg(t)
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	first := true
	o.h.hooks.beforeCheck = func(context.Context) {
		if first {
			first = false
			cancel(river.ErrJobCancelledRemotely)
		}
	}
	o.requestRotation()
	out, err := o.h.rotator.Rotate(ctx, o.b.Id)
	o.h.hooks.beforeCheck = nil
	var failure *bindings.RotationError
	if out != bindings.OutcomeFailed || !errors.As(err, &failure) || o.failures() != 1 {
		t.Errorf("a rotation whose job was cancelled: %s, %v, %d failures audited; want it failed, once", out, err, o.failures())
	}
	if n := o.leftover(); n != 0 {
		t.Errorf("%d left over", n)
	}
}

// TestRotationForcedWhileOneRuns covers a rotation forced while another of the
// binding runs on a worker: River drops the forced rotation's job, as the
// binding's job is still running, so that job runs again once its rotation
// ends, rather than on the scheduler's next pass, up to a minute later.
func TestRotationForcedWhileOneRuns(t *testing.T) {
	parallel(t)
	o := newWaitingOrg(t)
	h := o.h
	var once sync.Once
	o.during = func(func() bool) bool {
		once.Do(func() { o.forceRotation(o.hr.Id, o.b.Id) })
		return false
	}
	rotated := func() int {
		return h.count(`SELECT count(*) FROM audit_entries WHERE action = $1`, string(audit.BindingRotated))
	}
	w := o.startWorker(worker.SoftStopTimeout)
	// The scheduler's first pass, once the worker leads, comes before the
	// rotation: its next is a minute later.
	for deadline := time.Now().Add(20 * time.Second); h.count(`SELECT count(*) FROM river_job WHERE kind = 'schedule_rotations' AND state = 'completed'`) == 0; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the scheduler didn't run within 20s")
		}
	}
	o.rotateOnWorker()
	for deadline := time.Now().Add(20 * time.Second); rotated() < 2; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d rotations within 20s: the one forced as the first ran waits for the scheduler", rotated())
		}
	}
	w.stop()
	if state, _ := o.rotationJob(); state != "completed" || o.binding().RotationQueued || o.leftover() != 0 || rotated() != 2 {
		t.Errorf("the job is %s, the binding %+v, %d rotations", state, o.binding(), rotated())
	}
	if n := h.count(`SELECT count(*) FROM river_job WHERE kind = 'rotate_binding'`); n != 1 {
		t.Errorf("%d rotation jobs, want the one that ran again", n)
	}
}

// TestForceBringsARetryForward covers forcing a rotation while the binding's
// rotation job waits to be tried again, which River's backoff can put minutes
// off: River's unique options keep a second job out, so the one that waits is
// brought forward, and the forced rotation starts at once (#343). Until a
// worker takes it, the binding says it's queued, not running.
func TestForceBringsARetryForward(t *testing.T) {
	parallel(t)
	o := newWrittenOrg(t)
	h := o.h
	o.rotateOnWorker()
	h.exec(`UPDATE river_job SET state = 'retryable', attempt = 2, attempted_at = now() - interval '1 minute',
		scheduled_at = now() + interval '256 seconds' WHERE kind = 'rotate_binding'`)
	o.rotateOnWorker()
	var jobs, attempt int
	var state string
	var due bool
	if err := h.pool.QueryRow(t.Context(), `SELECT count(*), min(state::text), bool_and(scheduled_at <= now()), max(attempt)
		FROM river_job WHERE kind = 'rotate_binding'`).Scan(&jobs, &state, &due, &attempt); err != nil {
		t.Fatal(err)
	}
	if jobs != 1 || state != "available" || !due || attempt != 2 {
		t.Fatalf("%d rotation jobs, the first %s, due now %v, at attempt %d; want the one that waited, due now", jobs, state, due, attempt)
	}
	if b := o.binding(); !b.RotationQueued || b.Rotation != nil {
		t.Errorf("before a worker takes it, the binding says queued %v, rotating %+v", b.RotationQueued, b.Rotation)
	}
	o.nextWorker()
	if b := o.binding(); o.versions() != 3 || b.RotationQueued || b.Rotation != nil {
		t.Errorf("after the worker: %d versions, queued %v, rotating %+v; want it rotated", o.versions(), b.RotationQueued, b.Rotation)
	}
}
