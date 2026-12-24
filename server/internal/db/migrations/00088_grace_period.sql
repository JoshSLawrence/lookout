-- +goose Up

-- The Grace period (docs/design/proposals/rotation-timeline.md §6): how
-- many days after a superseded client secret expires Lookout deletes it, 0
-- to 7. Every Organization starts at 0, which is what Lookout did before:
-- deletion on the day it expires. NULL for a Team or a Rotation binding
-- follows the default, as the other values do. Nothing is kept against a
-- client secret: each cleanup run reads the value in force.
ALTER TABLE organization_defaults
    ADD COLUMN grace_period_days integer NOT NULL DEFAULT 0 CHECK (grace_period_days BETWEEN 0 AND 7),
    ADD COLUMN grace_period_locked boolean NOT NULL DEFAULT false;
ALTER TABLE team_rotation_defaults
    ADD COLUMN grace_period_days integer CHECK (grace_period_days BETWEEN 0 AND 7),
    ADD COLUMN grace_period_locked boolean NOT NULL DEFAULT false,
    -- A Lock needs a value to hold.
    ADD CHECK (NOT grace_period_locked OR grace_period_days IS NOT NULL);
ALTER TABLE rotation_bindings
    ADD COLUMN grace_period_days integer CHECK (grace_period_days BETWEEN 0 AND 7);

-- As in 00061, with the Grace period, the fifth value.
CREATE OR REPLACE VIEW binding_policy_view AS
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

-- +goose Down

-- Every Grace period is lost: the earlier version deletes a superseded
-- client secret once it expires, so one waiting goes at its next cleanup
-- run.
DROP VIEW binding_policy_view;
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

ALTER TABLE rotation_bindings DROP COLUMN grace_period_days;
ALTER TABLE team_rotation_defaults DROP COLUMN grace_period_locked, DROP COLUMN grace_period_days;
ALTER TABLE organization_defaults DROP COLUMN grace_period_locked, DROP COLUMN grace_period_days;
