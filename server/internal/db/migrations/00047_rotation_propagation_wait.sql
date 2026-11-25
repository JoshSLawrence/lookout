-- +goose Up

-- The propagation wait: a rotation holds its new client secret's value in
-- the worker's memory for a while before writing it to Key Vault, so that
-- Entra accepts it everywhere by the time an application reads it
-- (ADR-0002). The value itself is never here: only when things happened.
--
-- While a rotation holds the binding's lease, rotation_created_at is when
-- Lookout recorded the client secret it created, and rotation_writes_at,
-- while it waits, is when the wait ends. Both end with the lease; one left by
-- a rotation that was interrupted means nothing once its lease has expired.
--
-- rotation_write_now_at is when someone, rotation_write_now_by, asked for
-- the value to be written without waiting. It's for one rotation: that
-- rotation's outcome clears it. It's null if their Account is gone.
ALTER TABLE rotation_bindings
    ADD COLUMN rotation_created_at timestamptz,
    ADD COLUMN rotation_writes_at timestamptz,
    ADD COLUMN rotation_write_now_at timestamptz,
    ADD COLUMN rotation_write_now_by uuid REFERENCES accounts (id) ON DELETE SET NULL,
    ADD CONSTRAINT rotation_bindings_writes_at_check CHECK (rotation_writes_at IS NULL OR rotation_created_at IS NOT NULL),
    ADD CONSTRAINT rotation_bindings_write_now_check CHECK (rotation_write_now_by IS NULL OR rotation_write_now_at IS NOT NULL);

-- +goose Down
ALTER TABLE rotation_bindings
    DROP CONSTRAINT rotation_bindings_write_now_check,
    DROP CONSTRAINT rotation_bindings_writes_at_check,
    DROP COLUMN rotation_write_now_by,
    DROP COLUMN rotation_write_now_at,
    DROP COLUMN rotation_writes_at,
    DROP COLUMN rotation_created_at;
