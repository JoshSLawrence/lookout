-- Organization admins' Opt-outs of Organization admin email: which of its
-- groups each Organization admin has turned off
-- (organization_admin_email_opt_outs). No row means they receive it. Every
-- query takes the Organization's ID. Changes run under LockOrganization
-- (tenancy.LockAsAdmin), and only for the acting Organization admin's own.

-- name: GetMyOrganizationAdminEmail :one
-- Which groups of Organization admin email an Account has Opt-outs of.
SELECT
    EXISTS (SELECT 1 FROM organization_admin_email_opt_outs o
        WHERE o.organization_id = @organization_id AND o.account_id = @account_id AND o.email_group = 'routine')::boolean AS routine_off,
    EXISTS (SELECT 1 FROM organization_admin_email_opt_outs o
        WHERE o.organization_id = @organization_id AND o.account_id = @account_id AND o.email_group = 'attention')::boolean AS attention_off,
    EXISTS (SELECT 1 FROM organization_admin_email_opt_outs o
        WHERE o.organization_id = @organization_id AND o.account_id = @account_id AND o.email_group = 'claim_requests')::boolean AS claim_requests_off;

-- name: AddOrganizationAdminEmailOptOut :exec
-- An Organization admin opting out of one group of Organization admin
-- email. A second Opt-out of the same group changes nothing.
INSERT INTO organization_admin_email_opt_outs (organization_id, account_id, email_group)
VALUES (@organization_id, @account_id, @email_group)
ON CONFLICT DO NOTHING;

-- name: DeleteOrganizationAdminEmailOptOut :exec
-- An Organization admin receiving one group of Organization admin email
-- again.
DELETE FROM organization_admin_email_opt_outs
WHERE organization_id = @organization_id AND account_id = @account_id AND email_group = @email_group;

-- name: EndOrganizationAdminEmailOptOuts :many
-- Ends every Opt-out of Organization admin email an Organization member
-- has, as they stop being an Organization admin, and returns their groups:
-- made one again, they start with every group on.
DELETE FROM organization_admin_email_opt_outs
WHERE organization_id = @organization_id AND account_id = @account_id
RETURNING email_group;

-- name: CountOrganizationAdminEmailReceiving :one
-- How many Organization admins Lookout can email, those with an email
-- address or UPN, as ListOrganizationAdminRecipients finds them, and how
-- many of them get each group of Organization admin email: those with no
-- Opt-out of it. It reads each admin's Account by its key, as
-- ListOrganizationAdminEmailChoices does.
SELECT count(*)::integer AS admins,
    count(*) FILTER (WHERE NOT EXISTS (SELECT 1 FROM organization_admin_email_opt_outs o
        WHERE o.organization_id = m.organization_id AND o.account_id = m.account_id AND o.email_group = 'routine'))::integer AS routine,
    count(*) FILTER (WHERE NOT EXISTS (SELECT 1 FROM organization_admin_email_opt_outs o
        WHERE o.organization_id = m.organization_id AND o.account_id = m.account_id AND o.email_group = 'attention'))::integer AS attention,
    count(*) FILTER (WHERE NOT EXISTS (SELECT 1 FROM organization_admin_email_opt_outs o
        WHERE o.organization_id = m.organization_id AND o.account_id = m.account_id AND o.email_group = 'claim_requests'))::integer AS claim_requests
FROM organization_members m
CROSS JOIN LATERAL (
    SELECT accounts.email, accounts.upn FROM accounts WHERE accounts.id = m.account_id
    OFFSET 0
) a
WHERE m.organization_id = @organization_id AND m.role = 'admin'
  AND coalesce(a.email, a.upn) IS NOT NULL;

-- name: ListOrganizationAdminEmailChoices :many
-- The first page of the Organization admins' choices about Organization
-- admin email, by folded display name, then by Account ID: each admin, with
-- or without an address, and which groups they have Opt-outs of. It reads
-- the Organization's members, then each one's Account by its key, as the
-- member directory does (tenancy.memberListByMembers), so it never reads
-- another Organization's Accounts. page_size is a page and one more, which
-- says whether there's a next page.
SELECT a.id, a.display_name, a.search_name::text AS sort_name,
    EXISTS (SELECT 1 FROM organization_admin_email_opt_outs o
        WHERE o.organization_id = m.organization_id AND o.account_id = m.account_id AND o.email_group = 'routine')::boolean AS routine_off,
    EXISTS (SELECT 1 FROM organization_admin_email_opt_outs o
        WHERE o.organization_id = m.organization_id AND o.account_id = m.account_id AND o.email_group = 'attention')::boolean AS attention_off,
    EXISTS (SELECT 1 FROM organization_admin_email_opt_outs o
        WHERE o.organization_id = m.organization_id AND o.account_id = m.account_id AND o.email_group = 'claim_requests')::boolean AS claim_requests_off
FROM organization_members m
CROSS JOIN LATERAL (
    SELECT accounts.id, accounts.display_name, accounts.search_name FROM accounts WHERE accounts.id = m.account_id
    OFFSET 0
) a
WHERE m.organization_id = @organization_id AND m.role = 'admin'
ORDER BY a.search_name, a.id
LIMIT @page_size;

-- name: ListOrganizationAdminEmailChoicesAfter :many
-- A later page of ListOrganizationAdminEmailChoices: those after the last
-- one of the page before, by its folded display name and Account ID.
SELECT a.id, a.display_name, a.search_name::text AS sort_name,
    EXISTS (SELECT 1 FROM organization_admin_email_opt_outs o
        WHERE o.organization_id = m.organization_id AND o.account_id = m.account_id AND o.email_group = 'routine')::boolean AS routine_off,
    EXISTS (SELECT 1 FROM organization_admin_email_opt_outs o
        WHERE o.organization_id = m.organization_id AND o.account_id = m.account_id AND o.email_group = 'attention')::boolean AS attention_off,
    EXISTS (SELECT 1 FROM organization_admin_email_opt_outs o
        WHERE o.organization_id = m.organization_id AND o.account_id = m.account_id AND o.email_group = 'claim_requests')::boolean AS claim_requests_off
FROM organization_members m
CROSS JOIN LATERAL (
    SELECT accounts.id, accounts.display_name, accounts.search_name FROM accounts WHERE accounts.id = m.account_id
    OFFSET 0
) a
WHERE m.organization_id = @organization_id AND m.role = 'admin'
  AND (a.search_name, a.id) > (@after_name::text, @after_id::uuid)
ORDER BY a.search_name, a.id
LIMIT @page_size;
