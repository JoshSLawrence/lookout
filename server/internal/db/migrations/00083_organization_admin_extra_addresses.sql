-- +goose Up

-- Organization admin email's Extra addresses (GLOSSARY.md,
-- docs/design/proposals/admin-email.md §5): email addresses an
-- Organization admin added so that a mailbox with no Account, such as a
-- distribution list or a shared mailbox, gets Organization admin email,
-- the email Lookout sends to every Organization admin because they're one.
-- The three receives_ columns are which of its groups each gets
-- (notify.AdminGroupOf): a new one gets only Needs attention, unless the
-- admin who adds it chooses otherwise. address and address_key are as for
-- team_extra_addresses (migration 00038). Package extraaddress refuses an
-- Organization member's address, and one outside the Allowed domains, and
-- package notify checks the domains again when it sends, and leaves out an
-- address that is now an Organization admin's email or UPN.
CREATE TABLE organization_admin_extra_addresses (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    address text NOT NULL CHECK (char_length(address) BETWEEN 3 AND 254 AND address = btrim(address)),
    address_key text NOT NULL CHECK (address_key <> ''),
    receives_routine boolean NOT NULL DEFAULT false,
    receives_attention boolean NOT NULL DEFAULT true,
    receives_claim_requests boolean NOT NULL DEFAULT false,
    added_by uuid REFERENCES accounts (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (organization_id, address_key)
);

-- A delivery to one of them has its own reason, organization_admin_address,
-- which its footer gives: an Organization admin added the address to the
-- Organization's Organization admin email. The Organization admin email
-- tab reads each address's last one.
ALTER TABLE notification_deliveries DROP CONSTRAINT notification_deliveries_reason_check;
ALTER TABLE notification_deliveries
    ADD CONSTRAINT notification_deliveries_reason_check CHECK (reason IN (
        'team_member', 'team_owner', 'team_recipient', 'team_address', 'subscription', 'organization_admin',
        'organization_digest', 'organization_digest_address', 'organization_admin_address', 'invitee', 'requester', 'test'
    ));
CREATE INDEX notification_deliveries_organization_admin_address_idx
    ON notification_deliveries (organization_id, recipient_key, created_at DESC)
    WHERE reason = 'organization_admin_address';

-- +goose Down
-- A delivery to one of them loses its reason, as one recorded before
-- deliveries had reasons: its footer then says only who it went to.
DROP INDEX notification_deliveries_organization_admin_address_idx;
UPDATE notification_deliveries SET reason = NULL, reason_team = NULL WHERE reason = 'organization_admin_address';
ALTER TABLE notification_deliveries DROP CONSTRAINT notification_deliveries_reason_check;
ALTER TABLE notification_deliveries
    ADD CONSTRAINT notification_deliveries_reason_check CHECK (reason IN (
        'team_member', 'team_owner', 'team_recipient', 'team_address', 'subscription', 'organization_admin',
        'organization_digest', 'organization_digest_address', 'invitee', 'requester', 'test'
    ));
DROP TABLE organization_admin_extra_addresses;
