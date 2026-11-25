-- Entra tenants and their Entra connections. Every query from the API takes
-- the Organization's ID; the worker's sync queries take only the Entra
-- tenant ID, which is unique across Organizations.

-- name: CreateEntraTenant :one
INSERT INTO entra_tenants (
    tenant_id, organization_id, display_name, users_may_sign_in,
    client_id, client_secret_key_version, client_secret_ciphertext, created_by
) VALUES (
    @tenant_id, @organization_id, @display_name, @users_may_sign_in,
    @client_id, @client_secret_key_version, @client_secret_ciphertext, @created_by
)
RETURNING *;

-- name: GetEntraTenant :one
SELECT * FROM entra_tenants
WHERE organization_id = @organization_id AND tenant_id = @tenant_id;

-- name: GetEntraTenantForUpdate :one
SELECT * FROM entra_tenants
WHERE organization_id = @organization_id AND tenant_id = @tenant_id
FOR UPDATE;

-- name: ListEntraTenants :many
SELECT * FROM entra_tenants
WHERE organization_id = @organization_id
ORDER BY display_name, tenant_id;

-- name: CountAppRegistrationsByEntraTenant :many
-- How many app registrations the mirror holds for each of the
-- Organization's Entra tenants, not counting those deleted in Entra.
SELECT entra_tenant_id, count(*) AS app_registrations
FROM app_registrations
WHERE organization_id = @organization_id AND deleted_in_entra_at IS NULL
GROUP BY entra_tenant_id;

-- name: UpdateEntraTenant :one
UPDATE entra_tenants
SET display_name = @display_name, users_may_sign_in = @users_may_sign_in, updated_at = now()
WHERE organization_id = @organization_id AND tenant_id = @tenant_id
RETURNING *;

-- name: SetEntraConnection :one
-- Replaces the Entra connection. What Lookout learned through the old one
-- no longer holds: the write mode is checked again, and the next sync, due
-- at once, is a full sync.
UPDATE entra_tenants
SET client_id = @client_id,
    client_secret_key_version = @client_secret_key_version,
    client_secret_ciphertext = @client_secret_ciphertext,
    client_secret_set_at = now(),
    client_secret_unreadable_at = NULL,
    client_secret_unreadable_reason = NULL,
    updated_at = now(),
    write_mode = NULL,
    granted_permissions = '{}',
    service_principal_id = NULL,
    write_mode_checked_at = NULL,
    password_lifetime_status = 'unknown',
    password_max_lifetime = NULL,
    password_lifetime_days = NULL,
    sign_in_approval = 'unknown',
    sign_in_approval_client_id = NULL,
    sign_in_approval_checked_at = NULL,
    delta_link = NULL,
    last_sync_finished_at = NULL,
    last_sync_error = NULL,
    last_sync_error_at = NULL
WHERE organization_id = @organization_id AND tenant_id = @tenant_id
RETURNING *;

-- name: DeleteEntraTenant :execrows
-- Deletes the Entra tenant and, by cascade, Lookout's mirror of it.
DELETE FROM entra_tenants
WHERE organization_id = @organization_id AND tenant_id = @tenant_id;

-- name: EntraTenantAllowsSignIn :one
-- The sign-in gate: whether the Entra tenant is registered to an
-- Organization that lets its users sign in.
SELECT EXISTS (
    SELECT 1 FROM entra_tenants WHERE tenant_id = @tenant_id AND users_may_sign_in
);

-- name: RecordWriteMode :exec
-- Stores the write mode detected at checked_at through the connection whose
-- client secret was set at connection_set_at. If the connection has changed
-- since, the result is stale and nothing changes. checked_at comes from the
-- caller's clock, which also decides when to check again.
UPDATE entra_tenants
SET write_mode = @write_mode,
    granted_permissions = @granted_permissions,
    service_principal_id = @service_principal_id,
    write_mode_checked_at = sqlc.arg(checked_at)::timestamptz
WHERE tenant_id = @tenant_id AND client_secret_set_at = @connection_set_at;

-- name: RecordSignInApproval :exec
-- Stores whether the Entra tenant has approved the sign-in app registration
-- with client_id, as checked at checked_at through the connection whose
-- client secret was set at connection_set_at, unless the connection has
-- changed since. client_id is NULL when the worker doesn't know the sign-in
-- client ID.
UPDATE entra_tenants
SET sign_in_approval = @status,
    sign_in_approval_client_id = sqlc.narg(client_id)::uuid,
    sign_in_approval_checked_at = sqlc.arg(checked_at)::timestamptz
WHERE tenant_id = @tenant_id AND client_secret_set_at = @connection_set_at;

-- name: RecordPasswordLifetime :exec
UPDATE entra_tenants
SET password_lifetime_status = @status,
    password_max_lifetime = @max_lifetime,
    password_lifetime_days = @days
WHERE tenant_id = @tenant_id AND client_secret_set_at = @connection_set_at;

-- name: ListEntraTenantsDueForSync :many
-- The Entra tenants whose last sync finished at least their
-- Organization's sync interval ago, or that have never synced.
SELECT entra_tenants.tenant_id
FROM entra_tenants
JOIN organizations ON organizations.id = entra_tenants.organization_id
WHERE entra_tenants.last_sync_finished_at IS NULL
   OR entra_tenants.last_sync_finished_at <= now() - make_interval(secs => organizations.sync_interval_seconds)
ORDER BY entra_tenants.last_sync_finished_at NULLS FIRST, entra_tenants.tenant_id;

-- name: ListEntraTenantSyncTimes :many
-- For the sync lag metric.
SELECT tenant_id, created_at, last_sync_succeeded_at FROM entra_tenants;

-- name: GetEntraTenantForSync :one
SELECT tenant_id, organization_id, client_id, client_secret_key_version, client_secret_ciphertext,
    client_secret_set_at, delta_link, last_full_sync_at, write_mode_checked_at, owners_refreshed_at
FROM entra_tenants
WHERE tenant_id = @tenant_id;

-- name: RecordSyncStarted :exec
UPDATE entra_tenants SET last_sync_started_at = now() WHERE tenant_id = @tenant_id;

-- name: RecordSyncSucceeded :execrows
-- Records a sync through the connection whose client secret was set at
-- connection_set_at. If the connection changed while it ran, nothing
-- changes, so the next sync starts afresh with the new connection.
-- started_at, when the sync started by the syncer's clock, dates the full
-- sync and the owners refresh, since that clock decides when each is due.
UPDATE entra_tenants
SET delta_link = @delta_link,
    last_sync_finished_at = now(),
    last_sync_succeeded_at = now(),
    -- After failing for 10 minutes or more (vaulthealth.RetryAfterFailure),
    -- as only that says something of its vaults. The epoch, rather than NULL,
    -- says that this Lookout, which keeps it, has synced.
    sync_working_since = CASE WHEN sync_failing_from <= now() - interval '10 minutes' THEN clock_timestamp() ELSE coalesce(sync_working_since, 'epoch') END,
    sync_failing_from = NULL,
    last_full_sync_at = CASE WHEN sqlc.arg(full_sync)::boolean THEN sqlc.arg(started_at)::timestamptz ELSE last_full_sync_at END,
    owners_refreshed_at = CASE WHEN sqlc.arg(owners_refreshed)::boolean THEN sqlc.arg(started_at)::timestamptz ELSE owners_refreshed_at END,
    last_sync_error = NULL,
    last_sync_error_at = NULL,
    -- The sync reached Entra, so its client secret decrypted.
    client_secret_unreadable_at = NULL,
    client_secret_unreadable_reason = NULL
WHERE tenant_id = @tenant_id AND client_secret_set_at = @connection_set_at;

-- name: RecordSyncFailed :exec
-- Records a failed sync. If the delta link has expired, forget it, so the
-- next sync is a full sync.
UPDATE entra_tenants
SET last_sync_finished_at = now(),
    last_sync_error = @error,
    last_sync_error_at = now(),
    sync_failing_from = coalesce(sync_failing_from, now()),
    delta_link = CASE WHEN @forget_delta_link::boolean THEN NULL ELSE delta_link END
WHERE tenant_id = @tenant_id;

-- name: ListEntraConnectionSecrets :many
-- Every Entra connection's sealed client secret, for the worker to check
-- it decrypts, and reseal it under the current master key, as it starts.
SELECT tenant_id, organization_id, display_name, client_secret_key_version, client_secret_ciphertext,
    client_secret_unreadable_at
FROM entra_tenants
ORDER BY tenant_id;

-- name: MarkEntraConnectionUnreadable :execrows
-- Marks the Entra connection's client secret as one Lookout can't decrypt,
-- with what to do, unless it has changed since it was read.
UPDATE entra_tenants
SET client_secret_unreadable_at = coalesce(client_secret_unreadable_at, now()),
    client_secret_unreadable_reason = sqlc.arg(reason)::text
WHERE tenant_id = sqlc.arg(tenant_id)::uuid
  AND client_secret_key_version = sqlc.arg(key_version)::integer
  AND client_secret_ciphertext = sqlc.arg(ciphertext)::bytea;

-- name: ClearEntraConnectionUnreadable :execrows
-- Clears the mark once the Entra connection's client secret decrypts again.
UPDATE entra_tenants
SET client_secret_unreadable_at = NULL, client_secret_unreadable_reason = NULL
WHERE tenant_id = sqlc.arg(tenant_id)::uuid
  AND client_secret_key_version = sqlc.arg(key_version)::integer
  AND client_secret_ciphertext = sqlc.arg(ciphertext)::bytea;

-- name: ResealEntraConnectionSecret :execrows
-- Replaces a sealed client secret with the same value sealed under the
-- current master key, unless it has changed since it was read. It leaves
-- client_secret_set_at alone: the connection itself is unchanged.
UPDATE entra_tenants
SET client_secret_key_version = sqlc.arg(new_version)::integer,
    client_secret_ciphertext = sqlc.arg(new_ciphertext)::bytea
WHERE tenant_id = sqlc.arg(tenant_id)::uuid
  AND client_secret_key_version = sqlc.arg(old_version)::integer
  AND client_secret_ciphertext = sqlc.arg(old_ciphertext)::bytea;
