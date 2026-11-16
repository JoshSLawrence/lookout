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
	// what Migrate grants it.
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

	connect := func(user *url.Userinfo) *pgxpool.Pool {
		t.Helper()
		c := *u
		c.User, c.Path = user, "/"+name
		pool, err := pgxpool.New(ctx, c.String())
		if err != nil {
			t.Fatalf("open test database: %v", err)
		}
		// Registered after the drop, so it runs first.
		t.Cleanup(pool.Close)
		return pool
	}

	// The roles' schema privileges, as the setup SQL grants them.
	setup := connect(u.User)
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
		Owner:   connect(url.UserPassword(owner, ownerPassword)),
		App:     connect(url.UserPassword(app, appPassword)),
		AppRole: app,
	}
}

func randomHex(t testing.TB) string {
	t.Helper()
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}
