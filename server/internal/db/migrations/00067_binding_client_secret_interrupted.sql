-- +goose Up

-- interrupted is whether an interrupted rotation left the client secret: a
-- rotation created it and never recorded it as current, and the next one
-- that succeeded tracked it as superseded (TrackSupersededClientSecret),
-- with no sign its value reached a Key Vault secret: it was never sent to Key
-- Vault or seen there (seen_in_vault), and the binding hasn't moved since the
-- rotation that created it began, so it was written, if at all, where Lookout
-- looks. A later record or sighting clears it: a check or a read that finds
-- it, or the rotation that created it, stalled, recording it as sent just
-- before its write, and again after the write, as a backup. Only a superseded one can
-- be: it was never current (#272).
--
-- Existing ones stay unmarked: what earlier checks found wasn't kept, so
-- Lookout can't say of any that it found no sign it reached Key Vault.
ALTER TABLE binding_client_secrets
    ADD COLUMN interrupted boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT binding_client_secrets_interrupted_superseded
        CHECK (NOT interrupted OR role = 'superseded');

-- seen_in_vault is whether a pending client secret's value was sent to or
-- seen in the binding's Key Vault secret: the rotation that created it
-- records it before its write, and a rotation's overwrite-tag checks, and its
-- reads after a write whose answer was lost, record what they find, though
-- they don't record it as current, such as one too recent to. Its value may
-- then have reached Key Vault, whatever later checks find.
--
-- It defaults to true, and InsertPendingClientSecret sets it false: what a
-- worker from before this migration sent or saw isn't known, so the pending
-- ones that exist now, and any such a worker inserts during a rolling
-- upgrade, count as sent, and are never marked.
ALTER TABLE rotation_pending_client_secrets
    ADD COLUMN seen_in_vault boolean NOT NULL DEFAULT true;

-- +goose Down
ALTER TABLE rotation_pending_client_secrets
    DROP COLUMN seen_in_vault;

ALTER TABLE binding_client_secrets
    DROP CONSTRAINT binding_client_secrets_interrupted_superseded,
    DROP COLUMN interrupted;
