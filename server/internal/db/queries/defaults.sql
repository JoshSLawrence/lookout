-- name: GetOrganizationDefaults :one
-- The Organization's saved defaults. No row means the built-in ones.
SELECT * FROM organization_defaults WHERE organization_id = $1;

-- name: UpsertOrganizationDefaults :exec
INSERT INTO organization_defaults (
    organization_id,
    lifetime_days, lifetime_locked, max_lifetime_days,
    rotation_threshold_days, rotation_threshold_locked,
    heads_up_offset_days, heads_up_offset_locked,
    deletion_warning_offset_days, deletion_warning_offset_locked,
    grace_period_days, grace_period_locked,
    unmanaged_expiry_warning_offset_days
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
ON CONFLICT (organization_id) DO UPDATE SET
    lifetime_days = EXCLUDED.lifetime_days,
    lifetime_locked = EXCLUDED.lifetime_locked,
    max_lifetime_days = EXCLUDED.max_lifetime_days,
    rotation_threshold_days = EXCLUDED.rotation_threshold_days,
    rotation_threshold_locked = EXCLUDED.rotation_threshold_locked,
    heads_up_offset_days = EXCLUDED.heads_up_offset_days,
    heads_up_offset_locked = EXCLUDED.heads_up_offset_locked,
    deletion_warning_offset_days = EXCLUDED.deletion_warning_offset_days,
    deletion_warning_offset_locked = EXCLUDED.deletion_warning_offset_locked,
    grace_period_days = EXCLUDED.grace_period_days,
    grace_period_locked = EXCLUDED.grace_period_locked,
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
    deletion_warning_offset_days = CASE WHEN @deletion_warning_offset_locked::boolean THEN NULL ELSE deletion_warning_offset_days END,
    grace_period_days = CASE WHEN @grace_period_locked::boolean THEN NULL ELSE grace_period_days END
WHERE organization_id = @organization_id
  AND ((@lifetime_locked::boolean AND lifetime_days IS NOT NULL)
    OR (@rotation_threshold_locked::boolean AND rotation_threshold_days IS NOT NULL)
    OR (@heads_up_offset_locked::boolean AND heads_up_offset_days IS NOT NULL)
    OR (@deletion_warning_offset_locked::boolean AND deletion_warning_offset_days IS NOT NULL)
    OR (@grace_period_locked::boolean AND grace_period_days IS NOT NULL));

-- name: ListRotationOverrides :many
-- Every override the Organization's Rotation bindings keep, one row per
-- value: what locking a default would clear. Each binding's vault names it,
-- with its Key Vault secret's name: its Registered vault, if it's on one,
-- and its vault URI.
SELECT 'rotation_binding'::text AS kind, b.id, b.app_registration_id, a.display_name AS app_registration_name,
    a.team_id, a.entra_tenant_id, b.key_vault_secret_name::text AS key_vault_secret_name, f.field::text AS field, f.days::integer AS days,
    b.vault_uri, b.registered_vault_id, v.name AS registered_vault_name
FROM rotation_bindings b
JOIN app_registration_view a ON a.id = b.app_registration_id AND a.organization_id = b.organization_id
LEFT JOIN registered_vaults v ON v.id = b.registered_vault_id AND v.organization_id = b.organization_id
CROSS JOIN LATERAL (VALUES
    ('lifetimeDays', b.lifetime_days),
    ('rotationThresholdDays', b.rotation_threshold_days),
    ('headsUpOffsetDays', b.heads_up_offset_days),
    ('deletionWarningOffsetDays', b.deletion_warning_offset_days),
    ('gracePeriodDays', b.grace_period_days)
) f (field, days)
WHERE b.organization_id = @organization_id AND f.days IS NOT NULL
ORDER BY lower(a.display_name), a.id, b.key_vault_secret_name, array_position(ARRAY['lifetimeDays', 'rotationThresholdDays', 'headsUpOffsetDays', 'deletionWarningOffsetDays', 'gracePeriodDays'], field);
