-- +goose Up

-- App registration defaults go (#336, slice 5, D5): a Team's defaults are
-- where a new Rotation binding starts. An app registration default only
-- pre-filled the dialog for a new binding, and never changed one that
-- exists, so removing them changes no rotation.
--
-- What's kept is the vault, where a Team's agree on one: for each Team, if
-- every app registration default of an app registration it claims that
-- names a vault names the same one, that vault becomes the Team's default
-- Key Vault, unlocked, unless the Team has a default Key Vault already. A
-- vault URI that's a Registered vault shared with the Team becomes that
-- Registered vault; one that isn't registered stays a vault URI where the
-- Organization allows unregistered vaults; otherwise it's dropped. The
-- days aren't kept, even where they agree: Team defaults are inherited, so
-- they'd change every binding of the Team that follows the Organization
-- default, and an upgrade mustn't change when anything rotates. Nor are
-- the extra addresses: a Team's own Extra addresses do that job.
--
-- Each one removed is audited, as the system, with everything it held and
-- whether its vault became the Team's: one
-- app_registration.rotation_default_removed entry per app registration,
-- which its Activity and its Team's show, and one
-- organization_defaults.app_registration_defaults_removed entry per
-- Organization listing them all, as migration 00029 did for the overrides
-- it cleared.
--
-- One statement, so the entries say exactly what the Team defaults became:
-- every part of it reads the rows as they were before it.
WITH removed AS (
    SELECT d.organization_id, d.app_registration_id, a.display_name, a.entra_tenant_id,
        c.team_id, tm.name AS team_name, d.vault_uri,
        d.lifetime_days, d.rotation_threshold_days, d.heads_up_offset_days, d.deletion_warning_offset_days,
        d.extra_recipients
    FROM app_registration_rotation_defaults d
    JOIN app_registrations a ON a.id = d.app_registration_id AND a.organization_id = d.organization_id
    LEFT JOIN claims c ON c.app_registration_id = d.app_registration_id AND c.organization_id = d.organization_id
    LEFT JOIN teams tm ON tm.id = c.team_id AND tm.organization_id = c.organization_id
),
-- The Teams whose app registration defaults that name a vault all name
-- the same one.
agreed AS (
    SELECT organization_id, team_id, min(vault_uri) AS vault_uri
    FROM removed
    WHERE team_id IS NOT NULL AND vault_uri IS NOT NULL
    GROUP BY organization_id, team_id
    HAVING count(DISTINCT vault_uri) = 1
),
-- What that vault is to the Team: the Registered vault shared with it, or
-- an unregistered vault where those are allowed, or nothing it may use.
-- A Team that has a default Key Vault keeps it.
adopted AS (
    SELECT g.organization_id, g.team_id, g.vault_uri,
        CASE WHEN v.id IS NOT NULL THEN v.id END AS registered_vault_id,
        CASE WHEN v.id IS NULL THEN g.vault_uri END AS unregistered_uri
    FROM agreed g
    JOIN organizations o ON o.id = g.organization_id
    LEFT JOIN registered_vaults v ON v.organization_id = g.organization_id AND v.vault_uri = g.vault_uri
    WHERE (v.id IS NOT NULL AND (v.shared_with_all_teams OR EXISTS (
            SELECT 1 FROM registered_vault_teams s
            WHERE s.registered_vault_id = v.id AND s.organization_id = v.organization_id AND s.team_id = g.team_id)))
        OR (v.id IS NULL AND o.unregistered_vaults = 'allowed')
),
set_vaults AS (
    INSERT INTO team_rotation_defaults (team_id, organization_id, registered_vault_id, vault_uri)
    SELECT p.team_id, p.organization_id, p.registered_vault_id, p.unregistered_uri
    FROM adopted p
    ON CONFLICT (team_id) DO UPDATE SET
        registered_vault_id = EXCLUDED.registered_vault_id,
        vault_uri = EXCLUDED.vault_uri,
        version = team_rotation_defaults.version + 1,
        updated_by = NULL,
        updated_at = now()
    WHERE team_rotation_defaults.registered_vault_id IS NULL AND team_rotation_defaults.vault_uri IS NULL
    RETURNING team_id
),
items AS (
    SELECT r.*,
        -- The shape app_registration.rotation_default_removed records.
        jsonb_build_object(
            'appRegistrationId', r.app_registration_id, 'appRegistration', r.display_name,
            'vaultUri', r.vault_uri,
            'lifetimeDays', r.lifetime_days, 'rotationThresholdDays', r.rotation_threshold_days,
            'headsUpOffsetDays', r.heads_up_offset_days, 'deletionWarningOffsetDays', r.deletion_warning_offset_days,
            'extraRecipients', to_jsonb(r.extra_recipients),
            'teamId', r.team_id, 'team', r.team_name,
            'vaultBecameTeamDefault', r.vault_uri IS NOT NULL AND EXISTS (
                SELECT 1 FROM adopted p
                LEFT JOIN team_rotation_defaults t ON t.team_id = p.team_id
                WHERE p.team_id = r.team_id AND p.vault_uri = r.vault_uri
                  AND (t.team_id IS NULL OR (t.registered_vault_id IS NULL AND t.vault_uri IS NULL)))
        ) AS item
    FROM removed r
),
organization_entries AS (
    INSERT INTO audit_entries (organization_id, acting_role, action, target_type, target_id, details)
    SELECT organization_id, 'system', 'organization_defaults.app_registration_defaults_removed', 'organization', organization_id::text,
        jsonb_build_object('removedAppRegistrationDefaults', jsonb_agg(item ORDER BY lower(display_name), app_registration_id))
    FROM items
    GROUP BY organization_id
)
INSERT INTO audit_entries (organization_id, acting_role, action, target_type, target_id, details,
    app_registration_id, team_id, entra_tenant_id)
SELECT organization_id, 'system', 'app_registration.rotation_default_removed', 'app_registration', app_registration_id::text,
    item, app_registration_id, team_id, entra_tenant_id
FROM items;

DROP TABLE app_registration_rotation_defaults;

-- +goose Down
-- The app registration defaults aren't restored: the audit entries hold
-- what each was. A Team default Key Vault the upgrade set stays.
CREATE TABLE app_registration_rotation_defaults (
    app_registration_id uuid PRIMARY KEY,
    organization_id uuid NOT NULL,
    vault_uri text CHECK (vault_uri ~ '^https://[a-z0-9-]+(\.[a-z0-9-]+)+/$' AND length(vault_uri) <= 300),
    lifetime_days integer CHECK (lifetime_days BETWEEN 1 AND 730),
    rotation_threshold_days integer CHECK (rotation_threshold_days BETWEEN 1 AND 730),
    heads_up_offset_days integer CHECK (heads_up_offset_days BETWEEN 1 AND 730),
    deletion_warning_offset_days integer CHECK (deletion_warning_offset_days BETWEEN 1 AND 730),
    extra_recipients text[] NOT NULL DEFAULT '{}' CHECK (cardinality(extra_recipients) <= 20),
    updated_by uuid REFERENCES accounts (id) ON DELETE SET NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (app_registration_id, organization_id)
        REFERENCES app_registrations (id, organization_id) ON DELETE CASCADE
);
