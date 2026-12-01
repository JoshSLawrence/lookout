package tenancy

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/search"
)

// Approve, Deny and Cancel, in bulk (bulk-actions.md slice 6). Package bulk
// stores a bulk action's requests, chosen from the Requests view as the
// list itself has them (RequestsMatchingSQL), and does each row through the
// single decision's own code, as the person, now: a row is decided only if
// one decision by them would be, at that moment.

// ErrBulkActionStopped means a bulk action's row was about to act when its
// bulk action had stopped: it did nothing.
var ErrBulkActionStopped = errors.New("the bulk action has stopped")

// beforeBulkDecideKey keys a hook in a context (WithBeforeBulkDecide).
type beforeBulkDecideKey struct{}

// WithBeforeBulkDecide returns ctx carrying fn, which a bulk action's row
// that decides or cancels a request calls inside the decision's own
// transaction, before it takes the Organization's lock and checks the bulk
// action still runs. Tests stop the bulk action there: after the job's own
// look at its status, and before the check that counts. (After the lock, a
// Stop would wait for the row's transaction, as it must.)
func WithBeforeBulkDecide(ctx context.Context, fn func()) context.Context {
	return context.WithValue(ctx, beforeBulkDecideKey{}, fn)
}

// BeforeBulkDecide runs the hook WithBeforeBulkDecide put in ctx, if any.
func BeforeBulkDecide(ctx context.Context) {
	if fn, ok := ctx.Value(beforeBulkDecideKey{}).(func()); ok {
		fn()
	}
}

// CheckBulkActionRunning fails with ErrBulkActionStopped unless bulk action
// id is running, with its row locked for share until the transaction ends,
// so a Stop waits for a row that's acting, or the row sees it stopped. The
// caller holds the Organization's lock already, as Stop takes the two in
// that order.
func CheckBulkActionRunning(ctx context.Context, q *dbq.Queries, id uuid.UUID) error {
	status, err := q.LockBulkActionStatus(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && status != "running") {
		return ErrBulkActionStopped
	} else if err != nil {
		return fmt.Errorf("read the bulk action: %w", err)
	}
	return nil
}

// MarkBulkRequestDecided records, in q's transaction, that bulk action
// id's row for request has decided or cancelled it, so a row taken again
// after a crash knows. A row decides once: one that already has is a bug.
func MarkBulkRequestDecided(ctx context.Context, q *dbq.Queries, id, request uuid.UUID) error {
	n, err := q.MarkBulkRequestDecided(ctx, dbq.MarkBulkRequestDecidedParams{BulkActionID: id, RequestID: request})
	if err != nil {
		return fmt.Errorf("record that the bulk action's row decided its request: %w", err)
	}
	if n != 1 {
		return errors.New("record that the bulk action's row decided its request: it has already")
	}
	return nil
}

// AlreadyDecidedFormat is what a request that's no longer pending says, in
// a bulk action's row, as a format of three %s, for Go's fmt and Postgres's
// format alike: its status, " by" and who decided it, if anyone did, and,
// for one Lookout decided itself, a space and why. AlreadyDecided fills it.
const AlreadyDecidedFormat = "Already %s%s.%s"

// AlreadyDecided is what a request that's no longer pending says: "Already
// approved by Sam Rivera.", or for one Lookout decided itself, "Already
// denied by Sam Rivera. The Payments Team claimed this app registration.".
func AlreadyDecided(status, by string, automatic bool, reason string) string {
	if by != "" {
		by = " by " + by
	}
	why := ""
	if automatic && reason != "" {
		why = " " + reason
	}
	return fmt.Sprintf(AlreadyDecidedFormat, status, by, why)
}

// RequestDecidedError means a request was no longer pending: Status is
// how it was decided, By who decided it, or "" if no one did or their
// Account is gone, and Reason, for one Lookout decided itself, why. It is
// the request's kind's own error: ErrMembershipRequestDecided, or package
// claims' ErrRequestDecided.
type RequestDecidedError struct {
	Status, By, Reason string
	Automatic          bool
	// Sentinel is the error it is.
	Sentinel error
}

func (e *RequestDecidedError) Error() string { return e.Sentinel.Error() }

// Is makes it its kind's sentinel.
func (e *RequestDecidedError) Is(target error) bool { return target == e.Sentinel }

// Message is what a bulk action's row says of it (AlreadyDecided).
func (e *RequestDecidedError) Message() string {
	return AlreadyDecided(e.Status, e.By, e.Automatic, e.Reason)
}

// NewRequestDecidedError is the error for a request that's no longer
// pending, as status, decided by decidedBy (nil if no one), automatically
// or not, with reason: sentinel is its kind's own error.
func NewRequestDecidedError(ctx context.Context, q *dbq.Queries, sentinel error, status string, decidedBy *uuid.UUID,
	automatic bool, reason *string,
) error {
	e := &RequestDecidedError{Status: status, Automatic: automatic, Sentinel: sentinel}
	if decidedBy != nil {
		by, err := displayName(ctx, q, *decidedBy)
		if err != nil {
			return err
		}
		e.By = by
	}
	if reason != nil {
		e.Reason = *reason
	}
	return e
}

// What a pending request that no one may decide says, in a bulk action's
// row, as it's prepared or as it's decided: its Team is gone, which a claim
// request or a Membership request may find; or, for a Membership request,
// the person who asked to join is.
const (
	TeamGone      = "Its Team is gone, so no one can decide it."
	RequesterGone = "The person who asked to join is gone, so no one can decide it."
)

// RequestGoneError means a request is pending, but no one may decide it:
// its Team is gone, or, with RequesterGone, the person who asked to join
// is. It is its kind's own error, as RequestDecidedError is.
type RequestGoneError struct {
	RequesterGone bool
	// Sentinel is the error it is.
	Sentinel error
}

func (e *RequestGoneError) Error() string { return e.Sentinel.Error() }

// Is makes it its kind's sentinel.
func (e *RequestGoneError) Is(target error) bool { return target == e.Sentinel }

// Message is what a bulk action's row says of it: TeamGone or
// RequesterGone.
func (e *RequestGoneError) Message() string {
	if e.RequesterGone {
		return RequesterGone
	}
	return TeamGone
}

// decidedMembershipRequest is the error for a Membership request that's
// no longer pending, or whose Team or requester is gone, which no one may
// decide.
func decidedMembershipRequest(ctx context.Context, q *dbq.Queries, r dbq.MembershipRequest) error {
	if r.Status == RequestPending {
		return &RequestGoneError{RequesterGone: r.TeamID != nil, Sentinel: ErrMembershipRequestDecided}
	}
	return NewRequestDecidedError(ctx, q, ErrMembershipRequestDecided, r.Status, r.DecidedBy, r.Automatic, r.Reason)
}

// DecideMembershipRequestForBulk approves (RequestApproved) or denies
// (RequestDenied) a Membership request for a bulk action's row (package
// bulk), as m, now, by the rules one decision has, in its own transaction
// under the Organization's lock: it fails with what one fails with,
// ErrMembershipRequestNotFound, ErrOwnMembershipRequest,
// ErrAlreadyTeamMember, and a *RequestDecidedError, which is
// ErrMembershipRequestDecided, for one no longer pending. In the same
// transaction, under a lock Stop waits for, it checks the bulk action still
// runs (ErrBulkActionStopped if not), and records on its row that it
// decided. reason is the bulk action's, optional, already cleaned. The
// audit entries are one decision's, with bulkActionId, and the email to the
// requester is held until the bulk action ends.
func (s *Service) DecideMembershipRequestForBulk(ctx context.Context, m Membership, id uuid.UUID, status, reason string, bulkActionID uuid.UUID) error {
	if status != RequestApproved && status != RequestDenied {
		return fmt.Errorf("decide a Membership request %q: only approved or denied", status)
	}
	return s.inTxWith(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		return s.decideMembershipRequestIn(ctx, tx, q, m, id, reason, status, &bulkActionID)
	})
}

// CancelMembershipRequestForBulk withdraws one of m's pending Membership
// requests for a bulk action's row, as one Cancel does, failing as one
// does, with ErrNotRequester, ErrMembershipRequestNotFound, and a
// *RequestDecidedError for one no longer pending; and with
// ErrBulkActionStopped, as DecideMembershipRequestForBulk has it.
func (s *Service) CancelMembershipRequestForBulk(ctx context.Context, m Membership, id, bulkActionID uuid.UUID) error {
	return s.inTxWith(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		return s.cancelMembershipRequestIn(ctx, tx, q, m, id, &bulkActionID)
	})
}

// CleanRequestReason is a decision's optional reason as it's stored,
// trimmed, or ErrInvalidRequestReason if it's too long or isn't valid
// text. "" is no reason.
func CleanRequestReason(reason string) (string, error) {
	return cleanRequestText(reason, ErrInvalidRequestReason)
}

// RequestSelection is which requests a bulk action of the Requests view is
// of: those ticked by hand, by ID, of every request the Account sees; or
// every request on Filter's tab that matches its kind, Team and search,
// exactly as ListRequests totals them, less Except.
type RequestSelection struct {
	IDs    []uuid.UUID
	Filter *RequestFilter
	Except []uuid.UUID
}

// RequestsMatchingSQL is, for m, the SQL of the requests sel selects, read
// through q, which must be the transaction that runs it, as the Teams m is
// on and owns are read there: each one's place,
// position, in the tab's order, from 1, its kind ("claim" or
// "membership"), its ID, Team, requester, status and decision, and for a
// claim request its app registration; with the arguments it needs, which
// are named so as not to clash with a caller's own but for those it
// returns. A Filter is the tab's own list, by the code ListRequests runs,
// so it holds exactly the rows the tab totals; IDs are those of the
// requests m sees, on any tab, in To decide's order.
func RequestsMatchingSQL(ctx context.Context, q *dbq.Queries, m Membership, sel RequestSelection) (string, pgx.NamedArgs, error) {
	sc, err := readRequestScope(ctx, q, m)
	if err != nil {
		return "", nil, err
	}
	var lq *requestListQuery
	switch {
	case sel.Filter != nil:
		if !sel.Filter.Tab.valid() {
			return "", nil, fmt.Errorf("%w: tab must be decide, yours, teams or decided", ErrInvalidRequestFilter)
		}
		sq, err := checkRequestFilter(*sel.Filter)
		if err != nil {
			return "", nil, err
		}
		lq = buildRequestList(sc, sel.Filter.Tab, sel.Filter.Kind, sel.Filter.TeamID, sq)
	default:
		lq = buildRequestList(sc, tabSeen, "", nil, search.Query{})
		lq.args["ids"] = sel.IDs
		for i := range lq.branches {
			lq.branches[i].where = append(lq.branches[i].where, "r.id = ANY (@ids::uuid[])")
		}
	}
	var where []string
	if lq.searched {
		where = append(where, lq.match)
	}
	if len(sel.Except) > 0 {
		lq.args["except_requests"] = sel.Except
		where = append(where, "NOT (rq.id = ANY (@except_requests::uuid[]))")
	}
	sql := "SELECT row_number() OVER (ORDER BY " + lq.order() + ")::integer AS position, " + requestListColumns + " FROM " + lq.union(lq.rowColumns)
	if len(where) > 0 {
		sql += "\n\tWHERE " + strings.Join(where, "\n\t  AND ")
	}
	return sql, lq.args, nil
}
