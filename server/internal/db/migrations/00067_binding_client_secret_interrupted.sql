-- +goose Up

-- interrupted is whether an interrupted rotation left the client secret: a
-- rotation created it and never recorded it as current, and the next one
-- that succeeded tracked it as superseded (TrackSupersededClientSecret),
-- with no sign its value reached a Key Vault secret: no rotation's
-- overwrite-tag check named it (seen_in_vault), and the binding hasn't moved
-- since the rotation that created it began, so it was written, if at all,
-- where Lookout looks. A later check that finds it clears it. Only a
-- superseded one can be: it was never current (#272).
--
-- Existing ones stay unmarked: what earlier checks found wasn't kept, so
-- Lookout can't say of any that it found no sign it reached Key Vault.
ALTER TABLE binding_client_secrets
    ADD COLUMN interrupted boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT binding_client_secrets_interrupted_superseded
        CHECK (NOT interrupted OR role = 'superseded');

-- seen_in_vault is whether a rotation's overwrite-tag check found a pending
-- client secret in the binding's Key Vault secret, though it didn't record
-- it as current, such as one too recent to: Lookout then knows its value
-- reached Key Vault, whatever the later checks find. What a worker from
-- before this migration saw isn't known, so pending ones that exist now count
-- as seen, and are never marked. During a rolling upgrade, a worker from
-- before this migration records no sightings on pending ones created after
-- it, which is very unlikely to matter: its own succeed marks nothing.
ALTER TABLE rotation_pending_client_secrets
    ADD COLUMN seen_in_vault boolean NOT NULL DEFAULT false;

UPDATE rotation_pending_client_secrets SET seen_in_vault = true;

-- +goose Down
ALTER TABLE rotation_pending_client_secrets
    DROP COLUMN seen_in_vault;

ALTER TABLE binding_client_secrets
    DROP CONSTRAINT binding_client_secrets_interrupted_superseded,
    DROP COLUMN interrupted;
