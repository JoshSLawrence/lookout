-- +goose Up

-- interrupted is whether an interrupted rotation left the client secret: a
-- rotation created it and never recorded it as current, and the next one
-- that succeeded tracked it as superseded (TrackSupersededClientSecret),
-- finding no sign its value reached the Key Vault secret: its overwrite-tag
-- check didn't name it. Only a superseded one can be: it was never current
-- (#272).
--
-- Existing ones are those inserted already superseded, which only
-- TrackSupersededClientSecret does: added_at and superseded_at are then the
-- same now(), which Postgres holds still for a transaction. Every other
-- superseded one was inserted as current and superseded by a later
-- transaction, so its two differ. What the tag check found then wasn't
-- kept, so this also marks the rare one it named but didn't record, such as
-- one expired or too recent. A worker from before this migration leaves
-- interrupted false on those it tracks, which only makes the pages say less.
ALTER TABLE binding_client_secrets
    ADD COLUMN interrupted boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT binding_client_secrets_interrupted_superseded
        CHECK (NOT interrupted OR role = 'superseded');

UPDATE binding_client_secrets SET interrupted = true
WHERE role = 'superseded' AND added_at = superseded_at;

-- +goose Down
ALTER TABLE binding_client_secrets
    DROP CONSTRAINT binding_client_secrets_interrupted_superseded,
    DROP COLUMN interrupted;
