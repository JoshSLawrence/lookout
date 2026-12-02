package audit

import (
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ListSQL exposes the page query for f, for the performance test's plans.
func ListSQL(orgID uuid.UUID, f Filter, before int64, limit int32) (string, pgx.NamedArgs) {
	return f.listSQL(orgID, before, limit)
}

// WithoutKeys exposes withoutKeys, which leaves out what a reader may not see.
var WithoutKeys = withoutKeys
