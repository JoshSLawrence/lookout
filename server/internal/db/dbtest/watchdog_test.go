package dbtest

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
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
