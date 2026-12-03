-- name: GetExtraAddressSettings :one
-- The Organization's Allowed domains and Notification contact, and how
-- many times they've changed.
SELECT extra_address_any_domain, extra_address_domains, notification_contact, extra_address_settings_version
FROM organizations WHERE id = @organization_id;

-- name: SetExtraAddressSettings :exec
UPDATE organizations
SET extra_address_any_domain = @any_domain, extra_address_domains = @domains::text[],
    notification_contact = sqlc.narg(notification_contact),
    extra_address_settings_version = extra_address_settings_version + 1
WHERE id = @organization_id;

-- name: SeedExtraAddressDomains :execrows
-- Allows the domain of a new Mail connection's sender mailbox, unless an
-- Organization admin already chose the Allowed domains: any domain, or
-- some. A domain that isn't in ASCII isn't allowed: an Organization admin
-- adds its ASCII form. It's checked before it's lower-cased, since lower()
-- folds İ to i.
UPDATE organizations
SET extra_address_domains = ARRAY[lower(split_part(btrim(@sender_mailbox::text), '@', 2))],
    extra_address_settings_version = extra_address_settings_version + 1
WHERE id = @organization_id AND NOT extra_address_any_domain AND cardinality(extra_address_domains) = 0
  AND split_part(btrim(@sender_mailbox::text), '@', 2) ~ '^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)*$';

-- name: ListMemberAddressDomains :many
-- The domains of the Organization's members' email addresses and UPNs, and
-- how many members use each, most first, as suggestions for its Allowed
-- domains. A member with both in one domain counts once.
SELECT d.domain::text AS domain, count(DISTINCT d.account_id)::integer AS members
FROM (
    SELECT m.account_id, substring(lower(btrim(a.email)) FROM '@([^@]+)$') AS domain
    FROM organization_members m JOIN accounts a ON a.id = m.account_id
    WHERE m.organization_id = @organization_id
    UNION ALL
    SELECT m.account_id, substring(lower(btrim(a.upn)) FROM '@([^@]+)$') AS domain
    FROM organization_members m JOIN accounts a ON a.id = m.account_id
    WHERE m.organization_id = @organization_id
) d
WHERE d.domain IS NOT NULL AND d.domain <> ''
GROUP BY d.domain
ORDER BY members DESC, d.domain
LIMIT 50;

-- name: ListOrganizationExtraAddresses :many
-- Every extra address in the Organization: its Teams', its Organization
-- digest's, Organization admin email's and its Rotation bindings', once for
-- each list it's on, to count how many a change to the Allowed domains
-- would block.
SELECT x.address FROM team_extra_addresses x WHERE x.organization_id = @organization_id
UNION ALL
SELECT o.address FROM organization_digest_extra_addresses o WHERE o.organization_id = @organization_id
UNION ALL
SELECT a.address FROM organization_admin_extra_addresses a WHERE a.organization_id = @organization_id
UNION ALL
SELECT r.address::text FROM rotation_bindings b, unnest(b.extra_recipients) AS r (address)
WHERE b.organization_id = @organization_id;
