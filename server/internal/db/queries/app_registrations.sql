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

-- name: TakeRefreshBudget :execrows
-- Takes one refresh from an Entra tenant's or an Account's budget of
-- max_used a minute. It changes no row when the budget is spent; a window
-- that started a minute or more ago starts again.
INSERT INTO refresh_budgets (scope, subject_id, window_started_at, used)
VALUES (@scope, @subject_id, now(), 1)
ON CONFLICT (scope, subject_id) DO UPDATE
SET window_started_at = CASE WHEN refresh_budgets.window_started_at <= now() - interval '1 minute'
        THEN now() ELSE refresh_budgets.window_started_at END,
    used = CASE WHEN refresh_budgets.window_started_at <= now() - interval '1 minute'
        THEN 1 ELSE refresh_budgets.used + 1 END
WHERE refresh_budgets.window_started_at <= now() - interval '1 minute'
   OR refresh_budgets.used < sqlc.arg(max_used)::integer;

-- name: GetRefreshBudgetWait :one
-- How many whole seconds until a spent refresh budget's window starts again.
SELECT greatest(ceil(extract(epoch FROM window_started_at + interval '1 minute' - now())), 1)::integer AS retry_after_seconds
FROM refresh_budgets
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

-- name: ListEntraTenantsWithBindings :many
-- The Entra tenants with at least one Rotation binding on an app
-- registration that isn't deleted in Entra: those a cleanup run re-reads
-- the client secrets of.
SELECT DISTINCT a.entra_tenant_id
FROM rotation_bindings b
JOIN app_registrations a ON a.id = b.app_registration_id
WHERE a.deleted_in_entra_at IS NULL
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
