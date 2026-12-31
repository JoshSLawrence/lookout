package db_test

import (
	"errors"
	"log/slog"
	"net"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout/server/internal/db"
	"github.com/JoshSLawrence/lookout/server/internal/db/dbtest"
)

// insufficientPrivilege is Postgres's SQLSTATE for a missing privilege,
// including not owning the object.
const insufficientPrivilege = "42501"

// The app role, which api and worker connect as, can append to and read the
// audit log, but can't change it, or switch off the trigger that keeps it
// append-only, or change the schema.
func TestAppRoleCannotTamperWithTheAuditLog(t *testing.T) {
	d := dbtest.Migrated(t)
	ctx := t.Context()

	if _, err := d.App.Exec(ctx, `INSERT INTO audit_entries (acting_role, action, target_type, target_id) VALUES ('system', 'test.recorded', 'test', 'x')`); err != nil {
		t.Fatalf("app role can't append to the audit log: %v", err)
	}
	for _, stmt := range []string{
		`ALTER TABLE audit_entries DISABLE TRIGGER audit_entries_no_update_or_delete`,
		`ALTER TABLE audit_entries DISABLE TRIGGER ALL`,
		`DROP TRIGGER audit_entries_no_update_or_delete ON audit_entries`,
		`UPDATE audit_entries SET action = 'tampered'`,
		`DELETE FROM audit_entries`,
		`TRUNCATE audit_entries`,
		`DROP TABLE audit_entries`,
		`CREATE OR REPLACE FUNCTION audit_entries_append_only() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RETURN NEW; END $$`,
		`CREATE TABLE app_role_scratch (id int)`,
		`DELETE FROM goose_db_version`,
		`DELETE FROM river_migration`,
		// MAINTAIN, which the app role holds on River's jobs table, lets it
		// reindex that table but alter nothing, and the audit log not even
		// that.
		`REINDEX TABLE audit_entries`,
		`ALTER TABLE river_job DISABLE TRIGGER ALL`,
		`ALTER TABLE river_job OWNER TO CURRENT_USER`,
	} {
		_, err := d.App.Exec(ctx, stmt)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != insufficientPrivilege {
			t.Errorf("app role: %s: err = %v, want insufficient_privilege (%s)", stmt, err, insufficientPrivilege)
		}
	}

	var n int
	if err := d.App.QueryRow(ctx, `SELECT count(*) FROM audit_entries WHERE action = 'test.recorded'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("%d entries left, want the 1 recorded", n)
	}
}

// River's worker reindexes its jobs table each night, which the app role
// may do through MAINTAIN.
func TestAppRoleMayReindexRiversJobs(t *testing.T) {
	d := dbtest.Migrated(t)
	if _, err := d.App.Exec(t.Context(), `REINDEX INDEX CONCURRENTLY river_job_kind`); err != nil {
		t.Errorf("app role can't reindex River's jobs table: %v", err)
	}
	if err := db.CheckAppRole(t.Context(), d.App); err != nil {
		t.Errorf("CheckAppRole = %v, want nil", err)
	}
}

func TestCheckAppRole(t *testing.T) {
	d := dbtest.Migrated(t)
	ctx := t.Context()

	if err := db.CheckAppRole(ctx, d.App); err != nil {
		t.Errorf("app role: CheckAppRole = %v, want nil", err)
	}
	err := db.CheckAppRole(ctx, d.Owner)
	if !errors.Is(err, db.ErrAppRoleTooPrivileged) {
		t.Fatalf("owner role: CheckAppRole = %v, want ErrAppRoleTooPrivileged", err)
	}
	for _, want := range []string{"can alter audit_entries", "owns", "docs/self-hosting/database.md"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("owner role: CheckAppRole error doesn't say %q: %v", want, err)
		}
	}
}

// A role that could drop or tamper with the audit log other than through
// owning a table is refused too, by api and worker at start and by migrate.
// Owning the database is the trap: in Postgres 15 and later its owner owns
// schema public, through pg_database_owner, and so may drop any table in it.
func TestCheckAppRoleRefusesSchemaAndDatabasePower(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(d *dbtest.DB) (*pgxpool.Pool, string)
		want  string
	}{
		{"owns the database", func(d *dbtest.DB) (*pgxpool.Pool, string) {
			return d.Admin, "ALTER DATABASE " + pgx.Identifier{d.Name}.Sanitize() + " OWNER TO " + pgx.Identifier{d.AppRole}.Sanitize()
		}, "owns the database"},
		{"owns the schema", func(d *dbtest.DB) (*pgxpool.Pool, string) {
			return d.Admin, "ALTER SCHEMA public OWNER TO " + pgx.Identifier{d.AppRole}.Sanitize()
		}, `owns schema "public"`},
		{"may create in the schema", func(d *dbtest.DB) (*pgxpool.Pool, string) {
			return d.Admin, "GRANT CREATE ON SCHEMA public TO " + pgx.Identifier{d.AppRole}.Sanitize()
		}, `may create objects in schema "public"`},
		{"may add triggers to the audit log", func(d *dbtest.DB) (*pgxpool.Pool, string) {
			return d.Owner, "GRANT TRIGGER ON audit_entries TO " + pgx.Identifier{d.AppRole}.Sanitize()
		}, "TRIGGER or MAINTAIN on audit_entries"},
		{"may maintain the audit log", func(d *dbtest.DB) (*pgxpool.Pool, string) {
			return d.Owner, "GRANT MAINTAIN ON audit_entries TO " + pgx.Identifier{d.AppRole}.Sanitize()
		}, "TRIGGER or MAINTAIN on audit_entries"},
		// Dropping the trigger function, which its owner may, drops the
		// audit log's triggers with it.
		{"owns the trigger function", func(d *dbtest.DB) (*pgxpool.Pool, string) {
			return d.Admin, "ALTER FUNCTION audit_entries_append_only() OWNER TO " + pgx.Identifier{d.AppRole}.Sanitize()
		}, "function audit_entries_append_only()"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := dbtest.Migrated(t)
			ctx := t.Context()
			pool, stmt := tc.setup(d)
			if _, err := pool.Exec(ctx, stmt); err != nil {
				t.Fatalf("%s: %v", stmt, err)
			}
			err := db.CheckAppRole(ctx, d.App)
			if !errors.Is(err, db.ErrAppRoleTooPrivileged) || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("CheckAppRole = %v, want ErrAppRoleTooPrivileged saying %q", err, tc.want)
			}
			err = db.Migrate(ctx, d.Owner, d.AppRole, slog.New(slog.DiscardHandler))
			if pool == d.Owner {
				// A table privilege, which migrate revokes again.
				if err != nil || db.CheckAppRole(ctx, d.App) != nil {
					t.Errorf("Migrate = %v, want it to revoke the privilege", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) {
				// Only an administrator can take this away, so migrate
				// refuses too.
				t.Errorf("Migrate = %v, want it to refuse the app role saying %q", err, tc.want)
			} else if container := tc.name == "owns the database" || tc.name == "owns the schema"; container != strings.Contains(err.Error(), "move the database's and the schema's ownership off it") {
				t.Errorf("Migrate = %v, want it to say to move ownership off the role: %v", err, container)
			}
		})
	}
}

// Migrate grants the app role exactly its privileges each run, so one
// granted by hand since is taken away again.
func TestMigrateResetsTheAppRolesPrivileges(t *testing.T) {
	d := dbtest.Migrated(t)
	ctx := t.Context()

	if _, err := d.Owner.Exec(ctx, "GRANT UPDATE, TRUNCATE ON audit_entries TO "+pgx.Identifier{d.AppRole}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	if err := db.CheckAppRole(ctx, d.App); err == nil || !strings.Contains(err.Error(), "holds UPDATE, DELETE, TRUNCATE, TRIGGER or MAINTAIN on audit_entries") {
		t.Errorf("after granting UPDATE on audit_entries: CheckAppRole = %v, want it refused", err)
	}
	if err := db.Migrate(ctx, d.Owner, d.AppRole, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if err := db.CheckAppRole(ctx, d.App); err != nil {
		t.Errorf("after Migrate: CheckAppRole = %v, want nil", err)
	}
}

// A role that doesn't exist, as on a Compose volume that predates the
// roles, fails to sign in; the error points to the upgrade.
func TestOpenWithAnUnknownRolePointsToTheUpgrade(t *testing.T) {
	cfg := dbtest.New(t).App.Config().ConnConfig
	u := url.URL{
		Scheme: "postgres", User: url.UserPassword("lookout_no_such_role", "wrong"),
		Host: net.JoinHostPort(cfg.Host, strconv.Itoa(int(cfg.Port))), Path: "/" + cfg.Database, RawQuery: "sslmode=disable",
	}
	pool, err := db.Open(t.Context(), u.String())
	if err == nil {
		pool.Close()
		t.Fatal("Open succeeded, want an authentication error")
	}
	if !strings.Contains(err.Error(), "Upgrading to separate database roles") {
		t.Errorf("Open = %v, want it to point to the upgrade", err)
	}
}

func TestMigrateRefusesAMissingOrOwnerAppRole(t *testing.T) {
	d := dbtest.New(t)
	ctx := t.Context()
	log := slog.New(slog.DiscardHandler)

	var owner string
	if err := d.Owner.QueryRow(ctx, "SELECT current_user").Scan(&owner); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ role, want string }{
		{"lookout_no_such_role", `the app role "lookout_no_such_role" doesn't exist`},
		{owner, "the role migrate connects as"},
	} {
		err := db.Migrate(ctx, d.Owner, tc.role, log)
		if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "docs/self-hosting/database.md") {
			t.Errorf("Migrate with app role %q = %v, want an error saying %q and pointing to the guide", tc.role, err, tc.want)
		}
	}
}

// An app role that owns a table makes migrate's grants fail. migrate must
// say what's wrong with the app role, not blame the role it connects as.
func TestMigrateNamesTheAppRoleThatOwnsATable(t *testing.T) {
	d := dbtest.Migrated(t)
	ctx := t.Context()
	if _, err := d.Admin.Exec(ctx, "CREATE TABLE app_owned (id int)"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Admin.Exec(ctx, "ALTER TABLE app_owned OWNER TO "+pgx.Identifier{d.AppRole}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	err := db.Migrate(ctx, d.Owner, d.AppRole, slog.New(slog.DiscardHandler))
	if err == nil || !strings.Contains(err.Error(), "owns 1 database object, table app_owned, or is a member of its owner") ||
		strings.Contains(err.Error(), "check that migrate connects as") {
		t.Errorf("Migrate = %v, want it to say the app role owns 1 database object, and not blame the role migrate connects as", err)
	}
}

// A superuser app role that also owns the database can't be fixed by
// moving ownership alone: the advice is a new role that is no superuser.
func TestMigrateAdvisesANewRoleForASuperuserThatOwnsTheDatabase(t *testing.T) {
	d := dbtest.Migrated(t)
	ctx := t.Context()
	app := pgx.Identifier{d.AppRole}.Sanitize()
	for _, stmt := range []string{
		"ALTER ROLE " + app + " SUPERUSER",
		"ALTER DATABASE " + pgx.Identifier{d.Name}.Sanitize() + " OWNER TO " + app,
	} {
		if _, err := d.Admin.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	err := db.Migrate(ctx, d.Owner, d.AppRole, slog.New(slog.DiscardHandler))
	if err == nil || !strings.Contains(err.Error(), "is a superuser") || !strings.Contains(err.Error(), "neither a superuser") {
		t.Errorf("Migrate = %v, want it to advise a new role that is neither a superuser nor an owner", err)
	}
}

// If worker stops mid-reindex, River leaves an invalid _ccnew index that
// only the owner role may drop, and skips reindexing while it's there, so
// migrate drops it.
func TestMigrateDropsLeftoverReindexArtifacts(t *testing.T) {
	d := dbtest.Migrated(t)
	ctx := t.Context()
	// A unique index on duplicate kinds fails to build, which leaves it
	// invalid, as a stopped REINDEX CONCURRENTLY does.
	if _, err := d.Owner.Exec(ctx, "INSERT INTO river_job (args, kind, max_attempts) VALUES ('{}', 'x', 1), ('{}', 'x', 1)"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Owner.Exec(ctx, "CREATE UNIQUE INDEX CONCURRENTLY river_job_kind_ccnew ON river_job (kind)"); err == nil {
		t.Fatal("building the unique index succeeded, want it to fail and leave an invalid index")
	}
	if _, err := d.App.Exec(ctx, "DROP INDEX CONCURRENTLY river_job_kind_ccnew"); err == nil {
		t.Fatal("the app role dropped the reindex artifact, want insufficient_privilege")
	}
	if err := db.Migrate(ctx, d.Owner, d.AppRole, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	var left bool
	if err := d.Owner.QueryRow(ctx, "SELECT to_regclass('river_job_kind_ccnew') IS NOT NULL").Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left {
		t.Error("Migrate left the reindex artifact river_job_kind_ccnew, want it dropped")
	}
}
