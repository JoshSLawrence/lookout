-- name: InsertNotificationEvent :one
INSERT INTO notification_events (organization_id, kind, addresses, data)
VALUES ($1, $2, sqlc.arg(addresses)::text[], $3)
RETURNING *;

-- name: GetNotificationEvent :one
SELECT * FROM notification_events WHERE id = $1;

-- name: InsertNotificationDelivery :exec
-- Records that the event goes to a person. A second path to the same person
-- changes nothing.
INSERT INTO notification_deliveries (event_id, organization_id, recipient, recipient_key)
VALUES ($1, $2, $3, $4)
ON CONFLICT ON CONSTRAINT notification_deliveries_event_recipient_key DO NOTHING;

-- name: ListPendingDeliveries :many
SELECT * FROM notification_deliveries
WHERE event_id = $1 AND status = 'pending'
ORDER BY created_at, id;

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

-- name: ListRecentDeliveries :many
-- The Organization's most recent deliveries, newest first.
SELECT notification_deliveries.*, notification_events.kind AS event_kind
FROM notification_deliveries
JOIN notification_events ON notification_events.id = notification_deliveries.event_id
WHERE notification_deliveries.organization_id = $1
ORDER BY notification_deliveries.created_at DESC, notification_deliveries.id
LIMIT sqlc.arg(max_rows)::integer;

-- name: GetEventDelivery :one
-- The delivery of an event that went to one person, such as a test email.
SELECT notification_deliveries.*, notification_events.kind AS event_kind
FROM notification_deliveries
JOIN notification_events ON notification_events.id = notification_deliveries.event_id
WHERE notification_deliveries.organization_id = $1 AND notification_deliveries.event_id = $2
ORDER BY notification_deliveries.created_at, notification_deliveries.id
LIMIT 1;
