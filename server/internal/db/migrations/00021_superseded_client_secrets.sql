-- +goose Up

-- Superseded client secrets: those a Rotation binding, or a connection's
-- Self-rotation, has replaced. Each stays valid until it expires and is
-- then cleaned up, so it's expected to expire: the master list leaves it
-- out of an app registration's next expiry and its expiry filters. Both
-- kinds are few beside all client secrets, so client_secret_view reads it
-- as an uncorrelated IN, which Postgres hashes once per query.
CREATE VIEW superseded_client_secrets AS
SELECT m.app_registration_id, m.key_id
FROM binding_client_secrets m
WHERE m.role = 'superseded'
UNION ALL
SELECT a.id, x.key_id
FROM connection_superseded_client_secrets x
JOIN app_registrations a ON a.entra_tenant_id = x.entra_tenant_id AND a.object_id = x.object_id;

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
    ((s.app_registration_id, s.key_id) IN (
        SELECT u.app_registration_id, u.key_id FROM superseded_client_secrets u
    ))::boolean AS superseded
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
DROP VIEW superseded_client_secrets;
