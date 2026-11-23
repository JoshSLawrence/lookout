-- +goose Up

-- The client IDs of the connections whose self-rotation is on, so whose app
-- registrations Lookout manages itself, in each Organization. No Team can
-- claim those app registrations. A new connection has no self-rotation yet,
-- until the worker creates it; it's on unless it's turned off, so it counts.
CREATE VIEW self_rotated_client_view AS
SELECT t.organization_id, t.client_id
FROM entra_tenants t
LEFT JOIN connection_self_rotations r ON r.connection = 'entra' AND r.entra_tenant_id = t.tenant_id
WHERE coalesce(r.enabled, true)
UNION ALL
SELECT m.organization_id, m.client_id
FROM mail_connections m
LEFT JOIN connection_self_rotations r ON r.connection = 'mail' AND r.mail_organization_id = m.organization_id
WHERE coalesce(r.enabled, true);

-- app_registration_view, unchanged but for managed: an app registration is
-- managed if a Team claims it, as before, or if it's a connection's, which
-- no Team can claim, and that connection's self-rotation is on, so Lookout
-- manages it itself (GLOSSARY.md: Managed). Turned off, it's unmanaged.
-- Whether a rotation can succeed doesn't change that, as a Broken Rotation
-- binding still manages its client secrets.
CREATE OR REPLACE VIEW app_registration_view AS
SELECT
    a.id,
    a.organization_id,
    a.entra_tenant_id,
    a.object_id,
    a.app_id,
    a.display_name,
    lower(a.display_name) AS sort_name,
    a.created_in_entra_at,
    a.owner_object_ids,
    a.deleted_in_entra_at,
    a.first_synced_at,
    a.last_synced_at,
    a.refreshed_at,
    c.team_id,
    (c.team_id IS NOT NULL OR EXISTS (
        SELECT 1 FROM self_rotated_client_view r
        WHERE r.organization_id = a.organization_id AND r.client_id = a.app_id
    ))::boolean AS managed,
    (a.app_id = t.client_id) AS is_entra_connection,
    coalesce(t.service_principal_id = ANY (a.owner_object_ids), false)::boolean AS lookout_is_owner,
    coalesce(a.deleted_in_entra_at IS NULL AND (
        t.write_mode = 'tenant_wide'
        OR (t.write_mode = 'owned_only' AND t.service_principal_id = ANY (a.owner_object_ids))
    ), false)::boolean AS write_access,
    tm.name AS team_name,
    c.claimed_at,
    EXISTS (
        SELECT 1 FROM mail_connections mc
        WHERE mc.organization_id = a.organization_id AND mc.client_id = a.app_id
    ) AS is_mail_connection
FROM app_registrations a
JOIN entra_tenants t ON t.tenant_id = a.entra_tenant_id AND t.organization_id = a.organization_id
LEFT JOIN claims c ON c.app_registration_id = a.id
LEFT JOIN teams tm ON tm.id = c.team_id;

-- +goose Down
CREATE OR REPLACE VIEW app_registration_view AS
SELECT
    a.id,
    a.organization_id,
    a.entra_tenant_id,
    a.object_id,
    a.app_id,
    a.display_name,
    lower(a.display_name) AS sort_name,
    a.created_in_entra_at,
    a.owner_object_ids,
    a.deleted_in_entra_at,
    a.first_synced_at,
    a.last_synced_at,
    a.refreshed_at,
    c.team_id,
    (c.team_id IS NOT NULL)::boolean AS managed,
    (a.app_id = t.client_id) AS is_entra_connection,
    coalesce(t.service_principal_id = ANY (a.owner_object_ids), false)::boolean AS lookout_is_owner,
    coalesce(a.deleted_in_entra_at IS NULL AND (
        t.write_mode = 'tenant_wide'
        OR (t.write_mode = 'owned_only' AND t.service_principal_id = ANY (a.owner_object_ids))
    ), false)::boolean AS write_access,
    tm.name AS team_name,
    c.claimed_at,
    EXISTS (
        SELECT 1 FROM mail_connections mc
        WHERE mc.organization_id = a.organization_id AND mc.client_id = a.app_id
    ) AS is_mail_connection
FROM app_registrations a
JOIN entra_tenants t ON t.tenant_id = a.entra_tenant_id AND t.organization_id = a.organization_id
LEFT JOIN claims c ON c.app_registration_id = a.id
LEFT JOIN teams tm ON tm.id = c.team_id;

DROP VIEW self_rotated_client_view;
