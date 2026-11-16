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

-- name: FindAccountsByAddress :many
-- Accounts whose email or username is the address, case-insensitively.
SELECT accounts.*,
    EXISTS (SELECT 1 FROM platform_operator_grants g WHERE g.account_id = accounts.id)::boolean AS has_platform_operator_grant
FROM accounts
WHERE lower(email) = lower(sqlc.arg(address)::text) OR lower(username) = lower(sqlc.arg(address)::text)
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
