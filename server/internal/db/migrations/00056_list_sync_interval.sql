-- +goose Up

-- How often an Entra tenant that has no delta queries has a list sync
-- (issue #299, slice 2). An Organization admin sets it on the Defaults page,
-- apart from the sync interval, which neither bounds nor follows it: each list
-- sync reads and rewrites every app registration. It was 5 minutes for every
-- Organization (entra.ListSyncInterval), so that's where each starts. The API
-- checks the bounds, 5 minutes to an hour (tenancy.MinListSyncIntervalSeconds
-- and MaxListSyncIntervalSeconds), before every write; this is the backstop.
ALTER TABLE organizations
    ADD COLUMN list_sync_interval_seconds integer NOT NULL DEFAULT 300
        CONSTRAINT organizations_list_sync_interval_seconds_range
        CHECK (list_sync_interval_seconds BETWEEN 300 AND 3600);

-- When the Entra tenant last changed sync_mode: when a sync found it has no
-- delta queries, or Test the connection found it has them again. The tenant
-- page says since when it has had list syncs. A sync that read another
-- value as it began doesn't write its own mode over the one stored. NULL for
-- one that has had delta queries from the start. Saving the connection sets
-- sync_mode back to 'delta' and this with it, if it changes.
ALTER TABLE entra_tenants ADD COLUMN sync_mode_changed_at timestamptz;

-- The Entra tenants that already have list syncs switched when Lookout
-- recorded it in the audit log.
UPDATE entra_tenants t
SET sync_mode_changed_at = coalesce((
    SELECT max(a.created_at) FROM audit_entries a
    WHERE a.action = 'entra_tenant.switched_to_list_sync'
      AND a.target_type = 'entra_tenant' AND a.target_id = t.tenant_id::text
), now())
WHERE t.sync_mode = 'list';

-- +goose Down
ALTER TABLE entra_tenants DROP COLUMN sync_mode_changed_at;
ALTER TABLE organizations DROP COLUMN list_sync_interval_seconds;
