-- +goose Up

-- rotation_write_now_used_at is the request to write without waiting (its
-- rotation_write_now_at) that the rotation holding the lease went by when its
-- wait ended, or was skipped, or NULL if there was none. From then on, that
-- rotation writes, and a request made since is for the rotation after it:
-- its outcome clears only the one it went by (#276). Like
-- rotation_created_at, it ends with the lease.
ALTER TABLE rotation_bindings
    ADD COLUMN rotation_write_now_used_at timestamptz;

-- A rotation past its wait as this runs went by the request there is, if any,
-- as rotations did until now.
UPDATE rotation_bindings SET rotation_write_now_used_at = rotation_write_now_at
WHERE rotation_created_at IS NOT NULL AND rotation_writes_at IS NULL;

-- +goose Down
ALTER TABLE rotation_bindings
    DROP COLUMN rotation_write_now_used_at;
