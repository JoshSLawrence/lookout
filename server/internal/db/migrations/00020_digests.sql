-- +goose Up

-- The Organization's time zone, as an IANA name such as Europe/London.
-- Team digests go out at their time of day in it. Package digest checks the
-- name against the time zone database before saving it.
ALTER TABLE organizations
    ADD COLUMN time_zone text NOT NULL DEFAULT 'UTC' CHECK (time_zone <> '' AND length(time_zone) <= 64);

-- A Team's Team digest settings. A Team without a row has the defaults:
-- weekly, on Monday at 08:00 in the Organization's time zone, covering what
-- happened since the Team was created. send_minute is the time of day in
-- minutes after midnight, and weekday is Go's time.Weekday (0 is Sunday),
-- used only when cadence is weekly. enabled_at is when the digest was last
-- turned on: the first digest after it covers from then, not all history.
CREATE TABLE team_digest_settings (
    team_id uuid PRIMARY KEY,
    organization_id uuid NOT NULL,
    cadence text NOT NULL CHECK (cadence IN ('off', 'daily', 'weekly')),
    send_minute integer NOT NULL CHECK (send_minute BETWEEN 0 AND 1439),
    weekday integer NOT NULL CHECK (weekday BETWEEN 0 AND 6),
    enabled_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    -- NULL when Lookout set it, as for the Teams this migration backfills.
    updated_by uuid REFERENCES accounts (id) ON DELETE SET NULL,
    FOREIGN KEY (organization_id, team_id) REFERENCES teams (organization_id, id) ON DELETE CASCADE
);

-- Teams that exist now get the defaults, enabled now, so their first digest
-- covers from this deployment onwards rather than their whole history.
INSERT INTO team_digest_settings (team_id, organization_id, cadence, send_minute, weekday)
SELECT id, organization_id, 'weekly', 480, 1 FROM teams;

-- An Organization member's Organization digest settings. A member without
-- a row hasn't opted in. The member chooses its own time zone. As for Team
-- digests, enabled_at is when it was last turned on.
CREATE TABLE organization_digest_settings (
    organization_id uuid NOT NULL,
    account_id uuid NOT NULL,
    cadence text NOT NULL CHECK (cadence IN ('off', 'daily', 'weekly')),
    send_minute integer NOT NULL CHECK (send_minute BETWEEN 0 AND 1439),
    weekday integer NOT NULL CHECK (weekday BETWEEN 0 AND 6),
    time_zone text NOT NULL CHECK (time_zone <> '' AND length(time_zone) <= 64),
    enabled_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (organization_id, account_id),
    FOREIGN KEY (organization_id, account_id)
        REFERENCES organization_members (organization_id, account_id) ON DELETE CASCADE
);

-- One digest period of one digest target: a Team (team_id) or an
-- Organization member's Organization digest (account_id). period_end is the
-- scheduled send time that closes the period, and the unique indexes below
-- refuse a second run of the same target and period, from a later run of
-- the scheduler, a restarted worker or a concurrent one. status is sent, with
-- the notification event that delivers it, or empty: nothing to report, so
-- nothing was sent. The next period starts at period_end.
CREATE TABLE digest_runs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    team_id uuid,
    account_id uuid,
    period_start timestamptz NOT NULL,
    period_end timestamptz NOT NULL,
    -- When the digest after this one is due, as scheduled when this one ran.
    next_at timestamptz NOT NULL,
    status text NOT NULL CHECK (status IN ('sent', 'empty')),
    event_id uuid REFERENCES notification_events (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK ((team_id IS NULL) <> (account_id IS NULL)),
    CHECK (period_start < period_end AND period_end < next_at),
    FOREIGN KEY (organization_id, team_id) REFERENCES teams (organization_id, id) ON DELETE CASCADE,
    FOREIGN KEY (organization_id, account_id)
        REFERENCES organization_members (organization_id, account_id) ON DELETE CASCADE
);

CREATE UNIQUE INDEX digest_runs_team_period_key ON digest_runs (team_id, period_end) WHERE team_id IS NOT NULL;
CREATE UNIQUE INDEX digest_runs_account_period_key ON digest_runs (organization_id, account_id, period_end)
    WHERE account_id IS NOT NULL;
CREATE INDEX digest_runs_period_end_idx ON digest_runs (period_end);

-- A Team digest reads the events about its Team's claimed app
-- registrations in its period, by the Team that claimed them when each
-- happened (team_id, from migration 00019).
CREATE INDEX notification_events_team_created_at_idx ON notification_events (organization_id, team_id, created_at);

-- +goose Down
DROP INDEX notification_events_team_created_at_idx;
DROP TABLE digest_runs;
DROP TABLE organization_digest_settings;
DROP TABLE team_digest_settings;
ALTER TABLE organizations DROP COLUMN time_zone;
