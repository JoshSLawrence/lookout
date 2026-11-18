-- +goose Up

-- A Subscription belongs to an Account only (GLOSSARY.md). Teams no longer
-- have Subscriptions: a Team takes on app registrations by claiming them,
-- and anyone who wants other email sets up their own Subscription.
--
-- DATA LOSS: this deletes every Team's Subscriptions. They aren't turned
-- into Account Subscriptions, which would email people who never asked
-- for it, and Down can't bring them back. Their audit entries stay.
DELETE FROM subscriptions WHERE team_id IS NOT NULL;

-- Dropping team_id drops its foreign key to teams, its index and the
-- check that a Subscription has exactly one Subscriber.
ALTER TABLE subscriptions DROP COLUMN team_id;
ALTER TABLE subscriptions ALTER COLUMN account_id SET NOT NULL;
DROP INDEX subscriptions_account_idx;
CREATE INDEX subscriptions_account_idx ON subscriptions (organization_id, account_id, created_at);

-- A delivery that a Team's Subscription reached named that Team in
-- reason_team, and its footer said so. No path reaches anyone that way any
-- more, and from now on a Subscription reason never names a Team. One
-- already sent keeps its history: a Subscription reached the recipient,
-- so only the Team's name goes. One not yet sent is rendered again from
-- its reason, so its reason becomes unknown, as for one recorded before
-- Lookout kept reasons: its footer says only who it went to, rather than
-- naming a Subscription that's gone or claiming the recipient's own
-- matched.
UPDATE notification_deliveries SET reason_team = NULL
WHERE reason = 'subscription' AND reason_team IS NOT NULL AND status = 'sent';
UPDATE notification_deliveries SET reason = NULL, reason_team = NULL
WHERE reason = 'subscription' AND reason_team IS NOT NULL;
ALTER TABLE notification_deliveries
    ADD CONSTRAINT notification_deliveries_subscription_reason_check
        CHECK (reason <> 'subscription' OR reason_team IS NULL);

-- +goose Down
-- Restores the schema only: the Team Subscriptions Up deleted, and the
-- reasons it cleared, are gone.
ALTER TABLE notification_deliveries DROP CONSTRAINT notification_deliveries_subscription_reason_check;

DROP INDEX subscriptions_account_idx;
ALTER TABLE subscriptions
    ALTER COLUMN account_id DROP NOT NULL,
    ADD COLUMN team_id uuid,
    ADD CHECK ((account_id IS NULL) <> (team_id IS NULL)),
    ADD FOREIGN KEY (organization_id, team_id) REFERENCES teams (organization_id, id) ON DELETE CASCADE;
CREATE INDEX subscriptions_account_idx ON subscriptions (organization_id, account_id, created_at) WHERE account_id IS NOT NULL;
CREATE INDEX subscriptions_team_idx ON subscriptions (team_id, created_at) WHERE team_id IS NOT NULL;
