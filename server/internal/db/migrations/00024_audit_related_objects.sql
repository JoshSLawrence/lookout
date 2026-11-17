-- +goose Up

-- What each audit entry relates to besides its target, so the audit log
-- can be filtered by app registration, Team and Entra tenant: a rotation
-- targets its Rotation binding, but relates to the binding's app
-- registration, that app registration's Entra tenant and the Team that
-- claims it. Every audit write fills in whichever apply (package audit).
-- Like the rest of the audit log they have no foreign keys, so they outlive
-- what they refer to. entra_tenant_id is the Entra tenant's tenant ID.
ALTER TABLE audit_entries
    ADD COLUMN app_registration_id uuid,
    ADD COLUMN team_id uuid,
    ADD COLUMN entra_tenant_id uuid;

-- Fill them in for the entries written before them, from what each entry
-- names itself (its target, or an ID in details) and, where that isn't
-- enough, from the Rotation binding or claim request it targets, if that
-- still exists. Nothing is guessed: an entry that names none of them keeps
-- NULLs. A binding's Team is the Team that claims its app registration now,
-- which is the Team it had all along: releasing an app registration deletes
-- its bindings.
--
-- The append-only trigger refuses every UPDATE, whoever runs it, so the
-- backfill disables it, and only it, for the length of this migration's
-- transaction:
--
-- * It runs as the owner role, inside the transaction goose wraps each
--   migration in, so it must never be marked NO TRANSACTION. Postgres
--   commits the trigger's disabling and re-enabling together, so no other
--   session ever sees it disabled, and if anything here fails, the whole
--   migration rolls back with it.
-- * The ALTER TABLE above holds an ACCESS EXCLUSIVE lock on audit_entries
--   until commit, so nothing else can write to the audit log meanwhile.
-- * The UPDATE sets only the three new columns, and only where they're
--   NULL; no other column of any entry changes.
-- * The app role still can't do any of this: only the table's owner may
--   disable its triggers, and CheckAppRole refuses an app role that owns it
--   or holds UPDATE or TRIGGER on it.
--
-- session_replication_role = replica would skip the trigger too, but only a
-- superuser may set it, and Lookout's owner role isn't one.
ALTER TABLE audit_entries DISABLE TRIGGER audit_entries_no_update_or_delete;

WITH named AS (
    SELECT e.id, e.organization_id, e.target_type, e.target_id,
        CASE WHEN e.target_type = 'app_registration' THEN e.target_id
            ELSE e.details ->> 'appRegistrationId' END AS app_registration,
        CASE WHEN e.target_type = 'team' THEN e.target_id
            ELSE e.details ->> 'teamId' END AS team,
        CASE WHEN e.target_type = 'entra_tenant' THEN e.target_id
            -- A Mail connection's entries record its tenant ID when it's set.
            WHEN e.target_type = 'mail_connection' THEN e.details ->> 'tenantId'
            ELSE e.details ->> 'entraTenantId' END AS entra_tenant
    FROM audit_entries e
    WHERE e.organization_id IS NOT NULL
),
ids AS (
    -- Only well-formed UUIDs: a value that isn't one stays NULL rather
    -- than failing the migration.
    SELECT n.id, n.organization_id, n.target_type,
        CASE WHEN n.target_type IN ('rotation_binding', 'claim_request') AND n.target_id ~* uuid_re
            THEN n.target_id::uuid END AS via,
        CASE WHEN n.app_registration ~* uuid_re THEN n.app_registration::uuid END AS app_registration_id,
        CASE WHEN n.team ~* uuid_re THEN n.team::uuid END AS team_id,
        CASE WHEN n.entra_tenant ~* uuid_re THEN n.entra_tenant::uuid END AS entra_tenant_id
    FROM named n
    CROSS JOIN (VALUES ('^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')) AS re (uuid_re)
),
resolved AS (
    SELECT i.id,
        coalesce(i.app_registration_id, b.app_registration_id, r.app_registration_id) AS app_registration_id,
        coalesce(i.team_id, r.team_id, c.team_id) AS team_id,
        coalesce(i.entra_tenant_id, a.entra_tenant_id) AS entra_tenant_id
    FROM ids i
    LEFT JOIN rotation_bindings b
        ON i.target_type = 'rotation_binding' AND b.id = i.via AND b.organization_id = i.organization_id
    LEFT JOIN claims c ON c.app_registration_id = b.app_registration_id
    LEFT JOIN claim_requests r
        ON i.target_type = 'claim_request' AND r.id = i.via AND r.organization_id = i.organization_id
    LEFT JOIN app_registrations a
        ON a.id = coalesce(i.app_registration_id, b.app_registration_id, r.app_registration_id)
        AND a.organization_id = i.organization_id
)
UPDATE audit_entries e
SET app_registration_id = r.app_registration_id, team_id = r.team_id, entra_tenant_id = r.entra_tenant_id
FROM resolved r
WHERE e.id = r.id
  AND e.app_registration_id IS NULL AND e.team_id IS NULL AND e.entra_tenant_id IS NULL
  AND (r.app_registration_id IS NOT NULL OR r.team_id IS NOT NULL OR r.entra_tenant_id IS NOT NULL);

ALTER TABLE audit_entries ENABLE TRIGGER audit_entries_no_update_or_delete;

-- Belt and braces: refuse to commit unless both append-only triggers are
-- enabled again.
-- +goose StatementBegin
DO $$
BEGIN
    IF (SELECT count(*) FROM pg_trigger
        WHERE tgrelid = 'audit_entries'::regclass
          AND tgname IN ('audit_entries_no_update_or_delete', 'audit_entries_no_truncate')
          AND tgenabled = 'O') <> 2 THEN
        RAISE EXCEPTION 'the audit log''s append-only triggers must be enabled';
    END IF;
END;
$$;
-- +goose StatementEnd

-- Each filter of an Organization's audit log has an index that leads with
-- the Organization and is in ID order once the filter's value is fixed, so
-- Postgres can read one Organization's entries newest first and stop after
-- a page (package audit, listSQL). Without one, it walks the primary key
-- instead, skipping every other Organization's newer entries on the way.
-- The Organization's own index carries created_at, so a date range can be
-- read in ID order from the index alone, and created_at's index finds a
-- narrow range directly. An action group reads each of its actions' index
-- in turn.
DROP INDEX audit_entries_organization_id_idx;
CREATE INDEX audit_entries_organization_id_idx ON audit_entries (organization_id, id DESC) INCLUDE (created_at);
CREATE INDEX audit_entries_organization_created_at_idx ON audit_entries (organization_id, created_at, id);
CREATE INDEX audit_entries_organization_action_idx ON audit_entries (organization_id, action, id DESC);
CREATE INDEX audit_entries_actor_idx ON audit_entries (organization_id, actor_account_id, id DESC)
    WHERE actor_account_id IS NOT NULL;
-- actor_account_id IS NULL fixes no value for an index to order by, so the
-- system's entries have their own.
CREATE INDEX audit_entries_system_idx ON audit_entries (organization_id, id DESC)
    WHERE actor_account_id IS NULL;
CREATE INDEX audit_entries_app_registration_idx ON audit_entries (organization_id, app_registration_id, id DESC)
    WHERE app_registration_id IS NOT NULL;
CREATE INDEX audit_entries_team_idx ON audit_entries (organization_id, team_id, id DESC)
    WHERE team_id IS NOT NULL;
CREATE INDEX audit_entries_entra_tenant_idx ON audit_entries (organization_id, entra_tenant_id, id DESC)
    WHERE entra_tenant_id IS NOT NULL;

-- +goose Down
DROP INDEX audit_entries_entra_tenant_idx;
DROP INDEX audit_entries_team_idx;
DROP INDEX audit_entries_app_registration_idx;
DROP INDEX audit_entries_system_idx;
DROP INDEX audit_entries_actor_idx;
DROP INDEX audit_entries_organization_action_idx;
DROP INDEX audit_entries_organization_created_at_idx;
DROP INDEX audit_entries_organization_id_idx;
CREATE INDEX audit_entries_organization_id_idx ON audit_entries (organization_id, id DESC);
ALTER TABLE audit_entries
    DROP COLUMN entra_tenant_id,
    DROP COLUMN team_id,
    DROP COLUMN app_registration_id;
