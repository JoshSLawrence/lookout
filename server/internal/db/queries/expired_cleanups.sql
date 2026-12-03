-- name: ListExpiredCleanupCandidates :many
-- Some of an app registration's client secrets, by key ID, with what decides
-- whether Clean up expired may delete them: when each expires, and whether a
-- Rotation binding tracks it (current or superseded), a rotation has it
-- pending, it's superseded (by a binding or a connection's self-rotation),
-- orphaned or exempt, or it has the exact display name of an addPassword
-- attempt that never resolved, which an orphan it may be has. A key ID the
-- mirror doesn't have isn't returned.
SELECT s.key_id, s.display_name, s.hint, s.end_at, s.superseded,
    EXISTS (
        SELECT 1 FROM binding_client_secrets m
        WHERE m.app_registration_id = s.app_registration_id AND m.key_id = s.key_id
    )::boolean AS tracked,
    EXISTS (
        SELECT 1 FROM rotation_pending_client_secrets p
        WHERE p.app_registration_id = s.app_registration_id AND p.key_id = s.key_id
    )::boolean AS pending,
    EXISTS (
        SELECT 1 FROM orphaned_client_secrets o
        WHERE o.app_registration_id = s.app_registration_id AND o.key_id = s.key_id
    )::boolean AS orphaned,
    EXISTS (
        SELECT 1 FROM exemptions x
        WHERE x.app_registration_id = s.app_registration_id AND (x.key_id = s.key_id OR x.key_id IS NULL)
    )::boolean AS exempt,
    EXISTS (
        SELECT 1 FROM client_secret_attempts t
        WHERE t.app_registration_id = s.app_registration_id AND t.resolved_at IS NULL
          AND s.display_name IS NOT NULL AND t.display_name = s.display_name
    )::boolean AS attempted
FROM client_secrets s
WHERE s.app_registration_id = @app_registration_id AND s.key_id = ANY (@key_ids::uuid[])
ORDER BY s.end_at NULLS LAST, s.key_id;

-- name: GetExpiredCleanupApp :one
-- What a cleanup of an app registration's Expired client secrets needs to
-- reach Entra: its object ID, its Entra connection's credentials, and the
-- names its audit entries and events give.
SELECT a.id, a.organization_id, a.entra_tenant_id, a.object_id, a.app_id, a.display_name, a.team_id, a.team_name,
    t.client_id, t.client_secret_key_version, t.client_secret_ciphertext,
    o.slug AS organization_slug, o.name AS organization_name
FROM app_registration_view a
JOIN entra_tenants t ON t.tenant_id = a.entra_tenant_id
JOIN organizations o ON o.id = a.organization_id
WHERE a.id = @id;

-- name: LockExpiredCleanupClaim :many
-- The Team that claims the app registration as a cleanup records what it
-- deleted, with the claim locked until it commits, so a transfer, which
-- moves the claim, can't commit in between: the cleanup's entries go to
-- the Team that claims it as they're written. No row means it's unclaimed
-- now.
SELECT c.team_id, t.name AS team_name
FROM claims c
JOIN teams t ON t.id = c.team_id
WHERE c.app_registration_id = @app_registration_id
FOR SHARE OF c;
