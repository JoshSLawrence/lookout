package dbtest_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
)

// TestAppMaxConnsCatchesASecondConnection checks that, with the App pool's
// default of one connection, code that holds a transaction and queries the
// pool waits for a connection that never comes, so the tests hang on it
// rather than pass.
func TestAppMaxConnsCatchesASecondConnection(t *testing.T) {
	t.Setenv(dbtest.EnvAppMaxConns, "")
	d := dbtest.New(t)
	if got := d.App.Config().MaxConns; got != 1 {
		t.Fatalf("App pool MaxConns = %d, want 1", got)
	}

	tx, err := d.App.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()

	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	if _, err := d.App.Exec(ctx, "SELECT 1"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a query on the pool inside a transaction returned %v, want it to wait for a connection until the deadline", err)
	}
	// The transaction's own connection still works.
	if _, err := tx.Exec(t.Context(), "SELECT 1"); err != nil {
		t.Fatalf("query in the transaction: %v", err)
	}

	// A second process's pool has connections of its own.
	if _, err := dbtest.OtherProcess(t, d.App).Exec(t.Context(), "SELECT 1"); err != nil {
		t.Fatalf("query through OtherProcess: %v", err)
	}
}
