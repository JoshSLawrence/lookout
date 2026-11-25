-- The client secret a connection had before its last self-rotation, which
-- Lookout falls back to for an hour (ADR-0014). These are the only queries that
-- return it, and, by the database's clock, never past the hour, whether or not
-- the worker has deleted it.

-- name: KeepPreviousClientSecret :exec
-- Keeps the client secret a self-rotation has just replaced, in place of the
-- one before it. Call it once the switch is recorded
-- (RecordSelfRotationSucceeded), which moves the generation on.
INSERT INTO connection_previous_client_secrets (self_rotation_id, generation, key_version, ciphertext, switched_at, usable_until)
SELECT s.id, s.generation, @key_version, @ciphertext, now(), now() + make_interval(secs => @usable_secs::integer)
FROM connection_self_rotations s
WHERE s.id = @self_rotation_id
ON CONFLICT (self_rotation_id) DO UPDATE SET
    generation = EXCLUDED.generation, key_version = EXCLUDED.key_version, ciphertext = EXCLUDED.ciphertext,
    switched_at = EXCLUDED.switched_at, usable_until = EXCLUDED.usable_until;

-- name: GetPreviousEntraClientSecret :one
-- The previous client secret of the Entra tenant's Entra connection, while it
-- may be used, and for how much longer, in microseconds.
SELECT p.key_version, p.ciphertext,
    (extract(epoch FROM p.usable_until - clock_timestamp()) * 1000000)::bigint AS usable_micros
FROM connection_previous_client_secrets p
JOIN connection_self_rotations s ON s.id = p.self_rotation_id AND s.generation = p.generation AND s.enabled
WHERE s.connection = 'entra' AND s.entra_tenant_id = @tenant_id::uuid
  AND p.switched_at <= clock_timestamp() AND p.usable_until > clock_timestamp();

-- name: GetPreviousMailClientSecret :one
-- The previous client secret of the Organization's Mail connection, as
-- GetPreviousEntraClientSecret.
SELECT p.key_version, p.ciphertext,
    (extract(epoch FROM p.usable_until - clock_timestamp()) * 1000000)::bigint AS usable_micros
FROM connection_previous_client_secrets p
JOIN connection_self_rotations s ON s.id = p.self_rotation_id AND s.generation = p.generation AND s.enabled
WHERE s.connection = 'mail' AND s.mail_organization_id = @organization_id::uuid
  AND p.switched_at <= clock_timestamp() AND p.usable_until > clock_timestamp();

-- name: GetPreviousKeyVaultClientSecret :one
-- The previous client secret of the Key Vault connection, as
-- GetPreviousEntraClientSecret. An api from before Key Vault connections'
-- self-rotation saves a client secret without moving the generation on
-- (client_secret_saved_at).
SELECT p.key_version, p.ciphertext,
    (extract(epoch FROM p.usable_until - clock_timestamp()) * 1000000)::bigint AS usable_micros
FROM connection_previous_client_secrets p
JOIN connection_self_rotations s ON s.id = p.self_rotation_id AND s.generation = p.generation AND s.enabled
JOIN key_vault_connections k ON k.id = s.key_vault_connection_id AND k.client_secret_set_at = s.client_secret_saved_at
WHERE s.connection = 'key_vault' AND s.key_vault_connection_id = @key_vault_connection_id::uuid
  AND p.switched_at <= clock_timestamp() AND p.usable_until > clock_timestamp();

-- name: DeleteExpiredPreviousClientSecrets :execrows
-- Deletes those that may no longer be used.
DELETE FROM connection_previous_client_secrets WHERE usable_until <= clock_timestamp();

-- name: ListPreviousClientSecretsToReseal :many
-- Those sealed with a master key version other than the current one, with the
-- connection each is of.
SELECT p.self_rotation_id, p.key_version, p.ciphertext, sqlc.embed(s)
FROM connection_previous_client_secrets p
JOIN connection_self_rotations s ON s.id = p.self_rotation_id
WHERE p.key_version <> sqlc.arg(current_version)::integer
ORDER BY p.self_rotation_id;

-- name: ResealPreviousClientSecret :execrows
-- Replaces a sealed previous client secret with the same value sealed under
-- the current master key, unless it has changed since it was read.
UPDATE connection_previous_client_secrets
SET key_version = sqlc.arg(new_version)::integer, ciphertext = sqlc.arg(new_ciphertext)::bytea
WHERE self_rotation_id = sqlc.arg(self_rotation_id)::uuid
  AND key_version = sqlc.arg(old_version)::integer
  AND ciphertext = sqlc.arg(old_ciphertext)::bytea;

-- name: DropUnreadablePreviousClientSecret :exec
-- Deletes one that doesn't open, unless it has changed since it was read.
DELETE FROM connection_previous_client_secrets
WHERE self_rotation_id = sqlc.arg(self_rotation_id)::uuid
  AND key_version = sqlc.arg(key_version)::integer
  AND ciphertext = sqlc.arg(ciphertext)::bytea;
