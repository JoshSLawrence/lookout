-- Scheduled notification events (package lifecycle documents the rules).
-- Each List query returns the occurrences due as of now that haven't
-- fired, oldest first. An occurrence is due from its due_at until the
-- next thing it warns about happens, and only if due_at is no more than
-- catch_up_secs before Lookout first saw the client secret in the role
-- the event is about, so nothing fires for an offset that passed long
-- before then. The offsets resolve as rotation does, by
-- binding_policy_view, then the built-in one. An offset counts days of 24 hours, whatever the
-- session's time zone.

-- name: ListDueHeadsUps :many
-- Heads-up: a binding's current client secret, from its heads-up offset
-- before it expires until its rotation threshold trips, unless a rotation
-- is already asked for. Not while the binding is paused or broken, since
-- it won't rotate on schedule then. Lookout first saw it as current when
-- it was added.
SELECT b.organization_id, o.name AS organization_name, o.slug AS organization_slug,
    b.app_registration_id, a.display_name AS app_registration_name, a.team_id, a.team_name,
    b.id AS binding_id, b.vault_uri, b.key_vault_secret_name,
    b.extra_recipients,
    c.key_id, s.display_name, s.hint, c.end_at::timestamptz AS end_at,
    e.heads_up_days::integer AS offset_days,
    (c.end_at - make_interval(hours => e.heads_up_days * 24))::timestamptz AS due_at,
    (c.end_at - make_interval(hours => e.threshold_days * 24))::timestamptz AS rotates_at,
    (c.end_at + make_interval(hours => e.grace_period_days * 24))::timestamptz AS deletes_at
FROM rotation_bindings b
JOIN binding_client_secrets c ON c.binding_id = b.id AND c.role = 'current'
JOIN app_registration_view a ON a.id = b.app_registration_id
JOIN organizations o ON o.id = b.organization_id
LEFT JOIN client_secrets s ON s.app_registration_id = c.app_registration_id AND s.key_id = c.key_id
JOIN LATERAL (SELECT
    coalesce(p.heads_up_offset_days, sqlc.arg(builtin_heads_up_days)::integer) AS heads_up_days,
    coalesce(p.rotation_threshold_days, sqlc.arg(builtin_threshold_days)::integer) AS threshold_days,
    coalesce(p.grace_period_days, sqlc.arg(builtin_grace_period_days)::integer) AS grace_period_days
    FROM binding_policy_view p WHERE p.binding_id = b.id
) e ON true
WHERE c.end_at IS NOT NULL
  AND b.paused_at IS NULL AND b.broken_at IS NULL AND b.rotation_requested_at IS NULL
  AND c.end_at <= sqlc.arg(now)::timestamptz + make_interval(hours => e.heads_up_days * 24)
  AND c.end_at > sqlc.arg(now)::timestamptz + make_interval(hours => e.threshold_days * 24)
  AND c.end_at - make_interval(hours => e.heads_up_days * 24) >= c.added_at - make_interval(secs => sqlc.arg(catch_up_secs)::integer)
  AND NOT EXISTS (
      SELECT 1 FROM lifecycle_occurrences f
      WHERE f.app_registration_id = c.app_registration_id AND f.key_id = c.key_id
        AND f.kind = 'heads_up' AND f.offset_days = e.heads_up_days
  )
ORDER BY due_at, c.key_id
LIMIT sqlc.arg(max_rows)::integer;

-- name: ListDueDeletionWarnings :many
-- Deletion warning: a binding's superseded client secret, from its
-- deletion-warning offset before it expires until it expires. Cleanup
-- deletes it once its Grace period has passed since (deletes_at), at once
-- if that's 0. Not once someone has forced its cleanup, nor while the
-- binding is paused or broken, since cleanup waits then. Lookout first saw
-- it as superseded when it was superseded.
SELECT b.organization_id, o.name AS organization_name, o.slug AS organization_slug,
    b.app_registration_id, a.display_name AS app_registration_name, a.team_id, a.team_name,
    b.id AS binding_id, b.vault_uri, b.key_vault_secret_name,
    b.extra_recipients,
    c.key_id, s.display_name, s.hint, c.end_at::timestamptz AS end_at,
    e.deletion_warning_days::integer AS offset_days,
    (c.end_at - make_interval(hours => e.deletion_warning_days * 24))::timestamptz AS due_at,
    (c.end_at + make_interval(hours => e.grace_period_days * 24))::timestamptz AS deletes_at
FROM binding_client_secrets c
JOIN rotation_bindings b ON b.id = c.binding_id
JOIN app_registration_view a ON a.id = b.app_registration_id
JOIN organizations o ON o.id = b.organization_id
LEFT JOIN client_secrets s ON s.app_registration_id = c.app_registration_id AND s.key_id = c.key_id
JOIN LATERAL (SELECT
    coalesce(p.deletion_warning_offset_days, sqlc.arg(builtin_deletion_warning_days)::integer) AS deletion_warning_days,
    coalesce(p.grace_period_days, sqlc.arg(builtin_grace_period_days)::integer) AS grace_period_days
    FROM binding_policy_view p WHERE p.binding_id = b.id
) e ON true
WHERE c.role = 'superseded' AND c.end_at IS NOT NULL AND c.cleanup_requested_at IS NULL
  AND b.paused_at IS NULL AND b.broken_at IS NULL
  AND c.end_at <= sqlc.arg(now)::timestamptz + make_interval(hours => e.deletion_warning_days * 24)
  AND c.end_at > sqlc.arg(now)::timestamptz
  AND c.end_at - make_interval(hours => e.deletion_warning_days * 24) >= c.superseded_at - make_interval(secs => sqlc.arg(catch_up_secs)::integer)
  AND NOT EXISTS (
      SELECT 1 FROM lifecycle_occurrences f
      WHERE f.app_registration_id = c.app_registration_id AND f.key_id = c.key_id
        AND f.kind = 'deletion_warning' AND f.offset_days = e.deletion_warning_days
  )
ORDER BY due_at, c.key_id
LIMIT sqlc.arg(max_rows)::integer;

-- name: ListDueExpiryWarnings :many
-- Expiry warning: an unmanaged client secret, at each of the Organization's
-- Expiry warning offsets, from that offset before it expires until the next
-- smaller offset's warning is due, or it expires. A worker that misses a
-- whole window skips that warning rather than sending several at once.
-- Unmanaged means no binding tracks it as current, superseded or pending.
-- Connections' app registrations are left out: Lookout rotates their
-- client secrets itself and warns about them separately. So are app
-- registrations deleted in Entra. Lookout first saw it when it first
-- synced it, or when its app registration stopped being a connection's,
-- whichever is later.
WITH org_offsets AS (
    SELECT org.id AS organization_id,
        coalesce(d.unmanaged_expiry_warning_offset_days, sqlc.arg(builtin_offsets)::integer[]) AS all_days
    FROM organizations org
    LEFT JOIN organization_defaults d ON d.organization_id = org.id
), windows AS (
    SELECT x.organization_id, o1.days::integer AS days,
        coalesce((SELECT max(o2.days) FROM unnest(x.all_days) AS o2(days) WHERE o2.days < o1.days), 0)::integer AS next_days
    FROM org_offsets x, unnest(x.all_days) AS o1(days)
    WHERE o1.days > 0
)
SELECT a.organization_id, o.name AS organization_name, o.slug AS organization_slug,
    a.id AS app_registration_id, a.display_name AS app_registration_name, a.team_id, a.team_name,
    s.key_id, s.display_name, s.hint, s.end_at::timestamptz AS end_at,
    w.days::integer AS offset_days,
    (s.end_at - make_interval(hours => w.days * 24))::timestamptz AS due_at
FROM client_secrets s
JOIN app_registration_view a ON a.id = s.app_registration_id
JOIN app_registrations ar ON ar.id = s.app_registration_id
JOIN organizations o ON o.id = a.organization_id
JOIN windows w ON w.organization_id = a.organization_id
WHERE s.end_at IS NOT NULL
  AND a.deleted_in_entra_at IS NULL AND NOT a.is_entra_connection AND NOT a.is_mail_connection AND NOT a.is_key_vault_connection
  AND s.end_at <= sqlc.arg(now)::timestamptz + make_interval(hours => w.days * 24)
  AND s.end_at > sqlc.arg(now)::timestamptz + make_interval(hours => w.next_days * 24)
  AND s.end_at - make_interval(hours => w.days * 24) >= greatest(s.first_synced_at, ar.connection_released_at) - make_interval(secs => sqlc.arg(catch_up_secs)::integer)
  AND NOT EXISTS (
      SELECT 1 FROM binding_client_secrets m WHERE m.app_registration_id = s.app_registration_id AND m.key_id = s.key_id
  )
  AND NOT EXISTS (
      SELECT 1 FROM rotation_pending_client_secrets p WHERE p.app_registration_id = s.app_registration_id AND p.key_id = s.key_id
  )
  AND NOT EXISTS (
      SELECT 1 FROM lifecycle_occurrences f
      WHERE f.app_registration_id = s.app_registration_id AND f.key_id = s.key_id
        AND f.kind = 'expiry_warning' AND f.offset_days = w.days
  )
ORDER BY due_at, s.key_id
LIMIT sqlc.arg(max_rows)::integer;

-- name: ListDueExpired :many
-- Expired: an unmanaged client secret, once it has expired, as for
-- ListDueExpiryWarnings. Its offset is 0.
SELECT a.organization_id, o.name AS organization_name, o.slug AS organization_slug,
    a.id AS app_registration_id, a.display_name AS app_registration_name, a.team_id, a.team_name,
    s.key_id, s.display_name, s.hint, s.end_at::timestamptz AS end_at
FROM client_secrets s
JOIN app_registration_view a ON a.id = s.app_registration_id
JOIN app_registrations ar ON ar.id = s.app_registration_id
JOIN organizations o ON o.id = a.organization_id
WHERE s.end_at IS NOT NULL
  AND a.deleted_in_entra_at IS NULL AND NOT a.is_entra_connection AND NOT a.is_mail_connection AND NOT a.is_key_vault_connection
  AND s.end_at <= sqlc.arg(now)::timestamptz
  AND s.end_at >= greatest(s.first_synced_at, ar.connection_released_at) - make_interval(secs => sqlc.arg(catch_up_secs)::integer)
  AND NOT EXISTS (
      SELECT 1 FROM binding_client_secrets m WHERE m.app_registration_id = s.app_registration_id AND m.key_id = s.key_id
  )
  AND NOT EXISTS (
      SELECT 1 FROM rotation_pending_client_secrets p WHERE p.app_registration_id = s.app_registration_id AND p.key_id = s.key_id
  )
  AND NOT EXISTS (
      SELECT 1 FROM lifecycle_occurrences f
      WHERE f.app_registration_id = s.app_registration_id AND f.key_id = s.key_id
        AND f.kind = 'expired' AND f.offset_days = 0
  )
ORDER BY s.end_at, s.key_id
LIMIT sqlc.arg(max_rows)::integer;

-- name: GetClientSecretExpiryNotice :one
-- Whether Lookout still warns about an unmanaged client secret's expiry,
-- as an Expiry warning or Expired fires, and, if it's exempt, the
-- exemption in force on it: its own, or else its app registration's. No
-- row means it's gone from the mirror.
SELECT v.exempt::boolean AS exempt, v.expiry_warnings::boolean AS expiry_warnings,
    -- Empty, and now, for one that isn't exempt.
    coalesce(x.reason, '')::text AS reason, coalesce(x.created_at, now())::timestamptz AS set_at
FROM client_secret_view v
LEFT JOIN LATERAL (
    SELECT e.reason, e.created_at FROM exemptions e
    WHERE e.app_registration_id = v.app_registration_id AND (e.key_id = v.key_id OR e.key_id IS NULL)
    ORDER BY e.key_id NULLS LAST
    LIMIT 1
) x ON v.exempt
WHERE v.app_registration_id = @app_registration_id AND v.key_id = @key_id;

-- name: LockBindingForEvent :one
-- Locks a binding against rotation and cleanup, which lock it to change
-- it, for the rest of the transaction. Read what it says only after this,
-- in a later statement, which sees what they committed while it waited.
SELECT id FROM rotation_bindings WHERE id = @binding_id FOR SHARE;

-- name: GetBindingClientSecretRole :one
-- The role a binding gives a client secret if a Heads-up or Deletion
-- warning about it is still due: the binding isn't paused or broken, no
-- rotation is asked for (for its current client secret) and no cleanup is
-- forced (for a superseded one). No row means it isn't.
SELECT c.role
FROM rotation_bindings b
JOIN binding_client_secrets c ON c.binding_id = b.id
WHERE b.id = @binding_id AND c.key_id = @key_id
  AND b.paused_at IS NULL AND b.broken_at IS NULL
  AND (c.role <> 'current' OR b.rotation_requested_at IS NULL)
  AND c.cleanup_requested_at IS NULL;

-- name: ClaimLifecycleOccurrence :execrows
-- Records that an occurrence fires, unless it already has: the primary key
-- refuses a second, and a concurrent insert waits for the first to commit
-- or roll back. 0 rows means it has already fired.
INSERT INTO lifecycle_occurrences (organization_id, app_registration_id, key_id, kind, offset_days, due_at)
VALUES (@organization_id, @app_registration_id, @key_id, @kind, @offset_days, @due_at)
ON CONFLICT DO NOTHING;

-- name: SetLifecycleOccurrenceEvent :exec
UPDATE lifecycle_occurrences SET event_id = @event_id
WHERE app_registration_id = @app_registration_id AND key_id = @key_id AND kind = @kind AND offset_days = @offset_days;

-- name: DeleteStaleLifecycleOccurrences :execrows
-- Deletes the occurrences of client secrets Lookout no longer mirrors that
-- were due before a time. One Lookout mirrors again later counts as seen
-- afresh, and the catch-up rule skips offsets that passed long before.
DELETE FROM lifecycle_occurrences f
WHERE f.due_at < sqlc.arg(before)::timestamptz
  AND NOT EXISTS (
      SELECT 1 FROM client_secrets s WHERE s.app_registration_id = f.app_registration_id AND s.key_id = f.key_id
  );
