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
-- Locks the Entra tenant against everything, a sync's write to the mirror
-- included (LockEntraTenantForSync): its removal, and a change of its
-- connection's client ID, which writes the old connection's app
-- registration, a row the sync may hold.
SELECT * FROM entra_tenants
WHERE organization_id = @organization_id AND tenant_id = @tenant_id
FOR UPDATE;

-- name: GetEntraTenantForNoKeyUpdate :one
-- Locks the Entra tenant for a change that leaves its key alone and writes
-- nothing a sync holds, such as its display name, its client secret or its
-- self-rotation setting. It doesn't wait for a sync's write to the mirror,
-- which holds the tenant for key share and can take longer than the API
-- answers within; the sync waits for it to record what it found.
SELECT * FROM entra_tenants
WHERE organization_id = @organization_id AND tenant_id = @tenant_id
FOR NO KEY UPDATE;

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
-- at once, is a full sync, which tries a delta query again even if the Entra
-- tenant had a list sync.
UPDATE entra_tenants
SET client_id = @client_id,
    client_secret_key_version = @client_secret_key_version,
    client_secret_ciphertext = @client_secret_ciphertext,
    client_secret_set_at = now(),
    client_secret_unreadable_at = NULL,
    client_secret_unreadable_reason = NULL,
    updated_at = now(),
    write_mode = NULL,
    write_insufficient_since = NULL,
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
    sync_mode = 'delta',
    sync_mode_changed_at = CASE WHEN sync_mode = 'list' THEN now() ELSE sync_mode_changed_at END,
    last_sync_finished_at = NULL,
    last_sync_error = NULL,
    last_sync_error_at = NULL,
    -- What its syncs and Key Vault token checks found says nothing of the new
    -- one, which is checked again at once. What Organization admins were
    -- emailed stays: the next sync that passes, or check, says it works again.
    last_sync_problem = NULL,
    first_sync_failure_at = NULL,
    sync_failures = 0,
    sync_failing_since = NULL,
    key_vault_checked_at = NULL,
    key_vault_problem = NULL,
    key_vault_first_failure_at = NULL,
    key_vault_failing_since = NULL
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
-- caller's clock, which also decides when to check again. insufficient says
-- that it's Insufficient, which is part of the connection's health (package
-- vaulthealth), since the first check in a row that found it, by the database's
-- clock.
UPDATE entra_tenants
SET write_mode = @write_mode,
    write_insufficient_since = CASE WHEN @insufficient::boolean THEN coalesce(write_insufficient_since, now()) END,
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
-- Organization's sync interval ago, or that have never synced. One with a
-- list sync is due its Organization's list sync interval after its last,
-- whatever its Organization's sync interval.
SELECT entra_tenants.tenant_id
FROM entra_tenants
JOIN organizations ON organizations.id = entra_tenants.organization_id
WHERE entra_tenants.last_sync_finished_at IS NULL
   OR entra_tenants.last_sync_finished_at <= now() - make_interval(secs => CASE
        WHEN entra_tenants.sync_mode = 'list' THEN organizations.list_sync_interval_seconds
        ELSE organizations.sync_interval_seconds END)
ORDER BY entra_tenants.last_sync_finished_at NULLS FIRST, entra_tenants.tenant_id;

-- name: ListEntraTenantSyncTimes :many
-- For the sync lag metric.
SELECT tenant_id, created_at, last_sync_succeeded_at FROM entra_tenants;

-- name: GetEntraTenantForSync :one
-- last_sync_finished_at and the sync's health are as the sync starts, which
-- it records what it found after. last_sync_started_at is when the last sync
-- before it started, which a sync stopped as the worker stops puts back.
SELECT t.tenant_id, t.organization_id, t.client_id, t.client_secret_key_version, t.client_secret_ciphertext,
    t.client_secret_set_at, t.delta_link, t.sync_mode, t.sync_mode_changed_at, t.last_full_sync_at, t.write_mode_checked_at, t.owners_refreshed_at,
    t.last_sync_started_at, t.last_sync_finished_at, t.last_sync_problem, t.first_sync_failure_at, t.sync_failures, t.sync_failing_since
FROM entra_tenants t
JOIN organizations o ON o.id = t.organization_id
WHERE t.tenant_id = @tenant_id;

-- name: RecordSyncStarted :one
-- Records that a sync started, and returns when, by the database's clock,
-- which dates the client secrets the mirror gains while it runs.
UPDATE entra_tenants SET last_sync_started_at = now() WHERE tenant_id = @tenant_id
RETURNING last_sync_started_at::timestamptz;

-- name: RecordSyncStopped :exec
-- Records that the sync that started at started_at was stopped as the worker
-- stopped, which says nothing of the sync or the connection: it's as if it had
-- never started, so the Entra tenant is still due, and shows what it showed
-- before, with its last sync's start put back to previous_started_at. Unless
-- another sync has started since. It does end the run of failed syncs, as a
-- check that finds Write mode Insufficient does (RecordSyncFailed's
-- keep_health): what failed before it and after are no outage of three in a
-- row, and the time the worker was stopped isn't counted towards the 10
-- minutes. Once they're failing, since when they failed stays.
UPDATE entra_tenants
SET last_sync_started_at = sqlc.narg(previous_started_at)::timestamptz,
    first_sync_failure_at = CASE WHEN sync_failing_since IS NULL THEN NULL ELSE first_sync_failure_at END,
    sync_failures = 0
WHERE tenant_id = @tenant_id AND last_sync_started_at = sqlc.arg(started_at)::timestamptz;

-- name: LockEntraTenantForSync :one
-- The first lock a sync's write to the mirror takes: the Entra tenant, for
-- key share, so that it can't be removed meanwhile. Removing an Entra tenant
-- locks the Organization, then the tenant, then cascades down to its app
-- registrations; a sync that locked an app registration first could
-- deadlock with it. No row means the Entra tenant is gone.
-- organization_id is the one the sync read: a tenant removed and registered
-- again meanwhile is gone too.
SELECT tenant_id FROM entra_tenants
WHERE tenant_id = @tenant_id AND organization_id = @organization_id
FOR KEY SHARE;

-- name: RecordSyncSucceeded :one
-- Records a sync through the connection whose client secret was set at
-- connection_set_at. If the connection changed while it ran, nothing
-- changes, so the next sync starts afresh with the new connection, and no row
-- is returned.
-- started_at, when the sync started by the syncer's clock, dates the full
-- sync and the owners refresh, since that clock decides when each is due.
-- A sync that passes clears its health (package vaulthealth). It returns what
-- decides whether Organization admins are due an email about the connection's
-- health, and what the last sync had found, if it failed, which says why it was
-- failing. sync_mode is how it synced, delta or list, and it returns the mode
-- before and after, so the sync that first finds the tenant has no delta
-- queries says so once. A list sync has no delta link. read_mode_changed_at
-- is the sync_mode_changed_at the sync read as it began: if the mode has
-- changed since, as Test the connection switches a tenant back to delta, the
-- mode the sync chose from a stale read, and its delta link, don't overwrite
-- it.
UPDATE entra_tenants t
SET delta_link = CASE WHEN t.sync_mode_changed_at IS DISTINCT FROM sqlc.narg(read_mode_changed_at)::timestamptz THEN t.delta_link ELSE sqlc.narg(delta_link) END,
    sync_mode = CASE WHEN t.sync_mode_changed_at IS DISTINCT FROM sqlc.narg(read_mode_changed_at)::timestamptz THEN t.sync_mode ELSE @sync_mode END,
    sync_mode_changed_at = CASE
        WHEN t.sync_mode_changed_at IS DISTINCT FROM sqlc.narg(read_mode_changed_at)::timestamptz THEN t.sync_mode_changed_at
        WHEN t.sync_mode <> @sync_mode THEN now()
        ELSE t.sync_mode_changed_at END,
    last_sync_finished_at = now(),
    last_sync_succeeded_at = now(),
    last_full_sync_at = CASE WHEN sqlc.arg(full_sync)::boolean THEN sqlc.arg(started_at)::timestamptz ELSE t.last_full_sync_at END,
    owners_refreshed_at = CASE WHEN sqlc.arg(owners_refreshed)::boolean THEN sqlc.arg(started_at)::timestamptz ELSE t.owners_refreshed_at END,
    last_sync_error = NULL,
    last_sync_error_at = NULL,
    last_sync_problem = NULL,
    first_sync_failure_at = NULL,
    sync_failures = 0,
    sync_failing_since = NULL,
    -- The sync reached Entra, so its client secret decrypted.
    client_secret_unreadable_at = NULL,
    client_secret_unreadable_reason = NULL
FROM (SELECT o.tenant_id, o.last_sync_problem, o.first_sync_failure_at, o.sync_failing_since, o.sync_mode FROM entra_tenants o WHERE o.tenant_id = @tenant_id) old
WHERE t.tenant_id = @tenant_id AND old.tenant_id = t.tenant_id AND t.client_secret_set_at = @connection_set_at
RETURNING t.organization_id, old.last_sync_problem AS was_problem, old.first_sync_failure_at AS was_first_failure_at,
    old.sync_failing_since AS was_failing_since,
    t.key_vault_checked_at, t.key_vault_problem, t.key_vault_first_failure_at, t.key_vault_failing_since,
    t.write_insufficient_since, t.notified_failing_since, old.sync_mode AS was_sync_mode, t.sync_mode, t.display_name;

-- name: SwitchEntraTenantToDeltaSync :one
-- Switches an Entra tenant that has list syncs back to delta queries, as Test
-- the connection does once Microsoft Graph answers one, through the connection
-- whose client secret was set at connection_set_at. Its next sync is a full
-- sync from a delta query. No row if it has no list syncs, or its connection
-- changed meanwhile.
UPDATE entra_tenants
SET sync_mode = 'delta', delta_link = NULL, sync_mode_changed_at = now()
WHERE organization_id = @organization_id AND tenant_id = @tenant_id
  AND sync_mode = 'list' AND client_secret_set_at = @connection_set_at
RETURNING display_name;

-- name: RecordSyncFailed :one
-- Records a failed sync at failed_at, the database's clock (GetClock). If the
-- delta link has expired, forget it, so the next sync is a full sync. The
-- sync's health (package vaulthealth) is what the syncer worked out from what
-- it read as the sync started (GetEntraTenantForSync): it's stored only if the
-- connection is the one the sync used, and no other sync finished meanwhile.
-- It returns what decides whether Organization admins are due an email about
-- the connection's health. With keep_health, as for a sync stopped by a check of
-- its permissions, which that part of its health is, its syncs' is left as it
-- was. sync_mode is the mode the sync ran in: 'list' for one that fell back to
-- a list sync, as Graph refused a delta query, which is recorded though the
-- list sync failed, so the tenant says it has list syncs from then on. As in
-- RecordSyncSucceeded, a mode that changed since read_mode_changed_at, or a
-- connection that changed, which sets it back to delta, stands. It returns
-- the mode before and after, so the sync that first finds the tenant has no
-- delta queries says so once.
UPDATE entra_tenants t
SET last_sync_finished_at = now(),
    last_sync_error = @error,
    last_sync_error_at = sqlc.arg(failed_at)::timestamptz,
    delta_link = CASE WHEN @forget_delta_link::boolean THEN NULL ELSE t.delta_link END,
    last_sync_problem = CASE WHEN NOT @keep_health::boolean AND t.client_secret_set_at = @connection_set_at AND t.last_sync_finished_at IS NOT DISTINCT FROM sqlc.narg(finished_at)::timestamptz
        THEN sqlc.narg(problem)::text ELSE t.last_sync_problem END,
    -- A sync that keep_health is for counts no failure, and starts the count
    -- again: what failed before it and after are no outage of three in a row
    -- (vaulthealth.NextOfSync). Until the syncs are failing, it starts the run
    -- again too, as RecordSyncStopped does; once they are, since when they
    -- failed stays.
    first_sync_failure_at = CASE WHEN @keep_health::boolean AND t.sync_failing_since IS NULL THEN NULL
        WHEN NOT @keep_health::boolean AND t.client_secret_set_at = @connection_set_at AND t.last_sync_finished_at IS NOT DISTINCT FROM sqlc.narg(finished_at)::timestamptz
        THEN sqlc.narg(first_failure_at)::timestamptz ELSE t.first_sync_failure_at END,
    sync_failures = CASE WHEN @keep_health::boolean THEN 0
        WHEN t.client_secret_set_at = @connection_set_at AND t.last_sync_finished_at IS NOT DISTINCT FROM sqlc.narg(finished_at)::timestamptz
        THEN sqlc.arg(failures)::integer ELSE t.sync_failures END,
    sync_failing_since = CASE WHEN NOT @keep_health::boolean AND t.client_secret_set_at = @connection_set_at AND t.last_sync_finished_at IS NOT DISTINCT FROM sqlc.narg(finished_at)::timestamptz
        THEN sqlc.narg(failing_since)::timestamptz ELSE t.sync_failing_since END,
    sync_mode = CASE WHEN t.client_secret_set_at = @connection_set_at AND t.sync_mode_changed_at IS NOT DISTINCT FROM sqlc.narg(read_mode_changed_at)::timestamptz
        THEN @sync_mode::text ELSE t.sync_mode END,
    sync_mode_changed_at = CASE WHEN t.client_secret_set_at = @connection_set_at AND t.sync_mode_changed_at IS NOT DISTINCT FROM sqlc.narg(read_mode_changed_at)::timestamptz
        AND t.sync_mode <> @sync_mode::text THEN now() ELSE t.sync_mode_changed_at END
FROM (SELECT o.sync_mode AS was_sync_mode FROM entra_tenants o WHERE o.tenant_id = @tenant_id) old
WHERE t.tenant_id = @tenant_id
RETURNING t.organization_id, t.sync_failing_since, t.write_insufficient_since, t.key_vault_failing_since, t.notified_failing_since, t.recovered_notified_at,
    old.was_sync_mode, t.sync_mode, t.display_name;

-- name: GetEntraConnectionHealth :one
-- What an email about an Entra connection's health says, and what decides
-- whether one is due, with the tenant locked (LockEntraConnection): whether
-- vaults are reached with it, so that its Key Vault token is part of its
-- health, and its Organization's name.
SELECT o.name AS organization_name, o.slug AS organization_slug,
    (EXISTS (SELECT 1 FROM registered_vaults v WHERE v.organization_id = @organization_id AND v.entra_tenant_id = @tenant_id::uuid)
        OR EXISTS (SELECT 1 FROM rotation_bindings b WHERE b.organization_id = @organization_id AND b.vault_entra_tenant_id = @tenant_id::uuid)
        OR EXISTS (SELECT 1 FROM app_registrations a
            JOIN rotation_bindings b ON b.app_registration_id = a.id AND b.organization_id = a.organization_id
            WHERE a.organization_id = @organization_id AND a.entra_tenant_id = @tenant_id::uuid
              AND b.registered_vault_id IS NULL AND b.vault_entra_tenant_id IS NULL AND b.vault_key_vault_connection_id IS NULL))::boolean AS reaches_vaults
FROM organizations o
WHERE o.id = @organization_id;

-- name: SetEntraConnectionEmailed :exec
-- As SetRegisteredVaultEmailed, with what it was found failing for, and when the
-- email that it's failing was recorded.
UPDATE entra_tenants SET
    notified_failing_since = sqlc.narg(notified_failing_since)::timestamptz,
    recovered_notified_at = sqlc.narg(recovered_notified_at)::timestamptz,
    notified_problem = sqlc.narg(notified_problem)::text,
    failing_notified_at = sqlc.narg(failing_notified_at)::timestamptz
WHERE organization_id = @organization_id AND tenant_id = @tenant_id;

-- name: ClearEntraKeyVaultHealth :exec
-- Forgets what the checks of an Entra connection's Key Vault token found, once
-- no vault is reached with it: its token is no part of its health then.
UPDATE entra_tenants SET
    key_vault_checked_at = NULL, key_vault_problem = NULL, key_vault_first_failure_at = NULL, key_vault_failing_since = NULL
WHERE organization_id = @organization_id AND tenant_id = @tenant_id;

-- name: RecordEntraKeyVaultCheck :exec
-- Stores what a check of the Entra connection's Key Vault token found, at
-- checked_at (GetClock), as RecordKeyVaultConnectionCheck.
UPDATE entra_tenants SET
    key_vault_checked_at = @checked_at::timestamptz, key_vault_problem = sqlc.narg(problem)::text,
    key_vault_first_failure_at = sqlc.narg(first_failure_at)::timestamptz, key_vault_failing_since = sqlc.narg(failing_since)::timestamptz
WHERE organization_id = @organization_id AND tenant_id = @tenant_id;

-- name: ListEntraConnectionsDueKeyVaultCheck :many
-- The Entra connections, of every Organization, whose Key Vault token is due a
-- check at now, or only the one of this Entra tenant, as
-- ListKeyVaultConnectionsDueCheck: those that vaults are reached with,
-- Registered or unregistered, and those whose last check failed, until one
-- passes. One whose client secret is new, or the worker found it can't read, or
-- that Organization admins were emailed is failing since it was last checked, is
-- due at once: it's working again only once it's checked.
SELECT t.tenant_id
FROM entra_tenants t
WHERE (sqlc.narg(tenant_id)::uuid IS NULL OR t.tenant_id = sqlc.narg(tenant_id)::uuid)
  AND (t.key_vault_problem IS NOT NULL
    -- As GetEntraConnectionHealth's reaches_vaults.
    OR EXISTS (SELECT 1 FROM registered_vaults v WHERE v.organization_id = t.organization_id AND v.entra_tenant_id = t.tenant_id)
    OR EXISTS (SELECT 1 FROM rotation_bindings b WHERE b.organization_id = t.organization_id AND b.vault_entra_tenant_id = t.tenant_id)
    OR EXISTS (SELECT 1 FROM app_registrations a
        JOIN rotation_bindings b ON b.app_registration_id = a.id AND b.organization_id = a.organization_id
        WHERE a.organization_id = t.organization_id AND a.entra_tenant_id = t.tenant_id
          AND b.registered_vault_id IS NULL AND b.vault_entra_tenant_id IS NULL AND b.vault_key_vault_connection_id IS NULL))
  AND (t.key_vault_checked_at IS NULL
    OR t.key_vault_checked_at < t.client_secret_set_at
    OR t.key_vault_checked_at < t.client_secret_unreadable_at
    OR t.key_vault_checked_at < t.failing_notified_at
    OR t.key_vault_checked_at <= sqlc.arg(now)::timestamptz - make_interval(secs => CASE
        WHEN t.key_vault_problem IS NULL THEN sqlc.arg(check_every_secs)::double precision
        WHEN t.key_vault_failing_since IS NULL THEN sqlc.arg(retry_secs)::double precision
        ELSE sqlc.arg(recheck_failing_secs)::double precision END)
    OR (t.key_vault_problem IS NOT NULL AND t.key_vault_failing_since IS NULL
        AND t.key_vault_first_failure_at <= sqlc.arg(now)::timestamptz - make_interval(secs => sqlc.arg(retry_secs)::double precision)
        AND t.key_vault_checked_at < t.key_vault_first_failure_at + make_interval(secs => sqlc.arg(retry_secs)::double precision))
    OR (t.key_vault_problem = 'invalid_secret'
        AND t.key_vault_checked_at < t.client_secret_set_at + make_interval(secs => sqlc.arg(just_saved_secs)::double precision)
        AND t.client_secret_set_at <= sqlc.arg(now)::timestamptz - make_interval(secs => sqlc.arg(just_saved_secs)::double precision)))
ORDER BY t.key_vault_checked_at NULLS FIRST, t.tenant_id
LIMIT sqlc.arg(max_rows);

-- name: CountRotationsUsingEntraConnection :one
-- The Rotation bindings that use an Entra tenant's Entra connection, counted:
-- those of its app registrations, whose client secrets Lookout creates with
-- it, and those whose vault it reaches, Registered or unregistered (of which
-- vault_bindings counts both, and unregistered the second); and when the first
-- of them, and of those on its vaults, is due to rotate, as
-- CountRotationsReaching, or the zero time if none is.
WITH b AS (
    SELECT b.paused_at, b.broken_at, b.rotation_threshold_days, c.end_at,
        a.entra_tenant_id = @tenant_id::uuid AS in_tenant,
        coalesce(v.entra_tenant_id = @tenant_id::uuid, false) AS on_vault,
        (b.registered_vault_id IS NULL AND b.vault_key_vault_connection_id IS NULL
            AND coalesce(b.vault_entra_tenant_id, a.entra_tenant_id) = @tenant_id::uuid) AS on_unregistered
    FROM rotation_bindings b
    JOIN app_registrations a ON a.id = b.app_registration_id AND a.organization_id = b.organization_id
    LEFT JOIN registered_vaults v ON v.id = b.registered_vault_id AND v.organization_id = b.organization_id
    LEFT JOIN binding_client_secrets c ON c.binding_id = b.id AND c.role = 'current'
    WHERE b.organization_id = @organization_id
), due AS (
    SELECT b.*, b.end_at - make_interval(hours => 24 * CASE WHEN d.rotation_threshold_locked THEN d.rotation_threshold_days
            ELSE coalesce(b.rotation_threshold_days, d.rotation_threshold_days, sqlc.arg(builtin_threshold_days)::integer) END) AS rotate_at,
        b.paused_at IS NULL AND b.broken_at IS NULL AS rotates
    FROM b
    LEFT JOIN organization_defaults d ON d.organization_id = @organization_id
    WHERE b.in_tenant OR b.on_vault OR b.on_unregistered
)
SELECT count(*)::bigint AS bindings,
    count(*) FILTER (WHERE on_vault OR on_unregistered)::bigint AS vault_bindings,
    count(*) FILTER (WHERE on_unregistered)::bigint AS unregistered,
    coalesce(min(rotate_at) FILTER (WHERE rotates), '0001-01-01 00:00:00+00')::timestamptz AS next_rotation_at,
    coalesce(min(rotate_at) FILTER (WHERE rotates AND (on_vault OR on_unregistered)), '0001-01-01 00:00:00+00')::timestamptz AS vault_next_rotation_at
FROM due;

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
