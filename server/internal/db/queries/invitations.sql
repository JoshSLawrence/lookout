-- name: CreateInvitation :one
INSERT INTO invitations (organization_id, email, role, invited_by, expires_at)
VALUES ($1, $2, $3, $4, now() + make_interval(secs => sqlc.arg(lifetime_seconds)::integer))
RETURNING *;

-- name: GetPendingInvitationForEmail :one
-- The Organization's pending Invitation to an address, expired or not.
SELECT * FROM invitations
WHERE organization_id = $1 AND lower(email) = lower(sqlc.arg(email)::text) AND status = 'pending';

-- name: IsMemberByUPN :one
-- Whether an Account whose verified UPN is the address is already a member
-- of the Organization.
SELECT EXISTS (
    SELECT 1 FROM organization_members
    JOIN accounts ON accounts.id = organization_members.account_id
    WHERE organization_members.organization_id = $1
      AND lower(accounts.upn) = lower(sqlc.arg(email)::text)
)::boolean;

-- name: GetInvitation :one
SELECT invitations.*, inviter.display_name AS invited_by_name
FROM invitations
JOIN accounts inviter ON inviter.id = invitations.invited_by
WHERE invitations.organization_id = $1 AND invitations.id = $2;

-- name: ResendInvitation :one
-- Starts a pending Invitation's 14 days again, whether or not it has
-- expired.
UPDATE invitations SET
    sent_at = now(),
    expires_at = now() + make_interval(secs => sqlc.arg(lifetime_seconds)::integer)
WHERE organization_id = $1 AND id = $2 AND status = 'pending'
RETURNING *;

-- name: SetInvitationRole :one
-- Changes the role a pending Invitation gives, whether or not it has
-- expired, and nothing else about it.
UPDATE invitations SET role = $3
WHERE organization_id = $1 AND id = $2 AND status = 'pending'
RETURNING *;

-- name: RevokeInvitation :one
UPDATE invitations SET status = 'revoked', responded_at = now()
WHERE organization_id = $1 AND id = $2 AND status = 'pending'
RETURNING *;

-- name: ListInvitationsForUPN :many
-- Pending, unexpired Invitations addressed to an Account's verified UPN,
-- ignoring case.
SELECT invitations.*, organizations.slug AS organization_slug, organizations.name AS organization_name,
    inviter.display_name AS invited_by_name
FROM invitations
JOIN organizations ON organizations.id = invitations.organization_id
JOIN accounts inviter ON inviter.id = invitations.invited_by
WHERE invitations.status = 'pending'
  AND invitations.expires_at > now()
  AND lower(invitations.email) = lower(sqlc.arg(upn)::text)
ORDER BY invitations.created_at, invitations.id;

-- name: LockInvitationOrganization :one
-- LockOrganization for accepting an Invitation: locks the Organization of a
-- pending Invitation addressed to an Account's verified UPN, and nothing
-- for anyone else's. It comes before GetInvitationForUPN's lock on the
-- Invitation, as every change to an Invitation takes the Organization's
-- lock first, so the two never wait for each other.
SELECT organizations.id FROM organizations
JOIN invitations ON invitations.organization_id = organizations.id
WHERE invitations.id = $1
  AND invitations.status = 'pending'
  AND lower(invitations.email) = lower(sqlc.arg(upn)::text)
FOR UPDATE OF organizations;

-- name: GetInvitationForUPN :one
-- A pending Invitation addressed to an Account's verified UPN, expired or not,
-- locked so that it's answered once.
SELECT invitations.*, (expires_at <= now())::boolean AS expired FROM invitations
WHERE id = $1
  AND status = 'pending'
  AND lower(email) = lower(sqlc.arg(upn)::text)
FOR UPDATE;

-- name: RespondToInvitation :exec
UPDATE invitations SET status = sqlc.arg(status)::text, responded_at = now(), responded_by = sqlc.arg(account_id)::uuid
WHERE id = $1 AND status = 'pending';

-- name: SignInGateAdmits :one
-- Whether someone who isn't a config-listed Platform operator may sign in:
-- they hold a Platform operator grant, they're an Organization member, or a
-- pending, unexpired Invitation is addressed to their verified UPN, ignoring
-- case. A NULL upn matches no Invitation.
SELECT (
    EXISTS (
        SELECT 1 FROM accounts
        JOIN platform_operator_grants ON platform_operator_grants.account_id = accounts.id
        WHERE accounts.entra_tenant_id = $1 AND accounts.entra_object_id = $2
    )
    OR EXISTS (
        SELECT 1 FROM accounts
        JOIN organization_members ON organization_members.account_id = accounts.id
        WHERE accounts.entra_tenant_id = $1 AND accounts.entra_object_id = $2
    )
    OR EXISTS (
        SELECT 1 FROM invitations
        WHERE status = 'pending'
          AND expires_at > now()
          AND lower(email) = lower(sqlc.narg(upn)::text)
    )
)::boolean;

-- name: CountPendingInvitations :one
-- The Organization's pending Invitations that haven't expired, by the
-- partial index of its pending ones.
SELECT count(*) AS pending FROM invitations
WHERE organization_id = sqlc.arg(organization_id)::uuid AND status = 'pending' AND expires_at > now();
