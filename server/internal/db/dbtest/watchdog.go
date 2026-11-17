package dbtest

import (
	"context"
	"errors"
	"runtime/debug"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// AcquireTimeout is how long the App pool's watchdog lets a caller wait
// for a connection before it fails the test.
const AcquireTimeout = 5 * time.Second

// errAcquireTimeout is the cause of the watchdog's deadline, so it tells
// its own timeout from the caller's.
var errAcquireTimeout = errors.New("the test's App pool had no connection to hand out within dbtest.AcquireTimeout")

// acquireWatchdog is a pgxpool.AcquireTracer that fails the test, with the
// waiting goroutine's stack, when an Acquire waits longer than timeout.
// With the App pool's single connection, that's code that holds a
// connection and takes another, which would otherwise hang the test until
// go test's own timeout.
type acquireWatchdog struct {
	timeout time.Duration
	errorf  func(format string, args ...any)

	mu   sync.Mutex
	done bool
}

func newAcquireWatchdog(timeout time.Duration, errorf func(format string, args ...any)) *acquireWatchdog {
	return &acquireWatchdog{timeout: timeout, errorf: errorf}
}

// stop stops reporting, once the test has ended.
func (w *acquireWatchdog) stop() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.done = true
}

type cancelKey struct{}

// TraceAcquireStart implements pgxpool.AcquireTracer. pgxpool waits for a
// connection under the context it returns.
func (w *acquireWatchdog) TraceAcquireStart(ctx context.Context, _ *pgxpool.Pool, _ pgxpool.TraceAcquireStartData) context.Context {
	ctx, cancel := context.WithTimeoutCause(ctx, w.timeout, errAcquireTimeout)
	return context.WithValue(ctx, cancelKey{}, cancel)
}

// TraceAcquireEnd implements pgxpool.AcquireTracer. It runs on the
// goroutine that waited, so its stack is the one to show.
func (w *acquireWatchdog) TraceAcquireEnd(ctx context.Context, pool *pgxpool.Pool, data pgxpool.TraceAcquireEndData) {
	if cancel, ok := ctx.Value(cancelKey{}).(context.CancelFunc); ok {
		defer cancel()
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
	w.errorf("the App pool had no connection to hand out for %s, with %d of its %d in use. "+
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

var _ pgxpool.AcquireTracer = (*acquireWatchdog)(nil)
