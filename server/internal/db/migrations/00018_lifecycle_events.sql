-- +goose Up

-- Scheduled notification events (package lifecycle): Heads-up and Deletion
-- warning for managed client secrets, Expiry warning and Expired for
-- unmanaged ones. Each fires exactly once per client secret, event kind and
-- offset: the scheduler inserts the occurrence here, in the transaction
-- that records its notification event, and the primary key refuses a
-- second one, whether from a later run, a restarted worker or a concurrent
-- one. offset_days is the offset the event fired at, and 0 for Expired.
-- event_id is NULL for an occurrence recorded without an event, such as
-- the backfill below.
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

-- When the app registration last stopped being an Entra connection's or a
-- Mail connection's, because the connection moved to another app
-- registration or the Mail connection was removed. Its client secrets were
-- left out of unmanaged events until then, so the scheduler counts them as
-- first seen then: replacing a connection fires nothing for offsets that
-- passed while it was one. The triggers below set it.
ALTER TABLE app_registrations ADD COLUMN connection_released_at timestamptz;

-- +goose StatementBegin
CREATE FUNCTION release_entra_connection_app() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE app_registrations SET connection_released_at = now()
    WHERE entra_tenant_id = OLD.tenant_id AND app_id = OLD.client_id;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION release_mail_connection_app() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE app_registrations SET connection_released_at = now()
    WHERE organization_id = OLD.organization_id AND app_id = OLD.client_id;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER entra_tenants_release_connection_app
    AFTER UPDATE OF client_id ON entra_tenants
    FOR EACH ROW WHEN (OLD.client_id IS DISTINCT FROM NEW.client_id)
    EXECUTE FUNCTION release_entra_connection_app();

CREATE TRIGGER mail_connections_release_connection_app_update
    AFTER UPDATE OF client_id ON mail_connections
    FOR EACH ROW WHEN (OLD.client_id IS DISTINCT FROM NEW.client_id)
    EXECUTE FUNCTION release_mail_connection_app();

CREATE TRIGGER mail_connections_release_connection_app_delete
    AFTER DELETE ON mail_connections
    FOR EACH ROW EXECUTE FUNCTION release_mail_connection_app();

-- Backfill: on a database that already has client secrets, record every
-- offset and expiry that has passed by now as fired, without an event, so
-- the first run of the scheduler doesn't send what's long overdue. The
-- offsets resolve as package lifecycle's queries do; 40, 30, 15 and
-- {30,14,7} are the built-in defaults (rotationpolicy.Builtin) for
-- Organizations that never saved their own.
INSERT INTO lifecycle_occurrences (organization_id, app_registration_id, key_id, kind, offset_days, due_at, fired_at)
SELECT b.organization_id, b.app_registration_id, c.key_id, 'heads_up', e.days,
    c.end_at - make_interval(hours => e.days * 24), now()
FROM binding_client_secrets c
JOIN rotation_bindings b ON b.id = c.binding_id
LEFT JOIN organization_defaults d ON d.organization_id = b.organization_id
CROSS JOIN LATERAL (SELECT CASE WHEN d.heads_up_offset_locked THEN d.heads_up_offset_days
    ELSE coalesce(b.heads_up_offset_days, d.heads_up_offset_days, 40) END AS days) e
WHERE c.role = 'current' AND c.end_at IS NOT NULL
  AND c.end_at - make_interval(hours => e.days * 24) <= now()
ON CONFLICT DO NOTHING;

INSERT INTO lifecycle_occurrences (organization_id, app_registration_id, key_id, kind, offset_days, due_at, fired_at)
SELECT b.organization_id, b.app_registration_id, c.key_id, 'deletion_warning', e.days,
    c.end_at - make_interval(hours => e.days * 24), now()
FROM binding_client_secrets c
JOIN rotation_bindings b ON b.id = c.binding_id
LEFT JOIN organization_defaults d ON d.organization_id = b.organization_id
CROSS JOIN LATERAL (SELECT CASE WHEN d.deletion_warning_offset_locked THEN d.deletion_warning_offset_days
    ELSE coalesce(b.deletion_warning_offset_days, d.deletion_warning_offset_days, 15) END AS days) e
WHERE c.role = 'superseded' AND c.end_at IS NOT NULL
  AND c.end_at - make_interval(hours => e.days * 24) <= now()
ON CONFLICT DO NOTHING;

-- Every mirrored client secret, managed or not: one that becomes unmanaged
-- later doesn't fire for offsets that passed before this ran either.
INSERT INTO lifecycle_occurrences (organization_id, app_registration_id, key_id, kind, offset_days, due_at, fired_at)
SELECT a.organization_id, a.id, s.key_id, 'expiry_warning', w.days,
    s.end_at - make_interval(hours => w.days * 24), now()
FROM client_secrets s
JOIN app_registrations a ON a.id = s.app_registration_id
LEFT JOIN organization_defaults d ON d.organization_id = a.organization_id
CROSS JOIN LATERAL unnest(coalesce(d.unmanaged_expiry_warning_offset_days, ARRAY[30, 14, 7])) AS w(days)
WHERE s.end_at IS NOT NULL AND w.days BETWEEN 1 AND 3650
  AND s.end_at - make_interval(hours => w.days * 24) <= now()
ON CONFLICT DO NOTHING;

INSERT INTO lifecycle_occurrences (organization_id, app_registration_id, key_id, kind, offset_days, due_at, fired_at)
SELECT a.organization_id, a.id, s.key_id, 'expired', 0, s.end_at, now()
FROM client_secrets s
JOIN app_registrations a ON a.id = s.app_registration_id
WHERE s.end_at IS NOT NULL AND s.end_at <= now()
ON CONFLICT DO NOTHING;

-- +goose Down
DROP TRIGGER mail_connections_release_connection_app_delete ON mail_connections;
DROP TRIGGER mail_connections_release_connection_app_update ON mail_connections;
DROP TRIGGER entra_tenants_release_connection_app ON entra_tenants;
DROP FUNCTION release_mail_connection_app();
DROP FUNCTION release_entra_connection_app();
ALTER TABLE app_registrations DROP COLUMN connection_released_at;
DROP TABLE lifecycle_occurrences;
