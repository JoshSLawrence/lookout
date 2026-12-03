-- +goose Up

-- When each digest's send times last moved: when someone changed its
-- cadence, time of day, weekday or day of the month (or, for a member's
-- Organization digest, its time zone), or, for the digests in the
-- Organization's time zone, a Team digest and the extra addresses'
-- schedule, the Organization's time zone (time_zone_changed_at). A digest
-- is due only at a send time after it, so a change never sends one at
-- once for a send time that had already passed; the next digest's period
-- still starts where the last one ended. NULL, as for every row that
-- exists now, is never.
ALTER TABLE team_digest_settings ADD COLUMN schedule_changed_at timestamptz;
ALTER TABLE organization_digest_settings ADD COLUMN schedule_changed_at timestamptz;
ALTER TABLE organization_digest_extra_schedule ADD COLUMN schedule_changed_at timestamptz;
ALTER TABLE organizations ADD COLUMN time_zone_changed_at timestamptz;

-- +goose Down
ALTER TABLE organizations DROP COLUMN time_zone_changed_at;
ALTER TABLE organization_digest_extra_schedule DROP COLUMN schedule_changed_at;
ALTER TABLE organization_digest_settings DROP COLUMN schedule_changed_at;
ALTER TABLE team_digest_settings DROP COLUMN schedule_changed_at;
