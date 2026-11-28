-- +goose Up

-- rotation_write_now_forced is whether the request to write without waiting
-- (rotation_write_now_at) was made by Force rotation with Write now, rather
-- than by Write now for a rotation that waits. It describes the request there
-- is, which only RequestWriteNow sets, and means nothing without one. A
-- forced request that the rotation in progress didn't go by is for the
-- rotation forced, after it; Write now is only ever for the one in progress,
-- which goes by it even if its wait ends before it looks (#326).
ALTER TABLE rotation_bindings
    ADD COLUMN rotation_write_now_forced boolean NOT NULL DEFAULT false;

-- A request that a rotation past its wait didn't go by was made since, and
-- only Force rotation with Write now asks then.
UPDATE rotation_bindings SET rotation_write_now_forced = true
WHERE rotation_created_at IS NOT NULL AND rotation_writes_at IS NULL
  AND rotation_write_now_at IS NOT NULL AND rotation_write_now_at IS DISTINCT FROM rotation_write_now_used_at;

-- +goose Down
ALTER TABLE rotation_bindings
    DROP COLUMN rotation_write_now_forced;
