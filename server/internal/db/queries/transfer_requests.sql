-- Transfer requests (#408): a Team asking another to take an app
-- registration it claims. Package claims changes them under the
-- Organization's lock.

-- name: InsertTransferRequest :one
INSERT INTO transfer_requests (organization_id, app_registration_id, from_team_id, from_team_name, to_team_id, to_team_name,
    requested_by, note)
VALUES (@organization_id, @app_registration_id, @from_team_id, @from_team_name, @to_team_id, @to_team_name,
    @requested_by, @note)
RETURNING *;

-- name: GetTransferRequest :one
SELECT * FROM transfer_requests WHERE organization_id = @organization_id AND id = @id;

-- name: GetTransferRequestForUpdate :one
SELECT * FROM transfer_requests WHERE organization_id = @organization_id AND id = @id FOR UPDATE;

-- name: DecideTransferRequest :one
-- Accepts, declines or cancels a pending Transfer request. It returns no
-- row if the request isn't pending.
UPDATE transfer_requests
SET status = @status, decided_at = now(), decided_by = @decided_by, reason = @reason, automatic = @automatic
WHERE organization_id = @organization_id AND id = @id AND status = 'pending'
RETURNING *;

-- name: GetPendingTransferRequestOfApp :one
-- The app registration's pending Transfer request, with its sender's
-- name, as the app registration's page shows it.
SELECT r.*, requester.display_name AS requested_by_name
FROM transfer_requests r
LEFT JOIN accounts requester ON requester.id = r.requested_by
WHERE r.organization_id = @organization_id AND r.app_registration_id = @app_registration_id AND r.status = 'pending';

-- name: ListPendingTransferRequestsOfAppForUpdate :many
SELECT * FROM transfer_requests
WHERE organization_id = @organization_id AND app_registration_id = @app_registration_id AND status = 'pending'
ORDER BY created_at, id
FOR UPDATE;

-- name: ListPendingTransferRequestsOfTeamForUpdate :many
-- The pending Transfer requests from the Team or to it.
SELECT * FROM transfer_requests
WHERE organization_id = @organization_id AND status = 'pending'
  AND (from_team_id = sqlc.arg(team_id)::uuid OR to_team_id = sqlc.arg(team_id)::uuid)
ORDER BY created_at, id
FOR UPDATE;

-- name: GetTransferRequestListed :one
-- One Transfer request, with its app registration and the names of who
-- sent and decided it, as the Requests view lists it.
SELECT r.*, a.display_name AS app_registration_name, a.app_id, a.entra_tenant_id,
    requester.display_name AS requested_by_name, decider.display_name AS decided_by_name
FROM transfer_requests r
JOIN app_registrations a ON a.id = r.app_registration_id AND a.organization_id = r.organization_id
LEFT JOIN accounts requester ON requester.id = r.requested_by
LEFT JOIN accounts decider ON decider.id = r.decided_by
WHERE r.organization_id = @organization_id AND r.id = @id;
