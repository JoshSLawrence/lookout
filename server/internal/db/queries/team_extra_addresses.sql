-- Team extra addresses (team_extra_addresses): mailboxes with no Account
-- that a Team owner or Organization admin added to a Team's email. Every
-- query takes the Organization's ID. Changes run under LockOrganization
-- (tenancy.LockTeam).

-- name: ListTeamExtraAddresses :many
-- A Team's extra addresses, for its Team owners and Organization admins:
-- each with whether it's now a Team member's email or UPN, so the member's
-- own choices apply instead, and its last delivery as an extra address of
-- this Team, the first notice included.
SELECT x.id, x.address, x.address_key, x.receives_digest, x.receives_routine, x.receives_attention, x.created_at,
    EXISTS (SELECT 1 FROM team_members m JOIN accounts a ON a.id = m.account_id
        WHERE m.team_id = x.team_id AND x.address_key IN (lower(btrim(a.email)), lower(btrim(a.upn))))::boolean AS is_team_member,
    last.status AS last_status, last.sent_at AS last_sent_at, last.updated_at AS last_updated_at
FROM team_extra_addresses x
LEFT JOIN notification_deliveries last ON last.id = (
    SELECT d.id
    FROM notification_deliveries d
    JOIN notification_events e ON e.id = d.event_id
    WHERE d.organization_id = x.organization_id AND d.recipient_key = x.address_key AND d.reason = 'team_address'
      AND (e.to_team_members_of = x.team_id OR (e.kind = 'extra_address_added' AND e.data->>'teamId' = x.team_id::text))
    ORDER BY d.created_at DESC, d.id DESC
    LIMIT 1
)
WHERE x.organization_id = @organization_id AND x.team_id = @team_id
ORDER BY x.address_key, x.id;

-- name: CountTeamExtraAddresses :one
SELECT count(*)::integer FROM team_extra_addresses
WHERE organization_id = @organization_id AND team_id = @team_id;

-- name: GetTeamExtraAddressByKey :one
-- The Team's extra address that is this address, ignoring case.
SELECT * FROM team_extra_addresses
WHERE organization_id = @organization_id AND team_id = @team_id AND address_key = @address_key;

-- name: GetTeamExtraAddress :one
SELECT * FROM team_extra_addresses
WHERE organization_id = @organization_id AND team_id = @team_id AND id = @id;

-- name: InsertTeamExtraAddress :one
INSERT INTO team_extra_addresses (organization_id, team_id, address, address_key,
    receives_digest, receives_routine, receives_attention, added_by)
VALUES (@organization_id, @team_id, @address, @address_key,
    @receives_digest, @receives_routine, @receives_attention, @added_by)
RETURNING *;

-- name: UpdateTeamExtraAddress :one
UPDATE team_extra_addresses
SET receives_digest = @receives_digest, receives_routine = @receives_routine, receives_attention = @receives_attention
WHERE organization_id = @organization_id AND team_id = @team_id AND id = @id
RETURNING *;

-- name: DeleteTeamExtraAddress :one
DELETE FROM team_extra_addresses
WHERE organization_id = @organization_id AND team_id = @team_id AND id = @id
RETURNING *;

-- name: IsOrganizationMemberAddress :one
-- Whether an address, as address_key compares it, is the email or UPN of
-- one of the Organization's members, ignoring a +tag on either: dana+x@
-- is Dana's.
SELECT EXISTS (SELECT 1 FROM organization_members m JOIN accounts a ON a.id = m.account_id
    WHERE m.organization_id = @organization_id
      AND regexp_replace(@address_key::text, '\+[^@]*@', '@') IN (regexp_replace(lower(btrim(a.email)), '\+[^@]*@', '@'), regexp_replace(lower(btrim(a.upn)), '\+[^@]*@', '@')))::boolean;

-- name: GetMailConnectionSender :one
-- The sender mailbox of the Organization's Mail connection, whose domain
-- the Allowed domains suggest, and start with.
SELECT sender_mailbox FROM mail_connections WHERE organization_id = @organization_id;

-- name: GetRecentExtraAddressAdditions :one
-- How many extra addresses the Account added in the Organization in the
-- last window_secs seconds, as the audit log records them (actions), and
-- how many whole seconds until enough of them leave the window for it to
-- add slots more within allowed: until the (added + slots - allowed)th
-- oldest leaves, or the whole window if there aren't that many. The
-- caller holds the Organization's lock, so the count holds until it
-- records its own.
WITH mine AS (
    SELECT e.created_at FROM audit_entries e
    WHERE e.organization_id = sqlc.arg(organization_id)::uuid AND e.action = ANY(sqlc.arg(actions)::text[])
      AND e.actor_account_id = sqlc.arg(account_id)::uuid
      AND e.created_at > now() - make_interval(secs => sqlc.arg(window_secs)::integer)
)
SELECT
    (SELECT count(*) FROM mine)::integer AS added,
    greatest(ceil(extract(epoch FROM coalesce(
        (SELECT created_at FROM mine ORDER BY created_at
            OFFSET greatest((SELECT count(*) FROM mine) + sqlc.arg(slots)::bigint - sqlc.arg(allowed)::bigint - 1, 0) LIMIT 1),
        now()) + make_interval(secs => sqlc.arg(window_secs)::integer) - now())), 1)::integer AS retry_after_seconds;

-- name: CountRecentExtraAddressNotices :one
-- How many first notices (extra_address_added) the Organization recorded
-- for an address, as address_key compares it, in the last window_secs
-- seconds.
SELECT count(*)::integer FROM notification_events e
WHERE e.organization_id = sqlc.arg(organization_id)::uuid AND e.kind = 'extra_address_added'
  AND EXISTS (SELECT 1 FROM unnest(e.addresses) a WHERE lower(btrim(a)) = sqlc.arg(address_key)::text)
  AND e.created_at > now() - make_interval(secs => sqlc.arg(window_secs)::integer);

-- name: ListTeamExtraAddressRecipients :many
-- The extra addresses of a Team that receive one group of its email, for
-- the Deliverer, and the Team's name. An address that is now one of the
-- Team's members' email or UPN is left out: the member path reaches them,
-- and their own choices decide.
SELECT x.address, t.name AS team_name
FROM team_extra_addresses x
JOIN teams t ON t.id = x.team_id
WHERE x.organization_id = @organization_id AND x.team_id = @team_id
  AND CASE @email_group::text
      WHEN 'digest' THEN x.receives_digest
      WHEN 'routine' THEN x.receives_routine
      WHEN 'attention' THEN x.receives_attention
      ELSE false END
  AND NOT EXISTS (SELECT 1 FROM team_members m JOIN accounts a ON a.id = m.account_id
      WHERE m.team_id = x.team_id AND x.address_key IN (lower(btrim(a.email)), lower(btrim(a.upn))))
ORDER BY x.address_key;
