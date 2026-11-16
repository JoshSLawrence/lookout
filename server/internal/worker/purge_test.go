package worker_test

import (
	"log/slog"
	"testing"

	"github.com/riverqueue/river"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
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
