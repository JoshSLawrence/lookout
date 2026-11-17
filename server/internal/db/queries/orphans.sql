-- Orphaned client secrets and the Organization's Orphan handling.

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
-- Forgets an orphaned client secret Lookout deleted from Entra.
DELETE FROM orphaned_client_secrets WHERE app_registration_id = @app_registration_id AND key_id = @key_id;

-- name: ListOrphanKeyIDs :many
-- The key IDs of the app registration's client secrets Lookout has found
-- orphaned and left in Entra.
SELECT key_id FROM orphaned_client_secrets WHERE app_registration_id = @app_registration_id;

-- name: ForgetOrphansGoneFromEntra :exec
-- Forgets the app registration's orphaned client secrets that a live read
-- of it no longer lists (keep). One found at or after found_before is kept:
-- the read may lag the one that found it.
DELETE FROM orphaned_client_secrets
WHERE app_registration_id = @app_registration_id
  AND NOT (key_id = ANY (@keep::uuid[]))
  AND found_at < @found_before;

-- name: ListOrphanSweepTargets :many
-- What an orphan sweep needs to know of each of these app registrations:
-- its Organization, and that Organization's Orphan handling; who hears of
-- an orphan on it; whether Lookout may write to it; the key IDs Lookout
-- tracks on it; and, for a connection's app registration, whether each of
-- its connections' self-rotations knows which client secret is the stored
-- one. A connection's whose self-rotation doesn't know isn't swept: its
-- stored client secret would look untracked. A rotation's new client
-- secret is tracked as pending within moments, long before the sweep
-- counts it old enough.
-- bound_since is when its first Rotation binding still there was created,
-- or the epoch if it has none: a client secret that started before it
-- can't be one of their rotations'.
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
            OR (r.connection = 'mail' AND apps.mail_app))
)
SELECT apps.id, apps.organization_id, apps.entra_tenant_id, apps.object_id, apps.app_id, apps.display_name,
    apps.team_id, apps.team_name, apps.write_access,
    o.name AS organization_name, o.slug AS organization_slug, o.orphan_handling,
    (apps.is_entra_connection OR apps.mail_app)::boolean AS connection,
    ((apps.is_entra_connection::integer + apps.mail_app::integer) = (
        SELECT count(*) FROM self_rotations r
        WHERE r.app_registration_id = apps.id AND r.expiry_status = 'known' AND r.key_id IS NOT NULL
    ))::boolean AS self_rotation_settled,
    coalesce((SELECT min(b.created_at) FROM rotation_bindings b WHERE b.app_registration_id = apps.id), 'epoch')::timestamptz AS bound_since,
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
