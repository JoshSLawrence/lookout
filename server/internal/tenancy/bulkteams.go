package tenancy

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// Delete Teams, in bulk (bulk-actions.md slice 7). Package bulk stores a
// bulk action's Teams, chosen from the Teams list as the list itself has
// them (TeamsMatchingSQL), and deletes each through one Delete Team's own
// code, as the person, now: a Team is deleted only if one Delete Team by
// them would delete it, at that moment.

// markBulkItemActed records, in q's transaction, that bulk action id's row
// for object has done its one thing, so a row taken again after a crash
// knows. A row acts once: one that already has is a bug.
func markBulkItemActed(ctx context.Context, q *dbq.Queries, id, object uuid.UUID) error {
	n, err := q.MarkBulkItemActed(ctx, dbq.MarkBulkItemActedParams{BulkActionID: id, ObjectID: object})
	if err != nil {
		return fmt.Errorf("record that the bulk action's row acted: %w", err)
	}
	if n != 1 {
		return errors.New("record that the bulk action's row acted: it has already")
	}
	return nil
}

// beforeBulkDeleteKey keys a hook in a context (WithBeforeBulkDelete).
type beforeBulkDeleteKey struct{}

// WithBeforeBulkDelete returns ctx carrying fn, which a bulk Delete's row
// calls inside the delete's own transaction, before it takes the
// Organization's lock and checks the bulk action still runs. Tests stop the
// bulk action there: after the job's own look at its status, and before
// the check that counts. (After the lock, a Stop would wait for the row's
// transaction, as it must.)
func WithBeforeBulkDelete(ctx context.Context, fn func()) context.Context {
	return context.WithValue(ctx, beforeBulkDeleteKey{}, fn)
}

func beforeBulkDelete(ctx context.Context) {
	if fn, ok := ctx.Value(beforeBulkDeleteKey{}).(func()); ok {
		fn()
	}
}

// DeleteTeamForBulk deletes a Team for a bulk Delete's row (package bulk),
// as m, now, through one Delete Team's own code (deleteTeamIn), which
// releases every app registration it claims, cancels its pending requests
// and ends every membership of it, but for the Team's name typed: the bulk
// action's phrase was, as it started.
//
// Everything is checked in the delete's own transaction, under the
// Organization's lock: that m is a Team owner of it or an Organization
// admin (ErrForbidden), and that it's still there (ErrTeamNotFound). Under
// that lock, before anything changes, it checks the bulk action still runs
// (ErrBulkActionStopped), as Stop waits for the lock, and records on its
// row that it deleted, in the same transaction, so a row taken again after
// a crash knows. Every audit entry the delete writes names the bulk action
// (bulkActionId). It fails as Delete Team does otherwise: a rotation in
// progress on one of its app registrations, or a cleanup of one's expired
// client secrets that a job holds, leaves the Team as it was.
func (s *Service) DeleteTeamForBulk(ctx context.Context, m Membership, teamID, bulkActionID uuid.UUID) error {
	return s.inTxWith(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		beforeBulkDelete(ctx)
		if _, err := lockAsMember(ctx, q, m); err != nil {
			return err
		}
		if err := CheckBulkActionRunning(ctx, q, bulkActionID); err != nil {
			return err
		}
		a, err := lockTeamToManage(ctx, q, m, teamID)
		if err != nil {
			return err
		}
		if err := s.deleteTeamIn(ctx, tx, q, m, a, &bulkActionID); err != nil {
			return err
		}
		return markBulkItemActed(ctx, q, bulkActionID, teamID)
	})
}
