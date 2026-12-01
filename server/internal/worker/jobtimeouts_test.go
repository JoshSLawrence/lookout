package worker_test

import (
	"context"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bulk"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rescue"
	"github.com/JoshSLawrence/lookout-v3/server/internal/selfrotation"
	"github.com/JoshSLawrence/lookout-v3/server/internal/worker"
)

// deadlines records the deadline of every query's context.
type deadlines struct {
	mu   sync.Mutex
	ends []time.Time
	none int
}

func (d *deadlines) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	d.mu.Lock()
	defer d.mu.Unlock()
	if end, ok := ctx.Deadline(); ok {
		d.ends = append(d.ends, end)
	} else {
		d.none++
	}
	return ctx
}

func (*deadlines) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// latest is the latest deadline of a query so far, and whether every query
// had one.
func (d *deadlines) latest() (time.Time, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var latest time.Time
	for _, end := range d.ends {
		if end.After(latest) {
			latest = end
		}
	}
	return latest, len(d.ends) > 0 && d.none == 0
}

// tracedPool is a pool to a migrated database whose queries d records.
func tracedPool(t *testing.T, d *deadlines) *pgxpool.Pool {
	t.Helper()
	cfg := dbtest.Pool(t).Config()
	cfg.ConnConfig.Tracer = d
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// TestLongJobTimeouts covers the jobs that may run for longer than
// worker.RescueStuckJobsAfter: what each does ends by a deadline from the
// job's start, and its timeout outlasts that, and what runs after it on
// contexts of its own, by rescue.Margin, so that River doesn't rescue a job
// that's still running.
func TestLongJobTimeouts(t *testing.T) {
	t.Parallel()
	if selfrotation.RotateTail != 3*time.Minute || selfrotation.CheckTimeout != selfrotation.RotateTimeout+time.Minute ||
		selfrotation.JobTimeout != selfrotation.CheckTimeout+selfrotation.RotateTail+rescue.Margin {
		t.Errorf("a look at a connection's client secret: tail %s, look %s, job %s",
			selfrotation.RotateTail, selfrotation.CheckTimeout, selfrotation.JobTimeout)
	}
	if job := (&selfrotation.CheckWorker{}).Timeout(nil); job != selfrotation.JobTimeout || job <= worker.RescueStuckJobsAfter {
		t.Errorf("a look's job may run for %s", job)
	}
	// Its rotation's lease, taken during the job, outlasts what the job does.
	if done := selfrotation.CheckTimeout + selfrotation.RotateTail; done >= selfrotation.LeaseTimeout {
		t.Errorf("a look may go on for %s, and its rotation's lease lasts %s", done, selfrotation.LeaseTimeout)
	}
	if job := (&bindings.RereadWorker{}).Timeout(nil); job != bindings.RereadTimeout+rescue.Margin || job <= worker.RescueStuckJobsAfter {
		t.Errorf("a re-read's job may run for %s", job)
	}
	// A cleanup records what it removed for up to a minute past its job's
	// timeout, which RescueStuckJobsAfter leaves room for.
	if job := (&bindings.CleanupWorker{}).Timeout(nil); job != bindings.CleanupTimeout+time.Minute || job+time.Minute+rescue.Margin > worker.RescueStuckJobsAfter {
		t.Errorf("a cleanup's job may run for %s, and record for a minute more", job)
	}
	// So does a cleanup of Expired client secrets, whose lease on them
	// outlasts it.
	if job := (&bindings.CleanUpExpiredWorker{}).Timeout(nil); job != bindings.ExpiredCleanupTimeout+time.Minute || job+time.Minute+rescue.Margin > worker.RescueStuckJobsAfter {
		t.Errorf("a cleanup of expired client secrets' job may run for %s, and record for a minute more", job)
	}

	// A bulk action's job works rows for its window, then lets the rows it
	// took last finish, each within its own timeout, and records them; a
	// row's lease outlasts that, so no job takes a row another is doing.
	if job := (&bulk.RunWorker{}).Timeout(nil); job != bulk.Window+bulk.RowTimeout+bulk.RecordTimeout+rescue.Margin ||
		job <= worker.RescueStuckJobsAfter {
		t.Errorf("a bulk action's job may run for %s", job)
	}
	if done := bulk.RowTimeout + bulk.RecordTimeout; done >= bulk.Lease {
		t.Errorf("a bulk action's row may take %s, and its lease lasts %s", done, bulk.Lease)
	}

	// River's own deadline for each job is its timeout: what the job does has
	// less.
	work := func(t *testing.T, timeout, bound time.Duration, run func(ctx context.Context, pool *pgxpool.Pool)) {
		t.Helper()
		d := &deadlines{}
		pool := tracedPool(t, d)
		start := time.Now()
		ctx, cancel := context.WithTimeout(t.Context(), timeout)
		defer cancel()
		run(ctx, pool)
		// The job set its deadline once it began, and before it ended.
		latest, all := d.latest()
		if !all || latest.After(time.Now().Add(bound)) || latest.Before(start.Add(bound)) {
			t.Errorf("its queries had until %s after it began (all with a deadline: %t); want %s", latest.Sub(start), all, bound)
		}
	}
	t.Run("a look at a connection's client secret", func(t *testing.T) {
		t.Parallel()
		work(t, selfrotation.JobTimeout, selfrotation.CheckTimeout, func(ctx context.Context, pool *pgxpool.Pool) {
			rotator, err := selfrotation.NewRotator(pool, selfrotation.RotatorOptions{Keys: testKeys(t), KeyVault: azure.NewFakeKeyVault()})
			if err != nil {
				t.Fatal(err)
			}
			// Of no connection, so it reads and stops.
			if err := (&selfrotation.CheckWorker{Rotator: rotator}).Work(ctx,
				&river.Job[selfrotation.CheckArgs]{Args: selfrotation.CheckArgs{SelfRotationID: uuid.New()}}); err != nil {
				t.Fatal(err)
			}
		})
	})
	t.Run("a re-read", func(t *testing.T) {
		t.Parallel()
		work(t, bindings.RereadTimeout+rescue.Margin, bindings.RereadTimeout, func(ctx context.Context, pool *pgxpool.Pool) {
			log := slog.New(slog.DiscardHandler)
			rotator, err := bindings.NewRotator(pool, bindings.RotatorOptions{Keys: testKeys(t)})
			if err != nil {
				t.Fatal(err)
			}
			syncer := entra.NewSyncer(pool, testKeys(t), azure.NewFakeGraph(), nil, log)
			// Of no Entra tenant, so it reads and stops.
			if err := (&bindings.RereadWorker{Syncer: syncer, Rotator: rotator, Log: log}).Work(ctx,
				&river.Job[bindings.RereadArgs]{Args: bindings.RereadArgs{TenantID: uuid.New()}}); err != nil {
				t.Logf("the re-read of no Entra tenant: %v", err)
			}
		})
	})
}
