package dbtest

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db"
)

func TestMain(m *testing.M) { Main(m) }

// catalogQueries read everything the migrations and Migrate's grants make,
// with ACLs as Postgres stores them, so their order and grantors count too.
// Each names objects rather than give their OIDs, which differ from one
// database to the next.
var catalogQueries = map[string]string{
	"the database": `
		SELECT datdba::regrole, encoding, datlocprovider, datcollate, datctype, datlocale, datcollversion,
		       datistemplate, datallowconn, datconnlimit, datacl, dattablespace
		FROM pg_database WHERE datname = current_database()`,
	"schemas":    `SELECT nspname, nspowner::regrole, nspacl FROM pg_namespace`,
	"extensions": `SELECT extname, extversion, extowner::regrole, extnamespace::regnamespace, extrelocatable, extconfig, extcondition FROM pg_extension`,
	"relations": `
		SELECT c.oid::regclass, relkind, relowner::regrole, relacl, relpersistence, reloptions, relreplident, relispopulated,
		       relrowsecurity, relforcerowsecurity, relispartition, pg_get_expr(relpartbound, c.oid), reltablespace, relnatts,
		       relchecks, relhasindex, relhasrules, relhastriggers, (SELECT amname FROM pg_am WHERE oid = relam),
		       CASE WHEN relkind IN ('v', 'm') THEN pg_get_viewdef(c.oid) END
		FROM pg_class c`,
	"columns": `
		SELECT attrelid::regclass, attnum, attname, attisdropped, format_type(atttypid, atttypmod), attnotnull, attidentity,
		       attgenerated, attcollation::regcollation, attstorage, attcompression, attstattarget, attislocal, attinhcount,
		       attacl, attoptions, attmissingval::text, pg_get_expr(adbin, adrelid)
		FROM pg_attribute LEFT JOIN pg_attrdef ON adrelid = attrelid AND adnum = attnum`,
	"indexes": `
		SELECT indexrelid::regclass, indrelid::regclass, pg_get_indexdef(indexrelid), indisunique, indisprimary, indisexclusion,
		       indimmediate, indisclustered, indisvalid, indisready, indislive, indisreplident
		FROM pg_index`,
	"constraints": `
		SELECT conrelid::regclass, contypid::regtype, conname, contype, connamespace::regnamespace, pg_get_constraintdef(oid, true),
		       condeferrable, condeferred, convalidated, conislocal, coninhcount, connoinherit, conindid::regclass, confrelid::regclass
		FROM pg_constraint`,
	"triggers": `
		SELECT tgrelid::regclass, pg_get_triggerdef(oid), tgenabled, tgisinternal, tgfoid::regprocedure
		FROM pg_trigger`,
	"event triggers": `SELECT evtname, evtevent, evtowner::regrole, evtfoid::regprocedure, evtenabled, evttags FROM pg_event_trigger`,
	"rules":          `SELECT ev_class::regclass, rulename, ev_type, ev_enabled, is_instead, pg_get_ruledef(oid) FROM pg_rewrite`,
	"policies":       `SELECT polrelid::regclass, polname, polcmd, polpermissive, polroles::regrole[], pg_get_expr(polqual, polrelid), pg_get_expr(polwithcheck, polrelid) FROM pg_policy`,
	"routines": `
		SELECT oid::regprocedure, proowner::regrole, proacl, prokind, prosecdef, proleakproof, proisstrict, provolatile,
		       proparallel, proconfig, pg_get_function_result(oid), prosrc, CASE WHEN prokind IN ('f', 'p') THEN pg_get_functiondef(oid) END
		FROM pg_proc`,
	"types": `
		SELECT t.oid::regtype, typowner::regrole, typacl, typtype, typcategory, typnotnull, typbasetype::regtype, typtypmod, typdefault,
		       (SELECT string_agg(enumlabel, ',' ORDER BY enumsortorder) FROM pg_enum WHERE enumtypid = t.oid)
		FROM pg_type t`,
	"sequences": `
		SELECT seqrelid::regclass, seqtypid::regtype, seqstart, seqincrement, seqmax, seqmin, seqcache, seqcycle,
		       last_value, sequenceowner
		FROM pg_sequence JOIN (SELECT format('%I.%I', schemaname, sequencename)::regclass AS rel, sequenceowner, last_value FROM pg_sequences) v ON rel = seqrelid`,
	"operators":           `SELECT oid::regoperator, oprowner::regrole FROM pg_operator`,
	"default privileges":  `SELECT defaclrole::regrole, defaclnamespace::regnamespace, defaclobjtype, defaclacl FROM pg_default_acl`,
	"initial privileges":  `SELECT pg_describe_object(classoid, objoid, objsubid), privtype, initprivs FROM pg_init_privs`,
	"settings":            `SELECT setrole::regrole, setconfig FROM pg_db_role_setting JOIN pg_database d ON d.oid = setdatabase WHERE datname = current_database()`,
	"comments":            `SELECT pg_describe_object(classoid, objoid, objsubid), description FROM pg_description`,
	"publications":        `SELECT pubname, pubowner::regrole FROM pg_publication`,
	"statistics objects":  `SELECT stxname, stxowner::regrole, pg_get_statisticsobjdef(oid) FROM pg_statistic_ext`,
	"inheritance":         `SELECT inhrelid::regclass, inhparent::regclass, inhseqno FROM pg_inherits`,
	"dependencies":        `SELECT pg_describe_object(classid, objid, objsubid), pg_describe_object(refclassid, refobjid, refobjsubid), deptype FROM pg_depend`,
	"owners and grantees": `SELECT pg_describe_object(classid, objid, objsubid), refobjid::regrole, deptype FROM pg_shdepend JOIN pg_database d ON d.oid = dbid WHERE datname = current_database() AND refclassid = 'pg_authid'::regclass`,
	"on the database":     `SELECT refobjid::regrole, deptype FROM pg_shdepend JOIN pg_database d ON classid = 'pg_database'::regclass AND objid = d.oid WHERE datname = current_database()`,
	"the roles": `
		SELECT rolname, rolsuper, rolinherit, rolcreaterole, rolcreatedb, rolcanlogin, rolreplication, rolbypassrls, rolconnlimit, rolconfig,
		       ARRAY(SELECT roleid::regrole FROM pg_auth_members WHERE member = r.oid), ARRAY(SELECT member::regrole FROM pg_auth_members WHERE roleid = r.oid)
		FROM pg_roles r WHERE starts_with(rolname, current_database() || '_')`,
	"migrations":         `SELECT id, version_id, is_applied FROM goose_db_version`,
	"River's migrations": `SELECT line, version FROM river_migration`,
}

// generated matches what Postgres generates from an OID or a WAL position,
// which differ even between two migrated databases: the names of TOAST
// tables and of foreign keys' triggers, and the position some builds stamp on
// each column's options as it's created. They're separate so that each starts
// with literal text, which regexp searches for quickly.
var generated = []*regexp.Regexp{
	regexp.MustCompile(`(pg_toast_)\d+`),
	regexp.MustCompile(`(RI_ConstraintTrigger_[ac]_)\d+`),
	regexp.MustCompile(`(pg_attver=)\d+`),
}

// describe returns every row of catalogQueries, with how many rows each
// table and system catalog has, in d's database, with d's names replaced.
func describe(t *testing.T, d *DB) map[string][]string {
	t.Helper()
	ctx := t.Context()
	names := strings.NewReplacer(d.Name+"_owner", "<owner>", d.Name+"_app", "<app>", d.Name, "<database>")
	out := map[string][]string{}
	query := func(what, sql string) {
		t.Helper()
		rows, _ := d.Admin.Query(ctx, "SELECT q::text FROM ("+sql+") q")
		got, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		for i := range got {
			got[i] = names.Replace(got[i])
			for _, re := range generated {
				got[i] = re.ReplaceAllString(got[i], "${1}<n>")
			}
		}
		slices.Sort(got)
		out[what] = got
	}
	for what, sql := range catalogQueries {
		query(what, sql)
	}

	// Catalogs that every database shares, and the planner's statistics,
	// which autovacuum writes, differ from moment to moment.
	rows, _ := d.Admin.Query(ctx, `
		SELECT c.oid::regclass::text FROM pg_class c JOIN pg_namespace n ON n.oid = relnamespace
		WHERE relkind IN ('r', 'p') AND NOT relisshared AND nspname <> 'information_schema'
		  AND relname NOT IN ('pg_statistic', 'pg_statistic_ext_data')`)
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	var counts []string
	for _, table := range tables {
		counts = append(counts, fmt.Sprintf("SELECT '%s' AS name, count(*) FROM %s", strings.ReplaceAll(table, "'", "''"), table))
	}
	query("row counts", strings.Join(counts, " UNION ALL "))
	return out
}

// differences are the rows that are in only one of a and b.
func differences(a, b map[string][]string) []string {
	var out []string
	for _, what := range slices.Sorted(maps.Keys(a)) {
		count := map[string]int{}
		for _, row := range a[what] {
			count[row]++
		}
		for _, row := range b[what] {
			count[row]--
		}
		for _, row := range slices.Sorted(maps.Keys(count)) {
			switch n := count[row]; {
			case n > 0:
				out = append(out, what+": only in the first: "+row)
			case n < 0:
				out = append(out, what+": only in the second: "+row)
			}
		}
	}
	return out
}

// TestTemplateMatchesMigrating checks that a test's database and roles are
// the same when Migrated copies the template as when it migrates an empty
// database: the same objects, with the same definitions, owners and
// privileges, and the same migrations recorded.
func TestTemplateMatchesMigrating(t *testing.T) {
	migrated := New(t)
	if err := db.Migrate(t.Context(), migrated.Owner, migrated.AppRole, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	copied := Migrated(t)
	if current.template == nil {
		t.Fatal("Migrated made no template, so this compares nothing: LOOKOUT_TEST_DATABASE_URL's user must be a superuser")
	}

	want, got := describe(t, migrated), describe(t, copied)
	for _, d := range differences(want, got) {
		t.Errorf("a migrated database and a copy of the template differ: %s", d)
	}

	// What's compared includes Lookout's and River's tables and the
	// grants on them.
	for what, row := range map[string]string{
		"relations":           "(audit_entries,r,<owner>,\"{<owner>=arwdDxtm/<owner>,<app>=ar/<owner>}\"",
		"owners and grantees": "(\"table river_job\",<app>,a)",
		"triggers":            "(audit_entries,",
		"migrations":          "(1,0,t)",
		"River's migrations":  "(main,1)",
	} {
		if !slices.ContainsFunc(got[what], func(s string) bool { return strings.HasPrefix(s, row) }) {
			t.Errorf("no row of %s starts %s, of:\n%s", what, row, strings.Join(got[what], "\n"))
		}
	}

	// The template's own roles mean nothing in the copy.
	for what, rows := range got {
		for _, row := range rows {
			if strings.Contains(row, current.template.name) {
				t.Errorf("%s in the copy names one of the template's roles: %s", what, row)
			}
		}
	}
}

// TestTemplateComparisonCatchesDifferences checks that the comparison
// TestTemplateMatchesMigrating makes notices each kind of difference that
// copying a template could make.
func TestTemplateComparisonCatchesDifferences(t *testing.T) {
	d := Migrated(t)
	before := describe(t, d)
	owner, app := pgx.Identifier{d.Name + "_owner"}.Sanitize(), pgx.Identifier{d.AppRole}.Sanitize()
	cases := []struct{ what, do, want string }{
		{"a table's owner", "ALTER TABLE teams OWNER TO CURRENT_USER", "relations: only in the second: (teams,r,<admin>,"},
		{"a view's owner", "ALTER VIEW attention_client_secret_view OWNER TO CURRENT_USER", "relations: only in the second: (attention_client_secret_view,v,<admin>,"},
		{"a routine's owner", "ALTER FUNCTION audit_entries_append_only() OWNER TO CURRENT_USER", `routines: only in the second: ("audit_entries_append_only()",<admin>,`},
		{"a type's owner", "ALTER TYPE river_job_state OWNER TO CURRENT_USER", "types: only in the second: (river_job_state,<admin>,"},
		{"the schema's owner", "ALTER SCHEMA public OWNER TO CURRENT_USER", "schemas: only in the second: (public,<admin>,"},
		{"a missing grant", "REVOKE DELETE ON claims FROM " + app, `relations: only in the second: (claims,r,<owner>,"{<owner>=arwdDxtm/<owner>,<app>=arw/<owner>}"`},
		{"an extra grant", "GRANT UPDATE ON audit_entries TO " + app, `relations: only in the second: (audit_entries,r,<owner>,"{<owner>=arwdDxtm/<owner>,<app>=arw/<owner>}"`},
		{"a column grant", "GRANT UPDATE (version) ON master_key_checks TO " + app, `owners and grantees: only in the second: ("column version of table master_key_checks",<app>,a)`},
		{"a schema grant", "GRANT CREATE ON SCHEMA public TO " + app, "<app>=UC/"},
		{"a database grant", "GRANT CREATE ON DATABASE " + pgx.Identifier{d.Name}.Sanitize() + " TO " + app, "on the database: only in the second: (<app>,a)"},
		{"default privileges", "ALTER DEFAULT PRIVILEGES FOR ROLE " + owner + " GRANT SELECT ON TABLES TO " + app, "default privileges: only in the second: (<owner>,-,r,"},
		{"a disabled trigger", "ALTER TABLE audit_entries DISABLE TRIGGER USER", `EXECUTE FUNCTION audit_entries_append_only()",D,f,`},
		{"a column's default", "ALTER TABLE organizations ALTER name SET DEFAULT 'x'", "'x'::text)"},
		{"a column", "ALTER TABLE organizations ADD extra int", "columns: only in the second: (organizations,"},
		{"an index", "CREATE INDEX extra ON teams (name)", "indexes: only in the second: (extra,teams,"},
		{"a migration", "DELETE FROM goose_db_version WHERE version_id = 1", "migrations: only in the first: "},
		{"a row", "INSERT INTO river_queue (name, created_at, updated_at) VALUES ('x', now(), now())", "row counts: only in the second: (river_queue,1)"},
	}
	for _, tc := range cases {
		if _, err := d.Admin.Exec(t.Context(), tc.do); err != nil {
			t.Fatalf("%s: %v", tc.what, err)
		}
	}
	got := differences(before, describe(t, d))
	admin := d.Admin.Config().ConnConfig.User
	for _, tc := range cases {
		want := strings.ReplaceAll(tc.want, "<admin>", admin)
		if !slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, want) }) {
			t.Errorf("the comparison didn't notice %s: no difference contains %s, of:\n%s", tc.what, want, strings.Join(got, "\n"))
		}
	}
}

// cleanupTB is a testing.TB whose clean-ups run when the test says.
type cleanupTB struct {
	testing.TB
	failed   bool
	cleanups []func()
}

func (c *cleanupTB) Cleanup(f func()) { c.cleanups = append(c.cleanups, f) }
func (c *cleanupTB) Failed() bool     { return c.failed }
func (c *cleanupTB) end() {
	for _, f := range slices.Backward(c.cleanups) {
		f()
	}
}

// exists reports whether the test server has a database or role by name.
func exists(t *testing.T, pool *pgxpool.Pool, name string) bool {
	t.Helper()
	var found bool
	if err := pool.QueryRow(t.Context(), `SELECT EXISTS (
		SELECT 1 FROM (SELECT datname FROM pg_database UNION ALL SELECT rolname FROM pg_roles) n WHERE datname = $1)`, name).Scan(&found); err != nil {
		t.Fatal(err)
	}
	return found
}

// runsOwn lists the run's databases and roles.
func runsOwn(t *testing.T, pool *pgxpool.Pool) []string {
	t.Helper()
	rows, _ := pool.Query(t.Context(), `
		SELECT name FROM (SELECT datname AS name FROM pg_database UNION ALL SELECT rolname FROM pg_roles) n
		WHERE starts_with(name, $1) ORDER BY name`, current.name+"_")
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return names
}

// TestFailedTestLeavesNothing checks that a test that fails or panics,
// after which the process may never reach Main's clean-up, leaves neither
// its own database and roles nor the template, and that the next test gets
// a new template.
func TestFailedTestLeavesNothing(t *testing.T) {
	for _, tc := range []struct {
		what   string
		failed bool
		end    func(c *cleanupTB)
	}{
		{"fails", true, func(c *cleanupTB) { c.end() }},
		// As testing does: the panic runs the clean-ups, before it's the
		// test's failure.
		{"panics", false, func(c *cleanupTB) {
			defer func() { _ = recover() }()
			defer c.end()
			panic("deliberate")
		}},
	} {
		t.Run(tc.what, func(t *testing.T) {
			watch := New(t)
			failed := &cleanupTB{TB: t, failed: tc.failed}
			d := Migrated(failed)
			for _, name := range []string{d.Name, d.Name + "_owner", d.AppRole, current.template.name, current.template.ownerRole()} {
				if !exists(t, watch.Admin, name) {
					t.Errorf("%s doesn't exist while the test runs", name)
				}
			}
			tc.end(failed)
			left := runsOwn(t, watch.Admin)
			if want := []string{watch.Name, watch.AppRole, watch.Name + "_owner"}; !slices.Equal(left, want) {
				t.Errorf("after the test, the run has %v, want only %v, which another test's using", left, want)
			}
			if err := db.CheckSchema(t.Context(), Migrated(t).App); err != nil {
				t.Errorf("the next test's database: %v", err)
			}
		})
	}
}

// TestDropDeadRuns checks that a run drops what a process that's gone left
// behind, and nothing of one that's still there, whichever database it's
// connected to.
func TestDropDeadRuns(t *testing.T) {
	d := New(t)
	ctx := t.Context()
	id := func() string {
		id, err := randomHex()
		if err != nil {
			t.Fatal(err)
		}
		return runPrefix + id
	}
	connect := func(name string) *pgx.Conn {
		cfg := d.Admin.Config().ConnConfig.Copy()
		cfg.RuntimeParams["application_name"] = name
		conn, err := pgx.ConnectConfig(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		return conn
	}
	// Both are live while they're set up, as other packages' tests may be
	// dropping dead runs too.
	dead, live := id(), id()
	dying, alive := connect(dead), connect(live)
	for _, name := range []string{dead, live} {
		for _, sql := range []string{
			"CREATE ROLE " + name + "_1_owner",
			"CREATE DATABASE " + name + "_1 OWNER " + name + "_1_owner",
		} {
			if err := current.exec(ctx, sql); err != nil {
				t.Fatal(err)
			}
		}
	}
	// What tests from before runs had names left behind isn't a run's.
	other := strings.Replace(id(), runPrefix, "lookout_test_", 1)
	if err := current.exec(ctx, "CREATE ROLE "+other+"_owner"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := current.exec(context.Background(), "DROP ROLE "+other+"_owner"); err != nil {
			t.Error(err)
		}
	})
	if err := dying.Close(ctx); err != nil {
		t.Error(err)
	}

	// The server takes a moment to see that the connection's closed, and
	// another process may be dropping the run.
	for deadline := time.Now().Add(cleanupTimeout); exists(t, d.Admin, dead+"_1") || exists(t, d.Admin, dead+"_1_owner"); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("dropDeadRuns left the dead run's database or role")
		}
		dropDeadRuns(ctx, alive)
	}
	for _, name := range []string{live + "_1", live + "_1_owner", other + "_owner", d.Name, d.AppRole} {
		if !exists(t, d.Admin, name) {
			t.Errorf("dropDeadRuns dropped %s, which isn't a dead run's", name)
		}
	}

	if err := dropRun(ctx, alive, live); err != nil {
		t.Error(err)
	}
	if err := alive.Close(ctx); err != nil {
		t.Error(err)
	}
	if exists(t, d.Admin, live+"_1") || exists(t, d.Admin, live+"_1_owner") {
		t.Error("dropRun left the run's database or role")
	}
}
