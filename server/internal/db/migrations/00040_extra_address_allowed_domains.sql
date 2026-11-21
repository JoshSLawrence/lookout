-- +goose Up

-- An Organization's Allowed domains (GLOSSARY.md): the email domains its
-- Extra addresses may be in, on its Teams, its Organization digest and its
-- Rotation bindings. Package extraaddress refuses an address outside them
-- when it's added, and package notify skips one when it sends, so removing
-- a domain stops the email at once. extra_address_domains are bare domains
-- in ASCII, lower-case, with no @, matched exactly against the part of an
-- address after its @: no wildcards, and a subdomain is an entry of its
-- own. A domain with other characters is in its ASCII (punycode) form,
-- xn--…: Unicode case-folding and IDNA disagree on some letters, so a
-- domain that looks allowed could deliver elsewhere. extra_address_any_domain
-- lets every ASCII domain through. With neither, no extra address may be
-- added and none is emailed.
--
-- notification_contact is the optional address, in ASCII, an Organization
-- admin sets for readers of an extra address to write to, such as a shared
-- admin mailbox.
--
-- extra_address_settings_version counts the changes to these, so a change
-- made from a stale copy is refused rather than undoing another admin's.
ALTER TABLE organizations
    ADD COLUMN extra_address_any_domain boolean NOT NULL DEFAULT false,
    ADD COLUMN extra_address_domains text[] NOT NULL DEFAULT '{}'
        CONSTRAINT organizations_extra_address_domains_check CHECK (
            cardinality(extra_address_domains) <= 50
            AND array_position(extra_address_domains, NULL) IS NULL
            AND '' <> ALL (extra_address_domains)
            -- Each a domain: lower-case ASCII labels of letters, digits and
            -- hyphens, none starting or ending with a hyphen, joined by dots,
            -- with no space in any, so joining them with spaces keeps them
            -- apart.
            AND array_to_string(extra_address_domains, '') ~ '^[a-z0-9.-]*$'
            AND array_to_string(extra_address_domains, ' ') ~ '^([a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*( [a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*)*)?$'
        ),
    ADD COLUMN notification_contact text
        CONSTRAINT organizations_notification_contact_check CHECK (
            notification_contact ~ '^[!-~]+$'
            AND notification_contact ~ '^[^@]+@[^@]+$' AND char_length(notification_contact) <= 254
        ),
    ADD COLUMN extra_address_settings_version integer NOT NULL DEFAULT 0
        CONSTRAINT organizations_extra_address_settings_version_check CHECK (extra_address_settings_version >= 0);

-- Each Organization with a Mail connection starts with the domain of its
-- sender mailbox, the only one allowed until now, if it's an ASCII domain,
-- checked before it's lower-cased: lower() folds İ to i, so FABRİKAM would
-- pass as fabrikam. One without starts with none, and gets that domain when
-- its Mail connection is first saved (package mailconn).
UPDATE organizations o
SET extra_address_domains = ARRAY[lower(split_part(btrim(m.sender_mailbox), '@', 2))]
FROM mail_connections m
WHERE m.organization_id = o.id AND split_part(btrim(m.sender_mailbox), '@', 2) ~ '^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)*$';

-- +goose Down
ALTER TABLE organizations
    DROP COLUMN extra_address_settings_version,
    DROP COLUMN notification_contact,
    DROP COLUMN extra_address_domains,
    DROP COLUMN extra_address_any_domain;
