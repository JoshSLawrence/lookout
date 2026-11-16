package db_test

import (
	"log/slog"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
)

func TestMigrateIsIdempotentAndInstallsRiver(t *testing.T) {
	pool := dbtest.EmptyPool(t)
	log := slog.New(slog.DiscardHandler)

	for range 2 {
		if err := db.Migrate(t.Context(), pool, log); err != nil {
			t.Fatalf("Migrate: %v", err)
		}
	}

	var gooseVersion int64
	if err := pool.QueryRow(t.Context(), "SELECT max(version_id) FROM goose_db_version").Scan(&gooseVersion); err != nil {
		t.Fatalf("read goose version: %v", err)
	}
	if gooseVersion < 1 {
		t.Errorf("goose version = %d, want at least 1", gooseVersion)
	}

	var riverTable *string
	if err := pool.QueryRow(t.Context(), "SELECT to_regclass('river_job')::text").Scan(&riverTable); err != nil {
		t.Fatalf("look up river_job: %v", err)
	}
	if riverTable == nil {
		t.Error("river_job table doesn't exist after Migrate")
	}

	if err := db.Ping(t.Context(), pool); err != nil {
		t.Errorf("Ping: %v", err)
	}
}
