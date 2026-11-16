-- +goose Up

-- An hour is the longest sync interval an Organization admin can set
-- (tenancy.MaxSyncIntervalSeconds). The API checks it before every write;
-- this is the backstop. Nothing could set a longer one before, but clamp
-- any that was set by hand so the constraint can be added.
UPDATE organizations SET sync_interval_seconds = 3600 WHERE sync_interval_seconds > 3600;
ALTER TABLE organizations
    ADD CONSTRAINT organizations_sync_interval_seconds_max CHECK (sync_interval_seconds <= 3600);

-- +goose Down
ALTER TABLE organizations DROP CONSTRAINT organizations_sync_interval_seconds_max;
