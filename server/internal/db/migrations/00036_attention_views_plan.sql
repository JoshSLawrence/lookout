-- +goose Up

-- The attention views (00034) define the same client secrets as before,
-- but read client_secrets and the tables that make one managed or
-- orphaned directly, rather than through client_secret_view's managed and
-- orphaned columns. Those columns are expressions of EXISTS subqueries,
-- whose selectivity Postgres can't estimate: it judged the views at about
-- one row where an Organization of thousands of app registrations has
-- hundreds, and planned joins for one row, comparing every pair. As NOT
-- EXISTS conditions it plans them as anti-joins and estimates them well.
--
-- What they say is client_secret_view's, unchanged. A client secret is:
--   - managed if a binding_client_secrets row or a
--     rotation_pending_client_secrets row names it;
--   - orphaned if an orphaned_client_secrets row names it and it's neither
--     superseded nor managed.
-- So an unmanaged client secret that isn't superseded is orphaned exactly
-- when an orphaned_client_secrets row names it.
-- TestAttentionViewsMatchClientSecretView holds the two to each other.

CREATE OR REPLACE VIEW attention_client_secret_view AS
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
  AND a.deleted_in_entra_at IS NULL AND NOT a.is_entra_connection AND NOT a.is_mail_connection;

CREATE OR REPLACE VIEW attention_orphaned_client_secret_view AS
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
FROM orphaned_client_secrets o
JOIN client_secrets s ON s.app_registration_id = o.app_registration_id AND s.key_id = o.key_id
JOIN app_registration_view a ON a.id = s.app_registration_id
WHERE NOT s.superseded
  AND NOT EXISTS (
      SELECT 1 FROM binding_client_secrets m
      WHERE m.app_registration_id = s.app_registration_id AND m.key_id = s.key_id)
  AND NOT EXISTS (
      SELECT 1 FROM rotation_pending_client_secrets p
      WHERE p.app_registration_id = s.app_registration_id AND p.key_id = s.key_id)
  AND a.deleted_in_entra_at IS NULL AND NOT a.is_entra_connection AND NOT a.is_mail_connection;

-- +goose Down
CREATE OR REPLACE VIEW attention_client_secret_view AS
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

CREATE OR REPLACE VIEW attention_orphaned_client_secret_view AS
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
