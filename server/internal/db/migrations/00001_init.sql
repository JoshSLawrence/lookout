-- +goose Up
-- Intentionally empty: it gives goose a starting version. Later slices add
-- the schema in new migrations, created with
-- `goose -s -dir server/internal/db/migrations create <name> sql`.

-- +goose Down
