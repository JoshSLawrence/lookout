package keycheck_test

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout/server/internal/keycheck"
)

func newKey(t *testing.T) string {
	t.Helper()
	b := make([]byte, secretbox.KeySize)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(b)
}

func keyring(t *testing.T, value string) *secretbox.Keyring {
	t.Helper()
	k, err := secretbox.Parse(value)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func verify(t *testing.T, pool *pgxpool.Pool, keys *secretbox.Keyring) error {
	t.Helper()
	return keycheck.Verify(t.Context(), pool, keys, slog.New(slog.DiscardHandler))
}

func countChecks(t *testing.T, pool *pgxpool.Pool) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM master_key_checks`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func wantMismatch(t *testing.T, err error, version string) {
	t.Helper()
	if !errors.Is(err, keycheck.ErrMismatch) || !strings.Contains(err.Error(), "master key version "+version) ||
		!strings.Contains(err.Error(), secretbox.EnvKey) {
		t.Errorf("Verify = %v, want ErrMismatch naming master key version %s and %s", err, version, secretbox.EnvKey)
	}
}

// A fresh install records a key check value for every version in the
// keyring, as the app role; after that, the same keyring passes and one
// with another key for a version doesn't.
func TestFreshInstall(t *testing.T) {
	pool := dbtest.Pool(t)
	a, m := newKey(t), newKey(t)
	keys := keyring(t, "2:"+a+",1:"+m)
	if err := verify(t, pool, keys); err != nil {
		t.Fatalf("first start: %v", err)
	}
	if n := countChecks(t, pool); n != 2 {
		t.Fatalf("%d key check values recorded, want 2", n)
	}
	if err := verify(t, pool, keys); err != nil {
		t.Errorf("second start: %v", err)
	}
	wantMismatch(t, verify(t, pool, keyring(t, "2:"+newKey(t)+",1:"+m)), "2")
	wantMismatch(t, verify(t, pool, keyring(t, "2:"+a+",1:"+newKey(t))), "1")
}

// A keyring refused for one version records nothing for the others: with
// version 1's key check value recorded, api starting with a new version 2
// and the wrong version 1 key refuses, and leaves version 2 free, so the
// right keyring, with another new version 2 key, still starts.
func TestRefusedStartRecordsNothing(t *testing.T) {
	pool := dbtest.Pool(t)
	b := newKey(t)
	if err := verify(t, pool, keyring(t, "1:"+b)); err != nil {
		t.Fatalf("first start: %v", err)
	}
	err := verify(t, pool, keyring(t, "2:"+newKey(t)+",1:"+newKey(t)))
	wantMismatch(t, err, "1")
	for _, want := range []string{"recorded for master key version 1 at", "don't discard it", "docs/self-hosting/troubleshooting.md"} {
		if err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("error %q doesn't say %q", err, want)
		}
	}
	if n := countChecks(t, pool); n != 1 {
		t.Fatalf("the refused start left %d key check values, want 1", n)
	}
	if err := verify(t, pool, keyring(t, "2:"+newKey(t)+",1:"+b)); err != nil {
		t.Errorf("the right keyring after a refused start: %v", err)
	}
}

// A wrong key for a version nothing is sealed with yet, as when rotating:
// api records version 2's key check value, and a worker with another
// version 2 key refuses to start, rather than reseal everything under it.
func TestWrongKeyForANewVersion(t *testing.T) {
	pool := dbtest.Pool(t)
	m := newKey(t)
	if err := verify(t, pool, keyring(t, "2:"+newKey(t)+",1:"+m)); err != nil {
		t.Fatalf("api: %v", err)
	}
	wantMismatch(t, verify(t, pool, keyring(t, "2:"+newKey(t)+",1:"+m)), "2")
}

// A start refused while recording records nothing. Process B holds new
// keys for versions 4 and 3 and finds neither recorded. Before B records
// them, process A records its own version 3 key check value. B records
// version 4, then finds A's version 3 and refuses, and must leave version 4
// free, not tied to B's key.
func TestRefusedWhileRecordingRecordsNothing(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := t.Context()

	// A's version 3 key check value, recorded in a scratch deployment.
	scratch := dbtest.Pool(t)
	if err := verify(t, scratch, keyring(t, "3:"+newKey(t))); err != nil {
		t.Fatalf("A in the scratch deployment: %v", err)
	}
	var aCheck []byte
	if err := scratch.QueryRow(ctx, `SELECT check_value FROM master_key_checks WHERE version = 3`).Scan(&aCheck); err != nil {
		t.Fatal(err)
	}

	// A is recording version 3 but hasn't committed, so B finds neither
	// version recorded, and waits for A when it records version 3.
	// A is another process, with connections of its own, which also
	// watches for B to wait.
	other := dbtest.OtherProcess(t, pool)
	a, err := other.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.Rollback(ctx) }()
	if _, err := a.Exec(ctx, `INSERT INTO master_key_checks (version, check_value) VALUES (3, $1)`, aCheck); err != nil {
		t.Fatal(err)
	}
	bKeys := keyring(t, "4:"+newKey(t)+",3:"+newKey(t))
	done := make(chan error, 1)
	go func() { done <- keycheck.Verify(ctx, pool, bKeys, slog.New(slog.DiscardHandler)) }()
	for waiting := false; !waiting; {
		select {
		case err := <-done:
			t.Fatalf("B finished before A recorded version 3: %v", err)
		case <-time.After(10 * time.Millisecond):
		}
		if err := other.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock')`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	wantMismatch(t, <-done, "3")
	if n := countChecks(t, pool); n != 1 {
		t.Errorf("B's refused start left %d key check values, want only A's 1", n)
	}
}

// api and worker starting together with a version neither has recorded
// agree on one key check value: with the same keyring both start, and with
// different keys for it exactly one does.
func TestRaceForTheFirstKeyCheckValue(t *testing.T) {
	for _, tc := range []struct {
		name     string
		sameKeys bool
	}{{"same keyring", true}, {"different keys", false}} {
		t.Run(tc.name, func(t *testing.T) {
			pool := dbtest.Pool(t)
			apiKeys := keyring(t, newKey(t))
			workerKeys := apiKeys
			if !tc.sameKeys {
				workerKeys = keyring(t, newKey(t))
			}
			errs := make([]error, 2)
			var start, wg sync.WaitGroup
			start.Add(1)
			for i, keys := range []*secretbox.Keyring{apiKeys, workerKeys} {
				wg.Add(1)
				go func() {
					defer wg.Done()
					start.Wait()
					errs[i] = keycheck.Verify(t.Context(), pool, keys, slog.New(slog.DiscardHandler))
				}()
			}
			start.Done()
			wg.Wait()

			failed := 0
			for _, err := range errs {
				if err != nil {
					if !errors.Is(err, keycheck.ErrMismatch) {
						t.Errorf("Verify = %v, want nil or ErrMismatch", err)
					}
					failed++
				}
			}
			if want := map[bool]int{true: 0, false: 1}[tc.sameKeys]; failed != want {
				t.Errorf("%d of 2 failed to start, want %d: %v", failed, want, errs)
			}
			if n := countChecks(t, pool); n != 1 {
				t.Errorf("%d key check values recorded, want 1", n)
			}
		})
	}
}

// The app role, which api and worker connect as, may read and record key
// check values, but not change or remove them.
func TestAppRoleCannotChangeKeyCheckValues(t *testing.T) {
	d := dbtest.Migrated(t)
	if err := verify(t, d.App, keyring(t, newKey(t))); err != nil {
		t.Fatalf("as the app role: %v", err)
	}
	for _, stmt := range []string{
		`UPDATE master_key_checks SET check_value = '\x00'`,
		`DELETE FROM master_key_checks`,
		`TRUNCATE master_key_checks`,
	} {
		_, err := d.App.Exec(t.Context(), stmt)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
			t.Errorf("app role: %s: err = %v, want insufficient_privilege", stmt, err)
		}
	}
}
