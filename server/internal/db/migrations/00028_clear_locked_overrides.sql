-- +goose Up

-- Lookout keeps no override of a Locked Organization default: locking a
-- default now clears the Rotation bindings' and app registration
-- defaults' overrides of it (tenancy.SetDefaults). Before, they were kept
-- and ignored, so clear the ones saved since a default was Locked, and
-- delete the app registration defaults left setting nothing.
UPDATE rotation_bindings b SET
    lifetime_days = CASE WHEN d.lifetime_locked THEN NULL ELSE b.lifetime_days END,
    rotation_threshold_days = CASE WHEN d.rotation_threshold_locked THEN NULL ELSE b.rotation_threshold_days END,
    heads_up_offset_days = CASE WHEN d.heads_up_offset_locked THEN NULL ELSE b.heads_up_offset_days END,
    deletion_warning_offset_days = CASE WHEN d.deletion_warning_offset_locked THEN NULL ELSE b.deletion_warning_offset_days END
FROM organization_defaults d
WHERE d.organization_id = b.organization_id
  AND ((d.lifetime_locked AND b.lifetime_days IS NOT NULL)
    OR (d.rotation_threshold_locked AND b.rotation_threshold_days IS NOT NULL)
    OR (d.heads_up_offset_locked AND b.heads_up_offset_days IS NOT NULL)
    OR (d.deletion_warning_offset_locked AND b.deletion_warning_offset_days IS NOT NULL));

UPDATE app_registration_rotation_defaults a SET
    lifetime_days = CASE WHEN d.lifetime_locked THEN NULL ELSE a.lifetime_days END,
    rotation_threshold_days = CASE WHEN d.rotation_threshold_locked THEN NULL ELSE a.rotation_threshold_days END,
    heads_up_offset_days = CASE WHEN d.heads_up_offset_locked THEN NULL ELSE a.heads_up_offset_days END,
    deletion_warning_offset_days = CASE WHEN d.deletion_warning_offset_locked THEN NULL ELSE a.deletion_warning_offset_days END
FROM organization_defaults d
WHERE d.organization_id = a.organization_id
  AND ((d.lifetime_locked AND a.lifetime_days IS NOT NULL)
    OR (d.rotation_threshold_locked AND a.rotation_threshold_days IS NOT NULL)
    OR (d.heads_up_offset_locked AND a.heads_up_offset_days IS NOT NULL)
    OR (d.deletion_warning_offset_locked AND a.deletion_warning_offset_days IS NOT NULL));

DELETE FROM app_registration_rotation_defaults
WHERE vault_uri IS NULL AND cardinality(extra_recipients) = 0
  AND lifetime_days IS NULL AND rotation_threshold_days IS NULL
  AND heads_up_offset_days IS NULL AND deletion_warning_offset_days IS NULL;

-- +goose Down
-- The cleared overrides were ignored while their defaults were Locked, and
-- aren't restored.
