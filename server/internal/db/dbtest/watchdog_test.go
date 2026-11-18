package dbtest

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// errorCapture is a testing.TB whose Errorf records the message rather
// than failing the test, so a test can check what New's App pool reports.
type errorCapture struct {
	testing.TB
	mu   sync.Mutex
	msgs []string
}

func (c *errorCapture) Errorf(format string, args ...any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.msgs = append(c.msgs, fmt.Sprintf(format, args...))
}

func (c *errorCapture) messages() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.msgs...)
}

// TestWatchdogFailsANestedAcquire plants a nested acquire, a query on the
// App pool inside one of its transactions, and checks that the watchdog
// fails the test within AcquireTimeout, naming the fix and showing where
// it waited, rather than letting it hang until go test's timeout.
func TestWatchdogFailsANestedAcquire(t *testing.T) {
	t.Setenv(EnvAppMaxConns, "")
	c := &errorCapture{TB: t}
	d := New(c)

	tx, err := d.App.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()

	start := time.Now()
	_, err = d.App.Exec(t.Context(), "SELECT 1") // The planted nested acquire.
	waited := time.Since(start)
	if err == nil {
		t.Fatal("a query on the App pool inside its transaction succeeded, want it to fail: the pool has one connection")
	}
	if waited < AcquireTimeout || waited > AcquireTimeout+5*time.Second {
		t.Errorf("the nested acquire failed after %s, want about %s", waited, AcquireTimeout)
	}
	msgs := c.messages()
	if len(msgs) != 1 {
		t.Fatalf("the watchdog reported %d times, want once: %q", len(msgs), msgs)
	}
	for _, want := range []string{"no connection to hand out", "pass the transaction or connection through", "dbtest.OtherProcess", "watchdog_test.go"} {
		if !strings.Contains(msgs[0], want) {
			t.Errorf("the watchdog's report doesn't say %q:\n%s", want, msgs[0])
		}
	}
}

// TestWatchdogLeavesTheCallersDeadlineAlone checks that an acquire that
// gives up at the caller's own deadline, before the watchdog's, isn't
// reported.
func TestWatchdogLeavesTheCallersDeadlineAlone(t *testing.T) {
	t.Setenv(EnvAppMaxConns, "")
	c := &errorCapture{TB: t}
	d := New(c)

	tx, err := d.App.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := d.App.Exec(ctx, "SELECT 1"); err == nil {
		t.Fatal("a query on the App pool inside its transaction succeeded, want it to time out")
	}
	if msgs := c.messages(); len(msgs) != 0 {
		t.Errorf("the watchdog reported an acquire that hit the caller's deadline: %q", msgs)
	}
}

// TestWatchdogLetsAMovingQueueWait checks that callers queueing for a busy
// pool aren't reported, however long they wait, while the pool keeps
// releasing connections: that's a saturated pool, not a stuck one. Each of
// several callers takes the pool's one connection for a while, so the last
// ones wait over twice the watchdog's timeout, with a release every hold. A stuck pool, one that releases nothing, is still reported, by the
// same watchdog.
func TestWatchdogLetsAMovingQueueWait(t *testing.T) {
	const (
		timeout = time.Second
		// Well under timeout, so a slow runner's pauses between releases
		// stay under it too.
		hold    = 200 * time.Millisecond
		callers = 12 // The last waits about 11 holds, over 2 timeouts.
	)
	c := &errorCapture{TB: t}
	d := New(t)
	cfg := d.App.Config()
	cfg.MaxConns = 1
	cfg.ConnConfig.Tracer = newAcquireWatchdog(timeout, c.Errorf)
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	var wg sync.WaitGroup
	errs := make([]error, callers)
	waits := make([]time.Duration, callers)
	for i := range callers {
		wg.Go(func() {
			start := time.Now()
			conn, err := pool.Acquire(t.Context())
			waits[i] = time.Since(start)
			if err != nil {
				errs[i] = err
				return
			}
			time.Sleep(hold)
			conn.Release()
		})
	}
	wg.Wait()

	longest := time.Duration(0)
	for i, err := range errs {
		if err != nil {
			t.Errorf("caller %d couldn't acquire a connection: %v", i, err)
		}
		longest = max(longest, waits[i])
	}
	if longest < 2*timeout {
		t.Fatalf("the longest wait was %s, want over %s, or this doesn't test a queue longer than the timeout", longest, 2*timeout)
	}
	if msgs := c.messages(); len(msgs) != 0 {
		t.Errorf("the watchdog reported a queue that kept moving: %q", msgs)
	}

	// The same pool, stuck: a caller holds the connection and takes
	// another. Nothing is released, so the watchdog reports it.
	held, err := pool.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	start := time.Now()
	if _, err := pool.Acquire(t.Context()); err == nil {
		t.Fatal("a second acquire on a pool of one succeeded, want it to fail")
	}
	if waited := time.Since(start); waited < timeout || waited > timeout+2*time.Second {
		t.Errorf("the stuck acquire failed after %s, want about %s", waited, timeout)
	}
	if msgs := c.messages(); len(msgs) != 1 || !strings.Contains(msgs[0], "released none meanwhile") {
		t.Errorf("the watchdog's reports for the stuck pool: %q, want one that says it released none", msgs)
	}
}

// TestWatchdogCountsOnlyItsOwnPoolsReleases checks that another pool's
// releases don't hide a stuck one. Pools copied from the App pool's
// config, such as dbtest.OtherProcess, share its watchdog, and a test often
// polls one while the code under test runs on the App pool.
func TestWatchdogCountsOnlyItsOwnPoolsReleases(t *testing.T) {
	const timeout = 300 * time.Millisecond
	c := &errorCapture{TB: t}
	d := New(t)
	cfg := d.App.Config()
	cfg.MaxConns = 1
	cfg.ConnConfig.Tracer = newAcquireWatchdog(timeout, c.Errorf)
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	other := OtherProcess(t, pool)

	// The other pool keeps releasing connections throughout.
	ctx, stop := context.WithCancel(t.Context())
	var polls sync.WaitGroup
	polls.Go(func() {
		for ctx.Err() == nil {
			_, _ = other.Exec(ctx, "SELECT 1")
			time.Sleep(20 * time.Millisecond)
		}
	})
	defer func() { stop(); polls.Wait() }()

	held, err := pool.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	acquire, cancel := context.WithTimeout(t.Context(), 10*timeout)
	defer cancel()
	start := time.Now()
	if _, err := pool.Acquire(acquire); err == nil {
		t.Fatal("a second acquire on a pool of one succeeded, want it to fail")
	}
	if waited := time.Since(start); waited > timeout+2*time.Second || waited >= 10*timeout {
		t.Errorf("the stuck acquire waited %s, want the watchdog to end it after about %s", waited, timeout)
	}
	if msgs := c.messages(); len(msgs) != 1 || !strings.Contains(msgs[0], "released none meanwhile") {
		t.Errorf("the watchdog's reports: %q, want one for the stuck pool, whatever the other pool released", msgs)
	}
}
