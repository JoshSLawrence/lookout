-- +goose Up

-- Clean up expired is synchronous (#400, bulk-actions.md §10.9): one
-- request reads Entra, deletes and audits, and answers with what came of
-- each client secret, and a bulk action's row does the same in its own
-- take. Nothing is queued between the ask and the delete, so the queue of
-- 00068, with its leases, decisions and recoveries, goes. What it held of a
-- request not yet done is dropped with it: asking again does it. Each
-- bulk_action_items row keeps, in outcomes, only the client secrets it
-- deleted, recorded with their audit entries, so the row still knows them
-- if its job dies before it records its own outcome.
DROP TABLE expired_client_secret_cleanups;

-- The jobs of the removed worker, clean_up_expired_client_secrets, that
-- haven't finished: no worker takes them now, so each would only fail as an
-- unknown kind until River gave up on it. What they were to do, asking
-- again does. `lookout migrate` brings River's schema up first, but a
-- database without River's jobs table, or with another shape of it, is
-- left alone.
-- +goose StatementBegin
DO $$
BEGIN
    IF to_regclass('river_job') IS NOT NULL
        AND (SELECT count(*) FROM pg_attribute
             WHERE attrelid = to_regclass('river_job') AND attname IN ('kind', 'state') AND NOT attisdropped) = 2 THEN
        DELETE FROM river_job
        WHERE kind = 'clean_up_expired_client_secrets'
          AND state::text NOT IN ('completed', 'cancelled', 'discarded');
    END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
-- The deleted jobs aren't restored: asking again does what they were to.
-- 00068's table, with 00071's bulk_action_id, empty: what was asked for
-- under the synchronous design was done in its request.
CREATE TABLE expired_client_secret_cleanups (
    app_registration_id uuid NOT NULL,
    key_id uuid NOT NULL,
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    requested_by uuid REFERENCES accounts (id) ON DELETE SET NULL,
    requested_at timestamptz,
    team_id uuid REFERENCES teams (id) ON DELETE SET NULL,
    lease uuid,
    lease_until timestamptz,
    deleting_at timestamptz,
    deleting_role text CHECK (deleting_role IN ('team_owner', 'organization_admin')),
    display_name text,
    hint text,
    end_at timestamptz,
    recoveries integer NOT NULL DEFAULT 0 CHECK (recoveries >= 0),
    unclear_tries integer NOT NULL DEFAULT 0 CHECK (unclear_tries >= 0),
    bad_request_said text CHECK (length(bad_request_said) <= 2000),
    tries integer NOT NULL DEFAULT 0 CHECK (tries >= 0),
    cleanup_error text CHECK (length(cleanup_error) <= 2000),
    failed_at timestamptz,
    bulk_action_id uuid REFERENCES bulk_actions (id) ON DELETE SET NULL,
    PRIMARY KEY (app_registration_id, key_id),
    FOREIGN KEY (app_registration_id, organization_id)
        REFERENCES app_registrations (id, organization_id) ON DELETE CASCADE,
    CHECK (requested_at IS NOT NULL OR cleanup_error IS NOT NULL),
    CHECK ((lease IS NULL) = (lease_until IS NULL)),
    CHECK ((deleting_at IS NULL) = (deleting_role IS NULL)),
    CHECK (deleting_at IS NULL OR requested_at IS NOT NULL),
    CHECK (bad_request_said IS NULL OR deleting_at IS NOT NULL)
);

CREATE INDEX expired_client_secret_cleanups_requested_idx
    ON expired_client_secret_cleanups (requested_at) WHERE requested_at IS NOT NULL;

CREATE INDEX expired_client_secret_cleanups_bulk_idx
    ON expired_client_secret_cleanups (bulk_action_id, app_registration_id) WHERE bulk_action_id IS NOT NULL;
