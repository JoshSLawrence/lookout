-- Every query about an Organization's data takes the Organization's ID, so
-- a handler can only reach the Organization that the authorization layer
-- resolved for the request.

-- name: CreateOrganization :one
-- A new Organization starts with Registered vaults only (ADR-0013). Those
-- that existed before the setting allow unregistered ones.
INSERT INTO organizations (slug, name, created_by, unregistered_vaults)
VALUES ($1, $2, $3, 'registered_only')
RETURNING *;

-- name: ListOrganizations :many
-- Every Organization, for the Platform operator console. It returns only
-- what the console shows, never anything inside an Organization.
SELECT id, slug, name, created_at FROM organizations
ORDER BY name, slug;

-- name: LockOrganization :one
-- Serializes membership changes in one Organization, so concurrent changes
-- can't remove its last Organization admin.
SELECT id FROM organizations WHERE id = $1 FOR UPDATE;

-- name: GetActorRoleForShare :one
-- The acting Account's role, read again inside the transaction that
-- changes the Organization, after LockOrganization: the role the
-- authorization layer saw may have changed since.
SELECT role FROM organization_members
WHERE organization_id = $1 AND account_id = $2
FOR SHARE;

-- name: GetMembershipBySlug :one
-- The authorization layer: the Account's membership of the Organization
-- with this slug. No row means the Account can't see the Organization.
SELECT organizations.id, organizations.slug, organizations.name, organization_members.role
FROM organizations
JOIN organization_members ON organization_members.organization_id = organizations.id
WHERE organizations.slug = $1 AND organization_members.account_id = $2;

-- name: GetMembership :one
SELECT organizations.id, organizations.slug, organizations.name, organization_members.role
FROM organizations
JOIN organization_members ON organization_members.organization_id = organizations.id
WHERE organizations.id = $1 AND organization_members.account_id = $2;

-- name: ListAccountMemberships :many
-- The Account's Organizations, oldest membership first.
SELECT organizations.id, organizations.slug, organizations.name, organization_members.role, organization_members.joined_at
FROM organization_members
JOIN organizations ON organizations.id = organization_members.organization_id
WHERE organization_members.account_id = $1
ORDER BY organization_members.joined_at, organizations.slug;

-- name: AddMember :execrows
-- Adds an Account to an Organization, unless it's already a member.
INSERT INTO organization_members (organization_id, account_id, role)
VALUES ($1, $2, $3)
ON CONFLICT (organization_id, account_id) DO NOTHING;

-- name: ListMembers :many
SELECT accounts.id, accounts.display_name, accounts.email, accounts.username, accounts.last_sign_in_at,
    organization_members.role, organization_members.joined_at
FROM organization_members
JOIN accounts ON accounts.id = organization_members.account_id
WHERE organization_members.organization_id = $1
ORDER BY accounts.display_name, accounts.id;

-- name: GetMember :one
SELECT accounts.id, accounts.display_name, accounts.email, accounts.username, accounts.last_sign_in_at,
    organization_members.role, organization_members.joined_at
FROM organization_members
JOIN accounts ON accounts.id = organization_members.account_id
WHERE organization_members.organization_id = $1 AND organization_members.account_id = $2;

-- name: SearchMembers :many
-- The Organization's members whose display name, email or username contains
-- the query, ignoring case: those whose display name starts with it first.
-- strpos, not LIKE, so % and _ in the query match themselves. Only who they
-- are, for the member search picker (ADR-0012).
SELECT accounts.id, accounts.display_name, accounts.email, accounts.username
FROM organization_members
JOIN accounts ON accounts.id = organization_members.account_id
WHERE organization_members.organization_id = @organization_id
    AND (strpos(lower(accounts.display_name), lower(@query::text)) > 0
        OR strpos(lower(coalesce(accounts.email, '')), lower(@query::text)) > 0
        OR strpos(lower(coalesce(accounts.username, '')), lower(@query::text)) > 0)
ORDER BY strpos(lower(accounts.display_name), lower(@query::text)) <> 1, accounts.display_name, accounts.id
LIMIT @max_results::int;

-- name: CountAdmins :one
SELECT count(*) FROM organization_members
WHERE organization_id = $1 AND role = 'admin';

-- name: SetMemberRole :execrows
UPDATE organization_members SET role = $3
WHERE organization_id = $1 AND account_id = $2;

-- name: RemoveMember :execrows
DELETE FROM organization_members
WHERE organization_id = $1 AND account_id = $2;

-- name: ClearDefaultOrganization :exec
-- Forgets an Organization as the Account's default, when it leaves it.
UPDATE accounts SET default_organization_id = NULL
WHERE id = $1 AND default_organization_id = sqlc.arg(organization_id)::uuid;

-- name: SetDefaultOrganization :exec
UPDATE accounts SET default_organization_id = sqlc.arg(organization_id)::uuid
WHERE id = $1;

-- name: SetDefaultOrganizationIfUnset :exec
-- Makes the Organization the Account's default, unless it already has one
-- that it's still a member of.
UPDATE accounts SET default_organization_id = sqlc.arg(organization_id)::uuid
WHERE id = $1
  AND (default_organization_id IS NULL OR NOT EXISTS (
      SELECT 1 FROM organization_members m
      WHERE m.account_id = accounts.id AND m.organization_id = accounts.default_organization_id
  ));
