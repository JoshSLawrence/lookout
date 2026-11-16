-- +goose Up

-- The Platform operator role has two sources. LOOKOUT_PLATFORM_OPERATORS
-- sets the config-derived part, which sign-in and start-up keep in step with
-- config. platform_operator_grants holds grants made in the app. An Account
-- is a Platform operator if either says so.
ALTER TABLE accounts RENAME COLUMN is_platform_operator TO is_config_platform_operator;

CREATE TABLE platform_operator_grants (
    account_id uuid PRIMARY KEY REFERENCES accounts (id) ON DELETE CASCADE,
    granted_by uuid NOT NULL REFERENCES accounts (id),
    granted_at timestamptz NOT NULL DEFAULT now()
);

-- The tenancy boundary (ADR-0007). The slug is the Organization's name in
-- URLs, such as /o/<slug> and /api/v1/orgs/<slug>/members.
CREATE TABLE organizations (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    slug text NOT NULL CHECK (slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$' AND length(slug) <= 40),
    name text NOT NULL CHECK (name <> '' AND length(name) <= 100),
    created_by uuid NOT NULL REFERENCES accounts (id),
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT organizations_slug_key UNIQUE (slug)
);

-- Organization members. An Organization always keeps at least one admin;
-- the application enforces that while holding a lock on the Organization's
-- row.
CREATE TABLE organization_members (
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    account_id uuid NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    role text NOT NULL CHECK (role IN ('member', 'admin')),
    joined_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (organization_id, account_id)
);

CREATE INDEX organization_members_account_id_idx ON organization_members (account_id);

-- Where the Account lands after signing in. When it's empty, or no longer
-- one of the Account's Organizations, the Account's first Organization is
-- used instead.
ALTER TABLE accounts
    ADD COLUMN default_organization_id uuid REFERENCES organizations (id) ON DELETE SET NULL;

-- An offer to an email address to join an Organization. A pending
-- Invitation whose expires_at has passed is expired; resending it starts a
-- new 14 days. Rows are kept after they're answered or revoked.
CREATE TABLE invitations (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    -- As the Organization admin typed it. Matching is case-insensitive.
    email text NOT NULL CHECK (email ~ '^[^@[:space:]]+@[^@[:space:]]+$' AND length(email) <= 254),
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'accepted', 'declined', 'revoked')),
    invited_by uuid NOT NULL REFERENCES accounts (id),
    created_at timestamptz NOT NULL DEFAULT now(),
    sent_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    responded_at timestamptz,
    -- The Account that accepted or declined it.
    responded_by uuid REFERENCES accounts (id),
    CHECK ((status = 'pending') = (responded_at IS NULL))
);

-- At most one pending Invitation per address per Organization.
CREATE UNIQUE INDEX invitations_pending_email_key ON invitations (organization_id, lower(email))
    WHERE status = 'pending';
-- The sign-in gate and the Account page look Invitations up by address.
CREATE INDEX invitations_pending_lower_email_idx ON invitations (lower(email))
    WHERE status = 'pending';

-- The audit log. It's append-only: the trigger below rejects every UPDATE,
-- DELETE and TRUNCATE, whoever runs it. It has no foreign keys, so it
-- outlives whatever it refers to. details never holds secrets.
CREATE TABLE audit_entries (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    -- NULL for platform-level actions, such as granting the Platform
    -- operator role.
    organization_id uuid,
    -- NULL when the actor is the system rather than an Account.
    actor_account_id uuid,
    -- The role the actor acted in: platform_operator, organization_admin,
    -- invitee or system.
    acting_role text NOT NULL CHECK (acting_role <> ''),
    action text NOT NULL CHECK (action <> ''),
    target_type text NOT NULL CHECK (target_type <> ''),
    target_id text NOT NULL CHECK (target_id <> ''),
    details jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(details) = 'object'),
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK ((acting_role = 'system') = (actor_account_id IS NULL))
);

CREATE INDEX audit_entries_organization_id_idx ON audit_entries (organization_id, id DESC);
CREATE INDEX audit_entries_action_idx ON audit_entries (action, id DESC);

-- +goose StatementBegin
CREATE FUNCTION audit_entries_append_only() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'the audit log is append-only: % on audit_entries is not allowed', TG_OP
        USING ERRCODE = 'insufficient_privilege';
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER audit_entries_no_update_or_delete
    BEFORE UPDATE OR DELETE ON audit_entries
    FOR EACH ROW EXECUTE FUNCTION audit_entries_append_only();

CREATE TRIGGER audit_entries_no_truncate
    BEFORE TRUNCATE ON audit_entries
    FOR EACH STATEMENT EXECUTE FUNCTION audit_entries_append_only();

-- +goose Down
DROP TABLE audit_entries;
DROP FUNCTION audit_entries_append_only();
DROP TABLE invitations;
ALTER TABLE accounts DROP COLUMN default_organization_id;
DROP TABLE organization_members;
DROP TABLE organizations;
DROP TABLE platform_operator_grants;
ALTER TABLE accounts RENAME COLUMN is_config_platform_operator TO is_platform_operator;
