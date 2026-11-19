-- +goose Up

-- A Team member's Opt-out (GLOSSARY.md): their choice not to receive one
-- group of a Team's email, its Team digest, its Routine updates or its
-- Needs attention emails (notify.GroupOf). No row means they receive it,
-- so a new Team or Team member needs none. Leaving the Team, or the
-- Organization, deletes the member's rows, so rejoining starts with every
-- group on. A Team owner always gets Needs attention: their row for it, if
-- they made one as a Team member, is kept and ignored while they're a Team
-- owner (ListTeamEmailOptOuts).
CREATE TABLE team_email_opt_outs (
    team_id uuid NOT NULL,
    account_id uuid NOT NULL,
    organization_id uuid NOT NULL,
    email_group text NOT NULL CHECK (email_group IN ('digest', 'routine', 'attention')),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (team_id, account_id, email_group),
    FOREIGN KEY (team_id, account_id) REFERENCES team_members (team_id, account_id) ON DELETE CASCADE,
    FOREIGN KEY (organization_id, team_id) REFERENCES teams (organization_id, id) ON DELETE CASCADE
);

CREATE INDEX team_email_opt_outs_account_idx ON team_email_opt_outs (organization_id, account_id);

-- +goose Down
DROP TABLE team_email_opt_outs;
