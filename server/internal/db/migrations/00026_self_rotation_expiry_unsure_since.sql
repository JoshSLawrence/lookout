-- +goose Up

-- When a run of looks at the connection's client secret that couldn't
-- tell when it expires started: each read of its app registration failed
-- in a way that may pass, such as a timeout, throttling or a server error.
-- Such a look keeps the expiry status Lookout had, but after 24 hours of
-- them in a row Lookout can't see the credential, and says so, which
-- expiry_unseen_by_outage records. A look that gets a definite answer, or
-- doesn't need to read the app registration, clears both.
ALTER TABLE connection_self_rotations
    ADD COLUMN expiry_unsure_since timestamptz,
    ADD COLUMN expiry_unseen_by_outage boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE connection_self_rotations
    DROP COLUMN expiry_unseen_by_outage,
    DROP COLUMN expiry_unsure_since;
