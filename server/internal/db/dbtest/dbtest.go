// Package dbtest gives integration tests their own migrated Postgres
// database, with its own owner and app roles, as a deployment has.
//
// Tests read the server from LOOKOUT_TEST_DATABASE_URL. `mise run test:go`
// sets it and starts the Compose Postgres if needed. Without it, tests that
// need a database are skipped locally and fail in CI.
package dbtest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/url"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db"
)

// EnvURL names the variable holding the test Postgres server's URL. Its
// user must be allowed to create databases and roles.
const EnvURL = "LOOKOUT_TEST_DATABASE_URL"

// DB is a test database and the two roles Lookout connects to it as.
type DB struct {
	// Owner connects as the owner role, which owns the schema, as
	// `lookout migrate` does.
	Owner *pgxpool.Pool
	// App connects as the app role, as api and worker do: it holds only
	// what Migrate grants it. It has one connection, unless
	// EnvAppMaxConns says otherwise, so code that takes a second
	// connection while it holds one fails the test after AcquireTimeout.
	App *pgxpool.Pool
	// AppRole is the app role's name, to pass to db.Migrate.
	AppRole string
	// Admin connects as the test server's administrator, for tests that
	// misconfigure the roles on purpose.
	Admin *pgxpool.Pool
	// Name is the database's name.
	Name string
}

// Pool creates a database, applies every migration to it as the owner role,
// and returns a pool connected as the app role, as api and worker are, so a
// missing grant fails the test. Everything is dropped when the test ends.
func Pool(t testing.TB) *pgxpool.Pool {
	t.Helper()
	return Migrated(t).App
}

// Migrated is Pool, returning both roles' pools.
func Migrated(t testing.TB) *DB {
	t.Helper()
	d := New(t)
	if err := db.Migrate(t.Context(), d.Owner, d.AppRole, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("migrate test database: %v", err)
	}
	return d
}

// New creates an empty database, an owner role that may create objects in
// its public schema, and an app role that may only use it, as the setup SQL
// in docs/self-hosting.md does. It applies no migrations.
func New(t testing.TB) *DB {
	t.Helper()
	adminURL := os.Getenv(EnvURL)
	if adminURL == "" {
		msg := EnvURL + " is not set: run `mise run test:go`, or point it at a Postgres server whose user can create databases and roles"
		if os.Getenv("CI") != "" {
			t.Fatal(msg)
		}
		t.Skip(msg)
	}
	u, err := url.Parse(adminURL)
	if err != nil {
		t.Fatalf("parse %s: %v", EnvURL, err)
	}

	ctx := t.Context()
	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatalf("connect to %s: %v", EnvURL, err)
	}
	t.Cleanup(func() { _ = admin.Close(context.Background()) })

	name := "lookout_test_" + randomHex(t)
	owner, app := name+"_owner", name+"_app"
	ownerPassword, appPassword := randomHex(t), randomHex(t)
	exec := func(conn *pgx.Conn, sql string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("set up test database: %s: %v", sql, err)
		}
	}
	// CREATE ROLE takes no parameters, but the passwords are hex.
	exec(admin, "CREATE ROLE "+pgx.Identifier{owner}.Sanitize()+" LOGIN PASSWORD '"+ownerPassword+"'")
	exec(admin, "CREATE ROLE "+pgx.Identifier{app}.Sanitize()+" LOGIN PASSWORD '"+appPassword+"'")
	exec(admin, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize())
	t.Cleanup(func() {
		dropCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		for _, stmt := range []string{
			"DROP DATABASE IF EXISTS " + pgx.Identifier{name}.Sanitize() + " WITH (FORCE)",
			"DROP ROLE IF EXISTS " + pgx.Identifier{app}.Sanitize(),
			"DROP ROLE IF EXISTS " + pgx.Identifier{owner}.Sanitize(),
		} {
			if _, err := admin.Exec(dropCtx, stmt); err != nil {
				t.Errorf("clean up test database: %s: %v", stmt, err)
			}
		}
	})

	connect := func(user *url.Userinfo, maxConns int32, watchdog *acquireWatchdog) *pgxpool.Pool {
		t.Helper()
		c := *u
		c.User, c.Path = user, "/"+name
		cfg, err := pgxpool.ParseConfig(c.String())
		if err != nil {
			t.Fatalf("open test database: %v", err)
		}
		if maxConns > 0 {
			cfg.MaxConns = maxConns
		}
		if watchdog != nil {
			cfg.ConnConfig.Tracer = watchdog
		}
		pool, err := pgxpool.NewWithConfig(ctx, cfg)
		if err != nil {
			t.Fatalf("open test database: %v", err)
		}
		// Registered after the drop, so it runs first.
		t.Cleanup(pool.Close)
		if watchdog != nil {
			// Registered last, so it runs before the pool closes.
			t.Cleanup(watchdog.stop)
		}
		return pool
	}

	// The roles' schema privileges, as the setup SQL grants them.
	setup := connect(u.User, 0, nil)
	for _, stmt := range []string{
		"REVOKE CREATE ON SCHEMA public FROM PUBLIC",
		"GRANT USAGE, CREATE ON SCHEMA public TO " + pgx.Identifier{owner}.Sanitize(),
		"GRANT USAGE ON SCHEMA public TO " + pgx.Identifier{app}.Sanitize(),
	} {
		if _, err := setup.Exec(ctx, stmt); err != nil {
			t.Fatalf("set up test database: %s: %v", stmt, err)
		}
	}

	return &DB{
		Admin:   setup,
		Name:    name,
		Owner:   connect(url.UserPassword(owner, ownerPassword), 0, nil),
		App:     connect(url.UserPassword(app, appPassword), appMaxConns(t), newAcquireWatchdog(AcquireTimeout, t.Errorf)),
		AppRole: app,
	}
}

// The App pool has DefaultAppMaxConns connections, unless EnvAppMaxConns
// names another number. One connection finds code that takes a second
// connection while it holds one, such as a query on the pool inside a
// transaction: with one connection, that waits for a connection that never
// comes, where a deployment's pool hangs only under load. The App pool's
// watchdog fails the test after AcquireTimeout, with the stack of the
// goroutine that waited. A test that plays another process uses
// OtherProcess.
const (
	EnvAppMaxConns     = "LOOKOUT_TEST_APP_MAX_CONNS"
	DefaultAppMaxConns = 1
)

// OtherProcess returns a second pool to pool's database, as the same role,
// for a test that plays another api or worker process: one that holds a
// transaction while the code under test runs, say. It has connections of
// its own, so it works however few connections pool has. It's closed
// when the test ends.
func OtherProcess(t testing.TB, pool *pgxpool.Pool) *pgxpool.Pool {
	t.Helper()
	cfg := pool.Config()
	cfg.MaxConns = 4
	other, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatalf("open a second pool to the test database: %v", err)
	}
	t.Cleanup(other.Close)
	return other
}

func appMaxConns(t testing.TB) int32 {
	t.Helper()
	v := os.Getenv(EnvAppMaxConns)
	if v == "" {
		return DefaultAppMaxConns
	}
	n, err := strconv.ParseInt(v, 10, 32)
	if err != nil || n < 1 {
		t.Fatalf("%s is %q: set it to a whole number of connections, 1 or more, or unset it", EnvAppMaxConns, v)
	}
	return int32(n)
}

func randomHex(t testing.TB) string {
	t.Helper()
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}
