-- Claims and claim requests (ADR-0004). Every query takes the
-- Organization's ID. Changes run under LockOrganization, in package claims.

-- name: GetActorEntraIdentity :one
-- The acting Account's home Entra identity, which a direct claim compares
-- with the app registration's Entra owners.
SELECT entra_tenant_id, entra_object_id FROM accounts WHERE id = $1;

-- name: LockAppRegistrationForClaim :one
-- Locks one of the Organization's app registrations against being dropped
-- or changed while it's claimed, released or requested.
SELECT id FROM app_registrations
WHERE organization_id = @organization_id AND id = @id
FOR SHARE;

-- name: InsertClaim :one
-- Claims an app registration for a Team. The primary key refuses a second
-- claim of the same app registration.
INSERT INTO claims (app_registration_id, organization_id, team_id, method, claimed_by)
VALUES (@app_registration_id, @organization_id, @team_id, @method, @claimed_by)
RETURNING *;

-- name: GetClaimForUpdate :one
-- One of the Organization's claims, with its Team's name, locked so it can
-- be released.
SELECT claims.*, teams.name AS team_name
FROM claims
JOIN teams ON teams.id = claims.team_id
WHERE claims.organization_id = @organization_id AND claims.app_registration_id = @app_registration_id
FOR UPDATE OF claims;

-- name: DeleteClaim :execrows
DELETE FROM claims WHERE organization_id = @organization_id AND app_registration_id = @app_registration_id;

-- name: ListTeamClaimsForUpdate :many
-- Every app registration a Team claims, locked, so deleting the Team can
-- release them.
SELECT app_registration_id FROM claims
WHERE organization_id = @organization_id AND team_id = @team_id
ORDER BY app_registration_id
FOR UPDATE;

-- name: InsertClaimRequest :one
-- The unique index on pending requests refuses a Team's second pending
-- request for the same app registration.
-- bulk_action_id is the bulk Request that submits it, if one does.
INSERT INTO claim_requests (organization_id, app_registration_id, team_id, team_name, requested_by, justification, bulk_action_id)
VALUES (@organization_id, @app_registration_id, @team_id, @team_name, @requested_by, @justification, sqlc.narg(bulk_action_id))
RETURNING *;

-- name: GetClaimRequestForUpdate :one
SELECT * FROM claim_requests
WHERE organization_id = @organization_id AND id = @id
FOR UPDATE;

-- name: ListPendingClaimRequestsOfAppForUpdate :many
-- The pending claim requests for one app registration, locked, so a claim
-- of it can decide them.
SELECT * FROM claim_requests
WHERE organization_id = @organization_id AND app_registration_id = @app_registration_id AND status = 'pending'
ORDER BY created_at, id
FOR UPDATE;

-- name: ListPendingClaimRequestsOfTeamForUpdate :many
-- A Team's pending claim requests, locked, so deleting the Team can cancel
-- them.
SELECT claim_requests.*, a.display_name AS app_registration_name, a.entra_tenant_id
FROM claim_requests
JOIN app_registrations a ON a.id = claim_requests.app_registration_id
WHERE claim_requests.organization_id = @organization_id AND claim_requests.team_id = @team_id
  AND claim_requests.status = 'pending'
ORDER BY claim_requests.created_at, claim_requests.id
FOR UPDATE OF claim_requests;

-- name: DecideClaimRequest :one
-- Decides a pending claim request. No row means it isn't pending.
UPDATE claim_requests
SET status = @status, decided_at = now(), decided_by = sqlc.narg(decided_by)::uuid,
    reason = sqlc.narg(reason)::text, automatic = @automatic
WHERE organization_id = @organization_id AND id = @id AND status = 'pending'
RETURNING *;

-- name: ListClaimRequests :many
-- The Organization's claim requests, as the Requests view and an app
-- registration's page show them: pending ones oldest first, or decided
-- ones newest first. Only the one with id, and only those for
-- app_registration_id, if they're given. Unless all_teams is set, only
-- those of the given Teams or that the given Account made: an
-- Organization member who isn't an Organization admin sees only their own
-- Teams' requests.
SELECT r.id, r.app_registration_id, r.team_id, r.team_name, r.requested_by, r.justification, r.status,
    r.created_at, r.decided_at, r.decided_by, r.reason, r.automatic,
    a.display_name AS app_registration_name, a.app_id, a.entra_tenant_id,
    requester.display_name AS requested_by_name, decider.display_name AS decided_by_name
FROM claim_requests r
JOIN app_registrations a ON a.id = r.app_registration_id
LEFT JOIN accounts requester ON requester.id = r.requested_by
LEFT JOIN accounts decider ON decider.id = r.decided_by
WHERE r.organization_id = @organization_id
  AND (r.status = 'pending') = sqlc.arg(pending)::boolean
  AND (sqlc.narg(id)::uuid IS NULL OR r.id = sqlc.narg(id)::uuid)
  AND (sqlc.narg(app_registration_id)::uuid IS NULL OR r.app_registration_id = sqlc.narg(app_registration_id)::uuid)
  AND (sqlc.arg(all_teams)::boolean
       OR r.team_id = ANY (sqlc.arg(team_ids)::uuid[])
       OR r.requested_by = sqlc.arg(account_id)::uuid)
ORDER BY
    CASE WHEN sqlc.arg(pending)::boolean THEN r.created_at END ASC,
    CASE WHEN NOT sqlc.arg(pending)::boolean THEN r.decided_at END DESC,
    r.id
LIMIT sqlc.arg(max_rows)::integer;

-- name: ListAccountTeamIDs :many
-- The Teams an Account is on in the Organization.
SELECT team_id FROM team_members WHERE organization_id = $1 AND account_id = $2;

-- name: GetClaimingTeamRole :one
-- The Account's role in the Team that claims the app registration, with
-- the claim locked, so it can't be released while a Note is saved on the
-- strength of it. No row means the app registration is unclaimed or the
-- Account isn't on its Team.
SELECT team_members.role
FROM claims
JOIN team_members ON team_members.team_id = claims.team_id AND team_members.account_id = @account_id
WHERE claims.organization_id = @organization_id AND claims.app_registration_id = @app_registration_id
FOR SHARE OF claims, team_members;

-- name: GetAppRegistrationActivityAccess :one
-- Whether the Account is on the Team that claims the app registration now,
-- which lets it read the app registration's Activity. No row means the
-- Organization has no such app registration.
SELECT EXISTS (
    SELECT 1 FROM claims
    JOIN team_members ON team_members.team_id = claims.team_id AND team_members.account_id = @account_id
    WHERE claims.organization_id = @organization_id AND claims.app_registration_id = app_registrations.id
)::boolean AS on_claiming_team
FROM app_registrations
WHERE app_registrations.organization_id = @organization_id AND app_registrations.id = @app_registration_id;

-- name: GetRecentRequestsBy :one
-- How many Requests, claim requests, Membership requests and Transfer
-- requests together, an Account submitted in the Organization in the last window_secs seconds,
-- and how many whole seconds until the oldest of them leaves the window.
-- Every kind shares one budget. A bulk Request counts once, as it started
-- (D11), and the claim requests its rows submitted not at all.
WITH recent AS (
    SELECT c.created_at FROM claim_requests c
    WHERE c.organization_id = sqlc.arg(organization_id)::uuid AND c.requested_by = sqlc.arg(requested_by)::uuid
      AND c.created_at > now() - make_interval(secs => sqlc.arg(window_secs)::integer)
      AND c.bulk_action_id IS NULL
    UNION ALL
    SELECT b.started_at FROM bulk_actions b
    WHERE b.organization_id = sqlc.arg(organization_id)::uuid AND b.account_id = sqlc.arg(requested_by)::uuid
      AND b.action = 'app_registrations.request'
      AND b.started_at > now() - make_interval(secs => sqlc.arg(window_secs)::integer)
    UNION ALL
    SELECT m.created_at FROM membership_requests m
    WHERE m.organization_id = sqlc.arg(organization_id)::uuid AND m.requested_by = sqlc.arg(requested_by)::uuid
      AND m.created_at > now() - make_interval(secs => sqlc.arg(window_secs)::integer)
    UNION ALL
    SELECT t.created_at FROM transfer_requests t
    WHERE t.organization_id = sqlc.arg(organization_id)::uuid AND t.requested_by = sqlc.arg(requested_by)::uuid
      AND t.created_at > now() - make_interval(secs => sqlc.arg(window_secs)::integer)
)
SELECT count(*)::integer AS submitted,
    greatest(ceil(extract(epoch FROM
        coalesce(min(recent.created_at), now()) + make_interval(secs => sqlc.arg(window_secs)::integer) - now())), 1)::integer AS retry_after_seconds
FROM recent;

-- name: TeamRequestedRecently :one
-- Whether the Team submitted a claim request for the app registration in
-- the last window_secs seconds.
SELECT EXISTS (
    SELECT 1 FROM claim_requests
    WHERE organization_id = @organization_id AND team_id = @team_id AND app_registration_id = @app_registration_id
      AND created_at > now() - make_interval(secs => sqlc.arg(window_secs)::integer)
)::boolean;

-- Transfers (#408): a claimed app registration moving to another Team,
-- with its Rotation bindings, exemptions and Notes.

-- name: ListTransferBindings :many
-- An app registration's Rotation bindings as a transfer to the Team
-- to_team_id lists them, oldest first: each one's own values, its state,
-- the Registered vault it's on, if it's on one, and whether that vault is
-- shared with the receiving Team: false for an unregistered vault, which
-- isn't shared with anyone.
SELECT b.id, b.vault_uri, b.key_vault_secret_name, b.state,
    b.lifetime_days, b.rotation_threshold_days, b.heads_up_offset_days, b.deletion_warning_offset_days, b.grace_period_days,
    b.registered_vault_id, v.name AS registered_vault_name,
    coalesce(v.shared_with_all_teams OR EXISTS (
        SELECT 1 FROM registered_vault_teams s
        WHERE s.registered_vault_id = v.id AND s.organization_id = v.organization_id AND s.team_id = @to_team_id
    ), false)::boolean AS vault_shared
FROM rotation_bindings b
LEFT JOIN registered_vaults v ON v.id = b.registered_vault_id AND v.organization_id = b.organization_id
WHERE b.organization_id = @organization_id AND b.app_registration_id = @app_registration_id
ORDER BY b.created_at, b.id;

-- name: CountExemptionsOfApp :one
-- How many exemptions an app registration has: its own and its client
-- secrets'.
SELECT count(*)::integer FROM exemptions
WHERE organization_id = @organization_id AND app_registration_id = @app_registration_id;

-- name: ClearAppBindingOverrides :execrows
-- Clears, from an app registration's Rotation bindings, their own values of
-- those the flags name: on a transfer, the values its receiving Team
-- Locks, as locking a Team default clears them (ClearTeamLockedBindingOverrides).
UPDATE rotation_bindings b SET
    lifetime_days = CASE WHEN @lifetime::boolean THEN NULL ELSE b.lifetime_days END,
    rotation_threshold_days = CASE WHEN @rotation_threshold::boolean THEN NULL ELSE b.rotation_threshold_days END,
    heads_up_offset_days = CASE WHEN @heads_up_offset::boolean THEN NULL ELSE b.heads_up_offset_days END,
    deletion_warning_offset_days = CASE WHEN @deletion_warning_offset::boolean THEN NULL ELSE b.deletion_warning_offset_days END,
    grace_period_days = CASE WHEN @grace_period::boolean THEN NULL ELSE b.grace_period_days END
WHERE b.organization_id = @organization_id AND b.app_registration_id = @app_registration_id
  AND ((@lifetime::boolean AND b.lifetime_days IS NOT NULL)
    OR (@rotation_threshold::boolean AND b.rotation_threshold_days IS NOT NULL)
    OR (@heads_up_offset::boolean AND b.heads_up_offset_days IS NOT NULL)
    OR (@deletion_warning_offset::boolean AND b.deletion_warning_offset_days IS NOT NULL)
    OR (@grace_period::boolean AND b.grace_period_days IS NOT NULL));

-- name: TransferClaim :execrows
-- Moves a claim from the Team from_team_id to the Team to_team_id, which
-- now claims the app registration by transfer, as of now. Its exemptions
-- follow, by their foreign key's ON UPDATE CASCADE. No row means the claim
-- isn't the giving Team's any more.
UPDATE claims SET team_id = @to_team_id, method = 'transfer', claimed_by = @claimed_by, claimed_at = now()
WHERE organization_id = @organization_id AND app_registration_id = @app_registration_id AND team_id = @from_team_id;
