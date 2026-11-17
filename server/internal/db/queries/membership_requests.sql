-- Membership requests. Every query takes the Organization's ID. Changes run
-- under LockOrganization, in package tenancy.

-- name: InsertMembershipRequest :one
-- The unique index on pending requests refuses an Account's second pending
-- request to join the same Team.
INSERT INTO membership_requests (organization_id, team_id, team_name, requested_by, message)
VALUES (@organization_id, @team_id, @team_name, @requested_by, sqlc.narg(message)::text)
RETURNING *;

-- name: GetMembershipRequestForUpdate :one
SELECT * FROM membership_requests
WHERE organization_id = @organization_id AND id = @id
FOR UPDATE;

-- name: ListJoinedPendingMembershipRequestsForUpdate :many
-- The Organization's pending Membership requests whose requester is on the
-- Team already, locked: someone added them directly, so they're approved
-- automatically. A pending request's requester is never on its Team
-- otherwise.
SELECT r.* FROM membership_requests r
JOIN team_members tm ON tm.team_id = r.team_id AND tm.account_id = r.requested_by
WHERE r.organization_id = @organization_id AND r.status = 'pending'
ORDER BY r.created_at, r.id
FOR UPDATE OF r;

-- name: ListPendingMembershipRequestsOfTeamForUpdate :many
-- A Team's pending Membership requests, locked, so deleting the Team can
-- cancel them.
SELECT * FROM membership_requests
WHERE organization_id = @organization_id AND team_id = @team_id AND status = 'pending'
ORDER BY created_at, id
FOR UPDATE;

-- name: ListPendingMembershipRequestsByForUpdate :many
-- An Account's pending Membership requests in the Organization, locked, so
-- removing it from the Organization can cancel them.
SELECT * FROM membership_requests
WHERE organization_id = @organization_id AND requested_by = @requested_by AND status = 'pending'
ORDER BY created_at, id
FOR UPDATE;

-- name: DecideMembershipRequest :one
-- Decides a pending Membership request. No row means it isn't pending.
UPDATE membership_requests
SET status = @status, decided_at = now(), decided_by = sqlc.narg(decided_by)::uuid,
    reason = sqlc.narg(reason)::text, automatic = @automatic
WHERE organization_id = @organization_id AND id = @id AND status = 'pending'
RETURNING *;

-- name: ListMembershipRequests :many
-- The Organization's Membership requests, as the Requests view shows them:
-- pending ones oldest first, or decided ones newest first. Only the one
-- with id, and only those for team_id, if they're given. Unless all_teams
-- is set, only those for the given Teams or that the given Account made:
-- an Organization member who isn't an Organization admin sees the
-- requests to join the Teams they own, and their own.
SELECT r.id, r.team_id, r.team_name, r.requested_by, r.message, r.status,
    r.created_at, r.decided_at, r.decided_by, r.reason, r.automatic,
    requester.display_name AS requested_by_name, decider.display_name AS decided_by_name
FROM membership_requests r
LEFT JOIN accounts requester ON requester.id = r.requested_by
LEFT JOIN accounts decider ON decider.id = r.decided_by
WHERE r.organization_id = @organization_id
  AND (r.status = 'pending') = sqlc.arg(pending)::boolean
  AND (sqlc.narg(id)::uuid IS NULL OR r.id = sqlc.narg(id)::uuid)
  AND (sqlc.narg(team_id)::uuid IS NULL OR r.team_id = sqlc.narg(team_id)::uuid)
  AND (sqlc.arg(all_teams)::boolean
       OR r.team_id = ANY (sqlc.arg(team_ids)::uuid[])
       OR r.requested_by = sqlc.arg(account_id)::uuid)
ORDER BY
    CASE WHEN sqlc.arg(pending)::boolean THEN r.created_at END ASC,
    CASE WHEN NOT sqlc.arg(pending)::boolean THEN r.decided_at END DESC,
    r.id
LIMIT sqlc.arg(max_rows)::integer;

-- name: ListMyPendingMembershipRequests :many
-- The Account's own pending Membership requests in the Organization, by
-- Team, for the list of Teams.
SELECT id, team_id, created_at FROM membership_requests
WHERE organization_id = @organization_id AND requested_by = @requested_by AND status = 'pending';

-- name: ListOwnedTeamIDs :many
-- The Teams an Account is a Team owner of in the Organization.
SELECT team_id FROM team_members
WHERE organization_id = @organization_id AND account_id = @account_id AND role = 'owner';

-- name: CountTeamOwners :one
SELECT count(*) FROM team_members
WHERE organization_id = @organization_id AND team_id = @team_id AND role = 'owner';

-- name: GetAccountAddresses :one
-- Where to email an Account: its email, or else its UPN, as the
-- notification recipients' queries pick.
SELECT email, upn FROM accounts WHERE id = $1;

-- name: MemberRequestedTeamRecently :one
-- Whether the Account asked to join the Team in the last window_secs
-- seconds.
SELECT EXISTS (
    SELECT 1 FROM membership_requests
    WHERE organization_id = @organization_id AND requested_by = @requested_by AND team_id = @team_id
      AND created_at > now() - make_interval(secs => sqlc.arg(window_secs)::integer)
)::boolean;
