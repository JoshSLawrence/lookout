package worker_test

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/riverqueue/river"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mailconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rescue"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
	"github.com/JoshSLawrence/lookout-v3/server/internal/worker"
)

// TestWorkerSyncsRegisteredEntraTenants runs the real River worker: its
// scheduler finds a newly registered Entra tenant and its sync job mirrors
// it, counting the sync and its lag in the metrics.
func TestWorkerSyncsRegisteredEntraTenants(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := t.Context()
	log := slog.New(slog.DiscardHandler)
	keys, graph, seed := registerContoso(t, pool)

	reg := prometheus.NewRegistry()
	metrics, err := entra.NewSyncMetrics(reg)
	if err != nil {
		t.Fatal(err)
	}
	deliverer := notify.NewDeliverer(pool, mailconn.New(pool, keys), &mail.Fake{}, log)
	client, err := worker.New(pool, log, reg, deliverer, entra.NewSyncer(pool, keys, graph, metrics, log), nil, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	completed, cancel := client.Subscribe(river.EventKindJobCompleted)
	defer cancel()
	if err := client.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := client.Stop(stopCtx); err != nil {
			t.Errorf("stop worker: %v", err)
		}
	})

	deadline := time.After(30 * time.Second)
	for synced := false; !synced; {
		select {
		case ev := <-completed:
			synced = ev.Job.Kind == (worker.SyncEntraTenantArgs{}).Kind()
		case <-deadline:
			t.Fatal("no Entra tenant sync completed within 30s of starting the worker")
		}
	}

	var mirrored int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM app_registrations WHERE entra_tenant_id = $1`, seed.TenantID).Scan(&mirrored); err != nil {
		t.Fatal(err)
	}
	if want := len(graph.Applications(seed.TenantID)); mirrored != want {
		t.Errorf("mirrored %d app registrations, want %d", mirrored, want)
	}
	err = testutil.GatherAndCompare(reg, strings.NewReader(`
# HELP lookout_entra_syncs_total Syncs of Entra tenants, by kind (full, delta or list) and outcome (success, failure, or stopped as the worker stopped).
# TYPE lookout_entra_syncs_total counter
lookout_entra_syncs_total{kind="full",outcome="success"} 1
`), "lookout_entra_syncs_total")
	if err != nil {
		t.Error(err)
	}
	// The scheduler sets the lag on its next run.
	deadline = time.After(30 * time.Second)
	for {
		if n, _ := testutil.GatherAndCount(reg, "lookout_entra_sync_lag_seconds"); n == 1 {
			break
		}
		select {
		case <-completed:
		case <-deadline:
			t.Fatal("lookout_entra_sync_lag_seconds was never set")
		}
	}
}

// registerContoso has an Organization admin register the fake Contoso
// tenant, and returns the keyring its connection is sealed with, the fake
// Graph it's in, and the tenant.
func registerContoso(t *testing.T, pool *pgxpool.Pool) (*secretbox.Keyring, *azure.FakeGraph, azure.FakeTenantSeed) {
	t.Helper()
	ctx := t.Context()
	key := make([]byte, secretbox.KeySize)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	keys, err := secretbox.Parse(base64.StdEncoding.EncodeToString(key))
	if err != nil {
		t.Fatal(err)
	}
	graph := azure.NewFakeGraph()
	var accountID, orgID uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name)
		VALUES ($1, $2, 'Avery') RETURNING id`, uuid.New(), uuid.New()).Scan(&accountID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO organizations (slug, name, created_by) VALUES ('contoso', 'Contoso', $1) RETURNING id`,
		accountID).Scan(&orgID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO organization_members (organization_id, account_id, role) VALUES ($1, $2, 'admin')`, orgID, accountID); err != nil {
		t.Fatal(err)
	}
	seed := azure.FakeTenants[0]
	m := tenancy.Membership{AccountID: accountID, OrgID: orgID, Slug: "contoso", Role: tenancy.RoleAdmin}
	if _, err := entra.New(pool, keys, graph, slog.New(slog.DiscardHandler)).Register(ctx, m, entra.Registration{
		TenantID: seed.TenantID, DisplayName: "Contoso", ClientID: seed.ClientID, ClientSecret: logging.Secret(seed.ClientSecret),
	}); err != nil {
		t.Fatal(err)
	}
	return keys, graph, seed
}

// TestEntraSyncTimeouts covers how long a sync and its job may last: the sync
// for entra.SyncTimeout, and its job for as long again as its syncer may take
// to record a sync that ran out of time, and rescue.Margin, so that a sync
// still recording that isn't rescued (worker.RescueStuckJobsAfter).
func TestEntraSyncTimeouts(t *testing.T) {
	t.Parallel()
	for _, record := range []time.Duration{0, 3 * time.Minute} {
		s := entra.NewSyncer(nil, nil, nil, nil, slog.New(slog.DiscardHandler))
		s.RecordTimeout = record
		want := entra.SyncTimeout + entra.DefaultRecordTimeout + rescue.Margin
		if record > 0 {
			want = entra.SyncTimeout + record + rescue.Margin
		}
		if job := (&worker.SyncEntraTenantWorker{Syncer: s}).Timeout(nil); job != want || s.RecordingTimeout() != want-entra.SyncTimeout-rescue.Margin ||
			job <= worker.RescueStuckJobsAfter {
			t.Errorf("recording in %s: a sync's job may run for %s, want %s", record, job, want)
		}
	}

	pool := dbtest.Pool(t)
	log := slog.New(slog.DiscardHandler)
	keys, graph, seed := registerContoso(t, pool)
	syncer := entra.NewSyncer(pool, keys, graph, nil, log)
	var deadline time.Time
	syncer.OnSynced = func(ctx context.Context, _ uuid.UUID) error {
		deadline, _ = ctx.Deadline()
		return nil
	}
	// River gives the job its own timeout; the sync has less.
	ctx, cancel := context.WithTimeout(t.Context(), entra.SyncTimeout+entra.DefaultRecordTimeout)
	defer cancel()
	start := time.Now()
	if err := (&worker.SyncEntraTenantWorker{Syncer: syncer, Log: log}).Work(ctx,
		&river.Job[worker.SyncEntraTenantArgs]{Args: worker.SyncEntraTenantArgs{TenantID: seed.TenantID}}); err != nil {
		t.Fatal(err)
	}
	if deadline.IsZero() || deadline.After(time.Now().Add(entra.SyncTimeout)) || deadline.Before(start.Add(entra.SyncTimeout)) {
		t.Errorf("the sync had until %s, %s after it began; want %s", deadline, deadline.Sub(start), entra.SyncTimeout)
	}
}
