-- +goose Up

-- Superseded client secrets: those a Rotation binding, or a connection's
-- Self-rotation, has replaced. Each stays valid until it expires and is
-- then cleaned up, so it's expected to expire: the master list leaves it
-- out of an app registration's next expiry and its expiry filters.
--
-- The master list reads that for every client secret it counts, so it's a
-- stored flag on the mirror, not a lookup: client_secrets.superseded. The
-- triggers below keep it in step, in the same transaction as each change
-- to binding_client_secrets, connection_superseded_client_secrets or the
-- mirror, so neither the rotation code nor a sync can leave it stale.
ALTER TABLE client_secrets ADD COLUMN superseded boolean NOT NULL DEFAULT false;

-- Whether a client secret, by app registration and key ID, is superseded.
-- +goose StatementBegin
CREATE FUNCTION client_secret_is_superseded(app uuid, key uuid) RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT EXISTS (
        SELECT 1 FROM binding_client_secrets m
        WHERE m.app_registration_id = app AND m.key_id = key AND m.role = 'superseded'
    ) OR EXISTS (
        SELECT 1 FROM connection_superseded_client_secrets x
        JOIN app_registrations a ON a.entra_tenant_id = x.entra_tenant_id AND a.object_id = x.object_id
        WHERE a.id = app AND x.key_id = key
    )
$$;
-- +goose StatementEnd

-- A client secret a sync mirrors after it was superseded starts flagged.
-- +goose StatementBegin
CREATE FUNCTION client_secrets_set_superseded() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.superseded := client_secret_is_superseded(NEW.app_registration_id, NEW.key_id);
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER client_secrets_superseded_on_insert
    BEFORE INSERT ON client_secrets
    FOR EACH ROW EXECUTE FUNCTION client_secrets_set_superseded();

-- A Rotation binding superseding, adopting or dropping a client secret.
-- +goose StatementBegin
CREATE FUNCTION binding_client_secrets_sync_superseded() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP <> 'INSERT' THEN
        UPDATE client_secrets SET superseded = client_secret_is_superseded(app_registration_id, key_id)
        WHERE app_registration_id = OLD.app_registration_id AND key_id = OLD.key_id;
    END IF;
    IF TG_OP <> 'DELETE' THEN
        UPDATE client_secrets SET superseded = client_secret_is_superseded(app_registration_id, key_id)
        WHERE app_registration_id = NEW.app_registration_id AND key_id = NEW.key_id;
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER binding_client_secrets_superseded
    AFTER INSERT OR UPDATE OR DELETE ON binding_client_secrets
    FOR EACH ROW EXECUTE FUNCTION binding_client_secrets_sync_superseded();

-- A connection's Self-rotation superseding a client secret, or its cleanup.
-- +goose StatementBegin
CREATE FUNCTION connection_superseded_sync_superseded() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP <> 'INSERT' THEN
        UPDATE client_secrets c SET superseded = client_secret_is_superseded(c.app_registration_id, c.key_id)
        FROM app_registrations a
        WHERE a.id = c.app_registration_id AND a.entra_tenant_id = OLD.entra_tenant_id
            AND a.object_id = OLD.object_id AND c.key_id = OLD.key_id;
    END IF;
    IF TG_OP <> 'DELETE' THEN
        UPDATE client_secrets c SET superseded = client_secret_is_superseded(c.app_registration_id, c.key_id)
        FROM app_registrations a
        WHERE a.id = c.app_registration_id AND a.entra_tenant_id = NEW.entra_tenant_id
            AND a.object_id = NEW.object_id AND c.key_id = NEW.key_id;
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER connection_superseded_client_secrets_superseded
    AFTER INSERT OR UPDATE OR DELETE ON connection_superseded_client_secrets
    FOR EACH ROW EXECUTE FUNCTION connection_superseded_sync_superseded();

UPDATE client_secrets SET superseded = true
WHERE client_secret_is_superseded(app_registration_id, key_id);

-- The master list reads each app registration's client secrets' expiry and
-- flag through this index alone, without visiting the table.
DROP INDEX client_secrets_app_registration_end_at_idx;
CREATE INDEX client_secrets_app_registration_end_at_idx ON client_secrets (app_registration_id, end_at) INCLUDE (superseded);

-- client_secret_view, now saying whether each client secret is superseded.
CREATE OR REPLACE VIEW client_secret_view AS
SELECT
    s.id,
    s.app_registration_id,
    s.key_id,
    s.display_name,
    s.hint,
    s.start_at,
    s.end_at,
    s.first_synced_at,
    (EXISTS (
        SELECT 1 FROM binding_client_secrets m
        WHERE m.app_registration_id = s.app_registration_id AND m.key_id = s.key_id
    ) OR (s.app_registration_id, s.key_id) IN (
        SELECT p.app_registration_id, p.key_id FROM rotation_pending_client_secrets p
    )) AS managed,
    s.superseded
FROM client_secrets s;

-- +goose Down
DROP VIEW client_secret_view;
CREATE VIEW client_secret_view AS
SELECT
    s.id,
    s.app_registration_id,
    s.key_id,
    s.display_name,
    s.hint,
    s.start_at,
    s.end_at,
    s.first_synced_at,
    (EXISTS (
        SELECT 1 FROM binding_client_secrets m
        WHERE m.app_registration_id = s.app_registration_id AND m.key_id = s.key_id
    ) OR (s.app_registration_id, s.key_id) IN (
        SELECT p.app_registration_id, p.key_id FROM rotation_pending_client_secrets p
    )) AS managed
FROM client_secrets s;
DROP INDEX client_secrets_app_registration_end_at_idx;
CREATE INDEX client_secrets_app_registration_end_at_idx ON client_secrets (app_registration_id, end_at);
DROP TRIGGER connection_superseded_client_secrets_superseded ON connection_superseded_client_secrets;
DROP FUNCTION connection_superseded_sync_superseded();
DROP TRIGGER binding_client_secrets_superseded ON binding_client_secrets;
DROP FUNCTION binding_client_secrets_sync_superseded();
DROP TRIGGER client_secrets_superseded_on_insert ON client_secrets;
DROP FUNCTION client_secrets_set_superseded();
DROP FUNCTION client_secret_is_superseded(uuid, uuid);
ALTER TABLE client_secrets DROP COLUMN superseded;
