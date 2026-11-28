-- +goose Up

-- rotation_write_now_used_at is the request to write without waiting (its
-- rotation_write_now_at) that the rotation holding the lease went by when its
-- wait ended, or was skipped, or NULL if there was none, and
-- rotation_write_now_used_by who made it, as rotation_write_now_by had it.
-- From then on, that rotation writes, and a request made since, by Force
-- rotation with Write now (rotation_write_now_forced, 00060), is for the
-- rotation after it: its outcome clears only the one it went by, and it's
-- the one it went by that people see it writing for (#276). A wait that ends
-- before it looks goes by Write now pressed since its last look, which was
-- for it. They end with the rotation's outcome, but stay once it's
-- interrupted, for the rotation that takes its place (TakeRotationLease,
-- #326).
ALTER TABLE rotation_bindings
    ADD COLUMN rotation_write_now_used_at timestamptz,
    ADD COLUMN rotation_write_now_used_by uuid REFERENCES accounts (id) ON DELETE SET NULL,
    ADD CONSTRAINT rotation_bindings_write_now_used_check
        CHECK (rotation_write_now_used_by IS NULL OR rotation_write_now_used_at IS NOT NULL);

-- A rotation past its wait as this runs went by the request there is, if any,
-- as rotations did until now.
UPDATE rotation_bindings SET rotation_write_now_used_at = rotation_write_now_at, rotation_write_now_used_by = rotation_write_now_by
WHERE rotation_created_at IS NOT NULL AND rotation_writes_at IS NULL;

-- +goose Down
ALTER TABLE rotation_bindings
    DROP CONSTRAINT rotation_bindings_write_now_used_check,
    DROP COLUMN rotation_write_now_used_by,
    DROP COLUMN rotation_write_now_used_at;
