-- name: ListPlatformOperators :many
-- Every Platform operator, whether from config, a grant or both.
SELECT accounts.id, accounts.display_name, accounts.email, accounts.username, accounts.last_sign_in_at,
    accounts.is_config_platform_operator
FROM accounts
WHERE accounts.is_config_platform_operator
   OR EXISTS (SELECT 1 FROM platform_operator_grants g WHERE g.account_id = accounts.id)
ORDER BY accounts.display_name, accounts.id;

-- name: ListPlatformOperatorGrants :many
-- Every grant of the Platform operator role made in the app, and who made it.
SELECT platform_operator_grants.account_id, platform_operator_grants.granted_at,
    platform_operator_grants.granted_by, granter.display_name AS granted_by_name
FROM platform_operator_grants
JOIN accounts granter ON granter.id = platform_operator_grants.granted_by;

-- name: FindAccountsByUPN :many
-- Accounts whose verified UPN is upn, ignoring case. Never the email claim,
-- which a tenant admin can set to anyone's address.
SELECT accounts.*,
    EXISTS (SELECT 1 FROM platform_operator_grants g WHERE g.account_id = accounts.id)::boolean AS has_platform_operator_grant
FROM accounts
WHERE lower(upn) = lower(sqlc.arg(upn)::text)
ORDER BY id
LIMIT 2;

-- name: GetAccountOperatorStatus :one
SELECT accounts.*,
    EXISTS (SELECT 1 FROM platform_operator_grants g WHERE g.account_id = accounts.id)::boolean AS has_platform_operator_grant
FROM accounts
WHERE id = $1;

-- name: GrantPlatformOperator :exec
INSERT INTO platform_operator_grants (account_id, granted_by)
VALUES ($1, $2);

-- name: DeletePlatformOperatorGrant :execrows
DELETE FROM platform_operator_grants WHERE account_id = $1;
