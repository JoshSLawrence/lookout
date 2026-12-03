package tenancy

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/cursor"
	"github.com/JoshSLawrence/lookout-v3/server/internal/search"
)

// The flow every searched, keyset-paged list here shares (lists-at-scale.md
// §4, §5): the member directory, a Team's members, Invitations, the Teams
// list and requests. Each list builds its own SQL, which its plan test
// pins; this reads a page by it.

// snapshot is the transaction a list reads in, so its total, its page and
// what's read with them agree.
var snapshot = pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}

// keysetQuery is a list's SQL, for one filter, with C its cursor. Each
// method adds its arguments to args.
type keysetQuery[C any] interface {
	// countSQL counts the rows that match.
	countSQL() string
	// pageQuery is the SQL of up to limit rows after the cursor, in order.
	pageQuery(after *C, limit int) string
	// closeQuery is the SQL of the rows nearest to q, nearest first: up to
	// search.CloseMatchLimit. It's to run in tx, whose close-match
	// threshold it pins.
	closeQuery(ctx context.Context, tx pgx.Tx, q search.Query) (string, error)
	// namedArgs are the queries' arguments.
	namedArgs() pgx.NamedArgs
}

// pageAfter checks a list filter's limit, which must be from 1 to max, and
// reads its after, a cursor valid accepts, or "" for the first page, which
// is nil. It returns errFilter, wrapped with why, for a limit out of bounds,
// and errCursor for an after that isn't such a cursor.
func pageAfter[C any](limit, max int, after string, valid func(C) bool, errFilter, errCursor error) (*C, error) {
	if limit < 1 || limit > max {
		return nil, fmt.Errorf("%w: limit must be between 1 and %d", errFilter, max)
	}
	if after == "" {
		return nil, nil
	}
	c, ok := cursor.Decode(after, valid)
	if !ok {
		return nil, errCursor
	}
	return &c, nil
}

// keysetPage is a page of a list's rows, R.
type keysetPage[R any] struct {
	Rows []R
	// Total is how many rows match, on every page. It's 0 with close
	// matches.
	Total int
	// Next is the cursor for the next page, or "" on the last one.
	Next string
	// CloseMatches is whether Rows are the rows nearest to the search, as
	// nothing matches it (§5.2): never paged.
	CloseMatches bool
}

// keysetRead is which page of a list to read: R its rows, C its cursor.
type keysetRead[R, C any] struct {
	// what names the rows, for errors: "count <what>", "list <what>".
	what  string
	q     search.Query
	after *C
	limit int
	// countOnly reads the total alone: no rows, no close matches and no
	// next page.
	countOnly bool
	// next is the cursor that ends a page at last.
	next func(last R) C
}

// readPage reads r's page by lq, in tx: up to r.limit rows after r.after,
// and the cursor of the next page if there's one; or, when nothing matches
// a search of search.CloseMatchMinLength characters or more, on the first
// page, the closest rows instead.
func readPage[R, C any](ctx context.Context, tx pgx.Tx, lq keysetQuery[C], r keysetRead[R, C]) (keysetPage[R], error) {
	var p keysetPage[R]
	if err := tx.QueryRow(ctx, lq.countSQL(), lq.namedArgs()).Scan(&p.Total); err != nil {
		return keysetPage[R]{}, fmt.Errorf("count %s: %w", r.what, err)
	}
	if r.countOnly {
		return p, nil
	}
	var sql string
	if p.Total == 0 && r.after == nil && r.q.CloseMatches() {
		p.CloseMatches = true
		var err error
		if sql, err = lq.closeQuery(ctx, tx, r.q); err != nil {
			return keysetPage[R]{}, err
		}
	} else {
		sql = lq.pageQuery(r.after, r.limit+1)
	}
	rows, err := tx.Query(ctx, sql, lq.namedArgs())
	if err != nil {
		return keysetPage[R]{}, fmt.Errorf("list %s: %w", r.what, err)
	}
	found, err := pgx.CollectRows(rows, pgx.RowToStructByName[R])
	if err != nil {
		return keysetPage[R]{}, fmt.Errorf("list %s: %w", r.what, err)
	}
	if !p.CloseMatches && len(found) > r.limit {
		found = found[:r.limit]
		p.Next = cursor.Encode(r.next(found[len(found)-1]))
	}
	p.CloseMatches = p.CloseMatches && len(found) > 0
	p.Rows = found
	return p, nil
}

// andWhere is the conditions where, each after an AND, for a query whose
// FROM ends in a WHERE of its own; "" with none.
func andWhere(where []string) string {
	if len(where) == 0 {
		return ""
	}
	return "\n\t  AND " + strings.Join(where, "\n\t  AND ")
}
