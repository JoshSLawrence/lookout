package tenancy

import (
	"context"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// LockAsAdmin locks the Organization in m against membership changes, then
// checks again, inside the caller's transaction q, that the acting Account
// is still an Organization admin. It fails with ErrForbidden if it isn't,
// and ErrNotFound if the Organization is gone. Packages that let
// Organization admins change an Organization's data call it first, as this
// package does.
func LockAsAdmin(ctx context.Context, q *dbq.Queries, m Membership) error {
	return lockAsAdmin(ctx, q, m)
}

// Actor is the audit actor for a change the member makes as Organization
// admin.
func (m Membership) Actor() audit.Actor { return m.actor() }
