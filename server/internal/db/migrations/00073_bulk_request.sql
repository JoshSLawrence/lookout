-- +goose Up

-- Request, in bulk (bulk-actions.md slice 5): app_registrations.request
-- submits a claim request for each app registration, for one Team, with one
-- justification, as one Request would.
--
-- justification is what start was given, which every row's claim request
-- has. The Team is team_id and team_name, as a Claim's.
ALTER TABLE bulk_actions DROP CONSTRAINT bulk_actions_action_check;
ALTER TABLE bulk_actions ADD CONSTRAINT bulk_actions_action_check
    CHECK (action IN ('app_registrations.clean_up_expired', 'app_registrations.claim', 'app_registrations.request'));
ALTER TABLE bulk_actions
    ADD COLUMN justification text CHECK (justification <> '' AND char_length(justification) <= 2000);

-- A bulk Request counts once against the Requests an Account may submit in
-- an hour (D11), as it starts: GetRecentRequestsBy counts it by started_at,
-- and its rows' claim requests, which name it, not at all.
CREATE INDEX bulk_actions_requests_idx ON bulk_actions (organization_id, account_id, started_at)
    WHERE action = 'app_registrations.request';

-- The bulk Request a claim request was submitted by, if any. Once the bulk
-- action is purged, 30 days after it ends, it's NULL: long past the hour the
-- budget looks at.
ALTER TABLE claim_requests ADD COLUMN bulk_action_id uuid REFERENCES bulk_actions (id) ON DELETE SET NULL;
CREATE INDEX claim_requests_bulk_action_idx ON claim_requests (bulk_action_id) WHERE bulk_action_id IS NOT NULL;

-- A bulk action's emails (§8.7). Each row records its events as one action
-- would, with the bulk action's ID, held: no delivery is queued. When the
-- bulk action ends or is stopped, the events of one kind for the same
-- recipients are sent as one email, a new event that lists what they were
-- about, and the rest each as it is (notify.Recorder.SendHeld). Neither
-- column has a foreign key: an event outlives its bulk action, which is
-- purged after 30 days, and the event after 90.
ALTER TABLE notification_events
    ADD COLUMN bulk_action_id uuid,
    ADD COLUMN held boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT notification_events_held_check CHECK (NOT held OR bulk_action_id IS NOT NULL);
CREATE INDEX notification_events_held_idx ON notification_events (bulk_action_id) WHERE held;

-- +goose Down
-- Earlier versions know neither a bulk Request nor held emails. A bulk
-- Request, and its rows, go; the claim requests it submitted stay, with
-- their audit entries. An email a bulk Claim still held, as one ran across
-- the downgrade, stays unsent: an earlier version sends no held event.
DELETE FROM bulk_actions WHERE action = 'app_registrations.request';
DROP INDEX notification_events_held_idx;
ALTER TABLE notification_events
    DROP CONSTRAINT notification_events_held_check,
    DROP COLUMN held,
    DROP COLUMN bulk_action_id;
DROP INDEX claim_requests_bulk_action_idx;
ALTER TABLE claim_requests DROP COLUMN bulk_action_id;
DROP INDEX bulk_actions_requests_idx;
ALTER TABLE bulk_actions DROP COLUMN justification;
ALTER TABLE bulk_actions DROP CONSTRAINT bulk_actions_action_check;
ALTER TABLE bulk_actions ADD CONSTRAINT bulk_actions_action_check
    CHECK (action IN ('app_registrations.clean_up_expired', 'app_registrations.claim'));
