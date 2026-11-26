-- +goose Up

-- The health of an Entra connection (package vaulthealth), so that Organization
-- admins are emailed once when it becomes failing, and once when it works again,
-- as they are about a Key Vault connection.
--
-- It has two parts. Its syncs: last_sync_problem is what the last sync that
-- failed found, NULL once one passes; first_sync_failure_at when the first of
-- the syncs that have failed in a row did; sync_failures how many of them
-- there are; sync_failing_since since when that has counted as failing. And, while vaults are reached with it, its Key Vault
-- token, which a check of its own gets, as a Key Vault connection's does:
-- key_vault_checked_at, key_vault_problem, key_vault_first_failure_at and
-- key_vault_failing_since are what that found, as those of
-- key_vault_connections are. notified_failing_since and recovered_notified_at
-- are as on key_vault_connections; notified_problem is what the connection was
-- last found failing for while that email is the last, as sync:<problem>,
-- permissions:<problem> or key_vault:<problem>, for the one that it works again,
-- which may follow a check after the one that cleared it; failing_notified_at
-- is when that email was recorded, which a check of its Key Vault token must
-- follow for it to work again.
--
-- write_insufficient_since is since when the checks of its permissions, which
-- some syncs make, have found its Write mode Insufficient, the third part of its
-- health, which only those checks decide: the syncs between them pass.
--
-- What's failing already is emailed about once it fails again (no backfill):
-- at the next sync, or, for what may pass, 10 minutes after it.
ALTER TABLE entra_tenants
    ADD COLUMN last_sync_problem text,
    ADD COLUMN first_sync_failure_at timestamptz,
    ADD COLUMN sync_failures integer NOT NULL DEFAULT 0,
    ADD COLUMN sync_failing_since timestamptz,
    ADD COLUMN key_vault_checked_at timestamptz,
    ADD COLUMN key_vault_problem text,
    ADD COLUMN key_vault_first_failure_at timestamptz,
    ADD COLUMN key_vault_failing_since timestamptz,
    ADD COLUMN notified_failing_since timestamptz,
    ADD COLUMN recovered_notified_at timestamptz,
    ADD COLUMN notified_problem text,
    ADD COLUMN failing_notified_at timestamptz,
    ADD COLUMN write_insufficient_since timestamptz;

-- +goose Down
ALTER TABLE entra_tenants
    DROP COLUMN write_insufficient_since,
    DROP COLUMN failing_notified_at,
    DROP COLUMN notified_problem,
    DROP COLUMN recovered_notified_at,
    DROP COLUMN notified_failing_since,
    DROP COLUMN key_vault_failing_since,
    DROP COLUMN key_vault_first_failure_at,
    DROP COLUMN key_vault_problem,
    DROP COLUMN key_vault_checked_at,
    DROP COLUMN sync_failing_since,
    DROP COLUMN sync_failures,
    DROP COLUMN first_sync_failure_at,
    DROP COLUMN last_sync_problem;
