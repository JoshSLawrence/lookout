-- +goose Up

-- What Organization admins were last emailed about the health of a Registered
-- vault or a Key Vault connection (package vaulthealth), so that they're
-- emailed once when it becomes failing, and once when it works again.
--
-- notified_failing_since is since when the Failing email said it was failing,
-- and NULL once the Working again one is recorded: it's set while that's the last
-- one. A check that decides nothing can clear failing_since meanwhile.
-- recovered_notified_at is when the last Working again one was: the next Failing
-- one waits until a while after it.
--
-- last_test_no_token is whether a vault's last test got no Key Vault token from
-- Entra at all, rather than one that the vault refused: that's its connection's
-- problem, which a vault never sends an email for. failing_own is whether its
-- first failure, or what it's failing since, was the vault's own problem, rather
-- than that.
--
-- One that's failing already is emailed about at its next check.
ALTER TABLE registered_vaults
    ADD COLUMN notified_failing_since timestamptz,
    ADD COLUMN recovered_notified_at timestamptz,
    ADD COLUMN last_test_no_token boolean,
    ADD COLUMN failing_own boolean;

ALTER TABLE key_vault_connections
    ADD COLUMN notified_failing_since timestamptz,
    ADD COLUMN recovered_notified_at timestamptz;

-- +goose Down
ALTER TABLE key_vault_connections
    DROP COLUMN recovered_notified_at,
    DROP COLUMN notified_failing_since;
ALTER TABLE registered_vaults
    DROP COLUMN failing_own,
    DROP COLUMN last_test_no_token,
    DROP COLUMN recovered_notified_at,
    DROP COLUMN notified_failing_since;
