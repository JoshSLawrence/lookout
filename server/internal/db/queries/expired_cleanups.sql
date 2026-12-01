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
-- queued again, afresh. One a job holds, or has decided to delete, is
-- left to it, and nothing is queued (0 rows). bulk_action_id is the bulk
-- action that asks, if one does: the latest asker's, so one asked for on its
-- own is no longer the bulk action's.
INSERT INTO expired_client_secret_cleanups (app_registration_id, key_id, organization_id, requested_by, requested_at, team_id, bulk_action_id)
VALUES (@app_registration_id, @key_id, @organization_id, @requested_by, now(), @team_id, sqlc.narg(bulk_action_id))
ON CONFLICT (app_registration_id, key_id) DO UPDATE
SET requested_by = EXCLUDED.requested_by, requested_at = EXCLUDED.requested_at, team_id = EXCLUDED.team_id,
    bulk_action_id = EXCLUDED.bulk_action_id,
    -- One still queued keeps the tries it has had, whoever asks again; one
    -- that failed is asked for afresh.
    tries = CASE WHEN expired_client_secret_cleanups.requested_at IS NOT NULL THEN expired_client_secret_cleanups.tries ELSE 0 END,
    recoveries = 0, unclear_tries = 0, bad_request_said = NULL, cleanup_error = NULL, failed_at = NULL
WHERE (expired_client_secret_cleanups.lease_until IS NULL OR expired_client_secret_cleanups.lease_until <= now())
  AND expired_client_secret_cleanups.deleting_at IS NULL;

-- name: GetQueuedExpiredCleanup :one
-- The bulk action that has a client secret's cleanup queued, if one has and
-- asking again would take it over: so its row can be told. A cleanup a job
-- holds, or has decided to delete, isn't taken over (RequestExpiredCleanup).
-- It locks the cleanup until the transaction ends, so a bulk action that
-- ends it meanwhile (FailBulkCleanups) either does so first, and it's no
-- longer queued here, or waits, and finds it no longer that bulk action's.
SELECT c.bulk_action_id
FROM expired_client_secret_cleanups c
WHERE c.app_registration_id = @app_registration_id AND c.key_id = @key_id AND c.requested_at IS NOT NULL
  AND (c.lease_until IS NULL OR c.lease_until <= now()) AND c.deleting_at IS NULL
FOR UPDATE;

-- name: GetAccountDisplayName :one
-- An Account's display name, for a sentence that names who did something.
SELECT display_name FROM accounts WHERE id = @id;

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

-- name: FailStoppedBulkCleanups :many
-- Ends, as failed with why, an app registration's queued cleanups that a
-- bulk action no longer running asked for, and that no job holds or has
-- decided to delete: a job about to take its cleanups does this first,
-- under the Organization's lock, which Stop takes too, so it never takes
-- one a stopped bulk action asked for. Those a job holds or has decided to
-- delete settle, as each must be recorded. It locks them in one order, and
-- returns which, by bulk action.
WITH ending AS (
    SELECT c.app_registration_id, c.key_id
    FROM expired_client_secret_cleanups c
    JOIN bulk_actions b ON b.id = c.bulk_action_id
    WHERE c.app_registration_id = @app_registration_id AND b.status <> 'running'
      AND c.requested_at IS NOT NULL AND c.deleting_at IS NULL AND (c.lease_until IS NULL OR c.lease_until < now())
    ORDER BY c.key_id
    FOR UPDATE OF c
)
UPDATE expired_client_secret_cleanups c
SET requested_at = NULL, cleanup_error = @cleanup_error, failed_at = now()
FROM ending e
WHERE c.app_registration_id = e.app_registration_id AND c.key_id = e.key_id
RETURNING c.bulk_action_id::uuid AS bulk_action_id, c.key_id;

-- name: LockExpiredCleanups :exec
-- Locks an app registration's cleanups of key_ids that exist, in key ID
-- order, until the transaction ends: asking for several locks them in the
-- one order everything else that ends or takes them does, so none deadlocks.
SELECT 1 FROM expired_client_secret_cleanups
WHERE app_registration_id = @app_registration_id AND key_id = ANY (@key_ids::uuid[])
ORDER BY key_id
FOR UPDATE;

-- name: TakeExpiredCleanups :many
-- Takes, under lease, the queued cleanups of one app registration that no
-- other job holds, with each client secret's display name, hint and expiry
-- as the mirror has them, or else as they were when a job decided to delete
-- it, and whether the mirror still has it. A lease left by a job that died
-- runs out after lease_secs.
WITH taken AS (
    UPDATE expired_client_secret_cleanups c
    SET lease = @lease, lease_until = now() + make_interval(secs => sqlc.arg(lease_secs)::integer)
    WHERE c.app_registration_id = @app_registration_id AND c.requested_at IS NOT NULL
      AND (c.lease_until IS NULL OR c.lease_until < now())
    RETURNING c.app_registration_id, c.key_id, c.requested_by, c.requested_at, c.team_id, c.tries,
        c.deleting_at, c.deleting_role, c.recoveries, c.unclear_tries, c.bad_request_said, c.display_name, c.hint, c.end_at,
        c.bulk_action_id
)
SELECT t.key_id, t.requested_by, t.requested_at::timestamptz AS requested_at, t.team_id, t.tries, t.bulk_action_id,
    t.deleting_at, t.deleting_role, t.recoveries, t.unclear_tries, t.bad_request_said,
    coalesce(s.display_name, t.display_name) AS display_name, coalesce(s.hint, t.hint) AS hint,
    coalesce(s.end_at, t.end_at) AS end_at, (s.key_id IS NOT NULL)::boolean AS mirrored
FROM taken t
LEFT JOIN client_secrets s ON s.app_registration_id = t.app_registration_id AND s.key_id = t.key_id
ORDER BY s.end_at NULLS LAST, t.key_id;

-- name: DecideExpiredDeletion :exec
-- Records a job's decision to delete a client secret it holds, as its
-- asker in role, before it calls Graph, with the client secret as the
-- mirror has it now, so its audit entry can name it once the mirror
-- doesn't. A decision already recorded keeps its time.
UPDATE expired_client_secret_cleanups c
SET deleting_at = coalesce(c.deleting_at, now()), deleting_role = @role,
    display_name = coalesce(s.display_name, c.display_name), hint = coalesce(s.hint, c.hint),
    end_at = coalesce(s.end_at, c.end_at)
FROM expired_client_secret_cleanups x
LEFT JOIN client_secrets s ON s.app_registration_id = x.app_registration_id AND s.key_id = x.key_id
WHERE x.app_registration_id = c.app_registration_id AND x.key_id = c.key_id
  AND c.app_registration_id = @app_registration_id AND c.key_id = @key_id AND c.lease = @lease;

-- name: KeepExpiredDecision :execrows
-- Lets go of a cleanup this job holds whose client secret Lookout can't
-- tell was deleted or not, keeping the decision for the next job, which
-- reads Entra again, and why: one more recovery, if Entra couldn't be read,
-- or one more unclear try, if removePassword's answer left it unclear, and
-- what Graph said, if removePassword answered 400, which may mean an
-- earlier try deleted it: kept until the cleanup ends.
UPDATE expired_client_secret_cleanups
SET lease = NULL, lease_until = NULL,
    recoveries = recoveries + CASE WHEN sqlc.arg(recovery)::boolean THEN 1 ELSE 0 END,
    unclear_tries = unclear_tries + CASE WHEN sqlc.arg(recovery)::boolean THEN 0 ELSE 1 END,
    bad_request_said = coalesce(sqlc.narg(bad_request_said)::text, bad_request_said),
    cleanup_error = @cleanup_error, failed_at = now()
WHERE app_registration_id = @app_registration_id AND key_id = @key_id AND lease = @lease;

-- name: ForgetExpiredCleanup :execrows
-- Drops a cleanup this job has done, with the audit entry that records it.
DELETE FROM expired_client_secret_cleanups
WHERE app_registration_id = @app_registration_id AND key_id = @key_id AND lease = @lease;

-- name: FailExpiredCleanup :execrows
-- Records why a try at a cleanup this job holds failed, and lets go of it.
-- With again, it stays queued, for the next try.
UPDATE expired_client_secret_cleanups
SET cleanup_error = @cleanup_error, failed_at = now(), tries = tries + 1, recoveries = 0, unclear_tries = 0, bad_request_said = NULL,
    requested_at = CASE WHEN sqlc.arg(again)::boolean THEN requested_at END,
    lease = NULL, lease_until = NULL, deleting_at = NULL, deleting_role = NULL
WHERE app_registration_id = @app_registration_id AND key_id = @key_id AND lease = @lease;

-- name: ListAppRegistrationsWithExpiredCleanups :many
-- The app registrations with a cleanup queued that no job holds: one asked
-- for while a job of the same app registration was running, or left by a job
-- that died. The cleanup scheduler queues a job for each. Not one a bulk
-- action asked for that hasn't ended: its own job does it, at the pace of
-- its Entra tenant's bulk write budget.
SELECT DISTINCT c.app_registration_id FROM expired_client_secret_cleanups c
WHERE c.requested_at IS NOT NULL AND (c.lease_until IS NULL OR c.lease_until < now())
  AND c.requested_at < now() - make_interval(secs => sqlc.arg(settle_secs)::integer)
  AND NOT EXISTS (SELECT 1 FROM bulk_actions b WHERE b.id = c.bulk_action_id AND b.ended_at IS NULL AND b.status <> 'prepared');

-- name: HasWaitingExpiredCleanups :one
-- Whether the app registration has a cleanup queued that no job holds.
SELECT EXISTS (
    SELECT 1 FROM expired_client_secret_cleanups
    WHERE app_registration_id = @app_registration_id AND requested_at IS NOT NULL
      AND (lease_until IS NULL OR lease_until < now())
)::boolean;

-- name: ListExpiredCleanupsOf :many
-- The cleanups of an app registration's Expired client secrets that are
-- queued or failed, for its page: only those of client secrets the mirror
-- still has. uncertain is one Lookout can't tell was deleted or not yet,
-- whose decision a job kept after deciding it, not one a job is only
-- working on: its cleanup_error says so, and isn't a failure.
SELECT c.key_id, (c.requested_at IS NOT NULL)::boolean AS queued, c.cleanup_error, c.failed_at,
    coalesce(c.failed_at >= c.deleting_at, false)::boolean AS uncertain
FROM expired_client_secret_cleanups c
JOIN client_secrets s ON s.app_registration_id = c.app_registration_id AND s.key_id = c.key_id
WHERE c.organization_id = @organization_id AND c.app_registration_id = @app_registration_id
ORDER BY c.key_id;

-- name: PurgeExpiredCleanups :execrows
-- Drops the failed cleanups of client secrets the mirror no longer has,
-- which there's nothing left to show of. A queued one is the job's: it
-- finds the client secret gone, and records that.
DELETE FROM expired_client_secret_cleanups c
WHERE c.requested_at IS NULL
  AND NOT EXISTS (
      SELECT 1 FROM client_secrets s WHERE s.app_registration_id = c.app_registration_id AND s.key_id = c.key_id
  );

-- name: ExpiredCleanupRunning :many
-- The app registration's name, if a cleanup job holds key_id, or with
-- key_id NULL any of its client secrets, or has decided to delete it and
-- not yet recorded doing so (package expiredcleanup).
SELECT a.display_name
FROM expired_client_secret_cleanups c
JOIN app_registrations a ON a.id = c.app_registration_id
WHERE c.app_registration_id = @app_registration_id
  AND (sqlc.narg(key_id)::uuid IS NULL OR c.key_id = sqlc.narg(key_id)::uuid)
  AND (c.lease_until > now() OR c.deleting_at IS NOT NULL)
LIMIT 1;

-- name: DropExpiredCleanups :exec
-- Drops the cleanups of key_id, or with key_id NULL of all the app
-- registration's client secrets, that no job holds: a change has made them
-- no longer Expired client secrets Lookout may delete.
DELETE FROM expired_client_secret_cleanups
WHERE app_registration_id = @app_registration_id
  AND (sqlc.narg(key_id)::uuid IS NULL OR key_id = sqlc.narg(key_id)::uuid)
  AND (lease_until IS NULL OR lease_until <= now()) AND deleting_at IS NULL;

-- name: ExpiredCleanupRunningInTenant :one
-- How many of the Entra tenant's app registrations have a cleanup a job
-- holds, or has decided and not yet recorded, and the first of their names:
-- removing the tenant waits for them (package expiredcleanup).
SELECT count(DISTINCT c.app_registration_id)::integer AS app_registrations,
    coalesce(min(a.display_name), '')::text AS first_name
FROM expired_client_secret_cleanups c
JOIN app_registrations a ON a.id = c.app_registration_id
WHERE c.organization_id = @organization_id AND a.entra_tenant_id = @entra_tenant_id
  AND (c.lease_until > now() OR c.deleting_at IS NOT NULL);
