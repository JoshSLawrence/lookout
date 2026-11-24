-- +goose Up

-- connection_changed_at is when the vault's connection last changed. A
-- Rotation binding on it that last wrote before then shows as not yet
-- verified. Its vault_verified_at stays, as it also arms the refusal to
-- write over an untagged Key Vault secret, and the vault is the same.
--
-- last_tested_at and last_test_problem are the last test of the vault with
-- its connection: the problem it found, or NULL if it passed.
ALTER TABLE registered_vaults
    ADD COLUMN connection_changed_at timestamptz,
    ADD COLUMN last_tested_at timestamptz,
    ADD COLUMN last_test_problem text,
    ADD CONSTRAINT registered_vaults_last_test_check CHECK (last_test_problem IS NULL OR last_tested_at IS NOT NULL);

-- +goose Down
ALTER TABLE registered_vaults
    DROP CONSTRAINT registered_vaults_last_test_check,
    DROP COLUMN last_test_problem,
    DROP COLUMN last_tested_at,
    DROP COLUMN connection_changed_at;
