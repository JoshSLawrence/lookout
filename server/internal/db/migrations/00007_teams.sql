-- +goose Up

-- A group of Organization members that claims app registrations and is
-- responsible for them. Names are unique in an Organization, ignoring case.
CREATE TABLE teams (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    name text NOT NULL CHECK (name <> '' AND length(name) <= 100),
    created_by uuid NOT NULL REFERENCES accounts (id),
    created_at timestamptz NOT NULL DEFAULT now(),
    -- The target of team_members' composite foreign key, which keeps every
    -- Team membership inside the Team's own Organization.
    CONSTRAINT teams_organization_id_id_key UNIQUE (organization_id, id)
);

CREATE UNIQUE INDEX teams_organization_lower_name_key ON teams (organization_id, lower(name));

-- Team members and Team owners. A Team member must be a member of the
-- Team's Organization: both foreign keys include organization_id, so a row
-- can't join a Team to an Account from another Organization, and leaving
-- the Organization ends the Account's Team memberships.
CREATE TABLE team_members (
    team_id uuid NOT NULL,
    organization_id uuid NOT NULL,
    account_id uuid NOT NULL,
    role text NOT NULL CHECK (role IN ('member', 'owner')),
    added_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (team_id, account_id),
    FOREIGN KEY (organization_id, team_id) REFERENCES teams (organization_id, id) ON DELETE CASCADE,
    FOREIGN KEY (organization_id, account_id)
        REFERENCES organization_members (organization_id, account_id) ON DELETE CASCADE
);

CREATE INDEX team_members_organization_account_idx ON team_members (organization_id, account_id);

-- Every Team keeps at least one Team owner. The application enforces that
-- while holding a lock on the Organization's row, so concurrent changes
-- can't remove the last one. These deferred triggers are a second line: a
-- transaction that would leave a Team with no Team owner fails to commit.
-- +goose StatementBegin
CREATE FUNCTION teams_keep_an_owner() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    team uuid;
BEGIN
    IF TG_TABLE_NAME = 'teams' THEN
        team := NEW.id;
    ELSE
        team := OLD.team_id;
    END IF;
    IF EXISTS (SELECT 1 FROM teams WHERE id = team)
        AND NOT EXISTS (SELECT 1 FROM team_members WHERE team_id = team AND role = 'owner') THEN
        RAISE EXCEPTION 'Team % would have no Team owner: every Team keeps at least one', team
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

CREATE CONSTRAINT TRIGGER teams_start_with_an_owner
    AFTER INSERT ON teams
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION teams_keep_an_owner();

CREATE CONSTRAINT TRIGGER team_members_keep_an_owner
    AFTER UPDATE OR DELETE ON team_members
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION teams_keep_an_owner();

-- +goose Down
DROP TABLE team_members;
DROP TABLE teams;
DROP FUNCTION teams_keep_an_owner();
