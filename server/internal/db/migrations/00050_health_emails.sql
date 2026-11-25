-- +goose Up

-- What Organization admins were last emailed about the health of a Registered
-- vault or a Key Vault connection (package vaulthealth), so that they're
-- emailed once when it becomes failing, and once when it works again.
--
-- failing_notified_at is when the Failing email was recorded, and NULL once the
-- Working again one is; notified_failing_since is the failing_since it said,
-- which a check that decides nothing can clear meanwhile. recovered_notified_at
-- is when the last Working again one was: the next Failing one waits until a
-- while after it.
--
-- connection_check_asked_at is when a check of a vault that came to get no
-- token, or to be failing for that, last doubted its connection: until that has
-- been checked since, the vault sends no email for what may be the connection's
-- cause. It's NULL while the vault's last check got one.
--
-- One that's failing already is emailed about at its next check.
ALTER TABLE registered_vaults
    ADD COLUMN failing_notified_at timestamptz,
    ADD COLUMN notified_failing_since timestamptz,
    ADD COLUMN recovered_notified_at timestamptz,
    ADD COLUMN connection_check_asked_at timestamptz,
    ADD CONSTRAINT registered_vaults_failing_notified_check CHECK ((failing_notified_at IS NULL) = (notified_failing_since IS NULL));

ALTER TABLE key_vault_connections
    ADD COLUMN failing_notified_at timestamptz,
    ADD COLUMN notified_failing_since timestamptz,
    ADD COLUMN recovered_notified_at timestamptz,
    ADD CONSTRAINT key_vault_connections_failing_notified_check CHECK ((failing_notified_at IS NULL) = (notified_failing_since IS NULL));

-- +goose Down
ALTER TABLE key_vault_connections
    DROP CONSTRAINT key_vault_connections_failing_notified_check,
    DROP COLUMN recovered_notified_at,
    DROP COLUMN notified_failing_since,
    DROP COLUMN failing_notified_at;
ALTER TABLE registered_vaults
    DROP CONSTRAINT registered_vaults_failing_notified_check,
    DROP COLUMN connection_check_asked_at,
    DROP COLUMN recovered_notified_at,
    DROP COLUMN notified_failing_since,
    DROP COLUMN failing_notified_at;
