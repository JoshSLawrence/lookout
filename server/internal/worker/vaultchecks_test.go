package worker_test

import (
	"context"
	"fmt"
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
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/keyvaults"
	"github.com/JoshSLawrence/lookout-v3/server/internal/kvconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mailconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/vaulthealth"
	"github.com/JoshSLawrence/lookout-v3/server/internal/worker"
)

// vaultsScene is a database with an Organization, and a fake Key Vault that the
// workers started on it share.
type vaultsScene struct {
	t        *testing.T
	pool     *pgxpool.Pool
	keyVault *stallingKeyVault
	org      uuid.UUID
	// writer is a Key Vault connection.
	writer uuid.UUID
	client uuid.UUID
}

func newVaultsScene(t *testing.T) *vaultsScene {
	t.Helper()
	sc := &vaultsScene{
		t: t, pool: dbtest.Pool(t), client: uuid.New(), writer: uuid.New(),
		keyVault: &stallingKeyVault{KeyVault: azure.NewFakeKeyVault(), checks: map[string]int{}, stalled: make(chan string, 100)},
	}
	sc.org = sc.organization("contoso")
	sc.connection(sc.org, sc.writer)
	return sc
}

func (sc *vaultsScene) organization(slug string) uuid.UUID {
	sc.t.Helper()
	var id uuid.UUID
	if err := sc.pool.QueryRow(sc.t.Context(), `WITH a AS (
			INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name) VALUES (gen_random_uuid(), gen_random_uuid(), 'Avery') RETURNING id
		), o AS (
			INSERT INTO organizations (slug, name, created_by) SELECT $1, $1, id FROM a RETURNING id, created_by
		) INSERT INTO organization_members (organization_id, account_id, role) SELECT id, created_by, 'admin' FROM o RETURNING organization_id`, slug).Scan(&id); err != nil {
		sc.t.Fatal(err)
	}
	return id
}

func (sc *vaultsScene) connection(org, id uuid.UUID) {
	sc.t.Helper()
	version, sealed, err := kvconn.SealClientSecret(testKeys(sc.t), id, logging.Secret("secret"))
	if err != nil {
		sc.t.Fatal(err)
	}
	sc.exec(`INSERT INTO key_vault_connections (id, organization_id, display_name, tenant_id, client_id, client_secret_key_version, client_secret_ciphertext)
		VALUES ($1, $2, 'Writer', gen_random_uuid(), $3, $4, $5)`, id, org, sc.client, version, sealed)
}

func (sc *vaultsScene) exec(query string, args ...any) {
	sc.t.Helper()
	if _, err := sc.pool.Exec(sc.t.Context(), query, args...); err != nil {
		sc.t.Fatal(err)
	}
}

// vault registers a vault that was never checked, reached with a connection.
func (sc *vaultsScene) vault(name string, org, connection uuid.UUID) uuid.UUID {
	sc.t.Helper()
	var id uuid.UUID
	if err := sc.pool.QueryRow(sc.t.Context(), `INSERT INTO registered_vaults (organization_id, name, vault_uri, key_vault_connection_id)
		VALUES ($1, $2, 'https://' || $2 || '.vault.azure.net/', $3) RETURNING id`, org, name, connection).Scan(&id); err != nil {
		sc.t.Fatal(err)
	}
	return id
}

// checks are the services a worker process checks with.
func (sc *vaultsScene) checks(pool *pgxpool.Pool, m *vaulthealth.Metrics) *worker.VaultChecks {
	sc.t.Helper()
	log := slog.New(slog.DiscardHandler)
	jobs, err := river.NewClient(riverpgxv5.New(pool), &river.Config{Logger: log})
	if err != nil {
		sc.t.Fatal(err)
	}
	c := &worker.VaultChecks{
		Vaults:      keyvaults.New(pool, testKeys(sc.t), sc.keyVault, jobs, nil, log),
		Connections: kvconn.New(pool, testKeys(sc.t), sc.keyVault, jobs, log),
	}
	c.Vaults.Metrics, c.Connections.Metrics = m, m
	return c
}

// worker is a worker process, not yet started, and the events of its jobs that
// end.
func (sc *vaultsScene) worker(reg prometheus.Registerer) (*river.Client[pgx.Tx], <-chan *river.Event) {
	sc.t.Helper()
	pool := dbtest.OtherProcess(sc.t, sc.pool)
	log := slog.New(slog.DiscardHandler)
	m, err := vaulthealth.NewMetrics(reg)
	if err != nil {
		sc.t.Fatal(err)
	}
	client, err := worker.New(pool, log, reg, notify.NewDeliverer(pool, mailconn.New(pool, testKeys(sc.t)), &mail.Fake{}, log),
		nil, nil, nil, nil, nil, sc.checks(pool, m))
	if err != nil {
		sc.t.Fatal(err)
	}
	events, cancel := client.Subscribe(river.EventKindJobCompleted, river.EventKindJobFailed, river.EventKindJobCancelled)
	sc.t.Cleanup(cancel)
	return client, events
}

// await waits for events until done, which each is passed to.
func await(t *testing.T, events <-chan *river.Event, what string, done func(*river.Event) bool) {
	t.Helper()
	deadline := time.After(30 * time.Second)
	for {
		select {
		case ev := <-events:
			if done(ev) {
				return
			}
		case <-deadline:
			t.Fatalf("%s: not within 30s", what)
		}
	}
}

// stallingKeyVault is a fake Key Vault, some of whose vaults don't answer.
type stallingKeyVault struct {
	azure.KeyVault
	mu     sync.Mutex
	stall  string
	checks map[string]int
	// stalled has the name of each vault that's called and doesn't answer.
	stalled chan string
}

func (k *stallingKeyVault) setStall(name string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.stall = name
}

func (k *stallingKeyVault) count(name string) int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.checks[name]
}

func (k *stallingKeyVault) Tenant(c azure.Credentials) azure.TenantKeyVault {
	return stallingTenantKeyVault{TenantKeyVault: k.KeyVault.Tenant(c), k: k}
}

type stallingTenantKeyVault struct {
	azure.TenantKeyVault
	k *stallingKeyVault
}

func (s stallingTenantKeyVault) Check(ctx context.Context, v azure.VaultURI, name string) (azure.SecretState, error) {
	s.k.mu.Lock()
	s.k.checks[v.Name]++
	stall := s.k.stall == v.Name
	s.k.mu.Unlock()
	if stall {
		s.k.stalled <- v.Name
		<-ctx.Done()
		return azure.SecretState{}, ctx.Err()
	}
	return s.TenantKeyVault.Check(ctx, v, name)
}

// TestWorkerChecksVaults runs the real River worker: what's due a check is
// checked as it starts, and counted.
func TestWorkerChecksVaults(t *testing.T) {
	t.Parallel()
	sc := newVaultsScene(t)
	sc.vault("payments", sc.org, sc.writer)
	// Checked a moment ago, so not due.
	fresh := sc.vault("fresh", sc.org, sc.writer)
	sc.exec(`UPDATE registered_vaults SET last_tested_at = now(), last_tested_client_id = $2 WHERE id = $1`, fresh, sc.client)
	reg := prometheus.NewRegistry()
	client, events := sc.worker(reg)
	run(t, client)
	done := map[string]bool{}
	await(t, events, "the checks", func(ev *river.Event) bool {
		done[ev.Job.Kind] = true
		// What the scheduler queues is checked only if it's still due.
		if ev.Job.Queue == vaulthealth.Queue && !strings.Contains(string(ev.Job.EncodedArgs), `"ifDue": true`) {
			t.Errorf("the scheduler queued %s with %s", ev.Job.Kind, ev.Job.EncodedArgs)
		}
		return done[vaulthealth.CheckVaultArgs{}.Kind()] && done[vaulthealth.CheckConnectionArgs{}.Kind()]
	})
	var healthy int
	if err := sc.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM registered_vaults WHERE last_tested_client_id = $1 AND last_test_problem IS NULL)
		+ (SELECT count(*) FROM key_vault_connections WHERE last_checked_at IS NOT NULL AND last_check_problem IS NULL)`, sc.client).Scan(&healthy); err != nil {
		t.Fatal(err)
	}
	if healthy != 3 || sc.keyVault.count("payments") != 1 || sc.keyVault.count("fresh") != 0 {
		t.Errorf("%d healthy; %d and %d checks", healthy, sc.keyVault.count("payments"), sc.keyVault.count("fresh"))
	}
	if n, err := testutil.GatherAndCount(reg, "lookout_vault_checks_total"); err != nil || n != 2 {
		t.Errorf("%d counters, %v", n, err)
	}
}

// TestSlowVaultDelaysNothing covers a vault that doesn't answer: the checks of
// the others, in its Organization and another, and the other jobs, go on.
func TestSlowVaultDelaysNothing(t *testing.T) {
	t.Parallel()
	sc := newVaultsScene(t)
	elsewhere, theirs := sc.organization("fabrikam"), uuid.New()
	sc.connection(elsewhere, theirs)
	sc.vault("slow", sc.org, sc.writer)
	sc.vault("quick", sc.org, sc.writer)
	for i := range 20 {
		sc.vault(fmt.Sprintf("other-%d", i), elsewhere, theirs)
	}
	sc.keyVault.setStall("slow")
	client, events := sc.worker(prometheus.NewRegistry())
	if err := client.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	checked, heart := 0, false
	await(t, events, "the other checks", func(ev *river.Event) bool {
		heart = heart || ev.Job.Kind == worker.HeartbeatArgs{}.Kind()
		if ev.Job.Kind == (vaulthealth.CheckVaultArgs{}).Kind() {
			checked++
		}
		return checked == 21 && heart
	})
	select {
	case <-sc.keyVault.stalled:
	case <-time.After(30 * time.Second):
		t.Fatal("the slow vault wasn't checked")
	}
	var tested int
	if err := sc.pool.QueryRow(t.Context(), `SELECT count(*) FROM registered_vaults WHERE last_tested_at IS NOT NULL AND last_test_problem IS NULL`).Scan(&tested); err != nil {
		t.Fatal(err)
	}
	if tested != 21 {
		t.Errorf("%d vaults checked while one doesn't answer, want 21", tested)
	}

	// The worker stops mid-check: that says nothing of the vault, and another
	// worker checks it.
	stop(t, client)
	var recorded int
	if err := sc.pool.QueryRow(t.Context(), `SELECT count(*) FROM registered_vaults WHERE name = 'slow' AND last_tested_at IS NOT NULL`).Scan(&recorded); err != nil {
		t.Fatal(err)
	}
	if recorded != 0 {
		t.Error("a check that was stopped was recorded")
	}
	sc.keyVault.setStall("")
	again, events := sc.worker(prometheus.NewRegistry())
	run(t, again)
	await(t, events, "the stopped check", func(ev *river.Event) bool { return ev.Job.Kind == (vaulthealth.CheckVaultArgs{}).Kind() })
	if err := sc.pool.QueryRow(t.Context(), `SELECT count(*) FROM registered_vaults WHERE name = 'slow' AND last_tested_at IS NOT NULL AND last_test_problem IS NULL`).Scan(&recorded); err != nil {
		t.Fatal(err)
	}
	if recorded != 1 {
		t.Error("the next worker didn't check it")
	}
}

// stop stops a worker at once, as its process ending does.
func stop(t *testing.T, client *river.Client[pgx.Tx]) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := client.StopAndCancel(ctx); err != nil {
		t.Errorf("stop worker: %v", err)
	}
}

// TestOneCheckOfAVault covers River's part of what a check relies on: there's
// one of a vault at a time, whoever asks for it, when, and from which process,
// even one that's scheduled for later or running; and one worker runs it.
func TestOneCheckOfAVault(t *testing.T) {
	t.Parallel()
	sc := newVaultsScene(t)
	id, other := sc.vault("payments", sc.org, sc.writer), sc.vault("other", sc.org, sc.writer)
	ctx := t.Context()
	one, oneEvents := sc.worker(prometheus.NewRegistry())
	two, twoEvents := sc.worker(prometheus.NewRegistry())

	for _, state := range []string{"available", "scheduled", "running", "retryable", "pending"} {
		first, err := one.Insert(ctx, vaulthealth.CheckVaultArgs{VaultID: id, IfDue: true}, &river.InsertOpts{ScheduledAt: time.Now().Add(time.Hour)})
		if err != nil || first.UniqueSkippedAsDuplicate {
			t.Fatalf("%s: %+v, %v", state, first, err)
		}
		if first.Job.Queue != vaulthealth.Queue || first.Job.MaxAttempts != 1 || first.Job.State != rivertype.JobStateScheduled {
			t.Errorf("queued as %+v", first.Job)
		}
		sc.exec(`UPDATE river_job SET state = $2::river_job_state, attempted_at = now(), attempt = 1 WHERE id = $1`, first.Job.ID, state)
		second, err := two.Insert(ctx, vaulthealth.CheckVaultArgs{VaultID: id}, nil)
		if err != nil || !second.UniqueSkippedAsDuplicate || second.Job.ID != first.Job.ID {
			t.Errorf("beside a check that's %s: %+v, %v", state, second, err)
		}
		different, err := two.Insert(ctx, vaulthealth.CheckVaultArgs{VaultID: other}, nil)
		if err != nil || different.UniqueSkippedAsDuplicate {
			t.Errorf("another vault's, beside a check that's %s: %+v, %v", state, different, err)
		}
		sc.exec(`DELETE FROM river_job`)
	}

	// Many ask at once, in transactions of their own.
	var wg sync.WaitGroup
	for i := range 20 {
		client := []*river.Client[pgx.Tx]{one, two}[i%2]
		wg.Go(func() {
			if _, err := client.Insert(ctx, vaulthealth.CheckConnectionArgs{ConnectionID: sc.writer, IfDue: i%3 == 0}, nil); err != nil {
				t.Error(err)
			}
			if _, err := client.Insert(ctx, vaulthealth.CheckVaultArgs{VaultID: id, IfDue: i%3 == 0}, nil); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	var jobs int
	if err := sc.pool.QueryRow(ctx, `SELECT count(*) FROM river_job`).Scan(&jobs); err != nil {
		t.Fatal(err)
	}
	if jobs != 2 {
		t.Errorf("%d jobs queued, want 2", jobs)
	}

	// Two workers run it, and whatever both find due, once.
	sc.exec(`DELETE FROM river_job`)
	run(t, one)
	run(t, two)
	ran := []string{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for len(ran) < 3 {
			var ev *river.Event
			select {
			case ev = <-oneEvents:
			case ev = <-twoEvents:
			case <-time.After(30 * time.Second):
				return
			}
			if ev.Job.Queue == vaulthealth.Queue {
				ran = append(ran, ev.Job.Kind)
			}
		}
	}()
	<-done
	slices.Sort(ran)
	if want := []string{"check_key_vault_connection", "check_vault", "check_vault"}; !slices.Equal(ran, want) {
		t.Errorf("ran %v, want %v", ran, want)
	}
	if sc.keyVault.count("payments") != 1 || sc.keyVault.count("other") != 1 {
		t.Errorf("%d and %d checks", sc.keyVault.count("payments"), sc.keyVault.count("other"))
	}
}

// TestVaultCheckTimeouts covers how long a job may run: longer than the calls it
// makes, so that what they find is recorded.
func TestVaultCheckTimeouts(t *testing.T) {
	t.Parallel()
	vault := (&worker.CheckVaultWorker{}).Timeout(nil)
	connection := (&worker.CheckConnectionWorker{}).Timeout(nil)
	if vault != connection || vault < 2*azure.RequestTimeout+10*time.Second {
		t.Errorf("%s and %s", vault, connection)
	}
}

// TestVaultCheckSchedule covers how often the worker looks for what's due: every
// minute, or a check 10 minutes after another would be up to 20.
func TestVaultCheckSchedule(t *testing.T) {
	t.Parallel()
	now := time.Now()
	if next := worker.VaultCheckSchedule.Next(now); !next.Equal(now.Add(time.Minute)) {
		t.Errorf("%s after a look", next.Sub(now))
	}
}

// TestCheckOfAVaultThatIsGone covers a job queued before its vault or connection
// was removed: it's no failure.
func TestCheckOfAVaultThatIsGone(t *testing.T) {
	t.Parallel()
	sc := newVaultsScene(t)
	c := *sc.checks(sc.pool, nil)
	for _, due := range []bool{true, false} {
		if err := (&worker.CheckVaultWorker{Checks: c}).Work(t.Context(), &river.Job[vaulthealth.CheckVaultArgs]{Args: vaulthealth.CheckVaultArgs{VaultID: uuid.New(), IfDue: due}}); err != nil {
			t.Error(err)
		}
		if err := (&worker.CheckConnectionWorker{Checks: c}).Work(t.Context(), &river.Job[vaulthealth.CheckConnectionArgs]{Args: vaulthealth.CheckConnectionArgs{ConnectionID: uuid.New(), IfDue: due}}); err != nil {
			t.Error(err)
		}
	}
}

// TestHealthEmailsOfWorkers runs two real River workers against a connection that
// gets no token, checked before its vaults and after them: whichever worker runs
// which check, and in whatever order, Organization admins are emailed once, and
// once more when it works again; and the workers deliver it.
func TestHealthEmailsOfWorkers(t *testing.T) {
	t.Parallel()
	for what, connectionDue := range map[string]bool{"the connection's check is due too": true, "its vaults' ask for it": false} {
		// One at a time: each has two workers, with pools of their own.
		t.Run(what, func(t *testing.T) {
			sc := newVaultsScene(t)
			for i := range 5 {
				sc.vault(fmt.Sprintf("vault-%d", i), sc.org, sc.writer)
			}
			if !connectionDue {
				sc.exec(`UPDATE key_vault_connections SET last_checked_at = now()`)
			}
			fake, ok := sc.keyVault.KeyVault.(*azure.FakeKeyVault)
			if !ok {
				t.Fatal("it isn't the fake")
			}
			sc.exec(`UPDATE key_vault_connections SET client_secret_set_at = now() - interval '1 day'`)
			fake.RejectConnection(sc.client, azure.ProblemAppNotFound)
			one, oneEvents := sc.worker(prometheus.NewRegistry())
			two, twoEvents := sc.worker(prometheus.NewRegistry())
			events := make(chan *river.Event)
			done := make(chan struct{})
			t.Cleanup(func() { close(done) })
			for _, from := range []<-chan *river.Event{oneEvents, twoEvents} {
				go func() {
					for ev := range from {
						select {
						case events <- ev:
						case <-done:
							return
						}
					}
				}()
			}
			run(t, one)
			run(t, two)
			idle := func(what string) {
				t.Helper()
				await(t, events, what, func(*river.Event) bool {
					var left int
					if err := sc.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM river_job WHERE queue = $1 OR kind = 'deliver_notification')
						- (SELECT count(*) FROM river_job WHERE (queue = $1 OR kind = 'deliver_notification') AND state = 'completed')`, vaulthealth.Queue).Scan(&left); err != nil {
						t.Fatal(err)
					}
					var checked int
					if err := sc.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM registered_vaults WHERE last_tested_at IS NOT NULL)
						+ (SELECT count(*) FROM river_job WHERE kind = 'check_key_vault_connection' AND state = 'completed')`).Scan(&checked); err != nil {
						t.Fatal(err)
					}
					return left == 0 && checked >= 6
				})
			}
			emails := func(what string, want ...string) {
				t.Helper()
				rows, err := sc.pool.Query(t.Context(), `SELECT kind || ' ' || (data->>'name') || ', of ' || coalesce(data->>'vaults', '') FROM notification_events ORDER BY created_at`)
				if err != nil {
					t.Fatal(err)
				}
				got, err := pgx.CollectRows(rows, pgx.RowTo[string])
				if err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(got, want) {
					t.Errorf("%s: %q, want %q", what, got, want)
				}
			}
			idle("the checks")
			failing := "check_failing Writer, of vault-0, vault-1, vault-2, vault-3, vault-4"
			emails("failing", failing)

			fake.RejectConnection(sc.client, "")
			if _, err := one.Insert(t.Context(), vaulthealth.CheckConnectionArgs{ConnectionID: sc.writer}, nil); err != nil {
				t.Fatal(err)
			}
			idle("the checks again")
			emails("works again", failing, "check_recovered Writer, of ")
			var lifted int
			if err := sc.pool.QueryRow(t.Context(), `SELECT count(*) FROM registered_vaults WHERE last_test_problem IS NULL AND failing_since IS NULL`).Scan(&lifted); err != nil {
				t.Fatal(err)
			}
			if lifted != 5 {
				t.Errorf("%d vaults lifted", lifted)
			}
		})
	}
}
