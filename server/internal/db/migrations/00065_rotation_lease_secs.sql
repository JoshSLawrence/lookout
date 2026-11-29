-- +goose Up

-- rotation_lease_secs is how long the lease that rotation_started_at dates
-- lasts (bindings.LeaseTimeout), as the worker that took it set it from its
-- own propagation wait. Whatever asks whether a binding's lease is still held
-- judges it by this, never by its own wait, which may be shorter, as while
-- LOOKOUT_ROTATION_PROPAGATION_WAIT changes worker by worker (#303). It means
-- nothing without a lease, and goes back to its default when one ends.
--
-- The default, 4200 seconds, is the longest lease of any wait
-- (config.MaxPropagationWait): a lease this migration finds is judged as if it
-- were the longest there can be. A worker from before it neither sets nor
-- resets the column, so a lease one takes while workers are upgraded is judged
-- by whatever the column holds: the default, unless a newer worker's lease
-- that never ended, as when that worker died, left a shorter length there.
-- So LOOKOUT_ROTATION_PROPAGATION_WAIT mustn't change in the rollout that
-- applies this (docs/self-hosting.md).
ALTER TABLE rotation_bindings
    ADD COLUMN rotation_lease_secs integer NOT NULL DEFAULT 4200 CHECK (rotation_lease_secs > 0);

-- +goose Down
ALTER TABLE rotation_bindings
    DROP COLUMN rotation_lease_secs;
