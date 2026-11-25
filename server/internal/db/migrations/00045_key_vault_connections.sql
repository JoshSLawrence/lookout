-- +goose Up

-- Key Vault connections (GLOSSARY.md, ADR-0013): a third kind of connection,
-- an app registration and client secret that Lookout uses only to reach
-- vaults. It needs no Microsoft Graph permission, belongs to one
-- Organization, and is never shared with a Team.
--
-- The client secret is sealed with package secretbox under the AAD
-- key-vault-connection:<id>, so a ciphertext copied onto another row, or
-- another kind of connection, doesn't open. The unreadable columns are as
-- the other connections' (00022).
--
-- tenant_id and client_id are the identity it signs in as. No query changes
-- them: another identity is another connection, which each vault is then
-- switched to once it's been checked with it. The Entra tenant needn't be
-- registered to the Organization, and nothing proves the Organization has
-- anything to do with it, so this claims nothing: another Organization may
-- register the same one, and app_registration_view (below) matches it only
-- in its own.
--
-- version counts the changes to its display name and client secret, so a
-- change made from a stale copy is refused rather than undoing another. It
-- starts at 1, so a change that leaves it out, which reads as 0, is refused
-- too.
CREATE TABLE key_vault_connections (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    display_name text NOT NULL CHECK (display_name <> '' AND char_length(display_name) <= 100),
    tenant_id uuid NOT NULL,
    client_id uuid NOT NULL,
    client_secret_ciphertext bytea NOT NULL,
    client_secret_key_version integer NOT NULL CHECK (client_secret_key_version >= 1),
    client_secret_set_at timestamptz NOT NULL DEFAULT now(),
    client_secret_unreadable_at timestamptz,
    client_secret_unreadable_reason text CHECK (length(client_secret_unreadable_reason) <= 2000),
    version integer NOT NULL DEFAULT 1
        CONSTRAINT key_vault_connections_version_check CHECK (version >= 1),
    created_by uuid REFERENCES accounts (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT key_vault_connections_client_secret_unreadable_check
        CHECK ((client_secret_unreadable_at IS NULL) = (client_secret_unreadable_reason IS NULL)),
    CONSTRAINT key_vault_connections_app_key UNIQUE (organization_id, tenant_id, client_id),
    -- Target of the composite foreign keys below, which keep whatever uses
    -- one in its own Organization.
    CONSTRAINT key_vault_connections_id_organization_key UNIQUE (id, organization_id)
);

CREATE UNIQUE INDEX key_vault_connections_display_name_key ON key_vault_connections (organization_id, lower(display_name));
-- For app_registration_view, below.
CREATE INDEX key_vault_connections_client_idx ON key_vault_connections (organization_id, client_id);

-- As for the other connections (00018): its app registration's client
-- secrets were left out of unmanaged events until it was removed, so they
-- count as first seen then.
-- +goose StatementBegin
CREATE FUNCTION release_key_vault_connection_app() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE app_registrations SET connection_released_at = now()
    WHERE organization_id = OLD.organization_id AND app_id = OLD.client_id;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER key_vault_connections_release_connection_app
    AFTER DELETE ON key_vault_connections
    FOR EACH ROW EXECUTE FUNCTION release_key_vault_connection_app();

-- A Registered vault is reached with exactly one connection: the Entra
-- connection of entra_tenant_id, or a Key Vault connection.
ALTER TABLE registered_vaults
    ALTER COLUMN entra_tenant_id DROP NOT NULL,
    ADD COLUMN key_vault_connection_id uuid,
    ADD CONSTRAINT registered_vaults_key_vault_connection_fkey FOREIGN KEY (key_vault_connection_id, organization_id)
        REFERENCES key_vault_connections (id, organization_id) ON DELETE NO ACTION,
    ADD CONSTRAINT registered_vaults_connection_check CHECK (num_nonnulls(entra_tenant_id, key_vault_connection_id) = 1);

CREATE INDEX registered_vaults_key_vault_connection_idx ON registered_vaults (key_vault_connection_id)
    WHERE key_vault_connection_id IS NOT NULL;

-- The connection for unregistered vaults (00044) may be a Key Vault
-- connection instead of an Entra tenant's Entra connection. With neither, it's
-- each app registration's own Entra tenant's.
ALTER TABLE organizations
    ADD COLUMN unregistered_vault_key_vault_connection_id uuid,
    ADD CONSTRAINT organizations_unregistered_vault_key_vault_connection_fkey
        FOREIGN KEY (unregistered_vault_key_vault_connection_id, id)
        REFERENCES key_vault_connections (id, organization_id) ON DELETE NO ACTION,
    ADD CONSTRAINT organizations_unregistered_vault_connection_check
        CHECK (num_nonnulls(unregistered_vault_entra_tenant_id, unregistered_vault_key_vault_connection_id) <= 1);

CREATE INDEX organizations_unregistered_vault_key_vault_connection_idx ON organizations (unregistered_vault_key_vault_connection_id)
    WHERE unregistered_vault_key_vault_connection_id IS NOT NULL;

-- A binding on an unregistered vault records which, as vault_entra_tenant_id
-- does (00044). Unlike an Entra tenant's, a Key Vault connection is recorded
-- even if it's in the app registration's own Entra tenant: it isn't that
-- Entra tenant's Entra connection.
ALTER TABLE rotation_bindings
    DROP CONSTRAINT rotation_bindings_vault_connection_check,
    ADD COLUMN vault_key_vault_connection_id uuid,
    ADD CONSTRAINT rotation_bindings_vault_key_vault_connection_fkey FOREIGN KEY (vault_key_vault_connection_id, organization_id)
        REFERENCES key_vault_connections (id, organization_id) ON DELETE NO ACTION,
    ADD CONSTRAINT rotation_bindings_vault_connection_check
        CHECK (num_nonnulls(registered_vault_id, vault_entra_tenant_id, vault_key_vault_connection_id) <= 1);

CREATE INDEX rotation_bindings_vault_key_vault_connection_idx ON rotation_bindings (vault_key_vault_connection_id)
    WHERE vault_key_vault_connection_id IS NOT NULL;

-- app_registration_view, with is_key_vault_connection: whether a Key Vault
-- connection of the app registration's own Organization has its client ID.
-- It's matched by Organization because any Organization admin can create a
-- connection with any client ID, and it must mark nobody else's app
-- registration; and by client ID alone, as the client secret is that app
-- registration's whichever Entra tenant the connection signs in to.
--
-- managed is unchanged: Lookout doesn't rotate a Key Vault connection's
-- client secret itself yet, so its app registration is unmanaged.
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
    ) AS is_mail_connection,
    EXISTS (
        SELECT 1 FROM key_vault_connections k
        WHERE k.organization_id = a.organization_id AND k.client_id = a.app_id
    ) AS is_key_vault_connection
FROM app_registrations a
JOIN entra_tenants t ON t.tenant_id = a.entra_tenant_id AND t.organization_id = a.organization_id
LEFT JOIN claims c ON c.app_registration_id = a.id
LEFT JOIN teams tm ON tm.id = c.team_id;

-- attention_client_secret_view, without the client secrets of Key Vault
-- connections' app registrations, as without other connections'.
--
-- attention_orphaned_client_secret_view still has theirs: the connections'
-- own problems, where Organization admins see the other connections'
-- orphaned client secrets instead, don't list Key Vault connections yet.
CREATE OR REPLACE VIEW attention_client_secret_view AS
SELECT
    s.id,
    s.app_registration_id,
    s.key_id,
    s.display_name,
    s.end_at,
    a.organization_id,
    a.team_id,
    a.display_name AS app_registration_name,
    a.team_name
FROM client_secrets s
JOIN app_registration_view a ON a.id = s.app_registration_id
WHERE s.end_at IS NOT NULL AND NOT s.superseded
  AND NOT EXISTS (
      SELECT 1 FROM binding_client_secrets m
      WHERE m.app_registration_id = s.app_registration_id AND m.key_id = s.key_id)
  AND NOT EXISTS (
      SELECT 1 FROM rotation_pending_client_secrets p
      WHERE p.app_registration_id = s.app_registration_id AND p.key_id = s.key_id)
  AND NOT EXISTS (
      SELECT 1 FROM orphaned_client_secrets o
      WHERE o.app_registration_id = s.app_registration_id AND o.key_id = s.key_id)
  AND a.deleted_in_entra_at IS NULL AND NOT a.is_entra_connection AND NOT a.is_mail_connection
  AND NOT a.is_key_vault_connection;

-- +goose Down

-- What uses a Key Vault connection can't be kept without it, and dropping
-- the columns would silently have another connection write to its vault.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM registered_vaults WHERE key_vault_connection_id IS NOT NULL)
        OR EXISTS (SELECT 1 FROM organizations WHERE unregistered_vault_key_vault_connection_id IS NOT NULL)
        OR EXISTS (SELECT 1 FROM rotation_bindings WHERE vault_key_vault_connection_id IS NOT NULL)
    THEN
        RAISE EXCEPTION 'Key Vault connections are in use: give every Registered vault and the setting for unregistered vaults another connection, and move or delete the Rotation bindings that record one, then migrate down again';
    END IF;
END;
$$;
-- +goose StatementEnd

DROP VIEW attention_orphaned_client_secret_view;
DROP VIEW attention_client_secret_view;
DROP VIEW app_registration_view;
CREATE VIEW app_registration_view AS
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

CREATE VIEW attention_client_secret_view AS
SELECT
    s.id,
    s.app_registration_id,
    s.key_id,
    s.display_name,
    s.end_at,
    a.organization_id,
    a.team_id,
    a.display_name AS app_registration_name,
    a.team_name
FROM client_secrets s
JOIN app_registration_view a ON a.id = s.app_registration_id
WHERE s.end_at IS NOT NULL AND NOT s.superseded
  AND NOT EXISTS (
      SELECT 1 FROM binding_client_secrets m
      WHERE m.app_registration_id = s.app_registration_id AND m.key_id = s.key_id)
  AND NOT EXISTS (
      SELECT 1 FROM rotation_pending_client_secrets p
      WHERE p.app_registration_id = s.app_registration_id AND p.key_id = s.key_id)
  AND NOT EXISTS (
      SELECT 1 FROM orphaned_client_secrets o
      WHERE o.app_registration_id = s.app_registration_id AND o.key_id = s.key_id)
  AND a.deleted_in_entra_at IS NULL AND NOT a.is_entra_connection AND NOT a.is_mail_connection;

CREATE VIEW attention_orphaned_client_secret_view AS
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

DROP INDEX rotation_bindings_vault_key_vault_connection_idx;
ALTER TABLE rotation_bindings
    DROP CONSTRAINT rotation_bindings_vault_connection_check,
    DROP CONSTRAINT rotation_bindings_vault_key_vault_connection_fkey,
    DROP COLUMN vault_key_vault_connection_id,
    ADD CONSTRAINT rotation_bindings_vault_connection_check CHECK (registered_vault_id IS NULL OR vault_entra_tenant_id IS NULL);
DROP INDEX organizations_unregistered_vault_key_vault_connection_idx;
ALTER TABLE organizations
    DROP CONSTRAINT organizations_unregistered_vault_connection_check,
    DROP CONSTRAINT organizations_unregistered_vault_key_vault_connection_fkey,
    DROP COLUMN unregistered_vault_key_vault_connection_id;
DROP INDEX registered_vaults_key_vault_connection_idx;
ALTER TABLE registered_vaults
    DROP CONSTRAINT registered_vaults_connection_check,
    DROP CONSTRAINT registered_vaults_key_vault_connection_fkey,
    DROP COLUMN key_vault_connection_id,
    ALTER COLUMN entra_tenant_id SET NOT NULL;
DROP TABLE key_vault_connections;
DROP FUNCTION release_key_vault_connection_app();
