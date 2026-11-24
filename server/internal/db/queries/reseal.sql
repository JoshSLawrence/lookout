-- Queries for the worker's start-up check of sealed values (package reseal).

-- name: ListSealedKeyVersions :many
-- Every master key version that a stored sealed value was sealed with.
SELECT client_secret_key_version AS key_version FROM entra_tenants
UNION
SELECT client_secret_key_version FROM mail_connections
UNION
SELECT client_secret_key_version FROM key_vault_connections
UNION
SELECT pending_key_version FROM connection_self_rotations WHERE pending_key_version IS NOT NULL
ORDER BY 1;

-- name: ListPendingConnectionClientSecrets :many
-- Every self-rotation with a pending client secret, whatever master key
-- version sealed it.
SELECT * FROM connection_self_rotations
WHERE pending_key_version IS NOT NULL
ORDER BY id;
