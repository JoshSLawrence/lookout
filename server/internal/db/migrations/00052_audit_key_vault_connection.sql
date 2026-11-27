-- +goose Up

-- A Key Vault connection's page shows its Activity: the audit entries it's
-- the target of, by Lookout's ID for it (package audit, Filter's
-- KeyVaultConnection). Like each of the audit log's other filters, it has an
-- index that leads with the Organization and is in ID order once the
-- connection is fixed (migration 00024), so Postgres reads only that
-- connection's entries, newest first, and stops after a page. Only the
-- entries about a Key Vault connection are in it.
CREATE INDEX audit_entries_key_vault_connection_idx ON audit_entries (organization_id, target_id, id DESC)
    WHERE target_type = 'key_vault_connection';

-- +goose Down
DROP INDEX audit_entries_key_vault_connection_idx;
