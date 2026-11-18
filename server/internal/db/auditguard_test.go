package db_test

import (
	"errors"
	"maps"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
)

// The audit log's append-only trigger holds against the app role only while
// nothing it can call runs with more privileges than it has. A SECURITY
// DEFINER function runs as its owner, a rule rewrites a statement into
// another, and an INSTEAD OF trigger on a view writes wherever its function
// says: any of them, owned by the owner role, could update or delete audit
// entries on the app role's behalf. None exist; a migration that adds one
// fails here until it's listed in allowedPrivilegedObjects, with why.
var allowedPrivilegedObjects = map[string]string{}

func TestNoPrivilegedRoutinesOrRules(t *testing.T) {
	d := dbtest.Migrated(t)
	rows, err := d.Owner.Query(t.Context(), `
		SELECT 'SECURITY DEFINER function ' || p.oid::regprocedure::text
		FROM pg_proc p
		WHERE p.prosecdef AND p.pronamespace = current_schema()::regnamespace
		UNION ALL
		SELECT 'rule ' || r.rulename || ' on ' || r.ev_class::regclass::text
		FROM pg_rewrite r
		JOIN pg_class c ON c.oid = r.ev_class
		WHERE r.rulename <> '_RETURN' AND c.relnamespace = current_schema()::regnamespace
		UNION ALL
		SELECT 'INSTEAD OF trigger ' || t.tgname || ' on ' || t.tgrelid::regclass::text
		FROM pg_trigger t
		JOIN pg_class c ON c.oid = t.tgrelid
		WHERE NOT t.tgisinternal AND t.tgtype & 64 <> 0 AND c.relnamespace = current_schema()::regnamespace
		UNION ALL
		-- Event triggers fire on DDL in every schema.
		SELECT 'event trigger ' || evtname FROM pg_event_trigger
		ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	found, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	for _, obj := range found {
		if _, ok := allowedPrivilegedObjects[obj]; !ok {
			t.Errorf("%s: it could write the audit log with its owner's privileges. Drop it, or list it in allowedPrivilegedObjects with why it can't touch audit_entries", obj)
		}
	}
	for obj := range allowedPrivilegedObjects {
		if !slices.Contains(found, obj) {
			t.Errorf("allowedPrivilegedObjects lists %s, which no longer exists: drop it from the list", obj)
		}
	}
}

// Ways round the append-only trigger other than the statements
// TestAppRoleCannotTamperWithTheAuditLog tries: reading a file into the
// table, taking it over, and moving its identity sequence so new entries
// reuse or skip IDs. USAGE and SELECT on a sequence don't allow setval.
func TestAppRoleCannotGetRoundTheAuditLog(t *testing.T) {
	d := dbtest.Migrated(t)
	ctx := t.Context()
	var seq string
	if err := d.Owner.QueryRow(ctx, `SELECT pg_get_serial_sequence('audit_entries', 'id')`).Scan(&seq); err != nil || seq == "" {
		t.Fatalf("the audit log's identity sequence: %q, %v", seq, err)
	}
	for _, stmt := range []string{
		`COPY audit_entries (acting_role, action, target_type, target_id) FROM '/etc/hostname'`,
		`COPY audit_entries TO '/tmp/audit_entries'`,
		`ALTER TABLE audit_entries OWNER TO CURRENT_USER`,
		`ALTER TABLE audit_entries RENAME TO audit_entries_old`,
		`ALTER TABLE audit_entries ALTER COLUMN action DROP NOT NULL`,
		`CREATE RULE tamper AS ON INSERT TO audit_entries DO INSTEAD NOTHING`,
		`CREATE TRIGGER tamper BEFORE INSERT ON audit_entries FOR EACH ROW EXECUTE FUNCTION audit_entries_append_only()`,
		`SELECT setval('` + seq + `', 1, false)`,
		`ALTER SEQUENCE ` + seq + ` RESTART WITH 1`,
		`ALTER FUNCTION audit_entries_append_only() OWNER TO CURRENT_USER`,
		`DROP FUNCTION audit_entries_append_only() CASCADE`,
	} {
		_, err := d.App.Exec(ctx, stmt)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != insufficientPrivilege {
			t.Errorf("app role: %s: err = %v, want insufficient_privilege (%s)", stmt, err, insufficientPrivilege)
		}
	}
}

// tablePrivileges are what the app role may do to a table.
type tablePrivileges string

const (
	// readWrite is every table api and worker change.
	readWrite tablePrivileges = "SELECT, INSERT, UPDATE, DELETE"
	// appendOnly tables are written once per row and never changed.
	appendOnly tablePrivileges = "SELECT, INSERT"
	readOnly   tablePrivileges = "SELECT"
)

// appRoleTables is every table in the schema migrate creates and what the
// app role may do to it, as db.GrantAppRole grants it. A new table fails
// TestAppRoleGrantsMatchTheDocs until it's listed here, so whoever adds it
// decides whether it's append-only, as the audit log is, and if so lists
// it in readOnlyTables (roles.go) too.
var appRoleTables = map[string]tablePrivileges{
	"audit_entries":     appendOnly,
	"master_key_checks": appendOnly,
	"goose_db_version":  readOnly,
	"river_migration":   readOnly,
}

func TestAppRoleGrantsMatchTheDocs(t *testing.T) {
	d := dbtest.Migrated(t)
	// SELECT, INSERT, UPDATE and REFERENCES can also be granted on single
	// columns, which has_table_privilege doesn't see: a column-level UPDATE
	// on audit_entries would pass it. has_any_column_privilege sees both.
	rows, err := d.Owner.Query(t.Context(), `
		SELECT c.relname,
		       concat_ws(', ',
		           CASE WHEN has_any_column_privilege($1, c.oid, 'SELECT') THEN 'SELECT' END,
		           CASE WHEN has_any_column_privilege($1, c.oid, 'INSERT') THEN 'INSERT' END,
		           CASE WHEN has_any_column_privilege($1, c.oid, 'UPDATE') THEN 'UPDATE' END,
		           CASE WHEN has_table_privilege($1, c.oid, 'DELETE') THEN 'DELETE' END,
		           CASE WHEN has_table_privilege($1, c.oid, 'TRUNCATE') THEN 'TRUNCATE' END,
		           CASE WHEN has_any_column_privilege($1, c.oid, 'REFERENCES') THEN 'REFERENCES' END,
		           CASE WHEN has_table_privilege($1, c.oid, 'TRIGGER') THEN 'TRIGGER' END,
		           CASE WHEN has_table_privilege($1, c.oid, 'MAINTAIN') THEN 'MAINTAIN' END)
		FROM pg_class c
		WHERE c.relnamespace = current_schema()::regnamespace AND c.relkind IN ('r', 'p')
		ORDER BY 1`, d.AppRole)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for rows.Next() {
		var table, privileges string
		if err := rows.Scan(&table, &privileges); err != nil {
			t.Fatal(err)
		}
		got[table] = privileges
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(got) < 20 {
		t.Fatalf("found only %d tables: is the query looking at the right schema?", len(got))
	}
	for _, table := range slices.Sorted(maps.Keys(got)) {
		want := string(readWrite)
		if p, ok := appRoleTables[table]; ok {
			want = string(p)
		}
		// River reindexes its jobs table each night.
		if table == "river_job" {
			want += ", MAINTAIN"
		}
		if got[table] != want {
			t.Errorf("the app role holds %s on %s, want %s: grant it in db.GrantAppRole, or list the table in appRoleTables", got[table], table, want)
		}
	}
	for table := range appRoleTables {
		if _, ok := got[table]; !ok {
			t.Errorf("appRoleTables lists %s, which migrate doesn't create", table)
		}
	}
	// Views and sequences: read only, and the sequences' next values.
	var other string
	if err := d.Owner.QueryRow(t.Context(), `
		SELECT coalesce(string_agg(format('%s %s', c.relkind, c.relname), ', ' ORDER BY c.relname), '')
		FROM pg_class c
		WHERE c.relnamespace = current_schema()::regnamespace AND (
		    (c.relkind IN ('v', 'm') AND (has_any_column_privilege($1, c.oid, 'INSERT, UPDATE') OR has_table_privilege($1, c.oid, 'DELETE, TRUNCATE, TRIGGER')))
		    OR (c.relkind = 'S' AND has_sequence_privilege($1, c.oid, 'UPDATE')))`, d.AppRole).Scan(&other); err != nil {
		t.Fatal(err)
	}
	if other != "" {
		t.Errorf("the app role may write %s: views and sequences are read only to it", other)
	}
}
