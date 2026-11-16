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

	"github.com/JoshSLawrence/lookout-v3/server/internal/db"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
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
	for _, want := range []string{"can alter audit_entries", "owns", "docs/self-hosting.md"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("owner role: CheckAppRole error doesn't say %q: %v", want, err)
		}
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
	if err := db.CheckAppRole(ctx, d.App); err == nil || !strings.Contains(err.Error(), "holds UPDATE, DELETE or TRUNCATE on audit_entries") {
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
		if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "docs/self-hosting.md") {
			t.Errorf("Migrate with app role %q = %v, want an error saying %q and pointing to the guide", tc.role, err, tc.want)
		}
	}
}
