package dbtest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db"
)

// Every database and role a test process makes is named after its run:
// lookout_test_run<12 hex digits>_…. The run holds a connection open whose
// application_name is that prefix, for as long as the process lives, so the
// next process can tell what an interrupted one left behind from what's in
// use, and drops it (dropDeadRuns).
const runPrefix = "lookout_test_run"

const (
	// setUpTimeout bounds making one database.
	setUpTimeout = time.Minute
	// cleanupTimeout bounds dropping one, or all that a run has left.
	cleanupTimeout = 10 * time.Second
)

// run is this test process's use of the test server.
type run struct {
	// name is the run's prefix, which every database and role it makes has.
	name string
	url  *url.URL
	// alive shows other runs that this one is in use. No test uses it, so
	// no test's deadline can close it.
	alive *pgx.Conn
	// admin is the test server's administrator's connections, to the
	// database EnvURL names.
	admin *pgxpool.Pool
	// superuser reports that the administrator is one, which giving the
	// objects in a copy of the template to another role takes.
	superuser bool
	// seq numbers the run's databases.
	seq atomic.Int64

	// mu guards next.
	mu sync.Mutex
	// next gets the copy of the template that the next test takes, which is
	// made while the one before it runs. It's nil before the first, and
	// after clear.
	next chan *database
	// template is the migrated database that copies are made of, or nil if
	// there isn't one yet. Only the goroutine making next, and whoever
	// holds mu with next made or nil, may use it.
	template *database

	// drops are the databases being dropped, one at a time, while later
	// tests run, and dropErr what went wrong.
	drops   sync.WaitGroup
	dropMu  sync.Mutex
	dropErr error
}

// database is a test database and how its owner and app roles connect.
type database struct {
	name       string
	owner, app *url.Userinfo
	// err is why the database couldn't be made. Some of it may be there, so
	// it still needs dropping.
	err error
}

func (b *database) ownerRole() string { return b.name + "_owner" }
func (b *database) appRole() string   { return b.name + "_app" }

var (
	currentMu sync.Mutex
	current   *run
	// mainRuns is set while Main runs the tests: it drops the template, and
	// waits for the databases being dropped, after them. Without it there's
	// no template, and each test drops its own database.
	mainRuns atomic.Bool
)

// Main runs a package's tests, from its TestMain, letting Migrated and Pool
// copy one migrated template database rather than migrate a new database
// for each test. After the tests, or on an interrupt, it drops everything
// the run still has on the test server. A package whose tests make only a
// database or two needs no Main.
func Main(m *testing.M) {
	mainRuns.Store(true)
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt, syscall.SIGTERM)
	go func() {
		sig := <-interrupts
		fmt.Fprintf(os.Stderr, "dbtest: %s: dropping the test databases\n", sig)
		if err := endRun(); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
		os.Exit(1)
	}()

	code := m.Run()
	if err := endRun(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		code = max(code, 1)
	}
	os.Exit(code)
}

// endRun drops everything the run made, if it started, and disconnects it.
func endRun() error {
	currentMu.Lock()
	defer currentMu.Unlock()
	if current == nil {
		return nil
	}
	r := current
	current = nil
	// Held from now on: after an interrupt, a test that's still running gets
	// no more copies.
	r.mu.Lock()
	if r.next != nil {
		<-r.next
	}
	r.drops.Wait()
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	err := errors.Join(r.dropErr, dropRun(ctx, r.alive, r.name))
	_ = r.alive.Close(ctx)
	return err
}

// startRun returns the process's run on the server at adminURL, starting it
// if this is its first test to need one.
func startRun(adminURL string) (_ *run, err error) {
	currentMu.Lock()
	defer currentMu.Unlock()
	if current != nil {
		return current, nil
	}
	u, err := url.Parse(adminURL)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", EnvURL, err)
	}
	cfg, err := pgxpool.ParseConfig(adminURL)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", EnvURL, err)
	}
	id, err := randomHex()
	if err != nil {
		return nil, err
	}
	r := &run{name: runPrefix + id, url: u}
	cfg.ConnConfig.RuntimeParams["application_name"] = r.name
	// The roles' passwords are random and last as long as their test, so
	// hashing them thousands of times only slows every connection.
	cfg.ConnConfig.RuntimeParams["scram_iterations"] = "1"
	cfg.ConnConfig.RuntimeParams["synchronous_commit"] = "off"
	cfg.MaxConns = 2

	ctx, cancel := context.WithTimeout(context.Background(), setUpTimeout)
	defer cancel()
	if r.alive, err = pgx.ConnectConfig(ctx, cfg.ConnConfig.Copy()); err != nil {
		return nil, fmt.Errorf("connect to %s: %w", EnvURL, err)
	}
	defer func() {
		if err != nil {
			_ = r.alive.Close(ctx)
		}
	}()
	if err := r.alive.QueryRow(ctx, "SELECT rolsuper FROM pg_roles WHERE rolname = current_user").Scan(&r.superuser); err != nil {
		return nil, fmt.Errorf("look up the role %s connects as: %w", EnvURL, err)
	}
	if r.admin, err = pgxpool.NewWithConfig(ctx, cfg); err != nil {
		return nil, fmt.Errorf("connect to %s: %w", EnvURL, err)
	}
	dropDeadRuns(ctx, r.alive)
	current = r
	return r, nil
}

// dropDeadRuns drops what processes that were killed, or panicked, left on
// the test server. Another process may be doing the same, so it's best
// effort.
func dropDeadRuns(ctx context.Context, conn *pgx.Conn) {
	rows, _ := conn.Query(ctx, `
		SELECT DISTINCT run FROM (
			SELECT substring(name FROM '^`+runPrefix+`[0-9a-f]{12}') AS run
			FROM (SELECT datname AS name FROM pg_database UNION ALL SELECT rolname FROM pg_roles) names
		) runs
		WHERE run IS NOT NULL AND NOT EXISTS (SELECT 1 FROM pg_stat_activity WHERE application_name = run)`)
	dead, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return
	}
	for _, name := range dead {
		_ = dropRun(ctx, conn, name)
	}
}

// dropRun drops every database and then every role of the run.
func dropRun(ctx context.Context, conn *pgx.Conn, name string) error {
	var errs []error
	for _, q := range []struct{ list, drop string }{
		{"SELECT datname FROM pg_database WHERE starts_with(datname, $1)", "DROP DATABASE IF EXISTS %s WITH (FORCE)"},
		{"SELECT rolname FROM pg_roles WHERE starts_with(rolname, $1)", "DROP ROLE IF EXISTS %s"},
	} {
		rows, _ := conn.Query(ctx, q.list, name+"_")
		names, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return fmt.Errorf("list the test databases and roles to drop: %w", err)
		}
		for _, n := range names {
			if _, err := conn.Exec(ctx, fmt.Sprintf(q.drop, pgx.Identifier{n}.Sanitize())); err != nil {
				errs = append(errs, fmt.Errorf("drop %s, which the tests made: %w; drop it yourself, or the next test run will", n, err))
			}
		}
	}
	return errors.Join(errs...)
}

func (r *run) nextDatabase() *database {
	return &database{name: r.name + "_" + strconv.FormatInt(r.seq.Add(1), 10)}
}

// newDatabase creates an empty database and its roles, with the privileges
// the setup SQL in docs/self-hosting.md gives them.
func (r *run) newDatabase(ctx context.Context) *database {
	b := r.nextDatabase()
	b.err = r.create(ctx, b)
	return b
}

func (r *run) create(ctx context.Context, b *database) error {
	if err := r.createRoles(ctx, b); err != nil {
		return err
	}
	if err := r.exec(ctx, "CREATE DATABASE "+quote(b.name)); err != nil {
		return err
	}
	admin, err := r.connect(ctx, b.name, r.url.User, nil)
	if err != nil {
		return err
	}
	defer admin.Close()
	return setUpSchema(ctx, admin, b)
}

func (r *run) createRoles(ctx context.Context, b *database) error {
	for role, user := range map[string]**url.Userinfo{b.ownerRole(): &b.owner, b.appRole(): &b.app} {
		password, err := randomHex()
		if err != nil {
			return err
		}
		// CREATE ROLE takes no parameters, but the password is hex.
		if err := r.exec(ctx, "CREATE ROLE "+quote(role)+" LOGIN PASSWORD '"+password+"'"); err != nil {
			return err
		}
		*user = url.UserPassword(role, password)
	}
	return nil
}

// setUpSchema gives the roles their privileges on the schema, as the setup
// SQL in docs/self-hosting.md does.
func setUpSchema(ctx context.Context, admin *pgxpool.Pool, b *database) error {
	return execAll(ctx, admin,
		"REVOKE CREATE ON SCHEMA public FROM PUBLIC",
		"GRANT USAGE, CREATE ON SCHEMA public TO "+quote(b.ownerRole()),
		"GRANT USAGE ON SCHEMA public TO "+quote(b.appRole()),
	)
}

// takeCopy returns a migrated copy of the run's template, and starts making
// the next.
func (r *run) takeCopy() *database {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.next == nil {
		r.next = r.startCopy()
	}
	b := <-r.next
	r.next = r.startCopy()
	return b
}

func (r *run) startCopy() chan *database {
	made := make(chan *database, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), setUpTimeout)
		defer cancel()
		b := r.nextDatabase()
		b.err = r.copyTemplate(ctx, b)
		made <- b
	}()
	return made
}

// copyTemplate creates the database as a copy of the run's template, which
// it makes if there isn't one, gives what's in it to the database's owner
// role, and has Migrate grant the app role its privileges.
func (r *run) copyTemplate(ctx context.Context, b *database) error {
	if r.template == nil {
		if err := r.makeTemplate(ctx); err != nil {
			return fmt.Errorf("make the template database: %w", err)
		}
	}
	if err := r.createRoles(ctx, b); err != nil {
		return err
	}
	if err := r.exec(ctx, "CREATE DATABASE "+quote(b.name)+" TEMPLATE "+quote(r.template.name)); err != nil {
		return err
	}
	admin, err := r.connect(ctx, b.name, r.url.User, nil)
	if err != nil {
		return err
	}
	defer admin.Close()
	if err := execAll(ctx, admin, "REASSIGN OWNED BY "+quote(r.template.ownerRole())+" TO "+quote(b.ownerRole())); err != nil {
		return err
	}
	if err := setUpSchema(ctx, admin, b); err != nil {
		return err
	}
	return r.migrate(ctx, b)
}

// makeTemplate makes the run's template, as New and Migrate make a test's
// database, then removes its roles' privileges, so that a copy has only its
// own roles'. Its owner role still owns the objects.
func (r *run) makeTemplate(ctx context.Context) (err error) {
	b := r.newDatabase(ctx)
	defer func() {
		if err != nil {
			err = errors.Join(err, r.dropNow(ctx, b))
		}
	}()
	if b.err != nil {
		return b.err
	}
	if err := r.migrate(ctx, b); err != nil {
		return err
	}
	admin, err := r.connect(ctx, b.name, r.url.User, nil)
	if err != nil {
		return err
	}
	// Copying the template needs every connection to it closed.
	defer admin.Close()
	if err := execAll(ctx, admin,
		"DROP OWNED BY "+quote(b.appRole()),
		"DROP ROLE "+quote(b.appRole()),
		"REVOKE USAGE, CREATE ON SCHEMA public FROM "+quote(b.ownerRole()),
	); err != nil {
		return err
	}
	r.template = b
	return nil
}

func (r *run) migrate(ctx context.Context, b *database) error {
	owner, err := r.connect(ctx, b.name, b.owner, nil)
	if err != nil {
		return err
	}
	defer owner.Close()
	if err := db.Migrate(ctx, owner, b.appRole(), slog.New(slog.DiscardHandler)); err != nil {
		return fmt.Errorf("migrate it: %w", err)
	}
	return nil
}

// clear waits for the databases being dropped, then drops the next copy and
// the template, if there are any. The next test to need one makes another.
func (r *run) clear() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	var errs []error
	if r.next != nil {
		errs = append(errs, r.dropNow(context.Background(), <-r.next))
		r.next = nil
	}
	if r.template != nil {
		errs = append(errs, r.dropNow(context.Background(), r.template))
		r.template = nil
	}
	r.drops.Wait()
	return errors.Join(errs...)
}

// dropLater drops the database and its roles while later tests run, which
// Main waits for.
func (r *run) dropLater(b *database) {
	r.drops.Go(func() {
		r.dropMu.Lock()
		defer r.dropMu.Unlock()
		r.dropErr = errors.Join(r.dropErr, r.dropNow(context.Background(), b))
	})
}

// dropNow drops the database and its roles, even if ctx is done.
func (r *run) dropNow(ctx context.Context, b *database) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()
	for _, sql := range []string{
		"DROP DATABASE IF EXISTS " + quote(b.name) + " WITH (FORCE)",
		"DROP ROLE IF EXISTS " + quote(b.appRole()),
		"DROP ROLE IF EXISTS " + quote(b.ownerRole()),
	} {
		if err := r.exec(ctx, sql); err != nil {
			return fmt.Errorf("drop a test database: %w", err)
		}
	}
	return nil
}

func (r *run) exec(ctx context.Context, sql string) error {
	return execAll(ctx, r.admin, sql)
}

func execAll(ctx context.Context, pool *pgxpool.Pool, stmts ...string) error {
	for _, stmt := range stmts {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("%s: %w", stmt, err)
		}
	}
	return nil
}

// connect opens a pool to the database as user. Its commits don't wait for
// the disk: what they do is the same, unless the server crashes.
func (r *run) connect(ctx context.Context, database string, user *url.Userinfo, configure func(*pgxpool.Config)) (*pgxpool.Pool, error) {
	c := *r.url
	c.User, c.Path = user, "/"+database
	cfg, err := pgxpool.ParseConfig(c.String())
	if err != nil {
		return nil, fmt.Errorf("open test database: %w", err)
	}
	cfg.ConnConfig.RuntimeParams["synchronous_commit"] = "off"
	if configure != nil {
		configure(cfg)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("open test database: %w", err)
	}
	return pool, nil
}

func quote(name string) string { return pgx.Identifier{name}.Sanitize() }

func randomHex() (string, error) {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
