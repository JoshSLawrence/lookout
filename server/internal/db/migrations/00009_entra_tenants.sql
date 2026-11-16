-- +goose Up

-- How often the worker runs a delta sync of each of the Organization's
-- Entra tenants. 30 seconds is the platform minimum.
ALTER TABLE organizations
    ADD COLUMN sync_interval_seconds integer NOT NULL DEFAULT 60 CHECK (sync_interval_seconds >= 30);

-- Entra tenants registered to Organizations, each with its Entra connection
-- (ADR-0003), its write mode (ADR-0005) and the state of its sync
-- (ADR-0001). The primary key on tenant_id is what keeps an Entra tenant in
-- only one Organization.
CREATE TABLE entra_tenants (
    tenant_id uuid NOT NULL,
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    display_name text NOT NULL CHECK (display_name <> '' AND length(display_name) <= 100),
    -- Whether people whose home Entra tenant this is may sign in to Lookout.
    users_may_sign_in boolean NOT NULL DEFAULT false,

    -- The Entra connection: the client ID of a single-tenant app
    -- registration, and its client secret sealed with the master key
    -- (package secretbox), bound to tenant_id.
    client_id uuid NOT NULL,
    client_secret_key_version integer NOT NULL CHECK (client_secret_key_version >= 1),
    client_secret_ciphertext bytea NOT NULL,
    client_secret_set_at timestamptz NOT NULL DEFAULT now(),

    created_by uuid REFERENCES accounts (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),

    -- Write mode, detected from the Microsoft Graph app roles granted to the
    -- connection's service principal. NULL until first checked.
    write_mode text CHECK (write_mode IN ('tenant_wide', 'owned_only', 'read_only', 'insufficient')),
    granted_permissions text[] NOT NULL DEFAULT '{}',
    -- The connection's service principal, which is "Lookout" among an app
    -- registration's Entra owners in Owned-only mode.
    service_principal_id uuid,
    write_mode_checked_at timestamptz,

    -- The tenant's default app management policy passwordLifetime, if
    -- Lookout may read it. max_lifetime is the ISO 8601 duration Entra
    -- returns; days is it in whole days.
    password_lifetime_status text NOT NULL DEFAULT 'unknown'
        CHECK (password_lifetime_status IN ('unknown', 'not_set', 'set', 'unreadable')),
    password_max_lifetime text,
    password_lifetime_days integer,

    -- Sync state. delta_link is where the next delta query starts; NULL
    -- means the next sync is a full sync.
    delta_link text,
    last_sync_started_at timestamptz,
    last_sync_finished_at timestamptz,
    last_sync_succeeded_at timestamptz,
    last_full_sync_at timestamptz,
    -- When a sync last read every app registration's Entra owners. Delta
    -- queries don't report owner changes, so that happens on a full sync
    -- and every 15 minutes.
    owners_refreshed_at timestamptz,
    last_sync_error text,
    last_sync_error_at timestamptz,

    CONSTRAINT entra_tenants_pkey PRIMARY KEY (tenant_id),
    -- Lets the mirror tables reference an Entra tenant together with its
    -- Organization, so a row can never sit in the wrong Organization.
    CONSTRAINT entra_tenants_tenant_organization_key UNIQUE (tenant_id, organization_id)
);

CREATE INDEX entra_tenants_organization_id_idx ON entra_tenants (organization_id, display_name);

-- The mirror of each Entra tenant's app registrations (ADR-0001). The
-- worker's sync writes them; the API writes only the app registrations a
-- person refreshes or claims, as it reads them live from Graph.
CREATE TABLE app_registrations (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL,
    entra_tenant_id uuid NOT NULL,
    -- The application object's ID in Entra.
    object_id uuid NOT NULL,
    -- The application (client) ID.
    app_id uuid NOT NULL,
    display_name text NOT NULL,
    created_in_entra_at timestamptz,
    -- The object IDs of its Entra owners: users and service principals.
    owner_object_ids uuid[] NOT NULL DEFAULT '{}',
    -- Set when the sync finds it deleted in Entra; cleared if it's restored.
    deleted_in_entra_at timestamptz,
    first_synced_at timestamptz NOT NULL DEFAULT now(),
    last_synced_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (entra_tenant_id, organization_id)
        REFERENCES entra_tenants (tenant_id, organization_id) ON DELETE CASCADE,
    CONSTRAINT app_registrations_object_key UNIQUE (entra_tenant_id, object_id)
);

CREATE INDEX app_registrations_list_idx ON app_registrations (organization_id, lower(display_name), id);
CREATE INDEX app_registrations_tenant_list_idx ON app_registrations (entra_tenant_id, lower(display_name), id);

-- An app registration's client secrets (password credentials). Never their
-- values: Graph doesn't return them, and Lookout never asks.
CREATE TABLE client_secrets (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    app_registration_id uuid NOT NULL REFERENCES app_registrations (id) ON DELETE CASCADE,
    key_id uuid NOT NULL,
    display_name text,
    -- The first characters of the value, as Entra shows them.
    hint text,
    start_at timestamptz,
    end_at timestamptz,
    first_synced_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT client_secrets_key_id_key UNIQUE (app_registration_id, key_id)
);

CREATE INDEX client_secrets_end_at_idx ON client_secrets (end_at);

-- An app registration's certificates (key credentials). Lookout shows when
-- they expire and never changes them.
CREATE TABLE certificates (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    app_registration_id uuid NOT NULL REFERENCES app_registrations (id) ON DELETE CASCADE,
    key_id uuid NOT NULL,
    display_name text,
    end_at timestamptz,
    first_synced_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT certificates_key_id_key UNIQUE (app_registration_id, key_id)
);

-- +goose Down
DROP TABLE certificates;
DROP TABLE client_secrets;
DROP TABLE app_registrations;
DROP TABLE entra_tenants;
ALTER TABLE organizations DROP COLUMN sync_interval_seconds;
