-- +goose Up

-- Scheduled checks of Registered vaults and Key Vault connections: the tests
-- an Organization admin runs, which the worker also runs (package
-- vaulthealth).
--
-- first_failure_at is when the first of a vault's checks that have failed in a
-- row did, and failing_since since when that has counted as failing: at once for
-- a problem that a person has to fix, and, for one that may pass, from a failure
-- long enough after the first. They mean nothing while the last test passed
-- (last_test_problem is NULL), or was of another client ID than its connection
-- has now. No constraint says so, as an api from before these columns stores a
-- test that passed without clearing them.
ALTER TABLE registered_vaults
    ADD COLUMN first_failure_at timestamptz,
    ADD COLUMN failing_since timestamptz;

-- As a Registered vault's last test (00043): when Lookout last got, or failed
-- to get, a new Key Vault token with the connection, and what was wrong, or
-- NULL if it got one. Its client ID never changes, so it isn't kept.
ALTER TABLE key_vault_connections
    ADD COLUMN last_checked_at timestamptz,
    ADD COLUMN last_check_problem text,
    ADD COLUMN first_failure_at timestamptz,
    ADD COLUMN failing_since timestamptz,
    ADD CONSTRAINT key_vault_connections_last_check_check CHECK (
        (last_check_problem IS NULL OR last_checked_at IS NOT NULL)
        AND (first_failure_at IS NULL OR last_check_problem IS NOT NULL)
        AND (failing_since IS NULL OR last_check_problem IS NOT NULL));

-- +goose Down
ALTER TABLE key_vault_connections
    DROP CONSTRAINT key_vault_connections_last_check_check,
    DROP COLUMN failing_since,
    DROP COLUMN first_failure_at,
    DROP COLUMN last_check_problem,
    DROP COLUMN last_checked_at;
ALTER TABLE registered_vaults
    DROP COLUMN failing_since,
    DROP COLUMN first_failure_at;
