-- Subscriptions: saved rules that choose notification events for an
-- Account, in one Organization, or for a Team. Package subscriptions manages
-- them; package notify matches them against each event as it's delivered.

-- name: ListAccountSubscriptions :many
SELECT * FROM subscriptions
WHERE organization_id = $1 AND account_id = $2
ORDER BY created_at, id;

-- name: ListTeamSubscriptions :many
SELECT * FROM subscriptions
WHERE organization_id = $1 AND team_id = $2
ORDER BY created_at, id;

-- name: CountAccountSubscriptions :one
SELECT count(*) FROM subscriptions WHERE organization_id = $1 AND account_id = $2;

-- name: CountTeamSubscriptions :one
SELECT count(*) FROM subscriptions WHERE organization_id = $1 AND team_id = $2;

-- name: GetAccountSubscription :one
-- One of an Account's own Subscriptions in the Organization, locked.
SELECT * FROM subscriptions
WHERE id = $1 AND organization_id = $2 AND account_id = $3
FOR UPDATE;

-- name: GetTeamSubscription :one
-- One of a Team's Subscriptions in the Organization, locked.
SELECT * FROM subscriptions
WHERE id = $1 AND organization_id = $2 AND team_id = $3
FOR UPDATE;

-- name: InsertSubscription :one
INSERT INTO subscriptions (organization_id, account_id, team_id, event_kinds, entra_tenant_ids, team_ids, team_name_pattern,
    app_registration_ids, app_registration_name_pattern, managed, client_secret_app_registration_id, client_secret_key_id, created_by)
VALUES (sqlc.arg(organization_id), sqlc.narg(account_id), sqlc.narg(team_id), sqlc.arg(event_kinds)::text[],
    sqlc.arg(entra_tenant_ids)::uuid[], sqlc.arg(team_ids)::uuid[], sqlc.narg(team_name_pattern),
    sqlc.arg(app_registration_ids)::uuid[], sqlc.narg(app_registration_name_pattern), sqlc.narg(managed),
    sqlc.narg(client_secret_app_registration_id), sqlc.narg(client_secret_key_id), sqlc.arg(created_by))
RETURNING *;

-- name: UpdateSubscription :one
UPDATE subscriptions SET
    event_kinds = sqlc.arg(event_kinds)::text[],
    entra_tenant_ids = sqlc.arg(entra_tenant_ids)::uuid[],
    team_ids = sqlc.arg(team_ids)::uuid[],
    team_name_pattern = sqlc.narg(team_name_pattern),
    app_registration_ids = sqlc.arg(app_registration_ids)::uuid[],
    app_registration_name_pattern = sqlc.narg(app_registration_name_pattern),
    managed = sqlc.narg(managed),
    client_secret_app_registration_id = sqlc.narg(client_secret_app_registration_id),
    client_secret_key_id = sqlc.narg(client_secret_key_id),
    updated_at = now()
WHERE id = sqlc.arg(id) AND organization_id = sqlc.arg(organization_id)
RETURNING *;

-- name: DeleteSubscription :execrows
DELETE FROM subscriptions WHERE id = $1 AND organization_id = $2;

-- name: CountEntraTenantsIn :one
-- How many of the IDs are Entra tenants of the Organization.
SELECT count(*) FROM entra_tenants
WHERE organization_id = $1 AND tenant_id = ANY (sqlc.arg(ids)::uuid[]);

-- name: CountTeamsIn :one
-- How many of the IDs are Teams of the Organization.
SELECT count(*) FROM teams
WHERE organization_id = $1 AND id = ANY (sqlc.arg(ids)::uuid[]);

-- name: CountAppRegistrationsIn :one
-- How many of the IDs are app registrations of the Organization.
SELECT count(*) FROM app_registrations
WHERE organization_id = $1 AND id = ANY (sqlc.arg(ids)::uuid[]);

-- name: ClientSecretExists :one
-- Whether the Organization's app registration has the client secret, as
-- Lookout mirrors it.
SELECT EXISTS (
    SELECT 1 FROM client_secrets s
    JOIN app_registrations a ON a.id = s.app_registration_id
    WHERE a.organization_id = $1 AND a.id = $2 AND s.key_id = $3
);

-- name: ListSubscriptionNames :many
-- The names of what the Organization's Subscriptions name by ID: its Entra
-- tenants, Teams and app registrations among ids, and the client secrets
-- among key_ids, by display name.
SELECT e.tenant_id AS id, e.display_name AS name FROM entra_tenants e
WHERE e.organization_id = sqlc.arg(organization_id) AND e.tenant_id = ANY (sqlc.arg(ids)::uuid[])
UNION ALL
SELECT t.id, t.name FROM teams t
WHERE t.organization_id = sqlc.arg(organization_id) AND t.id = ANY (sqlc.arg(ids)::uuid[])
UNION ALL
SELECT r.id, r.display_name FROM app_registrations r
WHERE r.organization_id = sqlc.arg(organization_id) AND r.id = ANY (sqlc.arg(ids)::uuid[])
UNION ALL
SELECT s.key_id, coalesce(s.display_name, '') FROM client_secrets s
JOIN app_registrations a ON a.id = s.app_registration_id
WHERE a.organization_id = sqlc.arg(organization_id) AND a.id = ANY (sqlc.arg(ids)::uuid[])
  AND s.key_id = ANY (sqlc.arg(key_ids)::uuid[]);

-- name: ListSubscriberRecipients :many
-- The people the event's Organization's Subscriptions send it to, matched
-- now: each matching Account Subscription's Account, while it's still an
-- Organization member, and every current Team member, Team owners
-- included, of each matching Team Subscription's Team. As for
-- ListOrganizationAdminRecipients, each Account's email or else its UPN.
-- An event about no app registration matches nothing.
--
-- team_name is the Team whose Subscription reached the person, or NULL for
-- their own Account Subscription. A person may be reached both ways, and
-- through several Teams: their own Subscription comes first, then each
-- Team by name, so the first row for a person is the one to keep.
WITH ev AS (
    SELECT * FROM notification_events WHERE notification_events.id = sqlc.arg(event_id)
), matched AS (
    SELECT s.account_id, s.team_id
    FROM subscriptions s
    JOIN ev ON s.organization_id = ev.organization_id
    WHERE ev.app_registration_id IS NOT NULL
      AND ev.kind = ANY (s.event_kinds)
      AND (cardinality(s.entra_tenant_ids) = 0 OR ev.entra_tenant_id = ANY (s.entra_tenant_ids))
      AND (cardinality(s.team_ids) = 0 OR ev.team_id = ANY (s.team_ids))
      AND (s.team_name_pattern IS NULL OR EXISTS (
          SELECT 1 FROM teams t
          WHERE t.id = ev.team_id AND t.organization_id = ev.organization_id
            AND lower(t.name) LIKE subscription_like_pattern(s.team_name_pattern) ESCAPE '\'))
      AND (cardinality(s.app_registration_ids) = 0 OR ev.app_registration_id = ANY (s.app_registration_ids))
      AND (s.app_registration_name_pattern IS NULL
          OR lower(ev.app_registration_name) LIKE subscription_like_pattern(s.app_registration_name_pattern) ESCAPE '\')
      AND (s.managed IS NULL OR s.managed = (ev.team_id IS NOT NULL))
      AND (s.client_secret_key_id IS NULL
          OR (s.client_secret_app_registration_id = ev.app_registration_id AND s.client_secret_key_id = ANY (ev.key_ids)))
)
SELECT accounts.id, coalesce(accounts.email, accounts.upn)::text AS address, NULL::text AS team_name
FROM matched
JOIN ev ON true
JOIN organization_members om ON om.organization_id = ev.organization_id AND om.account_id = matched.account_id
JOIN accounts ON accounts.id = om.account_id
WHERE coalesce(accounts.email, accounts.upn) IS NOT NULL
UNION
SELECT accounts.id, coalesce(accounts.email, accounts.upn)::text AS address, teams.name AS team_name
FROM matched
JOIN ev ON true
JOIN team_members tm ON tm.organization_id = ev.organization_id AND tm.team_id = matched.team_id
JOIN teams ON teams.id = tm.team_id
JOIN accounts ON accounts.id = tm.account_id
WHERE coalesce(accounts.email, accounts.upn) IS NOT NULL
ORDER BY 1, 3 NULLS FIRST;
