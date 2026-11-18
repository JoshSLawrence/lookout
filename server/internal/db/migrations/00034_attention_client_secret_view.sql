-- +goose Up

-- The unmanaged client secrets that need attention as they expire, defined
-- once, so the Digest's Needs attention and "Coming up" sections and the
-- Overview's summary count the same ones and can't drift apart. Each has
-- an expiry and is:
--   - unmanaged: no Rotation binding tracks it as current, superseded or
--     pending;
--   - not superseded, by a connection's Self-rotation either: it's
--     expected to expire, and cleanup deletes it;
--   - not orphaned: Needs attention counts orphaned client secrets apart,
--     under Report only;
--   - on an app registration that still exists in Entra and isn't an
--     Entra connection's or the Mail connection's, whose client secrets
--     Lookout rotates itself and reports to Organization admins.
-- Each reader applies the same times: a client secret has expired if its
-- end_at is before now, and is expiring if it's from now until a time.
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

-- +goose Down
DROP VIEW attention_client_secret_view;
