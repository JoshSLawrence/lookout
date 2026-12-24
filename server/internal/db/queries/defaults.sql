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
