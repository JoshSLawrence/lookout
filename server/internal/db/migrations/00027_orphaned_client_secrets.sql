-- +goose Up

-- Orphan handling: what Lookout does with an orphaned client secret it
-- finds, one it created on an app registration but never received the
-- value of. delete, the default for new and existing Organizations,
-- deletes it from Entra; report_only leaves it there and tells people.
-- It's an Organization setting, not an Organization default: only
-- Organization admins change it, and Teams can't override it.
ALTER TABLE organizations
    ADD COLUMN orphan_handling text NOT NULL DEFAULT 'delete' CHECK (orphan_handling IN ('delete', 'report_only'));

-- The orphaned client secrets Lookout has found and not deleted, by app
-- registration and key ID: under Report only, and under Delete while Entra
-- won't delete one. Key IDs, not client_secrets rows, because a rotation
-- that finds one may do so before a sync mirrors it. found_at is when
-- Lookout first found it, and reported_at when it emailed its Recipients
-- about it, which it does once only, however many times it finds it again.
-- A row is forgotten once Lookout deletes the client secret, or a re-read
-- finds it gone from Entra. Never a value: Lookout never had one.
CREATE TABLE orphaned_client_secrets (
    app_registration_id uuid NOT NULL,
    organization_id uuid NOT NULL,
    key_id uuid NOT NULL,
    display_name text,
    end_at timestamptz,
    found_at timestamptz NOT NULL DEFAULT now(),
    reported_at timestamptz,
    PRIMARY KEY (app_registration_id, key_id),
    FOREIGN KEY (app_registration_id, organization_id)
        REFERENCES app_registrations (id, organization_id) ON DELETE CASCADE
);

-- client_secret_view, now saying whether each client secret is orphaned:
-- found as one, and since neither managed nor superseded.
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
    )) AS orphaned
FROM client_secrets s;

-- +goose Down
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
    s.superseded
FROM client_secrets s;
DROP TABLE orphaned_client_secrets;
ALTER TABLE organizations DROP COLUMN orphan_handling;
