-- name: GetAccountByEntraIdentity :one
SELECT * FROM accounts
WHERE entra_tenant_id = $1 AND entra_object_id = $2;

-- name: UpsertAccountOnSignIn :one
-- Creates the Account on its first sign-in, or refreshes its profile, last
-- sign-in time and config-derived Platform operator role. That part of the
-- role comes from LOOKOUT_PLATFORM_OPERATORS alone, so removing an Account
-- from it revokes it at the next sign-in. Grants made in the app live in
-- platform_operator_grants, which this leaves alone. upn is set only from a
-- verified UPN (auth.VerifiedUPN).
INSERT INTO accounts (
    entra_tenant_id, entra_object_id, display_name, email, username, upn, is_config_platform_operator, last_sign_in_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, now()
)
ON CONFLICT (entra_tenant_id, entra_object_id) DO UPDATE SET
    display_name = EXCLUDED.display_name,
    email = EXCLUDED.email,
    username = EXCLUDED.username,
    upn = EXCLUDED.upn,
    is_config_platform_operator = EXCLUDED.is_config_platform_operator,
    last_sign_in_at = now()
RETURNING *;

-- name: RevokePlatformOperator :execrows
-- Takes the config-derived Platform operator role away from an Account no
-- longer listed in LOOKOUT_PLATFORM_OPERATORS.
UPDATE accounts SET is_config_platform_operator = false
WHERE id = $1 AND is_config_platform_operator;

-- name: RevokeDelistedPlatformOperators :many
-- Takes the config-derived Platform operator role away from every Account
-- not in LOOKOUT_PLATFORM_OPERATORS, given as "<tenant ID>:<object ID>"
-- pairs of lowercase GUIDs, and returns their IDs. Grants made in the app
-- are separate, and stay.
UPDATE accounts SET is_config_platform_operator = false
WHERE is_config_platform_operator
  AND entra_tenant_id::text || ':' || entra_object_id::text <> ALL (sqlc.arg(listed)::text[])
RETURNING id;
