// Package db opens Lookout's Postgres pool and applies its migrations.
package db

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/migrations"
)

// Open connects to Postgres and checks that it answers.
func Open(ctx context.Context, databaseURL string) (*pgxpool.Pool, error) {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		// pgx errors can include the connection string, so don't wrap them.
		return nil, errors.New("can't parse the database URL: check " + urlSettings)
	}
	if err := Ping(ctx, pool); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

// Ping checks that the database answers queries.
func Ping(ctx context.Context, pool *pgxpool.Pool) error {
	if _, err := dbq.New(pool).Ping(ctx); err != nil {
		// A role that doesn't exist fails authentication too.
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && (pgErr.Code == "28P01" || pgErr.Code == "28000") {
			return fmt.Errorf("can't sign in to Postgres: check the user and password in %s; if this deployment predates Lookout's separate database roles, %s: %w",
				urlSettings, upgradeDoc, err)
		}
		return fmt.Errorf("can't reach Postgres: check that it's running and that %s is correct: %w", urlSettings, err)
	}
	return nil
}

// urlSettings names the settings a database URL comes from.
const urlSettings = "LOOKOUT_DATABASE_URL (LOOKOUT_MIGRATE_DATABASE_URL for migrate)"

// Migrate applies every pending goose migration and then River's own
// migrations, drops River's leftover reindex artifacts, then grants
// appRole, the app role, what api and worker need. pool must connect as the
// owner role. The migrations and grants hold Postgres advisory locks, and
// the drops skip an index that's gone, so concurrent runs are safe.
func Migrate(ctx context.Context, pool *pgxpool.Pool, appRole string, log *slog.Logger) error {
	if err := migrateSchema(ctx, pool, log); err != nil {
		return err
	}
	if err := migrateRiver(ctx, pool, log); err != nil {
		return err
	}
	if err := dropReindexArtifacts(ctx, pool, log); err != nil {
		return err
	}
	if err := GrantAppRole(ctx, pool, appRole); err != nil {
		return err
	}
	log.InfoContext(ctx, "granted the app role its privileges", "role", appRole)
	return nil
}

func migrateSchema(ctx context.Context, pool *pgxpool.Pool, log *slog.Logger) error {
	// Before anything is applied, so that a database without them is left
	// exactly as it was.
	if err := checkSearchExtensions(ctx, pool); err != nil {
		return err
	}
	sqlDB := stdlib.OpenDBFromPool(pool)
	defer func() { _ = sqlDB.Close() }()

	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return fmt.Errorf("create migration lock: %w", err)
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations.FS, goose.WithSessionLocker(locker))
	if err != nil {
		return fmt.Errorf("load migrations: %w", err)
	}
	results, err := provider.Up(ctx)
	if err != nil {
		return fmt.Errorf("apply migrations: %w", err)
	}
	for _, r := range results {
		log.InfoContext(ctx, "applied migration", "source", r.Source.Path, "duration", r.Duration)
	}
	version, err := provider.GetDBVersion(ctx)
	if err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	log.InfoContext(ctx, "schema is up to date", "version", version, "applied", len(results))
	return nil
}

// ErrSchemaOutOfDate means `lookout migrate` hasn't run against the
// database, or hasn't since this release added migrations.
var ErrSchemaOutOfDate = errors.New("database schema is missing or out of date: run `lookout migrate`")

// CheckSchema checks that every migration this release has is applied. It
// takes no lock and changes nothing, so the api and worker can run it at
// start while `lookout migrate` runs elsewhere. A database migrated by a
// newer release passes.
func CheckSchema(ctx context.Context, pool *pgxpool.Pool) error {
	var exists bool
	if err := pool.QueryRow(ctx, "SELECT to_regclass('goose_db_version') IS NOT NULL").Scan(&exists); err != nil {
		return fmt.Errorf("check the database schema: %w", err)
	}
	if !exists {
		return fmt.Errorf("%w (the database has no Lookout tables)", ErrSchemaOutOfDate)
	}
	sqlDB := stdlib.OpenDBFromPool(pool)
	defer func() { _ = sqlDB.Close() }()
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations.FS)
	if err != nil {
		return fmt.Errorf("load migrations: %w", err)
	}
	pending, err := provider.HasPending(ctx)
	if err != nil {
		return fmt.Errorf("check the database schema version: %w", err)
	}
	if !pending {
		return nil
	}
	current, target, err := provider.GetVersions(ctx)
	if err != nil {
		return fmt.Errorf("%w (can't read the schema version: %w)", ErrSchemaOutOfDate, err)
	}
	return fmt.Errorf("%w (the database is at version %d, and this release needs %d)", ErrSchemaOutOfDate, current, target)
}

func migrateRiver(ctx context.Context, pool *pgxpool.Pool, log *slog.Logger) error {
	migrator, err := rivermigrate.New(riverpgxv5.New(pool), &rivermigrate.Config{Logger: log})
	if err != nil {
		return fmt.Errorf("create River migrator: %w", err)
	}
	res, err := migrator.Migrate(ctx, rivermigrate.DirectionUp, nil)
	if err != nil {
		return fmt.Errorf("apply River migrations: %w", err)
	}
	log.InfoContext(ctx, "River schema is up to date", "applied", len(res.Versions))
	return nil
}

// dropReindexArtifacts drops the invalid indexes that a REINDEX INDEX
// CONCURRENTLY of River's jobs table leaves behind when worker stops
// mid-reindex, named after the index with a _ccnew or _ccold suffix. River
// skips reindexing while one is there, and can't drop it, as the app role
// owns nothing. An index still being rebuilt is locked, so the drop waits
// for the rebuild to finish, and then finds nothing to drop.
func dropReindexArtifacts(ctx context.Context, pool *pgxpool.Pool, log *slog.Logger) error {
	rows, err := pool.Query(ctx, `
		SELECT c.oid::regclass::text
		FROM pg_index i
		JOIN pg_class c ON c.oid = i.indexrelid
		WHERE i.indrelid = to_regclass('river_job') AND NOT i.indisvalid
		  AND c.relname ~ '_cc(new|old)[0-9]*$'`)
	if err != nil {
		return fmt.Errorf("list River's leftover reindex artifacts: %w", err)
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return fmt.Errorf("list River's leftover reindex artifacts: %w", err)
	}
	for _, name := range names {
		// A regclass's text is already quoted where needed.
		if _, err := pool.Exec(ctx, "DROP INDEX CONCURRENTLY IF EXISTS "+name); err != nil {
			return fmt.Errorf("drop River's leftover reindex artifact %s: check that migrate connects as the role that owns Lookout's tables, or drop it as that role: %w", name, err)
		}
		log.InfoContext(ctx, "dropped a leftover River reindex artifact", "index", name)
	}
	return nil
}
