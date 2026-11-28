-- +goose Up

-- lease_started_at is when the lease of the rotation that created the
-- pending client secret began, as rotation_bindings.rotation_started_at had
-- it when the client secret was tracked. A move asked for after it came too
-- late for that rotation, which wrote where, and with the connection, the
-- binding had when it began (#277). It's kept here, as the binding's own
-- rotation_started_at ends with any rotation's or cleanup's lease, as when
-- the next rotation fails before it records the write. NULL for one tracked
-- before this was kept, and for one a rotation found by its name
-- (findOrphans), whose value went nowhere: each goes by created_at.
ALTER TABLE rotation_pending_client_secrets
    ADD COLUMN lease_started_at timestamptz;

-- A binding's lease that began before the client secret was created, and is
-- still recorded, is the one it was created under: one that began later
-- isn't.
UPDATE rotation_pending_client_secrets p SET lease_started_at = b.rotation_started_at
FROM rotation_bindings b
WHERE b.id = p.binding_id AND b.rotation_started_at <= p.created_at;

-- +goose Down
ALTER TABLE rotation_pending_client_secrets
    DROP COLUMN lease_started_at;
