package db_test

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/JoshSLawrence/lookout/server/internal/db"
	"github.com/JoshSLawrence/lookout/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout/server/internal/db/migrations"
)

// The bootstraps this repository ships, each of which creates the roles and
// the search extensions as the database superuser (lists-at-scale.md §5.8),
// with the SQL as it is in each file.
var bootstraps = []struct {
	name, file string
	// sql returns the SQL the bootstrap runs, from the file.
	sql func(t *testing.T, file string) string
}{
	{"Compose's init script", "compose/postgres/init-roles.sh", heredoc},
	{"the Helm chart's role setup Job", "charts/lookout/templates/role-setup-job.yaml", heredoc},
	{"the self-hosting guide's Database roles page", "docs/self-hosting/database.md", guideSQL},
}

// heredoc returns the SQL between <<'SQL' and the line SQL, with the
// indentation of that line removed from each.
func heredoc(t *testing.T, file string) string {
	t.Helper()
	m := regexp.MustCompile(`(?s)<<'SQL'\n(.*?)\n([ \t]*)SQL\n`).FindStringSubmatch(read(t, file))
	if m == nil {
		t.Fatalf("%s has no <<'SQL' here-document", file)
	}
	var lines []string
	for line := range strings.SplitSeq(m[1], "\n") {
		lines = append(lines, strings.TrimPrefix(line, m[2]))
	}
	return strings.Join(lines, "\n")
}

// guideSQL returns the SQL that the Database roles page asks someone with their own
// PostgreSQL to run: its first sql block after "With your own Postgres".
func guideSQL(t *testing.T, file string) string {
	t.Helper()
	m := regexp.MustCompile("(?s)^# Database roles\n.*?\\*\\*With your own Postgres\\*\\*.*?```sql\n(.*?)```").FindStringSubmatch(read(t, file))
	if m == nil {
		t.Fatalf(`%s has no sql block after "With your own Postgres"`, file)
	}
	return m[1]
}

// repo is the repository's root.
var repo = os.DirFS("../../..")

// read returns a file in the repository, named from its root.
func read(t *testing.T, file string) string {
	t.Helper()
	b, err := fs.ReadFile(repo, file)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// psql runs a bootstrap's SQL as psql would, for the little of psql it uses:
// its variables, :'name' as a literal and :"name" as an identifier, \gexec,
// which runs each value a query returns, and \password, which sets a role's
// password. It returns the passwords set.
func psql(t *testing.T, pool *pgxpool.Pool, sql string, vars map[string]string) map[string]string {
	t.Helper()
	ctx := t.Context()
	passwords := map[string]string{}
	sql = regexp.MustCompile(`:'(\w+)'|:"(\w+)"`).ReplaceAllStringFunc(sql, func(ref string) string {
		name := ref[2 : len(ref)-1]
		v, ok := vars[name]
		if !ok {
			t.Fatalf("the SQL uses the psql variable %s, which the test doesn't set", name)
		}
		if ref[1] == '"' {
			return pgx.Identifier{v}.Sanitize()
		}
		return "'" + strings.ReplaceAll(v, "'", "''") + "'"
	})
	exec := func(stmt string) {
		t.Helper()
		if _, err := pool.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	var stmt strings.Builder
	for line := range strings.SplitSeq(sql, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case stmt.Len() == 0 && (trimmed == "" || strings.HasPrefix(trimmed, "--")):
		case stmt.Len() == 0 && strings.HasPrefix(trimmed, `\password `):
			role := strings.TrimSpace(strings.TrimPrefix(trimmed, `\password `))
			passwords[role] = randomPassword(t)
			exec("ALTER ROLE " + pgx.Identifier{role}.Sanitize() + " PASSWORD '" + passwords[role] + "'")
		case strings.HasSuffix(trimmed, `\gexec`):
			stmt.WriteString(strings.TrimSuffix(trimmed, `\gexec`))
			rows, err := pool.Query(ctx, stmt.String())
			if err != nil {
				t.Fatalf("%s: %v", stmt.String(), err)
			}
			generated, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil {
				t.Fatalf("%s: %v", stmt.String(), err)
			}
			for _, g := range generated {
				exec(g)
			}
			stmt.Reset()
		case strings.HasPrefix(trimmed, `\`):
			t.Fatalf("the SQL has a psql command the test doesn't know: %s", trimmed)
		default:
			stmt.WriteString(line + "\n")
			if strings.HasSuffix(trimmed, ";") {
				exec(stmt.String())
				stmt.Reset()
			}
		}
	}
	if strings.TrimSpace(stmt.String()) != "" {
		t.Fatalf("the SQL ends without a ;: %s", stmt.String())
	}
	return passwords
}

func randomPassword(t *testing.T) string {
	t.Helper()
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

// extensions returns which of the search extensions the database has.
func extensions(t *testing.T, pool *pgxpool.Pool) []string {
	t.Helper()
	rows, err := pool.Query(t.Context(), `SELECT extname FROM pg_extension WHERE extname = ANY($1) ORDER BY extname`, db.SearchExtensions)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// Each bootstrap, run on an empty database as the superuser, leaves both
// search extensions there, and migrate, as the owner role it creates, then
// succeeds, with the app role it creates fit for api and worker. So a new
// install of anything this repository ships needs no extra step.
func TestEachBootstrapCreatesTheSearchExtensions(t *testing.T) {
	for _, b := range bootstraps {
		t.Run(b.name, func(t *testing.T) {
			d := dbtest.NewBare(t)
			sql := b.sql(t, b.file)
			// The Compose script and the guide name the roles; the Helm Job
			// takes them from psql variables.
			for from, to := range map[string]string{"lookout_owner": d.OwnerRole, "lookout_app": d.AppRole} {
				sql = regexp.MustCompile(`\b`+from+`\b`).ReplaceAllString(sql, to)
			}
			passwords := psql(t, d.Admin, sql, map[string]string{
				"owner_password": randomPassword(t),
				"app_password":   randomPassword(t),
				"owner_role":     d.OwnerRole,
				"app_role":       d.AppRole,
			})
			for _, role := range []string{d.OwnerRole, d.AppRole} {
				if passwords[role] == "" {
					// As the Helm Job does after its SQL, and the Compose
					// script with its variables.
					passwords[role] = randomPassword(t)
					if _, err := d.Admin.Exec(t.Context(), "ALTER ROLE "+pgx.Identifier{role}.Sanitize()+" PASSWORD '"+passwords[role]+"'"); err != nil {
						t.Fatal(err)
					}
				}
			}
			if got := extensions(t, d.Admin); !slices.Equal(got, db.SearchExtensions) {
				t.Fatalf("after the bootstrap, the database has the extensions %q, want %q", got, db.SearchExtensions)
			}

			owner := d.Connect(d.OwnerRole, passwords[d.OwnerRole])
			if err := db.Migrate(t.Context(), owner, d.AppRole, slog.New(slog.DiscardHandler)); err != nil {
				t.Fatalf("migrate as the owner role: %v", err)
			}
			if err := db.CheckAppRole(t.Context(), d.Connect(d.AppRole, passwords[d.AppRole])); err != nil {
				t.Errorf("CheckAppRole: %v", err)
			}
			var folded string
			if err := owner.QueryRow(t.Context(), "SELECT search_fold('  Zoë  Müller ')").Scan(&folded); err != nil || folded != "zoe muller" {
				t.Errorf("search_fold = %q, %v; want zoe muller", folded, err)
			}
		})
	}
}

// snapshot describes everything in the database that migrate could change:
// the schema version, every object in the schema and the extensions.
func snapshot(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	ctx := t.Context()
	version := "none"
	var hasVersions bool
	if err := pool.QueryRow(ctx, "SELECT to_regclass('goose_db_version') IS NOT NULL").Scan(&hasVersions); err != nil {
		t.Fatal(err)
	}
	if hasVersions {
		if err := pool.QueryRow(ctx, "SELECT max(version_id)::text FROM goose_db_version").Scan(&version); err != nil {
			t.Fatal(err)
		}
	}
	var objects string
	err := pool.QueryRow(ctx, `
		SELECT concat_ws(E'\n',
			(SELECT string_agg(relkind::text || ' ' || oid::regclass::text || ' ' || coalesce(relacl::text, ''), E'\n' ORDER BY oid::regclass::text)
				FROM pg_class WHERE relnamespace = 'public'::regnamespace),
			(SELECT string_agg('function ' || oid::regprocedure::text, E'\n' ORDER BY oid::regprocedure::text)
				FROM pg_proc WHERE pronamespace = 'public'::regnamespace),
			(SELECT string_agg('extension ' || extname, E'\n' ORDER BY extname) FROM pg_extension))`).Scan(&objects)
	if err != nil {
		t.Fatal(err)
	}
	return "version " + version + "\n" + objects
}

// searchVersion is the migration that adds search, the first to need the
// extensions.
const searchVersion = 69

// A database set up the old way, before the bootstraps created the
// extensions, whether new or migrated up to just before search: migrate
// stops with §5.8's message, which says who runs what, changing nothing.
// Once the command it gives is run as the superuser, migrate succeeds.
func TestMigrateStopsWithoutTheSearchExtensions(t *testing.T) {
	for _, before := range []string{"a new database", "a database migrated up to search"} {
		t.Run(before, func(t *testing.T) {
			d := dbtest.New(t)
			ctx := t.Context()
			// The old bootstraps made the roles and nothing else.
			if _, err := d.Admin.Exec(ctx, "DROP EXTENSION pg_trgm, unaccent"); err != nil {
				t.Fatal(err)
			}
			if before == "a database migrated up to search" {
				provider, err := goose.NewProvider(goose.DialectPostgres, stdlib.OpenDBFromPool(d.Owner), migrations.FS)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := provider.UpTo(ctx, searchVersion-1); err != nil {
					t.Fatal(err)
				}
			}
			was := snapshot(t, d.Admin)
			t.Logf("before: %s, without the extensions", strings.SplitN(was, "\n", 2)[0])

			err := db.Migrate(ctx, d.Owner, d.AppRole, slog.New(slog.DiscardHandler))
			t.Logf("migrate stopped:\n%v", err)
			ext, ok := errors.AsType[*db.SearchExtensionsError](err)
			if !ok {
				t.Fatalf("Migrate = %v, want a SearchExtensionsError", err)
			}
			owner := d.Owner.Config().ConnConfig.User
			want := fmt.Sprintf(`The database needs the pg_trgm and unaccent extensions, and %s may not create them.
Run this once, as a database superuser, then run migrate again:

  CREATE EXTENSION IF NOT EXISTS pg_trgm SCHEMA public; CREATE EXTENSION IF NOT EXISTS unaccent SCHEMA public;

With Docker Compose:
  docker compose exec -T postgres psql -U lookout -d lookout -c 'CREATE EXTENSION IF NOT EXISTS pg_trgm SCHEMA public; CREATE EXTENSION IF NOT EXISTS unaccent SCHEMA public;'

On a managed PostgreSQL, allow both extensions first. See docs/self-hosting/upgrading.md, "Upgrading to the search extensions".

Missing: pg_trgm, unaccent. PostgreSQL said: `, owner)
			if !strings.HasPrefix(ext.Error(), want) || !strings.Contains(ext.Error(), `permission denied to create extension "pg_trgm"`) {
				t.Errorf("Migrate's error:\n%s\nwant:\n%s…permission denied to create extension \"pg_trgm\"…", ext.Error(), want)
			}
			if !strings.Contains(read(t, "docs/self-hosting/upgrading.md"), "\n### Upgrading to the search extensions\n") {
				t.Error(`docs/self-hosting/upgrading.md has no "Upgrading to the search extensions", which the error names`)
			}
			if now := snapshot(t, d.Admin); now != was {
				t.Errorf("Migrate changed the database. Before:\n%s\nAfter:\n%s", was, now)
			}

			// What the error says to run, as the superuser.
			if _, err := d.Admin.Exec(ctx, db.CreateSearchExtensionsSQL); err != nil {
				t.Fatal(err)
			}
			if err := db.Migrate(ctx, d.Owner, d.AppRole, slog.New(slog.DiscardHandler)); err != nil {
				t.Fatalf("Migrate, once the extensions exist: %v", err)
			}
			t.Logf("after the command, migrate succeeded: %s", strings.SplitN(snapshot(t, d.Admin), "\n", 2)[0])
		})
	}
}

// Missing only one of them is the same.
func TestMigrateStopsWithoutOneSearchExtension(t *testing.T) {
	d := dbtest.New(t)
	if _, err := d.Admin.Exec(t.Context(), "DROP EXTENSION unaccent"); err != nil {
		t.Fatal(err)
	}
	err := db.Migrate(t.Context(), d.Owner, d.AppRole, slog.New(slog.DiscardHandler))
	if ext, ok := errors.AsType[*db.SearchExtensionsError](err); !ok || !slices.Equal(ext.Missing, []string{"unaccent"}) {
		t.Fatalf("Migrate = %v, want a SearchExtensionsError missing unaccent", err)
	}
}

// A role that may create them, as a superuser running migrate may, isn't
// stopped: migration 00069 creates them.
func TestMigrateCreatesTheSearchExtensionsWhenItMay(t *testing.T) {
	d := dbtest.New(t)
	ctx := t.Context()
	if _, err := d.Admin.Exec(ctx, "DROP EXTENSION pg_trgm, unaccent"); err != nil {
		t.Fatal(err)
	}
	// Trusted extensions need only CREATE on the database.
	if _, err := d.Admin.Exec(ctx, "GRANT CREATE ON DATABASE "+pgx.Identifier{d.Name}.Sanitize()+" TO "+pgx.Identifier{d.Owner.Config().ConnConfig.User}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, d.Owner, d.AppRole, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if got := extensions(t, d.Admin); !slices.Equal(got, db.SearchExtensions) {
		t.Errorf("after Migrate, the database has the extensions %q, want %q", got, db.SearchExtensions)
	}
}

// An extension in another schema than public, where migration 00069 uses
// it, as a DBA may have put it, stops migrate before it applies anything,
// with the command that moves it, rather than PostgreSQL's "function
// public.unaccent does not exist" after the migrations before.
func TestMigrateStopsOnASearchExtensionInAnotherSchema(t *testing.T) {
	d := dbtest.New(t)
	ctx := t.Context()
	if _, err := d.Admin.Exec(ctx, "CREATE SCHEMA extensions; ALTER EXTENSION unaccent SET SCHEMA extensions"); err != nil {
		t.Fatal(err)
	}
	was := snapshot(t, d.Admin)

	err := db.Migrate(ctx, d.Owner, d.AppRole, slog.New(slog.DiscardHandler))
	ext, ok := errors.AsType[*db.SearchExtensionsError](err)
	if !ok || len(ext.Missing) != 0 || !slices.Equal(ext.Elsewhere, []db.MisplacedExtension{{Name: "unaccent", Schema: "extensions"}}) {
		t.Fatalf("Migrate = %v, want a SearchExtensionsError with unaccent in schema extensions", err)
	}
	want := `The database has the unaccent extension in schema "extensions", and Lookout needs it in schema public.
Run this once, as a database superuser, then run migrate again:

  ALTER EXTENSION unaccent SET SCHEMA public;

With Docker Compose:
  docker compose exec -T postgres psql -U lookout -d lookout -c 'ALTER EXTENSION unaccent SET SCHEMA public;'

See docs/self-hosting/upgrading.md, "Upgrading to the search extensions".`
	if ext.Error() != want {
		t.Errorf("Migrate's error:\n%s\nwant:\n%s", ext.Error(), want)
	}
	if now := snapshot(t, d.Admin); now != was {
		t.Errorf("Migrate changed the database. Before:\n%s\nAfter:\n%s", was, now)
	}

	if _, err := d.Admin.Exec(ctx, ext.Commands()); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, d.Owner, d.AppRole, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("Migrate, once the extension is in public: %v", err)
	}
}

// With one missing and one elsewhere, the error gives both commands, moving
// first.
func TestMigrateNamesEveryMisplacedOrMissingExtension(t *testing.T) {
	d := dbtest.New(t)
	ctx := t.Context()
	if _, err := d.Admin.Exec(ctx, "DROP EXTENSION unaccent; CREATE SCHEMA extensions; ALTER EXTENSION pg_trgm SET SCHEMA extensions"); err != nil {
		t.Fatal(err)
	}
	err := db.Migrate(ctx, d.Owner, d.AppRole, slog.New(slog.DiscardHandler))
	ext, ok := errors.AsType[*db.SearchExtensionsError](err)
	if !ok {
		t.Fatalf("Migrate = %v, want a SearchExtensionsError", err)
	}
	if want := "ALTER EXTENSION pg_trgm SET SCHEMA public; " + db.CreateSearchExtensionsSQL; ext.Commands() != want {
		t.Errorf("Commands() = %q, want %q", ext.Commands(), want)
	}
	if _, err := d.Admin.Exec(ctx, ext.Commands()); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, d.Owner, d.AppRole, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("Migrate, after the commands: %v", err)
	}
}

// Once search_fold uses unaccent, unaccent can't be dropped from under it,
// which would break every write to accounts, Teams and app registrations.
func TestTheSearchExtensionsCantBeDroppedFromUnderSearch(t *testing.T) {
	d := dbtest.Migrated(t)
	for _, name := range db.SearchExtensions {
		_, err := d.Admin.Exec(t.Context(), "DROP EXTENSION "+name)
		if pgErr, ok := errors.AsType[*pgconn.PgError](err); !ok || pgErr.Code != "2BP01" {
			t.Errorf("DROP EXTENSION %s = %v, want it refused as other objects depend on it (2BP01)", name, err)
		}
	}
}
