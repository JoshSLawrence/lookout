-- +goose Up

-- Subscriptions (GLOSSARY.md): saved rules that choose notification events
-- for an Account, in one Organization, or for a Team. A rule is an AND of
-- optional criteria; an empty criterion matches anything:
--
--   - entra_tenant_ids: the app registration is in one of these Entra
--     tenants.
--   - team_ids, or team_name_pattern: the Team that claims the app
--     registration is one of these, or its name matches the pattern.
--   - app_registration_ids, or app_registration_name_pattern: the app
--     registration is one of these, or its display name matches the
--     pattern.
--   - managed: the app registration is managed (a Team claims it) or
--     unmanaged.
--   - client_secret_app_registration_id and client_secret_key_id: the event
--     is about this one client secret.
--
-- Patterns ignore case, and * is their only wildcard; every other character,
-- % and _ included, matches itself (subscription_like_pattern). Lookout
-- matches Subscriptions against each event when it's delivered (package
-- notify, ListSubscriberRecipients), never ahead of time, so an app
-- registration that starts matching later is covered without editing the
-- Subscription. IDs in the arrays aren't foreign keys: one whose object is
-- gone simply never matches again.
CREATE TABLE subscriptions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    -- The Subscriber: exactly one of an Account, as an Organization member,
    -- or a Team. Removing the Account from the Organization, or deleting the
    -- Team, deletes its Subscriptions.
    account_id uuid,
    team_id uuid,
    event_kinds text[] NOT NULL CHECK (
        cardinality(event_kinds) BETWEEN 1 AND 9
        AND event_kinds <@ ARRAY['heads_up', 'rotated', 'rotation_failed', 'deletion_warning', 'deleted',
            'broken_binding', 'deleted_in_entra', 'expiry_warning', 'expired']::text[]
    ),
    entra_tenant_ids uuid[] NOT NULL DEFAULT '{}' CHECK (cardinality(entra_tenant_ids) <= 50),
    team_ids uuid[] NOT NULL DEFAULT '{}' CHECK (cardinality(team_ids) <= 50),
    team_name_pattern text CHECK (length(team_name_pattern) BETWEEN 1 AND 100),
    app_registration_ids uuid[] NOT NULL DEFAULT '{}' CHECK (cardinality(app_registration_ids) <= 100),
    app_registration_name_pattern text CHECK (length(app_registration_name_pattern) BETWEEN 1 AND 200),
    managed boolean,
    client_secret_app_registration_id uuid,
    client_secret_key_id uuid,
    created_by uuid REFERENCES accounts (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK ((account_id IS NULL) <> (team_id IS NULL)),
    CHECK (cardinality(team_ids) = 0 OR team_name_pattern IS NULL),
    CHECK (cardinality(app_registration_ids) = 0 OR app_registration_name_pattern IS NULL),
    CHECK ((client_secret_app_registration_id IS NULL) = (client_secret_key_id IS NULL)),
    FOREIGN KEY (organization_id, account_id)
        REFERENCES organization_members (organization_id, account_id) ON DELETE CASCADE,
    FOREIGN KEY (organization_id, team_id) REFERENCES teams (organization_id, id) ON DELETE CASCADE
);

CREATE INDEX subscriptions_organization_idx ON subscriptions (organization_id);
CREATE INDEX subscriptions_account_idx ON subscriptions (organization_id, account_id, created_at) WHERE account_id IS NOT NULL;
CREATE INDEX subscriptions_team_idx ON subscriptions (team_id, created_at) WHERE team_id IS NOT NULL;

-- subscription_like_pattern turns a Subscription's name pattern into a LIKE
-- pattern, with \ as its escape character, for text compared in lower case:
-- it lower-cases the pattern, escapes \, % and _, and makes each * a %. So *
-- is the only wildcard, and nothing in a pattern is ever a regular
-- expression.
-- +goose StatementBegin
CREATE FUNCTION subscription_like_pattern(pattern text) RETURNS text
LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE
AS $$
    SELECT replace(replace(replace(replace(lower(pattern), '\', '\\'), '%', '\%'), '_', '\_'), '*', '%')
$$;
-- +goose StatementEnd

-- What each notification event is about, for matching Subscriptions:
-- recorded with the event, as it was then. app_registration_id is NULL for
-- events about no app registration, such as Invitations, which no
-- Subscription matches. key_ids are the client secrets the event is about,
-- such as a rotation's new and superseded ones. team_id is the Team that
-- claimed the app registration, NULL if none did: so whether it was
-- managed. app_registration_name is its display name.
ALTER TABLE notification_events
    ADD COLUMN app_registration_id uuid,
    ADD COLUMN key_ids uuid[] NOT NULL DEFAULT '{}',
    ADD COLUMN entra_tenant_id uuid,
    ADD COLUMN team_id uuid,
    ADD COLUMN app_registration_name text;

-- +goose Down
ALTER TABLE notification_events
    DROP COLUMN app_registration_name,
    DROP COLUMN team_id,
    DROP COLUMN entra_tenant_id,
    DROP COLUMN key_ids,
    DROP COLUMN app_registration_id;
DROP FUNCTION subscription_like_pattern(text);
DROP TABLE subscriptions;
