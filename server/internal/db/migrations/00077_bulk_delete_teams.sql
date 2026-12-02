-- +goose Up

-- Delete Teams, in bulk (bulk-actions.md slice 7): teams.delete deletes each
-- Team as one Delete Team would: it ends every membership of it, releases
-- every app registration it claims, deleting their Rotation bindings, and
-- cancels its pending requests.
--
-- The actions allowed are 00076's, Approve, Deny and Cancel requests
-- included, and this one.
ALTER TABLE bulk_actions DROP CONSTRAINT bulk_actions_action_check;
ALTER TABLE bulk_actions ADD CONSTRAINT bulk_actions_action_check
    CHECK (action IN ('app_registrations.clean_up_expired', 'app_registrations.claim', 'app_registrations.request',
        'requests.approve', 'requests.deny', 'requests.cancel', 'teams.delete'));

-- What a Team's row takes with it, as it was prepared, for the table of
-- what goes in its dialog (§7.3): its members, its claims, the Rotation
-- bindings on the app registrations it claims, and its pending requests,
-- claim requests and Membership requests, each a count. Set on each row to
-- do as it's prepared, and kept whatever becomes of the row; NULL for one
-- skipped as it's prepared, which the person may not delete, and for every
-- other action's rows.
ALTER TABLE bulk_action_items
    ADD COLUMN takes jsonb CHECK (takes IS NULL OR jsonb_typeof(takes) = 'object');

-- +goose Down
-- Earlier versions don't know this action: it goes, with its rows. The
-- Teams it deleted stay deleted, with their audit entries.
DELETE FROM bulk_actions WHERE action = 'teams.delete';
ALTER TABLE bulk_action_items DROP COLUMN takes;
ALTER TABLE bulk_actions DROP CONSTRAINT bulk_actions_action_check;
ALTER TABLE bulk_actions ADD CONSTRAINT bulk_actions_action_check
    CHECK (action IN ('app_registrations.clean_up_expired', 'app_registrations.claim', 'app_registrations.request',
        'requests.approve', 'requests.deny', 'requests.cancel'));
