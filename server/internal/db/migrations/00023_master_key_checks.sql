-- +goose Up

-- Key check values (ADR-0011): for each master key version, a known value
-- sealed with that version's key, bound to "keycheck:<version>". api and
-- worker open each one at start, and refuse to start if their key for a
-- version doesn't open it, so a keyring with the wrong key for a version
-- is caught before it seals anything or marks a connection broken. The
-- first process to start with a version records its value; the others
-- check against it. A version's value is never resealed under another
-- key, so its columns aren't named like the sealed columns package reseal
-- reseals. The app role may only read and insert rows.
CREATE TABLE master_key_checks (
    version integer PRIMARY KEY CHECK (version >= 1),
    check_value bytea NOT NULL CHECK (length(check_value) > 0),
    created_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE master_key_checks;
