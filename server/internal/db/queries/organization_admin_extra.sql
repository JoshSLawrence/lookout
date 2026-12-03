-- Organization admin email's extra addresses
-- (organization_admin_extra_addresses). Every query takes the
-- Organization's ID. Changes run under LockOrganization
-- (tenancy.LockAsAdmin).

-- name: ListOrganizationAdminExtraAddresses :many
-- Organization admin email's extra addresses, for Organization admins: each
-- with whether it's now an Organization admin's email or UPN, so that
-- admin's own choices apply instead, and its last delivery as one of them,
-- the first notice included.
SELECT x.id, x.address, x.address_key, x.receives_routine, x.receives_attention, x.receives_claim_requests, x.created_at,
    EXISTS (SELECT 1 FROM organization_members m JOIN accounts a ON a.id = m.account_id
        WHERE m.organization_id = x.organization_id AND m.role = 'admin'
          AND x.address_key IN (lower(btrim(a.email)), lower(btrim(a.upn))))::boolean AS is_organization_admin,
    last.status AS last_status, last.sent_at AS last_sent_at, last.updated_at AS last_updated_at
FROM organization_admin_extra_addresses x
LEFT JOIN notification_deliveries last ON last.id = (
    SELECT d.id
    FROM notification_deliveries d
    WHERE d.organization_id = x.organization_id AND d.recipient_key = x.address_key
      AND d.reason = 'organization_admin_address'
    ORDER BY d.created_at DESC, d.id DESC
    LIMIT 1
)
WHERE x.organization_id = @organization_id
ORDER BY x.address_key, x.id;

-- name: CountOrganizationAdminExtraAddresses :one
SELECT count(*)::integer FROM organization_admin_extra_addresses WHERE organization_id = @organization_id;

-- name: GetOrganizationAdminExtraAddressByKey :one
-- Organization admin email's extra address that is this address, ignoring
-- case.
SELECT * FROM organization_admin_extra_addresses
WHERE organization_id = @organization_id AND address_key = @address_key;

-- name: GetOrganizationAdminExtraAddress :one
SELECT * FROM organization_admin_extra_addresses WHERE organization_id = @organization_id AND id = @id;

-- name: InsertOrganizationAdminExtraAddress :one
INSERT INTO organization_admin_extra_addresses (organization_id, address, address_key,
    receives_routine, receives_attention, receives_claim_requests, added_by)
VALUES (@organization_id, @address, @address_key,
    @receives_routine, @receives_attention, @receives_claim_requests, @added_by)
RETURNING *;

-- name: UpdateOrganizationAdminExtraAddress :one
UPDATE organization_admin_extra_addresses
SET receives_routine = @receives_routine, receives_attention = @receives_attention,
    receives_claim_requests = @receives_claim_requests
WHERE organization_id = @organization_id AND id = @id
RETURNING *;

-- name: DeleteOrganizationAdminExtraAddress :one
DELETE FROM organization_admin_extra_addresses WHERE organization_id = @organization_id AND id = @id
RETURNING *;

-- name: ListOrganizationAdminExtraAddressRecipients :many
-- Organization admin email's extra addresses that receive one of its
-- groups, for the Deliverer. An address that is now an Organization
-- admin's email or UPN is left out: the Organization admin path reaches
-- them, and their own choices decide.
SELECT x.address
FROM organization_admin_extra_addresses x
WHERE x.organization_id = @organization_id
  AND CASE @email_group::text
      WHEN 'routine' THEN x.receives_routine
      WHEN 'attention' THEN x.receives_attention
      WHEN 'claim_requests' THEN x.receives_claim_requests
      ELSE false END
  AND NOT EXISTS (SELECT 1 FROM organization_members m JOIN accounts a ON a.id = m.account_id
      WHERE m.organization_id = x.organization_id AND m.role = 'admin'
        AND x.address_key IN (lower(btrim(a.email)), lower(btrim(a.upn))))
ORDER BY x.address_key;
