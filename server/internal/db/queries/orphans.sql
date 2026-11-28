-- Orphaned client secrets, the addPassword attempts that tell Lookout which
-- client secrets it created, and the Organization's Orphan handling.

-- name: GetOrphanHandling :one
SELECT orphan_handling FROM organizations WHERE id = @organization_id;

-- name: SetOrphanHandling :exec
UPDATE organizations SET orphan_handling = @orphan_handling WHERE id = @organization_id;

-- name: RecordOrphan :exec
-- Records an orphaned client secret Lookout found and left in Entra, unless
-- it's recorded already.
INSERT INTO orphaned_client_secrets (app_registration_id, organization_id, key_id, display_name, end_at)
VALUES (@app_registration_id, @organization_id, @key_id, @display_name, @end_at)
ON CONFLICT (app_registration_id, key_id) DO NOTHING;

-- name: MarkOrphanReported :execrows
-- Records that the orphaned client secret's Recipients were emailed about
-- it. It changes nothing, and so returns 0, if they already were: they
-- hear of each one once.
UPDATE orphaned_client_secrets SET reported_at = now()
WHERE app_registration_id = @app_registration_id AND key_id = @key_id AND reported_at IS NULL;

-- name: ForgetOrphan :exec
-- Forgets an orphaned client secret Lookout deleted from Entra, or found
-- gone.
DELETE FROM orphaned_client_secrets WHERE app_registration_id = @app_registration_id AND key_id = @key_id;

-- name: ForgetOrphansGoneFromEntra :exec
-- Forgets the app registration's orphaned client secrets that a live read
-- of it no longer lists (keep). One found at or after found_before is kept:
-- the read may lag the one that found it.
DELETE FROM orphaned_client_secrets
WHERE app_registration_id = @app_registration_id
  AND NOT (key_id = ANY (@keep::uuid[]))
  AND found_at < @found_before;

-- name: RecordAttempt :one
-- Records an addPassword this deployment is about to make, just before it
-- calls Graph. id is the one its display name ends with.
INSERT INTO client_secret_attempts (id, app_registration_id, organization_id, display_name, end_at)
VALUES (@id, @app_registration_id, @organization_id, @display_name, @end_at)
RETURNING *;

-- name: FindAttempt :one
-- The latest attempt on the app registration with this display name and
-- expiry, as a rotation's lease recorded them.
SELECT * FROM client_secret_attempts
WHERE app_registration_id = @app_registration_id AND display_name = @display_name AND end_at = @end_at
ORDER BY created_at DESC
LIMIT 1;

-- name: ResolveAttempt :execrows
-- Resolves an attempt: the client secret it created, key_id, is tracked, or
-- deleted, or it surely created none (key_id NULL). Call it in the
-- transaction that tracks the client secret. It changes nothing, and so
-- returns 0, if the attempt resolved already, such as by a sweep that
-- claimed its client secret as an orphan.
UPDATE client_secret_attempts SET resolved_at = now(), key_id = coalesce(sqlc.narg(key_id)::uuid, key_id)
WHERE id = @id AND resolved_at IS NULL;

-- name: LockAttempt :one
-- Locks an attempt while a sweep decides about the orphan it left.
SELECT * FROM client_secret_attempts WHERE id = @id FOR UPDATE;

-- name: MarkAttemptOrphan :exec
-- Records which client secret is the orphan an unresolved attempt left.
UPDATE client_secret_attempts SET key_id = @key_id WHERE id = @id AND resolved_at IS NULL;

-- name: ReopenAttempt :execrows
-- Undoes a sweep's claim on an attempt, keeping the orphan it found, when
-- Entra didn't delete it: the next cleanup run tries again. No row means the
-- attempt is gone: its app registration was removed, or it was purged.
UPDATE client_secret_attempts SET resolved_at = NULL, key_id = @key_id WHERE id = @id;

-- name: ListAttemptKeys :many
-- The client secrets the app registration's attempts created, as far as
-- Lookout knows: those it tracked or deleted, and the orphans it found.
SELECT id, key_id::uuid AS key_id FROM client_secret_attempts
WHERE app_registration_id = @app_registration_id AND key_id IS NOT NULL;

-- name: ListUnresolvedAttempts :many
-- The attempts on the Entra tenant's app registrations, not deleted in
-- Entra, that never resolved and were made more than min_age_secs ago, by
-- the database's clock, which made them: those an orphan sweep looks for
-- the client secret of. Oldest first.
SELECT x.*, a.object_id
FROM client_secret_attempts x
JOIN app_registrations a ON a.id = x.app_registration_id
WHERE a.entra_tenant_id = @entra_tenant_id AND a.deleted_in_entra_at IS NULL
  AND x.resolved_at IS NULL AND x.created_at < now() - make_interval(secs => sqlc.arg(min_age_secs)::integer)
ORDER BY x.app_registration_id, x.created_at, x.id;

-- name: MarkAttemptAmbiguous :execrows
-- Records that several client secrets have the attempt's display name, so
-- Lookout can't tell which it created and acts on none. It returns 0 if it
-- was recorded already.
UPDATE client_secret_attempts SET ambiguous_at = now() WHERE id = @id AND ambiguous_at IS NULL;

-- name: ResolveAttemptsGoneFromEntra :exec
-- Resolves the app registration's unresolved attempts whose orphan a live
-- read no longer lists (keep): it's gone from Entra.
UPDATE client_secret_attempts SET resolved_at = now()
WHERE app_registration_id = @app_registration_id AND resolved_at IS NULL
  AND key_id IS NOT NULL AND NOT (key_id = ANY (@keep::uuid[]));

-- name: PurgeAttempts :execrows
-- Deletes attempts once every attempt of the same app registration and
-- display name is older than made_before, so an unresolved one never
-- outlives a resolved one that would tell its client secret apart. One
-- whose orphan is still recorded is kept, with the rest of its kind.
DELETE FROM client_secret_attempts x
WHERE x.created_at < @made_before
  AND NOT EXISTS (
      SELECT 1 FROM client_secret_attempts y
      WHERE y.app_registration_id = x.app_registration_id AND y.display_name = x.display_name
        AND (y.created_at >= @made_before
            OR (y.resolved_at IS NULL AND EXISTS (
                SELECT 1 FROM orphaned_client_secrets o
                WHERE o.app_registration_id = y.app_registration_id AND o.key_id = y.key_id))));

-- name: ListOrphanSweepTargets :many
-- What an orphan sweep needs to know of each of these app registrations:
-- its Organization, and that Organization's Orphan handling; who hears of
-- an orphan on it; whether Lookout may write to it; and the key IDs Lookout
-- tracks on it, as a Rotation binding's current, superseded or pending
-- client secret, or a connection's stored, pending or superseded one.
WITH apps AS (
    SELECT a.*,
        EXISTS (
            SELECT 1 FROM mail_connections mc
            WHERE mc.organization_id = a.organization_id AND mc.tenant_id = a.entra_tenant_id AND mc.client_id = a.app_id
        ) AS mail_app
    FROM app_registration_view a
    WHERE a.id = ANY (@app_registration_ids::uuid[])
), self_rotations AS (
    SELECT apps.id AS app_registration_id, r.*
    FROM apps
    JOIN connection_self_rotations r ON r.organization_id = apps.organization_id
        AND ((r.connection = 'entra' AND apps.is_entra_connection AND r.entra_tenant_id = apps.entra_tenant_id)
            OR (r.connection = 'mail' AND apps.mail_app)
            OR (r.connection = 'key_vault' AND EXISTS (
                SELECT 1 FROM key_vault_connections k
                WHERE k.id = r.key_vault_connection_id AND k.tenant_id = apps.entra_tenant_id AND k.client_id = apps.app_id)))
)
SELECT apps.id, apps.organization_id, apps.entra_tenant_id, apps.object_id, apps.app_id, apps.display_name,
    apps.team_id, apps.team_name, apps.write_access,
    o.name AS organization_name, o.slug AS organization_slug, o.orphan_handling,
    (apps.is_entra_connection OR apps.mail_app OR apps.is_key_vault_connection)::boolean AS connection,
    ARRAY(
        SELECT DISTINCT r FROM rotation_bindings b, unnest(b.extra_recipients) r
        WHERE b.app_registration_id = apps.id ORDER BY r
    )::text[] AS extra_recipients,
    ARRAY(
        SELECT m.key_id FROM binding_client_secrets m WHERE m.app_registration_id = apps.id
        UNION SELECT p.key_id FROM rotation_pending_client_secrets p WHERE p.app_registration_id = apps.id
        UNION SELECT x.key_id FROM connection_superseded_client_secrets x
            WHERE x.entra_tenant_id = apps.entra_tenant_id AND x.object_id = apps.object_id
        UNION SELECT r.key_id FROM self_rotations r WHERE r.app_registration_id = apps.id AND r.key_id IS NOT NULL
        UNION SELECT r.pending_key_id FROM self_rotations r WHERE r.app_registration_id = apps.id AND r.pending_key_id IS NOT NULL
    )::uuid[] AS tracked
FROM apps
JOIN organizations o ON o.id = apps.organization_id
ORDER BY apps.id;
