-- +goose Up

-- Each Rotation binding keeps its own five numbers (ADR-0016,
-- docs/design/proposals/defaults-grandfathering.md). Until now a NULL
-- followed the Team's or the Organization's default live, and a Lock won
-- over the binding's own value, so changing a default changed every binding
-- that used it. From here a default is only what a new binding starts with.
--
-- Each binding is given the numbers it uses today, so nothing becomes due
-- that wasn't, except one that a lowered longest Lifetime had stopped, which
-- rotates again. The lock is taken first, as the version before may still be
-- running: a binding it saved between the UPDATE and SET NOT NULL would fail
-- the migration.
LOCK TABLE rotation_bindings IN ACCESS EXCLUSIVE MODE;

UPDATE rotation_bindings b
SET lifetime_days = coalesce(v.lifetime_days, 180),
    heads_up_offset_days = coalesce(v.heads_up_offset_days, 40),
    rotation_threshold_days = coalesce(v.rotation_threshold_days, 30),
    deletion_warning_offset_days = coalesce(v.deletion_warning_offset_days, 15),
    grace_period_days = coalesce(v.grace_period_days, 0)
FROM binding_policy_view v
WHERE v.binding_id = b.id;

ALTER TABLE rotation_bindings
    ALTER COLUMN lifetime_days SET NOT NULL,
    ALTER COLUMN heads_up_offset_days SET NOT NULL,
    ALTER COLUMN rotation_threshold_days SET NOT NULL,
    ALTER COLUMN deletion_warning_offset_days SET NOT NULL,
    ALTER COLUMN grace_period_days SET NOT NULL;

DROP VIEW binding_policy_view;
DROP FUNCTION rotation_policy_locked_by(boolean, integer, boolean);
DROP FUNCTION rotation_policy_source(boolean, integer, boolean, integer);
DROP FUNCTION rotation_policy_days(integer, boolean, integer, boolean, integer);

-- +goose Down

-- Every number stays the binding's own, so the earlier version reads the
-- same values, except where a Lock takes over.
ALTER TABLE rotation_bindings
    ALTER COLUMN lifetime_days DROP NOT NULL,
    ALTER COLUMN heads_up_offset_days DROP NOT NULL,
    ALTER COLUMN rotation_threshold_days DROP NOT NULL,
    ALTER COLUMN deletion_warning_offset_days DROP NOT NULL,
    ALTER COLUMN grace_period_days DROP NOT NULL;

-- The functions as in 00061, and the view as in 00088.
CREATE FUNCTION rotation_policy_days(org_days integer, org_locked boolean, team_days integer, team_locked boolean, own_days integer)
RETURNS integer LANGUAGE sql IMMUTABLE PARALLEL SAFE AS $$
    SELECT CASE
        WHEN org_locked THEN org_days
        WHEN team_locked AND team_days IS NOT NULL THEN team_days
        ELSE coalesce(own_days, team_days, org_days)
    END
$$;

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

CREATE FUNCTION rotation_policy_locked_by(org_locked boolean, team_days integer, team_locked boolean)
RETURNS text LANGUAGE sql IMMUTABLE PARALLEL SAFE AS $$
    SELECT CASE WHEN org_locked THEN 'organization' WHEN team_locked AND team_days IS NOT NULL THEN 'team' END
$$;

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
    rotation_policy_locked_by(d.deletion_warning_offset_locked, t.deletion_warning_offset_days, t.deletion_warning_offset_locked) AS deletion_warning_offset_locked_by,
    rotation_policy_days(d.grace_period_days, d.grace_period_locked, t.grace_period_days, t.grace_period_locked, b.grace_period_days) AS grace_period_days,
    rotation_policy_source(d.grace_period_locked, t.grace_period_days, t.grace_period_locked, b.grace_period_days) AS grace_period_source,
    rotation_policy_locked_by(d.grace_period_locked, t.grace_period_days, t.grace_period_locked) AS grace_period_locked_by
FROM rotation_bindings b
LEFT JOIN claims c ON c.app_registration_id = b.app_registration_id AND c.organization_id = b.organization_id
LEFT JOIN team_rotation_defaults t ON t.team_id = c.team_id AND t.organization_id = b.organization_id
LEFT JOIN organization_defaults d ON d.organization_id = b.organization_id;
