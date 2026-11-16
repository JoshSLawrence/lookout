package entra

import (
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ListSQL returns the master list's page and count queries for o in the
// Organization, as of now, with their arguments, so tests can EXPLAIN them.
func ListSQL(orgID uuid.UUID, now time.Time, o ListOptions) (page, count string, args pgx.NamedArgs) {
	if o.Sort == "" {
		o.Sort = SortName
	}
	q := o.Filter.build(orgID, now)
	return q.pageSQL(o.Sort, o.Descending, nil, o.Size+1), q.countSQL(), q.args
}
