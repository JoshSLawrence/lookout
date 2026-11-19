-- +goose Up

-- A Team's Extra addresses (GLOSSARY.md): email addresses a Team owner, or
-- an Organization admin, added so that a mailbox with no Account, such as
-- a distribution list or a shared mailbox, gets the Team's email. The
-- three receives_ columns are which groups of it each gets
-- (notify.GroupOf): a new one gets only the Team digest. address is as
-- typed, trimmed; address_key is how it's compared, ignoring case, as
-- notify's addressKey compares recipients. Package extraaddress refuses an
-- Organization member's address, and one outside the domain the
-- Organization's Mail connection sends from, and package notify checks the
-- domain again when it sends.
CREATE TABLE team_extra_addresses (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL,
    team_id uuid NOT NULL,
    address text NOT NULL CHECK (char_length(address) BETWEEN 3 AND 254 AND address = btrim(address)),
    address_key text NOT NULL CHECK (address_key <> ''),
    receives_digest boolean NOT NULL DEFAULT true,
    receives_routine boolean NOT NULL DEFAULT false,
    receives_attention boolean NOT NULL DEFAULT false,
    added_by uuid REFERENCES accounts (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (team_id, address_key),
    FOREIGN KEY (organization_id, team_id) REFERENCES teams (organization_id, id) ON DELETE CASCADE
);

CREATE INDEX team_extra_addresses_organization_idx ON team_extra_addresses (organization_id, team_id);

-- A delivery to a Team's extra address has its own reason, team_address,
-- which its footer gives: a Team owner of the Team added the address. The
-- Team page reads each address's last one.
ALTER TABLE notification_deliveries DROP CONSTRAINT notification_deliveries_reason_check;
ALTER TABLE notification_deliveries
    ADD CONSTRAINT notification_deliveries_reason_check CHECK (reason IN (
        'team_member', 'team_owner', 'team_recipient', 'team_address', 'subscription', 'organization_admin',
        'organization_digest', 'invitee', 'requester', 'test'
    ));
CREATE INDEX notification_deliveries_team_address_idx ON notification_deliveries (organization_id, recipient_key, created_at DESC)
    WHERE reason = 'team_address';

-- +goose Down
-- A delivery to an extra address loses its reason, as one recorded before
-- deliveries had reasons: its footer then says only who it went to.
DROP INDEX notification_deliveries_team_address_idx;
UPDATE notification_deliveries SET reason = NULL, reason_team = NULL WHERE reason = 'team_address';
ALTER TABLE notification_deliveries DROP CONSTRAINT notification_deliveries_reason_check;
ALTER TABLE notification_deliveries
    ADD CONSTRAINT notification_deliveries_reason_check CHECK (reason IN (
        'team_member', 'team_owner', 'team_recipient', 'subscription', 'organization_admin',
        'organization_digest', 'invitee', 'requester', 'test'
    ));
DROP TABLE team_extra_addresses;
