-- name: CreateInvitation :one
INSERT INTO invitations (organization_id, email, invited_by, expires_at)
VALUES ($1, $2, $3, now() + make_interval(secs => sqlc.arg(lifetime_seconds)::integer))
RETURNING *;

-- name: GetPendingInvitationForEmail :one
-- The Organization's pending Invitation to an address, expired or not.
SELECT * FROM invitations
WHERE organization_id = $1 AND lower(email) = lower(sqlc.arg(email)::text) AND status = 'pending';

-- name: IsMemberByAddress :one
-- Whether an Account whose email or username is the address is already a
-- member of the Organization.
SELECT EXISTS (
    SELECT 1 FROM organization_members
    JOIN accounts ON accounts.id = organization_members.account_id
    WHERE organization_members.organization_id = $1
      AND (lower(accounts.email) = lower(sqlc.arg(email)::text) OR lower(accounts.username) = lower(sqlc.arg(email)::text))
)::boolean;

-- name: ListInvitations :many
SELECT invitations.*, inviter.display_name AS invited_by_name
FROM invitations
JOIN accounts inviter ON inviter.id = invitations.invited_by
WHERE invitations.organization_id = $1
ORDER BY invitations.created_at DESC, invitations.id;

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

-- name: RevokeInvitation :one
UPDATE invitations SET status = 'revoked', responded_at = now()
WHERE organization_id = $1 AND id = $2 AND status = 'pending'
RETURNING *;

-- name: ListInvitationsForAddresses :many
-- Pending, unexpired Invitations addressed to any of the addresses, which
-- are an Account's email and username. Matching is case-insensitive.
SELECT invitations.*, organizations.slug AS organization_slug, organizations.name AS organization_name,
    inviter.display_name AS invited_by_name
FROM invitations
JOIN organizations ON organizations.id = invitations.organization_id
JOIN accounts inviter ON inviter.id = invitations.invited_by
WHERE invitations.status = 'pending'
  AND invitations.expires_at > now()
  AND lower(invitations.email) IN (SELECT lower(a) FROM unnest(sqlc.arg(addresses)::text[]) AS a)
ORDER BY invitations.created_at, invitations.id;

-- name: GetInvitationForAddresses :one
-- A pending Invitation addressed to any of the addresses, expired or not,
-- locked so that it's answered once.
SELECT invitations.*, (expires_at <= now())::boolean AS expired FROM invitations
WHERE id = $1
  AND status = 'pending'
  AND lower(email) IN (SELECT lower(a) FROM unnest(sqlc.arg(addresses)::text[]) AS a)
FOR UPDATE;

-- name: RespondToInvitation :exec
UPDATE invitations SET status = sqlc.arg(status)::text, responded_at = now(), responded_by = sqlc.arg(account_id)::uuid
WHERE id = $1 AND status = 'pending';

-- name: SignInGateAdmits :one
-- Whether someone who isn't a config-listed Platform operator may sign in:
-- they hold a Platform operator grant, they're an Organization member, or a
-- pending, unexpired Invitation is addressed to their email or username.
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
          AND lower(email) IN (SELECT lower(a) FROM unnest(sqlc.arg(addresses)::text[]) AS a)
    )
)::boolean;
