-- name: InsertNotificationEvent :one
-- Records an event. If it's about one of the Organization's app
-- registrations, it records what Subscriptions match on as the app
-- registration is now: its Entra tenant, claiming Team and display name.
-- bulk_action_id is the bulk action whose row recorded it, and held whether
-- its delivery waits for that bulk action to end (§8.7).
INSERT INTO notification_events (organization_id, kind, addresses, data, to_organization_admins, to_team_owners_of, to_team_members_of,
    app_registration_id, key_ids, entra_tenant_id, team_id, app_registration_name, bulk_action_id, held)
SELECT sqlc.arg(organization_id)::uuid, sqlc.arg(kind)::text, sqlc.arg(addresses)::text[], sqlc.arg(data)::jsonb,
    sqlc.arg(to_organization_admins)::boolean, sqlc.narg(to_team_owners_of)::uuid, sqlc.narg(to_team_members_of)::uuid,
    a.id, CASE WHEN a.id IS NULL THEN '{}' ELSE sqlc.arg(key_ids)::uuid[] END, a.entra_tenant_id, c.team_id, a.display_name,
    sqlc.narg(bulk_action_id)::uuid, sqlc.arg(held)::boolean
FROM (SELECT 1) AS one
LEFT JOIN app_registrations a ON a.id = sqlc.narg(app_registration_id)::uuid AND a.organization_id = sqlc.arg(organization_id)::uuid
LEFT JOIN claims c ON c.app_registration_id = a.id
RETURNING *;

-- name: ListOrganizationAdminRecipients :many
-- The Organization's admins, as notification recipients: each Account's
-- email, or its UPN if it has none. Accounts with neither are left out.
-- opted_out is whether the admin has an Opt-out of email_group, the
-- event's group of Organization admin email
-- (organization_admin_email_opt_outs): the Deliverer drops them from this
-- path before it deduplicates, after it has read who they are.
SELECT accounts.id, coalesce(accounts.email, accounts.upn)::text AS address,
    EXISTS (SELECT 1 FROM organization_admin_email_opt_outs o
        WHERE o.organization_id = organization_members.organization_id AND o.account_id = organization_members.account_id
          AND o.email_group = @email_group::text)::boolean AS opted_out
FROM organization_members
JOIN accounts ON accounts.id = organization_members.account_id
WHERE organization_members.organization_id = @organization_id AND organization_members.role = 'admin'
  AND coalesce(accounts.email, accounts.upn) IS NOT NULL
ORDER BY accounts.id;

-- name: ListTeamOwnerRecipients :many
-- One of the Organization's Teams' Team owners, as notification
-- recipients, as for ListOrganizationAdminRecipients, and the Team's name.
SELECT accounts.id, coalesce(accounts.email, accounts.upn)::text AS address, teams.name AS team_name
FROM team_members
JOIN accounts ON accounts.id = team_members.account_id
JOIN teams ON teams.id = team_members.team_id
WHERE team_members.organization_id = $1 AND team_members.team_id = $2 AND team_members.role = 'owner'
  AND coalesce(accounts.email, accounts.upn) IS NOT NULL
ORDER BY accounts.id;

-- name: GetNotificationEvent :one
SELECT * FROM notification_events WHERE id = $1;

-- name: ListHeldNotificationEvents :many
-- The events a bulk action's rows recorded and held, in the order they were
-- recorded, locked until the transaction ends, so two that send them don't
-- both.
SELECT * FROM notification_events
WHERE organization_id = @organization_id AND bulk_action_id = @bulk_action_id AND held
ORDER BY created_at, id
FOR UPDATE;

-- name: ReleaseHeldNotificationEvents :exec
-- Lets go of a bulk action's held events, once each is sent, as itself or
-- as one email with others.
UPDATE notification_events SET held = false WHERE id = ANY (@ids::uuid[]) AND held;

-- name: GetOrganizationFooter :one
-- What an email's footer says about its event's Organization, as it is when
-- the email is sent: its slug, for the links to its Notifications page, and
-- its Notification contact, if set, which extra addresses are told to write
-- to.
SELECT slug, notification_contact FROM organizations WHERE id = $1;

-- name: IsTeamOwnerAddress :one
-- Whether a delivery's address, by its recipient_key, is one of a Team's
-- Team owners' email or UPN, as ListTeamMemberRecipients finds them: a Team
-- owner's Needs attention email says they're one.
SELECT EXISTS (
    SELECT 1 FROM team_members
    JOIN accounts ON accounts.id = team_members.account_id
    WHERE team_members.organization_id = @organization_id AND team_members.team_id = @team_id
      AND team_members.role = 'owner'
      AND lower(btrim(coalesce(accounts.email, accounts.upn))) = @recipient_key::text
)::boolean;

-- name: InsertNotificationDelivery :exec
-- Records that the event goes to a person, and why. A second path to the
-- same person changes nothing.
INSERT INTO notification_deliveries (event_id, organization_id, recipient, recipient_key, reason, reason_team)
VALUES ($1, $2, $3, $4, sqlc.narg(reason), sqlc.narg(reason_team))
ON CONFLICT ON CONSTRAINT notification_deliveries_event_recipient_key DO NOTHING;

-- name: ListPendingDeliveries :many
SELECT * FROM notification_deliveries
WHERE event_id = $1 AND status = 'pending'
ORDER BY created_at, id;

-- name: ClaimDelivery :one
-- Claims a pending delivery for one send. No row means it isn't pending.
UPDATE notification_deliveries SET status = 'sending', claimed_at = now(), updated_at = now()
WHERE id = $1 AND status = 'pending'
RETURNING *;

-- name: MarkInterruptedDeliveriesUnknown :many
-- Gives up on the event's deliveries that an attempt claimed but never
-- finished: they may have been sent. With a NULL claimed_secs_ago, all of
-- them; otherwise those claimed at least that many seconds ago.
UPDATE notification_deliveries SET
    status = 'unknown', updated_at = now(),
    last_error = 'Lookout was interrupted while sending this email, so it may have been sent. It won''t be sent again, to avoid a second copy: check with the recipient.'
WHERE event_id = $1 AND status = 'sending'
  AND (sqlc.narg(claimed_secs_ago)::integer IS NULL
       OR claimed_at <= now() - make_interval(secs => sqlc.narg(claimed_secs_ago)::integer))
RETURNING id;

-- name: MarkStaleClaimsUnknown :execrows
-- MarkInterruptedDeliveriesUnknown for every event: the maintenance job's
-- catch-all for deliveries claimed at least claimed_secs_ago seconds ago.
UPDATE notification_deliveries SET
    status = 'unknown', updated_at = now(),
    last_error = 'Lookout was interrupted while sending this email, so it may have been sent. It won''t be sent again, to avoid a second copy: check with the recipient.'
WHERE status = 'sending'
  AND claimed_at <= now() - make_interval(secs => sqlc.arg(claimed_secs_ago)::integer);

-- name: CountSendingDeliveries :one
SELECT count(*) FROM notification_deliveries WHERE event_id = $1 AND status = 'sending';

-- name: CountRecentEvents :one
-- How many events of a kind the Organization recorded in the last
-- window_secs seconds, such as test emails in the last minute.
SELECT count(*) FROM notification_events
WHERE organization_id = $1 AND kind = $2
  AND created_at > now() - make_interval(secs => sqlc.arg(window_secs)::integer);

-- name: DeleteOldNotificationEvents :execrows
-- Deletes events recorded before a time, and their deliveries.
DELETE FROM notification_events WHERE created_at < sqlc.arg(before)::timestamptz;

-- name: MarkDeliverySent :exec
UPDATE notification_deliveries SET
    status = 'sent', subject = $2, attempts = attempts + 1, last_error = NULL,
    sent_at = now(), updated_at = now()
WHERE id = $1;

-- name: MarkDeliveryFailedAttempt :exec
-- Records a failed attempt. status is pending when a retry is scheduled and
-- failed when Lookout has given up.
UPDATE notification_deliveries SET
    status = sqlc.arg(status)::text, subject = $2, attempts = attempts + 1,
    last_error = sqlc.arg(last_error)::text, updated_at = now()
WHERE id = $1;

-- name: ListDeliveries :many
-- The first page of the Organization's deliveries, newest first, by
-- notification_deliveries_organization_id_idx.
SELECT notification_deliveries.*, notification_events.kind AS event_kind
FROM notification_deliveries
JOIN notification_events ON notification_events.id = notification_deliveries.event_id
WHERE notification_deliveries.organization_id = $1
ORDER BY notification_deliveries.created_at DESC, notification_deliveries.id DESC
LIMIT sqlc.arg(page_size)::integer;

-- name: ListDeliveriesAfter :many
-- A later page of the Organization's deliveries: those older than the last
-- of the page before, newest first. It's apart from ListDeliveries so that
-- a generic plan still starts the index at the cursor.
SELECT notification_deliveries.*, notification_events.kind AS event_kind
FROM notification_deliveries
JOIN notification_events ON notification_events.id = notification_deliveries.event_id
WHERE notification_deliveries.organization_id = $1
  AND (notification_deliveries.created_at, notification_deliveries.id) < (sqlc.arg(after_at)::timestamptz, sqlc.arg(after_id)::uuid)
ORDER BY notification_deliveries.created_at DESC, notification_deliveries.id DESC
LIMIT sqlc.arg(page_size)::integer;

-- name: CountDeliveries :one
SELECT count(*)::integer FROM notification_deliveries WHERE organization_id = $1;

-- name: GetEventDelivery :one
-- The delivery of an event that went to one person, such as a test email.
SELECT notification_deliveries.*, notification_events.kind AS event_kind
FROM notification_deliveries
JOIN notification_events ON notification_events.id = notification_deliveries.event_id
WHERE notification_deliveries.organization_id = $1 AND notification_deliveries.event_id = $2
ORDER BY notification_deliveries.created_at, notification_deliveries.id
LIMIT 1;
