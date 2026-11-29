-- +goose Up

-- An exemption's expiry warnings (#339, slice 5). With them off, Lookout
-- says nothing when the client secret expires: no Expiry warning or
-- Expired email, to the Team or to Subscribers, and it isn't counted as
-- expiring or expired on the Overview, in a digest's Needs attention or
-- the master list's filters for them. A client secret's own exemption
-- decides for it when it has one; else its app registration's does.
--
-- client_secret_view says, of each client secret, whether Lookout still
-- warns (expiry_warnings), and attention_client_secret_view leaves out
-- those it doesn't, and says which it holds are exempt.
--
-- The lifecycle scheduler still records each offset as it passes while
-- warnings are off, with no event, so turning them on again fires only
-- what comes next.

-- An Organization's exemptions that turn expiry warnings off, for the
-- master list's filter of the client secrets they cover, which starts
-- from them.
CREATE INDEX exemptions_without_warnings_idx ON exemptions (organization_id) WHERE NOT expiry_warnings;

CREATE OR REPLACE VIEW client_secret_view AS
SELECT
    s.id,
    s.app_registration_id,
    s.key_id,
    s.display_name,
    s.hint,
    s.start_at,
    s.end_at,
    s.first_synced_at,
    (EXISTS (
        SELECT 1 FROM binding_client_secrets m
        WHERE m.app_registration_id = s.app_registration_id AND m.key_id = s.key_id
    ) OR (s.app_registration_id, s.key_id) IN (
        SELECT p.app_registration_id, p.key_id FROM rotation_pending_client_secrets p
    )) AS managed,
    s.superseded,
    (EXISTS (
        SELECT 1 FROM orphaned_client_secrets o
        WHERE o.app_registration_id = s.app_registration_id AND o.key_id = s.key_id
    ) AND NOT s.superseded AND NOT EXISTS (
        SELECT 1 FROM binding_client_secrets m
        WHERE m.app_registration_id = s.app_registration_id AND m.key_id = s.key_id
    ) AND NOT EXISTS (
        SELECT 1 FROM rotation_pending_client_secrets p
        WHERE p.app_registration_id = s.app_registration_id AND p.key_id = s.key_id
    )) AS orphaned,
    (NOT s.superseded AND EXISTS (
        SELECT 1 FROM exemptions x
        WHERE x.app_registration_id = s.app_registration_id AND (x.key_id = s.key_id OR x.key_id IS NULL)
    ) AND NOT EXISTS (
        SELECT 1 FROM binding_client_secrets m
        WHERE m.app_registration_id = s.app_registration_id AND m.key_id = s.key_id
    ) AND NOT EXISTS (
        SELECT 1 FROM rotation_pending_client_secrets p
        WHERE p.app_registration_id = s.app_registration_id AND p.key_id = s.key_id
    ) AND NOT EXISTS (
        SELECT 1 FROM orphaned_client_secrets o
        WHERE o.app_registration_id = s.app_registration_id AND o.key_id = s.key_id
    )) AS exempt,
    -- Whether Lookout warns before it expires, and once it has: always,
    -- unless it's exempt and the exemption in force on it, its own or
    -- else its app registration's, turns that off.
    NOT (NOT s.superseded AND EXISTS (
        SELECT 1 FROM exemptions x
        WHERE x.app_registration_id = s.app_registration_id AND (x.key_id = s.key_id OR x.key_id IS NULL)
          AND NOT x.expiry_warnings
    ) AND NOT EXISTS (
        SELECT 1 FROM exemptions y
        WHERE y.app_registration_id = s.app_registration_id AND y.key_id = s.key_id AND y.expiry_warnings
    ) AND NOT EXISTS (
        SELECT 1 FROM binding_client_secrets m
        WHERE m.app_registration_id = s.app_registration_id AND m.key_id = s.key_id
    ) AND NOT EXISTS (
        SELECT 1 FROM rotation_pending_client_secrets p
        WHERE p.app_registration_id = s.app_registration_id AND p.key_id = s.key_id
    ) AND NOT EXISTS (
        SELECT 1 FROM orphaned_client_secrets o
        WHERE o.app_registration_id = s.app_registration_id AND o.key_id = s.key_id
    )) AS expiry_warnings
FROM client_secrets s;

-- attention_client_secret_view, now leaving out those an exemption turns
-- expiry warnings off for, and saying which it holds are exempt.
DROP VIEW attention_client_secret_view;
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
    a.team_name,
    EXISTS (
        SELECT 1 FROM exemptions x
        WHERE x.app_registration_id = s.app_registration_id AND (x.key_id = s.key_id OR x.key_id IS NULL)
    ) AS exempt
FROM client_secrets s
JOIN app_registration_view a ON a.id = s.app_registration_id
WHERE s.end_at IS NOT NULL AND NOT s.superseded
  AND NOT EXISTS (
      SELECT 1 FROM binding_client_secrets m
      WHERE m.app_registration_id = s.app_registration_id AND m.key_id = s.key_id)
  AND NOT EXISTS (
      SELECT 1 FROM rotation_pending_client_secrets p
      WHERE p.app_registration_id = s.app_registration_id AND p.key_id = s.key_id)
  AND NOT EXISTS (
      SELECT 1 FROM orphaned_client_secrets o
      WHERE o.app_registration_id = s.app_registration_id AND o.key_id = s.key_id)
  AND a.deleted_in_entra_at IS NULL AND NOT a.is_entra_connection AND NOT a.is_mail_connection
  AND NOT a.is_key_vault_connection
  -- Not one an exemption has turned expiry warnings off for: its own, or
  -- else its app registration's.
  AND NOT (EXISTS (
      SELECT 1 FROM exemptions x
      WHERE x.app_registration_id = s.app_registration_id AND (x.key_id = s.key_id OR x.key_id IS NULL)
        AND NOT x.expiry_warnings)
    AND NOT EXISTS (
      SELECT 1 FROM exemptions y
      WHERE y.app_registration_id = s.app_registration_id AND y.key_id = s.key_id AND y.expiry_warnings));

-- +goose Down
DROP INDEX exemptions_without_warnings_idx;
DROP VIEW attention_client_secret_view;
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
FROM client_secrets s
JOIN app_registration_view a ON a.id = s.app_registration_id
WHERE s.end_at IS NOT NULL AND NOT s.superseded
  AND NOT EXISTS (
      SELECT 1 FROM binding_client_secrets m
      WHERE m.app_registration_id = s.app_registration_id AND m.key_id = s.key_id)
  AND NOT EXISTS (
      SELECT 1 FROM rotation_pending_client_secrets p
      WHERE p.app_registration_id = s.app_registration_id AND p.key_id = s.key_id)
  AND NOT EXISTS (
      SELECT 1 FROM orphaned_client_secrets o
      WHERE o.app_registration_id = s.app_registration_id AND o.key_id = s.key_id)
  AND a.deleted_in_entra_at IS NULL AND NOT a.is_entra_connection AND NOT a.is_mail_connection
  AND NOT a.is_key_vault_connection;
DROP VIEW client_secret_view;
CREATE VIEW client_secret_view AS
SELECT
    s.id,
    s.app_registration_id,
    s.key_id,
    s.display_name,
    s.hint,
    s.start_at,
    s.end_at,
    s.first_synced_at,
    (EXISTS (
        SELECT 1 FROM binding_client_secrets m
        WHERE m.app_registration_id = s.app_registration_id AND m.key_id = s.key_id
    ) OR (s.app_registration_id, s.key_id) IN (
        SELECT p.app_registration_id, p.key_id FROM rotation_pending_client_secrets p
    )) AS managed,
    s.superseded,
    (EXISTS (
        SELECT 1 FROM orphaned_client_secrets o
        WHERE o.app_registration_id = s.app_registration_id AND o.key_id = s.key_id
    ) AND NOT s.superseded AND NOT EXISTS (
        SELECT 1 FROM binding_client_secrets m
        WHERE m.app_registration_id = s.app_registration_id AND m.key_id = s.key_id
    ) AND NOT EXISTS (
        SELECT 1 FROM rotation_pending_client_secrets p
        WHERE p.app_registration_id = s.app_registration_id AND p.key_id = s.key_id
    )) AS orphaned,
    (NOT s.superseded AND EXISTS (
        SELECT 1 FROM exemptions x
        WHERE x.app_registration_id = s.app_registration_id AND (x.key_id = s.key_id OR x.key_id IS NULL)
    ) AND NOT EXISTS (
        SELECT 1 FROM binding_client_secrets m
        WHERE m.app_registration_id = s.app_registration_id AND m.key_id = s.key_id
    ) AND NOT EXISTS (
        SELECT 1 FROM rotation_pending_client_secrets p
        WHERE p.app_registration_id = s.app_registration_id AND p.key_id = s.key_id
    ) AND NOT EXISTS (
        SELECT 1 FROM orphaned_client_secrets o
        WHERE o.app_registration_id = s.app_registration_id AND o.key_id = s.key_id
    )) AS exempt
FROM client_secrets s;
