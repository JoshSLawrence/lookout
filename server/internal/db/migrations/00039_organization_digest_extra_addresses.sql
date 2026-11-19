-- +goose Up

-- The Organization digest's Extra addresses (GLOSSARY.md): email addresses
-- an Organization admin added so that a mailbox with no Account, such as a
-- distribution list or a shared mailbox, gets the Organization digest.
-- version is which digest each gets: what an Organization member's says
-- ('member'), or what an Organization admin's says ('admin'), which adds
-- the problems with the Organization's connections and links to the audit
-- log. address and address_key are as for team_extra_addresses (migration
-- 00038). Package extraaddress refuses an Organization member's address,
-- and one outside the domain the Organization's Mail connection sends from,
-- and package notify checks the domain again when it sends.
CREATE TABLE organization_digest_extra_addresses (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    address text NOT NULL CHECK (char_length(address) BETWEEN 3 AND 254 AND address = btrim(address)),
    address_key text NOT NULL CHECK (address_key <> ''),
    version text NOT NULL DEFAULT 'member' CHECK (version IN ('member', 'admin')),
    added_by uuid REFERENCES accounts (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (organization_id, address_key)
);

-- The one schedule the Organization digest's extra addresses share, in the
-- Organization's time zone: they can't choose their own, as members do. An
-- Organization without a row has added no extra address yet; adding the
-- first one, or the first after the last was removed, starts it then
-- (enabled_at), with the defaults: weekly, on Monday at 08:00. Columns are
-- as for team_digest_settings (migration 00020).
CREATE TABLE organization_digest_extra_schedule (
    organization_id uuid PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE,
    cadence text NOT NULL DEFAULT 'weekly' CHECK (cadence IN ('off', 'daily', 'weekly')),
    send_minute integer NOT NULL DEFAULT 480 CHECK (send_minute BETWEEN 0 AND 1439),
    weekday integer NOT NULL DEFAULT 1 CHECK (weekday BETWEEN 0 AND 6),
    enabled_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    -- NULL when Lookout set it, as when the first address was added.
    updated_by uuid REFERENCES accounts (id) ON DELETE SET NULL
);

-- A digest period may now be the extra addresses' Organization digest, one
-- for each version (extra_version): each version is built once a period,
-- for all its addresses, and has its own periods, so one version failing
-- to send never moves the other's. Each run still has exactly one target.
ALTER TABLE digest_runs ADD COLUMN extra_version text CHECK (extra_version IN ('member', 'admin'));
ALTER TABLE digest_runs DROP CONSTRAINT digest_runs_check;
ALTER TABLE digest_runs ADD CONSTRAINT digest_runs_one_target_check
    CHECK (num_nonnulls(team_id, account_id, extra_version) = 1);
CREATE UNIQUE INDEX digest_runs_extra_period_key ON digest_runs (organization_id, extra_version, period_end)
    WHERE extra_version IS NOT NULL;

-- A delivery to one of the Organization digest's extra addresses has its
-- own reason, organization_digest_address, which its footer gives: an
-- Organization admin added the address. The Extra addresses tab reads each
-- address's last one.
ALTER TABLE notification_deliveries DROP CONSTRAINT notification_deliveries_reason_check;
ALTER TABLE notification_deliveries
    ADD CONSTRAINT notification_deliveries_reason_check CHECK (reason IN (
        'team_member', 'team_owner', 'team_recipient', 'team_address', 'subscription', 'organization_admin',
        'organization_digest', 'organization_digest_address', 'invitee', 'requester', 'test'
    ));
CREATE INDEX notification_deliveries_organization_digest_address_idx
    ON notification_deliveries (organization_id, recipient_key, created_at DESC)
    WHERE reason = 'organization_digest_address';

-- +goose Down
-- A delivery to an extra address loses its reason, as one recorded before
-- deliveries had reasons: its footer then says only who it went to.
DROP INDEX notification_deliveries_organization_digest_address_idx;
UPDATE notification_deliveries SET reason = NULL, reason_team = NULL WHERE reason = 'organization_digest_address';
ALTER TABLE notification_deliveries DROP CONSTRAINT notification_deliveries_reason_check;
ALTER TABLE notification_deliveries
    ADD CONSTRAINT notification_deliveries_reason_check CHECK (reason IN (
        'team_member', 'team_owner', 'team_recipient', 'team_address', 'subscription', 'organization_admin',
        'organization_digest', 'invitee', 'requester', 'test'
    ));
DELETE FROM digest_runs WHERE extra_version IS NOT NULL;
DROP INDEX digest_runs_extra_period_key;
ALTER TABLE digest_runs DROP CONSTRAINT digest_runs_one_target_check;
ALTER TABLE digest_runs ADD CONSTRAINT digest_runs_check CHECK ((team_id IS NULL) <> (account_id IS NULL));
ALTER TABLE digest_runs DROP COLUMN extra_version;
DROP TABLE organization_digest_extra_schedule;
DROP TABLE organization_digest_extra_addresses;
