-- +goose Up

-- Exemptions (#339): a Team's recorded decision, with a reason, that
-- Lookout won't manage a client secret, or any client secret of an app
-- registration that no Rotation binding has (GLOSSARY, Exemption).
--
-- One row is one exemption: key_id NULL is the whole app registration's,
-- which covers every client secret on it that no binding has, including
-- those added later; otherwise it's that client secret's own. A client
-- secret's own exemption is the one in force on it when it has both. Each
-- is made under its app registration's claim, by that claim's Team, and
-- the foreign key to the claim ends it when the claim ends, so an
-- unclaimed app registration never has one (D8, D9). Package exemptions
-- deletes them first on a release, to audit them. A client secret's own
-- exemption goes with it when it leaves the mirror, as its Note does.
--
-- expiry_warnings is whether Lookout still warns before the client secret
-- expires and once it has. Turning it off is slice 5's; until then it's
-- always true.
--
-- An exemption is in force only on a client secret that's unmanaged:
-- neither managed, superseded nor orphaned. An orphaned one can't be
-- exempt, since nothing holds its value. client_secret_view says which
-- are (exempt).
ALTER TABLE claims ADD CONSTRAINT claims_app_registration_team_key UNIQUE (app_registration_id, team_id);

CREATE TABLE exemptions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL,
    app_registration_id uuid NOT NULL,
    key_id uuid,
    team_id uuid NOT NULL,
    reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
    expiry_warnings boolean NOT NULL DEFAULT true,
    created_by uuid REFERENCES accounts (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_by uuid REFERENCES accounts (id) ON DELETE SET NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT exemptions_target_key UNIQUE NULLS NOT DISTINCT (app_registration_id, key_id),
    FOREIGN KEY (app_registration_id, organization_id) REFERENCES app_registrations (id, organization_id) ON DELETE CASCADE,
    FOREIGN KEY (app_registration_id, team_id) REFERENCES claims (app_registration_id, team_id) ON DELETE CASCADE,
    FOREIGN KEY (app_registration_id, key_id) REFERENCES client_secrets (app_registration_id, key_id) ON DELETE CASCADE
);

-- A Team's exemptions, for its Activity and counts.
CREATE INDEX exemptions_team_idx ON exemptions (team_id);

-- client_secret_view, now saying whether each client secret is exempt: an
-- exemption, its own or its app registration's, is in force on it, and
-- it's neither managed, superseded nor orphaned.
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
    )) AS exempt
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
DROP TABLE exemptions;
ALTER TABLE claims DROP CONSTRAINT claims_app_registration_team_key;
