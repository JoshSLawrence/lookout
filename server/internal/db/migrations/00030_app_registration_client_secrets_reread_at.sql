-- +goose Up

-- When a re-read last read the app registration's client secrets from
-- Graph and wrote what it found: the database's clock as its batch was
-- listed, before Graph was read. Broken detection counts it as a look at
-- the app registration's client secrets, as it does a successful sync, so
-- an Entra tenant whose syncs keep failing still finds Broken bindings.
ALTER TABLE app_registrations ADD COLUMN client_secrets_reread_at timestamptz;

-- +goose Down
ALTER TABLE app_registrations DROP COLUMN client_secrets_reread_at;
