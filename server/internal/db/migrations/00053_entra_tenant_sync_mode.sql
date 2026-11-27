-- +goose Up

-- How Lookout syncs an Entra tenant (issue #299). 'delta' is a delta query of
-- app registrations, as every Entra tenant had until now. 'list' is a list
-- sync, for an Entra tenant that has no delta queries, such as an Azure AD B2C
-- tenant: it reads every app registration each time, every 5 minutes. The
-- sync detects it when Microsoft Graph refuses a delta query as unsupported,
-- and it's never set by hand. Saving the connection sets it back to 'delta',
-- so the next sync tries a delta query again.
ALTER TABLE entra_tenants
    ADD COLUMN sync_mode text NOT NULL DEFAULT 'delta' CHECK (sync_mode IN ('delta', 'list'));

-- +goose Down
ALTER TABLE entra_tenants DROP COLUMN sync_mode;
