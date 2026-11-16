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
    updated_at = now(),
    updated_by = sqlc.arg(updated_by)::uuid
WHERE organization_id = $1;
