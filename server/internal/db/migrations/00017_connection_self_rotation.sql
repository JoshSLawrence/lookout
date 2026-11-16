-- +goose Up

-- Self-rotation (ADR-0002, ADR-0003): Lookout rotating the client secret
-- of each Entra connection through that connection, and of each Mail
-- connection through the Entra connection of the same Entra tenant. It's
-- separate from Rotation bindings: a connection's app registration can
-- never have one, and its new client secret goes into Lookout's own
-- credential store, sealed, rather than into Key Vault.
--
-- One row per connection, created for every connection by the
-- self-rotation scheduler. connection says which kind: an Entra
-- connection's row names its Entra tenant, a Mail connection's its
-- Organization. Removing the connection removes the row.
--
-- generation counts changes to the stored client secret: an Organization
-- admin entering a new one, or a self-rotation switching to one. Work that
-- started under one generation records its result only if the generation
-- is unchanged, so nothing learned about an old client secret lands on a
-- new one.
--
-- What Lookout knows about the stored client secret: key_id and end_at,
-- the Entra password credential it is and when it expires. expiry_status
-- is how Lookout knows: unchecked until it has looked, known once it
-- created the client secret itself or matched it by its hint, ambiguous
-- when several of the app registration's client secrets match (end_at is
-- then the soonest of their expiries), not_found when none does, and
-- unseen when no Entra connection of the Organization can read the app
-- registration's client secrets.
--
-- A rotation seals the new client secret into pending_* before it checks
-- that a token can be obtained with it, then switches the connection to it
-- in one transaction. Like a Rotation binding's, it holds a lease
-- (lease, started_at) from before it calls Entra until it records the
-- outcome, and records the display name and expiry it asks Graph for
-- (attempt_name, attempt_end), so a client secret whose addPassword answer
-- was lost can be found again. The pending value is sealed with the master
-- key under the connection's own additional authenticated data, which is
-- the documented exception of ADR-0002; every other column holds no value.
--
-- blocked is why Lookout can't rotate it now, as a code the API turns into
-- advice, or NULL if it can. While blocked, or turned off, Lookout sends
-- Expiry warnings to Organization admins instead: expiry_warned_offset is
-- the smallest Organization-default offset already warned about for the
-- stored client secret, and 0 once it has expired.
CREATE TABLE connection_self_rotations (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    connection text NOT NULL CHECK (connection IN ('entra', 'mail')),
    entra_tenant_id uuid REFERENCES entra_tenants (tenant_id) ON DELETE CASCADE,
    mail_organization_id uuid REFERENCES mail_connections (organization_id) ON DELETE CASCADE,
    enabled boolean NOT NULL DEFAULT true,
    generation integer NOT NULL DEFAULT 0,

    key_id uuid,
    end_at timestamptz,
    expiry_status text NOT NULL DEFAULT 'unchecked'
        CHECK (expiry_status IN ('unchecked', 'known', 'ambiguous', 'not_found', 'unseen')),
    -- When Organization admins were last told Lookout doesn't know the
    -- expiry.
    expiry_unknown_notified_at timestamptz,
    expiry_warned_offset integer CHECK (expiry_warned_offset >= 0),

    blocked text CHECK (blocked IN (
        'no_entra_connection', 'not_mirrored', 'deleted_in_entra', 'not_owner',
        'read_only', 'insufficient', 'write_mode_unknown'
    )),

    pending_key_id uuid,
    pending_end_at timestamptz,
    pending_key_version integer CHECK (pending_key_version >= 1),
    pending_ciphertext bytea,

    lease uuid,
    started_at timestamptz,
    attempt_name text,
    attempt_end timestamptz,

    consecutive_failures integer NOT NULL DEFAULT 0 CHECK (consecutive_failures >= 0),
    failing_since timestamptz,
    -- Why the last rotation failed, and what to do. Never holds a value.
    last_error text CHECK (length(last_error) <= 2000),
    last_attempt_at timestamptz,
    last_rotated_at timestamptz,
    -- When the worker last looked at it; the scheduler looks again after a
    -- while, or at once when this is NULL.
    last_checked_at timestamptz,
    updated_at timestamptz NOT NULL DEFAULT now(),

    CHECK ((connection = 'entra') = (entra_tenant_id IS NOT NULL)),
    CHECK ((connection = 'mail') = (mail_organization_id IS NOT NULL)),
    CHECK (mail_organization_id IS NULL OR mail_organization_id = organization_id),
    CHECK ((lease IS NULL) = (started_at IS NULL)),
    CHECK ((pending_key_id IS NULL) = (pending_ciphertext IS NULL)),
    CHECK ((pending_ciphertext IS NULL) = (pending_key_version IS NULL))
);

CREATE UNIQUE INDEX connection_self_rotations_entra_key ON connection_self_rotations (entra_tenant_id)
    WHERE connection = 'entra';
CREATE UNIQUE INDEX connection_self_rotations_mail_key ON connection_self_rotations (mail_organization_id)
    WHERE connection = 'mail';
CREATE INDEX connection_self_rotations_organization_idx ON connection_self_rotations (organization_id);

-- The client secrets a self-rotation replaced, by key ID. Each stays valid
-- until it expires, and is then removed from its app registration through
-- the Entra connection of entra_tenant_id. object_id is the app
-- registration's, as it was when the client secret was replaced.
CREATE TABLE connection_superseded_client_secrets (
    self_rotation_id uuid NOT NULL REFERENCES connection_self_rotations (id) ON DELETE CASCADE,
    entra_tenant_id uuid NOT NULL REFERENCES entra_tenants (tenant_id) ON DELETE CASCADE,
    object_id uuid NOT NULL,
    key_id uuid NOT NULL,
    end_at timestamptz,
    superseded_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (self_rotation_id, key_id)
);

-- +goose Down
DROP TABLE connection_superseded_client_secrets;
DROP TABLE connection_self_rotations;
