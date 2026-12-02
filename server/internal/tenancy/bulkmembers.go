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

// Members, in bulk (bulk-actions.md slice 8): removing members from a Team
// or from the Organization, and revoking and resending Invitations. Package
// bulk stores a bulk action's rows, chosen from the list as the list itself
// has them (TeamMembersMatchingSQL, MembersMatchingSQL,
// InvitationsMatchingSQL), and does each row through the single action's
// own code, as the person, now: a row is done only if one action by them
// would be, at that moment. It checks the bulk action still runs as a
// decision of slice 6 does (CheckBulkActionRunning, ErrBulkActionStopped,
// bulkrequests.go).

// ErrBulkSelf means a bulk action's row would remove the person running it.
// A bulk action never does: they leave a Team from its page, and remove
// themselves from the Organization from their own row.
var ErrBulkSelf = errors.New("a bulk action doesn't remove the person running it")

// beforeBulkActKey keys a hook in a context (WithBeforeBulkAct).
type beforeBulkActKey struct{}

// WithBeforeBulkAct returns ctx carrying fn, which a bulk action's row that
// removes a member, or revokes or resends an Invitation, calls inside its
// own transaction, before it takes the Organization's lock and checks the
// bulk action still runs. Tests stop the bulk action there: after the job's
// own look at its status, and before the check that counts. (After the
// lock, a Stop would wait for the row's transaction, as it must.)
func WithBeforeBulkAct(ctx context.Context, fn func()) context.Context {
	return context.WithValue(ctx, beforeBulkActKey{}, fn)
}

// BeforeBulkAct runs the hook WithBeforeBulkAct put in ctx, if any.
func BeforeBulkAct(ctx context.Context) {
	if fn, ok := ctx.Value(beforeBulkActKey{}).(func()); ok {
		fn()
	}
}

// InvitationAnsweredError means an Invitation was no longer pending: Status
// is how it was answered, accepted or declined, or that it was revoked. It
// is ErrInvitationAnswered.
type InvitationAnsweredError struct{ Status string }

func (e *InvitationAnsweredError) Error() string {
	return ErrInvitationAnswered.Error() + ": " + e.Status
}

// Is makes it ErrInvitationAnswered.
func (e *InvitationAnsweredError) Is(target error) bool { return target == ErrInvitationAnswered }

// RemoveTeamMemberForBulk removes someone from a Team for a bulk action's
// row (package bulk), as m, now, by the rules one Remove has, in its own
// transaction under the Organization's lock: it fails with what one fails
// with, ErrTeamNotFound, ErrForbidden, ErrNotFound for someone no longer on
// the Team, and ErrLastTeamOwner for its last Team owner, as it names no
// replacement; and with ErrBulkSelf for the person themself. In the same
// transaction, under a lock Stop waits for, it checks the bulk action still
// runs (ErrBulkActionStopped if not), and records on its row that it
// removed them. The audit entry is one Remove's, with bulkActionId.
func (s *Service) RemoveTeamMemberForBulk(ctx context.Context, m Membership, teamID, accountID, bulkActionID uuid.UUID) error {
	return s.inTxWith(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		return s.removeTeamMemberIn(ctx, tx, q, m, teamID, accountID, nil, &bulkActionID)
	})
}

// RemoveMemberForBulk removes a member from the Organization for a bulk
// action's row, as m, now, by the rules one Remove has, in its own
// transaction under the Organization's lock: it fails with what one fails
// with, ErrForbidden, ErrNotFound for someone no longer a member,
// ErrLastAdmin, and a *TeamsNeedOwnerError for the last Team owner of a
// Team, as it names no replacements; and with ErrBulkSelf for the person
// themself, and ErrBulkActionStopped, as RemoveTeamMemberForBulk has it.
// Its audit entries are one Remove's, each with bulkActionId.
func (s *Service) RemoveMemberForBulk(ctx context.Context, m Membership, accountID, bulkActionID uuid.UUID) error {
	return s.inTxWith(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		return s.removeMemberIn(ctx, tx, q, m, accountID, nil, &bulkActionID)
	})
}

// RevokeInvitationForBulk revokes an Invitation for a bulk action's row, as
// m, now, by the rules one Revoke has, failing as one does, with
// ErrForbidden, ErrNotFound and an *InvitationAnsweredError; and with
// ErrBulkActionStopped, as RemoveTeamMemberForBulk has it.
func (s *Service) RevokeInvitationForBulk(ctx context.Context, m Membership, id, bulkActionID uuid.UUID) error {
	return s.inTx(ctx, func(q *dbq.Queries) error {
		return revokeInvitationIn(ctx, q, m, id, &bulkActionID)
	})
}

// ResendInvitationForBulk resends an Invitation for a bulk action's row, as
// m, now, by the rules one Resend has, failing as RevokeInvitationForBulk
// does. Its email names m as who invited them, as one Resend's does, and is
// held until the bulk action ends, then sent on its own, as each is to its
// own address.
func (s *Service) ResendInvitationForBulk(ctx context.Context, m Membership, id, bulkActionID uuid.UUID) error {
	return s.inTxWith(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		inviter, err := displayName(ctx, q, m.AccountID)
		if err != nil {
			return err
		}
		return s.resendInvitationIn(ctx, tx, q, m, inviter, id, &bulkActionID)
	})
}

// MemberSelection is which rows of a list of people, or of Invitations, a
// bulk action is of: those ticked by hand, by ID, of the list's rows, in
// its order with no search; or, with Query set, every row the list's search
// for it matches, exactly as the list totals them, less Except.
type MemberSelection struct {
	IDs    []uuid.UUID
	Query  *string
	Except []uuid.UUID
}

// parse is the search sel's rows match, if it's by query.
func (sel MemberSelection) parse(invalid error) (search.Query, error) {
	if sel.Query == nil {
		return search.Query{}, nil
	}
	q, err := search.Parse(*sel.Query)
	if err != nil {
		return search.Query{}, fmt.Errorf("%w: %w", invalid, err)
	}
	return q, nil
}

// narrow adds to where and args what keeps sel's rows: those of its IDs, if
// it's by ID, and not those of Except, by idColumn.
func (sel MemberSelection) narrow(where []string, args pgx.NamedArgs, idColumn string) []string {
	where = where[:len(where):len(where)]
	if sel.Query == nil {
		args["selected_ids"] = sel.IDs
		where = append(where, idColumn+" = ANY (@selected_ids::uuid[])")
	}
	if len(sel.Except) > 0 {
		args["except_ids"] = sel.Except
		where = append(where, "NOT ("+idColumn+" = ANY (@except_ids::uuid[]))")
	}
	return where
}

// matchingSQL is the SQL of a list's rows sel selects: each one's place,
// position, in the list's order, from 1, and columns.
func matchingSQL(columns, from string, where []string, order string) string {
	sql := "SELECT row_number() OVER (ORDER BY " + order + ")::integer AS position, " + columns + "\n\t" + from
	if len(where) > 0 {
		sql += "\n\t  AND " + strings.Join(where, "\n\t  AND ")
	}
	return sql
}

// TeamMembersSelected is the SQL of the Team members a bulk action is of,
// with its arguments, and what the person may do to the Team.
type TeamMembersSelected struct {
	SQL  string
	Args pgx.NamedArgs
	// TeamName is the Team's name.
	TeamName string
	// CanManage is whether the person is a Team owner of it, or an
	// Organization admin: who may remove its members.
	CanManage bool
}

// TeamMembersMatchingSQL is, for m, the SQL of the members of Team teamID
// sel selects, read through q: each one's place, position, in the list's
// order, from 1, their Account's id and display_name, and their Team role,
// role; with the arguments it needs. With a Query it's the Team's own
// member list, by the code ListTeamMembers runs, so it holds exactly the
// rows the list totals; IDs are those of the Team's members, in the list's
// order. Only the Team's own members and Organization admins see it, as for
// the list: anyone else gets ErrTeamMemberRequired, and a Team that isn't
// the Organization's ErrTeamNotFound.
func TeamMembersMatchingSQL(ctx context.Context, q *dbq.Queries, m Membership, teamID uuid.UUID, sel MemberSelection) (TeamMembersSelected, error) {
	team, err := q.GetTeam(ctx, dbq.GetTeamParams{OrganizationID: m.OrgID, AccountID: m.AccountID, TeamID: teamID})
	if errors.Is(err, pgx.ErrNoRows) {
		return TeamMembersSelected{}, ErrTeamNotFound
	} else if err != nil {
		return TeamMembersSelected{}, fmt.Errorf("read Team: %w", err)
	}
	if team.MyRole == nil && !m.IsAdmin() {
		return TeamMembersSelected{}, ErrTeamMemberRequired
	}
	sq, err := sel.parse(ErrInvalidTeamMemberFilter)
	if err != nil {
		return TeamMembersSelected{}, err
	}
	lq := buildTeamMemberList(m.OrgID, teamID, sq)
	order := teamMemberRoleRank + ", a.search_name, a.id"
	if lq.ranked {
		order = lq.tier + ", " + order
	}
	where := sel.narrow(lq.where, lq.args, "a.id")
	return TeamMembersSelected{
		SQL:       matchingSQL("a.id, a.display_name, tm.role", teamMemberListFrom, where, order),
		Args:      lq.args,
		TeamName:  team.Name,
		CanManage: m.IsAdmin() || (team.MyRole != nil && TeamRole(*team.MyRole) == TeamRoleOwner),
	}, nil
}

// MembersMatchingSQL is, for m, the SQL of the Organization's members sel
// selects: each one's place, position, in the member directory's order,
// from 1, their Account's id and display_name, and their Organization role,
// role; with the arguments it needs. With a Query it's the directory's own
// list, by the code ListMembers runs, so it holds exactly the rows the list
// totals; IDs are those of the Organization's members, in the directory's
// order. Only Organization admins see the directory (ADR-0012): anyone else
// gets ErrForbidden.
func MembersMatchingSQL(m Membership, sel MemberSelection) (string, pgx.NamedArgs, error) {
	if !m.IsAdmin() {
		return "", nil, ErrForbidden
	}
	sq, err := sel.parse(ErrInvalidMemberFilter)
	if err != nil {
		return "", nil, err
	}
	lq := buildMemberList(m.OrgID, sq)
	order := "a.search_name, a.id"
	if lq.ranked {
		order = lq.tier + ", " + order
	}
	where := sel.narrow(lq.where, lq.args, "a.id")
	return matchingSQL("a.id, a.display_name, om.role", lq.from, where, order), lq.args, nil
}

// InvitationsMatchingSQL is, for m, the SQL of the Organization's
// Invitations sel selects: each one's place, position, in the list's order,
// from 1, and its id, email and status; with the arguments it needs. With a
// Query it's the Invitations list's own, by the code ListInvitations runs,
// so it holds exactly the rows the list totals; IDs are those of the
// Organization's Invitations, newest first. Only Organization admins see
// them: anyone else gets ErrForbidden.
func InvitationsMatchingSQL(m Membership, sel MemberSelection) (string, pgx.NamedArgs, error) {
	if !m.IsAdmin() {
		return "", nil, ErrForbidden
	}
	sq, err := sel.parse(ErrInvalidInvitationFilter)
	if err != nil {
		return "", nil, err
	}
	lq := buildInvitationList(m.OrgID, sq)
	order := "i.created_at DESC, i.id DESC"
	if lq.ranked {
		order = lq.tier + ", " + order
	}
	where := sel.narrow(lq.where, lq.args, "i.id")
	return matchingSQL("i.id, i.email, i.status", lq.from, where, order), lq.args, nil
}

// JoinAnd joins names as a sentence does: "Payments", "Payments and
// Operations", "Billing, Payments and Operations".
func JoinAnd(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}
