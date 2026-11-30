-- +goose Up

-- interrupted is whether an interrupted rotation left the client secret: a
-- rotation created it and never recorded it as current, and the next one
-- that succeeded tracked it as superseded (TrackSupersededClientSecret),
-- with no sign its value reached a Key Vault secret: no rotation's
-- overwrite-tag check named it (seen_in_vault), and the binding hasn't moved
-- since the rotation that created it began, so it was written, if at all,
-- where Lookout looks. Only a superseded one can be: it was never current
-- (#272).
--
-- seen_in_vault is whether a rotation's overwrite-tag check found a pending
-- client secret in the binding's Key Vault secret, though it didn't record
-- it as current, such as one too recent to: Lookout then knows its value
-- reached Key Vault, whatever the later checks find. Pending ones from
-- before this migration have no sightings recorded.
--
-- Existing ones are those inserted already superseded, which only
-- TrackSupersededClientSecret does: added_at and superseded_at are then the
-- same now(), which Postgres holds still for a transaction. Every other
-- superseded one was inserted as current and superseded by a later
-- transaction, so its two differ. What the tag check found then wasn't
-- kept, so this also marks the rare one a check named but didn't record,
-- such as one expired or too recent, or one written before a move. A worker from before this migration leaves
-- interrupted false on those it tracks, which only makes the pages say less.
ALTER TABLE binding_client_secrets
    ADD COLUMN interrupted boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT binding_client_secrets_interrupted_superseded
        CHECK (NOT interrupted OR role = 'superseded');

ALTER TABLE rotation_pending_client_secrets
    ADD COLUMN seen_in_vault boolean NOT NULL DEFAULT false;

UPDATE binding_client_secrets SET interrupted = true
WHERE role = 'superseded' AND added_at = superseded_at;

-- +goose Down
ALTER TABLE rotation_pending_client_secrets
    DROP COLUMN seen_in_vault;

ALTER TABLE binding_client_secrets
    DROP CONSTRAINT binding_client_secrets_interrupted_superseded,
    DROP COLUMN interrupted;
