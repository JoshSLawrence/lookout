package entra

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/search"
)

// TakeRefreshBudget is takeRefreshBudget, for tests.
func TakeRefreshBudget(ctx context.Context, q *dbq.Queries, limit RefreshLimit, subject uuid.UUID) (wait time.Duration, err error) {
	return takeRefreshBudget(ctx, q, limit, subject, time.Time{})
}

// TakeRefreshBudgetAt is takeRefreshBudget by the clock at, for tests.
func TakeRefreshBudgetAt(ctx context.Context, q *dbq.Queries, limit RefreshLimit, subject uuid.UUID, at time.Time) (wait time.Duration, err error) {
	return takeRefreshBudget(ctx, q, limit, subject, at)
}

// TakeRefreshBudgets is takeRefreshBudgets, for tests.
func TakeRefreshBudgets(ctx context.Context, q *dbq.Queries, tenantID, accountID uuid.UUID) error {
	return takeRefreshBudgets(ctx, q, tenantID, accountID)
}

// TakeRefreshBudgetsAt is takeRefreshBudgetsAt, for tests.
func TakeRefreshBudgetsAt(ctx context.Context, q *dbq.Queries, tenantID, accountID uuid.UUID, at time.Time) error {
	return takeRefreshBudgetsAt(ctx, q, tenantID, accountID, at)
}

// ListSQL returns the master list's page and count queries for o in the
// Organization, as of now, with their arguments, so tests can EXPLAIN them.
func ListSQL(orgID uuid.UUID, now time.Time, o ListOptions) (page, count string, args pgx.NamedArgs) {
	return ListSQLAfter(orgID, now, o, nil)
}

// ListAfter is where a page of a list ends, for ListSQLAfter: its last
// row's tier, sort name and ID.
type ListAfter struct {
	Tier int
	Name string
	ID   uuid.UUID
}

// ListSQLAfter is ListSQL for the page after, a list by name or best match.
func ListSQLAfter(orgID uuid.UUID, now time.Time, o ListOptions, after *ListAfter) (page, count string, args pgx.NamedArgs) {
	sort := o.Filter.resolveSort(o.Sort, o.Descending)
	q := o.Filter.build(orgID, now)
	var c *listCursor
	if after != nil {
		c = &listCursor{Sort: sort, Tier: after.Tier, Name: after.Name, ID: after.ID, Now: now}
	}
	return q.pageSQL(sort, o.Descending, c, o.Size+1), q.countSQL(), q.args
}

// CloseSQL returns the master list's close-match query for o in the
// Organization, as of now, to run in tx, whose threshold it pins, with its
// arguments, so tests can EXPLAIN it.
func CloseSQL(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, now time.Time, o ListOptions) (string, pgx.NamedArgs, error) {
	q := o.Filter.build(orgID, now)
	sql, err := q.closeSQL(ctx, tx, min(o.Size, search.CloseMatchLimit))
	return sql, q.args, err
}
