package dbtest

import (
	"context"
	"errors"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// AcquireTimeout is how long the App pool's watchdog lets a caller wait
// for a connection, with none released meanwhile, before it fails the
// test.
const AcquireTimeout = 5 * time.Second

// errAcquireTimeout is the cause of the watchdog's deadline, so it tells
// its own timeout from the caller's.
var errAcquireTimeout = errors.New("the test's App pool had no connection to hand out, and none was released, within dbtest.AcquireTimeout")

// acquireWatchdog is a pgxpool.AcquireTracer and ReleaseTracer that fails
// the test, with the waiting goroutine's stack, when an Acquire has waited
// timeout and the pool released no connection in that time: the pool is
// stuck, not busy. With the App pool's single connection, that's code that
// holds a connection and takes another, which would otherwise hang the test
// until go test's own timeout. A pool that's merely saturated, such as one
// a load test fills on purpose, keeps releasing connections, so its callers
// may queue for longer than timeout without being reported.
type acquireWatchdog struct {
	timeout time.Duration
	errorf  func(format string, args ...any)

	// base is when the watchdog was made. Release times are kept as the
	// monotonic time since, so a wall-clock step can't skew them.
	base time.Time
	// lastRelease maps each pool that uses this watchdog to when it last
	// released a connection, as an *atomic.Int64 of nanoseconds since base,
	// or 0 if it hasn't. Pools copied from the App pool's config, such as
	// dbtest.OtherProcess, share the watchdog, so a release counts only for
	// its own pool: another pool's progress mustn't hide a stuck one.
	lastRelease sync.Map

	mu   sync.Mutex
	done bool
}

func newAcquireWatchdog(timeout time.Duration, errorf func(format string, args ...any)) *acquireWatchdog {
	return &acquireWatchdog{timeout: timeout, errorf: errorf, base: time.Now()}
}

// stop stops reporting, once the test has ended.
func (w *acquireWatchdog) stop() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.done = true
}

type waitKey struct{}

// wait is one Acquire's watch: what cancels it, and the timer that checks
// on it.
type wait struct {
	start time.Time
	// released is the waiting pool's entry in lastRelease.
	released *atomic.Int64
	cancel   context.CancelCauseFunc
	mu       sync.Mutex
	timer    *time.Timer
	ended    bool
}

// TraceAcquireStart implements pgxpool.AcquireTracer. pgxpool waits for a
// connection under the context it returns, which the watchdog cancels once
// the wait has lasted timeout with no connection released meanwhile.
func (w *acquireWatchdog) TraceAcquireStart(ctx context.Context, pool *pgxpool.Pool, _ pgxpool.TraceAcquireStartData) context.Context {
	ctx, cancel := context.WithCancelCause(ctx)
	wt := &wait{start: time.Now(), released: w.released(pool), cancel: cancel}
	wt.mu.Lock()
	wt.timer = time.AfterFunc(w.timeout, func() { w.check(wt) })
	wt.mu.Unlock()
	return context.WithValue(ctx, waitKey{}, wt)
}

// check runs when a wait may have lasted timeout. It ends the wait once
// the wait has lasted timeout and the pool has released no connection in
// the last timeout; until then the pool is making progress, so check looks
// again when that could next be true.
func (w *acquireWatchdog) check(wt *wait) {
	wt.mu.Lock()
	defer wt.mu.Unlock()
	if wt.ended {
		return
	}
	due := wt.start.Add(w.timeout)
	if last := wt.released.Load(); last != 0 {
		if quiet := w.base.Add(time.Duration(last)).Add(w.timeout); quiet.After(due) {
			due = quiet
		}
	}
	if left := time.Until(due); left > 0 {
		wt.timer = time.AfterFunc(left, func() { w.check(wt) })
		return
	}
	wt.cancel(errAcquireTimeout)
}

// TraceRelease implements pgxpool.ReleaseTracer.
func (w *acquireWatchdog) TraceRelease(pool *pgxpool.Pool, _ pgxpool.TraceReleaseData) {
	// At least 1, as 0 means none yet.
	w.released(pool).Store(max(int64(time.Since(w.base)), 1))
}

// released is pool's entry in lastRelease.
func (w *acquireWatchdog) released(pool *pgxpool.Pool) *atomic.Int64 {
	v, _ := w.lastRelease.LoadOrStore(pool, new(atomic.Int64))
	return v.(*atomic.Int64)
}

// TraceAcquireEnd implements pgxpool.AcquireTracer. It runs on the
// goroutine that waited, so its stack is the one to show.
func (w *acquireWatchdog) TraceAcquireEnd(ctx context.Context, pool *pgxpool.Pool, data pgxpool.TraceAcquireEndData) {
	if wt, ok := ctx.Value(waitKey{}).(*wait); ok {
		wt.mu.Lock()
		wt.ended = true
		wt.timer.Stop()
		wt.mu.Unlock()
		defer wt.cancel(nil)
	}
	if data.Err == nil || !errors.Is(context.Cause(ctx), errAcquireTimeout) {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.done {
		return
	}
	stat := pool.Stat()
	w.errorf("the App pool had no connection to hand out for %s, and released none meanwhile, with %d of its %d in use. "+
		"Code that holds a connection, such as an open transaction, is taking another from the pool, "+
		"which hangs a deployment under load: pass the transaction or connection through instead. "+
		"A test that plays another process should use dbtest.OtherProcess. The goroutine that waited:\n%s",
		w.timeout, stat.AcquiredConns(), stat.MaxConns(), debug.Stack())
}

// TraceQueryStart implements pgx.QueryTracer, which a pool's tracer must.
func (w *acquireWatchdog) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	return ctx
}

// TraceQueryEnd implements pgx.QueryTracer.
func (w *acquireWatchdog) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

var (
	_ pgxpool.AcquireTracer = (*acquireWatchdog)(nil)
	_ pgxpool.ReleaseTracer = (*acquireWatchdog)(nil)
)
