package worker_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/riverqueue/river"

	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bulk"
	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mailconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
	"github.com/JoshSLawrence/lookout-v3/server/internal/worker"
)

// testKeys returns a keyring with a fixed master key, so every call can
// open what another sealed.
func testKeys(t *testing.T) *secretbox.Keyring {
	t.Helper()
	keys, err := secretbox.Parse(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("k"), secretbox.KeySize)))
	if err != nil {
		t.Fatal(err)
	}
	return keys
}

// start starts a worker on pool that sends notifications through mailer,
// and returns its client.
func start(t *testing.T, pool *pgxpool.Pool, mailer mail.Mailer) *river.Client[pgx.Tx] {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	deliverer := notify.NewDeliverer(pool, mailconn.New(pool, testKeys(t)), mailer, log)
	client, err := worker.New(pool, log, prometheus.NewRegistry(), deliverer, nil, nil, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func run(t *testing.T, client *river.Client[pgx.Tx]) {
	t.Helper()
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
}

func TestHeartbeatRunsOnStart(t *testing.T) {
	pool := dbtest.Pool(t)
	client := start(t, pool, &mail.Fake{})
	completed, cancel := client.Subscribe(river.EventKindJobCompleted)
	defer cancel()
	run(t, client)

	select {
	case ev := <-completed:
		if ev.Job.Kind != (worker.HeartbeatArgs{}).Kind() {
			t.Errorf("completed job kind = %q, want heartbeat", ev.Job.Kind)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("no heartbeat job completed within 30s of starting the worker")
	}
}

// An Invitation email recorded by tenancy reaches the Mailer through the
// worker.
func TestWorkerDeliversNotifications(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := t.Context()
	m := tenancy.Membership{Name: "Contoso", Role: tenancy.RoleAdmin}
	if err := pool.QueryRow(ctx, `INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name)
		VALUES (gen_random_uuid(), gen_random_uuid(), 'Avery') RETURNING id`).Scan(&m.AccountID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO organizations (slug, name, created_by) VALUES ('contoso', 'Contoso', $1) RETURNING id`, m.AccountID).Scan(&m.OrgID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO organization_members (organization_id, account_id, role) VALUES ($1, $2, 'admin')`, m.OrgID, m.AccountID); err != nil {
		t.Fatal(err)
	}
	if _, err := mailconn.New(pool, testKeys(t)).Set(ctx, m, mailconn.Settings{
		TenantID: uuid.New(), ClientID: uuid.New(), SenderMailbox: "lookout@contoso.example", ClientSecret: logging.Secret("x"),
	}); err != nil {
		t.Fatal(err)
	}

	mailer := &mail.Fake{}
	client := start(t, pool, mailer)
	completed, cancel := client.Subscribe(river.EventKindJobCompleted)
	defer cancel()
	run(t, client)

	svc := tenancy.New(pool, notify.InvitationMailer{Recorder: notify.NewRecorder(client), PublicBaseURL: "https://lookout.contoso.example"}, slog.New(slog.DiscardHandler))
	if _, err := svc.Invite(ctx, m, "Avery", "dana@fabrikam.example", tenancy.RoleMember); err != nil {
		t.Fatal(err)
	}

	deadline := time.After(30 * time.Second)
	for {
		select {
		case ev := <-completed:
			if ev.Job.Kind != (notify.DeliverArgs{}).Kind() {
				continue
			}
			sent := mailer.Sent()
			if len(sent) != 1 || sent[0].Message.To != "dana@fabrikam.example" {
				t.Fatalf("sent %+v", sent)
			}
			return
		case <-deadline:
			t.Fatal("the worker didn't deliver the Invitation email within 30s")
		}
	}
}

// TestRotationsHaveTheirOwnQueue: rotations, which wait for minutes before
// they write to Key Vault, run on their own queue, so that they never hold up
// the other jobs.
func TestRotationsHaveTheirOwnQueue(t *testing.T) {
	pool := dbtest.Pool(t)
	log := slog.New(slog.DiscardHandler)
	rotator, err := bindings.NewRotator(pool, bindings.RotatorOptions{Keys: testKeys(t)})
	if err != nil {
		t.Fatal(err)
	}
	client, err := worker.New(pool, log, prometheus.NewRegistry(), notify.NewDeliverer(pool, mailconn.New(pool, testKeys(t)), &mail.Fake{}, log),
		nil, rotator, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	completed, cancel := client.Subscribe(river.EventKindJobCompleted)
	defer cancel()
	run(t, client)
	// Of no binding, so there's nothing to do.
	if _, err := client.Insert(t.Context(), bindings.RotateArgs{BindingID: uuid.New()}, nil); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(30 * time.Second)
	for {
		select {
		case ev := <-completed:
			if ev.Job.Kind != (bindings.RotateArgs{}).Kind() {
				continue
			}
			if ev.Job.Queue != bindings.QueueRotations {
				t.Errorf("a rotation ran on the queue %q", ev.Job.Queue)
			}
			return
		case <-deadline:
			t.Fatal("the rotation hadn't run within 30s")
		}
	}
}

// TestBulkActionsHaveTheirOwnQueue: a bulk action's job, which may work
// thousands of rows paced by Entra's budget, runs on its own queue, apart
// from rotations' and the default one, so it never holds up a rotation or a
// sync (bulk-actions.md §8.4).
func TestBulkActionsHaveTheirOwnQueue(t *testing.T) {
	pool := dbtest.Pool(t)
	log := slog.New(slog.DiscardHandler)
	rotator, err := bindings.NewRotator(pool, bindings.RotatorOptions{Keys: testKeys(t)})
	if err != nil {
		t.Fatal(err)
	}
	if q := (bulk.RunArgs{}).InsertOpts().Queue; q != bulk.Queue || q == river.QueueDefault || q == bindings.QueueRotations {
		t.Fatalf("bulk actions' jobs go on the queue %q", q)
	}
	client, err := worker.New(pool, log, prometheus.NewRegistry(), notify.NewDeliverer(pool, mailconn.New(pool, testKeys(t)), &mail.Fake{}, log),
		nil, rotator, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	completed, cancel := client.Subscribe(river.EventKindJobCompleted)
	defer cancel()
	run(t, client)
	// Of no bulk action, so there's nothing to do.
	if _, err := client.Insert(t.Context(), bulk.RunArgs{BulkActionID: uuid.New()}, nil); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(30 * time.Second)
	for {
		select {
		case ev := <-completed:
			if ev.Job.Kind != (bulk.RunArgs{}).Kind() {
				continue
			}
			if ev.Job.Queue != bulk.Queue {
				t.Errorf("a bulk action's job ran on the queue %q", ev.Job.Queue)
			}
			return
		case <-deadline:
			t.Fatal("the bulk action's job hadn't run within 30s")
		}
	}
}
