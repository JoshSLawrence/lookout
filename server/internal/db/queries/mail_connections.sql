-- name: GetMailConnection :one
SELECT mail_connections.*, updater.display_name AS updated_by_name
FROM mail_connections
JOIN accounts updater ON updater.id = mail_connections.updated_by
WHERE mail_connections.organization_id = $1;

-- name: LockMailConnection :one
-- The Organization's Mail connection, locked for a change.
SELECT * FROM mail_connections WHERE organization_id = $1 FOR UPDATE;

-- name: CreateMailConnection :exec
INSERT INTO mail_connections (
    organization_id, tenant_id, client_id, sender_mailbox,
    client_secret_ciphertext, client_secret_key_version, updated_by
) VALUES ($1, $2, $3, $4, $5, $6, $7);

-- name: UpdateMailConnection :exec
-- Changes the Mail connection. A NULL ciphertext keeps the client secret.
UPDATE mail_connections SET
    tenant_id = $2,
    client_id = $3,
    sender_mailbox = $4,
    client_secret_ciphertext = COALESCE(sqlc.narg(ciphertext)::bytea, client_secret_ciphertext),
    client_secret_key_version = COALESCE(sqlc.narg(key_version)::integer, client_secret_key_version),
    client_secret_set_at = CASE WHEN sqlc.narg(ciphertext)::bytea IS NULL THEN client_secret_set_at ELSE now() END,
    client_secret_unreadable_at = CASE WHEN sqlc.narg(ciphertext)::bytea IS NULL THEN client_secret_unreadable_at END,
    client_secret_unreadable_reason = CASE WHEN sqlc.narg(ciphertext)::bytea IS NULL THEN client_secret_unreadable_reason END,
    updated_at = now(),
    updated_by = sqlc.arg(updated_by)::uuid
WHERE organization_id = $1;

-- name: ListMailConnectionSecrets :many
-- Every Mail connection's sealed client secret, for the worker to check it
-- decrypts, and reseal it under the current master key, as it starts.
SELECT m.organization_id, o.slug AS organization_slug, m.client_secret_key_version, m.client_secret_ciphertext,
    m.client_secret_unreadable_at
FROM mail_connections m
JOIN organizations o ON o.id = m.organization_id
ORDER BY m.organization_id;

-- name: MarkMailConnectionUnreadable :execrows
-- Marks the Mail connection's client secret as one Lookout can't decrypt,
-- with what to do, unless it has changed since it was read.
UPDATE mail_connections
SET client_secret_unreadable_at = coalesce(client_secret_unreadable_at, now()),
    client_secret_unreadable_reason = sqlc.arg(reason)::text
WHERE organization_id = sqlc.arg(organization_id)::uuid
  AND client_secret_key_version = sqlc.arg(key_version)::integer
  AND client_secret_ciphertext = sqlc.arg(ciphertext)::bytea;

-- name: ClearMailConnectionUnreadable :execrows
-- Clears the mark once the Mail connection's client secret decrypts again.
UPDATE mail_connections
SET client_secret_unreadable_at = NULL, client_secret_unreadable_reason = NULL
WHERE organization_id = sqlc.arg(organization_id)::uuid
  AND client_secret_key_version = sqlc.arg(key_version)::integer
  AND client_secret_ciphertext = sqlc.arg(ciphertext)::bytea;

-- name: ResealMailConnectionSecret :execrows
-- Replaces a sealed client secret with the same value sealed under the
-- current master key, unless it has changed since it was read. It leaves
-- client_secret_set_at and updated_at alone: the connection itself is
-- unchanged.
UPDATE mail_connections
SET client_secret_key_version = sqlc.arg(new_version)::integer,
    client_secret_ciphertext = sqlc.arg(new_ciphertext)::bytea
WHERE organization_id = sqlc.arg(organization_id)::uuid
  AND client_secret_key_version = sqlc.arg(old_version)::integer
  AND client_secret_ciphertext = sqlc.arg(old_ciphertext)::bytea;

-- name: ListClaimedAppRegistrationsWithClientID :many
-- The Organization's claimed app registrations with a client ID, and the
-- Teams that claim them: a Mail connection's app registration can't be
-- claimed, so one of these can't become the Mail connection.
SELECT a.display_name, t.name AS team_name
FROM app_registrations a
JOIN claims c ON c.app_registration_id = a.id
JOIN teams t ON t.id = c.team_id
WHERE a.organization_id = @organization_id AND a.app_id = @client_id
ORDER BY a.display_name;

-- name: ClearMailConnectionUnreadableOf :exec
-- Clears the mark once email was sent through the Mail connection, so its
-- client secret decrypted.
UPDATE mail_connections
SET client_secret_unreadable_at = NULL, client_secret_unreadable_reason = NULL
WHERE organization_id = $1 AND client_secret_unreadable_at IS NOT NULL;
