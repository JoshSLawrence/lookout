package worker_test

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/riverqueue/river"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mailconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/worker"
)

// holdingGraph holds each sync at its delta query until it's let go, or its
// context ends.
type holdingGraph struct {
	azure.Graph
	entered     chan struct{}
	enteredOnce sync.Once
	release     chan struct{}
}

func newHoldingGraph(g azure.Graph) *holdingGraph {
	return &holdingGraph{Graph: g, entered: make(chan struct{}), release: make(chan struct{})}
}

func (g *holdingGraph) Tenant(c azure.Credentials) azure.TenantGraph {
	return holdingTenant{g.Graph.Tenant(c), g}
}

type holdingTenant struct {
	azure.TenantGraph
	g *holdingGraph
}

func (t holdingTenant) ApplicationsDelta(ctx context.Context, link string) (azure.Delta, error) {
	t.g.enteredOnce.Do(func() { close(t.g.entered) })
	select {
	case <-t.g.release:
		return t.TenantGraph.ApplicationsDelta(ctx, link)
	case <-ctx.Done():
		return azure.Delta{}, ctx.Err()
	}
}

// syncTimes are what an Entra tenant's sync status is made of.
type syncTimes struct {
	started, finished, succeeded *time.Time
	lastError                    *string
}

func readSyncTimes(t *testing.T, pool *pgxpool.Pool, tenantID uuid.UUID) syncTimes {
	t.Helper()
	var s syncTimes
	if err := pool.QueryRow(t.Context(), `SELECT last_sync_started_at, last_sync_finished_at, last_sync_succeeded_at, last_sync_error
		FROM entra_tenants WHERE tenant_id = $1`, tenantID).Scan(&s.started, &s.finished, &s.succeeded, &s.lastError); err != nil {
		t.Fatal(err)
	}
	return s
}

// syncWorker starts a worker that syncs through graph, with a context a signal
// ends, as `lookout worker` does. With softStop, it lets its jobs finish for
// that long as it stops, rather than worker.SoftStopTimeout. It returns the client, its metrics, the signal, and the jobs it
// completes.
func syncWorker(t *testing.T, pool *pgxpool.Pool, keys *secretbox.Keyring, graph azure.Graph, softStop time.Duration) (
	*river.Client[pgx.Tx], *prometheus.Registry, context.CancelFunc, <-chan *river.Event,
) {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	reg := prometheus.NewRegistry()
	metrics, err := entra.NewSyncMetrics(reg)
	if err != nil {
		t.Fatal(err)
	}
	deliverer := notify.NewDeliverer(pool, mailconn.New(pool, keys), &mail.Fake{}, log)
	var opts []worker.Option
	if softStop > 0 {
		opts = append(opts, worker.WithSoftStopTimeout(softStop))
	}
	client, err := worker.New(pool, log, reg, deliverer, entra.NewSyncer(pool, keys, graph, metrics, log), nil, nil, nil, nil, nil, opts...)
	if err != nil {
		t.Fatal(err)
	}
	completed, cancel := client.Subscribe(river.EventKindJobCompleted)
	t.Cleanup(cancel)
	ctx, signal := context.WithCancel(t.Context())
	t.Cleanup(signal)
	if err := client.Start(ctx); err != nil {
		t.Fatal(err)
	}
	return client, reg, signal, completed
}

func waitHeld(t *testing.T, g *holdingGraph) {
	t.Helper()
	select {
	case <-g.entered:
	case <-time.After(30 * time.Second):
		t.Fatal("no sync started within 30s of starting the worker")
	}
}

// A sync running when the worker is told to stop, which finishes within the
// soft stop timeout, is a sync like any other. It runs with the worker's own
// soft stop timeout, worker.SoftStopTimeout, so that it fails without one.
func TestStoppingWorkerFinishesASync(t *testing.T) {
	t.Parallel()
	pool := dbtest.Pool(t)
	keys, fake, seed := registerContoso(t, pool)
	graph := newHoldingGraph(fake)
	client, reg, signal, _ := syncWorker(t, pool, keys, graph, 0)
	waitHeld(t, graph)
	signal()
	time.Sleep(200 * time.Millisecond)
	close(graph.release)
	if err := worker.Stop(t.Context(), client, 20*time.Second, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	if got := readSyncTimes(t, pool, seed.TenantID); got.succeeded == nil || got.lastError != nil {
		t.Errorf("a sync that finished as the worker stopped: succeeded at %v, error %v; want it to have succeeded", got.succeeded, got.lastError)
	}
	if err := testutil.GatherAndCompare(reg, strings.NewReader(`
# HELP lookout_entra_syncs_total Syncs of Entra tenants, by kind (full, delta or list) and outcome (success, failure, or stopped as the worker stopped).
# TYPE lookout_entra_syncs_total counter
lookout_entra_syncs_total{kind="full",outcome="success"} 1
`), "lookout_entra_syncs_total"); err != nil {
		t.Error(err)
	}
}

// A sync still running at the soft stop timeout is cancelled, and isn't a
// failure: it records no error, the Entra tenant shows what it showed before
// and is still due, the metric counts it as stopped, and River gives its job,
// with its only attempt unused, to the next worker, which syncs it at once.
func TestStoppedSyncIsNoFailure(t *testing.T) {
	t.Parallel()
	pool := dbtest.Pool(t)
	keys, fake, seed := registerContoso(t, pool)
	// As if it last synced two hours ago, and is due.
	if _, err := pool.Exec(t.Context(), `UPDATE entra_tenants SET last_sync_started_at = now() - interval '2 hours',
		last_sync_finished_at = now() - interval '2 hours' + interval '5 seconds', last_sync_succeeded_at = now() - interval '2 hours' + interval '5 seconds'
		WHERE tenant_id = $1`, seed.TenantID); err != nil {
		t.Fatal(err)
	}
	before := readSyncTimes(t, pool, seed.TenantID)
	graph := newHoldingGraph(fake)
	t.Cleanup(func() { close(graph.release) })
	client, reg, signal, _ := syncWorker(t, pool, keys, graph, 300*time.Millisecond)
	waitHeld(t, graph)
	signal()
	if err := worker.Stop(t.Context(), client, 20*time.Second, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}

	var id int64
	var job jobState
	if err := pool.QueryRow(t.Context(), `SELECT id, state, attempt, coalesce(array_length(errors, 1), 0) FROM river_job WHERE kind = $1`,
		(worker.SyncEntraTenantArgs{}).Kind()).Scan(&id, &job.state, &job.attempt, &job.errors); err != nil {
		t.Fatal(err)
	}
	if job != (jobState{state: "available", attempt: 0, errors: 0}) {
		t.Errorf("the stopped sync's job: %+v, want available, with no attempt or error counted", job)
	}
	got := readSyncTimes(t, pool, seed.TenantID)
	same := func(a, b *time.Time) bool { return a != nil && b != nil && a.Equal(*b) }
	if got.lastError != nil || !same(got.started, before.started) || !same(got.finished, before.finished) || !same(got.succeeded, before.succeeded) {
		t.Errorf("after a stopped sync, the Entra tenant's sync: started %v, finished %v, succeeded %v, error %v; want it as before, started %v, finished %v, succeeded %v, and no error",
			got.started, got.finished, got.succeeded, got.lastError, before.started, before.finished, before.succeeded)
	}
	due, err := entra.NewSyncer(pool, keys, fake, nil, slog.New(slog.DiscardHandler)).DueTenants(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(due, seed.TenantID) {
		t.Errorf("after a stopped sync, the Entra tenants due a sync are %v, want %s among them", due, seed.TenantID)
	}
	if err := testutil.GatherAndCompare(reg, strings.NewReader(`
# HELP lookout_entra_syncs_total Syncs of Entra tenants, by kind (full, delta or list) and outcome (success, failure, or stopped as the worker stopped).
# TYPE lookout_entra_syncs_total counter
lookout_entra_syncs_total{kind="full",outcome="stopped"} 1
`), "lookout_entra_syncs_total"); err != nil {
		t.Error(err)
	}

	// The next worker runs the same job, at its first attempt, and it syncs.
	next, _, _, completed := syncWorker(t, pool, keys, fake, 300*time.Millisecond)
	t.Cleanup(func() {
		if err := worker.Stop(context.Background(), next, 10*time.Second, slog.New(slog.DiscardHandler)); err != nil {
			t.Error(err)
		}
	})
	deadline := time.After(30 * time.Second)
	for synced := false; !synced; {
		select {
		case ev := <-completed:
			if ev.Job.Kind != (worker.SyncEntraTenantArgs{}).Kind() {
				continue
			}
			synced = true
			if ev.Job.ID != id || ev.Job.Attempt != 1 {
				t.Errorf("the next worker synced in job %d at attempt %d, want job %d at its first", ev.Job.ID, ev.Job.Attempt, id)
			}
		case <-deadline:
			t.Fatal("the next worker didn't sync the Entra tenant within 30s")
		}
	}
	if got := readSyncTimes(t, pool, seed.TenantID); got.succeeded == nil || !got.succeeded.After(*before.succeeded) || got.lastError != nil {
		t.Errorf("after the next worker's sync: succeeded at %v, error %v; want it to have succeeded since %v", got.succeeded, got.lastError, before.succeeded)
	}
}

// A stop that comes once the sync is recorded, as what runs after a sync runs,
// leaves the sync done: its job completes, rather than River running it again.
func TestStopAfterASyncIsRecorded(t *testing.T) {
	t.Parallel()
	pool := dbtest.Pool(t)
	log := slog.New(slog.DiscardHandler)
	keys, graph, seed := registerContoso(t, pool)
	syncer := entra.NewSyncer(pool, keys, graph, nil, log)
	ctx, signal := context.WithCancel(t.Context())
	defer signal()
	syncer.OnSynced = func(ctx context.Context, _ uuid.UUID) error {
		signal()
		return ctx.Err()
	}
	err := (&worker.SyncEntraTenantWorker{Syncer: syncer, Log: log}).Work(ctx,
		&river.Job[worker.SyncEntraTenantArgs]{Args: worker.SyncEntraTenantArgs{TenantID: seed.TenantID}})
	if err != nil {
		t.Errorf("a sync stopped after it was recorded: %v, want its job to complete", err)
	}
	if got := readSyncTimes(t, pool, seed.TenantID); got.succeeded == nil || got.lastError != nil {
		t.Errorf("a sync stopped after it was recorded: succeeded at %v, error %v; want it to have succeeded", got.succeeded, got.lastError)
	}
}

// failingGraph fails each sync at its delta query, as Graph can.
type failingGraph struct{ azure.Graph }

func (g failingGraph) Tenant(c azure.Credentials) azure.TenantGraph {
	return failingTenant{g.Graph.Tenant(c)}
}

type failingTenant struct{ azure.TenantGraph }

func (failingTenant) ApplicationsDelta(context.Context, string) (azure.Delta, error) {
	return azure.Delta{}, errors.New("fake: Graph failed")
}

// signalAfter is a query tracer that calls signal once a query whose SQL
// contains name has run, as a stop that comes just then.
type signalAfter struct {
	name   string
	signal func()
}

type tracedSQL struct{}

func (s signalAfter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if strings.Contains(data.SQL, s.name) {
		return context.WithValue(ctx, tracedSQL{}, true)
	}
	return ctx
}

func (s signalAfter) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryEndData) {
	if ctx.Value(tracedSQL{}) != nil {
		s.signal()
	}
}

// A stop that comes once a failed sync is recorded leaves the sync failed: its
// job completes, rather than River running it again, though its context is
// cancelled by the time it returns.
func TestStopAfterAFailedSyncIsRecorded(t *testing.T) {
	t.Parallel()
	pool := dbtest.Pool(t)
	log := slog.New(slog.DiscardHandler)
	keys, graph, seed := registerContoso(t, pool)
	ctx, signal := context.WithCancel(t.Context())
	defer signal()
	cfg := pool.Config().Copy()
	cfg.ConnConfig.Tracer = signalAfter{name: "RecordSyncFailed", signal: signal}
	traced, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(traced.Close)
	err = (&worker.SyncEntraTenantWorker{Syncer: entra.NewSyncer(traced, keys, failingGraph{graph}, nil, log), Log: log}).Work(ctx,
		&river.Job[worker.SyncEntraTenantArgs]{Args: worker.SyncEntraTenantArgs{TenantID: seed.TenantID}})
	if ctx.Err() == nil {
		t.Fatal("the stop never came: the sync recorded no failure")
	}
	if err != nil {
		t.Errorf("a sync stopped after its failure was recorded: %v, want its job to complete", err)
	}
	if got := readSyncTimes(t, pool, seed.TenantID); got.lastError == nil || got.succeeded != nil {
		t.Errorf("a sync stopped after its failure was recorded: succeeded at %v, error %v; want its failure recorded", got.succeeded, got.lastError)
	}
}

// What runs after a sync failing, with no stop, fails the sync, saying so.
func TestAfterSyncFailureIsReturned(t *testing.T) {
	t.Parallel()
	pool := dbtest.Pool(t)
	keys, graph, seed := registerContoso(t, pool)
	syncer := entra.NewSyncer(pool, keys, graph, nil, slog.New(slog.DiscardHandler))
	failed := errors.New("fake: reconciling failed")
	syncer.OnSynced = func(context.Context, uuid.UUID) error { return failed }
	_, err := syncer.Sync(t.Context(), seed.TenantID)
	if !errors.Is(err, failed) || !strings.HasPrefix(err.Error(), "after syncing: ") || errors.Is(err, entra.ErrSyncStopped) {
		t.Errorf("what runs after a sync failed: Sync returned %v, want it to say it failed after syncing", err)
	}
}
