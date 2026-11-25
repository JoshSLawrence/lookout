-- Registered vaults (GLOSSARY.md, ADR-0013). Every query takes the
-- Organization's ID. Package keyvaults changes them under the
-- Organization's lock (tenancy.LockAsAdmin).

-- name: GetRegisteredVaultConnection :one
-- A Registered vault's name, and the connection it's reached with: the Key
-- Vault connection with key_vault_connection_id, or, if that's NULL, the Entra
-- connection of the Entra tenant tenant_id, whose display name it has. Which
-- it is decides the AAD its client secret opens with.
SELECT v.name, v.key_vault_connection_id,
    coalesce(k.tenant_id, t.tenant_id)::uuid AS tenant_id,
    coalesce(k.display_name, t.display_name)::text AS display_name,
    coalesce(k.client_id, t.client_id)::uuid AS client_id,
    coalesce(k.client_secret_key_version, t.client_secret_key_version)::integer AS client_secret_key_version,
    coalesce(k.client_secret_ciphertext, t.client_secret_ciphertext)::bytea AS client_secret_ciphertext,
    k.client_secret_unreadable_at
FROM registered_vaults v
LEFT JOIN key_vault_connections k ON k.id = v.key_vault_connection_id AND k.organization_id = v.organization_id
LEFT JOIN entra_tenants t ON t.tenant_id = v.entra_tenant_id AND t.organization_id = v.organization_id
WHERE v.organization_id = @organization_id AND v.id = @id;

-- name: ListRegisteredVaults :many
-- The Organization's Registered vaults, or only the one with this id, with
-- each one's connection, and the Rotation bindings at its vault URI,
-- counted: those on it, and those that reach it as an unregistered vault.
-- last_written_at is the last write by a binding on it; one moved there
-- that hasn't written since (vault_verified_at is NULL) wrote elsewhere.
SELECT sqlc.embed(v), coalesce(k.display_name, t.display_name)::text AS connection_name,
    coalesce(k.tenant_id, t.tenant_id)::uuid AS connection_tenant_id, coalesce(k.client_id, t.client_id)::uuid AS client_id,
    n.bindings, n.failing, n.unregistered, w.last_written_at
FROM registered_vaults v
LEFT JOIN key_vault_connections k ON k.id = v.key_vault_connection_id AND k.organization_id = v.organization_id
LEFT JOIN entra_tenants t ON t.tenant_id = v.entra_tenant_id AND t.organization_id = v.organization_id
CROSS JOIN LATERAL (
    SELECT count(*) FILTER (WHERE b.registered_vault_id = v.id)::bigint AS bindings,
        count(*) FILTER (WHERE b.registered_vault_id = v.id AND b.state = 'failing')::bigint AS failing,
        count(*) FILTER (WHERE b.registered_vault_id IS NULL)::bigint AS unregistered
    FROM rotation_bindings b
    WHERE b.organization_id = v.organization_id AND b.vault_uri = v.vault_uri
) n
LEFT JOIN LATERAL (
    SELECT b.last_rotated_at AS last_written_at
    FROM rotation_bindings b
    WHERE b.registered_vault_id = v.id AND b.vault_verified_at IS NOT NULL AND b.last_rotated_at IS NOT NULL
    ORDER BY b.last_rotated_at DESC
    LIMIT 1
) w ON true
WHERE v.organization_id = @organization_id
  AND (sqlc.narg(id)::uuid IS NULL OR v.id = sqlc.narg(id)::uuid)
ORDER BY lower(v.name), v.id;

-- name: ListRegisteredVaultTeams :many
-- The Teams some Registered vaults are each shared with, or, for one shared
-- with all Teams, only those last selected, by name.
SELECT s.registered_vault_id, t.id, t.name
FROM registered_vault_teams s
JOIN teams t ON t.organization_id = s.organization_id AND t.id = s.team_id
WHERE s.organization_id = @organization_id AND s.registered_vault_id = ANY (@ids::uuid[])
ORDER BY lower(t.name), t.id;

-- name: CountRegisteredVaultBindingsByTeam :many
-- The Rotation bindings on a Registered vault, counted per Team, most
-- first. A binding's app registration is always claimed.
SELECT t.id, t.name, count(*)::bigint AS bindings
FROM rotation_bindings b
JOIN claims c ON c.app_registration_id = b.app_registration_id
JOIN teams t ON t.id = c.team_id
WHERE b.organization_id = @organization_id AND b.registered_vault_id = @id::uuid
GROUP BY t.id, t.name
ORDER BY count(*) DESC, lower(t.name), t.id;

-- name: ListBindingsAtVaultURI :many
-- The Rotation bindings that write to a vault URI: those not on a
-- Registered vault first, then failing and broken ones, then by app
-- registration. total counts every one, before the limit.
SELECT b.id, b.app_registration_id, a.display_name AS app_registration_name,
    e.tenant_id AS entra_tenant_id, e.display_name AS entra_tenant_name,
    t.id AS team_id, t.name AS team_name, b.key_vault_secret_name, b.state,
    (b.registered_vault_id IS NOT NULL)::boolean AS registered,
    count(*) OVER ()::bigint AS total
FROM rotation_bindings b
JOIN app_registrations a ON a.id = b.app_registration_id
JOIN entra_tenants e ON e.tenant_id = a.entra_tenant_id
LEFT JOIN claims c ON c.app_registration_id = b.app_registration_id
LEFT JOIN teams t ON t.id = c.team_id
WHERE b.organization_id = @organization_id AND b.vault_uri = @vault_uri
ORDER BY b.registered_vault_id IS NOT NULL, b.state NOT IN ('failing', 'broken'),
    lower(a.display_name), b.key_vault_secret_name, b.id
LIMIT sqlc.arg(page_size);

-- name: ListRegisteredVaultsByID :many
-- What Teams see of some Registered vaults that their Rotation bindings are
-- on: their names, and when their connections last changed, if they have.
SELECT id, name, connection_changed_at
FROM registered_vaults
WHERE organization_id = @organization_id AND id = ANY (@ids::uuid[]);

-- name: GetVaultForTeam :one
-- A Registered vault, by its ID or else by its vault URI, and whether it's
-- shared with the Team: with all Teams, or with this one as one of those
-- selected.
SELECT v.id, v.name, v.vault_uri,
    (v.shared_with_all_teams OR EXISTS (
        SELECT 1 FROM registered_vault_teams s
        WHERE s.registered_vault_id = v.id AND s.organization_id = v.organization_id AND s.team_id = @team_id
    ))::boolean AS shared
FROM registered_vaults v
WHERE v.organization_id = @organization_id
  AND CASE WHEN sqlc.narg(id)::uuid IS NOT NULL THEN v.id = sqlc.narg(id)::uuid ELSE v.vault_uri = sqlc.narg(vault_uri)::text END;

-- name: ListVaultsForTeam :many
-- The Registered vaults shared with a Team (GetVaultForTeam), by name.
SELECT v.id, v.name, v.vault_uri, v.shared_with_all_teams
FROM registered_vaults v
WHERE v.organization_id = @organization_id
  AND (v.shared_with_all_teams OR EXISTS (
        SELECT 1 FROM registered_vault_teams s
        WHERE s.registered_vault_id = v.id AND s.organization_id = v.organization_id AND s.team_id = @team_id
  ))
ORDER BY lower(v.name), v.id;

-- name: RegisteredVaultTaken :one
-- Whether the Organization has a Registered vault with this vault URI, and
-- one with this name, ignoring case.
SELECT EXISTS (SELECT 1 FROM registered_vaults v WHERE v.organization_id = @organization_id AND v.vault_uri = @vault_uri)::boolean AS uri_taken,
    EXISTS (SELECT 1 FROM registered_vaults v WHERE v.organization_id = @organization_id AND lower(v.name) = lower(@name))::boolean AS name_taken;

-- name: InsertRegisteredVault :one
-- Registers a vault that a test has just reached with its connection: one of
-- entra_tenant_id and key_vault_connection_id.
INSERT INTO registered_vaults (
    organization_id, name, vault_uri, entra_tenant_id, key_vault_connection_id, shared_with_all_teams, created_by, last_tested_at, last_tested_client_id
) VALUES (
    @organization_id, @name, @vault_uri, sqlc.narg(entra_tenant_id)::uuid, sqlc.narg(key_vault_connection_id)::uuid,
    @shared_with_all_teams, @created_by, clock_timestamp(), @tested_client_id::uuid
)
RETURNING *;

-- name: GetRegisteredVault :one
SELECT * FROM registered_vaults WHERE organization_id = @organization_id AND id = @id;

-- name: GetRegisteredVaultForUpdate :one
SELECT * FROM registered_vaults WHERE organization_id = @organization_id AND id = @id FOR UPDATE;

-- name: UpdateRegisteredVault :exec
-- Changes a Registered vault, or who it's shared with, but never its vault
-- URI. A new connection, of either kind, is one a test has just reached the
-- vault with, using tested_client_id.
--
-- connection_changed_at is when the connection changed under the
-- Organization's lock, not when the transaction began: a rotation that
-- wrote with the old connection and recorded it while this waited for the
-- lock did so before, so doesn't verify the new one. It's before the commit,
-- which RecordRotationSucceeded allows for.
UPDATE registered_vaults SET
    version = version + 1,
    name = @name,
    shared_with_all_teams = @shared_with_all_teams,
    connection_changed_at = CASE WHEN @connection_changed::boolean THEN clock_timestamp() ELSE connection_changed_at END,
    last_tested_at = CASE WHEN @connection_changed::boolean THEN clock_timestamp() ELSE last_tested_at END,
    last_tested_client_id = CASE WHEN @connection_changed::boolean THEN sqlc.narg(tested_client_id)::uuid ELSE last_tested_client_id END,
    last_test_problem = CASE WHEN @connection_changed::boolean THEN NULL ELSE last_test_problem END,
    first_failure_at = CASE WHEN @connection_changed::boolean THEN NULL ELSE first_failure_at END,
    failing_since = CASE WHEN @connection_changed::boolean THEN NULL ELSE failing_since END,
    connection_check_asked_at = CASE WHEN @connection_changed::boolean THEN NULL ELSE connection_check_asked_at END,
    entra_tenant_id = sqlc.narg(entra_tenant_id)::uuid,
    key_vault_connection_id = sqlc.narg(key_vault_connection_id)::uuid,
    updated_at = now()
WHERE organization_id = @organization_id AND id = @id;

-- name: ShareRegisteredVault :exec
INSERT INTO registered_vault_teams (registered_vault_id, team_id, organization_id)
SELECT @registered_vault_id, unnest(@team_ids::uuid[]), @organization_id;

-- name: UnshareRegisteredVault :exec
DELETE FROM registered_vault_teams
WHERE organization_id = @organization_id AND registered_vault_id = @registered_vault_id AND team_id = ANY (@team_ids::uuid[]);

-- name: ListTeamsByID :many
-- Those of some Teams that are the Organization's.
SELECT id, name FROM teams
WHERE organization_id = @organization_id AND id = ANY (@ids::uuid[])
ORDER BY lower(name), id;

-- name: DeleteRegisteredVault :exec
-- Removes a Registered vault and, by cascade, its sharing. The foreign key
-- from rotation_bindings refuses it while one is on it.
DELETE FROM registered_vaults WHERE organization_id = @organization_id AND id = @id;

-- name: GetRegisteredVaultHealth :one
-- A Registered vault's last test, with its connection, and the client ID that
-- has now: what the test was of, unless they differ; when its Key Vault
-- connection, if that's what it is, was last checked; and when an Organization
-- admin last saved its connection's client secret, which a self-rotation doesn't
-- change.
SELECT v.organization_id, v.name, v.vault_uri, v.entra_tenant_id, v.key_vault_connection_id,
    coalesce(k.client_id, t.client_id)::uuid AS client_id,
    v.last_tested_at, v.last_tested_client_id, v.last_test_problem, v.first_failure_at, v.failing_since,
    k.last_checked_at AS connection_checked_at,
    coalesce(k.client_secret_set_at, t.client_secret_set_at)::timestamptz AS client_secret_set_at
FROM registered_vaults v
LEFT JOIN key_vault_connections k ON k.id = v.key_vault_connection_id AND k.organization_id = v.organization_id
LEFT JOIN entra_tenants t ON t.tenant_id = v.entra_tenant_id AND t.organization_id = v.organization_id
WHERE v.organization_id = @organization_id AND v.id = @id;

-- name: GetRegisteredVaultOrganization :one
-- For the worker, whose checks of vaults name only the vault.
SELECT organization_id FROM registered_vaults WHERE id = @id;

-- name: GetRegisteredVaultHealthForUpdate :one
-- GetRegisteredVaultHealth, locking the vault so that a test is recorded after
-- the one before it. connection_worked_at is when its connection last came to get
-- a token after it was failing, or was given a client secret that got one; or,
-- until this Lookout has checked or synced it, when it last did get one.
SELECT v.organization_id, v.name, v.vault_uri, v.entra_tenant_id, v.key_vault_connection_id,
    coalesce(k.client_id, t.client_id)::uuid AS client_id,
    v.last_tested_at, v.last_tested_client_id, v.last_test_problem, v.first_failure_at, v.failing_since, v.connection_check_asked_at, v.last_test_no_token, v.failing_own,
    k.last_checked_at AS connection_checked_at,
    coalesce(k.client_secret_set_at, t.client_secret_set_at)::timestamptz AS client_secret_set_at,
    greatest(coalesce(k.working_since, k.last_checked_at), coalesce(t.sync_working_since, t.last_sync_succeeded_at),
        k.client_secret_set_at, t.client_secret_set_at)::timestamptz AS connection_worked_at
FROM registered_vaults v
LEFT JOIN key_vault_connections k ON k.id = v.key_vault_connection_id AND k.organization_id = v.organization_id
LEFT JOIN entra_tenants t ON t.tenant_id = v.entra_tenant_id AND t.organization_id = v.organization_id
WHERE v.organization_id = @organization_id AND v.id = @id
FOR NO KEY UPDATE OF v;

-- name: GetClock :one
-- Now, by the database's clock, which every process that records a test shares.
SELECT clock_timestamp()::timestamptz AS now;

-- name: RecordRegisteredVaultTest :exec
-- Stores a test of a vault with its connection, when that had client_id. The
-- caller has locked the vault (GetRegisteredVaultHealthForUpdate), and then read
-- tested_at (GetClock).
UPDATE registered_vaults SET
    last_tested_at = @tested_at::timestamptz, last_tested_client_id = @client_id::uuid, last_test_problem = sqlc.narg(problem)::text,
    first_failure_at = sqlc.narg(first_failure_at)::timestamptz, failing_since = sqlc.narg(failing_since)::timestamptz,
    connection_check_asked_at = sqlc.narg(connection_check_asked_at)::timestamptz,
    last_test_no_token = @no_token::boolean, failing_own = @own::boolean
WHERE organization_id = @organization_id AND id = @id;

-- name: GetRegisteredVaultForEmail :one
-- What an email about a Registered vault's health says, and what decides
-- whether one is due: its last test, as it's just been stored, under the
-- vault's lock, and what Organization admins were last emailed. folded means
-- it got no token, and its connection may be to blame: a Key Vault connection
-- that gets none either, or hasn't been checked since the vault came to get
-- none, or an Entra connection whose sync fails, whose client secret is
-- unreadable or expired, or that hasn't synced since, by more than how long a
-- token that Entra gave before then works for; or, whatever its connection's
-- checks find, one that Entra has given none for less than no_token_secs, as a
-- connection's check can meet a moment that its vault's doesn't. It covers
-- whatever ListConnectionAttention folds a vault for.
SELECT v.name, v.vault_uri, v.entra_tenant_id, v.key_vault_connection_id,
    coalesce(k.tenant_id, t.tenant_id)::uuid AS connection_tenant_id,
    coalesce(k.display_name, t.display_name)::text AS connection_name,
    coalesce(k.client_id, t.client_id)::uuid AS client_id,
    v.last_tested_at, v.last_tested_client_id, v.last_test_problem, v.first_failure_at, v.failing_since,
    v.failing_notified_at, v.notified_failing_since, v.recovered_notified_at,
    o.name AS organization_name, o.slug AS organization_slug,
    coalesce(v.last_test_problem IN ('connection', 'client_secret_unreadable') AND ((
        coalesce(v.last_test_no_token, true) AND v.connection_check_asked_at > v.last_tested_at - make_interval(secs => sqlc.arg(no_token_secs)::double precision)
    ) OR CASE WHEN k.id IS NOT NULL THEN k.last_check_problem IS NOT NULL OR k.client_secret_unreadable_at IS NOT NULL
            OR k.last_checked_at IS NULL OR k.last_checked_at < v.connection_check_asked_at
        ELSE t.client_secret_unreadable_at IS NOT NULL
            OR t.last_sync_succeeded_at IS NULL OR t.last_sync_error_at > t.last_sync_succeeded_at
            OR t.last_sync_succeeded_at < v.connection_check_asked_at + make_interval(secs => sqlc.arg(token_secs)::double precision)
            OR EXISTS (SELECT 1 FROM connection_self_rotations r
                WHERE r.connection = 'entra' AND r.entra_tenant_id = t.tenant_id AND r.end_at < v.last_tested_at)
    END), false)::boolean AS folded
FROM registered_vaults v
JOIN organizations o ON o.id = v.organization_id
LEFT JOIN key_vault_connections k ON k.id = v.key_vault_connection_id AND k.organization_id = v.organization_id
LEFT JOIN entra_tenants t ON t.tenant_id = v.entra_tenant_id AND t.organization_id = v.organization_id
WHERE v.organization_id = @organization_id AND v.id = @id;

-- name: SetRegisteredVaultEmailed :exec
-- Stores what Organization admins were last emailed about the vault's health,
-- in the transaction that records the email.
UPDATE registered_vaults SET
    failing_notified_at = sqlc.narg(failing_notified_at)::timestamptz,
    notified_failing_since = sqlc.narg(notified_failing_since)::timestamptz,
    recovered_notified_at = sqlc.narg(recovered_notified_at)::timestamptz
WHERE organization_id = @organization_id AND id = @id;

-- name: CountRotationsReaching :one
-- The Rotation bindings on a Registered vault, or, for a Key Vault connection,
-- on the Registered vaults it reaches and on unregistered vaults that record
-- it, counted, and when the first of them is due to rotate, as
-- ListDueHeadsUps: none while paused or broken, and the zero time if none is.
SELECT count(*)::bigint AS bindings,
    count(*) FILTER (WHERE b.registered_vault_id IS NULL)::bigint AS unregistered,
    coalesce(min(c.end_at - make_interval(hours => 24 * CASE WHEN d.rotation_threshold_locked THEN d.rotation_threshold_days
        ELSE coalesce(b.rotation_threshold_days, d.rotation_threshold_days, sqlc.arg(builtin_threshold_days)::integer) END))
        FILTER (WHERE b.paused_at IS NULL AND b.broken_at IS NULL), '0001-01-01 00:00:00+00')::timestamptz AS next_rotation_at
FROM rotation_bindings b
LEFT JOIN registered_vaults v ON v.id = b.registered_vault_id AND v.organization_id = b.organization_id
LEFT JOIN binding_client_secrets c ON c.binding_id = b.id AND c.role = 'current'
LEFT JOIN organization_defaults d ON d.organization_id = b.organization_id
WHERE b.organization_id = @organization_id
  AND (b.registered_vault_id = sqlc.narg(registered_vault_id)::uuid
    OR v.key_vault_connection_id = sqlc.narg(key_vault_connection_id)::uuid
    OR b.vault_key_vault_connection_id = sqlc.narg(key_vault_connection_id)::uuid);

-- name: ListRegisteredVaultsDueCheck :many
-- The Registered vaults, of every Organization, that are due a check at now,
-- or only the one with this id: those never tested with the client ID their
-- connection has now, those whose last test is older than its outcome allows,
-- and those not tested since the first failure was old enough for another to
-- count, however often they were before. And those that last got no token, and
-- weren't tested since an Organization admin saved their connection's client
-- secret, or only while Entra might have refused it for being new, which is over
-- (vaulthealth.JustSavedFor). Longest ago first.
SELECT v.id
FROM registered_vaults v
LEFT JOIN key_vault_connections k ON k.id = v.key_vault_connection_id AND k.organization_id = v.organization_id
LEFT JOIN entra_tenants t ON t.tenant_id = v.entra_tenant_id AND t.organization_id = v.organization_id
WHERE (sqlc.narg(id)::uuid IS NULL OR v.id = sqlc.narg(id)::uuid)
  AND (v.last_tested_at IS NULL
    OR v.last_tested_client_id IS DISTINCT FROM coalesce(k.client_id, t.client_id)
    OR v.last_tested_at <= sqlc.arg(now)::timestamptz - make_interval(secs => CASE
        WHEN v.last_test_problem IS NULL THEN sqlc.arg(check_every_secs)::double precision
        WHEN v.failing_since IS NULL THEN sqlc.arg(retry_secs)::double precision
        ELSE sqlc.arg(recheck_failing_secs)::double precision END)
    OR (v.last_test_problem IS NOT NULL AND v.failing_since IS NULL
        AND v.first_failure_at <= sqlc.arg(now)::timestamptz - make_interval(secs => sqlc.arg(retry_secs)::double precision)
        AND v.last_tested_at < v.first_failure_at + make_interval(secs => sqlc.arg(retry_secs)::double precision))
    OR (v.last_test_problem IN ('connection', 'client_secret_unreadable')
        AND (v.last_tested_at < coalesce(k.client_secret_set_at, t.client_secret_set_at)
          OR (v.last_tested_at < coalesce(k.client_secret_set_at, t.client_secret_set_at) + make_interval(secs => sqlc.arg(just_saved_secs)::double precision)
            AND coalesce(k.client_secret_set_at, t.client_secret_set_at) <= sqlc.arg(now)::timestamptz - make_interval(secs => sqlc.arg(just_saved_secs)::double precision)))))
ORDER BY v.last_tested_at NULLS FIRST, v.id
LIMIT sqlc.arg(max_rows);

-- name: ListVaultsFailingForConnection :many
-- The Registered vaults reached with a Key Vault connection that are failing
-- for want of a token, or of its client secret.
SELECT id FROM registered_vaults
WHERE organization_id = @organization_id AND key_vault_connection_id = @key_vault_connection_id::uuid
  AND failing_since IS NOT NULL AND last_test_problem IN ('connection', 'client_secret_unreadable')
ORDER BY id;

-- name: ListRegisteredVaultsUsingTenant :many
-- The names of the Registered vaults reached with an Entra tenant's Entra
-- connection.
SELECT name FROM registered_vaults
WHERE organization_id = @organization_id AND entra_tenant_id = @entra_tenant_id::uuid
ORDER BY lower(name), id;

-- Unregistered vaults: what the Organization allows of them, and which its
-- Rotation bindings use.

-- name: GetKeyVaultSettings :one
-- The Organization's setting for unregistered vaults, and the connection it
-- names, if it names one rather than each app registration's own Entra
-- tenant's: the Entra connection of an Entra tenant, or a Key Vault
-- connection.
SELECT o.unregistered_vaults, o.unregistered_vault_entra_tenant_id, o.unregistered_vault_key_vault_connection_id, o.unregistered_vaults_version,
    t.display_name AS entra_tenant_name, k.display_name AS key_vault_connection_name, k.tenant_id AS key_vault_connection_tenant_id
FROM organizations o
LEFT JOIN entra_tenants t ON t.tenant_id = o.unregistered_vault_entra_tenant_id AND t.organization_id = o.id
LEFT JOIN key_vault_connections k ON k.id = o.unregistered_vault_key_vault_connection_id AND k.organization_id = o.id
WHERE o.id = @organization_id;

-- name: SetKeyVaultSettings :exec
-- Changes no Rotation binding: each keeps the connection it recorded.
UPDATE organizations SET
    unregistered_vaults = @unregistered_vaults,
    unregistered_vault_entra_tenant_id = sqlc.narg(unregistered_vault_entra_tenant_id)::uuid,
    unregistered_vault_key_vault_connection_id = sqlc.narg(unregistered_vault_key_vault_connection_id)::uuid,
    unregistered_vaults_version = unregistered_vaults_version + 1
WHERE id = @organization_id;

-- name: CountUnregisteredBindings :one
SELECT count(*)::bigint FROM rotation_bindings WHERE organization_id = @organization_id AND registered_vault_id IS NULL;

-- name: ListUnregisteredVaults :many
-- The vault URIs that the Organization's Rotation bindings on unregistered
-- vaults write to, the most used first, each with the Registered vault that
-- has it, if one does. total counts them all, and total_bindings the
-- bindings on them, before the limit.
SELECT u.vault_uri, u.bindings, v.id AS registered_vault_id, v.name AS registered_vault_name,
    count(*) OVER ()::bigint AS total, (sum(u.bindings) OVER ())::bigint AS total_bindings
FROM (
    SELECT b.vault_uri, count(*)::bigint AS bindings
    FROM rotation_bindings b
    WHERE b.organization_id = @organization_id AND b.registered_vault_id IS NULL
    GROUP BY b.vault_uri
) u
LEFT JOIN registered_vaults v ON v.organization_id = @organization_id AND v.vault_uri = u.vault_uri
ORDER BY u.bindings DESC, u.vault_uri
LIMIT sqlc.arg(page_size);

-- name: ListUnregisteredVaultConnections :many
-- The connections that Rotation bindings reach some unregistered vaults
-- with, by name: the one each recorded, a Key Vault connection or an Entra
-- tenant's Entra connection, or its app registration's own Entra tenant's.
SELECT DISTINCT b.vault_uri, k.id AS key_vault_connection_id,
    coalesce(k.tenant_id, t.tenant_id)::uuid AS connection_tenant_id, coalesce(k.display_name, t.display_name)::text AS display_name,
    lower(coalesce(k.display_name, t.display_name)) AS sort_name
FROM rotation_bindings b
JOIN app_registrations a ON a.id = b.app_registration_id
LEFT JOIN key_vault_connections k ON k.id = b.vault_key_vault_connection_id AND k.organization_id = b.organization_id
LEFT JOIN entra_tenants t ON k.id IS NULL AND t.organization_id = b.organization_id
    AND t.tenant_id = coalesce(b.vault_entra_tenant_id, a.entra_tenant_id)
WHERE b.organization_id = @organization_id AND b.registered_vault_id IS NULL AND b.vault_uri = ANY (@vault_uris::text[])
  AND (k.id IS NOT NULL OR t.tenant_id IS NOT NULL)
ORDER BY b.vault_uri, sort_name, connection_tenant_id, key_vault_connection_id;

-- name: ListUnregisteredVaultTeams :many
-- The Teams whose Rotation bindings write to some unregistered vaults, by
-- name.
SELECT DISTINCT b.vault_uri, t.id, t.name, lower(t.name) AS sort_name
FROM rotation_bindings b
JOIN claims c ON c.app_registration_id = b.app_registration_id
JOIN teams t ON t.id = c.team_id
WHERE b.organization_id = @organization_id AND b.registered_vault_id IS NULL AND b.vault_uri = ANY (@vault_uris::text[])
ORDER BY b.vault_uri, sort_name, t.id;

-- name: CountBindingsRecordingTenantByTeam :many
-- The Rotation bindings on unregistered vaults that an Entra tenant's Entra
-- connection reaches, and whose app registrations are in another, counted
-- per Team, most first. Removing the Entra tenant removes those in it.
-- teams counts the Teams, before the limit.
SELECT t.name, count(*)::bigint AS bindings, count(*) OVER ()::bigint AS teams
FROM rotation_bindings b
JOIN app_registrations a ON a.id = b.app_registration_id
JOIN claims c ON c.app_registration_id = b.app_registration_id
JOIN teams t ON t.id = c.team_id
WHERE b.organization_id = @organization_id AND b.vault_entra_tenant_id = @entra_tenant_id::uuid AND a.entra_tenant_id <> @entra_tenant_id::uuid
GROUP BY t.id, t.name
ORDER BY count(*) DESC, lower(t.name), t.id
LIMIT sqlc.arg(page_size);

-- name: ListAppsRecordingTenant :many
-- The app registrations of those bindings, by name. apps counts them, and
-- bindings the bindings, before the limit.
SELECT a.display_name, count(*) OVER ()::bigint AS apps, (sum(count(*)) OVER ())::bigint AS bindings
FROM rotation_bindings b
JOIN app_registrations a ON a.id = b.app_registration_id
WHERE b.organization_id = @organization_id AND b.vault_entra_tenant_id = @entra_tenant_id::uuid AND a.entra_tenant_id <> @entra_tenant_id::uuid
GROUP BY a.id, a.display_name
ORDER BY lower(a.display_name), a.id
LIMIT sqlc.arg(page_size);
