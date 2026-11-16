-- +goose Up

-- Claims (ADR-0004): which Team an app registration belongs to. The
-- primary key on app_registration_id is what keeps an app registration
-- with exactly one Team at a time, whatever races between API replicas: a
-- second claim of it fails to insert. Package claims locks the
-- Organization and checks again before inserting, so people get a clear
-- answer rather than a constraint error.
--
-- The foreign key to teams is NO ACTION, not CASCADE: deleting a Team
-- must release its claims first (tenancy.TeamReleaser), so its releases
-- are audited and its Rotation bindings deleted, and a Team that still
-- claims something can't be deleted by mistake.
CREATE TABLE claims (
    app_registration_id uuid PRIMARY KEY,
    organization_id uuid NOT NULL,
    team_id uuid NOT NULL,
    -- How the claim was made: a Team owner who is one of the app
    -- registration's Entra owners, an Organization admin claiming directly
    -- for the Team, or an approved claim request.
    method text NOT NULL CHECK (method IN ('entra_owner', 'organization_admin', 'claim_request')),
    claimed_by uuid REFERENCES accounts (id) ON DELETE SET NULL,
    claimed_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (app_registration_id, organization_id)
        REFERENCES app_registrations (id, organization_id) ON DELETE CASCADE,
    FOREIGN KEY (organization_id, team_id) REFERENCES teams (organization_id, id)
);

-- A Team's claimed app registrations, for the Team view, releasing them
-- when the Team is deleted, and the Notes check.
CREATE INDEX claims_team_idx ON claims (team_id);

-- Claim requests: a Team's request to claim an app registration it can't
-- claim directly, because the Team owner asking isn't one of its Entra
-- owners. An Organization admin approves or denies it.
--
-- Several Teams may have a pending request for the same app registration,
-- but each Team at most one. Approving one, or any other claim of the app
-- registration, decides the rest automatically (automatic is true). A
-- request outlives its Team, for the record: deleting the Team cancels its
-- pending requests first, then sets team_id to NULL on all of them, and
-- team_name keeps what it was called.
CREATE TABLE claim_requests (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL,
    app_registration_id uuid NOT NULL,
    team_id uuid,
    team_name text NOT NULL CHECK (team_name <> ''),
    requested_by uuid REFERENCES accounts (id) ON DELETE SET NULL,
    justification text NOT NULL CHECK (justification <> '' AND length(justification) <= 2000),
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'denied', 'cancelled')),
    created_at timestamptz NOT NULL DEFAULT now(),
    decided_at timestamptz,
    decided_by uuid REFERENCES accounts (id) ON DELETE SET NULL,
    -- Why it was decided as it was: the Organization admin's reason, if
    -- they gave one, or what decided it automatically.
    reason text CHECK (length(reason) <= 2000),
    automatic boolean NOT NULL DEFAULT false,
    FOREIGN KEY (app_registration_id, organization_id)
        REFERENCES app_registrations (id, organization_id) ON DELETE CASCADE,
    FOREIGN KEY (organization_id, team_id) REFERENCES teams (organization_id, id) ON DELETE SET NULL (team_id),
    CHECK ((status = 'pending') = (decided_at IS NULL)),
    CHECK (status <> 'pending' OR team_id IS NOT NULL)
);

CREATE UNIQUE INDEX claim_requests_pending_key ON claim_requests (app_registration_id, team_id)
    WHERE status = 'pending';
-- The Requests view: the Organization's pending requests, oldest first,
-- and its recently decided ones, newest first.
CREATE INDEX claim_requests_organization_pending_idx ON claim_requests (organization_id, created_at)
    WHERE status = 'pending';
CREATE INDEX claim_requests_organization_decided_idx ON claim_requests (organization_id, decided_at DESC)
    WHERE status <> 'pending';
CREATE INDEX claim_requests_team_idx ON claim_requests (team_id) WHERE team_id IS NOT NULL;

-- Who a notification event goes to, besides its explicit addresses: every
-- Organization admin, and the Team owners of one Team. The notify
-- package's resolvers read them when the event is delivered. The Team
-- isn't a foreign key: an event about a Team that's deleted before it's
-- delivered simply reaches nobody through it.
ALTER TABLE notification_events
    ADD COLUMN to_organization_admins boolean NOT NULL DEFAULT false,
    ADD COLUMN to_team_owners_of uuid;

-- app_registration_view, now with its claim: team_id and team_name are the
-- Team that claims it, through a LEFT JOIN to claims, and NULL while it's
-- unclaimed, and managed is whether one does (GLOSSARY.md: a managed app
-- registration is one a Team has claimed). is_mail_connection is whether
-- it's the app registration of the Organization's Mail connection, by
-- client ID; like an Entra connection's, it can never be claimed.
-- client_secret_view's managed stays as it was: the Rotation bindings
-- slice derives it.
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
    (c.team_id IS NOT NULL)::boolean AS managed,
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

-- +goose Down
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
ALTER TABLE notification_events
    DROP COLUMN to_team_owners_of,
    DROP COLUMN to_organization_admins;
DROP TABLE claim_requests;
DROP TABLE claims;
