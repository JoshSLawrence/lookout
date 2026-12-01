package httpapi_test

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/bulk"
)

// bulkScaleRows is how many rows the scale test's bulk action has (§4.2).
const bulkScaleRows = 10000

// statements records the SQL a pool sends, with its arguments.
type statements struct {
	mu   sync.Mutex
	sent []pgx.TraceQueryStartData
}

func (s *statements) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sent = append(s.sent, d)
	return ctx
}

func (*statements) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// take returns, and forgets, what was sent so far.
func (s *statements) take() []pgx.TraceQueryStartData {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.sent
	s.sent = nil
	return out
}

// find is the last statement sent that contains each of parts.
func find(sent []pgx.TraceQueryStartData, parts ...string) (pgx.TraceQueryStartData, bool) {
	for i := len(sent) - 1; i >= 0; i-- {
		ok := true
		for _, p := range parts {
			ok = ok && strings.Contains(sent[i].SQL, p)
		}
		if ok {
			return sent[i], true
		}
	}
	return pgx.TraceQueryStartData{}, false
}

// TestBulkAtTenThousandRows covers a bulk action of 10,000 rows (§4.2,
// §14): preparing it is one statement, whatever the count; each page of its
// rows, the next row to do and its counts are read by index; walking its
// pages gives each row once; its job, cut off midway and started again,
// does no row twice; and Stop halts it with at most a job's rows at once
// still running. It asserts counts and plans, not the clock.
func TestBulkAtTenThousandRows(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	ctx := t.Context()
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	team := h.createTeam(avery, "contoso", "Payments")
	tenant := uuid.New()
	for _, q := range []string{
		`INSERT INTO entra_tenants (tenant_id, organization_id, display_name, client_id, client_secret_key_version,
			client_secret_ciphertext, write_mode, service_principal_id)
		SELECT @tenant, id, 'Contoso', gen_random_uuid(), 1, '\x00', 'tenant_wide', gen_random_uuid() FROM organizations WHERE slug = 'contoso'`,
		`INSERT INTO app_registrations (organization_id, entra_tenant_id, object_id, app_id, display_name)
		SELECT t.organization_id, t.tenant_id, gen_random_uuid(), gen_random_uuid(), 'app ' || lpad(i::text, 5, '0')
		FROM entra_tenants t, generate_series(1, @rows::integer) AS i WHERE t.tenant_id = @tenant`,
		`INSERT INTO claims (app_registration_id, organization_id, team_id, method, claimed_by)
		SELECT id, organization_id, @team, 'organization_admin', @avery FROM app_registrations WHERE entra_tenant_id = @tenant`,
		`INSERT INTO client_secrets (app_registration_id, key_id, display_name, hint, start_at, end_at)
		SELECT id, gen_random_uuid(), 'old', 'abc', now() - interval '1 year', now() - interval '2 days'
		FROM app_registrations WHERE entra_tenant_id = @tenant`,
		`ANALYZE app_registrations, claims, client_secrets`,
	} {
		if _, err := h.pool.Exec(ctx, q, pgx.NamedArgs{"tenant": tenant, "rows": bulkScaleRows, "team": team.Id, "avery": avery.accountID}); err != nil {
			t.Fatal(err)
		}
	}

	// A pool whose statements are recorded, for the bulk action's own.
	traced := &statements{}
	cfg := h.pool.Config()
	cfg.ConnConfig.Tracer = traced
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	svc := bulk.New(pool, nil, nil)
	m := membershipOf(t, h, avery)

	a, err := svc.Prepare(ctx, m, bulk.CleanUpExpired, bulk.Selection{Query: &bulk.Query{}})
	if err != nil {
		t.Fatal(err)
	}
	sent := traced.take()
	inserts := 0
	for _, s := range sent {
		if strings.Contains(s.SQL, "INSERT INTO bulk_action_items") {
			inserts++
		}
	}
	if inserts != 1 || len(sent) > 15 {
		t.Errorf("preparing 10,000 rows sent %d statements, %d of them inserting rows; want one insert, and a few statements whatever the count",
			len(sent), inserts)
	}
	if a.Counts.Total != bulkScaleRows || a.Counts.Waiting != bulkScaleRows || a.ClientSecretsToDelete != bulkScaleRows ||
		a.ConfirmPhrase != "clean up 10,000 expired client secrets" || a.Estimate != bulkScaleRows*bulk.Budget.Every {
		t.Fatalf("prepared %+v, want 10,000 rows waiting, the phrase with the count, and about 37 minutes", a)
	}
	if n := h.count(`SELECT count(*) FROM bulk_action_items WHERE bulk_action_id = $1`, a.ID); n != bulkScaleRows {
		t.Fatalf("stored %d rows, want %d", n, bulkScaleRows)
	}

	// Each page from the middle, the counts and the next row read the rows by
	// index, never all of them.
	h.exec(`ANALYZE bulk_action_items`)
	state := bulk.StateWaiting
	if _, _, err := svc.Items(ctx, m, a.ID, &state, nil, bulkScaleRows/2, 25); err != nil {
		t.Fatal(err)
	}
	sent = traced.take()
	explain := func(what string, s pgx.TraceQueryStartData, ok bool) {
		t.Helper()
		if !ok {
			t.Fatalf("%s: not sent", what)
		}
		rows, err := h.pool.Query(ctx, "EXPLAIN "+s.SQL, s.Args...)
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		plan := strings.Join(lines, "\n")
		if strings.Contains(plan, "Seq Scan on bulk_action_items") || !strings.Contains(plan, "bulk_action_items_") {
			t.Errorf("%s reads every row, want them by index:\n%s", what, plan)
		}
	}
	page, ok := find(sent, "FROM bulk_action_items", "position > ")
	explain("a page of waiting rows from the middle", page, ok)
	counts, ok := find(sent, "FROM bulk_action_items", "GROUP BY state")
	explain("the counts", counts, ok)

	// Walking the pages gives each row once, in the list's order.
	seen := map[uuid.UUID]bool{}
	after, pages := 0, 0
	for {
		items, next, err := svc.Items(ctx, m, a.ID, nil, nil, after, 100)
		if err != nil {
			t.Fatal(err)
		}
		pages++
		for _, it := range items {
			if it.Position != len(seen)+1 || seen[it.ObjectID] {
				t.Fatalf("row %d: position %d, object %s seen before: %v", len(seen)+1, it.Position, it.ObjectID, seen[it.ObjectID])
			}
			seen[it.ObjectID] = true
		}
		if next == 0 {
			break
		}
		after = next
	}
	if len(seen) != bulkScaleRows || pages != bulkScaleRows/100 {
		t.Errorf("walked %d rows in %d pages, want %d in %d", len(seen), pages, bulkScaleRows, bulkScaleRows/100)
	}
	traced.take()

	wantStatus(t, h.startBulk(avery, a.ID, "Clean up 10000 expired client secrets"), http.StatusAccepted)
	// Each row is refused as it's done, quickly, so the job's own
	// bookkeeping is what's measured: Lookout may no longer write there.
	h.exec(`UPDATE entra_tenants SET write_mode = 'read_only' WHERE tenant_id = $1`, tenant)

	var minute atomic.Int64
	budgetClock := time.Now()
	runner := bulk.NewRunner(pool, h.rotator, h.claims, h.teams, h.recorder, nil)
	// Every take finds a full budget: a minute on for each.
	runner.BudgetAt = func() time.Time { return budgetClock.Add(time.Duration(minute.Add(1)) * time.Minute) }
	var mu sync.Mutex
	tries := map[int]int{}
	cutAt, stopAt := bulkScaleRows*3/10, bulkScaleRows*6/10
	runCtx, cut := context.WithCancel(ctx)
	stopNow := make(chan struct{})
	var stopOnce sync.Once
	runner.BeforeRow = func(position int) {
		mu.Lock()
		tries[position]++
		n := len(tries)
		mu.Unlock()
		if n == cutAt {
			cut()
		}
		if n == stopAt {
			stopOnce.Do(func() { close(stopNow) })
		}
	}

	// Cut off midway, as a worker that dies.
	if _, err := runner.Run(runCtx, a.ID); err != nil && runCtx.Err() == nil {
		t.Fatal(err)
	}
	// Rows it was working on wait for their next try; time passes.
	h.exec(`UPDATE bulk_action_items SET not_before = NULL, lease_until = NULL WHERE bulk_action_id = $1 AND state = 'running'`, a.ID)
	next := traced.take()
	take, ok := find(next, "FROM bulk_action_items", "FOR UPDATE SKIP LOCKED")
	explain("the next row to do", take, ok)

	// Started again, then stopped midway.
	done := make(chan error, 1)
	go func() {
		for range 50 {
			wait, err := runner.Run(ctx, a.ID)
			if err != nil || wait == 0 {
				done <- err
				return
			}
		}
		done <- nil
	}()
	select {
	case <-stopNow:
	case err := <-done:
		t.Fatalf("the restarted job ended before it was stopped: %v", err)
	}
	res := h.call(avery, http.MethodPost, bulkActionPath(a.ID)+"/stop", nil)
	wantStatus(t, res, http.StatusOK)
	// Stop has committed: no row is taken after this, and only those
	// running now finish.
	var stopped time.Time
	if err := h.pool.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&stopped); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	got, err := svc.Get(ctx, m, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != bulk.StatusStopped || got.EndedAt == nil || got.Counts.Waiting != 0 || got.Counts.Running != 0 ||
		got.Counts.Failed+got.Counts.NotStarted != bulkScaleRows || got.Counts.NotStarted == 0 || got.ClientSecretsDeleted != 0 {
		t.Fatalf("after the cut, the restart and Stop: %+v, want every row failed, as refused, or not started", got)
	}
	twice := 0
	for pos, n := range tries {
		switch {
		case n > 2:
			t.Errorf("row %d was done %d times", pos, n)
		case n == 2:
			twice++
		}
	}
	// Only the rows cut off as they ran are done again: they never finished.
	if twice > bulk.Parallel {
		t.Errorf("%d rows were done twice, want at most the %d cut off as they ran", twice, bulk.Parallel)
	}
	if n := h.count(`SELECT count(*) FROM bulk_action_items WHERE bulk_action_id = $1 AND state <> 'not_started' AND finished_at > $2`,
		a.ID, stopped); n > bulk.Parallel {
		t.Errorf("%d rows finished after Stop, want at most the %d a job works at once", n, bulk.Parallel)
	}
	if n := h.count(`SELECT count(*) FROM bulk_action_items WHERE bulk_action_id = $1 AND state = 'failed' AND attempts > 2`, a.ID); n != 0 {
		t.Errorf("%d rows taken more than twice", n)
	}
}
