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

-- client_secret_view, now with a client secret that a rotation has created
-- and not yet recorded (pending) counted as managed too: it belongs to that
-- binding's rotation, which may yet remove it, so nothing else may adopt
-- it.
CREATE OR REPLACE VIEW client_secret_view AS
SELECT
    s.id,
    s.app_registration_id,
    s.key_id,
    s.display_name,
    s.hint,
    s.start_at,
    s.end_at,
    s.first_synced_at,
    EXISTS (
        SELECT 1 FROM binding_client_secrets m
        WHERE m.app_registration_id = s.app_registration_id AND m.key_id = s.key_id
        UNION ALL
        SELECT 1 FROM rotation_pending_client_secrets p
        JOIN rotation_bindings b ON b.id = p.binding_id
        WHERE b.app_registration_id = s.app_registration_id AND p.key_id = s.key_id
    ) AS managed
FROM client_secrets s;

-- +goose Down
CREATE OR REPLACE VIEW client_secret_view AS
SELECT
    s.id,
    s.app_registration_id,
    s.key_id,
    s.display_name,
    s.hint,
    s.start_at,
    s.end_at,
    s.first_synced_at,
    EXISTS (
        SELECT 1 FROM binding_client_secrets m
        WHERE m.app_registration_id = s.app_registration_id AND m.key_id = s.key_id
    ) AS managed
FROM client_secrets s;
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
