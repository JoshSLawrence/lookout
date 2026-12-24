-- +goose Up

-- rotation_bindings.update_to_defaults updates each Rotation binding's values
-- to what a new binding of its Team would get
-- (docs/design/proposals/defaults-grandfathering.md §2). update_values are
-- the values chosen as it starts, by their API names, as a Claim's Team is;
-- the job reads them, and no other action has any.
--
-- The list of actions is 00078's, with this one added.
ALTER TABLE bulk_actions ADD COLUMN update_values text[];
ALTER TABLE bulk_actions DROP CONSTRAINT bulk_actions_action_check;
ALTER TABLE bulk_actions ADD CONSTRAINT bulk_actions_action_check
    CHECK (action IN ('app_registrations.clean_up_expired', 'app_registrations.claim', 'app_registrations.request',
        'requests.approve', 'requests.deny', 'requests.cancel', 'teams.delete',
        'team_members.remove', 'members.remove', 'invitations.revoke', 'invitations.resend',
        'rotation_bindings.update_to_defaults'));

-- +goose Down
-- Earlier versions don't know the action: its bulk actions go, with their
-- rows. The bindings it updated keep their values, and their audit entries.
DELETE FROM bulk_actions WHERE action = 'rotation_bindings.update_to_defaults';
ALTER TABLE bulk_actions DROP CONSTRAINT bulk_actions_action_check;
ALTER TABLE bulk_actions ADD CONSTRAINT bulk_actions_action_check
    CHECK (action IN ('app_registrations.clean_up_expired', 'app_registrations.claim', 'app_registrations.request',
        'requests.approve', 'requests.deny', 'requests.cancel', 'teams.delete',
        'team_members.remove', 'members.remove', 'invitations.revoke', 'invitations.resend'));
ALTER TABLE bulk_actions DROP COLUMN update_values;
