-- Self-rotation of connection client secrets (package selfrotation). The
-- worker's queries take a row's ID; the API's take the Organization's.

-- name: EnsureSelfRotations :execrows
-- Creates the self-rotation row of every connection that has none. A Key
-- Vault connection's locks its Organization first, then the connection, as
-- everything does, so one that's being removed is waited for and left out,
-- rather than failing the rest.
WITH entra AS (
    INSERT INTO connection_self_rotations (organization_id, connection, entra_tenant_id)
    SELECT t.organization_id, 'entra', t.tenant_id
    FROM entra_tenants t
    WHERE NOT EXISTS (
        SELECT 1 FROM connection_self_rotations s WHERE s.connection = 'entra' AND s.entra_tenant_id = t.tenant_id
    )
    ON CONFLICT DO NOTHING
    RETURNING id
), key_vault AS (
    INSERT INTO connection_self_rotations (organization_id, connection, key_vault_connection_id, client_secret_saved_at)
    SELECT k.organization_id, 'key_vault', k.id, k.client_secret_set_at
    FROM organizations o
    JOIN key_vault_connections k ON k.organization_id = o.id
    WHERE NOT EXISTS (
        SELECT 1 FROM connection_self_rotations s WHERE s.connection = 'key_vault' AND s.key_vault_connection_id = k.id
    )
    FOR KEY SHARE OF o, k
    ON CONFLICT DO NOTHING
    RETURNING id
)
INSERT INTO connection_self_rotations (organization_id, connection, mail_organization_id)
SELECT m.organization_id, 'mail', m.organization_id
FROM mail_connections m
WHERE NOT EXISTS (
    SELECT 1 FROM connection_self_rotations s WHERE s.connection = 'mail' AND s.mail_organization_id = m.organization_id
)
ON CONFLICT DO NOTHING;

-- name: EnsureEntraSelfRotation :one
-- The Entra connection's self-rotation row, created if it has none.
WITH created AS (
    INSERT INTO connection_self_rotations (organization_id, connection, entra_tenant_id)
    SELECT t.organization_id, 'entra', t.tenant_id
    FROM entra_tenants t
    WHERE t.organization_id = @organization_id AND t.tenant_id = @tenant_id
    ON CONFLICT DO NOTHING
    RETURNING id
)
SELECT id FROM created
UNION ALL
SELECT s.id FROM connection_self_rotations s
WHERE s.connection = 'entra' AND s.entra_tenant_id = @tenant_id AND s.organization_id = @organization_id
LIMIT 1;

-- name: EnsureMailSelfRotation :one
-- The Mail connection's self-rotation row, created if it has none.
WITH created AS (
    INSERT INTO connection_self_rotations (organization_id, connection, mail_organization_id)
    SELECT m.organization_id, 'mail', m.organization_id
    FROM mail_connections m
    WHERE m.organization_id = @organization_id
    ON CONFLICT DO NOTHING
    RETURNING id
)
SELECT id FROM created
UNION ALL
SELECT s.id FROM connection_self_rotations s
WHERE s.connection = 'mail' AND s.mail_organization_id = @organization_id
LIMIT 1;

-- name: EnsureKeyVaultSelfRotation :one
-- The Key Vault connection's self-rotation row, created if it has none.
WITH created AS (
    INSERT INTO connection_self_rotations (organization_id, connection, key_vault_connection_id, client_secret_saved_at)
    SELECT k.organization_id, 'key_vault', k.id, k.client_secret_set_at
    FROM key_vault_connections k
    WHERE k.organization_id = @organization_id AND k.id = @key_vault_connection_id
    ON CONFLICT DO NOTHING
    RETURNING id
)
SELECT id FROM created
UNION ALL
SELECT s.id FROM connection_self_rotations s
WHERE s.connection = 'key_vault' AND s.key_vault_connection_id = @key_vault_connection_id AND s.organization_id = @organization_id
LIMIT 1;

-- name: ListSelfRotationsDue :many
-- The self-rotations the worker should look at now: never looked at, not
-- for check_every_secs, or with a rotation left pending.
SELECT id FROM connection_self_rotations
WHERE last_checked_at IS NULL
   OR last_checked_at <= now() - make_interval(secs => @check_every_secs::integer)
   OR (pending_key_id IS NOT NULL AND (started_at IS NULL OR started_at <= now() - make_interval(secs => @lease_secs::integer)))
ORDER BY last_checked_at NULLS FIRST, id;

-- name: GetSelfRotation :one
SELECT * FROM connection_self_rotations WHERE id = @id;

-- name: LockSelfRotation :one
-- A self-rotation, locked, and whether a rotation holds an unexpired lease
-- on it.
SELECT sqlc.embed(s),
    (s.lease IS NOT NULL AND s.started_at > now() - make_interval(secs => @lease_secs::integer))::boolean AS lease_active
FROM connection_self_rotations s
WHERE s.id = @id
FOR UPDATE OF s;

-- name: GetEntraSelfRotation :one
SELECT * FROM connection_self_rotations
WHERE connection = 'entra' AND organization_id = @organization_id AND entra_tenant_id = @tenant_id;

-- name: GetMailSelfRotation :one
SELECT * FROM connection_self_rotations
WHERE connection = 'mail' AND organization_id = @organization_id;

-- name: GetKeyVaultSelfRotation :one
SELECT * FROM connection_self_rotations
WHERE connection = 'key_vault' AND organization_id = @organization_id AND key_vault_connection_id = @key_vault_connection_id::uuid;

-- name: ListSelfRotationsOfOrganization :many
SELECT * FROM connection_self_rotations WHERE organization_id = @organization_id;

-- name: ListSupersededConnectionSecrets :many
-- The client secrets self-rotations replaced, for the Organization's
-- self-rotations, soonest to expire first.
SELECT c.* FROM connection_superseded_client_secrets c
JOIN connection_self_rotations s ON s.id = c.self_rotation_id
WHERE s.organization_id = @organization_id
ORDER BY c.end_at NULLS LAST, c.key_id;

-- name: ListSupersededConnectionSecretsOf :many
SELECT * FROM connection_superseded_client_secrets
WHERE self_rotation_id = @self_rotation_id
ORDER BY end_at NULLS LAST, key_id;

-- name: SetSelfRotationEnabled :one
-- Turns self-rotation on or off. The worker looks at it again at once. Turning
-- it off deletes the previous client secret.
WITH forgotten AS (
    DELETE FROM connection_previous_client_secrets p WHERE p.self_rotation_id = @id AND NOT @enabled::boolean
)
UPDATE connection_self_rotations
SET enabled = @enabled::boolean, last_checked_at = NULL, updated_at = now()
WHERE id = @id
RETURNING *;

-- name: ResetEntraSelfRotation :exec
-- An Organization admin entered a new client secret for the Entra
-- connection: what Lookout knew about the old one no longer holds, and the
-- previous one is deleted.
WITH forgotten AS (
    DELETE FROM connection_previous_client_secrets p USING connection_self_rotations o
    WHERE o.id = p.self_rotation_id AND o.connection = 'entra' AND o.entra_tenant_id = @tenant_id::uuid
)
UPDATE connection_self_rotations
SET generation = generation + 1,
    key_id = NULL, end_at = NULL, expiry_status = 'unchecked', expiry_unknown_notified_at = NULL, expiry_unsure_since = NULL, expiry_unseen_by_outage = false,
    expiry_warned_offset = NULL, blocked = NULL,
    pending_key_id = NULL, pending_end_at = NULL, pending_key_version = NULL, pending_ciphertext = NULL,
    consecutive_failures = 0, failing_since = NULL, last_error = NULL, last_checked_at = NULL, updated_at = now()
WHERE connection = 'entra' AND entra_tenant_id = @tenant_id::uuid;

-- name: ResetMailSelfRotation :exec
-- An Organization admin changed the Mail connection's app registration or
-- entered a new client secret: what Lookout knew about the old one no
-- longer holds, and the previous one is deleted.
WITH forgotten AS (
    DELETE FROM connection_previous_client_secrets p USING connection_self_rotations o
    WHERE o.id = p.self_rotation_id AND o.connection = 'mail' AND o.mail_organization_id = @organization_id::uuid
)
UPDATE connection_self_rotations
SET generation = generation + 1,
    key_id = NULL, end_at = NULL, expiry_status = 'unchecked', expiry_unknown_notified_at = NULL, expiry_unsure_since = NULL, expiry_unseen_by_outage = false,
    expiry_warned_offset = NULL, blocked = NULL,
    pending_key_id = NULL, pending_end_at = NULL, pending_key_version = NULL, pending_ciphertext = NULL,
    consecutive_failures = 0, failing_since = NULL, last_error = NULL, last_checked_at = NULL, updated_at = now()
WHERE connection = 'mail' AND mail_organization_id = @organization_id::uuid;

-- name: ResetKeyVaultSelfRotation :exec
-- An Organization admin entered a new client secret for the Key Vault
-- connection: what Lookout knew about the old one no longer holds, and the
-- previous one is deleted. Call it once it's saved.
WITH forgotten AS (
    DELETE FROM connection_previous_client_secrets p USING connection_self_rotations o
    WHERE o.id = p.self_rotation_id AND o.connection = 'key_vault' AND o.organization_id = @organization_id
      AND o.key_vault_connection_id = @key_vault_connection_id::uuid
)
UPDATE connection_self_rotations s
SET generation = s.generation + 1,
    client_secret_saved_at = (SELECT k.client_secret_set_at FROM key_vault_connections k WHERE k.id = s.key_vault_connection_id),
    key_id = NULL, end_at = NULL, expiry_status = 'unchecked', expiry_unknown_notified_at = NULL, expiry_unsure_since = NULL, expiry_unseen_by_outage = false,
    expiry_warned_offset = NULL, blocked = NULL,
    pending_key_id = NULL, pending_end_at = NULL, pending_key_version = NULL, pending_ciphertext = NULL,
    consecutive_failures = 0, failing_since = NULL, last_error = NULL, last_checked_at = NULL, updated_at = now()
WHERE s.connection = 'key_vault' AND s.organization_id = @organization_id AND s.key_vault_connection_id = @key_vault_connection_id::uuid;

-- name: RecordSelfRotationCheck :execrows
-- Records what a look at the connection found, unless its client secret
-- changed meanwhile, with when the run of looks that couldn't tell started,
-- if one is going on.
UPDATE connection_self_rotations
SET key_id = @key_id, end_at = @end_at, expiry_status = @expiry_status, blocked = @blocked,
    expiry_unsure_since = sqlc.narg(expiry_unsure_since)::timestamptz, expiry_unseen_by_outage = @expiry_unseen_by_outage,
    last_checked_at = now(), updated_at = now()
WHERE id = @id AND generation = @generation;

-- name: RecordSelfRotationAwaitingSync :execrows
-- Records a look that found the Entra tenant of the connection's app
-- registration not yet through its first sync, so nothing to go on: it's
-- not checked yet, and the scheduler looks again at once, unless the
-- client secret changed meanwhile.
UPDATE connection_self_rotations
SET key_id = NULL, end_at = NULL, expiry_status = 'unchecked', blocked = NULL,
    expiry_unsure_since = NULL, expiry_unseen_by_outage = false,
    last_checked_at = NULL, updated_at = now()
WHERE id = @id AND generation = @generation;

-- name: ListSelfRotationsToLookAtAfterSync :many
-- The self-rotations of the connections whose app registration is in the
-- Entra tenant, that a sync of it may have just changed: those the worker
-- hasn't looked at, or that wait for the Entra tenant's first sync; those
-- it found had no Entra connection, as a Mail connection or Key Vault
-- connection set up before its Entra tenant was registered does; and those
-- whose app registration it didn't mirror at the last look, once the mirror
-- has it.
SELECT s.id FROM connection_self_rotations s
JOIN entra_tenants t ON t.tenant_id = @tenant_id AND t.organization_id = s.organization_id
LEFT JOIN mail_connections m ON s.connection = 'mail' AND m.organization_id = s.mail_organization_id
LEFT JOIN key_vault_connections k ON s.connection = 'key_vault' AND k.id = s.key_vault_connection_id
WHERE (s.entra_tenant_id = t.tenant_id OR m.tenant_id = t.tenant_id OR k.tenant_id = t.tenant_id)
  AND (s.last_checked_at IS NULL
    OR s.blocked = 'no_entra_connection'
    OR (s.blocked = 'not_mirrored' AND EXISTS (
      SELECT 1 FROM app_registrations a
      WHERE a.entra_tenant_id = t.tenant_id
        AND a.app_id = CASE s.connection WHEN 'mail' THEN m.client_id WHEN 'key_vault' THEN k.client_id ELSE t.client_id END
    )))
ORDER BY s.id;

-- name: RecordExpiryUnknownNotified :execrows
-- Records telling Organization admins the expiry is unknown, unless they
-- were told already: ever, or with renotify_secs set, that recently.
UPDATE connection_self_rotations
SET expiry_unknown_notified_at = now()
WHERE id = @id AND generation = @generation
  AND (expiry_unknown_notified_at IS NULL
    OR (sqlc.narg(renotify_secs)::integer IS NOT NULL
      AND expiry_unknown_notified_at <= now() - make_interval(secs => sqlc.narg(renotify_secs)::integer)));

-- name: RecordSelfRotationStuck :execrows
-- Records that a rotation left a client secret pending that Lookout can't
-- finish or remove, once: it counts as failing at once.
UPDATE connection_self_rotations
SET consecutive_failures = consecutive_failures + 1, failing_since = now(), last_error = @last_error,
    last_attempt_at = now(), updated_at = now()
WHERE id = @id AND generation = @generation AND failing_since IS NULL;

-- name: ClearExpiryUnknownNotified :exec
UPDATE connection_self_rotations
SET expiry_unknown_notified_at = NULL
WHERE id = @id AND generation = @generation;

-- name: RecordExpiryWarned :execrows
-- Records an Expiry warning at offset days, unless one at that offset or
-- closer was already sent for the stored client secret.
UPDATE connection_self_rotations
SET expiry_warned_offset = @offset_days::integer
WHERE id = @id AND generation = @generation
  AND (expiry_warned_offset IS NULL OR expiry_warned_offset > @offset_days::integer);

-- name: TakeSelfRotationLease :exec
UPDATE connection_self_rotations
SET lease = @lease, started_at = now(), attempt_name = @attempt_name, attempt_end = @attempt_end,
    last_attempt_at = now(), updated_at = now()
WHERE id = @id;

-- name: StorePendingClientSecret :execrows
-- Keeps a new client secret, sealed, while its rotation checks it works.
UPDATE connection_self_rotations
SET pending_key_id = @key_id, pending_end_at = @end_at,
    pending_key_version = @key_version, pending_ciphertext = @ciphertext, updated_at = now()
WHERE id = @id AND lease = @lease AND generation = @generation;

-- name: ListPendingClientSecretsToReseal :many
-- Pending client secrets sealed with a master key version other than the
-- current one.
SELECT * FROM connection_self_rotations
WHERE pending_key_version IS NOT NULL
  AND pending_key_version <> sqlc.arg(current_version)::integer;

-- name: ResealPendingClientSecret :execrows
-- Replaces a sealed pending client secret with the same value sealed under
-- the current master key, unless it has changed since it was read. It
-- leaves updated_at alone: the self-rotation itself is unchanged.
UPDATE connection_self_rotations
SET pending_key_version = sqlc.arg(new_version)::integer,
    pending_ciphertext = sqlc.arg(new_ciphertext)::bytea
WHERE id = sqlc.arg(id)::uuid
  AND pending_key_id = sqlc.arg(key_id)::uuid
  AND pending_key_version = sqlc.arg(old_version)::integer
  AND pending_ciphertext = sqlc.arg(old_ciphertext)::bytea;

-- name: ClearPendingClientSecret :exec
-- Forgets a new client secret that was removed from Entra again.
UPDATE connection_self_rotations
SET pending_key_id = NULL, pending_end_at = NULL, pending_key_version = NULL, pending_ciphertext = NULL,
    updated_at = now()
WHERE id = @id AND pending_key_id = @key_id;

-- name: RecordSelfRotationFailed :one
-- Records a failed rotation and ends its lease.
UPDATE connection_self_rotations
SET consecutive_failures = consecutive_failures + 1,
    failing_since = CASE WHEN sqlc.arg(failing)::boolean THEN coalesce(failing_since, now()) ELSE failing_since END,
    last_error = @last_error, lease = NULL, started_at = NULL, attempt_name = NULL, attempt_end = NULL,
    updated_at = now()
WHERE id = @id AND lease = @lease
RETURNING *;

-- name: EndSelfRotationLease :exec
-- Ends a lease without recording an outcome: the rotation found the
-- connection had changed under it.
UPDATE connection_self_rotations
SET lease = NULL, started_at = NULL, attempt_name = NULL, attempt_end = NULL, updated_at = now()
WHERE id = @id AND lease = @lease;

-- name: RecordSelfRotationSucceeded :exec
-- Switches the self-rotation to the pending client secret, which is now
-- the stored one, and ends the lease.
UPDATE connection_self_rotations
SET generation = generation + 1,
    key_id = pending_key_id, end_at = pending_end_at, expiry_status = 'known',
    expiry_unknown_notified_at = NULL, expiry_unsure_since = NULL, expiry_unseen_by_outage = false, expiry_warned_offset = NULL,
    pending_key_id = NULL, pending_end_at = NULL, pending_key_version = NULL, pending_ciphertext = NULL,
    lease = NULL, started_at = NULL, attempt_name = NULL, attempt_end = NULL,
    consecutive_failures = 0, failing_since = NULL, last_error = NULL,
    last_rotated_at = now(), updated_at = now()
WHERE id = @id AND lease = @lease;

-- name: SwitchEntraConnectionSecret :execrows
-- Replaces the Entra connection's sealed client secret with the one a
-- self-rotation created. It leaves client_secret_set_at alone: that marks
-- the connection Lookout detected the write mode of, and the app
-- registration and its permissions are unchanged.
UPDATE entra_tenants
SET client_secret_key_version = @key_version, client_secret_ciphertext = @ciphertext,
    client_secret_unreadable_at = NULL, client_secret_unreadable_reason = NULL, updated_at = now()
WHERE tenant_id = @tenant_id AND client_id = @client_id;

-- name: SwitchMailConnectionSecret :execrows
-- Replaces the Mail connection's sealed client secret with the one a
-- self-rotation created.
UPDATE mail_connections
SET client_secret_key_version = @key_version, client_secret_ciphertext = @ciphertext,
    client_secret_unreadable_at = NULL, client_secret_unreadable_reason = NULL
WHERE organization_id = @organization_id AND tenant_id = @tenant_id AND client_id = @client_id;

-- name: SwitchKeyVaultConnectionSecret :execrows
-- Replaces the Key Vault connection's sealed client secret with the one a
-- self-rotation created. It leaves version, client_secret_set_at and
-- updated_at alone: those are an Organization admin's changes, and the
-- connection is the same identity, so a change made meanwhile isn't stale. It
-- changes nothing if an Organization admin has saved a client secret since
-- saved_at, when the one the rotation started from was saved, even through an
-- api that doesn't know self-rotation. The rotation has got a token with it, so
-- it's checked.
UPDATE key_vault_connections
SET client_secret_key_version = @key_version, client_secret_ciphertext = @ciphertext,
    client_secret_unreadable_at = NULL, client_secret_unreadable_reason = NULL,
    last_checked_at = clock_timestamp(), last_check_problem = NULL, first_failure_at = NULL, failing_since = NULL
WHERE organization_id = @organization_id AND id = @id AND client_secret_set_at = @saved_at;

-- name: LockEntraConnection :one
SELECT * FROM entra_tenants WHERE tenant_id = @tenant_id FOR UPDATE;

-- name: GetEntraConnection :one
SELECT * FROM entra_tenants WHERE tenant_id = @tenant_id;

-- name: GetMailConnectionByOrganization :one
SELECT * FROM mail_connections WHERE organization_id = @organization_id;

-- name: GetOrganizationName :one
SELECT name, slug FROM organizations WHERE id = @id;

-- name: FindConnectionAppRegistration :one
-- The mirrored app registration with a client ID in one Entra tenant: a
-- connection's own.
SELECT * FROM app_registration_view
WHERE organization_id = @organization_id AND entra_tenant_id = @tenant_id AND app_id = @client_id
ORDER BY deleted_in_entra_at NULLS FIRST, last_synced_at DESC
LIMIT 1;

-- name: TrackSupersededConnectionSecret :exec
INSERT INTO connection_superseded_client_secrets (self_rotation_id, entra_tenant_id, object_id, key_id, end_at)
VALUES (@self_rotation_id, @entra_tenant_id, @object_id, @key_id, @end_at)
ON CONFLICT (self_rotation_id, key_id) DO NOTHING;

-- name: ForgetSupersededConnectionSecret :execrows
DELETE FROM connection_superseded_client_secrets
WHERE self_rotation_id = @self_rotation_id AND key_id = @key_id;

-- name: DeleteMirroredClientSecretByObject :exec
-- Removes a client secret Lookout deleted in Entra from the mirror at once,
-- and leaves a tombstone of it, as DeleteMirroredClientSecret does, locking the
-- app registration first, as it does.
WITH app AS (
    SELECT a.id FROM app_registrations a WHERE a.entra_tenant_id = @tenant_id AND a.object_id = @object_id FOR KEY SHARE
), dropped AS (
    DELETE FROM client_secrets c USING app WHERE c.app_registration_id = app.id AND c.key_id = @key_id
)
INSERT INTO removed_client_secrets (app_registration_id, key_id)
SELECT app.id, @key_id FROM app
ON CONFLICT (app_registration_id, key_id) DO NOTHING;
