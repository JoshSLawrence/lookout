-- Key Vault connections (GLOSSARY.md, ADR-0013). Queries from the API take
-- the Organization's ID; the worker's reseal queries take the connection's
-- ID, which is unique across Organizations. Package kvconn changes them under
-- the Organization's lock (tenancy.LockAsAdmin). No query changes a
-- connection's tenant_id or client_id.

-- name: ListKeyVaultConnections :many
-- The Organization's Key Vault connections, or only the one with this id, by
-- display name, without their client secrets: each with the display name of
-- its Entra tenant, if that's registered to the Organization, whether the
-- setting for unregistered vaults names it, and how many Rotation bindings
-- on unregistered vaults record it.
SELECT k.id, k.display_name, k.tenant_id, k.client_id, k.client_secret_key_version, k.client_secret_set_at,
    k.client_secret_unreadable_at, k.client_secret_unreadable_reason, k.version, k.created_at,
    k.last_checked_at, k.last_check_problem, k.first_failure_at, k.failing_since,
    t.display_name AS entra_tenant_name,
    coalesce(o.unregistered_vault_key_vault_connection_id = k.id, false)::boolean AS setting,
    (SELECT count(*) FROM rotation_bindings b
        WHERE b.organization_id = k.organization_id AND b.vault_key_vault_connection_id = k.id)::bigint AS unregistered_bindings
FROM key_vault_connections k
JOIN organizations o ON o.id = k.organization_id
LEFT JOIN entra_tenants t ON t.tenant_id = k.tenant_id AND t.organization_id = k.organization_id
WHERE k.organization_id = @organization_id
  AND (sqlc.narg(id)::uuid IS NULL OR k.id = sqlc.narg(id)::uuid)
ORDER BY lower(k.display_name), k.id;

-- name: ListEntraConnectionUses :many
-- The Organization's Entra connections, by their Entra tenants' display
-- names, as what may reach vaults: each with whether the setting for
-- unregistered vaults names it, and how many Rotation bindings on
-- unregistered vaults it reaches: those that record it, and those that
-- record none whose app registrations are in its Entra tenant.
SELECT t.tenant_id, t.display_name, t.client_id, t.write_mode,
    coalesce(o.unregistered_vault_entra_tenant_id = t.tenant_id, false)::boolean AS setting,
    (SELECT count(*) FROM rotation_bindings b
        JOIN app_registrations a ON a.id = b.app_registration_id
        WHERE b.organization_id = t.organization_id AND b.registered_vault_id IS NULL AND b.vault_key_vault_connection_id IS NULL
          AND coalesce(b.vault_entra_tenant_id, a.entra_tenant_id) = t.tenant_id)::bigint AS unregistered_bindings
FROM entra_tenants t
JOIN organizations o ON o.id = t.organization_id
WHERE t.organization_id = @organization_id
ORDER BY lower(t.display_name), t.tenant_id;

-- name: ListRegisteredVaultUses :many
-- The Organization's Registered vaults, by name, each with which connection
-- reaches it and how many Rotation bindings are on it.
SELECT v.id, v.name, v.entra_tenant_id, v.key_vault_connection_id,
    (SELECT count(*) FROM rotation_bindings b WHERE b.registered_vault_id = v.id)::bigint AS bindings
FROM registered_vaults v
WHERE v.organization_id = @organization_id
ORDER BY lower(v.name), v.id;

-- name: GetKeyVaultConnection :one
SELECT * FROM key_vault_connections WHERE organization_id = @organization_id AND id = @id;

-- name: GetKeyVaultConnectionForUpdate :one
-- For a change, under the Organization's lock. It doesn't conflict with the
-- key share lock that whatever comes to use the connection takes.
SELECT * FROM key_vault_connections WHERE organization_id = @organization_id AND id = @id FOR NO KEY UPDATE;

-- name: KeyVaultConnectionTaken :one
-- Whether the Organization has a Key Vault connection with this tenant ID and
-- client ID, and one with this display name, ignoring case.
SELECT EXISTS (
        SELECT 1 FROM key_vault_connections k
        WHERE k.organization_id = @organization_id AND k.tenant_id = @tenant_id AND k.client_id = @client_id
    )::boolean AS app_taken,
    EXISTS (
        SELECT 1 FROM key_vault_connections k
        WHERE k.organization_id = @organization_id AND lower(k.display_name) = lower(@display_name)
    )::boolean AS name_taken;

-- name: ListConnectionsWithClientID :many
-- The Organization's Entra connections and Mail connection with a client ID,
-- by kind, then name: entra, with its Entra tenant's display name, or mail,
-- with none.
SELECT 'entra'::text AS kind, t.display_name::text AS name FROM entra_tenants t
WHERE t.organization_id = @organization_id AND t.client_id = @client_id
UNION ALL
SELECT 'mail', '' FROM mail_connections m
WHERE m.organization_id = @organization_id AND m.client_id = @client_id
ORDER BY 1, 2;

-- name: ListKeyVaultConnectionsWithClientID :many
-- The display names of the Organization's Key Vault connections with a client
-- ID: an Entra connection or Mail connection can't have it too.
SELECT display_name FROM key_vault_connections
WHERE organization_id = @organization_id AND client_id = @client_id
ORDER BY lower(display_name), id;

-- name: InsertKeyVaultConnection :exec
-- The ID is chosen beforehand, as the client secret's AAD holds it. Entra has
-- just issued a token with it, so it's checked.
INSERT INTO key_vault_connections (
    id, organization_id, display_name, tenant_id, client_id, client_secret_key_version, client_secret_ciphertext, created_by, last_checked_at
) VALUES (@id, @organization_id, @display_name, @tenant_id, @client_id, @client_secret_key_version, @client_secret_ciphertext, @created_by, clock_timestamp());

-- name: UpdateKeyVaultConnection :exec
-- Changes its display name, and its client secret unless ciphertext is NULL:
-- one that Entra has just issued a token with, so it's checked.
UPDATE key_vault_connections SET
    version = version + 1,
    display_name = @display_name,
    client_secret_key_version = coalesce(sqlc.narg(key_version)::integer, client_secret_key_version),
    client_secret_ciphertext = coalesce(sqlc.narg(ciphertext)::bytea, client_secret_ciphertext),
    client_secret_set_at = CASE WHEN sqlc.narg(ciphertext)::bytea IS NULL THEN client_secret_set_at ELSE now() END,
    client_secret_unreadable_at = CASE WHEN sqlc.narg(ciphertext)::bytea IS NULL THEN client_secret_unreadable_at END,
    client_secret_unreadable_reason = CASE WHEN sqlc.narg(ciphertext)::bytea IS NULL THEN client_secret_unreadable_reason END,
    last_checked_at = CASE WHEN sqlc.narg(ciphertext)::bytea IS NULL THEN last_checked_at ELSE clock_timestamp() END,
    last_check_problem = CASE WHEN sqlc.narg(ciphertext)::bytea IS NULL THEN last_check_problem END,
    first_failure_at = CASE WHEN sqlc.narg(ciphertext)::bytea IS NULL THEN first_failure_at END,
    failing_since = CASE WHEN sqlc.narg(ciphertext)::bytea IS NULL THEN failing_since END,
    updated_at = now()
WHERE organization_id = @organization_id AND id = @id;

-- name: DeleteKeyVaultConnection :exec
-- The foreign keys of what uses it refuse it while something does.
DELETE FROM key_vault_connections WHERE organization_id = @organization_id AND id = @id;

-- name: ListRegisteredVaultsUsingKeyVaultConnection :many
-- The names of the Registered vaults reached with a Key Vault connection.
SELECT name FROM registered_vaults
WHERE organization_id = @organization_id AND key_vault_connection_id = @key_vault_connection_id::uuid
ORDER BY lower(name), id;

-- name: CountBindingsRecordingKeyVaultConnectionByTeam :many
-- The Rotation bindings on unregistered vaults that a Key Vault connection
-- reaches, counted per Team, most first. teams counts the Teams, before the
-- limit.
SELECT t.name, count(*)::bigint AS bindings, count(*) OVER ()::bigint AS teams
FROM rotation_bindings b
JOIN claims c ON c.app_registration_id = b.app_registration_id
JOIN teams t ON t.id = c.team_id
WHERE b.organization_id = @organization_id AND b.vault_key_vault_connection_id = @key_vault_connection_id::uuid
GROUP BY t.id, t.name
ORDER BY count(*) DESC, lower(t.name), t.id
LIMIT sqlc.arg(page_size);

-- name: ListAppsRecordingKeyVaultConnection :many
-- The app registrations of those bindings, by name. apps counts them, and
-- bindings the bindings, before the limit.
SELECT a.display_name, count(*) OVER ()::bigint AS apps, (sum(count(*)) OVER ())::bigint AS bindings
FROM rotation_bindings b
JOIN app_registrations a ON a.id = b.app_registration_id
WHERE b.organization_id = @organization_id AND b.vault_key_vault_connection_id = @key_vault_connection_id::uuid
GROUP BY a.id, a.display_name
ORDER BY lower(a.display_name), a.id
LIMIT sqlc.arg(page_size);

-- Health checks (package vaulthealth).

-- name: GetKeyVaultConnectionOrganization :one
-- For the worker, whose checks of connections name only the connection.
SELECT organization_id FROM key_vault_connections WHERE id = @id;

-- name: RecordKeyVaultConnectionCheck :exec
-- Stores a check of a Key Vault connection. It changes no version: a change made
-- meanwhile isn't stale. The caller has locked the connection, and then read
-- checked_at (GetClock).
UPDATE key_vault_connections SET
    last_checked_at = @checked_at::timestamptz, last_check_problem = sqlc.narg(problem)::text,
    -- The epoch, rather than NULL, says that this Lookout, which keeps it, has.
    working_since = CASE WHEN sqlc.narg(problem)::text IS NULL AND failing_since IS NOT NULL THEN @checked_at::timestamptz
        ELSE coalesce(working_since, 'epoch') END,
    first_failure_at = sqlc.narg(first_failure_at)::timestamptz, failing_since = sqlc.narg(failing_since)::timestamptz
WHERE organization_id = @organization_id AND id = @id;

-- name: GetKeyVaultConnectionForEmail :one
-- What an email about a Key Vault connection's health says, and what decides
-- whether one is due: its last check, as it's just been stored, under the
-- connection's lock, and what Organization admins were last emailed.
SELECT k.display_name, k.client_id, k.last_checked_at, k.last_check_problem, k.first_failure_at, k.failing_since,
    k.failing_notified_at, k.notified_failing_since, k.recovered_notified_at,
    o.name AS organization_name, o.slug AS organization_slug
FROM key_vault_connections k
JOIN organizations o ON o.id = k.organization_id
WHERE k.organization_id = @organization_id AND k.id = @id;

-- name: SetKeyVaultConnectionEmailed :exec
-- As SetRegisteredVaultEmailed.
UPDATE key_vault_connections SET
    failing_notified_at = sqlc.narg(failing_notified_at)::timestamptz,
    notified_failing_since = sqlc.narg(notified_failing_since)::timestamptz,
    recovered_notified_at = sqlc.narg(recovered_notified_at)::timestamptz
WHERE organization_id = @organization_id AND id = @id;

-- name: ListKeyVaultConnectionsDueCheck :many
-- The Key Vault connections, of every Organization, that are due a check at
-- now, or only the one with this id, as ListRegisteredVaultsDueCheck: saving a
-- client secret checks it, so it's due again for that only if Entra refused it
-- while it was new. One whose client secret the worker has found it can't read
-- is due once for that, and then as any that's failing: its check calls nothing.
SELECT k.id
FROM key_vault_connections k
WHERE (sqlc.narg(id)::uuid IS NULL OR k.id = sqlc.narg(id)::uuid)
  AND (k.last_checked_at IS NULL
    OR k.last_checked_at < k.client_secret_unreadable_at
    OR k.last_checked_at <= sqlc.arg(now)::timestamptz - make_interval(secs => CASE
        WHEN k.last_check_problem IS NULL THEN sqlc.arg(check_every_secs)::double precision
        WHEN k.failing_since IS NULL THEN sqlc.arg(retry_secs)::double precision
        ELSE sqlc.arg(recheck_failing_secs)::double precision END)
    OR (k.last_check_problem IS NOT NULL AND k.failing_since IS NULL
        AND k.first_failure_at <= sqlc.arg(now)::timestamptz - make_interval(secs => sqlc.arg(retry_secs)::double precision)
        AND k.last_checked_at < k.first_failure_at + make_interval(secs => sqlc.arg(retry_secs)::double precision))
    OR (k.last_check_problem = 'invalid_secret'
        AND k.last_checked_at < k.client_secret_set_at + make_interval(secs => sqlc.arg(just_saved_secs)::double precision)
        AND k.client_secret_set_at <= sqlc.arg(now)::timestamptz - make_interval(secs => sqlc.arg(just_saved_secs)::double precision)))
ORDER BY k.last_checked_at NULLS FIRST, k.id
LIMIT sqlc.arg(max_rows);

-- Resealing, by the worker.

-- name: ListKeyVaultConnectionSecrets :many
-- Every Key Vault connection's sealed client secret, for the worker to check
-- it decrypts, and reseal it under the current master key, as it starts.
SELECT id, organization_id, display_name, client_secret_key_version, client_secret_ciphertext, client_secret_unreadable_at
FROM key_vault_connections
ORDER BY id;

-- name: MarkKeyVaultConnectionUnreadable :execrows
-- Marks the client secret as one Lookout can't decrypt, with what to do,
-- unless it has changed since it was read.
UPDATE key_vault_connections
SET client_secret_unreadable_at = coalesce(client_secret_unreadable_at, now()),
    client_secret_unreadable_reason = sqlc.arg(reason)::text
WHERE id = sqlc.arg(id)::uuid
  AND client_secret_key_version = sqlc.arg(key_version)::integer
  AND client_secret_ciphertext = sqlc.arg(ciphertext)::bytea;

-- name: ClearKeyVaultConnectionUnreadable :execrows
-- Clears the mark once the client secret decrypts again.
UPDATE key_vault_connections
SET client_secret_unreadable_at = NULL, client_secret_unreadable_reason = NULL
WHERE id = sqlc.arg(id)::uuid
  AND client_secret_key_version = sqlc.arg(key_version)::integer
  AND client_secret_ciphertext = sqlc.arg(ciphertext)::bytea;

-- name: ResealKeyVaultConnectionSecret :execrows
-- Replaces a sealed client secret with the same value sealed under the
-- current master key, unless it has changed since it was read. It leaves
-- version, client_secret_set_at and updated_at alone: the connection itself
-- is unchanged.
UPDATE key_vault_connections
SET client_secret_key_version = sqlc.arg(new_version)::integer,
    client_secret_ciphertext = sqlc.arg(new_ciphertext)::bytea
WHERE id = sqlc.arg(id)::uuid
  AND client_secret_key_version = sqlc.arg(old_version)::integer
  AND client_secret_ciphertext = sqlc.arg(old_ciphertext)::bytea;
