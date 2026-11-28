-- name: GetOrganizationDefaults :one
-- The Organization's saved defaults. No row means the built-in ones.
SELECT * FROM organization_defaults WHERE organization_id = $1;

-- name: UpsertOrganizationDefaults :exec
INSERT INTO organization_defaults (
    organization_id,
    lifetime_days, lifetime_locked, allowed_lifetime_days,
    rotation_threshold_days, rotation_threshold_locked,
    heads_up_offset_days, heads_up_offset_locked,
    deletion_warning_offset_days, deletion_warning_offset_locked,
    unmanaged_expiry_warning_offset_days
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
ON CONFLICT (organization_id) DO UPDATE SET
    lifetime_days = EXCLUDED.lifetime_days,
    lifetime_locked = EXCLUDED.lifetime_locked,
    allowed_lifetime_days = EXCLUDED.allowed_lifetime_days,
    rotation_threshold_days = EXCLUDED.rotation_threshold_days,
    rotation_threshold_locked = EXCLUDED.rotation_threshold_locked,
    heads_up_offset_days = EXCLUDED.heads_up_offset_days,
    heads_up_offset_locked = EXCLUDED.heads_up_offset_locked,
    deletion_warning_offset_days = EXCLUDED.deletion_warning_offset_days,
    deletion_warning_offset_locked = EXCLUDED.deletion_warning_offset_locked,
    unmanaged_expiry_warning_offset_days = EXCLUDED.unmanaged_expiry_warning_offset_days,
    updated_at = now();

-- name: GetOrganizationSyncIntervals :one
-- How often the worker syncs each of the Organization's Entra tenants: one
-- with delta queries every sync_interval_seconds, and one without, which has
-- list syncs, every list_sync_interval_seconds.
SELECT sync_interval_seconds, list_sync_interval_seconds FROM organizations WHERE id = @organization_id;

-- name: SetOrganizationSyncInterval :exec
UPDATE organizations SET sync_interval_seconds = @sync_interval_seconds
WHERE id = @organization_id;

-- name: SetOrganizationListSyncInterval :exec
UPDATE organizations SET list_sync_interval_seconds = @list_sync_interval_seconds
WHERE id = @organization_id;

-- name: ListEntraTenantPasswordLifetimes :many
-- The passwordLifetime limits Lookout knows of the Organization's Entra
-- tenants, which the Organization defaults must meet. An Entra tenant
-- whose policy Lookout doesn't know, or that sets none, isn't listed.
SELECT display_name, password_lifetime_days::integer AS password_lifetime_days
FROM entra_tenants
WHERE organization_id = @organization_id
  AND password_lifetime_status = 'set'
  AND password_lifetime_days IS NOT NULL
ORDER BY display_name, tenant_id;

-- name: ClearLockedBindingOverrides :execrows
-- Clears the Organization's Rotation bindings' overrides of the defaults
-- that are Locked: a Locked default is what every binding uses, so Lookout
-- keeps no override of one.
UPDATE rotation_bindings SET
    lifetime_days = CASE WHEN @lifetime_locked::boolean THEN NULL ELSE lifetime_days END,
    rotation_threshold_days = CASE WHEN @rotation_threshold_locked::boolean THEN NULL ELSE rotation_threshold_days END,
    heads_up_offset_days = CASE WHEN @heads_up_offset_locked::boolean THEN NULL ELSE heads_up_offset_days END,
    deletion_warning_offset_days = CASE WHEN @deletion_warning_offset_locked::boolean THEN NULL ELSE deletion_warning_offset_days END
WHERE organization_id = @organization_id
  AND ((@lifetime_locked::boolean AND lifetime_days IS NOT NULL)
    OR (@rotation_threshold_locked::boolean AND rotation_threshold_days IS NOT NULL)
    OR (@heads_up_offset_locked::boolean AND heads_up_offset_days IS NOT NULL)
    OR (@deletion_warning_offset_locked::boolean AND deletion_warning_offset_days IS NOT NULL));

-- name: ClearLockedAppRegistrationDefaultOverrides :execrows
-- Clears the Organization's app registration defaults' overrides of the
-- defaults that are Locked, as ClearLockedBindingOverrides does for
-- Rotation bindings.
UPDATE app_registration_rotation_defaults SET
    lifetime_days = CASE WHEN @lifetime_locked::boolean THEN NULL ELSE lifetime_days END,
    rotation_threshold_days = CASE WHEN @rotation_threshold_locked::boolean THEN NULL ELSE rotation_threshold_days END,
    heads_up_offset_days = CASE WHEN @heads_up_offset_locked::boolean THEN NULL ELSE heads_up_offset_days END,
    deletion_warning_offset_days = CASE WHEN @deletion_warning_offset_locked::boolean THEN NULL ELSE deletion_warning_offset_days END
WHERE organization_id = @organization_id
  AND ((@lifetime_locked::boolean AND lifetime_days IS NOT NULL)
    OR (@rotation_threshold_locked::boolean AND rotation_threshold_days IS NOT NULL)
    OR (@heads_up_offset_locked::boolean AND heads_up_offset_days IS NOT NULL)
    OR (@deletion_warning_offset_locked::boolean AND deletion_warning_offset_days IS NOT NULL));

-- name: DeleteEmptyAppRegistrationRotationDefaults :execrows
-- Deletes the Organization's app registration defaults that set nothing,
-- as saving an empty one does.
DELETE FROM app_registration_rotation_defaults
WHERE organization_id = @organization_id
  AND vault_uri IS NULL AND cardinality(extra_recipients) = 0
  AND lifetime_days IS NULL AND rotation_threshold_days IS NULL
  AND heads_up_offset_days IS NULL AND deletion_warning_offset_days IS NULL;

-- name: ListRotationOverrides :many
-- Every override the Organization's Rotation bindings and app registration
-- defaults keep, one row per value: what locking a default would clear.
-- An app registration default's id is its app registration's, and it has
-- no Key Vault secret name.
SELECT o.kind::text AS kind, o.id, o.app_registration_id, a.display_name AS app_registration_name,
    a.team_id, a.entra_tenant_id, o.key_vault_secret_name, f.field::text AS field, f.days::integer AS days
FROM (
    SELECT 'rotation_binding' AS kind, b.id, b.app_registration_id, b.organization_id, b.key_vault_secret_name::text AS key_vault_secret_name,
        b.lifetime_days, b.rotation_threshold_days, b.heads_up_offset_days, b.deletion_warning_offset_days
    FROM rotation_bindings b
    WHERE b.organization_id = @organization_id
    UNION ALL
    SELECT 'app_registration_default', d.app_registration_id, d.app_registration_id, d.organization_id, '',
        d.lifetime_days, d.rotation_threshold_days, d.heads_up_offset_days, d.deletion_warning_offset_days
    FROM app_registration_rotation_defaults d
    WHERE d.organization_id = @organization_id
) o
JOIN app_registration_view a ON a.id = o.app_registration_id AND a.organization_id = o.organization_id
CROSS JOIN LATERAL (VALUES
    (1, 'lifetimeDays', o.lifetime_days),
    (2, 'rotationThresholdDays', o.rotation_threshold_days),
    (3, 'headsUpOffsetDays', o.heads_up_offset_days),
    (4, 'deletionWarningOffsetDays', o.deletion_warning_offset_days)
) f (n, field, days)
WHERE f.days IS NOT NULL
ORDER BY lower(a.display_name), a.id, kind DESC, key_vault_secret_name, array_position(ARRAY['lifetimeDays', 'rotationThresholdDays', 'headsUpOffsetDays', 'deletionWarningOffsetDays'], field);
