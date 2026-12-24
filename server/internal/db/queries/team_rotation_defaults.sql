-- Team defaults for Rotation bindings (migration 00061). Every query takes
-- the Organization's ID.

-- name: GetTeamRotationDefaults :one
-- One of the Organization's Teams' defaults, with its name, who last
-- changed them, and the name and vault URI of its default Registered
-- vault, if it has one. No row means the Team has never saved any, or
-- there's no such Team.
SELECT r.*, tm.name AS team_name, a.display_name AS updated_by_name,
    v.name AS registered_vault_name, v.vault_uri AS registered_vault_uri
FROM team_rotation_defaults r
JOIN teams tm ON tm.id = r.team_id AND tm.organization_id = r.organization_id
LEFT JOIN accounts a ON a.id = r.updated_by
LEFT JOIN registered_vaults v ON v.id = r.registered_vault_id AND v.organization_id = r.organization_id
WHERE r.organization_id = @organization_id AND r.team_id = @team_id;

-- name: InsertTeamRotationDefaults :one
-- Saves the first version of a Team's own values and Locks, and its
-- default Key Vault. No row means someone saved one meanwhile.
INSERT INTO team_rotation_defaults (
    team_id, organization_id,
    lifetime_days, lifetime_locked,
    rotation_threshold_days, rotation_threshold_locked,
    heads_up_offset_days, heads_up_offset_locked,
    deletion_warning_offset_days, deletion_warning_offset_locked,
    grace_period_days, grace_period_locked,
    registered_vault_id, vault_uri, vault_locked,
    version, updated_by
) VALUES (
    @team_id, @organization_id,
    sqlc.narg(lifetime_days)::integer, @lifetime_locked,
    sqlc.narg(rotation_threshold_days)::integer, @rotation_threshold_locked,
    sqlc.narg(heads_up_offset_days)::integer, @heads_up_offset_locked,
    sqlc.narg(deletion_warning_offset_days)::integer, @deletion_warning_offset_locked,
    sqlc.narg(grace_period_days)::integer, @grace_period_locked,
    sqlc.narg(registered_vault_id)::uuid, sqlc.narg(vault_uri)::text, @vault_locked,
    1, @updated_by
)
ON CONFLICT (team_id) DO NOTHING
RETURNING *;

-- name: UpdateTeamRotationDefaults :one
-- Replaces the values and Locks of a Team that has saved its defaults
-- before, over the version the editor started from. No row means someone
-- saved another version meanwhile.
UPDATE team_rotation_defaults SET
    lifetime_days = sqlc.narg(lifetime_days)::integer,
    lifetime_locked = @lifetime_locked,
    rotation_threshold_days = sqlc.narg(rotation_threshold_days)::integer,
    rotation_threshold_locked = @rotation_threshold_locked,
    heads_up_offset_days = sqlc.narg(heads_up_offset_days)::integer,
    heads_up_offset_locked = @heads_up_offset_locked,
    deletion_warning_offset_days = sqlc.narg(deletion_warning_offset_days)::integer,
    deletion_warning_offset_locked = @deletion_warning_offset_locked,
    grace_period_days = sqlc.narg(grace_period_days)::integer,
    grace_period_locked = @grace_period_locked,
    registered_vault_id = sqlc.narg(registered_vault_id)::uuid,
    vault_uri = sqlc.narg(vault_uri)::text,
    vault_locked = @vault_locked,
    version = version + 1,
    updated_by = @updated_by,
    updated_at = now()
WHERE organization_id = @organization_id AND team_id = @team_id AND version = @version
RETURNING *;

-- name: ListTeamPasswordLifetimes :many
-- The passwordLifetime limits Lookout knows of the Entra tenants of a
-- Team's claimed app registrations, which a Team default Lifetime must
-- meet, as ListEntraTenantPasswordLifetimes lists the Organization's.
SELECT t.display_name, t.password_lifetime_days::integer AS password_lifetime_days
FROM entra_tenants t
WHERE t.organization_id = @organization_id
  AND t.password_lifetime_status = 'set'
  AND t.password_lifetime_days IS NOT NULL
  AND t.tenant_id IN (
      SELECT a.entra_tenant_id
      FROM claims c
      JOIN app_registrations a ON a.id = c.app_registration_id AND a.organization_id = c.organization_id
      WHERE c.organization_id = @organization_id AND c.team_id = @team_id
  )
ORDER BY t.display_name, t.tenant_id;

-- name: ListTeamDefaultValues :many
-- Every value the Organization's Teams set for their Rotation bindings, one
-- row per value, and whether the Team Locks it: what locking an
-- Organization default would clear. By Team name, then in the order of
-- BindingOverrides.
SELECT r.team_id, tm.name AS team_name, f.field::text AS field, f.days::integer AS days, f.locked::boolean AS locked
FROM team_rotation_defaults r
JOIN teams tm ON tm.id = r.team_id AND tm.organization_id = r.organization_id
CROSS JOIN LATERAL (VALUES
    ('lifetimeDays', r.lifetime_days, r.lifetime_locked),
    ('rotationThresholdDays', r.rotation_threshold_days, r.rotation_threshold_locked),
    ('headsUpOffsetDays', r.heads_up_offset_days, r.heads_up_offset_locked),
    ('deletionWarningOffsetDays', r.deletion_warning_offset_days, r.deletion_warning_offset_locked),
    ('gracePeriodDays', r.grace_period_days, r.grace_period_locked)
) f (field, days, locked)
WHERE r.organization_id = @organization_id AND f.days IS NOT NULL
ORDER BY lower(tm.name), tm.id, array_position(ARRAY['lifetimeDays', 'rotationThresholdDays', 'headsUpOffsetDays', 'deletionWarningOffsetDays', 'gracePeriodDays'], field);

-- name: ClearLockedTeamDefaults :execrows
-- Clears the Organization's Teams' own values, and their Locks, of the
-- Organization defaults that are Locked: nothing below a Locked
-- Organization default keeps a value of it. Each Team changed gets a new
-- version, so a save from before fails.
UPDATE team_rotation_defaults SET
    lifetime_days = CASE WHEN @lifetime_locked::boolean THEN NULL ELSE lifetime_days END,
    lifetime_locked = lifetime_locked AND NOT @lifetime_locked::boolean,
    rotation_threshold_days = CASE WHEN @rotation_threshold_locked::boolean THEN NULL ELSE rotation_threshold_days END,
    rotation_threshold_locked = rotation_threshold_locked AND NOT @rotation_threshold_locked::boolean,
    heads_up_offset_days = CASE WHEN @heads_up_offset_locked::boolean THEN NULL ELSE heads_up_offset_days END,
    heads_up_offset_locked = heads_up_offset_locked AND NOT @heads_up_offset_locked::boolean,
    deletion_warning_offset_days = CASE WHEN @deletion_warning_offset_locked::boolean THEN NULL ELSE deletion_warning_offset_days END,
    deletion_warning_offset_locked = deletion_warning_offset_locked AND NOT @deletion_warning_offset_locked::boolean,
    grace_period_days = CASE WHEN @grace_period_locked::boolean THEN NULL ELSE grace_period_days END,
    grace_period_locked = grace_period_locked AND NOT @grace_period_locked::boolean,
    version = version + 1,
    updated_by = @updated_by,
    updated_at = now()
WHERE organization_id = @organization_id
  AND ((@lifetime_locked::boolean AND lifetime_days IS NOT NULL)
    OR (@rotation_threshold_locked::boolean AND rotation_threshold_days IS NOT NULL)
    OR (@heads_up_offset_locked::boolean AND heads_up_offset_days IS NOT NULL)
    OR (@deletion_warning_offset_locked::boolean AND deletion_warning_offset_days IS NOT NULL)
    OR (@grace_period_locked::boolean AND grace_period_days IS NOT NULL));

-- name: ListTeamBindingOverrides :many
-- Every value the Rotation bindings of a Team's claimed app registrations
-- set for themselves, one row per value: what a Team Lock would clear. In
-- the order of ListRotationOverrides, with each binding's vault as it gives it.
SELECT b.id, b.app_registration_id, a.display_name AS app_registration_name, a.entra_tenant_id,
    b.key_vault_secret_name::text AS key_vault_secret_name, f.field::text AS field, f.days::integer AS days,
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
WHERE b.organization_id = @organization_id AND a.team_id = @team_id AND f.days IS NOT NULL
ORDER BY lower(a.display_name), a.id, b.key_vault_secret_name,
    array_position(ARRAY['lifetimeDays', 'rotationThresholdDays', 'headsUpOffsetDays', 'deletionWarningOffsetDays', 'gracePeriodDays'], field);

-- name: ClearTeamLockedBindingOverrides :execrows
-- Clears the overrides of the values a Team Locks from the Rotation
-- bindings of its claimed app registrations, as ClearLockedBindingOverrides
-- does for the Organization's Locks: a Locked value is what every binding
-- of the Team uses, so Lookout keeps no override of one.
UPDATE rotation_bindings b SET
    lifetime_days = CASE WHEN @lifetime_locked::boolean THEN NULL ELSE b.lifetime_days END,
    rotation_threshold_days = CASE WHEN @rotation_threshold_locked::boolean THEN NULL ELSE b.rotation_threshold_days END,
    heads_up_offset_days = CASE WHEN @heads_up_offset_locked::boolean THEN NULL ELSE b.heads_up_offset_days END,
    deletion_warning_offset_days = CASE WHEN @deletion_warning_offset_locked::boolean THEN NULL ELSE b.deletion_warning_offset_days END,
    grace_period_days = CASE WHEN @grace_period_locked::boolean THEN NULL ELSE b.grace_period_days END
FROM claims c
WHERE c.app_registration_id = b.app_registration_id AND c.organization_id = b.organization_id
  AND b.organization_id = @organization_id AND c.team_id = @team_id
  AND ((@lifetime_locked::boolean AND b.lifetime_days IS NOT NULL)
    OR (@rotation_threshold_locked::boolean AND b.rotation_threshold_days IS NOT NULL)
    OR (@heads_up_offset_locked::boolean AND b.heads_up_offset_days IS NOT NULL)
    OR (@deletion_warning_offset_locked::boolean AND b.deletion_warning_offset_days IS NOT NULL)
    OR (@grace_period_locked::boolean AND b.grace_period_days IS NOT NULL));

-- name: ListTeamBindingVaults :many
-- The vaults the Rotation bindings of a Team's claimed app registrations
-- are on, each with how many: what a Lock of its default Key Vault leaves
-- where they are.
SELECT b.registered_vault_id, b.vault_uri, count(*)::integer AS bindings
FROM rotation_bindings b
JOIN claims c ON c.app_registration_id = b.app_registration_id AND c.organization_id = b.organization_id
WHERE b.organization_id = @organization_id AND c.team_id = @team_id
GROUP BY b.registered_vault_id, b.vault_uri
ORDER BY count(*) DESC, b.vault_uri;

-- name: ListTeamDefaultVaults :many
-- Every Team default Key Vault of the Organization, with what each is now:
-- a Registered vault's name and whether it's shared with the Team, and for
-- a vault URI, the Registered vault at it, if there is one, and whether
-- that's shared with the Team. Package tenancy keeps them to what the Team
-- may use, under the Organization's lock.
SELECT r.team_id, tm.name AS team_name, r.registered_vault_id, r.vault_uri, r.vault_locked,
    rv.name AS registered_vault_name, rv.vault_uri AS registered_vault_uri,
    coalesce(rv.shared_with_all_teams OR EXISTS (
        SELECT 1 FROM registered_vault_teams s
        WHERE s.registered_vault_id = rv.id AND s.organization_id = rv.organization_id AND s.team_id = r.team_id
    ), false)::boolean AS registered_shared,
    uv.id AS uri_vault_id, uv.name AS uri_vault_name,
    coalesce(uv.shared_with_all_teams OR EXISTS (
        SELECT 1 FROM registered_vault_teams s
        WHERE s.registered_vault_id = uv.id AND s.organization_id = uv.organization_id AND s.team_id = r.team_id
    ), false)::boolean AS uri_vault_shared
FROM team_rotation_defaults r
JOIN teams tm ON tm.id = r.team_id AND tm.organization_id = r.organization_id
LEFT JOIN registered_vaults rv ON rv.id = r.registered_vault_id AND rv.organization_id = r.organization_id
LEFT JOIN registered_vaults uv ON uv.vault_uri = r.vault_uri AND uv.organization_id = r.organization_id
WHERE r.organization_id = @organization_id AND (r.registered_vault_id IS NOT NULL OR r.vault_uri IS NOT NULL)
ORDER BY lower(tm.name), tm.id;

-- name: ClearTeamDefaultVault :execrows
-- Clears a Team's default Key Vault, and its Lock. A new version, so a
-- save from before fails.
UPDATE team_rotation_defaults SET
    registered_vault_id = NULL, vault_uri = NULL, vault_locked = false,
    version = version + 1, updated_by = @updated_by, updated_at = now()
WHERE organization_id = @organization_id AND team_id = @team_id;

-- name: SetTeamDefaultRegisteredVault :execrows
-- Makes a Team's default Key Vault, a vault URI, the Registered vault now
-- registered there and shared with the Team: the same vault, which a
-- binding created there would be on. A new version.
UPDATE team_rotation_defaults SET
    registered_vault_id = @registered_vault_id, vault_uri = NULL,
    version = version + 1, updated_by = @updated_by, updated_at = now()
WHERE organization_id = @organization_id AND team_id = @team_id;

-- name: ListRegisteredVaultTeamDefaults :many
-- The Teams whose default Key Vault a Registered vault is, by name.
SELECT r.team_id, tm.name AS team_name, r.vault_locked
FROM team_rotation_defaults r
JOIN teams tm ON tm.id = r.team_id AND tm.organization_id = r.organization_id
WHERE r.organization_id = @organization_id AND r.registered_vault_id = @registered_vault_id
ORDER BY lower(tm.name), tm.id;

-- name: ListTeamDefaultVaultURIs :many
-- The Teams whose default Key Vault is a vault URI, an unregistered vault,
-- by name: what registering a vault there changes or clears, and what
-- allowing only Registered vaults clears.
SELECT r.team_id, tm.name AS team_name, r.vault_uri::text AS vault_uri, r.vault_locked
FROM team_rotation_defaults r
JOIN teams tm ON tm.id = r.team_id AND tm.organization_id = r.organization_id
WHERE r.organization_id = @organization_id AND r.vault_uri IS NOT NULL
ORDER BY lower(tm.name), tm.id;
