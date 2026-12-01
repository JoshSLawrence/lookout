-- +goose Up

-- Approve, Deny and Cancel requests, in bulk (bulk-actions.md slice 6):
-- requests.approve and requests.deny decide each request as one Approve or
-- Deny would, with one reason for all of them; requests.cancel withdraws
-- each of the person's own, as one Cancel would.
--
-- reason is what start was given for an Approve or a Deny: optional, as one
-- decision's is, so NULL when none was given, and for every other action.
ALTER TABLE bulk_actions DROP CONSTRAINT bulk_actions_action_check;
ALTER TABLE bulk_actions ADD CONSTRAINT bulk_actions_action_check
    CHECK (action IN ('app_registrations.clean_up_expired', 'app_registrations.claim', 'app_registrations.request',
        'requests.approve', 'requests.deny', 'requests.cancel'));
ALTER TABLE bulk_actions
    ADD COLUMN reason text CHECK (reason <> '' AND char_length(reason) <= 2000);

-- A request's row says which kind it is: a claim request or a Membership
-- request, each in its own table. NULL for an app registration's row.
ALTER TABLE bulk_action_items
    ADD COLUMN object_kind text CHECK (object_kind IN ('claim', 'membership'));

-- +goose Down
-- Earlier versions know none of these actions: they go, with their rows.
-- What each decided or cancelled stays, with its audit entry. An email one
-- still held as Lookout is downgraded, as one ran, stays unsent: its bulk
-- action is gone, so nothing ends it and sends what it held.
DELETE FROM bulk_actions WHERE action IN ('requests.approve', 'requests.deny', 'requests.cancel');
ALTER TABLE bulk_action_items DROP COLUMN object_kind;
ALTER TABLE bulk_actions DROP COLUMN reason;
ALTER TABLE bulk_actions DROP CONSTRAINT bulk_actions_action_check;
ALTER TABLE bulk_actions ADD CONSTRAINT bulk_actions_action_check
    CHECK (action IN ('app_registrations.clean_up_expired', 'app_registrations.claim', 'app_registrations.request'));
