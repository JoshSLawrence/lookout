-- Bulk actions (package bulk). Preparing one inserts its rows with a query
-- built from the list's own filter (bulk.Service.Prepare), not here.

-- name: InsertBulkAction :exec
INSERT INTO bulk_actions (id, organization_id, account_id, action, selection)
VALUES (@id, @organization_id, @account_id, @action, @selection);

-- name: GetBulkAction :one
-- One of the Organization's bulk actions, with who prepared it and who
-- stopped it, by name.
SELECT b.id, b.organization_id, b.account_id, b.action, b.selection, b.status, b.prepared_at, b.started_at,
    b.stopped_at, b.stopped_by, b.ended_at,
    p.display_name AS prepared_by_name, s.display_name AS stopped_by_name
FROM bulk_actions b
LEFT JOIN accounts p ON p.id = b.account_id
LEFT JOIN accounts s ON s.id = b.stopped_by
WHERE b.organization_id = @organization_id AND b.id = @id;

-- name: LockBulkAction :one
-- Locks one of the Organization's bulk actions until the transaction ends.
SELECT id, account_id, action, status, prepared_at
FROM bulk_actions
WHERE organization_id = @organization_id AND id = @id
FOR UPDATE;

-- name: ListBulkActions :many
-- The Organization's bulk actions, newest first: account_id's, unless it's
-- NULL, and those with status, unless it's NULL.
SELECT b.id, b.organization_id, b.account_id, b.action, b.selection, b.status, b.prepared_at, b.started_at,
    b.stopped_at, b.stopped_by, b.ended_at,
    p.display_name AS prepared_by_name, s.display_name AS stopped_by_name
FROM bulk_actions b
LEFT JOIN accounts p ON p.id = b.account_id
LEFT JOIN accounts s ON s.id = b.stopped_by
WHERE b.organization_id = @organization_id
  AND (sqlc.narg(account_id)::uuid IS NULL OR b.account_id = sqlc.narg(account_id)::uuid)
  AND (sqlc.narg(status)::text IS NULL OR b.status = sqlc.narg(status)::text)
ORDER BY b.prepared_at DESC, b.id
LIMIT @max_rows;

-- name: CountBulkActionStates :many
-- How many of a bulk action's rows are in each state, and how many writes
-- to Entra and client secrets deleted they add up to.
SELECT state, count(*)::integer AS rows, coalesce(sum(writes), 0)::integer AS writes,
    coalesce(sum(cardinality(done_key_ids)), 0)::integer AS deleted
FROM bulk_action_items
WHERE bulk_action_id = @bulk_action_id
GROUP BY state;

-- name: CountBulkActionSkips :many
-- A bulk action's skipped rows, by reason and what the reason says, the
-- most first.
SELECT reason::text AS reason, coalesce(message, '')::text AS message, count(*)::integer AS rows
FROM bulk_action_items
WHERE bulk_action_id = @bulk_action_id AND state = 'skipped'
GROUP BY reason, message
ORDER BY count(*) DESC, reason, message;

-- name: CountBulkActionTenantWrites :many
-- The writes to Entra a bulk action's waiting rows are expected to take,
-- for each Entra tenant: the estimate takes the slowest tenant.
SELECT entra_tenant_id, coalesce(sum(writes), 0)::integer AS writes
FROM bulk_action_items
WHERE bulk_action_id = @bulk_action_id AND state = 'waiting' AND entra_tenant_id IS NOT NULL
GROUP BY entra_tenant_id;

-- name: CountRunningBulkActions :one
-- How many bulk actions the Account has running.
SELECT count(*)::integer
FROM bulk_actions
WHERE organization_id = @organization_id AND account_id = @account_id AND status = 'running';

-- name: StartBulkAction :exec
UPDATE bulk_actions SET status = 'running', started_at = now()
WHERE id = @id AND status = 'prepared';

-- name: StopBulkAction :exec
UPDATE bulk_actions SET status = 'stopped', stopped_at = now(), stopped_by = @stopped_by
WHERE id = @id AND status = 'running';

-- name: MarkBulkItemsNotStarted :execrows
-- Marks a stopped bulk action's rows that hadn't started.
UPDATE bulk_action_items SET state = 'not_started', not_before = NULL, finished_at = now()
WHERE bulk_action_id = @bulk_action_id AND state = 'waiting';

-- name: DeleteBulkAction :exec
DELETE FROM bulk_actions WHERE id = @id;

-- name: ListBulkActionItems :many
-- A page of a bulk action's rows, in the list's order, after position
-- after: those in state, unless it's NULL.
SELECT position, object_id, name, entra_tenant_id, state, reason, message, writes, attempts, not_before,
    done_key_ids, failed_key_ids, unconfirmed_key_ids, finished_at
FROM bulk_action_items
WHERE bulk_action_id = @bulk_action_id AND position > @after
  AND (sqlc.narg(state)::text IS NULL OR state = sqlc.narg(state)::text)
ORDER BY position
LIMIT @max_rows;

-- name: PurgeBulkActions :execrows
-- Deletes, with their rows, the bulk actions prepared and never started
-- before prepared_before, and those that ended before ended_before.
DELETE FROM bulk_actions
WHERE (status = 'prepared' AND prepared_at < @prepared_before::timestamptz)
   OR (ended_at IS NOT NULL AND ended_at < @ended_before::timestamptz);

-- name: GetBulkActionToRun :one
-- What the job needs of a bulk action: its Organization, the Account it
-- runs as, its action and status.
SELECT id, organization_id, account_id, action, status
FROM bulk_actions
WHERE id = @id;

-- name: NextBulkItem :one
-- The next row a job may do, in the list's order, locked: one waiting while
-- the action runs, or one already running whose lease has run out or that
-- waits for its next try, once it's due, even after a Stop, as a row that
-- started finishes. Not one of spent_tenants', whose budgets are spent.
SELECT position, object_id, name, entra_tenant_id, state, writes, attempts,
    cardinality(done_key_ids)::integer AS done, cardinality(failed_key_ids)::integer AS failed
FROM bulk_action_items
WHERE bulk_action_id = @bulk_action_id
  AND ((state = 'waiting' AND @action_running::boolean)
    OR (state = 'running' AND (lease_until IS NULL OR lease_until < now())))
  AND (not_before IS NULL OR not_before <= now())
  AND (entra_tenant_id IS NULL OR NOT (entra_tenant_id = ANY (@spent_tenants::uuid[])))
ORDER BY position
LIMIT 1
FOR UPDATE SKIP LOCKED;

-- name: TakeBulkItem :exec
-- A job takes a row, under lease.
UPDATE bulk_action_items
SET state = 'running', attempts = attempts + 1, not_before = NULL,
    lease_until = now() + make_interval(secs => sqlc.arg(lease_secs)::integer)
WHERE bulk_action_id = @bulk_action_id AND position = @position;

-- name: LockBulkWriteBudget :one
-- Locks an Entra tenant's bulk write budget until the transaction ends,
-- creating it full if it's new, and returns when it will be full again,
-- with Postgres's clock once it holds the lock, as LockRefreshBudget does.
INSERT INTO bulk_write_budgets (entra_tenant_id, full_at)
VALUES (@entra_tenant_id, clock_timestamp())
ON CONFLICT (entra_tenant_id) DO UPDATE SET full_at = bulk_write_budgets.full_at
RETURNING full_at, clock_timestamp()::timestamptz AS now;

-- name: SetBulkWriteBudget :exec
UPDATE bulk_write_budgets SET full_at = @full_at WHERE entra_tenant_id = @entra_tenant_id;

-- name: PauseBulkWriteBudget :exec
-- Empties an Entra tenant's bulk write budget for wait_secs, when Entra
-- has throttled Lookout, then gives it refill_secs to fill again: full_at
-- moves out to then, by the clock at, or Postgres's if it's NULL, if that's
-- later than it was.
INSERT INTO bulk_write_budgets (entra_tenant_id, full_at)
VALUES (@entra_tenant_id, coalesce(sqlc.narg(at)::timestamptz, clock_timestamp())
    + make_interval(secs => sqlc.arg(wait_secs)::double precision + sqlc.arg(refill_secs)::double precision))
ON CONFLICT (entra_tenant_id) DO UPDATE SET full_at = greatest(bulk_write_budgets.full_at, EXCLUDED.full_at);

-- name: GetBulkItem :one
SELECT position, object_id, name, entra_tenant_id, state, writes, attempts, lease_until,
    done_key_ids, failed_key_ids, unconfirmed_key_ids, message
FROM bulk_action_items
WHERE bulk_action_id = @bulk_action_id AND position = @position;

-- name: FinishBulkItem :execrows
-- Records a row's outcome, if the job that took it, by its attempt, still
-- holds it.
UPDATE bulk_action_items
SET state = @state, reason = sqlc.narg(reason), message = sqlc.narg(message), lease_until = NULL, not_before = NULL,
    finished_at = now()
WHERE bulk_action_id = @bulk_action_id AND position = @position AND state = 'running' AND attempts = @attempts;

-- name: RetryBulkItem :execrows
-- Lets go of a row whose work isn't finished, to be taken again from
-- not_before, if the job that took it still holds it.
UPDATE bulk_action_items
SET lease_until = NULL, not_before = @not_before, message = sqlc.narg(message)
WHERE bulk_action_id = @bulk_action_id AND position = @position AND state = 'running' AND attempts = @attempts;

-- name: BulkCleanupsQueued :one
-- Whether any cleanup a bulk action asked for of the app registration's
-- client secrets is still queued, and whether any of those keeps a decision
-- that Lookout can't tell was carried out yet.
SELECT count(*)::integer AS queued, count(*) FILTER (WHERE deleting_at IS NOT NULL)::integer AS decided
FROM expired_client_secret_cleanups
WHERE bulk_action_id = @bulk_action_id AND app_registration_id = @app_registration_id AND requested_at IS NOT NULL;

-- name: BulkActionWork :one
-- What's left of a bulk action that a budget doesn't hold back: how many
-- rows are waiting or running, but those of spent_tenants, and the soonest
-- any of them may be taken.
SELECT count(*)::integer AS left_rows,
    coalesce(min(coalesce(not_before, lease_until, now())), now())::timestamptz AS soonest
FROM bulk_action_items
WHERE bulk_action_id = @bulk_action_id
  AND ((state = 'waiting' AND @action_running::boolean) OR state = 'running')
  AND (entra_tenant_id IS NULL OR NOT (entra_tenant_id = ANY (@spent_tenants::uuid[])));

-- name: EndBulkAction :one
-- Ends a bulk action once no row is left to do: a running one finishes, and
-- a stopped one records when its last row did. It returns the status, or no
-- row if it isn't ending.
UPDATE bulk_actions b SET status = CASE WHEN b.status = 'running' THEN 'finished' ELSE b.status END, ended_at = now()
WHERE b.id = @id AND b.status IN ('running', 'stopped') AND b.ended_at IS NULL
  AND NOT EXISTS (
      SELECT 1 FROM bulk_action_items i
      WHERE i.bulk_action_id = b.id AND (i.state = 'running' OR (i.state = 'waiting' AND b.status = 'running'))
  )
RETURNING b.status, b.organization_id, b.account_id, b.action;

-- name: AddBulkItemDeletedKey :exec
-- Records, with its audit entry, a client secret a bulk action's cleanup
-- deleted, on the app registration's row.
UPDATE bulk_action_items
SET done_key_ids = array_append(done_key_ids, @key_id::uuid)
WHERE bulk_action_id = @bulk_action_id AND object_id = @app_registration_id AND NOT (@key_id::uuid = ANY (done_key_ids));

-- name: AddBulkItemFailedKey :exec
-- Records a client secret a bulk action's cleanup surely didn't delete,
-- and won't try again, with why, on the app registration's row.
UPDATE bulk_action_items
SET failed_key_ids = CASE WHEN @key_id::uuid = ANY (failed_key_ids) THEN failed_key_ids ELSE array_append(failed_key_ids, @key_id::uuid) END,
    message = @message
WHERE bulk_action_id = @bulk_action_id AND object_id = @app_registration_id;

-- name: AddBulkItemUnconfirmedKey :exec
-- Records a client secret a bulk action's cleanup gave up telling about,
-- which may have been deleted, with why, on the app registration's row.
UPDATE bulk_action_items
SET unconfirmed_key_ids = CASE WHEN @key_id::uuid = ANY (unconfirmed_key_ids) THEN unconfirmed_key_ids
        ELSE array_append(unconfirmed_key_ids, @key_id::uuid) END,
    message = @message
WHERE bulk_action_id = @bulk_action_id AND object_id = @app_registration_id;

-- name: ListExpiredKeyIDs :many
-- The key IDs of an app registration's client secrets that expired, by the
-- mirror, at or before expired_before: those Clean up expired asks for in
-- bulk, each then checked as one asked for on its own is.
SELECT key_id FROM client_secrets
WHERE app_registration_id = @app_registration_id AND end_at <= @expired_before
ORDER BY end_at, key_id;

-- name: ListRunningBulkActionIDs :many
-- Every running bulk action, and every stopped one with rows still running:
-- the sweep makes sure each has a job.
SELECT id FROM bulk_actions
WHERE status = 'running' OR (status = 'stopped' AND ended_at IS NULL)
ORDER BY id;
