-- +goose Up

-- Self-rotation of a Key Vault connection's client secret, through the Entra
-- connection of the same Entra tenant, as the Mail connection's (00017): a
-- row per Key Vault connection, as an Organization can have several. Removing
-- the connection removes its row. The composite foreign key keeps the row in
-- the connection's own Organization, whose Entra connections alone rotate it.
--
-- client_secret_saved_at is the connection's client_secret_set_at that what the
-- row knows, and a pending client secret, are about. If the connection has
-- another, an Organization admin has saved a client secret since, through an
-- api that doesn't know self-rotation, so didn't reset it: the worker does. It's
-- NULL for other connections.
ALTER TABLE connection_self_rotations
    DROP CONSTRAINT connection_self_rotations_connection_check,
    ADD CONSTRAINT connection_self_rotations_connection_check CHECK (connection IN ('entra', 'mail', 'key_vault')),
    ADD COLUMN key_vault_connection_id uuid,
    ADD COLUMN client_secret_saved_at timestamptz,
    ADD CONSTRAINT connection_self_rotations_key_vault_connection_fkey FOREIGN KEY (key_vault_connection_id, organization_id)
        REFERENCES key_vault_connections (id, organization_id) ON DELETE CASCADE,
    ADD CONSTRAINT connection_self_rotations_key_vault_check
        CHECK ((connection = 'key_vault') = (key_vault_connection_id IS NOT NULL));

CREATE UNIQUE INDEX connection_self_rotations_key_vault_key ON connection_self_rotations (key_vault_connection_id)
    WHERE connection = 'key_vault';

-- self_rotated_client_view (00041), with the Key Vault connections whose
-- self-rotation is on, so app_registration_view's managed counts their app
-- registrations as it does the other connections'. Several of an
-- Organization's can have one client ID, each in another Entra tenant: any
-- whose self-rotation is on manages it.
CREATE OR REPLACE VIEW self_rotated_client_view AS
SELECT t.organization_id, t.client_id
FROM entra_tenants t
LEFT JOIN connection_self_rotations r ON r.connection = 'entra' AND r.entra_tenant_id = t.tenant_id
WHERE coalesce(r.enabled, true)
UNION ALL
SELECT m.organization_id, m.client_id
FROM mail_connections m
LEFT JOIN connection_self_rotations r ON r.connection = 'mail' AND r.mail_organization_id = m.organization_id
WHERE coalesce(r.enabled, true)
UNION ALL
SELECT k.organization_id, k.client_id
FROM key_vault_connections k
LEFT JOIN connection_self_rotations r ON r.connection = 'key_vault' AND r.key_vault_connection_id = k.id
WHERE coalesce(r.enabled, true);

-- attention_orphaned_client_secret_view (00036), without those on Key Vault
-- connections' app registrations, as without other connections': Organization
-- admins now see them with the connections' own problems.
CREATE OR REPLACE VIEW attention_orphaned_client_secret_view AS
SELECT
    s.id,
    s.app_registration_id,
    s.key_id,
    s.display_name,
    s.end_at,
    o.found_at,
    a.organization_id,
    a.team_id,
    a.display_name AS app_registration_name,
    a.team_name
FROM orphaned_client_secrets o
JOIN client_secrets s ON s.app_registration_id = o.app_registration_id AND s.key_id = o.key_id
JOIN app_registration_view a ON a.id = s.app_registration_id
WHERE NOT s.superseded
  AND NOT EXISTS (
      SELECT 1 FROM binding_client_secrets m
      WHERE m.app_registration_id = s.app_registration_id AND m.key_id = s.key_id)
  AND NOT EXISTS (
      SELECT 1 FROM rotation_pending_client_secrets p
      WHERE p.app_registration_id = s.app_registration_id AND p.key_id = s.key_id)
  AND a.deleted_in_entra_at IS NULL AND NOT a.is_entra_connection AND NOT a.is_mail_connection
  AND NOT a.is_key_vault_connection;

-- +goose Down

-- A Key Vault connection keeps the client secret a self-rotation switched it
-- to. What's forgotten is which one that is, the client secrets it replaced,
-- which stay in Entra past their expiry, and one a rotation left pending.
CREATE OR REPLACE VIEW attention_orphaned_client_secret_view AS
SELECT
    s.id,
    s.app_registration_id,
    s.key_id,
    s.display_name,
    s.end_at,
    o.found_at,
    a.organization_id,
    a.team_id,
    a.display_name AS app_registration_name,
    a.team_name
FROM orphaned_client_secrets o
JOIN client_secrets s ON s.app_registration_id = o.app_registration_id AND s.key_id = o.key_id
JOIN app_registration_view a ON a.id = s.app_registration_id
WHERE NOT s.superseded
  AND NOT EXISTS (
      SELECT 1 FROM binding_client_secrets m
      WHERE m.app_registration_id = s.app_registration_id AND m.key_id = s.key_id)
  AND NOT EXISTS (
      SELECT 1 FROM rotation_pending_client_secrets p
      WHERE p.app_registration_id = s.app_registration_id AND p.key_id = s.key_id)
  AND a.deleted_in_entra_at IS NULL AND NOT a.is_entra_connection AND NOT a.is_mail_connection;

CREATE OR REPLACE VIEW self_rotated_client_view AS
SELECT t.organization_id, t.client_id
FROM entra_tenants t
LEFT JOIN connection_self_rotations r ON r.connection = 'entra' AND r.entra_tenant_id = t.tenant_id
WHERE coalesce(r.enabled, true)
UNION ALL
SELECT m.organization_id, m.client_id
FROM mail_connections m
LEFT JOIN connection_self_rotations r ON r.connection = 'mail' AND r.mail_organization_id = m.organization_id
WHERE coalesce(r.enabled, true);

DELETE FROM connection_self_rotations WHERE connection = 'key_vault';
DROP INDEX connection_self_rotations_key_vault_key;
ALTER TABLE connection_self_rotations
    DROP CONSTRAINT connection_self_rotations_key_vault_check,
    DROP CONSTRAINT connection_self_rotations_key_vault_connection_fkey,
    DROP COLUMN client_secret_saved_at,
    DROP COLUMN key_vault_connection_id,
    DROP CONSTRAINT connection_self_rotations_connection_check,
    ADD CONSTRAINT connection_self_rotations_connection_check CHECK (connection IN ('entra', 'mail'));
