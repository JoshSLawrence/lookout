-- +goose Up

-- An Organization's Allowed domains (GLOSSARY.md): the email domains its
-- Extra addresses may be in, on its Teams, its Organization digest and its
-- Rotation bindings. Package extraaddress refuses an address outside them
-- when it's added, and package notify skips one when it sends, so removing
-- a domain stops the email at once. extra_address_domains are bare domains,
-- lower-case, with no @, matched exactly against the part of an address
-- after its @: no wildcards, and a subdomain is an entry of its own.
-- extra_address_any_domain lets every domain through. With neither, no
-- extra address may be added and none is emailed.
--
-- notification_contact is the optional address an Organization admin sets
-- for readers of an extra address to write to, such as a shared admin
-- mailbox.
ALTER TABLE organizations
    ADD COLUMN extra_address_any_domain boolean NOT NULL DEFAULT false,
    ADD COLUMN extra_address_domains text[] NOT NULL DEFAULT '{}'
        CONSTRAINT organizations_extra_address_domains_check CHECK (
            cardinality(extra_address_domains) <= 50
            AND array_position(extra_address_domains, NULL) IS NULL
            AND '' <> ALL (extra_address_domains)
            AND extra_address_domains::text = lower(extra_address_domains::text)
            AND array_to_string(extra_address_domains, ',') !~ '[@[:space:]]'
        ),
    ADD COLUMN notification_contact text
        CONSTRAINT organizations_notification_contact_check CHECK (
            notification_contact ~ '^[^@[:space:]]+@[^@[:space:]]+$' AND char_length(notification_contact) <= 254
        );

-- Each Organization with a Mail connection starts with the domain of its
-- sender mailbox, the only one allowed until now. One without starts with
-- none, and gets that domain when its Mail connection is first saved
-- (package mailconn).
UPDATE organizations o
SET extra_address_domains = ARRAY[lower(split_part(btrim(m.sender_mailbox), '@', 2))]
FROM mail_connections m
WHERE m.organization_id = o.id;

-- +goose Down
ALTER TABLE organizations
    DROP COLUMN notification_contact,
    DROP COLUMN extra_address_domains,
    DROP COLUMN extra_address_any_domain;
