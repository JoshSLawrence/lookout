package entra

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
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
	if o.Sort == "" {
		o.Sort = SortName
	}
	q := o.Filter.build(orgID, now)
	return q.pageSQL(o.Sort, o.Descending, nil, o.Size+1), q.countSQL(), q.args
}
