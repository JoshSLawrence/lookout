-- name: GetAccountByEntraIdentity :one
SELECT * FROM accounts
WHERE entra_tenant_id = $1 AND entra_object_id = $2;

-- name: UpsertAccountOnSignIn :one
-- Creates the Account on its first sign-in, or refreshes its profile and
-- last sign-in time. Signing in never takes the Platform operator role away.
INSERT INTO accounts (
    entra_tenant_id, entra_object_id, display_name, email, username, is_platform_operator, last_sign_in_at
) VALUES (
    $1, $2, $3, $4, $5, $6, now()
)
ON CONFLICT (entra_tenant_id, entra_object_id) DO UPDATE SET
    display_name = EXCLUDED.display_name,
    email = EXCLUDED.email,
    username = EXCLUDED.username,
    is_platform_operator = accounts.is_platform_operator OR EXCLUDED.is_platform_operator,
    last_sign_in_at = now()
RETURNING *;
