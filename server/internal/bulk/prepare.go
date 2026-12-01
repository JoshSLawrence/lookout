package bulk

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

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
