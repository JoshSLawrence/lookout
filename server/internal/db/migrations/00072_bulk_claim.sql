-- +goose Up

-- Claim, in bulk (bulk-actions.md slice 4): app_registrations.claim claims
-- each app registration for one Team, as one Claim would.
--
-- team_id and team_name are the Team it claims for, which start sets, as
-- the dialog asks for it then. The name stays once the Team is deleted, so
-- the result line still reads; team_id is then NULL, and the rows left
-- fail, saying the Team was deleted. The Team is the Organization's own, by
-- its composite key.
--
-- owners_read_at is, for a Team owner's Claim, when Lookout's last sync
-- read the Entra owners the rows waiting were checked against as it was
-- prepared: the oldest of their Entra tenants', which the dialog says
-- ("Lookout's last sync, 6 minutes ago, has you as an Entra owner of these
-- 9"). NULL for an Organization admin's, which checks nobody's ownership,
-- and for every other action.
ALTER TABLE bulk_actions DROP CONSTRAINT bulk_actions_action_check;
ALTER TABLE bulk_actions ADD CONSTRAINT bulk_actions_action_check
    CHECK (action IN ('app_registrations.clean_up_expired', 'app_registrations.claim'));

ALTER TABLE bulk_actions
    ADD COLUMN team_id uuid,
    ADD COLUMN team_name text CHECK (team_name <> '' AND length(team_name) <= 100),
    ADD COLUMN owners_read_at timestamptz,
    ADD CONSTRAINT bulk_actions_team_fkey FOREIGN KEY (organization_id, team_id)
        REFERENCES teams (organization_id, id) ON DELETE SET NULL (team_id),
    ADD CONSTRAINT bulk_actions_team_named CHECK (team_id IS NULL OR team_name IS NOT NULL);

-- +goose Down
-- Earlier versions know only Clean up expired: a bulk Claim, and its rows,
-- go. The audit entries of what each claimed stay.
DELETE FROM bulk_actions WHERE action = 'app_registrations.claim';
ALTER TABLE bulk_actions
    DROP CONSTRAINT bulk_actions_team_named,
    DROP CONSTRAINT bulk_actions_team_fkey,
    DROP COLUMN owners_read_at,
    DROP COLUMN team_name,
    DROP COLUMN team_id;
ALTER TABLE bulk_actions DROP CONSTRAINT bulk_actions_action_check;
ALTER TABLE bulk_actions ADD CONSTRAINT bulk_actions_action_check
    CHECK (action IN ('app_registrations.clean_up_expired'));
