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

-- name: RequestExpiredCleanup :execrows
-- Queues the cleanup of one Expired client secret, for requested_by, while
-- team_id claims its app registration. One already queued is the latest
-- asker's from now on, and still one cleanup; one whose last try failed is
-- queued again, afresh. One a job holds is left to it.
INSERT INTO expired_client_secret_cleanups (app_registration_id, key_id, organization_id, requested_by, requested_at, team_id)
VALUES (@app_registration_id, @key_id, @organization_id, @requested_by, now(), @team_id)
ON CONFLICT (app_registration_id, key_id) DO UPDATE
SET requested_by = EXCLUDED.requested_by, requested_at = EXCLUDED.requested_at, team_id = EXCLUDED.team_id,
    tries = 0, cleanup_error = NULL, failed_at = NULL
WHERE expired_client_secret_cleanups.lease_until IS NULL OR expired_client_secret_cleanups.lease_until <= now();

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

-- name: TakeExpiredCleanups :many
-- Takes, under lease, the queued cleanups of one app registration that no
-- other job holds, with the mirror's record of each client secret. A lease
-- left by a job that died runs out after lease_secs.
UPDATE expired_client_secret_cleanups c
SET lease = @lease, lease_until = now() + make_interval(secs => sqlc.arg(lease_secs)::integer)
FROM client_secrets s
WHERE c.app_registration_id = @app_registration_id AND c.requested_at IS NOT NULL
  AND (c.lease_until IS NULL OR c.lease_until < now())
  AND s.app_registration_id = c.app_registration_id AND s.key_id = c.key_id
RETURNING c.key_id, c.requested_by, c.requested_at::timestamptz AS requested_at, c.team_id, c.tries,
    s.display_name, s.hint, s.end_at;

-- name: FailExpiredCleanup :execrows
-- Records why a try at a cleanup this job holds failed, and lets go of it.
-- With again, it stays queued, for the next try.
UPDATE expired_client_secret_cleanups
SET cleanup_error = @cleanup_error, failed_at = now(), tries = tries + 1,
    requested_at = CASE WHEN sqlc.arg(again)::boolean THEN requested_at END,
    lease = NULL, lease_until = NULL
WHERE app_registration_id = @app_registration_id AND key_id = @key_id AND lease = @lease;

-- name: ListAppRegistrationsWithExpiredCleanups :many
-- The app registrations with a cleanup queued that no job holds: one asked
-- for while a job of the same app registration was running, or left by a job
-- that died. The cleanup scheduler queues a job for each.
SELECT DISTINCT app_registration_id FROM expired_client_secret_cleanups
WHERE requested_at IS NOT NULL AND (lease_until IS NULL OR lease_until < now())
  AND requested_at < now() - make_interval(secs => sqlc.arg(settle_secs)::integer);

-- name: HasWaitingExpiredCleanups :one
-- Whether the app registration has a cleanup queued that no job holds.
SELECT EXISTS (
    SELECT 1 FROM expired_client_secret_cleanups
    WHERE app_registration_id = @app_registration_id AND requested_at IS NOT NULL
      AND (lease_until IS NULL OR lease_until < now())
)::boolean;

-- name: ListExpiredCleanupsOf :many
-- The cleanups of an app registration's Expired client secrets that are
-- queued or failed, for its page.
SELECT key_id, (requested_at IS NOT NULL)::boolean AS queued, cleanup_error, failed_at
FROM expired_client_secret_cleanups
WHERE organization_id = @organization_id AND app_registration_id = @app_registration_id
ORDER BY key_id;

-- name: ExpiredCleanupRunning :one
-- Whether a cleanup job holds key_id, or with key_id NULL any of the app
-- registration's client secrets (package expiredcleanup).
SELECT EXISTS (
    SELECT 1 FROM expired_client_secret_cleanups
    WHERE app_registration_id = @app_registration_id
      AND (sqlc.narg(key_id)::uuid IS NULL OR key_id = sqlc.narg(key_id)::uuid)
      AND lease_until > now()
)::boolean;

-- name: DropExpiredCleanups :exec
-- Drops the cleanups of key_id, or with key_id NULL of all the app
-- registration's client secrets, that no job holds: a change has made them
-- no longer Expired client secrets Lookout may delete.
DELETE FROM expired_client_secret_cleanups
WHERE app_registration_id = @app_registration_id
  AND (sqlc.narg(key_id)::uuid IS NULL OR key_id = sqlc.narg(key_id)::uuid)
  AND (lease_until IS NULL OR lease_until <= now());
