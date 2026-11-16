-- +goose Up

-- Scheduled notification events (package lifecycle): Heads-up and Deletion
-- warning for managed client secrets, Expiry warning and Expired for
-- unmanaged ones. Each fires exactly once per client secret, event kind and
-- offset: the scheduler inserts the occurrence here, in the transaction
-- that records its notification event, and the primary key refuses a
-- second one, whether from a later run, a restarted worker or a concurrent
-- one. offset_days is the offset the event fired at, and 0 for Expired.
--
-- Rows outlive their notification events, which are purged after 90 days,
-- so an occurrence never fires again once its event is gone. A row goes
-- with its app registration, and the purge job deletes those for client
-- secrets Lookout no longer mirrors once they're old.
CREATE TABLE lifecycle_occurrences (
    organization_id uuid NOT NULL,
    app_registration_id uuid NOT NULL,
    key_id uuid NOT NULL,
    kind text NOT NULL CHECK (kind IN ('heads_up', 'deletion_warning', 'expiry_warning', 'expired')),
    offset_days integer NOT NULL CHECK (offset_days >= 0 AND offset_days <= 3650),
    -- When it was due, by the scheduler's clock.
    due_at timestamptz NOT NULL,
    fired_at timestamptz NOT NULL DEFAULT now(),
    event_id uuid REFERENCES notification_events (id) ON DELETE SET NULL,
    PRIMARY KEY (app_registration_id, key_id, kind, offset_days),
    FOREIGN KEY (app_registration_id, organization_id)
        REFERENCES app_registrations (id, organization_id) ON DELETE CASCADE
);

CREATE INDEX lifecycle_occurrences_due_at_idx ON lifecycle_occurrences (due_at);

-- +goose Down
DROP TABLE lifecycle_occurrences;
