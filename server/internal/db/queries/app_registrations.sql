-- The mirror of each Entra tenant's app registrations, client secrets and
-- certificates. The worker's sync writes it; the API reads it, always
-- scoped to the Organization, and writes only one app registration a person
-- refreshes or claims (ADR-0001).

-- name: UpsertAppRegistration :one
-- Mirrors one app registration. It returns no row if the Entra tenant has
-- been removed meanwhile. An app registration seen again after being
-- deleted in Entra has been restored, so its deletion is cleared.
INSERT INTO app_registrations (
    organization_id, entra_tenant_id, object_id, app_id, display_name, created_in_entra_at, owner_object_ids
)
SELECT entra_tenants.organization_id, entra_tenants.tenant_id,
    @object_id, @app_id, @display_name, @created_in_entra_at, @owner_object_ids::uuid[]
FROM entra_tenants
WHERE entra_tenants.tenant_id = @entra_tenant_id
ON CONFLICT (entra_tenant_id, object_id) DO UPDATE
SET app_id = EXCLUDED.app_id,
    display_name = EXCLUDED.display_name,
    created_in_entra_at = EXCLUDED.created_in_entra_at,
    owner_object_ids = EXCLUDED.owner_object_ids,
    deleted_in_entra_at = NULL,
    last_synced_at = now()
RETURNING id;

-- name: MarkAppRegistrationDeleted :execrows
UPDATE app_registrations
SET deleted_in_entra_at = now(), last_synced_at = now()
WHERE entra_tenant_id = @entra_tenant_id AND object_id = @object_id AND deleted_in_entra_at IS NULL;

-- name: MarkAppRegistrationsDeletedExcept :execrows
-- A full sync saw every app registration in seen; the rest are gone.
UPDATE app_registrations
SET deleted_in_entra_at = now(), last_synced_at = now()
WHERE entra_tenant_id = @entra_tenant_id
  AND deleted_in_entra_at IS NULL
  AND NOT (object_id = ANY (@seen::uuid[]));

-- name: UpdateAppRegistrationOwners :execrows
-- Sets the Entra owners of the Entra tenant's app registrations from owners,
-- a JSON object of object ID to an array of owner object IDs, changing only
-- those that differ. Delta queries don't report owner changes, so every
-- full sync, and every 15 minutes, reads all owners and applies them this way.
UPDATE app_registrations
SET owner_object_ids = given.owners, last_synced_at = now()
FROM (
    SELECT o.key::uuid AS object_id,
        ARRAY(SELECT e.value::uuid FROM jsonb_array_elements_text(o.value) WITH ORDINALITY AS e(value, n) ORDER BY e.n) AS owners
    FROM jsonb_each(sqlc.arg(owners)::jsonb) AS o
) AS given
WHERE app_registrations.entra_tenant_id = sqlc.arg(entra_tenant_id)::uuid
  AND app_registrations.object_id = given.object_id
  AND app_registrations.owner_object_ids IS DISTINCT FROM given.owners;

-- name: SetAppRegistrationOwners :execrows
-- Sets one of the Organization's app registrations' Entra owners, as just
-- read live.
UPDATE app_registrations
SET owner_object_ids = sqlc.arg(owners)::uuid[], last_synced_at = now()
WHERE organization_id = sqlc.arg(organization_id)::uuid
  AND entra_tenant_id = sqlc.arg(entra_tenant_id)::uuid
  AND object_id = sqlc.arg(object_id)::uuid;

-- name: UpsertClientSecret :exec
INSERT INTO client_secrets (app_registration_id, key_id, display_name, hint, start_at, end_at)
VALUES (@app_registration_id, @key_id, @display_name, @hint, @start_at, @end_at)
ON CONFLICT (app_registration_id, key_id) DO UPDATE
SET display_name = EXCLUDED.display_name,
    hint = EXCLUDED.hint,
    start_at = EXCLUDED.start_at,
    end_at = EXCLUDED.end_at;

-- name: DeleteClientSecretsExcept :execrows
DELETE FROM client_secrets
WHERE app_registration_id = @app_registration_id AND NOT (key_id = ANY (@keep::uuid[]));

-- name: UpsertCertificate :exec
INSERT INTO certificates (app_registration_id, key_id, display_name, end_at)
VALUES (@app_registration_id, @key_id, @display_name, @end_at)
ON CONFLICT (app_registration_id, key_id) DO UPDATE
SET display_name = EXCLUDED.display_name,
    end_at = EXCLUDED.end_at;

-- name: DeleteCertificatesExcept :execrows
DELETE FROM certificates
WHERE app_registration_id = @app_registration_id AND NOT (key_id = ANY (@keep::uuid[]));

-- name: GetAppRegistration :one
-- One of the Organization's app registrations, as the master list shows it.
SELECT * FROM app_registration_view
WHERE organization_id = @organization_id AND id = @id;

-- name: ListClientSecretsOf :many
-- The client secrets of some app registrations, soonest to expire first.
SELECT * FROM client_secret_view
WHERE app_registration_id = ANY (@app_registration_ids::uuid[])
ORDER BY app_registration_id, end_at NULLS LAST, key_id;

-- name: ListCertificatesOf :many
SELECT * FROM certificates
WHERE app_registration_id = ANY (@app_registration_ids::uuid[])
ORDER BY app_registration_id, end_at NULLS LAST, key_id;

-- name: ClaimAppRegistrationRefresh :execrows
-- Claims a refresh of one of the Organization's app registrations: it
-- updates no row if the app registration was refreshed less than
-- interval_seconds ago. A concurrent claim waits for this row's lock and
-- then sees the new refreshed_at, so the limit holds across API replicas.
UPDATE app_registrations
SET refreshed_at = now()
WHERE organization_id = @organization_id AND id = @id
  AND (refreshed_at IS NULL OR refreshed_at <= now() - make_interval(secs => sqlc.arg(interval_seconds)::integer));

-- name: GetAppRegistrationRefreshWait :one
-- How many whole seconds until the app registration may be refreshed again.
SELECT greatest(ceil(extract(epoch FROM
    coalesce(refreshed_at, now()) + make_interval(secs => sqlc.arg(interval_seconds)::integer) - now())), 1)::integer AS retry_after_seconds
FROM app_registrations
WHERE organization_id = @organization_id AND id = @id;

-- name: LockRefreshBudget :one
-- Locks an Entra tenant's or an Account's refresh budget until the
-- transaction ends, creating it full if it's new, and returns when it will
-- be full again with Postgres's clock, so every API replica reads the
-- bucket by the same clock. It reads the clock once it holds the lock, not
-- as of when the transaction began (now()), so a refresh that waited on the
-- lock isn't judged as of before the refreshes it waited for, which would
-- make the bucket look emptier than it is.
INSERT INTO refresh_budgets (scope, subject_id, full_at)
VALUES (@scope, @subject_id, clock_timestamp())
ON CONFLICT (scope, subject_id) DO UPDATE SET full_at = refresh_budgets.full_at
RETURNING full_at, clock_timestamp()::timestamptz AS now;

-- name: SetRefreshBudget :exec
-- Records a refresh budget's next state, once it's locked.
UPDATE refresh_budgets SET full_at = @full_at
WHERE scope = @scope AND subject_id = @subject_id;

-- name: DropAppRegistrationsDeletedBefore :many
-- Deletes up to max_rows app registrations deleted in Entra before
-- deleted_before, with their client secrets, certificates and Notes, and
-- their Rotation bindings with everything those track, and returns what
-- the audit log records of each: bindings lists the bindings deleted, as
-- a JSON array of {id, vaultUri, keyVaultSecretName}, and team_ids the
-- Team that claimed it, if one did: an array of none or one, because sqlc
-- can't tell that a column of a CTE in RETURNING may be NULL. Entra keeps a
-- deleted app registration restorable for 30 days; after that Lookout drops
-- it too.
WITH doomed AS (
    SELECT d.id FROM app_registrations d
    WHERE d.deleted_in_entra_at < @deleted_before
    ORDER BY d.deleted_in_entra_at
    LIMIT sqlc.arg(max_rows)::integer
    FOR UPDATE SKIP LOCKED
), doomed_claims AS (
    SELECT c.app_registration_id, c.team_id FROM claims c WHERE c.app_registration_id IN (SELECT id FROM doomed)
), doomed_bindings AS (
    SELECT b.app_registration_id,
        jsonb_agg(jsonb_build_object('id', b.id, 'vaultUri', b.vault_uri, 'keyVaultSecretName', b.key_vault_secret_name)
            ORDER BY b.created_at, b.id) AS bindings
    FROM rotation_bindings b
    WHERE b.app_registration_id IN (SELECT id FROM doomed)
    GROUP BY b.app_registration_id
)
DELETE FROM app_registrations
USING doomed
LEFT JOIN doomed_bindings ON doomed_bindings.app_registration_id = doomed.id
LEFT JOIN doomed_claims ON doomed_claims.app_registration_id = doomed.id
WHERE app_registrations.id = doomed.id
RETURNING app_registrations.id, app_registrations.organization_id, app_registrations.entra_tenant_id,
    app_registrations.object_id, app_registrations.app_id, app_registrations.display_name,
    app_registrations.deleted_in_entra_at, coalesce(doomed_bindings.bindings, '[]'::jsonb)::jsonb AS bindings,
    array_remove(ARRAY[doomed_claims.team_id], NULL)::uuid[] AS team_ids;

-- name: ListEntraTenantsToReread :many
-- The Entra tenants with at least one app registration, not deleted in
-- Entra, that has a Rotation binding or an addPassword attempt that never
-- resolved: those a cleanup run re-reads the client secrets of, and sweeps
-- for orphaned client secrets.
SELECT DISTINCT a.entra_tenant_id
FROM app_registrations a
WHERE a.deleted_in_entra_at IS NULL
  AND (EXISTS (SELECT 1 FROM rotation_bindings b WHERE b.app_registration_id = a.id)
    OR EXISTS (SELECT 1 FROM client_secret_attempts x WHERE x.app_registration_id = a.id AND x.resolved_at IS NULL))
ORDER BY a.entra_tenant_id;

-- name: ListAppRegistrationsWithBindings :many
-- Up to max_rows of the Entra tenant's app registrations that have a
-- Rotation binding and aren't deleted in Entra, in ID order after after,
-- for a re-read of their client secrets. read_started_at is the
-- database's clock as the batch is listed, before Graph is read.
SELECT a.id, a.object_id, now()::timestamptz AS read_started_at
FROM app_registrations a
WHERE a.entra_tenant_id = @entra_tenant_id
  AND a.deleted_in_entra_at IS NULL
  AND a.id > @after
  AND EXISTS (SELECT 1 FROM rotation_bindings b WHERE b.app_registration_id = a.id)
ORDER BY a.id
LIMIT sqlc.arg(max_rows)::integer;

-- name: LockEntraTenantForReread :one
-- Locks the Entra tenant's row while a re-read of client secrets writes
-- the mirror, and says whether a sync of it is running: started, not
-- finished, and started less than stale_secs ago, after which it's taken
-- to have died. A sync records its start, and its success in the
-- transaction that writes the mirror, on this row, so while the lock is
-- held no sync can start, or finish writing.
SELECT (last_sync_started_at IS NOT NULL
    AND (last_sync_finished_at IS NULL OR last_sync_finished_at < last_sync_started_at)
    AND last_sync_started_at > now() - make_interval(secs => sqlc.arg(stale_secs)::integer))::boolean AS syncing
FROM entra_tenants
WHERE tenant_id = @tenant_id
FOR NO KEY UPDATE;

-- name: DropClientSecretsGoneFromEntra :many
-- Drops from the mirror the client secrets of one app registration that a
-- live read of it no longer lists (keep), and returns their key IDs. One
-- first mirrored at or after mirrored_before is kept: the read may lag the
-- write that created it.
DELETE FROM client_secrets
WHERE app_registration_id = @app_registration_id
  AND NOT (key_id = ANY (@keep::uuid[]))
  AND first_synced_at < @mirrored_before
RETURNING key_id;

-- name: RecordClientSecretsReread :exec
-- Records that a re-read that started at read_started_at read the app
-- registration's client secrets, unless a later one already has.
UPDATE app_registrations
SET client_secrets_reread_at = greatest(client_secrets_reread_at, sqlc.arg(read_started_at)::timestamptz)
WHERE id = @id;

-- name: GetAppRegistrationSummary :one
-- The Overview's counts, in an Organization or, when team_id isn't NULL,
-- one Team's claimed app registrations, as of now, looking ahead to until.
--   - Client secrets: those on app registrations that still exist in Entra
--     and aren't a connection's, superseded ones left out. Of them, the
--     unmanaged ones attention_client_secret_view defines that have expired
--     (end_at at or before now) or are expiring (after now, at or before
--     until), as ListDigestAttention counts them; the active ones, which
--     haven't expired, and those of them that are unmanaged; and the
--     orphaned ones still in Entra, as
--     attention_orphaned_client_secret_view defines them. Each time
--     compares as the master list's filters do.
--   - Superseded client secrets: those a Rotation binding has replaced that
--     are still in Entra and haven't expired, so still work.
--   - App registrations: all of them, as the master list counts them, those
--     that aren't managed, and those with each kind of client secret above.
--   - Rotation bindings, and those Broken, failing and paused, as
--     ListDigestAttention counts them, and the app registrations with any
--     of those; and those whose current client secret crosses its rotation
--     threshold by until, as ListUpcomingRotations lists them, and the app
--     registrations with any.
--   - The Entra tenants the app registrations are in.
-- team_found is false if team_id isn't one of the Organization's Teams.
WITH apps AS (
    SELECT a.id, a.entra_tenant_id, a.managed,
        (a.deleted_in_entra_at IS NULL AND NOT a.is_entra_connection AND NOT a.is_mail_connection AND NOT a.is_key_vault_connection) AS in_entra
    FROM app_registration_view a
    WHERE a.organization_id = @organization_id
      AND (sqlc.narg(team_id)::uuid IS NULL OR a.team_id = sqlc.narg(team_id)::uuid)
), secrets AS (
    SELECT s.managed, s.end_at
    FROM client_secret_view s
    JOIN apps a ON a.id = s.app_registration_id
    WHERE a.in_entra AND NOT s.superseded
), attention AS (
    SELECT c.app_registration_id, c.end_at <= sqlc.arg(now)::timestamptz AS expired
    FROM attention_client_secret_view c
    WHERE c.organization_id = @organization_id
      AND (sqlc.narg(team_id)::uuid IS NULL OR c.team_id = sqlc.narg(team_id)::uuid)
      AND c.end_at <= sqlc.arg(until)::timestamptz
), orphans AS (
    SELECT o.app_registration_id
    FROM attention_orphaned_client_secret_view o
    WHERE o.organization_id = @organization_id
      AND (sqlc.narg(team_id)::uuid IS NULL OR o.team_id = sqlc.narg(team_id)::uuid)
), superseded AS (
    -- OFFSET 0 keeps Postgres from turning the EXISTS into a join, whose
    -- matches by app registration and key ID together it judges at about
    -- one row: it would then scan every app registration for each client
    -- secret. As it is, it looks each one up through its index.
    SELECT c.app_registration_id
    FROM binding_client_secrets c
    JOIN apps a ON a.id = c.app_registration_id
    WHERE a.in_entra AND c.role = 'superseded'
      AND EXISTS (
          SELECT 1 FROM client_secrets s
          WHERE s.app_registration_id = c.app_registration_id AND s.key_id = c.key_id
            AND (s.end_at IS NULL OR s.end_at > sqlc.arg(now)::timestamptz)
          OFFSET 0)
), rotating AS (
    SELECT b.app_registration_id
    FROM rotation_bindings b
    JOIN apps a ON a.id = b.app_registration_id
    JOIN binding_client_secrets c ON c.binding_id = b.id AND c.role = 'current'
    LEFT JOIN organization_defaults d ON d.organization_id = b.organization_id
    WHERE b.organization_id = @organization_id
      AND c.end_at IS NOT NULL AND b.paused_at IS NULL AND b.broken_at IS NULL
      AND c.end_at - make_interval(hours => 24 * CASE WHEN d.rotation_threshold_locked THEN d.rotation_threshold_days
          ELSE coalesce(b.rotation_threshold_days, d.rotation_threshold_days, sqlc.arg(builtin_threshold_days)::integer)
          END) <= sqlc.arg(until)::timestamptz
), bindings AS (
    SELECT b.app_registration_id, b.state
    FROM rotation_bindings b
    JOIN apps a ON a.id = b.app_registration_id
    WHERE b.organization_id = @organization_id
)
SELECT
    (SELECT count(*) FROM secrets)::integer AS client_secrets,
    (SELECT count(*) FROM attention WHERE expired)::integer AS expired_unmanaged,
    (SELECT count(*) FROM attention WHERE NOT expired)::integer AS expiring_unmanaged,
    (SELECT count(*) FROM secrets
        WHERE end_at IS NULL OR end_at > sqlc.arg(now)::timestamptz)::integer AS active,
    (SELECT count(*) FROM secrets
        WHERE NOT managed AND (end_at IS NULL OR end_at > sqlc.arg(now)::timestamptz))::integer AS unmanaged_active,
    (SELECT count(*) FROM orphans)::integer AS orphaned,
    (SELECT count(*) FROM superseded)::integer AS superseded,
    (SELECT count(*) FROM apps)::integer AS app_registrations,
    (SELECT count(*) FROM apps WHERE NOT managed)::integer AS unmanaged_app_registrations,
    (SELECT count(DISTINCT app_registration_id) FROM attention WHERE expired)::integer AS with_expired_unmanaged,
    (SELECT count(DISTINCT app_registration_id) FROM attention WHERE NOT expired)::integer AS with_expiring_unmanaged,
    (SELECT count(DISTINCT app_registration_id) FROM orphans)::integer AS with_orphaned,
    (SELECT count(DISTINCT app_registration_id) FROM bindings
        WHERE state IN ('broken', 'failing', 'paused'))::integer AS with_binding_attention,
    (SELECT count(DISTINCT app_registration_id) FROM superseded)::integer AS with_superseded,
    (SELECT count(DISTINCT app_registration_id) FROM rotating)::integer AS with_rotating,
    (SELECT count(*) FROM bindings)::integer AS rotation_bindings,
    (SELECT count(*) FROM rotating)::integer AS rotating,
    (SELECT count(*) FROM bindings WHERE state = 'broken')::integer AS broken,
    (SELECT count(*) FROM bindings WHERE state = 'failing')::integer AS failing,
    (SELECT count(*) FROM bindings WHERE state = 'paused')::integer AS paused,
    (SELECT count(DISTINCT entra_tenant_id) FROM apps)::integer AS entra_tenants,
    (sqlc.narg(team_id)::uuid IS NULL OR EXISTS (
        SELECT 1 FROM teams t WHERE t.id = sqlc.narg(team_id)::uuid AND t.organization_id = @organization_id
    ))::boolean AS team_found;
