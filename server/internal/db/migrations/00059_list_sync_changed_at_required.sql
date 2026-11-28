-- +goose Up

-- An Entra tenant on list sync has a time it switched, sync_mode_changed_at,
-- so the tenant page can say since when (#317). The code sets the two
-- together: a sync that switches a tenant to list sync sets the time, and
-- saving the connection and Test the connection set it as they switch it
-- back. Migration 00056 dated every tenant then on list sync. So none should
-- lack one; one that does anyway, as from an edit by hand, is dated before
-- the constraint holds it: from the latest audit entry that records its
-- switch, or else from the migration. Only an entry of this registration
-- counts, in its Organization and since it was registered, not one from
-- before it was removed and registered again (00056 doesn't check either).
UPDATE entra_tenants t
SET sync_mode_changed_at = coalesce((
    SELECT max(a.created_at) FROM audit_entries a
    WHERE a.action = 'entra_tenant.switched_to_list_sync'
      AND a.target_type = 'entra_tenant' AND a.target_id = t.tenant_id::text
      AND a.organization_id = t.organization_id AND a.created_at >= t.created_at
), now())
WHERE t.sync_mode = 'list' AND t.sync_mode_changed_at IS NULL;

ALTER TABLE entra_tenants
    ADD CONSTRAINT entra_tenants_list_sync_changed_at
        CHECK (sync_mode = 'delta' OR sync_mode_changed_at IS NOT NULL);

-- +goose Down
-- The times the Up dated stay: they're what 00056 would have set.
ALTER TABLE entra_tenants DROP CONSTRAINT entra_tenants_list_sync_changed_at;
