-- Rotation bindings, the client secrets they manage, and app registration
-- defaults. Queries from the API take the Organization's ID; the worker's
-- rotation queries take the binding's ID, which is unique across
-- Organizations. Package bindings changes them under the Organization's
-- lock (tenancy.LockTeam), or, in the worker, under the binding's row
-- lock.

-- name: ListBindingsOf :many
-- An app registration's Rotation bindings, oldest first.
SELECT * FROM rotation_bindings
WHERE organization_id = @organization_id AND app_registration_id = @app_registration_id
ORDER BY created_at, id;

-- name: CountBindingsOf :many
-- How many Rotation bindings each of an Organization's app registrations
-- has, how many are in a state that needs attention, and how many are
-- rotating now, as ListRotationsInProgress says it. One with none has no
-- row.
SELECT b.app_registration_id, count(*)::integer AS total,
    (count(*) FILTER (WHERE b.state = ANY (@attention_states::text[])))::integer AS needing_attention,
    (count(*) FILTER (WHERE b.rotation_attempt_name IS NOT NULL
        AND b.rotation_started_at > now() - make_interval(secs => b.rotation_lease_secs)))::integer AS rotating
FROM rotation_bindings b
WHERE b.organization_id = @organization_id AND b.app_registration_id = ANY (@app_registration_ids::uuid[])
GROUP BY b.app_registration_id;

-- name: GetBinding :one
SELECT * FROM rotation_bindings
WHERE organization_id = @organization_id AND app_registration_id = @app_registration_id AND id = @id;

-- name: GetBindingForUpdate :one
SELECT * FROM rotation_bindings
WHERE organization_id = @organization_id AND app_registration_id = @app_registration_id AND id = @id
FOR NO KEY UPDATE;

-- name: ListBindingClientSecretsOf :many
-- The client secrets some bindings manage, each with Lookout's mirror of
-- it if the mirror has it: current first, then superseded, newest first.
SELECT m.binding_id, m.key_id, m.role, m.end_at, m.added_at, m.superseded_at,
    m.cleanup_requested_at, m.cleanup_attempted_at, m.cleanup_error, m.written, m.interrupted,
    s.id AS client_secret_id, s.display_name, s.hint
FROM binding_client_secrets m
LEFT JOIN client_secrets s ON s.app_registration_id = m.app_registration_id AND s.key_id = m.key_id
WHERE m.binding_id = ANY (@binding_ids::uuid[])
ORDER BY m.binding_id, m.role, m.added_at DESC, m.key_id;

-- name: InsertBinding :one
-- registered_vault_id is the Registered vault with this vault_uri, or NULL
-- for an unregistered vault, reached with the Key Vault connection
-- vault_key_vault_connection_id, the Entra connection of
-- vault_entra_tenant_id, or, if both are NULL, that of the app
-- registration's own Entra tenant.
INSERT INTO rotation_bindings (
    organization_id, app_registration_id, vault_uri, registered_vault_id, vault_entra_tenant_id, vault_key_vault_connection_id, key_vault_secret_name,
    lifetime_days, rotation_threshold_days, heads_up_offset_days, deletion_warning_offset_days, grace_period_days,
    extra_recipients, rotation_requested_at, created_by
) VALUES (
    @organization_id, @app_registration_id, @vault_uri, sqlc.narg(registered_vault_id)::uuid, sqlc.narg(vault_entra_tenant_id)::uuid,
    sqlc.narg(vault_key_vault_connection_id)::uuid, @key_vault_secret_name,
    sqlc.narg(lifetime_days)::integer, sqlc.narg(rotation_threshold_days)::integer,
    sqlc.narg(heads_up_offset_days)::integer, sqlc.narg(deletion_warning_offset_days)::integer,
    sqlc.narg(grace_period_days)::integer,
    @extra_recipients::text[], CASE WHEN @request_rotation::boolean THEN now() END, @created_by
)
RETURNING *;

-- name: UpdateBinding :one
-- A move, to another vault or Key Vault secret name, requests a rotation, and
-- withdraws any request to write without waiting, which was for the vault
-- and name it had. The request is dated when this runs, under the binding's
-- row lock, not when its transaction began: a rotation that took its lease
-- meanwhile read the binding as it was before, and a move dated before its
-- lease would be taken for one it saw (findWritten). A rotation that waited
-- for this lock may count the move as after its lease though it saw it, and
-- so rotate once more than needed.
-- registered_vault_id and the vault's connection are as for InsertBinding.
UPDATE rotation_bindings SET
    vault_uri = @vault_uri,
    registered_vault_id = sqlc.narg(registered_vault_id)::uuid,
    vault_entra_tenant_id = sqlc.narg(vault_entra_tenant_id)::uuid,
    vault_key_vault_connection_id = sqlc.narg(vault_key_vault_connection_id)::uuid,
    key_vault_secret_name = @key_vault_secret_name,
    lifetime_days = sqlc.narg(lifetime_days)::integer,
    rotation_threshold_days = sqlc.narg(rotation_threshold_days)::integer,
    heads_up_offset_days = sqlc.narg(heads_up_offset_days)::integer,
    deletion_warning_offset_days = sqlc.narg(deletion_warning_offset_days)::integer,
    grace_period_days = sqlc.narg(grace_period_days)::integer,
    extra_recipients = @extra_recipients::text[],
    rotation_requested_at = CASE WHEN @request_rotation::boolean THEN clock_timestamp() ELSE rotation_requested_at END,
    -- A new vault or name hasn't been written to yet.
    vault_verified_at = CASE WHEN @request_rotation::boolean THEN NULL ELSE vault_verified_at END,
    rotation_write_now_at = CASE WHEN @request_rotation::boolean THEN NULL ELSE rotation_write_now_at END,
    rotation_write_now_by = CASE WHEN @request_rotation::boolean THEN NULL ELSE rotation_write_now_by END,
    updated_at = now()
WHERE id = @id
RETURNING *;

-- name: RequestRotation :one
-- Asks for a rotation now, as forced rotation does. The request is dated
-- when this runs, under the binding's row lock, as for UpdateBinding: a
-- rotation that took its lease meanwhile read the binding as it was before,
-- and keeps only a request dated after its lease began
-- (RecordRotationSucceeded).
UPDATE rotation_bindings SET rotation_requested_at = clock_timestamp(), updated_at = now()
WHERE id = @id
RETURNING *;

-- name: RequestWriteNow :execrows
-- Asks for the next value written to Key Vault to be written without the
-- propagation wait, unless someone already has. forced is whether it's part
-- of Force rotation with Write now, rather than Write now for a rotation
-- that waits (rotation_write_now_forced): only a forced request is ever for
-- a rotation after the one in progress. With forced, a request that a
-- rotation has gone by already, as it writes, is for that one only: this asks
-- again, for the rotation after it. That holds once the rotation was
-- interrupted and its lease expired: whoever forces with Write now wants it
-- now. So is Write now for the rotation that's writing, which it didn't go
-- by, as it came too late (EndPropagationWait). The request is dated when
-- this runs, under the binding's row lock, as for RequestRotation.
UPDATE rotation_bindings SET rotation_write_now_at = clock_timestamp(), rotation_write_now_by = @account_id,
    rotation_write_now_forced = @forced::boolean, updated_at = now()
WHERE id = @id AND (rotation_write_now_at IS NULL OR (@forced::boolean
    AND (rotation_write_now_at = rotation_write_now_used_at
        OR (NOT rotation_write_now_forced AND rotation_created_at IS NOT NULL AND rotation_writes_at IS NULL))));

-- name: ClearWriteNow :exec
-- Withdraws a request to write without waiting that has no rotation left to
-- apply to.
UPDATE rotation_bindings SET rotation_write_now_at = NULL, rotation_write_now_by = NULL
WHERE id = @id AND rotation_write_now_at IS NOT NULL;

-- name: ListBindingSchedules :many
-- Some of an Organization's Rotation bindings, on any of its app
-- registrations: their overrides and how their rotations go, with the
-- policy of each one's Entra tenant, as GetEntraTenantPolicy reads it, and
-- the Team that claims its app registration, whose defaults it follows.
SELECT b.id, b.lifetime_days, b.rotation_threshold_days, b.heads_up_offset_days, b.deletion_warning_offset_days, b.grace_period_days,
    b.failing_since, b.consecutive_failures, b.rotation_requested_at,
    e.display_name AS entra_tenant_name, e.password_lifetime_status, e.password_lifetime_days,
    c.team_id
FROM rotation_bindings b
JOIN app_registrations a ON a.id = b.app_registration_id
JOIN entra_tenants e ON e.tenant_id = a.entra_tenant_id
LEFT JOIN claims c ON c.app_registration_id = b.app_registration_id AND c.organization_id = b.organization_id
WHERE b.organization_id = @organization_id AND b.id = ANY (@ids::uuid[]);

-- name: ListRotationsInProgress :many
-- The rotations that hold some bindings' leases, younger than each lease's
-- own length (rotation_lease_secs) by the database's clock, as people see
-- them. A cleanup, which holds the same
-- lease, has no attempt. Once one's wait has ended, or was skipped, the
-- request to write without waiting it went by is rotation_write_now_used_at,
-- by rotation_write_now_used_by: rotation_write_now_at may be one made since,
-- for the rotation after it.
SELECT b.id AS binding_id, b.rotation_started_at, b.rotation_created_at, b.rotation_writes_at,
    b.rotation_write_now_at, b.rotation_write_now_by, w.display_name AS write_now_by_name,
    b.rotation_write_now_used_at, b.rotation_write_now_used_by, u.display_name AS write_now_used_by_name
FROM rotation_bindings b
LEFT JOIN accounts w ON w.id = b.rotation_write_now_by
LEFT JOIN accounts u ON u.id = b.rotation_write_now_used_by
WHERE b.id = ANY (@binding_ids::uuid[]) AND b.rotation_attempt_name IS NOT NULL
  AND b.rotation_started_at > now() - make_interval(secs => b.rotation_lease_secs);

-- name: InsertBindingClientSecret :exec
-- Tracks a client secret as a binding's current or superseded one. The
-- unique key refuses one another binding already manages. written says a
-- rotation wrote its value to the binding's Key Vault secret, as one does
-- each it records; one adopted wasn't.
INSERT INTO binding_client_secrets (binding_id, app_registration_id, key_id, role, end_at, superseded_at, written)
VALUES (@binding_id, @app_registration_id, @key_id, @role,
    sqlc.narg(end_at)::timestamptz, CASE WHEN @role::text = 'superseded' THEN now() END, @written);

-- name: TrackSupersededClientSecret :exec
-- Tracks a client secret an interrupted rotation left behind as
-- superseded, unless something already tracks it. interrupted marks it as
-- left by one: it was never current, and Lookout found no sign its value
-- reached the Key Vault secret (#272).
INSERT INTO binding_client_secrets (binding_id, app_registration_id, key_id, role, end_at, superseded_at, interrupted)
VALUES (@binding_id, @app_registration_id, @key_id, 'superseded', sqlc.narg(end_at)::timestamptz, now(), @interrupted)
ON CONFLICT DO NOTHING;

-- name: SupersedeCurrentClientSecret :execrows
UPDATE binding_client_secrets SET role = 'superseded', superseded_at = now()
WHERE binding_id = @binding_id AND role = 'current';

-- name: GetClientSecretByID :one
-- One of an app registration's mirrored client secrets, by Lookout's ID.
SELECT * FROM client_secrets
WHERE app_registration_id = @app_registration_id AND id = @id;

-- name: DeleteBindingsOf :many
-- Deletes an app registration's Rotation bindings, with the client secrets
-- they track and their Notes, as releasing it does, and returns them.
DELETE FROM rotation_bindings
WHERE organization_id = @organization_id AND app_registration_id = @app_registration_id
RETURNING id, vault_uri, key_vault_secret_name;

-- name: GetEntraTenantPolicy :one
-- What a binding's Entra tenant allows: its write mode and its
-- passwordLifetime policy, as Lookout last read them.
SELECT tenant_id, display_name, write_mode, password_lifetime_status, password_lifetime_days
FROM entra_tenants
WHERE organization_id = @organization_id AND tenant_id = @tenant_id;

-- The worker's rotation queries.

-- name: LockOrganizationForKeyShare :exec
-- Locks an Organization against being deleted, and against the changes
-- that lock it for update, such as releasing an app registration, until
-- the transaction ends. A rotation recording its outcome takes it before
-- its binding's lock, in the same order those changes take theirs, so the
-- two never deadlock.
SELECT id FROM organizations WHERE id = @id FOR KEY SHARE;

-- name: LockAppRegistrationForKeyShare :exec
-- Locks an app registration against being deleted until the transaction
-- ends. A rotation that tracks a client secret takes it before its
-- binding's and its attempt's rows: removing an Entra tenant locks the app
-- registration before it cascades to either, in an order of its own.
SELECT id FROM app_registrations WHERE id = @id FOR KEY SHARE;

-- name: GetBindingOrganization :one
SELECT organization_id FROM rotation_bindings WHERE id = @id;

-- name: LockBindingForRotation :one
-- Locks a binding for a rotation, with what the rotation needs to know of
-- its app registration, Entra tenant and Organization. lease_active is
-- whether another rotation's lease, younger than its own length
-- (rotation_lease_secs) by the database's clock, is still held, whatever
-- the wait of the worker that asks. The connection its vault is reached
-- with (package vaultcreds) is the Key Vault connection
-- vault_connection_key_vault_id, or, only if that's NULL, the Entra
-- connection of
-- vault_connection_entra_tenant_id. A Key Vault connection may be in the same
-- Entra tenant as an Entra connection, so a tenant alone says neither.
-- registered_vault_name is its Registered vault's, which names it in the
-- audit log, with its Key Vault secret's name.
SELECT b.*,
    (b.rotation_started_at IS NOT NULL
        AND b.rotation_started_at > now() - make_interval(secs => b.rotation_lease_secs))::boolean AS lease_active,
    a.object_id, a.app_id, a.display_name AS app_registration_name, a.entra_tenant_id,
    a.deleted_in_entra_at, a.is_entra_connection, a.is_mail_connection, a.is_key_vault_connection, a.write_access, a.team_id, a.team_name,
    t.write_mode, t.password_lifetime_status, t.password_lifetime_days, t.display_name AS entra_tenant_name,
    t.client_id, t.client_secret_key_version, t.client_secret_ciphertext,
    o.name AS organization_name, o.slug AS organization_slug,
    c.key_id AS current_key_id, c.end_at AS current_end_at,
    coalesce(v.key_vault_connection_id, b.vault_key_vault_connection_id) AS vault_connection_key_vault_id,
    coalesce(v.entra_tenant_id, b.vault_entra_tenant_id, a.entra_tenant_id)::uuid AS vault_connection_entra_tenant_id,
    v.name AS registered_vault_name
FROM rotation_bindings b
JOIN app_registration_view a ON a.id = b.app_registration_id
JOIN entra_tenants t ON t.tenant_id = a.entra_tenant_id
JOIN organizations o ON o.id = b.organization_id
LEFT JOIN binding_client_secrets c ON c.binding_id = b.id AND c.role = 'current'
LEFT JOIN registered_vaults v ON v.id = b.registered_vault_id AND v.organization_id = b.organization_id
WHERE b.id = sqlc.arg(id)::uuid
FOR NO KEY UPDATE OF b;

-- name: GetBindingVaultConnection :one
-- The connection that reaches a binding's vault (package vaultcreds), as it's
-- stored now: the Key Vault connection key_vault_connection_id, or, if that's
-- NULL, the Entra connection of the Entra tenant tenant_id.
SELECT k.id AS key_vault_connection_id, coalesce(k.tenant_id, t.tenant_id)::uuid AS tenant_id,
    coalesce(k.display_name, t.display_name)::text AS display_name
FROM rotation_bindings b
JOIN app_registrations a ON a.id = b.app_registration_id
LEFT JOIN registered_vaults v ON v.id = b.registered_vault_id AND v.organization_id = b.organization_id
LEFT JOIN key_vault_connections k ON k.organization_id = b.organization_id
    AND k.id = coalesce(v.key_vault_connection_id, b.vault_key_vault_connection_id)
LEFT JOIN entra_tenants t ON k.id IS NULL AND t.organization_id = b.organization_id
    AND t.tenant_id = coalesce(v.entra_tenant_id, b.vault_entra_tenant_id, a.entra_tenant_id)
WHERE b.id = @id;

-- name: InsertPendingClientSecret :exec
-- Tracks a client secret that a rotation of the binding created. With
-- created_under_lease, it's the rotation holding the binding's lease, which
-- has just created it, and this records when that lease began. Otherwise
-- it's one a rotation found by its name (findOrphans), whose value went
-- nowhere, and lease_started_at is NULL: the lease it was created under may
-- not be the one there is. seen_in_vault starts false, as nothing has sent it
-- to Key Vault yet; the column's default, true, is for rows that a worker
-- from before it inserts (#272).
INSERT INTO rotation_pending_client_secrets (binding_id, app_registration_id, key_id, end_at, lease_started_at, seen_in_vault)
VALUES (@binding_id, @app_registration_id, @key_id, sqlc.narg(end_at)::timestamptz,
    CASE WHEN @created_under_lease::boolean THEN (SELECT b.rotation_started_at FROM rotation_bindings b WHERE b.id = @binding_id) END,
    false)
ON CONFLICT DO NOTHING;

-- name: DeletePendingClientSecret :exec
DELETE FROM rotation_pending_client_secrets WHERE binding_id = @binding_id AND key_id = @key_id;

-- name: ListPendingClientSecrets :many
-- Locked, so that a sighting (RecordPendingSeenInVault) can't commit between
-- this read and what the caller does with it: one that commits first is read,
-- and one that comes after waits, and then finds the row gone, and the
-- client secret tracked, for ClearInterruptedSeenInVault.
SELECT * FROM rotation_pending_client_secrets WHERE binding_id = @binding_id ORDER BY created_at, key_id
FOR UPDATE;

-- name: RecordPendingSeenInVault :exec
-- Records that a pending client secret of the binding was sent to or seen in
-- its Key Vault secret: the rotation that created it records this before
-- writing it, and a rotation's overwrite-tag checks, and its reads after a
-- write whose answer was lost, record what they find. Its value may have
-- reached Key Vault, so it's never marked as left with no sign it did (#272).
UPDATE rotation_pending_client_secrets SET seen_in_vault = true
WHERE binding_id = @binding_id AND key_id = @key_id AND NOT seen_in_vault;

-- name: ClearInterruptedSeenInVault :exec
-- Clears the mark of a superseded client secret of the binding that was sent
-- to or seen in its Key Vault secret, as RecordPendingSeenInVault records for
-- a pending one: a stalled worker's late write, or a check that finds it,
-- can come after another rotation tracked it. Its value may have reached Key
-- Vault after all (#272).
UPDATE binding_client_secrets SET interrupted = false
WHERE binding_id = @binding_id AND key_id = @key_id AND interrupted;

-- name: GetPendingClientSecret :one
-- A client secret that an earlier rotation of the binding left pending, if
-- it's at least min_age_secs old, by the database's clock.
SELECT key_id, created_at, lease_started_at FROM rotation_pending_client_secrets
WHERE binding_id = @binding_id AND key_id = @key_id
  AND created_at <= now() - make_interval(secs => @min_age_secs::double precision);

-- name: MayRemoveWritten :one
-- Whether a rotation may remove the client secret key_id, which it tried to
-- write: it holds lease, which began less than held_secs ago by the database's
-- clock, and which this renews, so that it lasts while the client secret is
-- removed; or no binding tracks the client secret.
WITH renewed AS (
    UPDATE rotation_bindings b SET rotation_started_at = now()
    WHERE b.id = @binding_id AND b.rotation_lease = @lease
      AND b.rotation_started_at > now() - make_interval(secs => @held_secs::double precision)
    RETURNING b.id
)
SELECT (EXISTS (SELECT 1 FROM renewed) OR NOT EXISTS (
    SELECT 1 FROM rotation_pending_client_secrets p WHERE p.binding_id = @binding_id AND p.key_id = @key_id
    UNION ALL
    SELECT 1 FROM binding_client_secrets m WHERE m.binding_id = @binding_id AND m.key_id = @key_id
))::boolean;

-- name: TakeRotationLease :exec
-- Marks a rotation of the binding as in progress, under its row lock, with
-- the client secret it will ask Graph for, for lease_secs: the lease's own
-- length, which whoever reads it judges it by. Every outcome ends
-- rotation_write_now_used_at, so it's set only if an interrupted rotation
-- went by that request: it stays, so that the rotation that records that
-- one's write knows the request was its (RecordRotationSucceeded), until
-- this one goes by one itself.
UPDATE rotation_bindings SET rotation_lease = @lease, rotation_started_at = now(), rotation_lease_secs = @lease_secs::integer,
    rotation_attempt_name = sqlc.narg(attempt_name)::text, rotation_attempt_end = sqlc.narg(attempt_end)::timestamptz,
    rotation_created_at = NULL, rotation_writes_at = NULL
WHERE id = @id;

-- name: StartPropagationWait :one
-- Records, for the rotation holding lease, that it created its client secret,
-- and until when it waits before writing it: wait_secs from now by the
-- database's clock, or not at all if that's 0 or someone asked for it to be
-- written without waiting. No row means it no longer holds the lease. If it
-- doesn't wait, it goes by the request there is, if any: one made later is
-- for the rotation after it.
UPDATE rotation_bindings SET rotation_created_at = now(),
    rotation_writes_at = CASE WHEN rotation_write_now_at IS NULL AND @wait_secs::double precision > 0
        THEN now() + make_interval(secs => @wait_secs::double precision) END,
    rotation_write_now_used_at = rotation_write_now_at, rotation_write_now_used_by = rotation_write_now_by
WHERE id = @id AND rotation_lease = @lease
RETURNING rotation_writes_at, rotation_write_now_at, rotation_write_now_by;

-- name: PollPropagationWait :one
-- What a rotation that's waiting looks for: a request to write without
-- waiting, and whether the binding it writes for is still as it was. No row
-- means it no longer holds the lease.
SELECT rotation_write_now_at, rotation_write_now_by, paused_at, vault_uri, key_vault_secret_name,
    registered_vault_id, vault_entra_tenant_id, vault_key_vault_connection_id
FROM rotation_bindings WHERE id = @id AND rotation_lease = @lease;

-- name: EndPropagationWait :exec
-- Ends a rotation's wait, under the binding's row lock: from here on it
-- writes the value, so there's nothing to hurry. It goes by the request to
-- write without waiting that its last poll saw, used_at by used_by, if any:
-- that one cut the wait short. A request made after that poll came too late
-- to: the rotation waited its whole wait, so it goes by none, as its Rotated
-- entry says (#346). Write now pressed then was for it all the same, and ends
-- with it, unless it's interrupted, when it's for the one that takes its
-- place; Force rotation with Write now made then is for the rotation forced
-- (rotation_write_now_forced).
UPDATE rotation_bindings SET rotation_writes_at = NULL,
    rotation_write_now_used_at = sqlc.narg(used_at)::timestamptz,
    rotation_write_now_used_by = CASE WHEN sqlc.narg(used_at)::timestamptz IS NOT NULL THEN sqlc.narg(used_by)::uuid END
WHERE id = @id AND rotation_lease = @lease;

-- name: AbandonRotation :execrows
-- Ends a rotation that wrote nothing and neither succeeded nor failed: it was
-- interrupted as it waited, or the binding changed. It's due again if it was.
-- With keep_write_now, a request to write without waiting stays for the
-- rotation that takes its place, and so does the one it went by, if any: a
-- write it was cut off in may be recorded by the next (RecordRotationSucceeded).
UPDATE rotation_bindings SET
    rotation_lease = NULL, rotation_started_at = NULL, rotation_lease_secs = DEFAULT, rotation_attempt_name = NULL, rotation_attempt_end = NULL,
    rotation_created_at = NULL, rotation_writes_at = NULL,
    rotation_write_now_used_at = CASE WHEN @keep_write_now::boolean THEN rotation_write_now_used_at END,
    rotation_write_now_used_by = CASE WHEN @keep_write_now::boolean THEN rotation_write_now_used_by END,
    rotation_write_now_at = CASE WHEN @keep_write_now::boolean THEN rotation_write_now_at END,
    rotation_write_now_by = CASE WHEN @keep_write_now::boolean THEN rotation_write_now_by END
WHERE id = @id AND rotation_lease = @lease;

-- name: RecordRotationSucceeded :exec
-- Ends a rotation that succeeded. The rotation threshold now counts from
-- the new client secret, and the binding is neither failing nor broken. A
-- rotation asked for after this one started, such as for a new vault,
-- stays asked for. A request to write without waiting was for this one,
-- unless this one's wait had ended, or was skipped, and it went by another,
-- or none (rotation_write_now_used_at): another request is one made by Force
-- rotation with Write now (rotation_write_now_forced), for the rotation
-- forced since this one created its client secret, and stays if there's one.
-- A Write now that this one didn't go by was for it, and ends with it.
-- rotation_created_at dates this one, as a failed write renews
-- rotation_started_at (MayRemoveWritten).
--
-- vault_verified_at is when it last wrote to its vault and name (wrote):
-- now, if it's verified, with the connection the vault has now. If it wrote
-- with the connection the vault had before, it's when the rotation started,
-- or when the connection changed if that's earlier: a change is dated before
-- it's committed, so a rotation may start after its date and still write with
-- the old one. It's never after connection_changed_at, so the new connection
-- shows as not yet verified, and the refusal to write over an untagged
-- version is armed all the same.
--
-- interrupted_at, if it isn't NULL, is when an earlier rotation created the
-- client secret, which it wrote and, interrupted, never recorded: what's
-- dated by the rotation counts from then. interrupted_lease_started_at is
-- when that rotation's lease began, as for rotation_started_at: a rotation
-- asked for after that is for the one after it, and stays asked for. A
-- request to write without waiting that the interrupted one went by
-- (rotation_write_now_used_at, kept from it) was its: this one created
-- nothing, so it never went by one. Another made by Force rotation with
-- Write now is for the rotation forced since, and stays while that is asked
-- for: a request is never left for a scheduled rotation. A Write now that
-- neither went by was for the interrupted one, and ends with it.
UPDATE rotation_bindings b SET
    failing_since = NULL, broken_at = NULL, consecutive_failures = 0, last_error = NULL,
    last_attempt_at = now(), last_rotated_at = coalesce(sqlc.narg(interrupted_at)::timestamptz, now()),
    rotation_requested_at = CASE
        WHEN rotation_requested_at > coalesce(sqlc.narg(interrupted_lease_started_at)::timestamptz, sqlc.narg(interrupted_at)::timestamptz, rotation_started_at)
            THEN rotation_requested_at
    END,
    vault_verified_at = CASE
        WHEN @verified::boolean THEN now()
        WHEN @wrote::boolean THEN greatest(vault_verified_at, least(coalesce(sqlc.narg(interrupted_at)::timestamptz, rotation_started_at),
            (SELECT v.connection_changed_at FROM registered_vaults v WHERE v.id = b.registered_vault_id)))
        ELSE vault_verified_at
    END,
    rotation_lease = NULL, rotation_started_at = NULL, rotation_lease_secs = DEFAULT, rotation_attempt_name = NULL, rotation_attempt_end = NULL,
    rotation_created_at = NULL, rotation_writes_at = NULL, rotation_write_now_used_at = NULL, rotation_write_now_used_by = NULL,
    rotation_write_now_at = CASE
        WHEN rotation_created_at IS NULL AND rotation_write_now_forced AND rotation_write_now_at IS DISTINCT FROM rotation_write_now_used_at
            AND rotation_requested_at > coalesce(sqlc.narg(interrupted_lease_started_at)::timestamptz, sqlc.narg(interrupted_at)::timestamptz, rotation_started_at) THEN rotation_write_now_at
        WHEN rotation_created_at IS NOT NULL AND rotation_writes_at IS NULL AND rotation_requested_at > rotation_created_at
            AND rotation_write_now_forced AND rotation_write_now_at IS DISTINCT FROM rotation_write_now_used_at THEN rotation_write_now_at
    END,
    rotation_write_now_by = CASE
        WHEN rotation_created_at IS NULL AND rotation_write_now_forced AND rotation_write_now_at IS DISTINCT FROM rotation_write_now_used_at
            AND rotation_requested_at > coalesce(sqlc.narg(interrupted_lease_started_at)::timestamptz, sqlc.narg(interrupted_at)::timestamptz, rotation_started_at) THEN rotation_write_now_by
        WHEN rotation_created_at IS NOT NULL AND rotation_writes_at IS NULL AND rotation_requested_at > rotation_created_at
            AND rotation_write_now_forced AND rotation_write_now_at IS DISTINCT FROM rotation_write_now_used_at THEN rotation_write_now_by
    END,
    updated_at = now()
WHERE b.id = @id;

-- name: RecordRotationFailed :one
-- Ends a rotation that failed, and counts it. The binding becomes failing
-- when failing is set; it stays failing until a rotation succeeds. A
-- requested rotation stays requested, but a request to write without
-- waiting was for this one, unless it's for the rotation forced since, as
-- for RecordRotationSucceeded. One that failed before it created its client
-- secret went by no request: one made by Force rotation with Write now
-- (rotation_write_now_forced) stays, for the retry of the rotation forced,
-- which is still asked for, so that it writes without waiting (#342).
UPDATE rotation_bindings SET
    consecutive_failures = consecutive_failures + 1,
    last_error = @last_error,
    last_attempt_at = now(),
    failing_since = CASE WHEN @failing::boolean THEN coalesce(failing_since, now()) ELSE failing_since END,
    rotation_lease = NULL, rotation_started_at = NULL, rotation_lease_secs = DEFAULT, rotation_attempt_name = NULL, rotation_attempt_end = NULL,
    rotation_created_at = NULL, rotation_writes_at = NULL, rotation_write_now_used_at = NULL, rotation_write_now_used_by = NULL,
    rotation_write_now_at = CASE
        WHEN rotation_created_at IS NULL AND rotation_write_now_forced THEN rotation_write_now_at
        WHEN rotation_created_at IS NOT NULL AND rotation_writes_at IS NULL AND rotation_requested_at > rotation_created_at
            AND rotation_write_now_forced AND rotation_write_now_at IS DISTINCT FROM rotation_write_now_used_at THEN rotation_write_now_at
    END,
    rotation_write_now_by = CASE
        WHEN rotation_created_at IS NULL AND rotation_write_now_forced THEN rotation_write_now_by
        WHEN rotation_created_at IS NOT NULL AND rotation_writes_at IS NULL AND rotation_requested_at > rotation_created_at
            AND rotation_write_now_forced AND rotation_write_now_at IS DISTINCT FROM rotation_write_now_used_at THEN rotation_write_now_by
    END,
    updated_at = now()
WHERE id = @id
RETURNING *;

-- name: IsRotationRequested :one
-- Whether a rotation of the binding is asked for, and it isn't paused.
SELECT EXISTS (SELECT 1 FROM rotation_bindings WHERE id = @id AND rotation_requested_at IS NOT NULL AND paused_at IS NULL)::boolean;

-- name: ListBindingsDueForRotation :many
-- Bindings a rotation is due for: one was asked for, or the current client
-- secret expires within the binding's effective rotation threshold, as
-- binding_policy_view resolves it; builtin_threshold_days is the built-in
-- default, for Organizations that never saved theirs. A failing binding is tried again at most once per
-- retry_failing_secs, unless someone asked for a rotation since its last
-- attempt. A paused binding never is due; a broken one only once someone
-- has asked for a rotation since it broke, which repairs it. The threshold
-- is in 24-hour days: interval days follow summer time in the session's
-- time zone.
SELECT b.id
FROM rotation_bindings b
LEFT JOIN binding_client_secrets c ON c.binding_id = b.id AND c.role = 'current'
JOIN binding_policy_view p ON p.binding_id = b.id
WHERE (
        b.rotation_requested_at IS NOT NULL
        OR (c.end_at IS NOT NULL AND c.end_at <= now() + make_interval(hours => 24 *
            coalesce(p.rotation_threshold_days, sqlc.arg(builtin_threshold_days)::integer)))
    )
  AND b.paused_at IS NULL
  AND (b.broken_at IS NULL OR b.rotation_requested_at > b.broken_at)
  AND (b.failing_since IS NULL OR b.last_attempt_at IS NULL
       OR b.last_attempt_at <= now() - make_interval(secs => sqlc.arg(retry_failing_secs)::integer)
       OR b.rotation_requested_at > b.last_attempt_at)
ORDER BY b.id;

-- name: ListTeamMemberRecipients :many
-- One of the Organization's Teams' members, Team owners included, as
-- notification recipients: each Account's email, or its UPN if it has
-- none, and the Team's name. Accounts with neither are left out.
SELECT accounts.id, coalesce(accounts.email, accounts.upn)::text AS address, teams.name AS team_name
FROM team_members
JOIN accounts ON accounts.id = team_members.account_id
JOIN teams ON teams.id = team_members.team_id
WHERE team_members.organization_id = $1 AND team_members.team_id = $2
  AND coalesce(accounts.email, accounts.upn) IS NOT NULL
ORDER BY accounts.id;

-- name: ListTrackedKeyIDs :many
-- The key IDs of an app registration's client secrets that a binding
-- tracks, as current, superseded or pending.
SELECT m.key_id FROM binding_client_secrets m WHERE m.app_registration_id = @app_registration_id
UNION
SELECT p.key_id FROM rotation_pending_client_secrets p WHERE p.app_registration_id = @app_registration_id;

-- name: LockBindingsForRelease :many
-- Locks an app registration's bindings for releasing it, so no rotation
-- can take a lease meanwhile, and says which are rotating now: held by a
-- lease younger than its own length, by the database's clock.
SELECT id,
    (rotation_started_at IS NOT NULL
        AND rotation_started_at > now() - make_interval(secs => rotation_lease_secs))::boolean AS rotating
FROM rotation_bindings
WHERE organization_id = @organization_id AND app_registration_id = @app_registration_id
ORDER BY id
FOR UPDATE;

-- name: IsClientSecretMirrored :one
-- Whether Lookout's mirror has the client secret: it was in Entra at the
-- last sync.
SELECT EXISTS (
    SELECT 1 FROM client_secrets WHERE app_registration_id = @app_registration_id AND key_id = @key_id
)::boolean;

-- name: DeleteCurrentClientSecret :execrows
-- Forgets a broken binding's current client secret, which is gone from
-- Entra, when a rotation or a repair replaces it.
DELETE FROM binding_client_secrets WHERE binding_id = @binding_id AND role = 'current';

-- The cleanup job's queries, and forced cleanup's.

-- name: GetBindingClientSecret :one
-- One of the client secrets a binding tracks, by key ID.
SELECT * FROM binding_client_secrets WHERE binding_id = @binding_id AND key_id = @key_id;

-- name: IsPendingClientSecret :one
-- Whether a rotation of the binding created the client secret and hasn't
-- recorded it as current yet.
SELECT EXISTS (
    SELECT 1 FROM rotation_pending_client_secrets WHERE binding_id = @binding_id AND key_id = @key_id
)::boolean;

-- name: RequestCleanup :execrows
-- Asks for a superseded client secret to be cleaned up now, as forced
-- cleanup does.
UPDATE binding_client_secrets SET cleanup_requested_at = now()
WHERE binding_id = @binding_id AND key_id = @key_id AND role = 'superseded';

-- name: ListBindingsDueForCleanup :many
-- Bindings with a superseded client secret to clean up: one whose Grace
-- period has passed by now, counting from its expiry in days of 24 hours,
-- or one someone forced. A paused binding has none, and a broken one
-- only those forced. One whose last cleanup failed is tried again at most
-- once per retry_secs, unless someone forced it since.
SELECT DISTINCT b.id
FROM rotation_bindings b
JOIN binding_client_secrets s ON s.binding_id = b.id AND s.role = 'superseded'
JOIN LATERAL (SELECT
    coalesce(p.grace_period_days, sqlc.arg(builtin_grace_period_days)::integer) AS grace_period_days
    FROM binding_policy_view p WHERE p.binding_id = b.id
) e ON true
WHERE b.paused_at IS NULL
  AND (s.cleanup_requested_at IS NOT NULL
       -- Never before it expires, which also lets the index on end_at narrow it.
       OR (b.broken_at IS NULL AND s.end_at <= sqlc.arg(now)::timestamptz
           AND s.end_at + make_interval(hours => e.grace_period_days * 24) <= sqlc.arg(now)::timestamptz))
  AND (s.cleanup_attempted_at IS NULL
       OR s.cleanup_attempted_at <= sqlc.arg(now)::timestamptz - make_interval(secs => sqlc.arg(retry_secs)::integer)
       OR s.cleanup_requested_at > s.cleanup_attempted_at)
ORDER BY b.id;

-- name: ListSupersededClientSecrets :many
-- A binding's superseded client secrets, with Lookout's mirror of each if
-- it has it, and the binding's Grace period in force: how many days after
-- it expires cleanup deletes it. Oldest first.
SELECT m.binding_id, m.app_registration_id, m.key_id, m.end_at, m.superseded_at,
    m.cleanup_requested_at, m.cleanup_attempted_at, s.display_name, s.hint,
    coalesce(p.grace_period_days, sqlc.arg(builtin_grace_period_days)::integer)::integer AS grace_period_days
FROM binding_client_secrets m
JOIN binding_policy_view p ON p.binding_id = m.binding_id
LEFT JOIN client_secrets s ON s.app_registration_id = m.app_registration_id AND s.key_id = m.key_id
WHERE m.binding_id = @binding_id AND m.role = 'superseded'
ORDER BY m.superseded_at, m.key_id;

-- name: RecordCleanupFailed :exec
UPDATE binding_client_secrets SET cleanup_attempted_at = now(), cleanup_error = @cleanup_error
WHERE binding_id = @binding_id AND key_id = @key_id;

-- name: DeleteSupersededClientSecret :execrows
-- Forgets a superseded client secret once it's gone from Entra.
DELETE FROM binding_client_secrets WHERE binding_id = @binding_id AND key_id = @key_id AND role = 'superseded';

-- name: DeleteMirroredClientSecret :exec
-- Drops a client secret Lookout removed from Entra from the mirror at once,
-- and leaves a tombstone of it, so that no sync puts it back
-- (removed_client_secrets). A key already tombstoned keeps its first.
-- It locks the app registration for key share before any client_secrets
-- row, as removing an Entra tenant does, from app registration to client
-- secret: the delete can lock a row only once it has joined it with the
-- locked app registration. Taken by the tombstone's foreign key after the
-- delete instead, the two could deadlock.
WITH app AS (
    SELECT a.id FROM app_registrations a WHERE a.id = @app_registration_id FOR KEY SHARE
), dropped AS (
    DELETE FROM client_secrets c USING app WHERE c.app_registration_id = app.id AND c.key_id = @key_id
)
INSERT INTO removed_client_secrets (app_registration_id, key_id)
SELECT app.id, @key_id FROM app
ON CONFLICT (app_registration_id, key_id) DO NOTHING;

-- name: TakeCleanupLease :exec
-- Marks the binding busy, under its row lock, for a cleanup: the same
-- lease a rotation takes, for lease_secs, so the two never run at once.
UPDATE rotation_bindings SET rotation_lease = @lease, rotation_started_at = now(), rotation_lease_secs = @lease_secs::integer,
    rotation_attempt_name = NULL, rotation_attempt_end = NULL, rotation_created_at = NULL, rotation_writes_at = NULL,
    rotation_write_now_used_at = NULL, rotation_write_now_used_by = NULL
WHERE id = @id;

-- name: EndCleanupLease :exec
UPDATE rotation_bindings SET rotation_lease = NULL, rotation_started_at = NULL, rotation_lease_secs = DEFAULT
WHERE id = @id AND rotation_lease = @lease;

-- Repair.

-- name: ClearBroken :one
UPDATE rotation_bindings SET broken_at = NULL, updated_at = now()
WHERE id = @id
RETURNING *;

-- Binding states, which each sync of an Entra tenant reconciles with the
-- mirror.

-- name: GetEntraTenantOrganization :one
SELECT organization_id FROM entra_tenants WHERE tenant_id = @tenant_id;

-- name: LockBindingsOfTenant :many
-- Locks the bindings on an Entra tenant's app registrations, in ID order
-- as releasing does, so a reconcile changes them while no rotation is
-- recording its outcome.
SELECT b.id
FROM rotation_bindings b
JOIN app_registrations a ON a.id = b.app_registration_id
WHERE a.entra_tenant_id = @entra_tenant_id
ORDER BY b.id
FOR NO KEY UPDATE OF b;

-- name: PauseBindingsOfDeletedApps :many
-- Pauses the bindings of the Entra tenant's app registrations that are
-- deleted in Entra. A request to write without waiting was for a rotation
-- that now can't happen.
UPDATE rotation_bindings b SET paused_at = now(), rotation_write_now_at = NULL, rotation_write_now_by = NULL, updated_at = now()
FROM app_registrations a
WHERE a.id = b.app_registration_id AND a.entra_tenant_id = @entra_tenant_id
  AND a.deleted_in_entra_at IS NOT NULL AND b.paused_at IS NULL
RETURNING b.id, b.app_registration_id;

-- name: ResumeBindingsOfRestoredApps :many
-- Resumes the paused bindings of the Entra tenant's app registrations
-- that are back in Entra.
UPDATE rotation_bindings b SET paused_at = NULL, updated_at = now()
FROM app_registrations a
WHERE a.id = b.app_registration_id AND a.entra_tenant_id = @entra_tenant_id
  AND a.deleted_in_entra_at IS NULL AND b.paused_at IS NOT NULL
RETURNING b.id, b.app_registration_id;

-- name: ListBrokenCandidates :many
-- The bindings whose current client secret has gone from the Entra
-- tenant's mirror, with their app registration's object ID, for the
-- worker to confirm with Graph before marking them broken. A sync can
-- briefly miss a client secret a rotation has just created: one that read
-- Entra before the rotation and wrote after it, or one that a lagging
-- Graph read answered. So one counts only once Lookout looked at the app
-- registration's client secrets more than grace_secs after the binding
-- began to manage it: the Entra tenant's latest sync, which succeeded,
-- started then, or a re-read that read the app registration did, so a
-- tenant whose syncs keep failing still gets Broken detection. And never
-- while a rotation or cleanup holds the binding's lease, younger than its
-- own length.
SELECT b.id, b.app_registration_id, a.object_id, c.key_id
FROM rotation_bindings b
JOIN binding_client_secrets c ON c.binding_id = b.id AND c.role = 'current'
JOIN app_registrations a ON a.id = b.app_registration_id
JOIN entra_tenants t ON t.tenant_id = a.entra_tenant_id
WHERE a.entra_tenant_id = sqlc.arg(entra_tenant_id)::uuid
  AND a.deleted_in_entra_at IS NULL AND b.paused_at IS NULL AND b.broken_at IS NULL
  AND NOT EXISTS (
      SELECT 1 FROM client_secrets s WHERE s.app_registration_id = b.app_registration_id AND s.key_id = c.key_id
  )
  AND (
      (t.last_sync_started_at IS NOT NULL AND t.last_sync_succeeded_at >= t.last_sync_started_at
          AND t.last_sync_started_at > c.added_at + make_interval(secs => sqlc.arg(grace_secs)::integer))
      OR a.client_secrets_reread_at > c.added_at + make_interval(secs => sqlc.arg(grace_secs)::integer)
  )
  AND NOT (b.rotation_started_at IS NOT NULL
      AND b.rotation_started_at > now() - make_interval(secs => b.rotation_lease_secs))
ORDER BY b.id;

-- name: MarkBrokenBindings :many
-- Marks broken those of ids, which Graph confirmed have lost their current
-- client secret key_ids, still the same, unless something changed them
-- meanwhile: still neither paused nor broken, the same current client
-- secret, and no lease younger than its own length.
UPDATE rotation_bindings b SET broken_at = now(), updated_at = now()
FROM binding_client_secrets c, app_registrations a
WHERE c.binding_id = b.id AND c.role = 'current'
  AND a.id = b.app_registration_id AND a.deleted_in_entra_at IS NULL
  AND b.paused_at IS NULL AND b.broken_at IS NULL
  AND b.id = ANY (sqlc.arg(ids)::uuid[]) AND c.key_id = ANY (sqlc.arg(key_ids)::uuid[])
  AND NOT (b.rotation_started_at IS NOT NULL
      AND b.rotation_started_at > now() - make_interval(secs => b.rotation_lease_secs))
RETURNING b.id, c.key_id;

-- name: ClearRecoveredBindings :many
-- Clears broken from the Entra tenant's bindings whose current client
-- secret is in the mirror again: it was there all along, or came back.
UPDATE rotation_bindings b SET broken_at = NULL, updated_at = now()
FROM binding_client_secrets c, app_registrations a
WHERE c.binding_id = b.id AND c.role = 'current'
  AND a.id = b.app_registration_id AND a.entra_tenant_id = @entra_tenant_id
  AND b.broken_at IS NOT NULL
  AND EXISTS (
      SELECT 1 FROM client_secrets s WHERE s.app_registration_id = b.app_registration_id AND s.key_id = c.key_id
  )
RETURNING b.id, c.key_id;

-- name: GetEntraTenantCredentials :one
-- The Entra connection of the Entra tenant, sealed, for the worker.
SELECT tenant_id, client_id, client_secret_key_version, client_secret_ciphertext
FROM entra_tenants WHERE tenant_id = @tenant_id;

-- Deleting one binding (#377).

-- name: LockBindingForDelete :one
-- Locks one of an app registration's bindings for deleting it, so no
-- rotation or cleanup can take its lease meanwhile, and says whether one
-- holds it now: a lease younger than its own length, by the database's
-- clock, as LockBindingsForRelease says it.
SELECT sqlc.embed(b),
    (b.rotation_started_at IS NOT NULL
        AND b.rotation_started_at > now() - make_interval(secs => b.rotation_lease_secs))::boolean AS lease_active
FROM rotation_bindings b
WHERE b.organization_id = @organization_id AND b.app_registration_id = @app_registration_id AND b.id = @id
FOR UPDATE;

-- name: ListClientSecretsOfBinding :many
-- Every client secret a binding tracks, with Lookout's mirror of each if it
-- has it: its current one, its superseded ones, oldest first, and those a
-- rotation created and didn't record, oldest first. role is current,
-- superseded or pending. in_entra is whether it was in Entra when Lookout
-- last saw it: the mirror has it, so it was there at the last sync that
-- read the app registration (even one deleted in Entra since: a Paused
-- binding's). The current one is also in Entra until the binding is
-- Broken: a sync can miss it for a while, as Graph's reads lag its writes,
-- and Broken is what says it's gone, after BrokenGrace. A pending one is also
-- in Entra until a sync shows otherwise: a rotation records its client
-- secret in the mirror only once it succeeds, so one it left is there
-- unless the Entra tenant's latest sync started more than grace_secs after
-- it was created, and succeeded, without finding it. A Graph read lags its
-- writes, so a sync that started sooner proves nothing, as for Broken
-- (BrokenGrace). While a sync runs, or after one failed, it's still
-- counted.
SELECT m.role, m.key_id, m.end_at, s.display_name,
    (s.key_id IS NOT NULL OR (m.role = 'current' AND b.broken_at IS NULL))::boolean AS in_entra, m.written
FROM binding_client_secrets m
JOIN rotation_bindings b ON b.id = m.binding_id
LEFT JOIN client_secrets s ON s.app_registration_id = m.app_registration_id AND s.key_id = m.key_id
WHERE m.binding_id = @binding_id
UNION ALL
SELECT 'pending'::text, p.key_id, p.end_at, s.display_name,
    (s.key_id IS NOT NULL OR NOT coalesce(
        t.last_sync_started_at > p.created_at + make_interval(secs => sqlc.arg(grace_secs)::integer)
        AND t.last_sync_succeeded_at >= t.last_sync_started_at, false))::boolean,
    false
FROM rotation_pending_client_secrets p
JOIN app_registrations a ON a.id = p.app_registration_id
JOIN entra_tenants t ON t.tenant_id = a.entra_tenant_id
LEFT JOIN client_secrets s ON s.app_registration_id = p.app_registration_id AND s.key_id = p.key_id
WHERE p.binding_id = @binding_id
ORDER BY 1, 2;

-- name: BindingHasNote :one
-- Whether the binding has a Note with something in it: clearing one keeps
-- its row, with an empty body.
SELECT EXISTS (SELECT 1 FROM notes WHERE binding_id = @binding_id AND body <> '')::boolean;

-- name: DeleteBinding :execrows
-- Deletes a binding, with the client secrets it tracks, those a rotation
-- left pending, and its Note.
DELETE FROM rotation_bindings WHERE id = @id;

-- name: CountInterruptedClientSecrets :many
-- For each binding with any, how many client secrets rotations left pending,
-- not recorded as current: pending is all of them, whether or not they're
-- still in Entra, and whatever holds the lease, as any may have been
-- written to a Key Vault secret; interrupted is those an interrupted
-- rotation left, while no rotation or cleanup holds the binding's lease
-- (one that's rotating has its own), that are in Entra as
-- ListClientSecretsOfBinding's in_entra says it, so what deleting the
-- binding says it leaves agrees.
SELECT p.binding_id,
    (count(*) FILTER (WHERE NOT coalesce(b.rotation_started_at > now() - make_interval(secs => b.rotation_lease_secs), false)
        AND (s.key_id IS NOT NULL OR NOT coalesce(
            t.last_sync_started_at > p.created_at + make_interval(secs => sqlc.arg(grace_secs)::integer)
            AND t.last_sync_succeeded_at >= t.last_sync_started_at, false))))::integer AS interrupted,
    count(*)::integer AS pending
FROM rotation_pending_client_secrets p
JOIN rotation_bindings b ON b.id = p.binding_id
JOIN app_registrations a ON a.id = p.app_registration_id
JOIN entra_tenants t ON t.tenant_id = a.entra_tenant_id
LEFT JOIN client_secrets s ON s.app_registration_id = p.app_registration_id AND s.key_id = p.key_id
WHERE p.binding_id = ANY (@binding_ids::uuid[])
GROUP BY p.binding_id;
