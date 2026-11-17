-- +goose Up

-- Whether the Entra tenant has approved the deployment's sign-in app
-- registration, as the sync last found through the Entra connection:
-- 'approved' if the tenant has a service principal for it, 'not_approved'
-- if it has none, and 'unknown' until checked, or when the connection
-- can't read service principals. sign_in_approval_client_id is the sign-in
-- client ID that was checked, so a deployment whose sign-in app
-- registration changes shows it as unknown until the next check.
ALTER TABLE entra_tenants
    ADD COLUMN sign_in_approval text NOT NULL DEFAULT 'unknown'
        CHECK (sign_in_approval IN ('unknown', 'approved', 'not_approved')),
    ADD COLUMN sign_in_approval_client_id uuid,
    ADD COLUMN sign_in_approval_checked_at timestamptz;

-- +goose Down
ALTER TABLE entra_tenants
    DROP COLUMN sign_in_approval_checked_at,
    DROP COLUMN sign_in_approval_client_id,
    DROP COLUMN sign_in_approval;
