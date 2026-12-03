-- The Organization digest's extra addresses
-- (organization_digest_extra_addresses) and the one schedule they share
-- (organization_digest_extra_schedule). Every query takes the
-- Organization's ID. Changes run under LockOrganization
-- (tenancy.LockAsAdmin).

-- name: ListOrganizationDigestExtraAddresses :many
-- The Organization digest's extra addresses, for Organization admins, each
-- with its last delivery as one of them, the first notice included.
SELECT x.id, x.address, x.address_key, x.version, x.created_at,
    last.status AS last_status, last.sent_at AS last_sent_at, last.updated_at AS last_updated_at
FROM organization_digest_extra_addresses x
LEFT JOIN notification_deliveries last ON last.id = (
    SELECT d.id
    FROM notification_deliveries d
    WHERE d.organization_id = x.organization_id AND d.recipient_key = x.address_key
      AND d.reason = 'organization_digest_address'
    ORDER BY d.created_at DESC, d.id DESC
    LIMIT 1
)
WHERE x.organization_id = @organization_id
ORDER BY x.address_key, x.id;

-- name: CountOrganizationDigestExtraAddresses :one
SELECT count(*)::integer FROM organization_digest_extra_addresses WHERE organization_id = @organization_id;

-- name: GetOrganizationDigestExtraAddressByKey :one
-- The Organization digest's extra address that is this address, ignoring
-- case.
SELECT * FROM organization_digest_extra_addresses
WHERE organization_id = @organization_id AND address_key = @address_key;

-- name: GetOrganizationDigestExtraAddress :one
SELECT * FROM organization_digest_extra_addresses WHERE organization_id = @organization_id AND id = @id;

-- name: InsertOrganizationDigestExtraAddress :one
INSERT INTO organization_digest_extra_addresses (organization_id, address, address_key, version, added_by)
VALUES (@organization_id, @address, @address_key, @version, @added_by)
RETURNING *;

-- name: UpdateOrganizationDigestExtraAddress :one
UPDATE organization_digest_extra_addresses SET version = @version
WHERE organization_id = @organization_id AND id = @id
RETURNING *;

-- name: DeleteOrganizationDigestExtraAddress :one
DELETE FROM organization_digest_extra_addresses WHERE organization_id = @organization_id AND id = @id
RETURNING *;

-- name: GetOrganizationDigestExtraSchedule :one
-- The extra addresses' schedule, with the Organization's time zone, which
-- it's in. saved is false, with the defaults, until the first extra address
-- is added.
SELECT o.time_zone,
    coalesce(s.cadence, 'weekly')::text AS cadence,
    coalesce(s.send_minute, 480)::integer AS send_minute,
    coalesce(s.weekday, 1)::integer AS weekday,
    coalesce(s.month_day, 1)::integer AS month_day,
    coalesce(s.enabled_at, now())::timestamptz AS enabled_at,
    (s.organization_id IS NOT NULL)::boolean AS saved
FROM organizations o
LEFT JOIN organization_digest_extra_schedule s ON s.organization_id = o.id
WHERE o.id = @organization_id;

-- name: UpsertOrganizationDigestExtraSchedule :exec
-- schedule_changed_at as for UpsertTeamDigestSettings.
INSERT INTO organization_digest_extra_schedule (organization_id, cadence, send_minute, weekday, month_day, enabled_at, updated_by,
    schedule_changed_at)
VALUES (@organization_id, @cadence, @send_minute, @weekday, @month_day, @enabled_at, @updated_by,
    sqlc.narg(schedule_changed_at))
ON CONFLICT (organization_id) DO UPDATE SET
    cadence = EXCLUDED.cadence,
    send_minute = EXCLUDED.send_minute,
    weekday = EXCLUDED.weekday,
    month_day = EXCLUDED.month_day,
    enabled_at = EXCLUDED.enabled_at,
    updated_at = now(),
    updated_by = EXCLUDED.updated_by,
    schedule_changed_at = coalesce(EXCLUDED.schedule_changed_at, organization_digest_extra_schedule.schedule_changed_at);

-- name: StartOrganizationDigestExtraSchedule :exec
-- Starts the extra addresses' schedule at enabled_at, now, as their first address is
-- added, so their first digest covers from now rather than from before
-- anyone got it: with the defaults if it has never been saved, or as it
-- was. One that's off stays off, and starts when it's turned on.
INSERT INTO organization_digest_extra_schedule (organization_id, enabled_at)
VALUES (@organization_id, @enabled_at)
ON CONFLICT (organization_id) DO UPDATE SET enabled_at = EXCLUDED.enabled_at, updated_at = now()
    WHERE organization_digest_extra_schedule.cadence <> 'off';

-- name: ListOrganizationDigestExtraTargets :many
-- The extra addresses' Organization digest of every Organization whose
-- extra schedule is on and that has an extra address, once for each
-- version, with when that version's next period starts: at the end of its
-- last one, or when the schedule was started, whichever is later. Each
-- version is listed whether or not any address gets it, so its periods
-- keep up with the schedule and an address that switches to it later
-- doesn't get a digest covering from before. Listed side by side, so the
-- Scheduler sends one Organization's versions together, under its lock.
-- schedule_changed_at is when the schedule's send times last moved, by a
-- change to it or to the Organization's time zone, or the epoch if they
-- never have.
SELECT o.id AS organization_id, o.name AS organization_name, o.slug AS organization_slug, o.time_zone,
    s.cadence, s.send_minute, s.weekday, s.month_day, v.version::text AS version,
    greatest(s.enabled_at, (SELECT max(r.period_end) FROM digest_runs r
        WHERE r.organization_id = s.organization_id AND r.extra_version = v.version))::timestamptz AS period_start,
    coalesce(greatest(s.schedule_changed_at, o.time_zone_changed_at), 'epoch')::timestamptz AS schedule_changed_at
FROM organization_digest_extra_schedule s
JOIN organizations o ON o.id = s.organization_id
CROSS JOIN (VALUES ('member'), ('admin')) AS v (version)
WHERE s.cadence <> 'off'
  AND EXISTS (SELECT 1 FROM organization_digest_extra_addresses x WHERE x.organization_id = s.organization_id)
ORDER BY o.id, v.version;

-- name: GetOrganizationDigestExtraTarget :one
-- ListOrganizationDigestExtraTargets for one Organization and version,
-- whether the schedule is on or not, for sending it now. Before the first
-- extra address was added, it's off and its period has no start: the
-- epoch.
SELECT o.id AS organization_id, o.name AS organization_name, o.slug AS organization_slug, o.time_zone,
    coalesce(s.cadence, 'off')::text AS cadence,
    coalesce(s.send_minute, 480)::integer AS send_minute,
    coalesce(s.weekday, 1)::integer AS weekday,
    coalesce(s.month_day, 1)::integer AS month_day,
    coalesce(greatest(s.enabled_at, (SELECT max(r.period_end) FROM digest_runs r
        WHERE r.organization_id = o.id AND r.extra_version = sqlc.arg(version)::text)), 'epoch')::timestamptz AS period_start
FROM organizations o
LEFT JOIN organization_digest_extra_schedule s ON s.organization_id = o.id
WHERE o.id = @organization_id;

-- name: ListOrganizationDigestExtraRecipients :many
-- The Organization digest's extra addresses that get it, of one version or
-- of both (a NULL version): while their schedule is on, those in one of
-- the Organization's Allowed domains, exactly as notify.AllowedDomains
-- matches them as the Deliverer sends: the part of the address after its
-- last @ is printable ASCII, and, in address_key, one of
-- extra_address_domains, or any domain is allowed.
SELECT x.address, x.version
FROM organization_digest_extra_addresses x
JOIN organization_digest_extra_schedule s ON s.organization_id = x.organization_id
JOIN organizations o ON o.id = x.organization_id
WHERE x.organization_id = @organization_id AND s.cadence <> 'off'
  AND (sqlc.narg(version)::text IS NULL OR x.version = sqlc.narg(version)::text)
  AND substring(x.address FROM '[^@]*$') ~ '^[!-~]+$'
  AND (o.extra_address_any_domain OR substring(x.address_key FROM '[^@]*$') = ANY (o.extra_address_domains))
ORDER BY x.address_key;

-- name: ClaimOrganizationDigestExtraRun :one
-- ClaimTeamDigestRun for one version of the extra addresses' Organization
-- digest.
INSERT INTO digest_runs (organization_id, extra_version, period_start, period_end, next_at, status)
VALUES (@organization_id, @extra_version, @period_start, @period_end, @next_at, 'empty')
ON CONFLICT (organization_id, extra_version, period_end) WHERE extra_version IS NOT NULL DO NOTHING
RETURNING id;
