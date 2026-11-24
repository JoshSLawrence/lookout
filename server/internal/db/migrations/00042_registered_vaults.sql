-- +goose Up

-- Registered vaults (GLOSSARY.md, ADR-0013): a Key Vault an Organization
-- admin registers once, with the connection Lookout reaches it with and the
-- Teams it's shared with. A Rotation binding on one reaches its vault with
-- that connection, whichever Entra tenant its app registration is in.
--
-- vault_uri is normalized as rotation_bindings' is, and no query changes it.
-- A binding's foreign key includes it, so the two can't disagree. The
-- connection is the Entra connection of entra_tenant_id.
--
-- A vault that bindings are on can't be removed, nor can an Entra tenant
-- whose Entra connection a vault uses. Lookout deletes no Organizations; a
-- hand-made deletion must delete its claims first, and now its bindings on
-- Registered vaults too.
CREATE TABLE registered_vaults (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    name text NOT NULL CHECK (name <> '' AND char_length(name) <= 100),
    vault_uri text NOT NULL CHECK (vault_uri ~ '^https://[a-z0-9-]+(\.[a-z0-9-]+)+/$' AND length(vault_uri) <= 300),
    entra_tenant_id uuid NOT NULL,
    shared_with_all_teams boolean NOT NULL DEFAULT false,
    created_by uuid REFERENCES accounts (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT registered_vaults_entra_tenant_fkey FOREIGN KEY (entra_tenant_id, organization_id)
        REFERENCES entra_tenants (tenant_id, organization_id) ON DELETE NO ACTION,
    CONSTRAINT registered_vaults_vault_uri_key UNIQUE (organization_id, vault_uri),
    -- Targets of the composite foreign keys below, which keep a share and a
    -- binding in the vault's own Organization.
    CONSTRAINT registered_vaults_id_organization_key UNIQUE (id, organization_id),
    CONSTRAINT registered_vaults_id_organization_vault_uri_key UNIQUE (id, organization_id, vault_uri)
);

CREATE UNIQUE INDEX registered_vaults_name_key ON registered_vaults (organization_id, lower(name));
CREATE INDEX registered_vaults_entra_tenant_idx ON registered_vaults (entra_tenant_id);

-- The Teams a Registered vault is shared with, unless it's shared with all
-- of them.
CREATE TABLE registered_vault_teams (
    registered_vault_id uuid NOT NULL,
    team_id uuid NOT NULL,
    organization_id uuid NOT NULL,
    PRIMARY KEY (registered_vault_id, team_id),
    CONSTRAINT registered_vault_teams_vault_fkey FOREIGN KEY (registered_vault_id, organization_id)
        REFERENCES registered_vaults (id, organization_id) ON DELETE CASCADE,
    CONSTRAINT registered_vault_teams_team_fkey FOREIGN KEY (organization_id, team_id)
        REFERENCES teams (organization_id, id) ON DELETE CASCADE
);

CREATE INDEX registered_vault_teams_team_idx ON registered_vault_teams (organization_id, team_id);

-- The Registered vault a binding writes to. NULL, as for every binding made
-- until now, means an unregistered vault: one reached with the Entra
-- connection of the app registration's own Entra tenant.
ALTER TABLE rotation_bindings
    ADD COLUMN registered_vault_id uuid,
    ADD CONSTRAINT rotation_bindings_registered_vault_fkey FOREIGN KEY (registered_vault_id, organization_id, vault_uri)
        REFERENCES registered_vaults (id, organization_id, vault_uri) ON DELETE NO ACTION;

CREATE INDEX rotation_bindings_registered_vault_idx ON rotation_bindings (registered_vault_id) WHERE registered_vault_id IS NOT NULL;

-- +goose Down
DROP INDEX rotation_bindings_registered_vault_idx;
ALTER TABLE rotation_bindings
    DROP CONSTRAINT rotation_bindings_registered_vault_fkey,
    DROP COLUMN registered_vault_id;
DROP TABLE registered_vault_teams;
DROP TABLE registered_vaults;
