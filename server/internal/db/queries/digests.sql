-- Team digests and Organization digests (package digest documents the
-- rules). Every query is scoped to one Organization, and those that take a
-- team_id to that Team's claimed app registrations when it isn't NULL.

-- name: GetOrganizationTimeZone :one
SELECT time_zone FROM organizations WHERE id = @organization_id;

-- name: SetOrganizationTimeZone :exec
-- Changes the Organization's time zone, which moves the send times of its
-- Team digests and the extra addresses' schedule from changed_at
-- (ListTeamDigestTargets).
UPDATE organizations SET time_zone = @time_zone, time_zone_changed_at = @changed_at WHERE id = @organization_id;

-- name: GetTeamDigestSettings :one
-- A Team's Team digest settings, or the defaults for a Team that has never
-- saved any: weekly, Monday (1) at 08:00 (480), with the 1st as its day of
-- the month, enabled since the Team was created. saved says which.
SELECT t.id AS team_id, t.organization_id,
    coalesce(s.cadence, 'weekly')::text AS cadence,
    coalesce(s.send_minute, 480)::integer AS send_minute,
    coalesce(s.weekday, 1)::integer AS weekday,
    coalesce(s.month_day, 1)::integer AS month_day,
    coalesce(s.enabled_at, t.created_at)::timestamptz AS enabled_at,
    (s.team_id IS NOT NULL)::boolean AS saved
FROM teams t
LEFT JOIN team_digest_settings s ON s.team_id = t.id
WHERE t.organization_id = @organization_id AND t.id = @team_id;

-- name: UpsertTeamDigestSettings :exec
-- schedule_changed_at is when the change moved the digest's send times
-- (digest.scheduleChangedAt), or NULL if it didn't. It never moves back:
-- greatest keeps the later of it and the last time they moved, and
-- ignores a NULL.
INSERT INTO team_digest_settings (team_id, organization_id, cadence, send_minute, weekday, month_day, enabled_at, updated_by,
    schedule_changed_at)
VALUES (@team_id, @organization_id, @cadence, @send_minute, @weekday, @month_day, @enabled_at, @updated_by,
    sqlc.narg(schedule_changed_at))
ON CONFLICT (team_id) DO UPDATE SET
    cadence = EXCLUDED.cadence,
    send_minute = EXCLUDED.send_minute,
    weekday = EXCLUDED.weekday,
    month_day = EXCLUDED.month_day,
    enabled_at = EXCLUDED.enabled_at,
    updated_by = EXCLUDED.updated_by,
    updated_at = now(),
    schedule_changed_at = greatest(EXCLUDED.schedule_changed_at, team_digest_settings.schedule_changed_at);

-- name: GetOrganizationDigestSettings :one
-- An Organization member's Organization digest settings. No row means the
-- member hasn't opted in.
SELECT * FROM organization_digest_settings WHERE organization_id = @organization_id AND account_id = @account_id;

-- name: UpsertOrganizationDigestSettings :exec
-- schedule_changed_at as for UpsertTeamDigestSettings.
INSERT INTO organization_digest_settings (organization_id, account_id, cadence, send_minute, weekday, month_day, time_zone, enabled_at,
    schedule_changed_at)
VALUES (@organization_id, @account_id, @cadence, @send_minute, @weekday, @month_day, @time_zone, @enabled_at,
    sqlc.narg(schedule_changed_at))
ON CONFLICT (organization_id, account_id) DO UPDATE SET
    cadence = EXCLUDED.cadence,
    send_minute = EXCLUDED.send_minute,
    weekday = EXCLUDED.weekday,
    month_day = EXCLUDED.month_day,
    time_zone = EXCLUDED.time_zone,
    enabled_at = EXCLUDED.enabled_at,
    updated_at = now(),
    schedule_changed_at = greatest(EXCLUDED.schedule_changed_at, organization_digest_settings.schedule_changed_at);

-- name: ListTeamDigestTargets :many
-- Every Team whose Team digest is on, with its settings, its Organization's
-- time zone, and when its next period starts: at the end of its last one,
-- or when the digest was enabled, whichever is later. (greatest ignores
-- the NULL of a Team that has had no period yet.) schedule_changed_at is
-- when its send times last moved, by a change to its settings or to the
-- Organization's time zone, or the epoch if they never have.
SELECT t.id AS team_id, t.name AS team_name, t.organization_id, o.name AS organization_name, o.slug AS organization_slug,
    o.time_zone,
    coalesce(s.cadence, 'weekly')::text AS cadence,
    coalesce(s.send_minute, 480)::integer AS send_minute,
    coalesce(s.weekday, 1)::integer AS weekday,
    coalesce(s.month_day, 1)::integer AS month_day,
    greatest(coalesce(s.enabled_at, t.created_at),
        (SELECT max(r.period_end) FROM digest_runs r WHERE r.team_id = t.id))::timestamptz AS period_start,
    coalesce(greatest(s.schedule_changed_at, o.time_zone_changed_at), 'epoch')::timestamptz AS schedule_changed_at
FROM teams t
JOIN organizations o ON o.id = t.organization_id
LEFT JOIN team_digest_settings s ON s.team_id = t.id
WHERE coalesce(s.cadence, 'weekly') <> 'off'
ORDER BY t.id;

-- name: ListOrganizationDigestTargets :many
-- Every Organization member who has opted in to the Organization digest and
-- has an address to send it to: the Account's email, or its UPN. Its next
-- period starts as for ListTeamDigestTargets. role is the member's
-- Organization role, which decides where the digest's links can point.
-- schedule_changed_at is when its send times last moved, by a change to
-- its settings, its time zone included, or the epoch if they never have.
SELECT s.organization_id, s.account_id, o.name AS organization_name, o.slug AS organization_slug,
    coalesce(a.email, a.upn)::text AS address, m.role,
    s.cadence, s.send_minute, s.weekday, s.month_day, s.time_zone,
    greatest(s.enabled_at, (SELECT max(r.period_end) FROM digest_runs r
        WHERE r.organization_id = s.organization_id AND r.account_id = s.account_id))::timestamptz AS period_start,
    coalesce(s.schedule_changed_at, 'epoch')::timestamptz AS schedule_changed_at
FROM organization_digest_settings s
JOIN organizations o ON o.id = s.organization_id
JOIN accounts a ON a.id = s.account_id
JOIN organization_members m ON m.organization_id = s.organization_id AND m.account_id = s.account_id
WHERE s.cadence <> 'off' AND coalesce(a.email, a.upn) IS NOT NULL
ORDER BY s.organization_id, s.account_id;

-- name: GetTeamDigestTarget :one
-- One of the Organization's Teams' Team digest, as ListTeamDigestTargets
-- lists it, whether it's on or off, for sending it on demand.
SELECT t.id AS team_id, t.name AS team_name, t.organization_id, o.name AS organization_name, o.slug AS organization_slug,
    o.time_zone,
    coalesce(s.cadence, 'weekly')::text AS cadence,
    coalesce(s.send_minute, 480)::integer AS send_minute,
    coalesce(s.weekday, 1)::integer AS weekday,
    coalesce(s.month_day, 1)::integer AS month_day,
    greatest(coalesce(s.enabled_at, t.created_at),
        (SELECT max(r.period_end) FROM digest_runs r WHERE r.team_id = t.id))::timestamptz AS period_start
FROM teams t
JOIN organizations o ON o.id = t.organization_id
LEFT JOIN team_digest_settings s ON s.team_id = t.id
WHERE t.organization_id = @organization_id AND t.id = @team_id;

-- name: CountTeamDigestRecipients :one
-- Who a Team's Team digest goes to, as the Deliverer resolves them:
-- members, its Team members with an address, as ListTeamMemberRecipients
-- resolves them; members_receiving, those of them who haven't opted out of
-- it (ListTeamEmailOptOuts); and extra_addresses, its extra addresses with
-- the Team digest on (ListTeamExtraAddressRecipients) in one of the
-- Organization's Allowed domains, exactly as notify.AllowedDomains matches
-- them as the Deliverer sends: the part of the address after its last @ is
-- printable ASCII, and, in address_key, one of extra_address_domains, or
-- any domain is allowed. An extra
-- address that is a Team member's own isn't counted again.
SELECT
    (SELECT count(*) FROM team_members m JOIN accounts a ON a.id = m.account_id
        WHERE m.organization_id = @organization_id AND m.team_id = @team_id
          AND coalesce(a.email, a.upn) IS NOT NULL)::integer AS members,
    (SELECT count(*) FROM team_members m JOIN accounts a ON a.id = m.account_id
        WHERE m.organization_id = @organization_id AND m.team_id = @team_id
          AND coalesce(a.email, a.upn) IS NOT NULL
          AND NOT EXISTS (SELECT 1 FROM team_email_opt_outs o
              WHERE o.team_id = m.team_id AND o.account_id = m.account_id AND o.email_group = 'digest'))::integer AS members_receiving,
    (SELECT count(*) FROM team_extra_addresses x
        JOIN organizations o ON o.id = x.organization_id
        WHERE x.organization_id = @organization_id AND x.team_id = @team_id AND x.receives_digest
          AND substring(x.address FROM '[^@]*$') ~ '^[!-~]+$'
          AND (o.extra_address_any_domain OR substring(x.address_key FROM '[^@]*$') = ANY (o.extra_address_domains))
          AND NOT EXISTS (SELECT 1 FROM team_members m JOIN accounts a ON a.id = m.account_id
              WHERE m.team_id = x.team_id AND x.address_key IN (lower(btrim(a.email)), lower(btrim(a.upn)))))::integer AS extra_addresses;

-- name: GetOrganizationDigestTarget :one
-- An Organization member's Organization digest, as
-- ListOrganizationDigestTargets lists it, whether they've opted in or not,
-- for sending it to them on demand. Until they opt in, it's off, in the
-- Organization's time zone, and its period has no start: the epoch.
-- address is NULL for an Account with neither an email nor a UPN.
SELECT m.organization_id, m.account_id, o.name AS organization_name, o.slug AS organization_slug,
    coalesce(a.email, a.upn) AS address, m.role,
    coalesce(s.cadence, 'off')::text AS cadence,
    coalesce(s.send_minute, 480)::integer AS send_minute,
    coalesce(s.weekday, 1)::integer AS weekday,
    coalesce(s.month_day, 1)::integer AS month_day,
    coalesce(s.time_zone, o.time_zone)::text AS time_zone,
    coalesce(greatest(s.enabled_at, (SELECT max(r.period_end) FROM digest_runs r
        WHERE r.organization_id = m.organization_id AND r.account_id = m.account_id)), 'epoch')::timestamptz AS period_start
FROM organization_members m
JOIN organizations o ON o.id = m.organization_id
JOIN accounts a ON a.id = m.account_id
LEFT JOIN organization_digest_settings s ON s.organization_id = m.organization_id AND s.account_id = m.account_id
WHERE m.organization_id = @organization_id AND m.account_id = @account_id;

-- name: ListOrganizationDigestRecipients :many
-- ListOrganizationDigestTargets in one Organization: everyone who receives
-- its Organization digest, for sending it to all of them on demand.
SELECT s.organization_id, s.account_id, o.name AS organization_name, o.slug AS organization_slug,
    coalesce(a.email, a.upn)::text AS address, m.role,
    s.cadence, s.send_minute, s.weekday, s.month_day, s.time_zone,
    greatest(s.enabled_at, (SELECT max(r.period_end) FROM digest_runs r
        WHERE r.organization_id = s.organization_id AND r.account_id = s.account_id))::timestamptz AS period_start
FROM organization_digest_settings s
JOIN organizations o ON o.id = s.organization_id
JOIN accounts a ON a.id = s.account_id
JOIN organization_members m ON m.organization_id = s.organization_id AND m.account_id = s.account_id
WHERE s.organization_id = @organization_id AND s.cadence <> 'off' AND coalesce(a.email, a.upn) IS NOT NULL
ORDER BY s.account_id;

-- name: CountOrganizationDigestRecipients :one
-- How many people receive the Organization's Organization digest, as
-- ListOrganizationDigestRecipients lists them.
SELECT count(*)::integer
FROM organization_digest_settings s
JOIN accounts a ON a.id = s.account_id
JOIN organization_members m ON m.organization_id = s.organization_id AND m.account_id = s.account_id
WHERE s.organization_id = @organization_id AND s.cadence <> 'off' AND coalesce(a.email, a.upn) IS NOT NULL;

-- name: GetRecentDigestSends :one
-- The digests sent on demand recently, as the audit log records them: how
-- many the Account sent in the Organization in the last window_secs
-- seconds, of any digest and to anyone, and how many anyone sent of one
-- digest (action, target_type and target_id) to all its recipients. Each
-- comes with how many whole seconds until the oldest of them leaves the
-- window. The caller holds the Organization's lock, so the counts hold
-- until it records its own.
WITH mine AS (
    SELECT e.created_at FROM audit_entries e
    WHERE e.organization_id = sqlc.arg(organization_id)::uuid AND e.action = ANY(sqlc.arg(actions)::text[])
      AND e.actor_account_id = sqlc.arg(account_id)::uuid
      AND e.created_at > now() - make_interval(secs => sqlc.arg(window_secs)::integer)
), everyones AS (
    SELECT e.created_at FROM audit_entries e
    WHERE e.organization_id = sqlc.arg(organization_id)::uuid AND e.action = sqlc.arg(action)::text
      AND e.target_type = sqlc.arg(target_type)::text AND e.target_id = sqlc.arg(target_id)::text
      AND e.details->>'to' = 'recipients'
      AND e.created_at > now() - make_interval(secs => sqlc.arg(window_secs)::integer)
)
SELECT
    (SELECT count(*) FROM mine)::integer AS by_account,
    greatest(ceil(extract(epoch FROM coalesce((SELECT min(created_at) FROM mine), now())
        + make_interval(secs => sqlc.arg(window_secs)::integer) - now())), 1)::integer AS account_retry_after_seconds,
    (SELECT count(*) FROM everyones)::integer AS to_recipients,
    greatest(ceil(extract(epoch FROM coalesce((SELECT min(created_at) FROM everyones), now())
        + make_interval(secs => sqlc.arg(window_secs)::integer) - now())), 1)::integer AS digest_retry_after_seconds;

-- name: GetAccountAddress :one
-- Where Lookout emails an Account: its email, or its UPN if it has none.
-- NULL if it has neither.
SELECT coalesce(email, upn) AS address FROM accounts WHERE id = @id;

-- name: ClaimTeamDigestRun :one
-- Records a Team's digest period, unless it already has been: the unique
-- index refuses a second, and a concurrent insert waits for the first to
-- commit or roll back. No row means it has already run.
INSERT INTO digest_runs (organization_id, team_id, period_start, period_end, next_at, status)
VALUES (@organization_id, @team_id, @period_start, @period_end, @next_at, 'empty')
ON CONFLICT (team_id, period_end) WHERE team_id IS NOT NULL DO NOTHING
RETURNING id;

-- name: ClaimOrganizationDigestRun :one
-- ClaimTeamDigestRun for an Organization member's Organization digest.
INSERT INTO digest_runs (organization_id, account_id, period_start, period_end, next_at, status)
VALUES (@organization_id, @account_id, @period_start, @period_end, @next_at, 'empty')
ON CONFLICT (organization_id, account_id, period_end) WHERE account_id IS NOT NULL DO NOTHING
RETURNING id;

-- name: MarkDigestRunSent :exec
UPDATE digest_runs SET status = 'sent', event_id = @event_id WHERE id = @id;

-- name: DeleteOldDigestRuns :execrows
-- Deletes the digest periods that ended before a time, except each
-- target's last one, which the next period starts from: a Team's, a
-- member's, or one version's of the extra addresses' Organization digest.
DELETE FROM digest_runs r
WHERE r.period_end < sqlc.arg(before)::timestamptz
  AND EXISTS (
      SELECT 1 FROM digest_runs n
      WHERE n.organization_id = r.organization_id
        AND n.team_id IS NOT DISTINCT FROM r.team_id
        AND n.account_id IS NOT DISTINCT FROM r.account_id
        AND n.extra_version IS NOT DISTINCT FROM r.extra_version
        AND n.period_end > r.period_end
  );

-- name: ListDigestEvents :many
-- The Organization's notification events of the given kinds recorded in a
-- period, oldest first, with the app registration each is about and the
-- Team that claimed it when it happened. With a scope_team_id, only those
-- about app registrations that Team claimed then.
SELECT id, kind, data, created_at, app_registration_id, app_registration_name, team_id FROM notification_events
WHERE organization_id = @organization_id
  AND kind = ANY(sqlc.arg(kinds)::text[])
  AND created_at >= sqlc.arg(since)::timestamptz AND created_at < sqlc.arg(until)::timestamptz
  AND (sqlc.narg(scope_team_id)::uuid IS NULL OR team_id = sqlc.narg(scope_team_id)::uuid)
ORDER BY created_at, id;

-- name: ListUpcomingRotations :many
-- The Rotation bindings whose current client secret crosses its rotation
-- threshold by a time (until, inclusive, as for ListUpcomingExpiries),
-- soonest first, up to max_rows, with how many there are in all and the
-- latest expiry among them. Not paused or Broken
-- bindings, which don't rotate on schedule. The threshold resolves as
-- rotation does.
SELECT b.app_registration_id, a.display_name AS app_registration_name, a.team_name,
    b.vault_uri, b.key_vault_secret_name,
    c.key_id, s.display_name, c.end_at::timestamptz AS end_at,
    (c.end_at - make_interval(hours => e.threshold_days * 24))::timestamptz AS due_at,
    count(*) OVER ()::integer AS total,
    max(c.end_at) OVER ()::timestamptz AS latest_end_at
FROM rotation_bindings b
JOIN binding_client_secrets c ON c.binding_id = b.id AND c.role = 'current'
JOIN app_registration_view a ON a.id = b.app_registration_id
LEFT JOIN client_secrets s ON s.app_registration_id = c.app_registration_id AND s.key_id = c.key_id
JOIN LATERAL (SELECT
    coalesce(p.rotation_threshold_days, sqlc.arg(builtin_threshold_days)::integer) AS threshold_days
    FROM binding_policy_view p WHERE p.binding_id = b.id
) e ON true
WHERE b.organization_id = @organization_id AND a.organization_id = @organization_id
  AND (sqlc.narg(team_id)::uuid IS NULL OR a.team_id = sqlc.narg(team_id)::uuid)
  AND c.end_at IS NOT NULL AND b.paused_at IS NULL AND b.broken_at IS NULL
  AND c.end_at - make_interval(hours => e.threshold_days * 24) <= sqlc.arg(until)::timestamptz
ORDER BY due_at, c.key_id
LIMIT sqlc.arg(max_rows)::integer;

-- name: ListUpcomingCleanups :many
-- The superseded client secrets whose Grace period has passed by a time
-- (until, inclusive), so cleanup deletes them, soonest first, as for
-- ListUpcomingRotations. Not those of paused or Broken bindings, whose
-- cleanups wait.
SELECT b.app_registration_id, a.display_name AS app_registration_name, a.team_name,
    b.vault_uri, b.key_vault_secret_name,
    c.key_id, s.display_name, c.end_at::timestamptz AS end_at,
    (c.end_at + make_interval(hours => e.grace_period_days * 24))::timestamptz AS cleanup_at,
    count(*) OVER ()::integer AS total,
    max(c.end_at) OVER ()::timestamptz AS latest_end_at
FROM binding_client_secrets c
JOIN rotation_bindings b ON b.id = c.binding_id
JOIN app_registration_view a ON a.id = b.app_registration_id
LEFT JOIN client_secrets s ON s.app_registration_id = c.app_registration_id AND s.key_id = c.key_id
JOIN LATERAL (SELECT
    coalesce(p.grace_period_days, sqlc.arg(builtin_grace_period_days)::integer) AS grace_period_days
    FROM binding_policy_view p WHERE p.binding_id = b.id
) e ON true
WHERE b.organization_id = @organization_id AND a.organization_id = @organization_id
  AND (sqlc.narg(team_id)::uuid IS NULL OR a.team_id = sqlc.narg(team_id)::uuid)
  AND c.role = 'superseded' AND c.end_at IS NOT NULL
  AND b.paused_at IS NULL AND b.broken_at IS NULL
  AND c.end_at + make_interval(hours => e.grace_period_days * 24) <= sqlc.arg(until)::timestamptz
ORDER BY cleanup_at, c.key_id
LIMIT sqlc.arg(max_rows)::integer;

-- name: ListUpcomingExpiries :many
-- The unmanaged client secrets that haven't expired by now but will by a
-- time, soonest first, as for ListUpcomingRotations: those
-- attention_client_secret_view defines, which ListDigestAttention and
-- GetAppRegistrationSummary count as expiring too.
SELECT s.app_registration_id, s.app_registration_name, s.team_name,
    s.key_id, s.display_name, s.end_at::timestamptz AS end_at,
    count(*) OVER ()::integer AS total,
    max(s.end_at) OVER ()::timestamptz AS latest_end_at
FROM attention_client_secret_view s
WHERE s.organization_id = @organization_id
  AND (sqlc.narg(team_id)::uuid IS NULL OR s.team_id = sqlc.narg(team_id)::uuid)
  AND s.end_at > sqlc.arg(now)::timestamptz AND s.end_at <= sqlc.arg(until)::timestamptz
ORDER BY s.end_at, s.key_id
LIMIT sqlc.arg(max_rows)::integer;

-- name: ListDigestAttention :many
-- What needs someone now, in an Organization or, when team_id isn't NULL,
-- one Team's claimed app registrations, as the state is: Rotation bindings
-- in a state that needs attention (entra.AttentionBindingStates), Broken,
-- failing and paused; unmanaged client secrets that have expired
-- or expire by a time (until), as attention_client_secret_view defines
-- them; and orphaned client secrets still in Entra, under either Orphan
-- handling, as attention_orphaned_client_secret_view defines them.
-- GetAppRegistrationSummary counts the same. Most severe
-- first (severity: 1 Broken, 2 failing, 3 expired, 4 paused, 5 orphaned,
-- 6 expiring), then soonest, up to max_rows, with how many there are in
-- all. at is since when (a binding's state, an orphan's finding) or when
-- the client secret expires; subject is the binding's Key Vault secret
-- name or the client secret's display name, or its key ID; binding_id is
-- the Rotation binding's, and NULL for a client secret; exempt is
-- whether an exemption is in force on a client secret that's expired or
-- expiring, which keeps its expiry warnings, as
-- attention_client_secret_view holds none that doesn't.
WITH items AS (
    -- First, so that binding_id may be NULL.
    SELECT 5 AS severity, 'orphaned' AS kind, o.app_registration_id, o.app_registration_name, o.team_name, o.found_at AS at,
        coalesce(o.display_name, o.key_id::text) AS subject, NULL::uuid AS binding_id, false AS exempt
    FROM attention_orphaned_client_secret_view o
    WHERE o.organization_id = @organization_id
      AND (sqlc.narg(team_id)::uuid IS NULL OR o.team_id = sqlc.narg(team_id)::uuid)
    UNION ALL
    SELECT CASE b.state WHEN 'broken' THEN 1 WHEN 'failing' THEN 2 ELSE 4 END,
        b.state, a.id, a.display_name, a.team_name,
        coalesce(b.paused_at, b.broken_at, b.failing_since), b.key_vault_secret_name, b.id, false
    FROM rotation_bindings b
    JOIN app_registration_view a ON a.id = b.app_registration_id
    WHERE b.organization_id = @organization_id AND a.organization_id = @organization_id
      AND (sqlc.narg(team_id)::uuid IS NULL OR a.team_id = sqlc.narg(team_id)::uuid)
      AND b.state = ANY (@attention_states::text[])
    UNION ALL
    SELECT CASE WHEN s.end_at <= sqlc.arg(now)::timestamptz THEN 3 ELSE 6 END,
        CASE WHEN s.end_at <= sqlc.arg(now)::timestamptz THEN 'expired' ELSE 'expiring' END,
        s.app_registration_id, s.app_registration_name, s.team_name, s.end_at, coalesce(s.display_name, s.key_id::text),
        NULL::uuid, s.exempt
    FROM attention_client_secret_view s
    WHERE s.organization_id = @organization_id
      AND (sqlc.narg(team_id)::uuid IS NULL OR s.team_id = sqlc.narg(team_id)::uuid)
      AND s.end_at <= sqlc.arg(until)::timestamptz
)
SELECT i.severity::integer AS severity, i.kind::text AS kind, i.app_registration_id::uuid AS app_registration_id,
    i.app_registration_name::text AS app_registration_name, i.team_name AS team_name,
    i.at::timestamptz AS at, i.subject::text AS subject, i.binding_id, i.exempt::boolean AS exempt,
    count(*) OVER ()::integer AS total
FROM items i
ORDER BY i.severity, i.at, i.app_registration_name, i.subject
LIMIT sqlc.arg(max_rows)::integer;

-- name: CountDigestSilenced :one
-- How many client secrets ListDigestAttention leaves out because an
-- exemption turns their expiry warnings off (D10): those
-- attention_client_secret_view would otherwise hold, expired or expiring
-- by until, in the Organization or, when team_id isn't NULL, the Team's
-- claimed app registrations. The master list's
-- hasClientSecretsWithoutExpiryWarnings keeps their app registrations.
SELECT count(*)::integer
FROM client_secret_view v
JOIN app_registration_view a ON a.id = v.app_registration_id
WHERE a.organization_id = @organization_id
  AND (sqlc.narg(team_id)::uuid IS NULL OR a.team_id = sqlc.narg(team_id)::uuid)
  AND v.end_at IS NOT NULL AND v.end_at <= sqlc.arg(until)::timestamptz
  AND v.exempt AND NOT v.expiry_warnings
  AND a.deleted_in_entra_at IS NULL AND NOT a.is_entra_connection AND NOT a.is_mail_connection
  AND NOT a.is_key_vault_connection;

-- name: ListConnectionAttention :many
-- What's wrong with an Organization's Entra connections, Mail connection,
-- Key Vault connections and Registered vaults, for its Organization admins: an
-- Entra tenant whose syncs are failing (package vaulthealth: not after one
-- that failed, as its email isn't), or whose Entra connection gets no Key Vault
-- token, or may write too little to rotate anything, a connection whose client secret Lookout can't read, whose
-- self-rotation is failing, or whose client secret has expired or expires
-- before a time (until); and, under either Orphan handling, each orphaned
-- client secret still on a connection's app registration in Entra, which
-- attention_orphaned_client_secret_view leaves out with the rest of their
-- client secrets; and a Key Vault connection, or a Registered vault, whose
-- health checks are failing (package vaulthealth). One cause is listed once: a
-- connection whose client secret is listed as unreadable or expired has no
-- failing checks besides, one whose checks are failing has no failing
-- self-rotation besides, and a vault whose checks fail because its connection
-- gets no token isn't listed while that connection is, for a problem that
-- explains it. The admin's Organization digest lists them
-- with until its next one; the Overview's connection callout, with until
-- now, so it shows only what's wrong already. tenant_id is an Entra
-- connection's Entra tenant, and key_vault_connection_id a Key Vault
-- connection, NULL otherwise, as both are for a vault, which
-- registered_vault_id is; name is the Entra tenant's or Key Vault
-- connection's display name, or the vault's name, and empty for the Mail
-- connection; at is since
-- when, or when it expires; check_problem is what a failing check found, and
-- vaults how many Registered vaults a Key Vault connection whose checks are
-- failing, or an Entra connection that gets no Key Vault token, reaches; subject
-- is an orphaned client secret's display name, or its key ID, and empty
-- for every other problem. severity ranks each on ListDigestAttention's
-- scale (1 Broken, 2 failing, 3 expired, 4 paused, 5 orphaned, 6
-- expiring): a connection that can't sync, write, be read or
-- authenticate, or whose self-rotation is failing, stops what depends on
-- it, alongside a Broken binding; an orphaned client secret on its app
-- registration is with the other orphaned client secrets; and one whose
-- client secret only expires soon is with the other expiring client
-- secrets. Most severe first, then soonest.
WITH expired AS (
    SELECT r.entra_tenant_id, r.key_vault_connection_id, r.connection
    FROM connection_self_rotations r
    WHERE r.organization_id = @organization_id AND r.end_at < sqlc.arg(now)::timestamptz
), failing_connections AS (
    SELECT k.*
    FROM key_vault_connections k
    WHERE k.organization_id = @organization_id AND k.failing_since IS NOT NULL
      AND k.client_secret_unreadable_at IS NULL
      AND NOT EXISTS (SELECT 1 FROM expired x WHERE x.key_vault_connection_id = k.id)
), failing_entra_tokens AS (
    -- An Entra connection that gets no Key Vault token, though its syncs aren't
    -- failing, which would say it doesn't work already.
    SELECT t.*
    FROM entra_tenants t
    -- It's listed once: not while its syncs are failing, its Write mode is
    -- Insufficient, or its client secret is unreadable or has expired, which say
    -- it doesn't work already. Nor once no vault is reached with it, which its
    -- next check forgets.
    WHERE t.organization_id = @organization_id AND t.key_vault_failing_since IS NOT NULL
      AND t.sync_failing_since IS NULL AND t.client_secret_unreadable_at IS NULL AND t.write_mode IS DISTINCT FROM 'insufficient'
      AND NOT EXISTS (SELECT 1 FROM expired x WHERE x.connection = 'entra' AND x.entra_tenant_id = t.tenant_id)
      AND (EXISTS (SELECT 1 FROM registered_vaults v WHERE v.organization_id = t.organization_id AND v.entra_tenant_id = t.tenant_id)
        OR EXISTS (SELECT 1 FROM rotation_bindings b WHERE b.organization_id = t.organization_id AND b.vault_entra_tenant_id = t.tenant_id)
        OR EXISTS (SELECT 1 FROM app_registrations a
            JOIN rotation_bindings b ON b.app_registration_id = a.id AND b.organization_id = a.organization_id
            WHERE a.organization_id = t.organization_id AND a.entra_tenant_id = t.tenant_id
              AND b.registered_vault_id IS NULL AND b.vault_entra_tenant_id IS NULL AND b.vault_key_vault_connection_id IS NULL))
), problems AS (
    SELECT 'mail'::text AS connection, NULL::uuid AS tenant_id, NULL::uuid AS key_vault_connection_id, ''::text AS name,
        'client_secret_unreadable'::text AS problem, m.client_secret_unreadable_at::timestamptz AS at, ''::text AS subject,
        NULL::uuid AS registered_vault_id, NULL::text AS check_problem, 0::bigint AS vaults
    FROM mail_connections m
    WHERE m.organization_id = @organization_id AND m.client_secret_unreadable_at IS NOT NULL
    UNION ALL
    SELECT 'key_vault', NULL, k.id, k.display_name, 'client_secret_unreadable', k.client_secret_unreadable_at, '', NULL, NULL, 0
    FROM key_vault_connections k
    WHERE k.organization_id = @organization_id AND k.client_secret_unreadable_at IS NOT NULL
    UNION ALL
    SELECT 'entra', t.tenant_id, NULL, t.display_name, 'sync_failed', t.sync_failing_since, '', NULL, NULL, 0
    FROM entra_tenants t
    WHERE t.organization_id = @organization_id AND t.sync_failing_since IS NOT NULL
    UNION ALL
    SELECT 'entra', t.tenant_id, NULL, t.display_name, 'write_insufficient', coalesce(t.write_insufficient_since, t.write_mode_checked_at, t.created_at), '', NULL, NULL, 0
    FROM entra_tenants t
    WHERE t.organization_id = @organization_id AND t.write_mode = 'insufficient'
    UNION ALL
    SELECT 'entra', t.tenant_id, NULL, t.display_name, 'client_secret_unreadable', t.client_secret_unreadable_at, '', NULL, NULL, 0
    FROM entra_tenants t
    WHERE t.organization_id = @organization_id AND t.client_secret_unreadable_at IS NOT NULL
    UNION ALL
    SELECT r.connection, CASE WHEN r.connection = 'entra' THEN r.entra_tenant_id END, r.key_vault_connection_id,
        coalesce(t.display_name, k.display_name, ''), 'self_rotation_failing', r.failing_since, '', NULL, NULL, 0
    FROM connection_self_rotations r
    LEFT JOIN entra_tenants t ON t.tenant_id = r.entra_tenant_id AND t.organization_id = r.organization_id
    LEFT JOIN key_vault_connections k ON k.id = r.key_vault_connection_id AND k.organization_id = r.organization_id
    WHERE r.organization_id = @organization_id AND r.failing_since IS NOT NULL
      AND NOT EXISTS (SELECT 1 FROM failing_connections f WHERE f.id = r.key_vault_connection_id)
    UNION ALL
    SELECT r.connection, CASE WHEN r.connection = 'entra' THEN r.entra_tenant_id END, r.key_vault_connection_id,
        coalesce(t.display_name, k.display_name, ''),
        CASE WHEN r.end_at < sqlc.arg(now)::timestamptz THEN 'client_secret_expired' ELSE 'client_secret_expiring' END, r.end_at, '', NULL, NULL, 0
    FROM connection_self_rotations r
    LEFT JOIN entra_tenants t ON t.tenant_id = r.entra_tenant_id AND t.organization_id = r.organization_id
    LEFT JOIN key_vault_connections k ON k.id = r.key_vault_connection_id AND k.organization_id = r.organization_id
    WHERE r.organization_id = @organization_id AND r.end_at IS NOT NULL AND r.end_at < sqlc.arg(until)::timestamptz
    UNION ALL
    SELECT c.connection, CASE WHEN c.connection = 'entra' THEN t.tenant_id END, CASE WHEN c.connection = 'key_vault' THEN k.id END,
        CASE c.connection WHEN 'entra' THEN t.display_name WHEN 'key_vault' THEN k.display_name ELSE '' END,
        'orphaned_client_secret', o.found_at,
        coalesce(s.display_name, s.key_id::text), NULL, NULL, 0
    FROM orphaned_client_secrets o
    JOIN client_secret_view s ON s.app_registration_id = o.app_registration_id AND s.key_id = o.key_id
    JOIN app_registration_view a ON a.id = o.app_registration_id
    JOIN entra_tenants t ON t.tenant_id = a.entra_tenant_id AND t.organization_id = a.organization_id
    CROSS JOIN LATERAL (
        SELECT CASE WHEN a.is_mail_connection THEN 'mail' WHEN a.is_entra_connection THEN 'entra' ELSE 'key_vault' END AS connection
    ) c
    -- Of several Key Vault connections with its client ID, the one in its own
    -- Entra tenant, whose self-rotation created it; one, so it's listed once.
    LEFT JOIN LATERAL (
        SELECT kc.id, kc.display_name FROM key_vault_connections kc
        WHERE kc.organization_id = a.organization_id AND kc.client_id = a.app_id
        ORDER BY kc.tenant_id <> a.entra_tenant_id, lower(kc.display_name), kc.id
        LIMIT 1
    ) k ON true
    WHERE o.organization_id = @organization_id AND a.organization_id = @organization_id
      AND s.orphaned AND a.deleted_in_entra_at IS NULL AND (a.is_entra_connection OR a.is_mail_connection OR a.is_key_vault_connection)
    UNION ALL
    SELECT 'key_vault', NULL, k.id, k.display_name, 'check_failing', k.failing_since, '', NULL, k.last_check_problem,
        (SELECT count(*) FROM registered_vaults v WHERE v.organization_id = k.organization_id AND v.key_vault_connection_id = k.id)
    FROM failing_connections k
    UNION ALL
    SELECT 'entra', t.tenant_id, NULL, t.display_name, 'check_failing', t.key_vault_failing_since, '', NULL, t.key_vault_problem,
        (SELECT count(*) FROM registered_vaults v WHERE v.organization_id = t.organization_id AND v.entra_tenant_id = t.tenant_id)
    FROM failing_entra_tokens t
    UNION ALL
    SELECT 'vault', NULL, NULL, v.name, 'check_failing', v.failing_since, '', v.id, v.last_test_problem, 0
    FROM registered_vaults v
    LEFT JOIN key_vault_connections k ON k.id = v.key_vault_connection_id AND k.organization_id = v.organization_id
    LEFT JOIN entra_tenants t ON t.tenant_id = v.entra_tenant_id AND t.organization_id = v.organization_id
    WHERE v.organization_id = @organization_id AND v.failing_since IS NOT NULL AND v.last_test_problem IS NOT NULL
      AND v.last_tested_client_id = coalesce(k.client_id, t.client_id)
      AND NOT (v.last_test_problem IN ('connection', 'client_secret_unreadable') AND (
          k.failing_since IS NOT NULL OR k.client_secret_unreadable_at IS NOT NULL
          OR EXISTS (SELECT 1 FROM expired x WHERE x.key_vault_connection_id = k.id)
          OR t.client_secret_unreadable_at IS NOT NULL
          OR t.sync_failing_since IS NOT NULL OR t.key_vault_failing_since IS NOT NULL
          OR EXISTS (SELECT 1 FROM expired x WHERE x.connection = 'entra' AND x.entra_tenant_id = t.tenant_id)))
)
SELECT p.connection::text AS connection, p.tenant_id, p.key_vault_connection_id, p.name::text AS name,
    p.problem::text AS problem, p.at::timestamptz AS at, p.subject::text AS subject,
    p.registered_vault_id, p.check_problem, p.vaults::integer AS vaults,
    (CASE p.problem WHEN 'orphaned_client_secret' THEN 5 WHEN 'client_secret_expiring' THEN 6 ELSE 1 END)::integer AS severity
FROM problems p
ORDER BY severity, p.at, p.connection, p.name;

-- name: CountConnections :one
-- How many connections and vaults ListConnectionAttention looks at in an
-- Organization: an Entra connection for each of its Entra tenants, its Mail
-- connection, if it has one, its Key Vault connections, and its Registered
-- vaults.
SELECT ((SELECT count(*) FROM entra_tenants t WHERE t.organization_id = @organization_id)
    + (SELECT count(*) FROM mail_connections m WHERE m.organization_id = @organization_id)
    + (SELECT count(*) FROM key_vault_connections k WHERE k.organization_id = @organization_id)
    + (SELECT count(*) FROM registered_vaults v WHERE v.organization_id = @organization_id))::integer AS total;
