-- +goose Up

-- Bulk actions (bulk-actions.md §8): one action a person applies to many
-- rows of a list at once, such as cleaning up the expired client secrets of
-- 886 app registrations. Preparing one stores its rows, each checked from
-- the database, in one statement; starting it queues one job, which does
-- each row as the person, with its own check, outcome and audit entry.
--
-- bulk_actions is one action: its Organization, the Account that prepared
-- it, which only it may start, the action, the selection it came from (the
-- list's own query, or how many IDs were ticked), for the result page's line
-- and the audit entry, and its status: prepared, then running, then
-- finished, or stopped. A prepared one that isn't started within 15 minutes
-- may no longer be, and the purge deletes it; one that ended is deleted 30
-- days after ended_at, with its rows. The audit entries are the lasting
-- record. ended_at is when no row was left to do, which for a stopped one may
-- be a little after stopped_at, as the rows already running finish.
-- expired_before is the expiry the rows' client secrets were counted by as
-- it was prepared: a row asks for no client secret that expired after it,
-- so it deletes no more than the person confirmed.
CREATE TABLE bulk_actions (
    id uuid PRIMARY KEY,
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    -- Gone with its Account: the rows left fail, saying so.
    account_id uuid REFERENCES accounts (id) ON DELETE SET NULL,
    action text NOT NULL CHECK (action IN ('app_registrations.clean_up_expired')),
    selection jsonb NOT NULL,
    expired_before timestamptz NOT NULL,
    status text NOT NULL DEFAULT 'prepared' CHECK (status IN ('prepared', 'running', 'stopped', 'finished')),
    prepared_at timestamptz NOT NULL DEFAULT now(),
    started_at timestamptz,
    stopped_at timestamptz,
    stopped_by uuid REFERENCES accounts (id) ON DELETE SET NULL,
    ended_at timestamptz,
    CHECK ((status = 'prepared') = (started_at IS NULL)),
    CHECK ((status = 'stopped') = (stopped_at IS NOT NULL)),
    CHECK (ended_at IS NULL OR status IN ('stopped', 'finished')),
    CHECK (status <> 'finished' OR ended_at IS NOT NULL)
);

-- An Account's bulk actions, by status: how many it has running, and what a
-- page shows after a reload.
CREATE INDEX bulk_actions_account_idx ON bulk_actions (organization_id, account_id, status);

-- The purge's looks for prepared ones never started, and ended ones.
CREATE INDEX bulk_actions_prepared_idx ON bulk_actions (prepared_at) WHERE status = 'prepared';
CREATE INDEX bulk_actions_ended_idx ON bulk_actions (ended_at) WHERE ended_at IS NOT NULL;

-- bulk_action_items is a row for each object, in the list's order
-- (position), with its ID and its name as it was, so the result still reads
-- once the object is gone: no foreign key ties it to the object. Its Entra
-- tenant is where the action calls Entra, and writes how many writes to
-- Entra it's expected to take from that tenant's bulk write budget. key_ids
-- are the client secrets it counted as it was prepared, which the person
-- confirmed: it asks for those only, each checked again as it does.
--
-- state is skipped (as it was prepared, with reason and message, or found
-- so as it ran), waiting (not started), running, done, failed or
-- not_started (stopped before it started). A running row holds a lease
-- while a job works it, so a job that died lets go after lease_until; one
-- waiting between tries has no lease and is taken again from not_before.
-- attempts counts the jobs that took it, and retries those that failed in
-- a way that may pass. asked_at is when it asked for its client secrets'
-- cleanups, once only: later takes do what it asked for. outcomes is what
-- came of each client secret, by key ID: {"state": deleted, failed,
-- unconfirmed or skipped, "reason", "message"}, recorded in the
-- transaction that asks for it or audits it (package bindings), the latest
-- for each key: never a value.
CREATE TABLE bulk_action_items (
    bulk_action_id uuid NOT NULL REFERENCES bulk_actions (id) ON DELETE CASCADE,
    position integer NOT NULL CHECK (position >= 1),
    object_id uuid NOT NULL,
    name text NOT NULL,
    entra_tenant_id uuid,
    state text NOT NULL CHECK (state IN ('skipped', 'waiting', 'running', 'done', 'failed', 'not_started')),
    reason text,
    message text CHECK (length(message) <= 2000),
    writes integer NOT NULL DEFAULT 0 CHECK (writes >= 0),
    key_ids uuid[] NOT NULL DEFAULT '{}',
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    retries integer NOT NULL DEFAULT 0 CHECK (retries >= 0),
    lease_until timestamptz,
    not_before timestamptz,
    asked_at timestamptz,
    outcomes jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(outcomes) = 'object'),
    finished_at timestamptz,
    PRIMARY KEY (bulk_action_id, position),
    UNIQUE (bulk_action_id, object_id),
    CHECK ((state = 'skipped') = (reason IS NOT NULL)),
    CHECK (lease_until IS NULL OR state = 'running')
);

-- A page of the result by outcome, and the next row to do, both in the
-- list's order; and the counts, by state.
CREATE INDEX bulk_action_items_state_idx ON bulk_action_items (bulk_action_id, state, position);

-- Each Entra tenant's budget for bulk writes (§8.6, D28): a token bucket, as
-- the refresh budgets are (00025), holding a minute's writes. full_at is
-- when it will be full again: until then it lacks one write for every
-- minute / budget left. A missing row is a full bucket. A throttled answer
-- from Entra pushes full_at out by Retry-After past empty, which pauses it.
CREATE TABLE bulk_write_budgets (
    entra_tenant_id uuid PRIMARY KEY,
    full_at timestamptz NOT NULL
);

-- Which bulk action asked for a cleanup of an Expired client secret, if one
-- did: its audit entry names it, and records what came of it on the action's
-- row. A person asking for it on its own takes it over, and clears it.
ALTER TABLE expired_client_secret_cleanups
    ADD COLUMN bulk_action_id uuid REFERENCES bulk_actions (id) ON DELETE SET NULL;

CREATE INDEX expired_client_secret_cleanups_bulk_idx
    ON expired_client_secret_cleanups (bulk_action_id, app_registration_id) WHERE bulk_action_id IS NOT NULL;

-- +goose Down
DROP INDEX expired_client_secret_cleanups_bulk_idx;
ALTER TABLE expired_client_secret_cleanups DROP COLUMN bulk_action_id;
DROP TABLE bulk_write_budgets;
DROP TABLE bulk_action_items;
DROP TABLE bulk_actions;
