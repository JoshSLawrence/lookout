package bulk

import (
	"context"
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

// insertItems stores the rows of bulk action id, as Prepare says, in one
// statement, and returns how many.
func insertItems(ctx context.Context, tx pgx.Tx, id uuid.UUID, m tenancy.Membership, sel Selection, now, expiredBefore time.Time) (int64, error) {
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
	for k, v := range map[string]any{
		"bulk_action_id": id, "is_admin": m.IsAdmin(), "account_id": m.AccountID, "except_ids": except,
		"expired_before": expiredBefore,
	} {
		if _, clash := args[k]; clash {
			return 0, fmt.Errorf("prepare the rows: the list's query already has an argument %q", k)
		}
		args[k] = v
	}
	tag, err := tx.Exec(ctx, fmt.Sprintf(cleanUpExpiredItems, matching), args)
	if err != nil {
		return 0, fmt.Errorf("prepare the rows: %w", err)
	}
	return tag.RowsAffected(), nil
}
