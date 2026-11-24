-- +goose Up

-- What an Organization allows of unregistered vaults (GLOSSARY.md,
-- ADR-0013): whether a Rotation binding may be created on one, or moved to
-- one, and the connection Lookout then reaches it with. Organizations that
-- exist keep what they have: allowed, with the Entra connection of each app
-- registration's own Entra tenant. Creating one sets registered_only.
--
-- unregistered_vault_entra_tenant_id is the Entra tenant whose Entra
-- connection it is, or NULL for each app registration's own. While
-- registered_only, it's kept but has no effect.
--
-- unregistered_vaults_version counts the changes to both, so a change made
-- from a stale copy is refused rather than undoing another. It starts at 1,
-- so a change that leaves it out, which reads as 0, is refused too.
ALTER TABLE organizations
    ADD COLUMN unregistered_vaults text NOT NULL DEFAULT 'allowed'
        CONSTRAINT organizations_unregistered_vaults_check CHECK (unregistered_vaults IN ('allowed', 'registered_only')),
    ADD COLUMN unregistered_vault_entra_tenant_id uuid,
    ADD COLUMN unregistered_vaults_version integer NOT NULL DEFAULT 1
        CONSTRAINT organizations_unregistered_vaults_version_check CHECK (unregistered_vaults_version >= 1),
    ADD CONSTRAINT organizations_unregistered_vault_entra_tenant_fkey FOREIGN KEY (unregistered_vault_entra_tenant_id, id)
        REFERENCES entra_tenants (tenant_id, organization_id) ON DELETE NO ACTION;

CREATE INDEX organizations_unregistered_vault_entra_tenant_idx ON organizations (unregistered_vault_entra_tenant_id)
    WHERE unregistered_vault_entra_tenant_id IS NOT NULL;

-- The Entra tenant whose Entra connection reaches a binding's unregistered
-- vault, recorded when it's created or moved, so changing the setting
-- changes no binding. NULL, as for every binding made until now, means its
-- app registration's own Entra tenant's. That one is only ever NULL:
-- removing that Entra tenant removes the binding too, and naming it would
-- refuse that. A binding on a Registered vault has none: the vault has the
-- connection.
--
-- Lookout deletes no Organizations; a hand-made deletion must delete these
-- bindings first, as it must those on Registered vaults.
ALTER TABLE rotation_bindings
    ADD COLUMN vault_entra_tenant_id uuid,
    ADD CONSTRAINT rotation_bindings_vault_entra_tenant_fkey FOREIGN KEY (vault_entra_tenant_id, organization_id)
        REFERENCES entra_tenants (tenant_id, organization_id) ON DELETE NO ACTION,
    ADD CONSTRAINT rotation_bindings_vault_connection_check CHECK (registered_vault_id IS NULL OR vault_entra_tenant_id IS NULL);

CREATE INDEX rotation_bindings_vault_entra_tenant_idx ON rotation_bindings (vault_entra_tenant_id) WHERE vault_entra_tenant_id IS NOT NULL;

-- +goose Down
DROP INDEX rotation_bindings_vault_entra_tenant_idx;
ALTER TABLE rotation_bindings
    DROP CONSTRAINT rotation_bindings_vault_connection_check,
    DROP CONSTRAINT rotation_bindings_vault_entra_tenant_fkey,
    DROP COLUMN vault_entra_tenant_id;
DROP INDEX organizations_unregistered_vault_entra_tenant_idx;
ALTER TABLE organizations
    DROP CONSTRAINT organizations_unregistered_vault_entra_tenant_fkey,
    DROP COLUMN unregistered_vaults_version,
    DROP COLUMN unregistered_vault_entra_tenant_id,
    DROP COLUMN unregistered_vaults;
