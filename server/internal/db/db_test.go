package db_test

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
)

// CheckSchema tells a database `lookout migrate` never ran against, or
// hasn't run against since a release added a migration, from one that's up
// to date.
func TestCheckSchema(t *testing.T) {
	d := dbtest.New(t)
	ctx := t.Context()
	wantOutOfDate := func(when, detail string) {
		t.Helper()
		err := db.CheckSchema(ctx, d.App)
		if !errors.Is(err, db.ErrSchemaOutOfDate) || !strings.Contains(err.Error(), "run `lookout migrate`") || !strings.Contains(err.Error(), detail) {
			t.Errorf("%s: CheckSchema = %v, want ErrSchemaOutOfDate saying %q", when, err, detail)
		}
	}

	wantOutOfDate("before any migration", "no Lookout tables")
	if err := db.Migrate(ctx, d.Owner, d.AppRole, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if err := db.CheckSchema(ctx, d.App); err != nil {
		t.Fatalf("after Migrate: CheckSchema = %v", err)
	}

	// As if this release added the latest migration.
	var latest int64
	if err := d.Owner.QueryRow(ctx, "DELETE FROM goose_db_version WHERE version_id = (SELECT max(version_id) FROM goose_db_version) RETURNING version_id").Scan(&latest); err != nil {
		t.Fatal(err)
	}
	wantOutOfDate("with the latest migration unapplied", fmt.Sprintf("this release needs %d", latest))
}

func TestMigrateIsIdempotentAndInstallsRiver(t *testing.T) {
	d := dbtest.New(t)
	log := slog.New(slog.DiscardHandler)

	for range 2 {
		if err := db.Migrate(t.Context(), d.Owner, d.AppRole, log); err != nil {
			t.Fatalf("Migrate: %v", err)
		}
	}

	var gooseVersion int64
	if err := d.App.QueryRow(t.Context(), "SELECT max(version_id) FROM goose_db_version").Scan(&gooseVersion); err != nil {
		t.Fatalf("read goose version: %v", err)
	}
	if gooseVersion < 1 {
		t.Errorf("goose version = %d, want at least 1", gooseVersion)
	}

	var riverTable *string
	if err := d.App.QueryRow(t.Context(), "SELECT to_regclass('river_job')::text").Scan(&riverTable); err != nil {
		t.Fatalf("look up river_job: %v", err)
	}
	if riverTable == nil {
		t.Error("river_job table doesn't exist after Migrate")
	}

	if err := db.Ping(t.Context(), d.App); err != nil {
		t.Errorf("Ping: %v", err)
	}
}
