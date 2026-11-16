-- +goose Up

-- The rest of a Rotation binding's lifecycle: cleanup of superseded client
-- secrets, Broken bindings, and pausing while the app registration is
-- deleted in Entra.
--
-- A binding's state is derived from three independent conditions, so
-- clearing one leaves whatever the others say (package bindings documents
-- the state machine):
--   - paused_at: the app registration is deleted in Entra. Nothing rotates
--     or is cleaned up until it's restored, which clears it.
--   - broken_at: the current client secret has gone from Entra, removed by
--     something outside Lookout. Scheduled rotation and cleanup stop until a
--     Team owner repairs it, which clears it.
--   - failing_since: rotations keep failing (00015).
-- The first that's set wins: paused, broken, failing, otherwise active.
-- Dropping the old state column drops its checks with it.
ALTER TABLE rotation_bindings
    DROP COLUMN state,
    ADD COLUMN broken_at timestamptz,
    ADD COLUMN paused_at timestamptz,
    ADD COLUMN state text NOT NULL GENERATED ALWAYS AS (
        CASE
            WHEN paused_at IS NOT NULL THEN 'paused'
            WHEN broken_at IS NOT NULL THEN 'broken'
            WHEN failing_since IS NOT NULL THEN 'failing'
            ELSE 'active'
        END
    ) STORED;

-- Cleanup of a superseded client secret: due once it expires, or at once
-- when someone forces it (cleanup_requested_at). The cleanup job records
-- when it last tried and, if it failed, why, which never holds a value.
ALTER TABLE binding_client_secrets
    ADD COLUMN cleanup_requested_at timestamptz,
    ADD COLUMN cleanup_attempted_at timestamptz,
    ADD COLUMN cleanup_error text CHECK (length(cleanup_error) <= 2000),
    ADD CONSTRAINT binding_client_secrets_cleanup_superseded CHECK (cleanup_requested_at IS NULL OR role = 'superseded');

-- The cleanup scheduler reads superseded client secrets' expiry.
CREATE INDEX binding_client_secrets_superseded_end_at_idx ON binding_client_secrets (end_at) WHERE role = 'superseded';

-- +goose Down
DROP INDEX binding_client_secrets_superseded_end_at_idx;
ALTER TABLE binding_client_secrets
    DROP CONSTRAINT binding_client_secrets_cleanup_superseded,
    DROP COLUMN cleanup_error,
    DROP COLUMN cleanup_attempted_at,
    DROP COLUMN cleanup_requested_at;
ALTER TABLE rotation_bindings
    DROP COLUMN state,
    DROP COLUMN paused_at,
    DROP COLUMN broken_at,
    ADD COLUMN state text NOT NULL DEFAULT 'active' CHECK (state IN ('active', 'failing'));
UPDATE rotation_bindings SET state = 'failing' WHERE failing_since IS NOT NULL;
ALTER TABLE rotation_bindings ADD CONSTRAINT rotation_bindings_failing_check CHECK ((state = 'failing') = (failing_since IS NOT NULL));
