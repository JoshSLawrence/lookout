-- +goose Up

-- Whether Lookout can decrypt a connection's stored client secret. The
-- worker opens every Entra connection's and Mail connection's client secret
-- as it starts: one that doesn't decrypt, because the master key version
-- that sealed it isn't configured or its ciphertext was tampered with, is
-- marked here, with what to do, and the connection doesn't work until it's
-- fixed. The mark clears when a later start decrypts it again, or when a
-- new client secret is stored. It never holds the value.
ALTER TABLE entra_tenants
    ADD COLUMN client_secret_unreadable_at timestamptz,
    ADD COLUMN client_secret_unreadable_reason text CHECK (length(client_secret_unreadable_reason) <= 2000),
    ADD CONSTRAINT entra_tenants_client_secret_unreadable_check
        CHECK ((client_secret_unreadable_at IS NULL) = (client_secret_unreadable_reason IS NULL));

ALTER TABLE mail_connections
    ADD COLUMN client_secret_unreadable_at timestamptz,
    ADD COLUMN client_secret_unreadable_reason text CHECK (length(client_secret_unreadable_reason) <= 2000),
    ADD CONSTRAINT mail_connections_client_secret_unreadable_check
        CHECK ((client_secret_unreadable_at IS NULL) = (client_secret_unreadable_reason IS NULL));

-- +goose Down
ALTER TABLE mail_connections
    DROP CONSTRAINT mail_connections_client_secret_unreadable_check,
    DROP COLUMN client_secret_unreadable_reason,
    DROP COLUMN client_secret_unreadable_at;
ALTER TABLE entra_tenants
    DROP CONSTRAINT entra_tenants_client_secret_unreadable_check,
    DROP COLUMN client_secret_unreadable_reason,
    DROP COLUMN client_secret_unreadable_at;
