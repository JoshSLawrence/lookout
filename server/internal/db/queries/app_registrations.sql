-- The mirror of each Entra tenant's app registrations, client secrets and
-- certificates. The worker's sync writes it; the API only reads it, always
-- scoped to the Organization.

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

-- name: ListAppRegistrations :many
-- One page of the Organization's app registrations, by display name, after
-- the cursor (the last row of the previous page), optionally in one Entra
-- tenant. is_entra_connection flags an Entra connection's own app
-- registration, by client ID; lookout_is_owner says whether the
-- connection's service principal is among its Entra owners.
SELECT app_registrations.*, lower(app_registrations.display_name)::text AS sort_name,
    (app_registrations.app_id = entra_tenants.client_id)::boolean AS is_entra_connection,
    (entra_tenants.service_principal_id IS NOT NULL
        AND entra_tenants.service_principal_id = ANY (app_registrations.owner_object_ids))::boolean AS lookout_is_owner
FROM app_registrations
JOIN entra_tenants ON entra_tenants.tenant_id = app_registrations.entra_tenant_id
    AND entra_tenants.organization_id = app_registrations.organization_id
WHERE app_registrations.organization_id = @organization_id
  AND (sqlc.narg(entra_tenant_id)::uuid IS NULL OR app_registrations.entra_tenant_id = sqlc.narg(entra_tenant_id)::uuid)
  AND (sqlc.narg(after_name)::text IS NULL
       OR (lower(app_registrations.display_name), app_registrations.id) > (sqlc.narg(after_name)::text, sqlc.narg(after_id)::uuid))
ORDER BY lower(app_registrations.display_name), app_registrations.id
LIMIT sqlc.arg(page_size)::integer;

-- name: ListClientSecretsOf :many
-- The client secrets of app registrations that ListAppRegistrations
-- returned, soonest to expire first.
SELECT * FROM client_secrets
WHERE app_registration_id = ANY (@app_registration_ids::uuid[])
ORDER BY app_registration_id, end_at NULLS LAST, key_id;

-- name: ListCertificatesOf :many
SELECT * FROM certificates
WHERE app_registration_id = ANY (@app_registration_ids::uuid[])
ORDER BY app_registration_id, end_at NULLS LAST, key_id;
