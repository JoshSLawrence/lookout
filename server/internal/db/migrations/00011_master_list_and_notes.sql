-- +goose Up

-- When someone last refreshed the app registration live from Graph. Any
-- Organization member may, at most once every 10 seconds per app
-- registration; the API claims each refresh by updating this column, so the
-- limit holds across API replicas.
ALTER TABLE app_registrations ADD COLUMN refreshed_at timestamptz;

-- How many refreshes an Entra tenant, or an Account, has had in the
-- current one-minute window, so refreshes can't fan out into Graph
-- traffic (ADR-0001). A refresh takes from both budgets, and from the app
-- registration's own, in one transaction, with an atomic conditional
-- upsert, so the budgets hold across API replicas.
CREATE TABLE refresh_budgets (
    scope text NOT NULL CHECK (scope IN ('entra_tenant', 'account')),
    -- The Entra tenant's ID or the Account's ID.
    subject_id uuid NOT NULL,
    window_started_at timestamptz NOT NULL,
    used integer NOT NULL CHECK (used >= 1),
    PRIMARY KEY (scope, subject_id)
);

-- Targets of the Notes' composite foreign keys below, which keep a Note in
-- its app registration's Organization, and a client secret's Note on that
-- client secret's own app registration.
ALTER TABLE app_registrations
    ADD CONSTRAINT app_registrations_id_organization_key UNIQUE (id, organization_id);
ALTER TABLE client_secrets
    ADD CONSTRAINT client_secrets_id_app_registration_key UNIQUE (id, app_registration_id);

-- The master list reads each app registration's client secrets by expiry:
-- how many it has, the soonest to expire, and whether any has expired or
-- expires within some days. This index answers each of those per app
-- registration without reading the table.
CREATE INDEX client_secrets_app_registration_end_at_idx ON client_secrets (app_registration_id, end_at);

-- An app registration as the master list and its detail page show it: the
-- mirrored row, plus what Lookout derives for it. Every query that lists or
-- filters app registrations reads this view, so each derived column is
-- defined here once.
--
--   - team_id is the Team that claims it, and managed whether one does. No
--     app registration can be claimed yet, so team_id is NULL: the claims
--     slice adds a LEFT JOIN to its claims table and takes team_id from it.
--     Postgres folds the NULL, so "unclaimed" costs nothing until then.
--   - is_entra_connection: it's its Entra tenant's Entra connection, by
--     client ID.
--   - lookout_is_owner: the connection's service principal is one of its
--     Entra owners, which Owned-only mode needs to change it.
--   - write_access: Lookout can rotate its client secrets: Tenant-wide, or
--     Owned-only and an Entra owner, and it still exists in Entra.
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
    NULL::uuid AS team_id,
    (NULL::uuid IS NOT NULL)::boolean AS managed,
    (a.app_id = t.client_id) AS is_entra_connection,
    coalesce(t.service_principal_id = ANY (a.owner_object_ids), false)::boolean AS lookout_is_owner,
    coalesce(a.deleted_in_entra_at IS NULL AND (
        t.write_mode = 'tenant_wide'
        OR (t.write_mode = 'owned_only' AND t.service_principal_id = ANY (a.owner_object_ids))
    ), false)::boolean AS write_access
FROM app_registrations a
JOIN entra_tenants t ON t.tenant_id = a.entra_tenant_id AND t.organization_id = a.organization_id;

-- A client secret, plus whether it's managed: whether it belongs to a
-- Rotation binding. None can yet: the Rotation bindings slice adds a LEFT
-- JOIN to its bindings and derives managed from it.
CREATE VIEW client_secret_view AS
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

-- Notes: one shared piece of Markdown per app registration, and per client
-- secret, that Lookout never writes back to Entra. A Note lives as long as
-- what it's on: dropping an app registration, or a sync finding a client
-- secret gone, deletes its Notes.
--
-- version counts edits, for optimistic concurrency: an edit names the
-- version it started from, and fails if someone saved another meanwhile.
CREATE TABLE notes (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL,
    app_registration_id uuid NOT NULL,
    -- NULL for the app registration's own Note.
    client_secret_id uuid,
    body text NOT NULL CHECK (length(body) <= 10000),
    version integer NOT NULL CHECK (version >= 1),
    updated_by uuid REFERENCES accounts (id) ON DELETE SET NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (app_registration_id, organization_id)
        REFERENCES app_registrations (id, organization_id) ON DELETE CASCADE,
    FOREIGN KEY (client_secret_id, app_registration_id)
        REFERENCES client_secrets (id, app_registration_id) ON DELETE CASCADE
);

CREATE UNIQUE INDEX notes_app_registration_key ON notes (app_registration_id) WHERE client_secret_id IS NULL;
CREATE UNIQUE INDEX notes_client_secret_key ON notes (client_secret_id) WHERE client_secret_id IS NOT NULL;
-- Reads an app registration's Notes together, and deletes them with it.
CREATE INDEX notes_app_registration_idx ON notes (app_registration_id, client_secret_id);

-- Finds app registrations deleted in Entra long enough ago to drop.
CREATE INDEX app_registrations_deleted_in_entra_idx ON app_registrations (deleted_in_entra_at)
    WHERE deleted_in_entra_at IS NOT NULL;

-- +goose Down
DROP INDEX app_registrations_deleted_in_entra_idx;
DROP TABLE notes;
DROP VIEW client_secret_view;
DROP VIEW app_registration_view;
DROP INDEX client_secrets_app_registration_end_at_idx;
ALTER TABLE client_secrets DROP CONSTRAINT client_secrets_id_app_registration_key;
ALTER TABLE app_registrations DROP CONSTRAINT app_registrations_id_organization_key;
DROP TABLE refresh_budgets;
ALTER TABLE app_registrations DROP COLUMN refreshed_at;
