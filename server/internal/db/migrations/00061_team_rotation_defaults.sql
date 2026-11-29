-- +goose Up

-- Team defaults (#336): a Team's own values for its Rotation bindings, a
-- layer between the Organization defaults and each binding's own values.
-- NULL follows the Organization default. They're inherited live, as the
-- Organization defaults are: a binding stores only its own overrides, and
-- one with none uses its Team's, so changing a Team default changes the
-- bindings that follow it.
--
-- A Team's Lock holds its value for every binding of the Team, unless the
-- Organization Locks it, and a Lock needs a value to hold. The default Key
-- Vault, a Registered vault or a vault URI, is where a new binding of the
-- Team starts; Locked, every new or moved binding must use it. Both come in
-- later slices: nothing sets the Locks or the vault yet.
--
-- A Team with no row, or a row of NULLs, follows the Organization in
-- everything. Saving an empty form keeps the row, so that version goes on
-- counting and a save from before can't land on a later one. Package
-- rotationpolicy holds the rules relating the values and checks them
-- before every write; the checks here are only a backstop.
CREATE TABLE team_rotation_defaults (
    team_id uuid PRIMARY KEY,
    organization_id uuid NOT NULL,
    lifetime_days integer CHECK (lifetime_days BETWEEN 1 AND 730),
    lifetime_locked boolean NOT NULL DEFAULT false,
    rotation_threshold_days integer CHECK (rotation_threshold_days BETWEEN 1 AND 730),
    rotation_threshold_locked boolean NOT NULL DEFAULT false,
    heads_up_offset_days integer CHECK (heads_up_offset_days BETWEEN 1 AND 730),
    heads_up_offset_locked boolean NOT NULL DEFAULT false,
    deletion_warning_offset_days integer CHECK (deletion_warning_offset_days BETWEEN 1 AND 730),
    deletion_warning_offset_locked boolean NOT NULL DEFAULT false,
    -- The default Key Vault: a Registered vault, or a vault URI, normalized
    -- as a binding's is, or neither.
    registered_vault_id uuid,
    vault_uri text CHECK (vault_uri ~ '^https://[a-z0-9-]+(\.[a-z0-9-]+)+/$' AND length(vault_uri) <= 300),
    vault_locked boolean NOT NULL DEFAULT false,
    version integer NOT NULL DEFAULT 1 CHECK (version > 0),
    updated_by uuid REFERENCES accounts (id) ON DELETE SET NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (organization_id, team_id) REFERENCES teams (organization_id, id) ON DELETE CASCADE,
    FOREIGN KEY (registered_vault_id, organization_id) REFERENCES registered_vaults (id, organization_id),
    -- A Lock needs a value to hold.
    CHECK (NOT lifetime_locked OR lifetime_days IS NOT NULL),
    CHECK (NOT rotation_threshold_locked OR rotation_threshold_days IS NOT NULL),
    CHECK (NOT heads_up_offset_locked OR heads_up_offset_days IS NOT NULL),
    CHECK (NOT deletion_warning_offset_locked OR deletion_warning_offset_days IS NOT NULL),
    CHECK (num_nonnulls(registered_vault_id, vault_uri) <= 1),
    CHECK (NOT vault_locked OR num_nonnulls(registered_vault_id, vault_uri) = 1)
);

-- The Organization's Team defaults, for an Organization Lock to clear.
CREATE INDEX team_rotation_defaults_organization_idx ON team_rotation_defaults (organization_id);
-- The Teams whose default is a Registered vault, for removing one.
CREATE INDEX team_rotation_defaults_registered_vault_idx ON team_rotation_defaults (registered_vault_id)
    WHERE registered_vault_id IS NOT NULL;

-- The one definition of which value a Rotation binding uses, for each of
-- the Lifetime, rotation threshold, heads-up offset and deletion-warning
-- offset: the first that applies of
--   1. the Organization default, Locked;
--   2. the Team default, Locked;
--   3. the binding's own value;
--   4. the Team default;
--   5. the Organization default.
-- NULL means none applies: an Organization that never saved its defaults
-- and a Team and binding that set nothing, so Lookout's built-in default
-- (rotationpolicy.Builtin), which the caller passes, applies. Package
-- rotationpolicy (layer) and web/src/rotationPolicy.ts give the same
-- answer, which TestBindingPolicyViewMatchesRotationpolicy holds them to.
-- They're SQL functions of one expression, so Postgres inlines them.
CREATE FUNCTION rotation_policy_days(org_days integer, org_locked boolean, team_days integer, team_locked boolean, own_days integer)
RETURNS integer LANGUAGE sql IMMUTABLE PARALLEL SAFE AS $$
    SELECT CASE
        WHEN org_locked THEN org_days
        WHEN team_locked AND team_days IS NOT NULL THEN team_days
        ELSE coalesce(own_days, team_days, org_days)
    END
$$;

-- Where rotation_policy_days takes the value from: 'organization', 'team'
-- or 'binding'. Lookout's built-in default is the Organization's.
CREATE FUNCTION rotation_policy_source(org_locked boolean, team_days integer, team_locked boolean, own_days integer)
RETURNS text LANGUAGE sql IMMUTABLE PARALLEL SAFE AS $$
    SELECT CASE
        WHEN org_locked THEN 'organization'
        WHEN team_locked AND team_days IS NOT NULL THEN 'team'
        WHEN own_days IS NOT NULL THEN 'binding'
        WHEN team_days IS NOT NULL THEN 'team'
        ELSE 'organization'
    END
$$;

-- Who Locks the value rotation_policy_days takes: 'organization', 'team',
-- or NULL if nobody does. A Lock holds only a value the Team sets, as the
-- table's checks keep it.
CREATE FUNCTION rotation_policy_locked_by(org_locked boolean, team_days integer, team_locked boolean)
RETURNS text LANGUAGE sql IMMUTABLE PARALLEL SAFE AS $$
    SELECT CASE WHEN org_locked THEN 'organization' WHEN team_locked AND team_days IS NOT NULL THEN 'team' END
$$;

-- Each Rotation binding's four values, by the rule above, and where each
-- comes from. The Team is the one that claims the binding's app
-- registration: a binding is deleted when its app registration is
-- released, so there always is one. Every query that needs a binding's
-- values reads them here, rather than restating the rule.
CREATE VIEW binding_policy_view AS
SELECT b.id AS binding_id, b.organization_id, b.app_registration_id, c.team_id,
    rotation_policy_days(d.lifetime_days, d.lifetime_locked, t.lifetime_days, t.lifetime_locked, b.lifetime_days) AS lifetime_days,
    rotation_policy_source(d.lifetime_locked, t.lifetime_days, t.lifetime_locked, b.lifetime_days) AS lifetime_source,
    rotation_policy_locked_by(d.lifetime_locked, t.lifetime_days, t.lifetime_locked) AS lifetime_locked_by,
    rotation_policy_days(d.rotation_threshold_days, d.rotation_threshold_locked, t.rotation_threshold_days, t.rotation_threshold_locked,
        b.rotation_threshold_days) AS rotation_threshold_days,
    rotation_policy_source(d.rotation_threshold_locked, t.rotation_threshold_days, t.rotation_threshold_locked,
        b.rotation_threshold_days) AS rotation_threshold_source,
    rotation_policy_locked_by(d.rotation_threshold_locked, t.rotation_threshold_days, t.rotation_threshold_locked) AS rotation_threshold_locked_by,
    rotation_policy_days(d.heads_up_offset_days, d.heads_up_offset_locked, t.heads_up_offset_days, t.heads_up_offset_locked,
        b.heads_up_offset_days) AS heads_up_offset_days,
    rotation_policy_source(d.heads_up_offset_locked, t.heads_up_offset_days, t.heads_up_offset_locked,
        b.heads_up_offset_days) AS heads_up_offset_source,
    rotation_policy_locked_by(d.heads_up_offset_locked, t.heads_up_offset_days, t.heads_up_offset_locked) AS heads_up_offset_locked_by,
    rotation_policy_days(d.deletion_warning_offset_days, d.deletion_warning_offset_locked, t.deletion_warning_offset_days,
        t.deletion_warning_offset_locked, b.deletion_warning_offset_days) AS deletion_warning_offset_days,
    rotation_policy_source(d.deletion_warning_offset_locked, t.deletion_warning_offset_days, t.deletion_warning_offset_locked,
        b.deletion_warning_offset_days) AS deletion_warning_offset_source,
    rotation_policy_locked_by(d.deletion_warning_offset_locked, t.deletion_warning_offset_days, t.deletion_warning_offset_locked) AS deletion_warning_offset_locked_by
FROM rotation_bindings b
LEFT JOIN claims c ON c.app_registration_id = b.app_registration_id AND c.organization_id = b.organization_id
LEFT JOIN team_rotation_defaults t ON t.team_id = c.team_id AND t.organization_id = b.organization_id
LEFT JOIN organization_defaults d ON d.organization_id = b.organization_id;

-- +goose Down
DROP VIEW binding_policy_view;
DROP FUNCTION rotation_policy_locked_by(boolean, integer, boolean);
DROP FUNCTION rotation_policy_source(boolean, integer, boolean, integer);
DROP FUNCTION rotation_policy_days(integer, boolean, integer, boolean, integer);
DROP TABLE team_rotation_defaults;
