-- +goose Up

-- Scheduled checks of Registered vaults and Key Vault connections: the tests
-- an Organization admin runs, which the worker also runs (package
-- vaulthealth).
--
-- failing_since is since when a vault's checks have failed: at once for a
-- problem that a person has to fix, and from the second failure in a row for
-- one that may pass. It means nothing while the last test passed
-- (last_test_problem is NULL), or was of another client ID than its connection
-- has now. No constraint says so, as an api from before this column stores a
-- test that passed without clearing it.
ALTER TABLE registered_vaults ADD COLUMN failing_since timestamptz;

-- As a Registered vault's last test (00043): when Lookout last got, or failed
-- to get, a new Key Vault token with the connection, and what was wrong, or
-- NULL if it got one. Its client ID never changes, so it isn't kept.
ALTER TABLE key_vault_connections
    ADD COLUMN last_checked_at timestamptz,
    ADD COLUMN last_check_problem text,
    ADD COLUMN failing_since timestamptz,
    ADD CONSTRAINT key_vault_connections_last_check_check CHECK (
        (last_check_problem IS NULL OR last_checked_at IS NOT NULL)
        AND (failing_since IS NULL OR last_check_problem IS NOT NULL));

-- +goose Down
ALTER TABLE key_vault_connections
    DROP CONSTRAINT key_vault_connections_last_check_check,
    DROP COLUMN failing_since,
    DROP COLUMN last_check_problem,
    DROP COLUMN last_checked_at;
ALTER TABLE registered_vaults DROP COLUMN failing_since;
