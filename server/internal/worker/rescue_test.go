package worker_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/JoshSLawrence/lookout-v3/server/internal/vaulthealth"
)

// TestCrashedWorkersChecksAreRescued covers a worker that died while it
// checked vaults. Its jobs stay running, so nothing can queue another check of
// those vaults, until the worker that's left rescues them, about 5 minutes
// after they began. Then a check of the vault can be queued again, and is
// made.
func TestCrashedWorkersChecksAreRescued(t *testing.T) {
	t.Parallel()
	sc := newVaultsScene(t)
	ctx := t.Context()
	stale, recent := sc.vault("payments", sc.org, sc.writer), sc.vault("recent", sc.org, sc.writer)
	client, events := sc.worker(prometheus.NewRegistry())
	// As a worker that died leaves a check: running, on its one attempt.
	crashed := func(vault uuid.UUID, ago string) int64 {
		t.Helper()
		res, err := client.Insert(ctx, vaulthealth.CheckVaultArgs{VaultID: vault, IfDue: true}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := sc.pool.Exec(ctx, `UPDATE river_job SET state = 'running', attempt = 1, attempted_at = now() - $2::interval,
			attempted_by = ARRAY['a-worker-that-died'] WHERE id = $1`, res.Job.ID, ago); err != nil {
			t.Fatal(err)
		}
		return res.Job.ID
	}
	staleJob, recentJob := crashed(stale, "5 minutes 15 seconds"), crashed(recent, "4 minutes")
	queue := func(vault uuid.UUID) *rivertype.JobInsertResult {
		t.Helper()
		res, err := client.Insert(ctx, vaulthealth.CheckVaultArgs{VaultID: vault, IfDue: true}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if res := queue(stale); !res.UniqueSkippedAsDuplicate || res.Job.ID != staleJob {
		t.Fatalf("a check was queued beside the crashed one: %+v", res.Job)
	}

	run(t, client)
	state := func(id int64) (string, string) {
		t.Helper()
		var state, last string
		if err := sc.pool.QueryRow(ctx, `SELECT state::text, coalesce(errors[array_length(errors, 1)]->>'error', '')
			FROM river_job WHERE id = $1`, id).Scan(&state, &last); err != nil {
			t.Fatal(err)
		}
		return state, last
	}
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		if s, _ := state(staleJob); s != "running" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the check a worker that died began 5 minutes ago wasn't rescued within 30s")
		}
	}
	// It had its one attempt, so it's discarded, not run again: the scheduler
	// queues the next check, as the vault is still due.
	if s, last := state(staleJob); s != "discarded" || last != "Stuck job rescued by JobRescuer" {
		t.Errorf("the rescued check is %s, with the error %q", s, last)
	}
	// The rescue that took it looked at this one too, and left it.
	if s, _ := state(recentJob); s != "running" {
		t.Errorf("the check a worker that died began 4 minutes ago is %s, not running", s)
	}

	// The scheduler may have queued it first.
	res := queue(stale)
	if res.Job.ID == staleJob {
		t.Fatalf("the rescued check still keeps another from being queued: %+v", res.Job)
	}
	await(t, events, "the check queued after the rescue", func(ev *river.Event) bool {
		return ev.Job.ID == res.Job.ID
	})
	if sc.keyVault.count("payments") != 1 || sc.keyVault.count("recent") != 0 {
		t.Errorf("%d and %d checks", sc.keyVault.count("payments"), sc.keyVault.count("recent"))
	}
}
