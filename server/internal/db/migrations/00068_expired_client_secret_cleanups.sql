-- +goose Up

-- Cleaning up Expired client secrets (#400): a Team owner of the claiming
-- Team, or an Organization admin, asking Lookout to delete some of an app
-- registration's Expired client secrets from Entra: unmanaged ones, not
-- exempt, that have expired and are still there. One row for each client
-- secret asked for, by app registration and key ID, as a forced cleanup
-- marks a superseded one (binding_client_secrets.cleanup_requested_at).
--
-- requested_at and requested_by are when and by whom, while it's queued,
-- and team_id the Team that claimed the app registration then: the cleanup
-- job deletes it as that person, checking again that they may and that the
-- same Team claims it, and only if Entra says it had expired by
-- requested_at. Asked for again while it's queued, the latest asker takes
-- it over. lease and lease_until are the job working on it, so two jobs
-- never take the same one, and no change that would stop it qualifying
-- happens meanwhile (package expiredcleanup). tries counts the tries that failed in a way that may pass, such as
-- Microsoft Graph being unavailable; after the last, it's no longer
-- queued. cleanup_error and failed_at are why the last try failed, which
-- the client secret's row shows until it's asked for again. deleting_at
-- and deleting_role are a job's decision, under the Organization's lock, to
-- delete it as requested_by in that role: set before it calls Graph, and
-- cleared once it has recorded what came of it, in the same transaction as
-- the audit entry. Until then no change may undo the decision, and a job
-- that died is followed by another that records it, so a deletion is never
-- left unaudited. That's why it doesn't go with its client secret's mirror
-- row, which a sync may drop first: the cleanup removes it itself. Never a
-- value.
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
    tries integer NOT NULL DEFAULT 0 CHECK (tries >= 0),
    cleanup_error text CHECK (length(cleanup_error) <= 2000),
    failed_at timestamptz,
    PRIMARY KEY (app_registration_id, key_id),
    FOREIGN KEY (app_registration_id, organization_id)
        REFERENCES app_registrations (id, organization_id) ON DELETE CASCADE,
    -- Queued, or failed: there's nothing else to keep.
    CHECK (requested_at IS NOT NULL OR cleanup_error IS NOT NULL),
    CHECK ((lease IS NULL) = (lease_until IS NULL)),
    CHECK ((deleting_at IS NULL) = (deleting_role IS NULL)),
    CHECK (deleting_at IS NULL OR requested_at IS NOT NULL)
);

-- The scheduler's look for cleanups that are queued and that no job holds.
CREATE INDEX expired_client_secret_cleanups_requested_idx
    ON expired_client_secret_cleanups (requested_at) WHERE requested_at IS NOT NULL;

-- +goose Down
DROP TABLE expired_client_secret_cleanups;
