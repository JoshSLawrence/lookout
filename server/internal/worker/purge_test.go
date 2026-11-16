package worker_test

import (
	"log/slog"
	"testing"
	"time"

	"github.com/riverqueue/river"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/session"
	"github.com/JoshSLawrence/lookout-v3/server/internal/worker"
)

func TestPurgeSignInAttemptsDeletesOnlyExpiredOnes(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := t.Context()
	for _, a := range []struct {
		token   string
		seconds int32
	}{{"expired", -60}, {"live", 600}} {
		err := dbq.New(pool).CreateSignInAttempt(ctx, dbq.CreateSignInAttemptParams{
			TokenHash: session.Hash(a.token), State: "s", Nonce: "n", CodeVerifier: "v", LifetimeSeconds: a.seconds,
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	w := &worker.PurgeSignInAttemptsWorker{Queries: dbq.New(pool), Log: slog.New(slog.DiscardHandler)}
	if err := w.Work(ctx, &river.Job[worker.PurgeSignInAttemptsArgs]{}); err != nil {
		t.Fatalf("Work: %v", err)
	}

	var left []string
	rows, err := pool.Query(ctx, "SELECT CASE WHEN token_hash = $1 THEN 'live' ELSE 'expired' END FROM sign_in_attempts", session.Hash("live"))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		left = append(left, s)
	}
	if len(left) != 1 || left[0] != "live" {
		t.Errorf("attempts left = %v, want only the live one", left)
	}
}

func TestPurgeNotificationsDeletesOnlyOldEvents(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := t.Context()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO accounts (id, entra_tenant_id, entra_object_id, display_name)
		VALUES ('00000000-0000-4000-8000-000000000001', gen_random_uuid(), gen_random_uuid(), 'A')`)
	exec(`INSERT INTO organizations (id, slug, name, created_by)
		VALUES ('00000000-0000-4000-8000-000000000002', 'contoso', 'Contoso', '00000000-0000-4000-8000-000000000001')`)
	for name, age := range map[string]time.Duration{"old": notify.RetentionPeriod + time.Hour, "recent": notify.RetentionPeriod - time.Hour} {
		exec(`WITH ev AS (
				INSERT INTO notification_events (organization_id, kind, data, created_at)
				VALUES ('00000000-0000-4000-8000-000000000002', $1, '{}', now() - make_interval(secs => $2))
				RETURNING id, organization_id)
			INSERT INTO notification_deliveries (event_id, organization_id, recipient, recipient_key)
			SELECT id, organization_id, 'x@contoso.example', 'x@contoso.example' FROM ev`, name, age.Seconds())
	}

	w := &worker.PurgeNotificationsWorker{Queries: dbq.New(pool), Log: slog.New(slog.DiscardHandler)}
	if err := w.Work(ctx, &river.Job[worker.PurgeNotificationsArgs]{}); err != nil {
		t.Fatalf("Work: %v", err)
	}
	var kinds string
	var deliveries int
	if err := pool.QueryRow(ctx, `SELECT string_agg(kind, ','), (SELECT count(*) FROM notification_deliveries) FROM notification_events`).Scan(&kinds, &deliveries); err != nil {
		t.Fatal(err)
	}
	if kinds != "recent" || deliveries != 1 {
		t.Errorf("left events %q and %d deliveries, want only the recent event and its delivery", kinds, deliveries)
	}
}
