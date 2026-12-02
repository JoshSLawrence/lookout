-- +goose Up

-- Members, in bulk (bulk-actions.md slice 8): team_members.remove removes
-- each of a Team's members from it, members.remove removes each member
-- from the Organization, and invitations.revoke and invitations.resend
-- revoke or resend each Invitation, each as the single action would.
--
-- A team_members.remove is of one Team's members: its Team is team_id and
-- team_name, as a Claim's is, set as it's prepared rather than as it
-- starts, as the Team is the list's. Deleted, team_id goes and the name
-- stays, and the rows left fail, saying the Team was deleted.
--
-- The list of actions is 00077's, slice 7's, with these four added.
ALTER TABLE bulk_actions DROP CONSTRAINT bulk_actions_action_check;
ALTER TABLE bulk_actions ADD CONSTRAINT bulk_actions_action_check
    CHECK (action IN ('app_registrations.clean_up_expired', 'app_registrations.claim', 'app_registrations.request',
        'requests.approve', 'requests.deny', 'requests.cancel', 'teams.delete',
        'team_members.remove', 'members.remove', 'invitations.revoke', 'invitations.resend'));

-- +goose Down
-- Earlier versions know none of these actions: they go, with their rows.
-- Who each removed stays removed, and each Invitation stays as it was left,
-- with their audit entries. An Invitation email one still held as Lookout
-- is downgraded, as one ran, stays unsent: its bulk action is gone, so
-- nothing ends it and sends what it held, and the invitee still finds the
-- Invitation on their Account page. The list it restores is 00077's.
DELETE FROM bulk_actions WHERE action IN ('team_members.remove', 'members.remove', 'invitations.revoke', 'invitations.resend');
ALTER TABLE bulk_actions DROP CONSTRAINT bulk_actions_action_check;
ALTER TABLE bulk_actions ADD CONSTRAINT bulk_actions_action_check
    CHECK (action IN ('app_registrations.clean_up_expired', 'app_registrations.claim', 'app_registrations.request',
        'requests.approve', 'requests.deny', 'requests.cancel', 'teams.delete'));
