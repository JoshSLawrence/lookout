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
    unmanaged_expiry_warning_offset_days, unmanaged_expiry_warning_offsets_locked
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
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
    unmanaged_expiry_warning_offsets_locked = EXCLUDED.unmanaged_expiry_warning_offsets_locked,
    updated_at = now();
