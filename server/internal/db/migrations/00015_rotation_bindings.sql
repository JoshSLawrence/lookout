-- +goose Up

-- Rotation bindings (ADR-0002, ADR-0006): a standing arrangement to rotate
-- one claimed app registration's client secret into one Key Vault secret.
--
-- The lifetime and offsets are the binding's overrides of the
-- Organization defaults: NULL takes the default, and a Locked default
-- always wins. Package rotationpolicy resolves them; the checks here are
-- only a backstop.
--
-- vault_uri is normalized by package bindings: https, a lowercase host
-- under an allowed Key Vault suffix, and a trailing slash. Key Vault
-- secret names ignore case, so a vault and name pair is unique in the
-- Organization ignoring case.
--
-- state is active or failing: failing once rotation has failed repeatedly,
-- or while the current client secret is close to expiry and rotation
-- fails. Later slices add broken and paused.
--
-- rotation_requested_at is set while a rotation is wanted now, by
-- creating the binding or by a forced rotation, and cleared when one
-- succeeds. A rotation holds a lease, rotation_lease and
-- rotation_started_at, from before it calls Entra until it records the
-- outcome, so no second one runs meanwhile, without a transaction held
-- open across those calls. Client secret values are never stored
-- anywhere in Lookout's database (ADR-0002).
CREATE TABLE rotation_bindings (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL,
    app_registration_id uuid NOT NULL,
    vault_uri text NOT NULL CHECK (vault_uri ~ '^https://[a-z0-9-]+(\.[a-z0-9-]+)+/$' AND length(vault_uri) <= 300),
    key_vault_secret_name text NOT NULL CHECK (key_vault_secret_name ~ '^[0-9A-Za-z-]{1,127}$'),
    lifetime_days integer CHECK (lifetime_days BETWEEN 1 AND 730),
    rotation_threshold_days integer CHECK (rotation_threshold_days BETWEEN 1 AND 730),
    heads_up_offset_days integer CHECK (heads_up_offset_days BETWEEN 1 AND 730),
    deletion_warning_offset_days integer CHECK (deletion_warning_offset_days BETWEEN 1 AND 730),
    extra_recipients text[] NOT NULL DEFAULT '{}' CHECK (cardinality(extra_recipients) <= 20),
    state text NOT NULL DEFAULT 'active' CHECK (state IN ('active', 'failing')),
    failing_since timestamptz,
    consecutive_failures integer NOT NULL DEFAULT 0 CHECK (consecutive_failures >= 0),
    -- Why the last rotation failed, and what to do. Never holds a value.
    last_error text CHECK (length(last_error) <= 2000),
    last_attempt_at timestamptz,
    last_rotated_at timestamptz,
    rotation_requested_at timestamptz,
    rotation_lease uuid,
    rotation_started_at timestamptz,
    -- The client secret the rotation holding the lease asks Graph for: its
    -- display name and expiry, recorded before it asks, so the client
    -- secret can be found again if Graph's answer is lost or the rotation
    -- is interrupted.
    rotation_attempt_name text,
    rotation_attempt_end timestamptz,
    -- When a rotation last wrote to the binding's current vault and Key
    -- Vault secret name. NULL until one does: the pre-check proves Lookout
    -- can read the vault, but only a write proves it may write.
    vault_verified_at timestamptz,
    created_by uuid REFERENCES accounts (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (app_registration_id, organization_id)
        REFERENCES app_registrations (id, organization_id) ON DELETE CASCADE,
    -- Target of the composite foreign keys below, which keep a binding's
    -- client secrets and Note on its own app registration.
    CONSTRAINT rotation_bindings_id_app_registration_key UNIQUE (id, app_registration_id),
    CHECK ((state = 'failing') = (failing_since IS NOT NULL)),
    CHECK ((rotation_lease IS NULL) = (rotation_started_at IS NULL))
);

CREATE UNIQUE INDEX rotation_bindings_vault_secret_key
    ON rotation_bindings (organization_id, vault_uri, lower(key_vault_secret_name));
CREATE INDEX rotation_bindings_app_registration_idx ON rotation_bindings (app_registration_id);

-- The client secrets a binding manages, by key ID: its one current client
-- secret and the superseded ones it replaced, which stay valid until they
-- expire. Key IDs, not client_secrets rows, so a sync that briefly misses
-- one never loses track of it. The unique key is what keeps a client
-- secret in at most one binding. end_at is its expiry, as Entra set it.
CREATE TABLE binding_client_secrets (
    binding_id uuid NOT NULL,
    app_registration_id uuid NOT NULL,
    key_id uuid NOT NULL,
    role text NOT NULL CHECK (role IN ('current', 'superseded')),
    end_at timestamptz,
    added_at timestamptz NOT NULL DEFAULT now(),
    superseded_at timestamptz,
    PRIMARY KEY (binding_id, key_id),
    FOREIGN KEY (binding_id, app_registration_id)
        REFERENCES rotation_bindings (id, app_registration_id) ON DELETE CASCADE,
    CONSTRAINT binding_client_secrets_key_id_key UNIQUE (app_registration_id, key_id),
    CHECK ((role = 'superseded') = (superseded_at IS NOT NULL))
);

CREATE UNIQUE INDEX binding_client_secrets_current_key ON binding_client_secrets (binding_id) WHERE role = 'current';
-- The rotation scheduler reads each binding's current client secret's
-- expiry.
CREATE INDEX binding_client_secrets_current_end_at_idx ON binding_client_secrets (end_at) WHERE role = 'current';

-- Client secrets a rotation created in Entra but hasn't recorded as
-- current yet: written before the Key Vault write, deleted when the
-- rotation commits or the client secret is removed again. One left behind
-- means a rotation was interrupted, so the next successful rotation tracks
-- it as superseded rather than leave a valid client secret unmanaged.
-- Never their values.
CREATE TABLE rotation_pending_client_secrets (
    binding_id uuid NOT NULL REFERENCES rotation_bindings (id) ON DELETE CASCADE,
    key_id uuid NOT NULL,
    end_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (binding_id, key_id)
);

-- An app registration default: a template that pre-fills new Rotation
-- bindings on one app registration. Every field is optional, and it never
-- holds a Key Vault secret name.
CREATE TABLE app_registration_rotation_defaults (
    app_registration_id uuid PRIMARY KEY,
    organization_id uuid NOT NULL,
    vault_uri text CHECK (vault_uri ~ '^https://[a-z0-9-]+(\.[a-z0-9-]+)+/$' AND length(vault_uri) <= 300),
    lifetime_days integer CHECK (lifetime_days BETWEEN 1 AND 730),
    rotation_threshold_days integer CHECK (rotation_threshold_days BETWEEN 1 AND 730),
    heads_up_offset_days integer CHECK (heads_up_offset_days BETWEEN 1 AND 730),
    deletion_warning_offset_days integer CHECK (deletion_warning_offset_days BETWEEN 1 AND 730),
    extra_recipients text[] NOT NULL DEFAULT '{}' CHECK (cardinality(extra_recipients) <= 20),
    updated_by uuid REFERENCES accounts (id) ON DELETE SET NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (app_registration_id, organization_id)
        REFERENCES app_registrations (id, organization_id) ON DELETE CASCADE
);

-- Notes on Rotation bindings: a Note is now on an app registration, one of
-- its client secrets, or one of its bindings.
ALTER TABLE notes
    ADD COLUMN binding_id uuid,
    ADD CONSTRAINT notes_binding_fkey FOREIGN KEY (binding_id, app_registration_id)
        REFERENCES rotation_bindings (id, app_registration_id) ON DELETE CASCADE,
    ADD CONSTRAINT notes_one_target CHECK (num_nonnulls(client_secret_id, binding_id) <= 1);
DROP INDEX notes_app_registration_key;
CREATE UNIQUE INDEX notes_app_registration_key ON notes (app_registration_id)
    WHERE client_secret_id IS NULL AND binding_id IS NULL;
CREATE UNIQUE INDEX notes_binding_key ON notes (binding_id) WHERE binding_id IS NOT NULL;

-- Rotated and Rotation failed go to the owning Team's members, as they
-- are when the event is delivered.
ALTER TABLE notification_events ADD COLUMN to_team_members_of uuid;

-- client_secret_view, now with managed derived: a client secret is managed
-- when it's the current or a superseded client secret of a Rotation
-- binding. EXISTS, so each client secret is one row whatever happens.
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
    EXISTS (
        SELECT 1 FROM binding_client_secrets m
        WHERE m.app_registration_id = s.app_registration_id AND m.key_id = s.key_id
    ) AS managed
FROM client_secrets s;

-- +goose Down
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
    (NULL::uuid IS NOT NULL)::boolean AS managed
FROM client_secrets s;
ALTER TABLE notification_events DROP COLUMN to_team_members_of;
DROP INDEX notes_binding_key;
DROP INDEX notes_app_registration_key;
DELETE FROM notes WHERE binding_id IS NOT NULL;
ALTER TABLE notes DROP CONSTRAINT notes_one_target, DROP CONSTRAINT notes_binding_fkey, DROP COLUMN binding_id;
CREATE UNIQUE INDEX notes_app_registration_key ON notes (app_registration_id) WHERE client_secret_id IS NULL;
DROP TABLE app_registration_rotation_defaults;
DROP TABLE rotation_pending_client_secrets;
DROP TABLE binding_client_secrets;
DROP TABLE rotation_bindings;
