// Package dbtest gives integration tests their own migrated Postgres
// database, with its own owner and app roles, as a deployment has.
//
// Tests read the server from LOOKOUT_TEST_DATABASE_URL. `mise run test:go`
// sets it and starts compose.go-test.yaml's Postgres if needed. Without it,
// tests that need a database are skipped locally and fail in CI.
//
// Migrating a database takes longer than most tests do, so a package with
// many tests calls Main from its TestMain. Its tests, which may run in
// parallel, then get copies of one template, each made while the tests before
// it run. A run's databases and roles are named lookout_test_run…, and dropped
// by its end; what a process that was killed leaves behind, the next run drops.
package dbtest

import (
	"errors"
	"log/slog"
	"net/url"
	"os"
	"runtime"
	"strconv"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout/server/internal/db"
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
//
// In a package whose TestMain calls Main, the database is a copy of one
// that was migrated once, whose objects are then given to the test's owner
// role. Migrate has only the grants left to make, so the app role holds
// exactly what it grants, either way. TestTemplateMatchesMigrating compares
// the two.
func Migrated(t testing.TB) *DB {
	t.Helper()
	r := testRun(t)
	if mainRuns.Load() && r.superuser {
		return open(t, r, r.takeCopy())
	}
	d := New(t)
	if err := db.Migrate(t.Context(), d.Owner, d.AppRole, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("migrate test database: %v", err)
	}
	return d
}

// New creates an empty database, an owner role that may create objects in
// its public schema, and an app role that may only use it, as the setup SQL
// in docs/self-hosting/database.md does. It applies no migrations.
func New(t testing.TB) *DB {
	t.Helper()
	r := testRun(t)
	return open(t, r, r.newDatabase(t.Context()))
}

// testRun returns this process's run on the test server, or skips the test
// if there's no server.
func testRun(t testing.TB) *run {
	t.Helper()
	adminURL := os.Getenv(EnvURL)
	if adminURL == "" {
		msg := EnvURL + " is not set: run `mise run test:go`, or point it at a Postgres server whose user can create databases and roles"
		if os.Getenv("CI") != "" {
			t.Fatal(msg)
		}
		t.Skip(msg)
	}
	r, err := startRun(adminURL)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// open opens pools to the database for the test, and drops the database and
// its roles when the test ends.
func open(t testing.TB, r *run, b *database) *DB {
	t.Helper()
	t.Cleanup(func() {
		r.giveBack(b)
		if mainRuns.Load() && !t.Failed() && !panicking() {
			r.dropLater(b)
			return
		}
		// A panic ends the process before Main can clean up after the run,
		// but not before this does. A test that only fails costs the next
		// one a new template.
		if err := errors.Join(r.dropNow(t.Context(), b), r.clear()); err != nil {
			t.Errorf("clean up test database: %v", err)
		}
	})
	if b.err != nil {
		t.Fatalf("set up test database: %v", b.err)
	}

	connect := func(user *url.Userinfo, configure func(*pgxpool.Config)) *pgxpool.Pool {
		t.Helper()
		pool, err := r.connect(t.Context(), b.name, user, configure)
		if err != nil {
			t.Fatal(err)
		}
		// Registered after the drop, so it runs first.
		t.Cleanup(pool.Close)
		return pool
	}
	maxConns := appMaxConns(t)
	watchdog := newAcquireWatchdog(AcquireTimeout, t.Errorf)
	d := &DB{
		Admin: connect(r.url.User, nil),
		Name:  b.name,
		Owner: connect(b.owner, nil),
		App: connect(b.app, func(cfg *pgxpool.Config) {
			cfg.MaxConns = maxConns
			cfg.ConnConfig.Tracer = watchdog
		}),
		AppRole: b.app.Username(),
	}
	// Registered last, so it runs before the App pool closes.
	t.Cleanup(watchdog.stop)
	return d
}

// panicking reports whether it's called, through deferred calls, by a panic.
// A test's clean-ups run before the test is marked as failed by its panic,
// and too far from it to recover it.
func panicking() bool {
	pcs := make([]uintptr, 64)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(1, pcs)])
	for {
		frame, more := frames.Next()
		if frame.Function == "runtime.gopanic" {
			return true
		}
		if !more {
			return false
		}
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

// Bare is an empty database, made as an empty PostgreSQL makes one: no
// roles of its own and no extensions. A test of a setup's bootstrap runs its
// SQL as Admin, naming the roles OwnerRole and AppRole, which are dropped with
// the database, and then connects as them with Connect.
type Bare struct {
	// Admin connects as the test server's administrator, as a bootstrap
	// does.
	Admin *pgxpool.Pool
	// Name is the database's name.
	Name string
	// OwnerRole and AppRole are the names to give the roles.
	OwnerRole, AppRole string

	t   testing.TB
	run *run
}

// NewBare creates a Bare database, dropped with its roles when the test
// ends.
func NewBare(t testing.TB) *Bare {
	t.Helper()
	r := testRun(t)
	b := r.nextDatabase()
	t.Cleanup(func() {
		if err := r.dropNow(t.Context(), b); err != nil {
			t.Errorf("clean up test database: %v", err)
		}
	})
	if err := r.exec(t.Context(), "CREATE DATABASE "+quote(b.name)); err != nil {
		t.Fatalf("set up test database: %v", err)
	}
	d := &Bare{Name: b.name, OwnerRole: b.ownerRole(), AppRole: b.appRole(), t: t, run: r}
	d.Admin = d.connect(r.url.User)
	return d
}

// Connect returns a pool to the database as role, with password, closed when
// the test ends.
func (d *Bare) Connect(role, password string) *pgxpool.Pool {
	d.t.Helper()
	return d.connect(url.UserPassword(role, password))
}

func (d *Bare) connect(user *url.Userinfo) *pgxpool.Pool {
	d.t.Helper()
	pool, err := d.run.connect(d.t.Context(), d.Name, user, nil)
	if err != nil {
		d.t.Fatal(err)
	}
	// Registered after the drop, so it runs first.
	d.t.Cleanup(pool.Close)
	return pool
}
