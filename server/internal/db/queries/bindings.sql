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
    s.id AS client_secret_id, s.display_name, s.hint
FROM binding_client_secrets m
LEFT JOIN client_secrets s ON s.app_registration_id = m.app_registration_id AND s.key_id = m.key_id
WHERE m.binding_id = ANY (@binding_ids::uuid[])
ORDER BY m.binding_id, m.role, m.added_at DESC, m.key_id;

-- name: InsertBinding :one
INSERT INTO rotation_bindings (
    organization_id, app_registration_id, vault_uri, key_vault_secret_name,
    lifetime_days, rotation_threshold_days, heads_up_offset_days, deletion_warning_offset_days,
    extra_recipients, rotation_requested_at, created_by
) VALUES (
    @organization_id, @app_registration_id, @vault_uri, @key_vault_secret_name,
    sqlc.narg(lifetime_days)::integer, sqlc.narg(rotation_threshold_days)::integer,
    sqlc.narg(heads_up_offset_days)::integer, sqlc.narg(deletion_warning_offset_days)::integer,
    @extra_recipients::text[], CASE WHEN @request_rotation::boolean THEN now() END, @created_by
)
RETURNING *;

-- name: UpdateBinding :one
UPDATE rotation_bindings SET
    vault_uri = @vault_uri,
    key_vault_secret_name = @key_vault_secret_name,
    lifetime_days = sqlc.narg(lifetime_days)::integer,
    rotation_threshold_days = sqlc.narg(rotation_threshold_days)::integer,
    heads_up_offset_days = sqlc.narg(heads_up_offset_days)::integer,
    deletion_warning_offset_days = sqlc.narg(deletion_warning_offset_days)::integer,
    extra_recipients = @extra_recipients::text[],
    rotation_requested_at = CASE WHEN @request_rotation::boolean THEN now() ELSE rotation_requested_at END,
    -- A new vault or name hasn't been written to yet.
    vault_verified_at = CASE WHEN @request_rotation::boolean THEN NULL ELSE vault_verified_at END,
    updated_at = now()
WHERE id = @id
RETURNING *;

-- name: RequestRotation :one
-- Asks for a rotation now, as forced rotation does.
UPDATE rotation_bindings SET rotation_requested_at = now(), updated_at = now()
WHERE id = @id
RETURNING *;

-- name: InsertBindingClientSecret :exec
-- Tracks a client secret as a binding's current or superseded one. The
-- unique key refuses one another binding already manages.
INSERT INTO binding_client_secrets (binding_id, app_registration_id, key_id, role, end_at, superseded_at)
VALUES (@binding_id, @app_registration_id, @key_id, @role,
    sqlc.narg(end_at)::timestamptz, CASE WHEN @role::text = 'superseded' THEN now() END);

-- name: TrackSupersededClientSecret :exec
-- Tracks a client secret an interrupted rotation left behind as
-- superseded, unless something already tracks it.
INSERT INTO binding_client_secrets (binding_id, app_registration_id, key_id, role, end_at, superseded_at)
VALUES (@binding_id, @app_registration_id, @key_id, 'superseded', sqlc.narg(end_at)::timestamptz, now())
ON CONFLICT DO NOTHING;

-- name: SupersedeCurrentClientSecret :execrows
UPDATE binding_client_secrets SET role = 'superseded', superseded_at = now()
WHERE binding_id = @binding_id AND role = 'current';

-- name: GetClientSecretByID :one
-- One of an app registration's mirrored client secrets, by Lookout's ID.
SELECT * FROM client_secrets
WHERE app_registration_id = @app_registration_id AND id = @id;

-- name: GetAppRegistrationRotationDefault :one
SELECT * FROM app_registration_rotation_defaults
WHERE organization_id = @organization_id AND app_registration_id = @app_registration_id;

-- name: UpsertAppRegistrationRotationDefault :one
INSERT INTO app_registration_rotation_defaults (
    app_registration_id, organization_id, vault_uri,
    lifetime_days, rotation_threshold_days, heads_up_offset_days, deletion_warning_offset_days,
    extra_recipients, updated_by
) VALUES (
    @app_registration_id, @organization_id, sqlc.narg(vault_uri)::text,
    sqlc.narg(lifetime_days)::integer, sqlc.narg(rotation_threshold_days)::integer,
    sqlc.narg(heads_up_offset_days)::integer, sqlc.narg(deletion_warning_offset_days)::integer,
    @extra_recipients::text[], @updated_by
)
ON CONFLICT (app_registration_id) DO UPDATE SET
    vault_uri = EXCLUDED.vault_uri,
    lifetime_days = EXCLUDED.lifetime_days,
    rotation_threshold_days = EXCLUDED.rotation_threshold_days,
    heads_up_offset_days = EXCLUDED.heads_up_offset_days,
    deletion_warning_offset_days = EXCLUDED.deletion_warning_offset_days,
    extra_recipients = EXCLUDED.extra_recipients,
    updated_by = EXCLUDED.updated_by,
    updated_at = now()
RETURNING *;

-- name: DeleteAppRegistrationRotationDefault :execrows
DELETE FROM app_registration_rotation_defaults
WHERE organization_id = @organization_id AND app_registration_id = @app_registration_id;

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

-- name: GetBindingOrganization :one
SELECT organization_id FROM rotation_bindings WHERE id = @id;

-- name: LockBindingForRotation :one
-- Locks a binding for a rotation, with what the rotation needs to know of
-- its app registration, Entra tenant and Organization. lease_active is
-- whether another rotation's lease, younger than lease_secs by the
-- database's clock, is still held.
SELECT b.*,
    (b.rotation_started_at IS NOT NULL
        AND b.rotation_started_at > now() - make_interval(secs => sqlc.arg(lease_secs)::integer))::boolean AS lease_active,
    a.object_id, a.app_id, a.display_name AS app_registration_name, a.entra_tenant_id,
    a.deleted_in_entra_at, a.is_entra_connection, a.is_mail_connection, a.write_access, a.team_id, a.team_name,
    t.write_mode, t.password_lifetime_status, t.password_lifetime_days, t.display_name AS entra_tenant_name,
    t.client_id, t.client_secret_key_version, t.client_secret_ciphertext,
    o.name AS organization_name, o.slug AS organization_slug,
    c.key_id AS current_key_id, c.end_at AS current_end_at
FROM rotation_bindings b
JOIN app_registration_view a ON a.id = b.app_registration_id
JOIN entra_tenants t ON t.tenant_id = a.entra_tenant_id
JOIN organizations o ON o.id = b.organization_id
LEFT JOIN binding_client_secrets c ON c.binding_id = b.id AND c.role = 'current'
WHERE b.id = sqlc.arg(id)::uuid
FOR NO KEY UPDATE OF b;

-- name: InsertPendingClientSecret :exec
INSERT INTO rotation_pending_client_secrets (binding_id, key_id, end_at)
VALUES (@binding_id, @key_id, sqlc.narg(end_at)::timestamptz)
ON CONFLICT DO NOTHING;

-- name: DeletePendingClientSecret :exec
DELETE FROM rotation_pending_client_secrets WHERE binding_id = @binding_id AND key_id = @key_id;

-- name: ListPendingClientSecrets :many
SELECT * FROM rotation_pending_client_secrets WHERE binding_id = @binding_id ORDER BY created_at, key_id;

-- name: TakeRotationLease :exec
-- Marks a rotation of the binding as in progress, under its row lock, with
-- the client secret it will ask Graph for.
UPDATE rotation_bindings SET rotation_lease = @lease, rotation_started_at = now(),
    rotation_attempt_name = sqlc.narg(attempt_name)::text, rotation_attempt_end = sqlc.narg(attempt_end)::timestamptz
WHERE id = @id;

-- name: RecordRotationSucceeded :exec
-- Ends a rotation that succeeded. The rotation threshold now counts from
-- the new client secret. A rotation asked for after this one started,
-- such as for a new vault, stays asked for.
UPDATE rotation_bindings SET
    state = 'active', failing_since = NULL, consecutive_failures = 0, last_error = NULL,
    last_attempt_at = now(), last_rotated_at = now(),
    rotation_requested_at = CASE WHEN rotation_requested_at > rotation_started_at THEN rotation_requested_at END,
    vault_verified_at = CASE WHEN @verified::boolean THEN now() ELSE vault_verified_at END,
    rotation_lease = NULL, rotation_started_at = NULL, rotation_attempt_name = NULL, rotation_attempt_end = NULL,
    updated_at = now()
WHERE id = @id;

-- name: RecordRotationFailed :one
-- Ends a rotation that failed, and counts it. The binding becomes failing
-- when failing is set; it stays failing until a rotation succeeds. A
-- requested rotation stays requested.
UPDATE rotation_bindings SET
    consecutive_failures = consecutive_failures + 1,
    last_error = @last_error,
    last_attempt_at = now(),
    state = CASE WHEN @failing::boolean THEN 'failing' ELSE state END,
    failing_since = CASE WHEN @failing::boolean THEN coalesce(failing_since, now()) ELSE failing_since END,
    rotation_lease = NULL, rotation_started_at = NULL, rotation_attempt_name = NULL, rotation_attempt_end = NULL,
    updated_at = now()
WHERE id = @id
RETURNING *;

-- name: ListBindingsDueForRotation :many
-- Bindings a rotation is due for: one was asked for, or the current client
-- secret expires within the binding's effective rotation threshold. A
-- Locked Organization default wins over the binding's own threshold;
-- builtin_threshold_days is the built-in default, for Organizations that
-- never saved theirs. A failing binding is tried again at most once per
-- retry_failing_secs, unless someone asked for a rotation since its last
-- attempt.
SELECT b.id
FROM rotation_bindings b
LEFT JOIN binding_client_secrets c ON c.binding_id = b.id AND c.role = 'current'
LEFT JOIN organization_defaults d ON d.organization_id = b.organization_id
WHERE (
        b.rotation_requested_at IS NOT NULL
        OR (c.end_at IS NOT NULL AND c.end_at <= now() + make_interval(days => CASE
            WHEN d.rotation_threshold_locked THEN d.rotation_threshold_days
            ELSE coalesce(b.rotation_threshold_days, d.rotation_threshold_days, sqlc.arg(builtin_threshold_days)::integer)
        END))
    )
  AND (b.state <> 'failing' OR b.last_attempt_at IS NULL
       OR b.last_attempt_at <= now() - make_interval(secs => sqlc.arg(retry_failing_secs)::integer)
       OR b.rotation_requested_at > b.last_attempt_at)
ORDER BY b.id;

-- name: ListTeamMemberRecipients :many
-- One of the Organization's Teams' members, Team owners included, as
-- notification recipients: each Account's email, or its UPN if it has
-- none. Accounts with neither are left out.
SELECT accounts.id, coalesce(accounts.email, accounts.upn)::text AS address
FROM team_members
JOIN accounts ON accounts.id = team_members.account_id
WHERE team_members.organization_id = $1 AND team_members.team_id = $2
  AND coalesce(accounts.email, accounts.upn) IS NOT NULL
ORDER BY accounts.id;

-- name: ListTrackedKeyIDs :many
-- The key IDs of an app registration's client secrets that a binding
-- tracks, as current, superseded or pending.
SELECT m.key_id FROM binding_client_secrets m WHERE m.app_registration_id = @app_registration_id
UNION
SELECT p.key_id FROM rotation_pending_client_secrets p
JOIN rotation_bindings b ON b.id = p.binding_id
WHERE b.app_registration_id = @app_registration_id;

-- name: LockBindingsForRelease :many
-- Locks an app registration's bindings for releasing it, so no rotation
-- can take a lease meanwhile, and says which are rotating now: held by a
-- lease younger than lease_secs, by the database's clock.
SELECT id,
    (rotation_started_at IS NOT NULL
        AND rotation_started_at > now() - make_interval(secs => sqlc.arg(lease_secs)::integer))::boolean AS rotating
FROM rotation_bindings
WHERE organization_id = @organization_id AND app_registration_id = @app_registration_id
ORDER BY id
FOR UPDATE;
