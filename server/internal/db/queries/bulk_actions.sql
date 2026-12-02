-- Bulk actions (package bulk). Preparing one inserts its rows with a query
-- built from the list's own filter (bulk.Service.Prepare), not here.

-- name: InsertBulkAction :exec
INSERT INTO bulk_actions (id, organization_id, account_id, action, selection, expired_before)
VALUES (@id, @organization_id, @account_id, @action, @selection, @expired_before);

-- name: GetBulkAction :one
-- One of the Organization's bulk actions, with who prepared it and who
-- stopped it, by name.
SELECT b.id, b.organization_id, b.account_id, b.action, b.selection, b.status, b.prepared_at, b.started_at,
    b.stopped_at, b.stopped_by, b.ended_at, b.team_id, b.team_name, b.owners_read_at,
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
    b.stopped_at, b.stopped_by, b.ended_at, b.team_id, b.team_name, b.owners_read_at,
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
    coalesce(sum((SELECT count(*) FROM jsonb_each(outcomes) o WHERE o.value->>'state' = 'deleted')), 0)::integer AS deleted
FROM bulk_action_items
WHERE bulk_action_id = @bulk_action_id
GROUP BY state;

-- name: CountBulkActionSkips :many
-- A bulk action's skipped rows, by reason and what the reason says, and
-- whether they were skipped as it ran, which finished them, rather than as
-- it was prepared, the most first.
SELECT reason::text AS reason, coalesce(message, '')::text AS message, (finished_at IS NOT NULL)::boolean AS as_it_ran,
    count(*)::integer AS rows
FROM bulk_action_items
WHERE bulk_action_id = @bulk_action_id AND state = 'skipped'
GROUP BY reason, message, finished_at IS NOT NULL
ORDER BY count(*) DESC, reason, message, finished_at IS NOT NULL;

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
-- Starts a prepared bulk action, for team_id's Team, named team_name, if
-- its action is for one (a Claim's or a Request's), with a Request's
-- justification, or an Approve's or a Deny's reason, if it was given one. A
-- team_members.remove keeps the Team it was prepared for (SetBulkActionTeam).
UPDATE bulk_actions SET status = 'running', started_at = now(),
    team_id = coalesce(sqlc.narg(team_id), team_id), team_name = coalesce(sqlc.narg(team_name), team_name),
    justification = sqlc.narg(justification), reason = sqlc.narg(reason)
WHERE id = @id AND status = 'prepared';

-- name: SetBulkActionOwnersReadAt :exec
-- Records, for a Team owner's Claim as it's prepared, when Lookout's last
-- sync read the Entra owners its waiting rows were checked against: the
-- oldest of their Entra tenants'.
UPDATE bulk_actions b SET owners_read_at = (
    SELECT min(t.owners_refreshed_at)
    FROM bulk_action_items i
    JOIN entra_tenants t ON t.tenant_id = i.entra_tenant_id AND t.organization_id = b.organization_id
    WHERE i.bulk_action_id = b.id AND i.state = 'waiting'
)
WHERE b.id = @id;

-- name: StopBulkAction :exec
UPDATE bulk_actions SET status = 'stopped', stopped_at = now(), stopped_by = @stopped_by
WHERE id = @id AND status = 'running';

-- name: MarkBulkItemsNotStarted :execrows
-- Marks a stopped bulk action's rows that hadn't started: those waiting,
-- and those a job took that never asked for anything and that no job holds
-- now, such as one whose job died first, or whose ask failed and waits to
-- try again. A row a job holds that hasn't asked yet finds the bulk action
-- stopped as it asks.
UPDATE bulk_action_items SET state = 'not_started', not_before = NULL, lease_until = NULL, finished_at = now()
WHERE bulk_action_id = @bulk_action_id
  AND (state = 'waiting' OR (state = 'running' AND asked_at IS NULL AND (lease_until IS NULL OR lease_until < now())));

-- name: DeleteBulkAction :exec
DELETE FROM bulk_actions WHERE id = @id;

-- name: ListBulkActionItems :many
-- A page of a bulk action's rows, in the list's order, after position
-- after: those in state, unless it's NULL, and with reason, unless it's
-- NULL. Each has its Entra tenant's name, while the Organization still
-- has the tenant.
SELECT i.position, i.object_id, i.object_kind, i.name, i.entra_tenant_id, i.state, i.reason, i.message, i.writes,
    i.attempts, i.not_before, i.outcomes, i.finished_at, i.takes, t.display_name AS entra_tenant_name
FROM bulk_action_items i
JOIN bulk_actions b ON b.id = i.bulk_action_id
LEFT JOIN entra_tenants t ON t.tenant_id = i.entra_tenant_id AND t.organization_id = b.organization_id
WHERE i.bulk_action_id = @bulk_action_id AND i.position > @after
  AND (sqlc.narg(state)::text IS NULL OR i.state = sqlc.narg(state)::text)
  AND (sqlc.narg(reason)::text IS NULL OR i.reason = sqlc.narg(reason)::text)
ORDER BY i.position
LIMIT @max_rows;

-- name: PurgeBulkActions :execrows
-- Deletes, with their rows, the bulk actions prepared and never started
-- before prepared_before, and those that ended before ended_before.
DELETE FROM bulk_actions
WHERE (status = 'prepared' AND prepared_at < @prepared_before::timestamptz)
   OR (ended_at IS NOT NULL AND ended_at < @ended_before::timestamptz);

-- name: GetBulkActionToRun :one
-- What the job needs of a bulk action: its Organization, the Account it
-- runs as, its action and status, the Team a Claim or a Request is for, a
-- Request's justification, and an Approve's or a Deny's reason.
SELECT id, organization_id, account_id, action, status, expired_before, ended_at, team_id, team_name, justification, reason
FROM bulk_actions
WHERE id = @id;

-- name: NextBulkItem :one
-- The next row a job may do, in the list's order, locked: one waiting while
-- the action runs, or one already running whose lease has run out or that
-- waits for its next try, once it's due, even after a Stop, as a row that
-- started finishes. Not one of spent_tenants', whose budgets are spent.
SELECT position, object_id, object_kind, name, entra_tenant_id, state, writes, key_ids, attempts, retries, asked_at,
    (SELECT count(*) FROM jsonb_object_keys(outcomes))::integer AS settled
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
-- A bulk action's row, and how many of its cleanups a job has decided to
-- delete and not yet settled.
SELECT i.position, i.object_id, i.name, i.entra_tenant_id, i.state, i.writes, i.attempts, i.lease_until, i.outcomes,
    (SELECT count(*) FROM expired_client_secret_cleanups c
     WHERE c.bulk_action_id = i.bulk_action_id AND c.app_registration_id = i.object_id
       AND c.requested_at IS NOT NULL AND c.deleting_at IS NOT NULL)::integer AS decided
FROM bulk_action_items i
WHERE i.bulk_action_id = @bulk_action_id AND i.position = @position;

-- name: FinishBulkItem :execrows
-- Records a row's outcome, if the job that took it, by its attempt, still
-- holds it.
UPDATE bulk_action_items
SET state = @state, reason = sqlc.narg(reason), message = sqlc.narg(message), lease_until = NULL, not_before = NULL,
    finished_at = now()
WHERE bulk_action_id = @bulk_action_id AND position = @position AND state = 'running' AND attempts = @attempts;

-- name: RetryBulkItem :execrows
-- Lets go of a row whose work isn't finished, to be taken again from
-- not_before, if the job that took it still holds it: with retry, as one
-- more try that failed in a way that may pass, and otherwise waiting on
-- what it asked for. message is its progress, never what came of a client
-- secret, which outcomes keeps.
UPDATE bulk_action_items
SET lease_until = NULL, not_before = @not_before, message = sqlc.narg(message),
    retries = retries + CASE WHEN sqlc.arg(retry)::boolean THEN 1 ELSE 0 END
WHERE bulk_action_id = @bulk_action_id AND position = @position AND state = 'running' AND attempts = @attempts;

-- name: BulkCleanupsQueued :one
-- Whether any cleanup a bulk action asked for of the app registration's
-- client secrets is still queued, and whether any of those keeps a decision
-- that Lookout can't tell was carried out yet.
SELECT count(*)::integer AS queued, count(*) FILTER (WHERE deleting_at IS NOT NULL)::integer AS decided,
    coalesce(max(tries), 0)::integer AS tries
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

-- name: RecordBulkItemOutcome :exec
-- Records what came of one client secret of a bulk action's row, by key ID,
-- replacing what was recorded of it before: in the transaction that audits
-- its deletion, or records why it wasn't (package bindings).
UPDATE bulk_action_items
SET outcomes = outcomes || jsonb_build_object(@key_id::text, @outcome::jsonb)
WHERE bulk_action_id = @bulk_action_id AND object_id = @app_registration_id;

-- name: MarkBulkItemAsked :execrows
-- Records that a bulk action's row has asked for its client secrets'
-- cleanups, once only, and what it left and why, by key ID, in the
-- transaction that asks. A row that has asked already isn't changed.
UPDATE bulk_action_items
SET asked_at = now(), outcomes = outcomes || @skipped::jsonb
WHERE bulk_action_id = @bulk_action_id AND object_id = @app_registration_id AND asked_at IS NULL;

-- name: LockBulkActionStatus :one
-- A bulk action's status, with its row locked for share until the
-- transaction ends, so a Stop waits for a row that's asking, or the row
-- sees it stopped.
SELECT status FROM bulk_actions WHERE id = @id FOR SHARE;

-- name: FailBulkCleanups :many
-- Ends, as failed with why, the cleanups a bulk action asked for, of one app
-- registration's client secrets or with it NULL of every one's, that are
-- still queued, that no job holds and that no job has decided to delete:
-- the bulk action stopped, or its row gave up. They stay on the app
-- registration's page, saying why. Those a job holds or has decided to
-- delete are left to settle, as each must be recorded. It locks them in one
-- order, so a Stop, a row giving up and an ask never deadlock, and returns
-- which.
WITH ending AS (
    SELECT c.app_registration_id, c.key_id
    FROM expired_client_secret_cleanups c
    WHERE c.bulk_action_id = @bulk_action_id
      AND (sqlc.narg(app_registration_id)::uuid IS NULL OR c.app_registration_id = sqlc.narg(app_registration_id)::uuid)
      AND c.requested_at IS NOT NULL AND c.deleting_at IS NULL AND (c.lease_until IS NULL OR c.lease_until < now())
    ORDER BY c.app_registration_id, c.key_id
    FOR UPDATE
)
UPDATE expired_client_secret_cleanups c
SET requested_at = NULL, cleanup_error = @cleanup_error, failed_at = now()
FROM ending e
WHERE c.app_registration_id = e.app_registration_id AND c.key_id = e.key_id
RETURNING c.app_registration_id, c.key_id;

-- name: ListRunningBulkActionIDs :many
-- Every running bulk action, and every stopped one with rows still running:
-- the sweep makes sure each has a job.
SELECT id FROM bulk_actions
WHERE status = 'running' OR (status = 'stopped' AND ended_at IS NULL)
ORDER BY id;

-- name: MarkBulkRequestDecided :execrows
-- Records that a bulk Approve's, Deny's or Cancel's row has decided or
-- cancelled its request, once only, in the transaction that does, so a row
-- taken again after a crash knows. A row that has already isn't changed.
UPDATE bulk_action_items
SET asked_at = now()
WHERE bulk_action_id = @bulk_action_id AND object_id = @request_id AND asked_at IS NULL;

-- name: CountBulkActionWaitingKinds :one
-- How many of an action on requests' rows still to do are claim requests,
-- and how many Membership requests: what its dialog says becomes of them.
SELECT count(*) FILTER (WHERE object_kind = 'claim')::integer AS claim,
    count(*) FILTER (WHERE object_kind = 'membership')::integer AS membership
FROM bulk_action_items
WHERE bulk_action_id = @bulk_action_id AND state = 'waiting';

-- name: MarkBulkItemActed :execrows
-- Records that a bulk action's row has done its one thing, such as
-- deleting its Team, once only, in the transaction that does it, so a row
-- taken again after a crash knows. A row that has already isn't changed.
UPDATE bulk_action_items
SET asked_at = now()
WHERE bulk_action_id = @bulk_action_id AND object_id = @object_id AND asked_at IS NULL;

-- name: SumBulkTeamTakes :one
-- What a bulk Delete's rows still to do take with them, as they were
-- prepared: their members, their claims, the Rotation bindings on the app
-- registrations they claim, and their pending requests.
SELECT coalesce(sum((takes->>'members')::integer), 0)::integer AS members,
    coalesce(sum((takes->>'claims')::integer), 0)::integer AS claims,
    coalesce(sum((takes->>'bindings')::integer), 0)::integer AS bindings,
    coalesce(sum((takes->>'requests')::integer), 0)::integer AS requests
FROM bulk_action_items
WHERE bulk_action_id = @bulk_action_id AND state = 'waiting';

-- name: GetOnlyWaitingBulkItemName :one
-- The name of a bulk action's one row still to do, as it was prepared:
-- what a bulk Delete of one Team asks to be typed, as one Delete Team does.
SELECT name FROM bulk_action_items
WHERE bulk_action_id = @bulk_action_id AND state = 'waiting'
ORDER BY position
LIMIT 1;

-- name: SetBulkActionTeam :exec
-- Records the Team a team_members.remove is of, as it's prepared: the Team
-- whose member list it was chosen from.
UPDATE bulk_actions SET team_id = sqlc.narg(team_id), team_name = sqlc.narg(team_name)
WHERE id = @id AND status = 'prepared';
