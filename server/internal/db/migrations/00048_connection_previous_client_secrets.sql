-- +goose Up

-- The client secret a connection had before its last self-rotation, sealed
-- with its connection's AAD, as its current one is (ADR-0014). Entra can refuse
-- a new client secret for several minutes, and Lookout then uses this one, for
-- an hour after the switch at most.
--
-- It's a table of its own, rather than columns of each connection's, so that
-- whatever reads a connection doesn't read this: only the queries in
-- connection_previous_client_secrets.sql do, and they return it only while it
-- may be used, by this server's clock. The worker deletes it after that. If it
-- doesn't run, the row stays, and can't be used.
--
-- generation is its self-rotation's as of the switch. Saving a client secret,
-- or the connection's app registration, moves that on, so the row can't be used
-- again even if an api from before this table, which doesn't delete it, saves
-- one.
CREATE TABLE connection_previous_client_secrets (
    self_rotation_id uuid PRIMARY KEY REFERENCES connection_self_rotations (id) ON DELETE CASCADE,
    generation integer NOT NULL,
    key_version integer NOT NULL CHECK (key_version >= 1),
    ciphertext bytea NOT NULL,
    switched_at timestamptz NOT NULL DEFAULT now(),
    usable_until timestamptz NOT NULL,
    CONSTRAINT connection_previous_client_secrets_usable_until_check
        CHECK (usable_until > switched_at AND usable_until <= switched_at + interval '1 hour')
);

-- +goose Down

DROP TABLE connection_previous_client_secrets;
