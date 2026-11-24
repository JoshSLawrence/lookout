-- +goose Up

-- version counts the changes to a vault's name, connection and sharing, so a
-- change made from a stale copy is refused rather than undoing another. A
-- test doesn't count. It starts at 1, so a change that leaves it out, which
-- reads as 0, is refused too.
--
-- connection_changed_at is when the vault's connection last changed. A
-- Rotation binding on it that last wrote before then shows as not yet
-- verified. Its vault_verified_at stays, as it also arms the refusal to
-- write over an untagged Key Vault secret, and the vault is the same.
--
-- last_tested_at, last_tested_client_id and last_test_problem are the last
-- test of the vault with its connection: the client ID it used, and the
-- problem it found, or NULL if it passed. Once the connection has another
-- client ID, it says nothing about it.
--
-- While a vault is shared_with_all_teams, its registered_vault_teams rows
-- share it with nobody: they only remember the Teams last selected, so a
-- Team that loses it as All Teams ends is recorded.
ALTER TABLE registered_vaults
    ADD COLUMN version integer NOT NULL DEFAULT 1
        CONSTRAINT registered_vaults_version_check CHECK (version >= 1),
    ADD COLUMN connection_changed_at timestamptz,
    ADD COLUMN last_tested_at timestamptz,
    ADD COLUMN last_tested_client_id uuid,
    ADD COLUMN last_test_problem text,
    ADD CONSTRAINT registered_vaults_last_test_check CHECK (
        (last_tested_at IS NULL) = (last_tested_client_id IS NULL)
        AND (last_test_problem IS NULL OR last_tested_at IS NOT NULL));

-- +goose Down
ALTER TABLE registered_vaults
    DROP CONSTRAINT registered_vaults_last_test_check,
    DROP COLUMN last_test_problem,
    DROP COLUMN last_tested_client_id,
    DROP COLUMN last_tested_at,
    DROP COLUMN connection_changed_at,
    DROP COLUMN version;
