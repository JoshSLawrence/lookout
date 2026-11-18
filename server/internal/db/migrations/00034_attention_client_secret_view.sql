-- +goose Up

-- The client secrets that need attention, defined once, so the Digest's
-- Needs attention and "Coming up" sections and the Overview's summary
-- count the same ones and can't drift apart. Both views keep only client
-- secrets on an app registration that still exists in Entra and isn't an
-- Entra connection's or the Mail connection's, whose client secrets Lookout
-- rotates itself and reports to Organization admins.

-- The unmanaged client secrets that need attention as they expire. Each
-- has an expiry and is:
--   - unmanaged: no Rotation binding tracks it as current, superseded or
--     pending;
--   - not superseded, by a connection's Self-rotation either: it's
--     expected to expire, and cleanup deletes it;
--   - not orphaned: attention_orphaned_client_secret_view counts those.
-- Each reader applies the same times as the master list's filters: a
-- client secret has expired if its end_at is at or before now, and is
-- expiring if it's after now and at or before a time.
CREATE VIEW attention_client_secret_view AS
SELECT
    s.id,
    s.app_registration_id,
    s.key_id,
    s.display_name,
    s.end_at,
    a.organization_id,
    a.team_id,
    a.display_name AS app_registration_name,
    a.team_name
FROM client_secret_view s
JOIN app_registration_view a ON a.id = s.app_registration_id
WHERE s.end_at IS NOT NULL
  AND NOT s.managed AND NOT s.superseded AND NOT s.orphaned
  AND a.deleted_in_entra_at IS NULL AND NOT a.is_entra_connection AND NOT a.is_mail_connection;

-- The orphaned client secrets still in Entra, whatever the Orphan
-- handling: under Report only Lookout leaves them there, and under Delete
-- these are the ones it couldn't delete, such as through a Read-only
-- Entra connection. client_secret_view says whether each one found
-- orphaned still is. found_at is when Lookout first found it.
CREATE VIEW attention_orphaned_client_secret_view AS
SELECT
    s.id,
    s.app_registration_id,
    s.key_id,
    s.display_name,
    s.end_at,
    o.found_at,
    a.organization_id,
    a.team_id,
    a.display_name AS app_registration_name,
    a.team_name
FROM client_secret_view s
JOIN orphaned_client_secrets o ON o.app_registration_id = s.app_registration_id AND o.key_id = s.key_id
JOIN app_registration_view a ON a.id = s.app_registration_id
WHERE s.orphaned
  AND a.deleted_in_entra_at IS NULL AND NOT a.is_entra_connection AND NOT a.is_mail_connection;

-- +goose Down
DROP VIEW attention_orphaned_client_secret_view;
DROP VIEW attention_client_secret_view;
