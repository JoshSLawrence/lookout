package worker_test

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/riverqueue/river"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/worker"
)

func TestHeartbeatRunsOnStart(t *testing.T) {
	pool := dbtest.Pool(t)
	log := slog.New(slog.DiscardHandler)

	client, err := worker.New(pool, log, prometheus.NewRegistry(), nil)
	if err != nil {
		t.Fatal(err)
	}
	completed, cancel := client.Subscribe(river.EventKindJobCompleted)
	defer cancel()

	if err := client.Start(t.Context()); err != nil {
		t.Fatalf("start worker: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := client.Stop(ctx); err != nil {
			t.Errorf("stop worker: %v", err)
		}
	})

	select {
	case ev := <-completed:
		if ev.Job.Kind != (worker.HeartbeatArgs{}).Kind() {
			t.Errorf("completed job kind = %q, want heartbeat", ev.Job.Kind)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("no heartbeat job completed within 30s of starting the worker")
	}
}
