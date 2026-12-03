package bulk

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// cleanUpExpiredItems stores a Clean up expired's rows: every app
// registration the selection holds (%s, entra.MatchingSQL), in the list's
// order, each checked as the person from the database, in this order, as
// §6.3 has the reasons:
//
//   - deleted in Entra, or a connection's, which Lookout never cleans up;
//   - with no Expired client secret it may delete: unmanaged, not
//     superseded, orphaned or an unresolved attempt's, expired at least
//     bindings.ExpiredCleanupMargin ago, as ListExpiredCleanupCandidates and
//     skipOf have it; or with only exempt ones;
//   - no Team claims it (D18);
//   - the person isn't a Team owner of the Team that does, nor an
//     Organization admin;
//   - its Entra tenant's write mode doesn't let Lookout delete client
//     secrets in it, as bindings.Rotatable says.
//
// A row that passes waits, with key_ids the client secrets it counted,
// which the person confirms, and writes how many, one write to Entra each.
// The job asks for those only, and checks all of it again, as the person,
// as it does each row.
const cleanUpExpiredItems = `INSERT INTO bulk_action_items (bulk_action_id, position, object_id, name, entra_tenant_id, state, reason, message, writes, key_ids)
SELECT @bulk_action_id, row_number() OVER (ORDER BY c.position)::integer, c.id, c.display_name, c.entra_tenant_id,
    CASE WHEN c.reason IS NULL THEN 'waiting' ELSE 'skipped' END,
    c.reason,
    CASE c.reason
        WHEN 'deleted_in_entra' THEN 'Deleted in Entra.'
        WHEN 'connection_app_registration' THEN 'A connection''s app registration: Lookout cleans up its client secrets itself.'
        WHEN 'nothing_expired' THEN 'No expired client secrets.'
        WHEN 'exempt' THEN CASE WHEN c.exempt = 1 THEN 'Its expired client secret is exempt.'
            ELSE format('Its %%s expired client secrets are exempt.', c.exempt) END
        WHEN 'not_claimed' THEN 'Not claimed by a Team. Claim it first.'
        WHEN 'forbidden' THEN format('Claimed by %%s. Only its Team owners and Organization admins can clean it up.', c.team_name)
        WHEN 'no_write_access' THEN CASE c.write_mode
            WHEN 'read_only' THEN format('Lookout can only read %%s (Read-only).', c.tenant_name)
            WHEN 'insufficient' THEN format('Lookout can''t write to %%s: its Entra connection lacks the Microsoft Graph permissions it needs.', c.tenant_name)
            ELSE format('Lookout hasn''t detected the write mode of %%s yet. Ask an Organization admin to test its Entra connection.', c.tenant_name)
            END
        WHEN 'not_owner' THEN 'Lookout isn''t one of its Entra owners (Owned-only).'
    END,
    CASE WHEN c.reason IS NULL THEN c.expired ELSE 0 END,
    CASE WHEN c.reason IS NULL THEN c.keys ELSE '{}' END
FROM (
    SELECT m.position, m.id, m.display_name, m.entra_tenant_id, m.team_name, t.display_name AS tenant_name, t.write_mode,
        x.expired, x.exempt, x.keys,
        CASE
            WHEN m.deleted_in_entra_at IS NOT NULL THEN 'deleted_in_entra'
            WHEN m.is_entra_connection OR m.is_mail_connection OR m.is_key_vault_connection THEN 'connection_app_registration'
            WHEN x.expired = 0 AND x.exempt = 0 THEN 'nothing_expired'
            WHEN x.expired = 0 THEN 'exempt'
            WHEN m.team_id IS NULL THEN 'not_claimed'
            WHEN NOT @is_admin::boolean AND NOT EXISTS (
                SELECT 1 FROM team_members tm
                WHERE tm.team_id = m.team_id AND tm.account_id = @account_id::uuid AND tm.role = 'owner'
            ) THEN 'forbidden'
            WHEN t.write_mode IS DISTINCT FROM 'tenant_wide' AND t.write_mode IS DISTINCT FROM 'owned_only' THEN 'no_write_access'
            WHEN t.write_mode = 'owned_only' AND NOT m.lookout_is_owner THEN 'not_owner'
        END AS reason
    FROM (%s) m
    JOIN entra_tenants t ON t.tenant_id = m.entra_tenant_id
    CROSS JOIN LATERAL (
        SELECT count(*) FILTER (WHERE NOT e.exempt)::integer AS expired, count(*) FILTER (WHERE e.exempt)::integer AS exempt,
            coalesce(array_agg(e.key_id ORDER BY e.end_at, e.key_id) FILTER (WHERE NOT e.exempt), '{}')::uuid[] AS keys
        FROM (
            SELECT s.key_id, s.end_at, EXISTS (
                SELECT 1 FROM exemptions z
                WHERE z.app_registration_id = s.app_registration_id AND (z.key_id = s.key_id OR z.key_id IS NULL)
            ) AS exempt
            FROM client_secrets s
            WHERE s.app_registration_id = m.id AND s.end_at <= @expired_before::timestamptz AND NOT s.superseded
              AND NOT EXISTS (SELECT 1 FROM binding_client_secrets b WHERE b.app_registration_id = s.app_registration_id AND b.key_id = s.key_id)
              AND NOT EXISTS (SELECT 1 FROM rotation_pending_client_secrets p WHERE p.app_registration_id = s.app_registration_id AND p.key_id = s.key_id)
              AND NOT EXISTS (SELECT 1 FROM orphaned_client_secrets o WHERE o.app_registration_id = s.app_registration_id AND o.key_id = s.key_id)
              AND NOT EXISTS (
                  SELECT 1 FROM client_secret_attempts u
                  WHERE u.app_registration_id = s.app_registration_id AND u.resolved_at IS NULL
                    AND s.display_name IS NOT NULL AND u.display_name = s.display_name
              )
        ) e
    ) x
    WHERE NOT (m.id = ANY (@except_ids::uuid[]))
) c`

// claimItems stores a Claim's rows: every app registration the selection
// holds (%s, entra.MatchingSQL), in the list's order, each checked as the
// person from the database, as package claims' Claim checks it and in its
// order, with the reasons of §6.3:
//
//   - a connection's, which no Team claims;
//   - a Team claims it already;
//   - deleted in Entra;
//   - for a Team owner who isn't an Organization admin, its Entra tenant's
//     mirrored owners aren't fresh (entra.MirroredOwnersFresh: the last sync
//     failed, or none read its owners since owners_fresh_since), or the
//     person's home Entra identity isn't among them (ADR-0004's amendment).
//
// Which Team it claims for is chosen as it starts, and checked then and as
// each row is claimed. It writes nothing to Entra, so its rows write 0. The
// job checks all of it again, as the person, as it claims each row, and
// says the same words when a row is skipped then (claimSkips, claimedBy).
const claimItems = `INSERT INTO bulk_action_items (bulk_action_id, position, object_id, name, entra_tenant_id, state, reason, message)
SELECT @bulk_action_id, row_number() OVER (ORDER BY c.position)::integer, c.id, c.display_name, c.entra_tenant_id,
    CASE WHEN c.reason IS NULL THEN 'waiting' ELSE 'skipped' END,
    c.reason,
    CASE c.reason
        WHEN 'already_claimed' THEN format(@claimed_by::text, c.team_name)
        ELSE @skips::jsonb ->> c.reason
    END
FROM (
    SELECT m.position, m.id, m.display_name, m.entra_tenant_id, m.team_name,
        CASE
            WHEN m.is_entra_connection OR m.is_mail_connection OR m.is_key_vault_connection THEN 'connection_app_registration'
            WHEN m.team_id IS NOT NULL THEN 'already_claimed'
            WHEN m.deleted_in_entra_at IS NOT NULL THEN 'deleted_in_entra'
            WHEN @is_admin::boolean THEN NULL
            WHEN t.last_sync_error IS NOT NULL OR t.owners_refreshed_at IS NULL
                OR t.owners_refreshed_at < @owners_fresh_since::timestamptz THEN 'owners_out_of_date'
            WHEN NOT coalesce(me.entra_tenant_id = m.entra_tenant_id AND me.entra_object_id = ANY (m.owner_object_ids), false)
                THEN 'not_entra_owner'
        END AS reason
    FROM (%s) m
    JOIN entra_tenants t ON t.tenant_id = m.entra_tenant_id
    LEFT JOIN accounts me ON me.id = @account_id::uuid
    WHERE NOT (m.id = ANY (@except_ids::uuid[]))
) c`

// requestItems stores a Request's rows: every app registration the
// selection holds (%s, entra.MatchingSQL), in the list's order, each checked
// from the database as package claims' Request checks it, and in its order:
//
//   - a connection's, which no Team claims or requests;
//   - a Team claims it already;
//   - deleted in Entra.
//
// The Team and its justification are given as it starts, and checked then
// and as each row is requested, when a row the Team already has a pending
// claim request for is skipped (request_pending, requestPending). Whether
// the person may request for the Team is the Team's to say, so nothing
// here depends on who they are. It writes nothing to Entra, so its rows
// write 0. A row skipped as it's requested says the same words
// (claimSkips, claimedBy).
const requestItems = `INSERT INTO bulk_action_items (bulk_action_id, position, object_id, name, entra_tenant_id, state, reason, message)
SELECT @bulk_action_id, row_number() OVER (ORDER BY c.position)::integer, c.id, c.display_name, c.entra_tenant_id,
    CASE WHEN c.reason IS NULL THEN 'waiting' ELSE 'skipped' END,
    c.reason,
    CASE c.reason
        WHEN 'already_claimed' THEN format(@claimed_by::text, c.team_name)
        ELSE @skips::jsonb ->> c.reason
    END
FROM (
    SELECT m.position, m.id, m.display_name, m.entra_tenant_id, m.team_name,
        CASE
            WHEN m.is_entra_connection OR m.is_mail_connection OR m.is_key_vault_connection THEN 'connection_app_registration'
            WHEN m.team_id IS NOT NULL THEN 'already_claimed'
            WHEN m.deleted_in_entra_at IS NOT NULL THEN 'deleted_in_entra'
        END AS reason
    FROM (%s) m
    WHERE NOT (m.id = ANY (@except_ids::uuid[]))
) c`

// itemsSQL is what stores action's rows.
var itemsSQL = map[Action]string{CleanUpExpired: cleanUpExpiredItems, Claim: claimItems, Request: requestItems}

// insertItems stores the rows of bulk action id, as Prepare says, in one
// statement, and returns how many.
func insertItems(ctx context.Context, tx pgx.Tx, id uuid.UUID, action Action, m tenancy.Membership, sel Selection, now, expiredBefore time.Time) (int64, error) {
	f, sort, desc := entra.Filter{AppRegistrationIDs: sel.IDs}, entra.SortName, false
	if sel.Query != nil {
		f, sort, desc = sel.Query.Filter, sel.Query.Sort, sel.Query.Descending
	}
	matching, args, err := entra.MatchingSQL(m.OrgID, f, sort, desc, now)
	if err != nil {
		return 0, err
	}
	args = maps.Clone(args)
	except := sel.Except
	if except == nil {
		except = []uuid.UUID{}
	}
	own := map[string]any{"bulk_action_id": id, "except_ids": except}
	switch action {
	case CleanUpExpired:
		own["expired_before"] = expiredBefore
		own["is_admin"], own["account_id"] = m.IsAdmin(), m.AccountID
	case Claim, Request:
		if action == Claim {
			own["owners_fresh_since"] = now.Add(-entra.MirroredOwnersMaxAge)
			own["is_admin"], own["account_id"] = m.IsAdmin(), m.AccountID
		}
		skips, err := json.Marshal(claimSkips)
		if err != nil {
			return 0, fmt.Errorf("prepare the rows: %w", err)
		}
		own["skips"], own["claimed_by"] = string(skips), claimedBy
	}
	for k, v := range own {
		if _, clash := args[k]; clash {
			return 0, fmt.Errorf("prepare the rows: the list's query already has an argument %q", k)
		}
		args[k] = v
	}
	tag, err := tx.Exec(ctx, fmt.Sprintf(itemsSQL[action], matching), args)
	if err != nil {
		return 0, fmt.Errorf("prepare the rows: %w", err)
	}
	return tag.RowsAffected(), nil
}

// decideItems stores an Approve's, a Deny's or a Cancel's rows: every
// request the selection holds (%s, tenancy.RequestsMatchingSQL), in
// the tab's order, each checked from the database as one decision, or one
// Cancel, by the person would check it, with the reasons of §6.3:
//
//   - it isn't pending any more (not_pending), saying how and by whom it was
//     decided (tenancy.AlreadyDecided);
//   - for an Approve or a Deny: it's the person's own Membership request
//     (own_request), which someone else decides; they may not decide it
//     (not_decider): a claim request, which only Organization admins
//     decide, or a Membership request to join a Team they aren't a Team
//     owner of; or its Team is gone, or, for a Membership request, the
//     person who asked to join is (request_gone, saying which);
//   - for an Approve of a claim request, what one Approve's claim checks: a
//     connection's app registration, one a Team claims already, or one
//     deleted in Entra; and of a Membership request, the person who asked
//     is on the Team already (already_on_team);
//   - for a Cancel: someone else asked (not_requester);
//   - it's a Transfer request (transfer_request), which is accepted,
//     declined or cancelled on its own, after reading what it brings (#408,
//     the owner's decision of 2 Dec 2026: no bulk).
//
// It writes nothing to Entra, so its rows write 0. Each row is checked
// again, as the person, as it's decided, and skipped then for the same
// reasons in the same words.
const decideItems = `INSERT INTO bulk_action_items (bulk_action_id, position, object_id, object_kind, name, state, reason, message)
SELECT @bulk_action_id, row_number() OVER (ORDER BY c.position)::integer, c.id, c.kind, c.name,
    CASE WHEN c.skip IS NULL THEN 'waiting' ELSE 'skipped' END,
    c.skip,
    CASE c.skip
        WHEN 'not_pending' THEN format(@already::text, c.status, coalesce(' by ' || c.decided_by_name, ''),
            CASE WHEN c.automatic AND c.decision_reason IS NOT NULL THEN ' ' || c.decision_reason ELSE '' END)
        WHEN 'already_claimed' THEN format(@claimed_by::text, c.claimed_by)
        WHEN 'not_decider' THEN CASE c.kind WHEN 'claim' THEN @skips::jsonb ->> 'not_decider'
            ELSE format(@not_team_owner::text, c.team_name) END
        WHEN 'request_gone' THEN CASE WHEN c.team_gone THEN @team_gone::text ELSE @requester_gone::text END
        WHEN 'transfer_request' THEN CASE WHEN @approve::boolean THEN @skips::jsonb ->> 'transfer_request'
            ELSE @transfer_on_its_own::text END
        ELSE @skips::jsonb ->> c.skip
    END
FROM (
    SELECT m.position, m.id, m.kind, m.status, m.decided_by_name, m.automatic, m.reason AS decision_reason, m.team_name,
        m.team_id IS NULL AS team_gone, a.team_name AS claimed_by,
        CASE m.kind
            WHEN 'claim' THEN format(@claim_name::text, m.app_registration_name, m.team_name)
            WHEN 'transfer' THEN format(@transfer_name::text, m.app_registration_name, m.from_team_name, m.team_name)
            ELSE format(@membership_name::text, coalesce(m.requested_by_name, @former::text), m.team_name)
        END AS name,
        CASE
            WHEN m.status <> 'pending' THEN 'not_pending'
            WHEN m.kind = 'transfer' THEN 'transfer_request'
            WHEN @cancel::boolean THEN CASE WHEN NOT coalesce(m.requested_by = @account_id::uuid, false) THEN 'not_requester' END
            WHEN m.kind = 'membership' AND coalesce(m.requested_by = @account_id::uuid, false) THEN 'own_request'
            WHEN NOT (@is_admin::boolean OR (m.kind = 'membership' AND coalesce(m.team_id = ANY (@owned_teams::uuid[]), false)))
                THEN 'not_decider'
            WHEN m.team_id IS NULL OR (m.kind = 'membership' AND m.requested_by IS NULL) THEN 'request_gone'
            WHEN NOT @approve::boolean THEN NULL
            WHEN m.kind = 'claim' AND (a.is_entra_connection OR a.is_mail_connection OR a.is_key_vault_connection)
                THEN 'connection_app_registration'
            WHEN m.kind = 'claim' AND a.team_id IS NOT NULL THEN 'already_claimed'
            WHEN m.kind = 'claim' AND a.deleted_in_entra_at IS NOT NULL THEN 'deleted_in_entra'
            WHEN m.kind = 'membership' AND EXISTS (
                SELECT 1 FROM team_members tm WHERE tm.team_id = m.team_id AND tm.account_id = m.requested_by
            ) THEN 'already_on_team'
        END AS skip
    FROM (%s) m
    LEFT JOIN app_registration_view a ON m.kind = 'claim' AND a.id = m.app_registration_id AND a.organization_id = @org_id::uuid
) c`

// What a request's row says when it's skipped, as it's prepared
// (decideItems) or as it's decided: the same words, by reason, but for
// not_pending (tenancy.AlreadyDecided), already_claimed (claimedBy), a
// Membership request's not_decider (notTeamOwner), which name who or which
// Team, and request_gone, which says whether its Team or the person who
// asked to join is gone (tenancy.TeamGone, tenancy.RequesterGone).
var requestSkips = map[string]string{
	"not_requester":               "Only the person who asked can cancel it.",
	"own_request":                 "You asked to join, so one of the Team's Team owners or another Organization admin decides it.",
	"not_decider":                 "Only Organization admins can approve or deny claim requests.",
	"connection_app_registration": claimSkips["connection_app_registration"],
	"deleted_in_entra":            claimSkips["deleted_in_entra"],
	"already_on_team":             "The person who asked is on the Team already.",
	"transfer_request":            "Accept a transfer on its own, after reading what it brings.",
}

// transferOnItsOwn is what a Transfer request's row says in a bulk Deny or
// Cancel.
const transferOnItsOwn = "Decline or cancel a transfer on its own, from its row."

// notTeamOwner is what a Membership request's row says when the person may
// not decide it: a format with one %s, the Team's name.
const notTeamOwner = "Only the %s Team's Team owners and Organization admins can decide it."

// What a request's row is called: a claim request by its app registration
// and Team, a Membership request by who asked and the Team, as it was
// prepared.
const (
	claimRequestName      = "%s, for the %s Team"
	membershipRequestName = "%s, to join the %s Team"
	transferRequestName   = "%s, from the %s Team to the %s Team"
	formerMember          = "A former member"
)

// insertRequestItems stores the rows of request action id, as Prepare says,
// in one statement, and returns how many.
func insertRequestItems(ctx context.Context, tx pgx.Tx, q *dbq.Queries, id uuid.UUID, action Action,
	m tenancy.Membership, sel Selection,
) (int64, error) {
	rs := tenancy.RequestSelection{IDs: sel.IDs, Except: sel.Except}
	if sel.Requests != nil {
		rs.Filter = &sel.Requests.Filter
	}
	matching, args, err := tenancy.RequestsMatchingSQL(ctx, q, m, rs)
	if err != nil {
		return 0, err
	}
	args = maps.Clone(args)
	skips, err := json.Marshal(requestSkips)
	if err != nil {
		return 0, fmt.Errorf("prepare the rows: %w", err)
	}
	owned, err := q.ListOwnedTeamIDs(ctx, dbq.ListOwnedTeamIDsParams{OrganizationID: m.OrgID, AccountID: m.AccountID})
	if err != nil {
		return 0, fmt.Errorf("list the Teams you own: %w", err)
	}
	if owned == nil {
		owned = []uuid.UUID{}
	}
	own := map[string]any{
		"bulk_action_id": id, "org_id": m.OrgID, "account_id": m.AccountID, "is_admin": m.IsAdmin(), "owned_teams": owned,
		"approve": action == Approve, "cancel": action == Cancel,
		"skips": string(skips), "already": tenancy.AlreadyDecidedFormat, "claimed_by": claimedBy, "not_team_owner": notTeamOwner,
		"team_gone": tenancy.TeamGone, "requester_gone": tenancy.RequesterGone,
		"claim_name": claimRequestName, "membership_name": membershipRequestName, "former": formerMember,
		"transfer_name": transferRequestName, "transfer_on_its_own": transferOnItsOwn,
	}
	for k, v := range own {
		if _, clash := args[k]; clash {
			return 0, fmt.Errorf("prepare the rows: the list's query already has an argument %q", k)
		}
		args[k] = v
	}
	tag, err := tx.Exec(ctx, fmt.Sprintf(decideItems, matching), args)
	if err != nil {
		return 0, fmt.Errorf("prepare the rows: %w", err)
	}
	return tag.RowsAffected(), nil
}

// deleteTeamItems stores a Delete's rows: every Team the selection holds
// (%s, tenancy.TeamsMatchingSQL), in the Teams list's order, each checked
// from the database as one Delete Team by the person would check it: they
// must be a Team owner of it, or an Organization admin (forbidden, §6.3).
//
// A row to do keeps what deleting it takes with it, as it is now, for the
// table of what goes (§7.3): its members, its claims, the Rotation bindings
// on the app registrations it claims, which releasing them deletes, and its
// pending claim requests, Membership requests and Transfer requests, which
// are cancelled. It
// writes nothing to Entra, so its rows write 0. Each row is checked again,
// as the person, as it's deleted.
const deleteTeamItems = `INSERT INTO bulk_action_items (bulk_action_id, position, object_id, name, state, reason, message, takes)
SELECT @bulk_action_id, row_number() OVER (ORDER BY c.position)::integer, c.id, c.name,
    CASE WHEN c.reason IS NULL THEN 'waiting' ELSE 'skipped' END,
    c.reason,
    CASE c.reason WHEN 'forbidden' THEN @forbidden::text END,
    CASE WHEN c.reason IS NULL THEN jsonb_build_object(
        'members', (SELECT count(*) FROM team_members tm WHERE tm.team_id = c.id),
        'claims', (SELECT count(*) FROM claims cl WHERE cl.team_id = c.id),
        'bindings', (SELECT count(*) FROM claims cl JOIN rotation_bindings rb ON rb.app_registration_id = cl.app_registration_id
            WHERE cl.team_id = c.id),
        'requests', (SELECT count(*) FROM claim_requests r WHERE r.team_id = c.id AND r.status = 'pending')
            + (SELECT count(*) FROM membership_requests r WHERE r.team_id = c.id AND r.status = 'pending')
            + (SELECT count(*) FROM transfer_requests r WHERE (r.from_team_id = c.id OR r.to_team_id = c.id) AND r.status = 'pending')
    ) END
FROM (
    SELECT m.position, m.id, m.name,
        CASE
            WHEN NOT @is_admin::boolean AND NOT EXISTS (
                SELECT 1 FROM team_members o WHERE o.team_id = m.id AND o.account_id = @me::uuid AND o.role = 'owner'
            ) THEN 'forbidden'
        END AS reason
    FROM (%s) m
    WHERE NOT (m.id = ANY (@except_ids::uuid[]))
) c`

// What a Team's row says when it's skipped: as it's prepared, the person may
// not delete it; as it's deleted, someone else did first.
const (
	teamForbidden      = "Only its Team owners and Organization admins can delete it."
	teamAlreadyDeleted = "Already deleted."
)

// insertTeamItems stores the rows of a Delete of Teams, id, as Prepare
// says, in one statement, and returns how many.
func insertTeamItems(ctx context.Context, tx pgx.Tx, id uuid.UUID, m tenancy.Membership, sel Selection) (int64, error) {
	ts := tenancy.TeamSelection{IDs: sel.IDs}
	if sel.Teams != nil {
		ts.Filter = &sel.Teams.Filter
	}
	matching, args, err := tenancy.TeamsMatchingSQL(m, ts)
	if err != nil {
		return 0, err
	}
	args = maps.Clone(args)
	except := sel.Except
	if except == nil {
		except = []uuid.UUID{}
	}
	own := map[string]any{
		"bulk_action_id": id, "except_ids": except, "is_admin": m.IsAdmin(), "me": m.AccountID, "forbidden": teamForbidden,
	}
	for k, v := range own {
		if _, clash := args[k]; clash {
			return 0, fmt.Errorf("prepare the rows: the list's query already has an argument %q", k)
		}
		args[k] = v
	}
	tag, err := tx.Exec(ctx, fmt.Sprintf(deleteTeamItems, matching), args)
	if err != nil {
		return 0, fmt.Errorf("prepare the rows: %w", err)
	}
	return tag.RowsAffected(), nil
}
