package httpapi_test

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/migrations"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
)

// TestLifecycleHeadsUpNeverLandsAfterRotated covers a rotation that
// commits after the scheduler has listed a Heads-up as due but before it
// fires it: the scheduler waits for the binding's lock, sees the client
// secret is no longer current, and fires nothing.
func TestLifecycleHeadsUpNeverLandsAfterRotated(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	key, end := b.CurrentClientSecret.KeyId, *b.CurrentClientSecret.EndAt
	clock := h.useClock()
	clock.Set(end.Add(-40*day + time.Hour))

	// A rotation, in another worker, holds the binding's lock and has
	// superseded the client secret, but hasn't committed yet.
	other := dbtest.OtherProcess(t, h.pool)
	tx, err := other.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if _, err := tx.Exec(t.Context(), `SELECT id FROM rotation_bindings WHERE id = $1 FOR NO KEY UPDATE`, b.Id); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(t.Context(), `UPDATE binding_client_secrets SET role = 'superseded', superseded_at = now()
		WHERE binding_id = $1 AND key_id = $2`, b.Id, key); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		_, err := h.lifecycle.Run(t.Context())
		done <- err
	}()
	// Wait until the scheduler is waiting for the binding's lock.
	deadline := time.Now().Add(10 * time.Second)
	waiting := func() int {
		var n int
		if err := other.QueryRow(t.Context(), `SELECT count(*) FROM pg_locks JOIN pg_stat_activity USING (pid)
			WHERE NOT granted AND datname = current_database()`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for waiting() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the scheduler never waited for the binding's lock")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("run the scheduler: %v", err)
	}
	if got := h.occurrences(key); len(got) != 0 {
		t.Errorf("a Heads-up fired after the rotation: %v", got)
	}
	if n := h.eventsAbout(notify.KindHeadsUp, key); n != 0 {
		t.Errorf("%d Heads-up events after the rotation", n)
	}
}

// migrateTo moves the database's schema to version, down or up, as an
// older or newer Lookout would leave it. It migrates as the owner role, as
// `lookout migrate` does, and then grants the app role its privileges on
// whatever tables that version has.
func (h *harness) migrateTo(version int64) {
	h.t.Helper()
	h.migrate(func(p *goose.Provider) error {
		current, err := p.GetDBVersion(h.t.Context())
		if err != nil {
			return err
		}
		if version < current {
			_, err = p.DownTo(h.t.Context(), version)
		} else {
			_, err = p.UpTo(h.t.Context(), version)
		}
		return err
	})
}

// migrateToLatest applies every migration that hasn't been.
func (h *harness) migrateToLatest() {
	h.t.Helper()
	h.migrate(func(p *goose.Provider) error {
		_, err := p.Up(h.t.Context())
		return err
	})
}

func (h *harness) migrate(step func(*goose.Provider) error) {
	h.t.Helper()
	if h.db == nil {
		h.t.Fatal("this harness shares another's database, so it can't migrate it")
	}
	sqlDB := stdlib.OpenDBFromPool(h.db.Owner)
	defer func() { _ = sqlDB.Close() }()
	p, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations.FS)
	if err != nil {
		h.t.Fatal(err)
	}
	if err := step(p); err != nil {
		h.t.Fatalf("migrate: %v", err)
	}
	if err := db.GrantAppRole(h.t.Context(), h.db.Owner, h.db.AppRole); err != nil {
		h.t.Fatal(err)
	}
}

// TestLifecycleUpgradeFiresNothingRetroactively covers deploying scheduled
// events onto a database with a year of history: migration 00018 records
// every offset and expiry that has passed, so the first run fires nothing,
// though without that record it would fire a backlog.
func TestLifecycleUpgradeFiresNothingRetroactively(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	// A binding whose current client secret will be in its Heads-up
	// window, and one whose superseded client secret is in its Deletion
	// warning window.
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	hr := decode[api.RotationBinding](t, res).CurrentClientSecret.KeyId
	ci := o.rotatedBinding(o.build, "ci", api.CreateRotationBindingRequest{}).SupersededClientSecrets[0].KeyId
	prod, old := keyOf(t, o.payroll, "payroll-prod"), keyOf(t, o.payroll, "payroll-old")

	// The database as Lookout before 00018 left it, a year after it first
	// saw everything.
	h.migrateTo(17)
	h.exec(`UPDATE client_secrets SET first_synced_at = first_synced_at - interval '365 days'`)
	h.exec(`UPDATE binding_client_secrets SET added_at = added_at - interval '365 days',
		superseded_at = superseded_at - interval '365 days'`)
	h.exec(`UPDATE binding_client_secrets SET end_at = now() + interval '35 days' WHERE key_id = $1`, hr)

	h.migrateTo(18)
	// Later migrations, which this Lookout needs, change nothing of that.
	h.migrateToLatest()
	if n := h.fire(h.lifecycle); n != 0 {
		t.Errorf("the first run after the upgrade fired %d events", n)
	}
	if n := h.count(`SELECT count(*) FROM notification_events
		WHERE kind IN ('heads_up', 'deletion_warning', 'expiry_warning', 'expired')`); n != 0 {
		t.Errorf("%d scheduled events after the upgrade", n)
	}

	// Without the backfill, that history is a backlog.
	h.exec(`DELETE FROM lifecycle_occurrences`)
	h.fire(h.lifecycle)
	for key, want := range map[uuid.UUID]string{hr: "heads_up:40", ci: "deletion_warning:15", prod: "expiry_warning:30", old: "expired:0"} {
		if got := h.occurrences(key); !slices.Equal(got, []string{want}) {
			t.Errorf("without the backfill, %s fired %v, want %s", key, got, want)
		}
	}
}

// TestLifecycleReleasedConnectionApp covers an app registration that stops
// being an Entra connection's: its client secrets count as first seen
// then, so offsets and expiries that passed while it was one fire nothing.
func TestLifecycleReleasedConnectionApp(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	// The connection's app registration has a client secret that expired a
	// month ago, which Lookout has mirrored for a year.
	key := uuid.New()
	h.exec(`INSERT INTO client_secrets (app_registration_id, key_id, display_name, end_at, first_synced_at)
		VALUES ($1, $2, 'previous connection secret', now() - interval '30 days', now() - interval '365 days')`, o.conn.Id, key)
	h.fire(h.lifecycle)
	if got := h.occurrences(key); len(got) != 0 {
		t.Fatalf("a connection's client secret: %v", got)
	}

	// The Entra connection moves to another app registration.
	h.exec(`UPDATE entra_tenants SET client_id = $1 WHERE tenant_id = $2`, uuid.New(), o.contoso)
	if n := h.count(`SELECT count(*) FROM app_registrations WHERE id = $1 AND connection_released_at IS NOT NULL`, o.conn.Id); n != 1 {
		t.Fatal("replacing the connection didn't record when its app registration stopped being one")
	}
	h.fire(h.lifecycle)
	if got := h.occurrences(key); len(got) != 0 {
		t.Errorf("after the connection moved: %v", got)
	}

	// Counted from when Lookout first synced it, it would have fired.
	h.exec(`UPDATE app_registrations SET connection_released_at = NULL WHERE id = $1`, o.conn.Id)
	h.fire(h.lifecycle)
	if got := h.occurrences(key); !slices.Equal(got, []string{"expired:0"}) {
		t.Errorf("without the anchor: %v", got)
	}
}
