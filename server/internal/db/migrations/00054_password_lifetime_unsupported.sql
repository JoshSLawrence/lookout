-- +goose Up

-- 'unsupported': Microsoft Graph refused to read the Entra tenant's app
-- management policy for a reason no permission changes, such as a 400 from a
-- tenant that doesn't offer the policy (issue #299). 'unreadable' stays for a
-- connection that may not read it (a 401 or 403), which a permission fixes.
ALTER TABLE entra_tenants DROP CONSTRAINT entra_tenants_password_lifetime_status_check;
ALTER TABLE entra_tenants ADD CONSTRAINT entra_tenants_password_lifetime_status_check
    CHECK (password_lifetime_status IN ('unknown', 'not_set', 'set', 'unreadable', 'unsupported'));

-- +goose Down
UPDATE entra_tenants SET password_lifetime_status = 'unreadable' WHERE password_lifetime_status = 'unsupported';
ALTER TABLE entra_tenants DROP CONSTRAINT entra_tenants_password_lifetime_status_check;
ALTER TABLE entra_tenants ADD CONSTRAINT entra_tenants_password_lifetime_status_check
    CHECK (password_lifetime_status IN ('unknown', 'not_set', 'set', 'unreadable'));
