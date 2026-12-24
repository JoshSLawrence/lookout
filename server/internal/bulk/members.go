package bulk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Members, in bulk (bulk-actions.md slice 8): team_members.remove, from a
// Team's Members tab; members.remove, from the Organization's Members; and
// invitations.revoke and invitations.resend, from its Invitations. Each
// selects from its list, by IDs or by the list's own search, which package
// tenancy turns into the list's own query, and each row is the single
// action's own code, as the person, now.

// searchQuery is the selection's search of a list of people or of
// Invitations, if it has one.
func (sel Selection) searchQuery() *SearchQuery {
	if sel.Members != nil {
		return sel.Members
	}
	return sel.Invitations
}

// validateMembers checks a selection for an action on members or
// Invitations: IDs, or its own list's search, and for a Team's members, the
// Team.
func (sel Selection) validateMembers(action Action) error {
	given := 0
	for _, g := range []bool{len(sel.IDs) > 0, sel.Query != nil, sel.Requests != nil, sel.Teams != nil, sel.Bindings != nil, sel.Members != nil, sel.Invitations != nil} {
		if g {
			given++
		}
	}
	invitations := action == RevokeInvitations || action == ResendInvitations
	query := "memberQuery"
	if invitations {
		query = "invitationQuery"
	}
	switch {
	case sel.Query != nil || sel.Requests != nil || sel.Teams != nil || sel.Bindings != nil:
		return fmt.Errorf("%w: %s selects by ids or %s, not another list's query", ErrInvalidSelection, action, query)
	case invitations && sel.Members != nil, !invitations && sel.Invitations != nil:
		return fmt.Errorf("%w: %s selects by ids or %s", ErrInvalidSelection, action, query)
	case given != 1:
		return fmt.Errorf("%w: give either ids, with at least one, or %s", ErrInvalidSelection, query)
	case len(sel.IDs) > 0 && len(sel.Except) > 0:
		return fmt.Errorf("%w: except goes with a query, not ids", ErrInvalidSelection)
	case len(sel.IDs) > MaxIDs || len(sel.Except) > MaxIDs:
		return fmt.Errorf("%w: at most %d IDs", ErrInvalidSelection, MaxIDs)
	case action == RemoveTeamMembers && sel.Team == nil:
		return fmt.Errorf("%w: %s needs teamId, the Team whose members it removes", ErrInvalidSelection, action)
	case action != RemoveTeamMembers && sel.Team != nil:
		return fmt.Errorf("%w: only team_members.remove takes teamId", ErrInvalidSelection)
	}
	return nil
}

// teamMemberItems stores a team_members.remove's rows: every member of the
// Team the selection holds (%s, tenancy.TeamMembersMatchingSQL), in the
// list's order, each checked from the database as one Remove by the person
// would check it, with the reasons of §6.3:
//
//   - it's the person themself, who leaves from the Team's page (self);
//   - they're neither a Team owner of the Team nor an Organization admin
//     (forbidden);
//   - it's the Team's only Team owner, which one Remove asks a replacement
//     for, and a bulk one doesn't (last_team_owner).
//
// Each row is checked on its own, as one Remove would be now: two Team
// owners who are each other's only other Team owner both wait, and the
// second is skipped as it runs, as each row is checked again then, under the
// Organization's lock, for the same reasons in the same words.
const teamMemberItems = `INSERT INTO bulk_action_items (bulk_action_id, position, object_id, name, state, reason, message)
SELECT @bulk_action_id, c.position, c.id, c.display_name,
    CASE WHEN c.skip IS NULL THEN 'waiting' ELSE 'skipped' END,
    c.skip,
    @skips::jsonb ->> c.skip
FROM (
    SELECT m.position, m.id, m.display_name,
        CASE
            WHEN m.id = @account_id::uuid THEN 'self'
            WHEN NOT @can_manage::boolean THEN 'forbidden'
            WHEN m.role = 'owner' AND NOT EXISTS (
                SELECT 1 FROM team_members o
                WHERE o.team_id = @team_id::uuid AND o.role = 'owner' AND o.account_id <> m.id
            ) THEN 'last_team_owner'
        END AS skip
    FROM (%s) m
) c`

// memberItems stores a members.remove's rows: every member of the
// Organization the selection holds (%s, tenancy.MembersMatchingSQL), in the
// directory's order, each checked from the database as one Remove by the
// person would check it: it's the person themself (self), or the only Team
// owner of a Team, which one Remove asks a replacement for and a bulk one
// doesn't (last_team_owner, naming the Teams as ListAccountTeams orders
// them). Only Organization admins see the directory, so who may remove is
// settled before this; the Organization's last Organization admin is the
// person, who's skipped. Each row is checked on its own, and again as it
// runs, as for a Team's.
const memberItems = `INSERT INTO bulk_action_items (bulk_action_id, position, object_id, name, state, reason, message)
SELECT @bulk_action_id, c.position, c.id, c.display_name,
    CASE WHEN c.skip IS NULL THEN 'waiting' ELSE 'skipped' END,
    c.skip,
    CASE c.skip WHEN 'last_team_owner' THEN format(@only_owner::text, c.only_of) ELSE @skips::jsonb ->> c.skip END
FROM (
    SELECT m.position, m.id, m.display_name, o.only_of,
        CASE
            WHEN m.id = @account_id::uuid THEN 'self'
            WHEN o.only_of IS NOT NULL THEN 'last_team_owner'
        END AS skip
    FROM (%s) m
    CROSS JOIN LATERAL (
        SELECT CASE cardinality(n.names)
            WHEN 0 THEN NULL
            WHEN 1 THEN n.names[1]
            ELSE array_to_string(n.names[1:cardinality(n.names) - 1], ', ') || ' and ' || n.names[cardinality(n.names)]
        END AS only_of
        FROM (
            SELECT coalesce(array_agg(t.name ORDER BY lower(t.name), t.id), '{}') AS names
            FROM team_members tm
            JOIN teams t ON t.id = tm.team_id
            WHERE tm.account_id = m.id AND tm.organization_id = @org_id::uuid AND tm.role = 'owner'
              AND NOT EXISTS (
                  SELECT 1 FROM team_members x
                  WHERE x.team_id = tm.team_id AND x.role = 'owner' AND x.account_id <> m.id
              )
        ) n
    ) o
) c`

// invitationItems stores an invitations.revoke's or an
// invitations.resend's rows: every Invitation the selection holds (%s,
// tenancy.InvitationsMatchingSQL), newest first, each checked as one
// Revoke or Resend would check it: one accepted, declined or revoked
// already is skipped (answered), saying which. One whose 14 days are up is
// pending still, and is revoked or resent, as one would be.
const invitationItems = `INSERT INTO bulk_action_items (bulk_action_id, position, object_id, name, state, reason, message)
SELECT @bulk_action_id, m.position, m.id, m.email,
    CASE WHEN m.status = 'pending' THEN 'waiting' ELSE 'skipped' END,
    CASE WHEN m.status <> 'pending' THEN 'answered' END,
    CASE WHEN m.status <> 'pending' THEN format(@answered::text, m.status) END
FROM (%s) m`

// What a row of an action on members or Invitations says when it's
// skipped, as it's prepared or as it runs: the same words.
const (
	teamSelf            = "That's you. Leave from the Team's page."
	orgSelf             = "That's you. To leave the Organization, remove yourself from your own row."
	teamRemoveForbidden = "Only the %s Team's Team owners and Organization admins can remove its members."
	teamLastOwner       = "The %s Team's last Team owner. Remove them on their own, from their row, to choose who takes over."
	onlyOwnerOf         = "The only Team owner of %s. Choose who takes over on their page first."
	notOnTeam           = "No longer on the %s Team."
	notInOrganization   = "No longer a member of the Organization."
	lastAdmin           = "The Organization's last Organization admin."
	answeredAlready     = "Already %s."
)

// memberSkips are what a row of action says when it's skipped, by reason,
// for the Team named team, if it's of one: but for a members.remove's
// last_team_owner (onlyOwnerOf) and an Invitation's answered
// (answeredAlready), which name the Teams or how it was answered.
func memberSkips(action Action, team string) map[string]string {
	switch action {
	case RemoveTeamMembers:
		return map[string]string{
			"self":            teamSelf,
			"forbidden":       fmt.Sprintf(teamRemoveForbidden, team),
			"last_team_owner": fmt.Sprintf(teamLastOwner, team),
			"not_member":      fmt.Sprintf(notOnTeam, team),
		}
	case RemoveMembers:
		return map[string]string{"self": orgSelf, "not_member": notInOrganization, "last_admin": lastAdmin}
	}
	return map[string]string{}
}

// insertMemberItems stores the rows of bulk action id, of members or
// Invitations, as Prepare says, in one statement, and returns how many. A
// team_members.remove is for its Team from now on: its team_id and
// team_name.
func insertMemberItems(ctx context.Context, tx pgx.Tx, q *dbq.Queries, id uuid.UUID, action Action, m tenancy.Membership,
	sel Selection,
) (int64, error) {
	ms := tenancy.MemberSelection{IDs: sel.IDs, Except: sel.Except}
	if sq := sel.searchQuery(); sq != nil {
		ms.Query = new("")
		if sq.Q != nil {
			ms.Query = sq.Q
		}
	}
	own := map[string]any{"bulk_action_id": id, "account_id": m.AccountID}
	var matching, items string
	var args pgx.NamedArgs
	team := ""
	switch action {
	case RemoveTeamMembers:
		selected, err := tenancy.TeamMembersMatchingSQL(ctx, q, m, *sel.Team, ms)
		if err != nil {
			return 0, err
		}
		matching, args, items, team = selected.SQL, selected.Args, teamMemberItems, selected.TeamName
		own["team_id"], own["can_manage"] = *sel.Team, selected.CanManage
		if err := q.SetBulkActionTeam(ctx, dbq.SetBulkActionTeamParams{ID: id, TeamID: sel.Team, TeamName: &team}); err != nil {
			return 0, fmt.Errorf("record the Team: %w", err)
		}
	case RemoveMembers:
		var err error
		if matching, args, err = tenancy.MembersMatchingSQL(m, ms); err != nil {
			return 0, err
		}
		items = memberItems
		own["org_id"], own["only_owner"] = m.OrgID, onlyOwnerOf
	default:
		var err error
		if matching, args, err = tenancy.InvitationsMatchingSQL(m, ms); err != nil {
			return 0, err
		}
		items = invitationItems
		own["answered"] = answeredAlready
		delete(own, "account_id")
	}
	if items != invitationItems {
		skips, err := json.Marshal(memberSkips(action, team))
		if err != nil {
			return 0, fmt.Errorf("prepare the rows: %w", err)
		}
		own["skips"] = string(skips)
	}
	args = maps.Clone(args)
	for k, v := range own {
		if _, clash := args[k]; clash {
			return 0, fmt.Errorf("prepare the rows: the list's query already has an argument %q", k)
		}
		args[k] = v
	}
	tag, err := tx.Exec(ctx, fmt.Sprintf(items, matching), args)
	if err != nil {
		return 0, fmt.Errorf("prepare the rows: %w", err)
	}
	return tag.RowsAffected(), nil
}

// memberDone is what a row of an action on members or Invitations says once
// it's done, for the Team named team, if it's of one.
func memberDone(action Action, team string) string {
	switch action {
	case RemoveTeamMembers:
		return fmt.Sprintf("Removed from the %s Team.", team)
	case RemoveMembers:
		return "Removed from the Organization."
	case RevokeInvitations:
		return "Revoked."
	}
	return "Resent."
}

// members removes one member from a Team or the Organization, or revokes or
// resends one Invitation, as the person, now, through the single action's
// own code (tenancy.Service.RemoveTeamMemberForBulk, RemoveMemberForBulk,
// RevokeInvitationForBulk, ResendInvitationForBulk): a row is done only if
// one action by them would be, at that moment. It acts only while its bulk
// action runs, checked under the bulk action's lock, and records on its row
// that it acted, in the action's transaction: so a row taken again, after a
// crash, knows, and a Stop that came first leaves it not started. A row it
// can't act on for one of §6.3's reasons is skipped, in the words it was
// prepared with; one the person may no longer act on at all, as they're no
// longer an Organization admin or the Team's Team owner, or the Team is
// gone, fails, with why. A Resend's email is sent as its row commits, as
// one Resend's is: it isn't held, as an Invitation never merges.
func (r *Runner) members(ctx context.Context, log *slog.Logger, action dbq.GetBulkActionToRunRow, it row) outcome {
	a := Action(action.Action)
	team := ""
	if action.TeamName != nil {
		team = *action.TeamName
	}
	done := outcome{state: StateDone, message: memberDone(a, team)}
	if it.AskedAt != nil {
		// It acted in a take whose outcome wasn't recorded, as when its job
		// died.
		return done
	}
	if cur, err := r.q.GetBulkActionToRun(ctx, action.ID); err == nil && Status(cur.Status) != StatusRunning {
		return notStarted
	}
	teamDeleted := outcome{state: StateFailed, message: fmt.Sprintf("The %s Team was deleted, so Lookout left it.", team)}
	if a == RemoveTeamMembers && action.TeamID == nil {
		return teamDeleted
	}
	if r.teams == nil {
		return r.unexpected(ctx, log, it, errors.New("the worker was started without Teams (worker.WithClaims), so it can't remove members or change Invitations"))
	}
	m, failed := r.member(ctx, log, action, it)
	if failed != nil {
		return *failed
	}
	if r.BeforeAct != nil {
		ctx = tenancy.WithBeforeBulkAct(ctx, func() { r.BeforeAct(int(it.Position)) })
	}
	var err error
	switch a {
	case RemoveTeamMembers:
		err = r.teams.RemoveTeamMemberForBulk(ctx, m, *action.TeamID, it.ObjectID, action.ID)
	case RemoveMembers:
		err = r.teams.RemoveMemberForBulk(ctx, m, it.ObjectID, action.ID)
	case RevokeInvitations:
		err = r.teams.RevokeInvitationForBulk(ctx, m, it.ObjectID, action.ID)
	default:
		err = r.teams.ResendInvitationForBulk(ctx, m, it.ObjectID, action.ID)
	}
	skips := memberSkips(a, team)
	skipped := func(reason string) outcome {
		return outcome{state: StateSkipped, reason: reason, message: skips[reason]}
	}
	noLongerAdmin := outcome{state: StateFailed, message: "The person who started this bulk action is no longer an Organization admin, so Lookout left it."}
	answered, needOwner := (*tenancy.InvitationAnsweredError)(nil), (*tenancy.TeamsNeedOwnerError)(nil)
	switch {
	case err == nil:
		return done
	case errors.Is(err, tenancy.ErrBulkActionStopped):
		return notStarted
	case errors.Is(err, tenancy.ErrBulkSelf):
		return skipped("self")
	case errors.As(err, &needOwner):
		return outcome{state: StateSkipped, reason: "last_team_owner", message: fmt.Sprintf(onlyOwnerOf, tenancy.JoinAnd(needOwner.Teams))}
	case errors.Is(err, tenancy.ErrLastTeamOwner):
		return skipped("last_team_owner")
	case errors.Is(err, tenancy.ErrLastAdmin):
		return skipped("last_admin")
	case errors.As(err, &answered):
		return outcome{state: StateSkipped, reason: "answered", message: fmt.Sprintf(answeredAlready, answered.Status)}
	case errors.Is(err, tenancy.ErrTeamNotFound):
		return teamDeleted
	case a == RemoveTeamMembers && errors.Is(err, tenancy.ErrForbidden):
		return outcome{state: StateFailed, message: fmt.Sprintf(
			"The person who started this bulk action is no longer a Team owner of the %s Team or an Organization admin, so Lookout left it.", team)}
	case errors.Is(err, tenancy.ErrForbidden):
		return noLongerAdmin
	case (a == RemoveTeamMembers || a == RemoveMembers) && errors.Is(err, tenancy.ErrNotFound):
		return skipped("not_member")
	case errors.Is(err, tenancy.ErrNotFound):
		return outcome{state: StateFailed, message: "Lookout no longer has this Invitation, so it left it."}
	}
	return r.unexpected(ctx, log, it, err)
}
