package db

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// SearchExtensions are the PostgreSQL extensions that Lookout's search needs
// (lists-at-scale.md §5.8), in the order they're created. Each setup's
// bootstrap creates them as the database superuser, as the owner role may
// not: compose/postgres/init-roles.sh, the Helm chart's role setup Job, and
// "Database roles" in docs/self-hosting.md.
var SearchExtensions = []string{"pg_trgm", "unaccent"}

// CreateSearchExtensionsSQL is the one command that creates them, safe to run
// twice. migrate's error and the guide give it as is.
const CreateSearchExtensionsSQL = "CREATE EXTENSION IF NOT EXISTS pg_trgm; CREATE EXTENSION IF NOT EXISTS unaccent;"

// SearchExtensionsError means the database lacks one of SearchExtensions,
// and the role migrate connects as may not create it. migrate returns it
// before applying anything.
type SearchExtensionsError struct {
	// Role is the role migrate connects as.
	Role string
	// Missing are the extensions the database doesn't have.
	Missing []string
	// Err is why creating them failed, such as PostgreSQL's "permission
	// denied to create extension".
	Err error
}

func (e *SearchExtensionsError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "The database needs the pg_trgm and unaccent extensions, and %s may not create them.\n", e.Role)
	b.WriteString("Run this once, as a database superuser, then run migrate again:\n\n")
	fmt.Fprintf(&b, "  %s\n\n", CreateSearchExtensionsSQL)
	b.WriteString("With Docker Compose:\n")
	fmt.Fprintf(&b, "  docker compose exec -T postgres psql -U lookout -d lookout -c '%s'\n\n", CreateSearchExtensionsSQL)
	b.WriteString(`On a managed PostgreSQL, allow both extensions first. See docs/self-hosting.md, "Upgrading to the search extensions".`)
	fmt.Fprintf(&b, "\n\nMissing: %s. PostgreSQL said: %v", strings.Join(e.Missing, ", "), e.Err)
	return b.String()
}

func (e *SearchExtensionsError) Unwrap() error { return e.Err }

// checkSearchExtensions returns a SearchExtensionsError if the database lacks
// one of SearchExtensions and the role pool connects as can't create it. It
// changes nothing: it tries to create the missing ones in a transaction that
// it always rolls back, so that migration 00069 creates them when it can, as
// a superuser running migrate could, and migrate stops, with the command to
// run, before applying anything when it can't. Without it, the migrations
// before 00069 would be applied, and 00069 would fail with PostgreSQL's bare
// "permission denied".
func checkSearchExtensions(ctx context.Context, pool *pgxpool.Pool) error {
	var role string
	var missing []string
	err := pool.QueryRow(ctx, `
		SELECT current_user, coalesce(array_agg(name ORDER BY ord) FILTER (WHERE e.oid IS NULL), '{}')
		FROM unnest($1::text[]) WITH ORDINALITY AS wanted(name, ord)
		LEFT JOIN pg_extension e ON e.extname = wanted.name`, SearchExtensions).Scan(&role, &missing)
	if err != nil {
		return fmt.Errorf("check for the search extensions %s: %w", strings.Join(SearchExtensions, " and "), err)
	}
	if len(missing) == 0 {
		return nil
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("check whether %s may create the search extensions: %w", role, err)
	}
	// Always rolled back: this only asks whether it could.
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	for _, name := range missing {
		if _, err := tx.Exec(ctx, "CREATE EXTENSION IF NOT EXISTS "+pgx.Identifier{name}.Sanitize()); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return &SearchExtensionsError{Role: role, Missing: missing, Err: err}
		}
	}
	return nil
}
