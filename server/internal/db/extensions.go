package db

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// SearchExtensions are the PostgreSQL extensions that Lookout's search needs
// (lists-at-scale.md §5.8), in the order they're created. Each setup's
// bootstrap creates them as the database superuser, as the owner role may
// not: compose/postgres/init-roles.sh, the Helm chart's role setup Job, and
// docs/self-hosting/database.md.
var SearchExtensions = []string{"pg_trgm", "unaccent"}

// CreateSearchExtensionsSQL is the one command that creates them, in schema
// public, safe to run twice. migrate's error and the guide give it as is.
const CreateSearchExtensionsSQL = "CREATE EXTENSION IF NOT EXISTS pg_trgm SCHEMA public; CREATE EXTENSION IF NOT EXISTS unaccent SCHEMA public;"

// MisplacedExtension is one of SearchExtensions in a schema other than
// public, where migration 00069 looks for it.
type MisplacedExtension struct {
	Name, Schema string
}

// SearchExtensionsError means the database lacks one of SearchExtensions,
// and the role migrate connects as may not create it, or has one in another
// schema than public. migrate returns it before applying anything.
type SearchExtensionsError struct {
	// Role is the role migrate connects as.
	Role string
	// Missing are the extensions the database doesn't have.
	Missing []string
	// Elsewhere are the extensions it has in another schema.
	Elsewhere []MisplacedExtension
	// Err is why creating the missing ones failed, such as PostgreSQL's
	// "permission denied to create extension".
	Err error
}

// Commands returns the SQL that fixes it, for a database superuser to run.
func (e *SearchExtensionsError) Commands() string {
	var cmds []string
	for _, m := range e.Elsewhere {
		cmds = append(cmds, "ALTER EXTENSION "+m.Name+" SET SCHEMA public;")
	}
	if len(e.Missing) > 0 {
		cmds = append(cmds, CreateSearchExtensionsSQL)
	}
	return strings.Join(cmds, " ")
}

func (e *SearchExtensionsError) Error() string {
	var b strings.Builder
	if len(e.Missing) > 0 {
		fmt.Fprintf(&b, "The database needs the pg_trgm and unaccent extensions, and %s may not create them.\n", e.Role)
	}
	for _, m := range e.Elsewhere {
		fmt.Fprintf(&b, "The database has the %s extension in schema %q, and Lookout needs it in schema public.\n", m.Name, m.Schema)
	}
	b.WriteString("Run this once, as a database superuser, then run migrate again:\n\n")
	fmt.Fprintf(&b, "  %s\n\n", e.Commands())
	b.WriteString("With Docker Compose:\n")
	fmt.Fprintf(&b, "  docker compose exec -T postgres psql -U lookout -d lookout -c '%s'\n\n", e.Commands())
	if len(e.Missing) > 0 {
		b.WriteString(`On a managed PostgreSQL, allow both extensions first. See docs/self-hosting/upgrading.md, "Upgrading to the search extensions".`)
		fmt.Fprintf(&b, "\n\nMissing: %s. PostgreSQL said: %v", strings.Join(e.Missing, ", "), e.Err)
	} else {
		b.WriteString(`See docs/self-hosting/upgrading.md, "Upgrading to the search extensions".`)
	}
	return b.String()
}

func (e *SearchExtensionsError) Unwrap() error { return e.Err }

// checkSearchExtensions returns a SearchExtensionsError if the database has
// one of SearchExtensions in a schema other than public, where migration
// 00069 uses them, or lacks one and the role pool connects as can't create
// it. It changes nothing: it tries to create the missing ones in a
// transaction that it always rolls back, so that migration 00069 creates
// them when it can, as a superuser running migrate could, and migrate stops,
// with the command to run, before applying anything when it can't. Without
// it, the migrations before 00069 would be applied, and 00069 would fail with
// PostgreSQL's bare "permission denied", or "function public.unaccent does
// not exist".
func checkSearchExtensions(ctx context.Context, pool *pgxpool.Pool) error {
	var role string
	var missing, elsewhere, schemas []string
	err := pool.QueryRow(ctx, `
		SELECT current_user,
		       coalesce(array_agg(wanted.name ORDER BY ord) FILTER (WHERE e.oid IS NULL), '{}'),
		       coalesce(array_agg(wanted.name ORDER BY ord) FILTER (WHERE e.extnamespace <> 'public'::regnamespace), '{}'),
		       coalesce(array_agg(e.extnamespace::regnamespace::text ORDER BY ord) FILTER (WHERE e.extnamespace <> 'public'::regnamespace), '{}')
		FROM unnest($1::text[]) WITH ORDINALITY AS wanted(name, ord)
		LEFT JOIN pg_extension e ON e.extname = wanted.name`, SearchExtensions).Scan(&role, &missing, &elsewhere, &schemas)
	if err != nil {
		return fmt.Errorf("check for the search extensions %s: %w", strings.Join(SearchExtensions, " and "), err)
	}
	if len(missing) == 0 && len(elsewhere) == 0 {
		return nil
	}
	ext := &SearchExtensionsError{Role: role, Missing: missing}
	for i, name := range elsewhere {
		ext.Elsewhere = append(ext.Elsewhere, MisplacedExtension{Name: name, Schema: schemas[i]})
	}
	if len(ext.Elsewhere) > 0 {
		// Moving one is the superuser's; the missing ones are named too.
		if len(missing) > 0 {
			ext.Err = errors.New("not tried, as another needs moving first")
		}
		return ext
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("check whether %s may create the search extensions: %w", role, err)
	}
	// Always rolled back: this only asks whether it could.
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	for _, name := range missing {
		if _, err := tx.Exec(ctx, "CREATE EXTENSION IF NOT EXISTS "+pgx.Identifier{name}.Sanitize()+" SCHEMA public"); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			ext.Err = err
			return ext
		}
	}
	return nil
}
