-- +goose Up

-- Lookout keeps no override of a Locked Organization default: locking a
-- default now clears the Rotation bindings' and app registration
-- defaults' overrides of it (tenancy.SetDefaults). Before, they were kept
-- and ignored, so clear the ones saved since a default was Locked, and
-- delete the app registration defaults left setting nothing.
--
-- Each one cleared is audited, as tenancy.SetDefaults audits a Lock, so an
-- Organization admin can see what it was and set it again: as the system,
-- one organization_defaults.overrides_cleared entry per Organization
-- listing them all, and one app_registration.overrides_cleared entry per
-- app registration, which its Activity and its Team's show. The audit log
-- is append-only against UPDATE, DELETE and TRUNCATE; inserting needs
-- nothing more, and this runs as the owner role, which owns the table.
--
-- One statement, so the audit entries list exactly what the updates
-- clear: every part of it reads the rows as they were before it.
WITH locked AS (
    SELECT organization_id, lifetime_locked, rotation_threshold_locked, heads_up_offset_locked, deletion_warning_offset_locked
    FROM organization_defaults
    WHERE lifetime_locked OR rotation_threshold_locked OR heads_up_offset_locked OR deletion_warning_offset_locked
),
kept AS (
    SELECT 'rotation_binding' AS kind, b.id, b.app_registration_id, b.organization_id,
        b.key_vault_secret_name::text AS key_vault_secret_name,
        b.lifetime_days, b.rotation_threshold_days, b.heads_up_offset_days, b.deletion_warning_offset_days
    FROM rotation_bindings b
    UNION ALL
    SELECT 'app_registration_default', d.app_registration_id, d.app_registration_id, d.organization_id, NULL,
        d.lifetime_days, d.rotation_threshold_days, d.heads_up_offset_days, d.deletion_warning_offset_days
    FROM app_registration_rotation_defaults d
),
cleared AS (
    SELECT k.kind, k.organization_id, k.app_registration_id, a.display_name, a.team_id, a.entra_tenant_id,
        k.key_vault_secret_name, f.n,
        -- The shape tenancy's clearedOverride records.
        jsonb_strip_nulls(jsonb_build_object(
            'kind', k.kind, 'id', k.id, 'appRegistrationId', k.app_registration_id,
            'appRegistration', a.display_name, 'keyVaultSecretName', k.key_vault_secret_name,
            'field', f.field, 'old', f.old
        )) AS item
    FROM kept k
    JOIN locked l ON l.organization_id = k.organization_id
    JOIN app_registration_view a ON a.id = k.app_registration_id AND a.organization_id = k.organization_id
    CROSS JOIN LATERAL (VALUES
        (1, 'lifetimeDays', CASE WHEN l.lifetime_locked THEN k.lifetime_days END),
        (2, 'rotationThresholdDays', CASE WHEN l.rotation_threshold_locked THEN k.rotation_threshold_days END),
        (3, 'headsUpOffsetDays', CASE WHEN l.heads_up_offset_locked THEN k.heads_up_offset_days END),
        (4, 'deletionWarningOffsetDays', CASE WHEN l.deletion_warning_offset_locked THEN k.deletion_warning_offset_days END)
    ) f (n, field, old)
    WHERE f.old IS NOT NULL
),
organization_entries AS (
    INSERT INTO audit_entries (organization_id, acting_role, action, target_type, target_id, details)
    SELECT organization_id, 'system', 'organization_defaults.overrides_cleared', 'organization', organization_id::text,
        jsonb_build_object('clearedOverrides', jsonb_agg(item
            ORDER BY lower(display_name), app_registration_id, kind DESC, key_vault_secret_name, n))
    FROM cleared
    GROUP BY organization_id
),
app_registration_entries AS (
    INSERT INTO audit_entries (organization_id, acting_role, action, target_type, target_id, details,
        app_registration_id, team_id, entra_tenant_id)
    SELECT organization_id, 'system', 'app_registration.overrides_cleared', 'app_registration', app_registration_id::text,
        jsonb_build_object('appRegistrationId', app_registration_id, 'appRegistration', display_name,
            'cleared', jsonb_agg(item ORDER BY kind DESC, key_vault_secret_name, n)),
        app_registration_id, team_id, entra_tenant_id
    FROM cleared
    GROUP BY organization_id, app_registration_id, display_name, team_id, entra_tenant_id
),
bindings AS (
    UPDATE rotation_bindings b SET
        lifetime_days = CASE WHEN l.lifetime_locked THEN NULL ELSE b.lifetime_days END,
        rotation_threshold_days = CASE WHEN l.rotation_threshold_locked THEN NULL ELSE b.rotation_threshold_days END,
        heads_up_offset_days = CASE WHEN l.heads_up_offset_locked THEN NULL ELSE b.heads_up_offset_days END,
        deletion_warning_offset_days = CASE WHEN l.deletion_warning_offset_locked THEN NULL ELSE b.deletion_warning_offset_days END
    FROM locked l
    WHERE l.organization_id = b.organization_id
      AND ((l.lifetime_locked AND b.lifetime_days IS NOT NULL)
        OR (l.rotation_threshold_locked AND b.rotation_threshold_days IS NOT NULL)
        OR (l.heads_up_offset_locked AND b.heads_up_offset_days IS NOT NULL)
        OR (l.deletion_warning_offset_locked AND b.deletion_warning_offset_days IS NOT NULL))
)
UPDATE app_registration_rotation_defaults a SET
    lifetime_days = CASE WHEN l.lifetime_locked THEN NULL ELSE a.lifetime_days END,
    rotation_threshold_days = CASE WHEN l.rotation_threshold_locked THEN NULL ELSE a.rotation_threshold_days END,
    heads_up_offset_days = CASE WHEN l.heads_up_offset_locked THEN NULL ELSE a.heads_up_offset_days END,
    deletion_warning_offset_days = CASE WHEN l.deletion_warning_offset_locked THEN NULL ELSE a.deletion_warning_offset_days END
FROM locked l
WHERE l.organization_id = a.organization_id
  AND ((l.lifetime_locked AND a.lifetime_days IS NOT NULL)
    OR (l.rotation_threshold_locked AND a.rotation_threshold_days IS NOT NULL)
    OR (l.heads_up_offset_locked AND a.heads_up_offset_days IS NOT NULL)
    OR (l.deletion_warning_offset_locked AND a.deletion_warning_offset_days IS NOT NULL));

-- A separate statement, so it sees what the one above cleared.
DELETE FROM app_registration_rotation_defaults
WHERE vault_uri IS NULL AND cardinality(extra_recipients) = 0
  AND lifetime_days IS NULL AND rotation_threshold_days IS NULL
  AND heads_up_offset_days IS NULL AND deletion_warning_offset_days IS NULL;

-- +goose Down
-- The cleared overrides were ignored while their defaults were Locked, and
-- aren't restored; the audit entries list them.
