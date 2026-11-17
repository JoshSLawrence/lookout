-- +goose Up

-- Why each notification email went to its recipient: the first recipient
-- path that reached the person, which the email's footer and the Email
-- deliveries page show. reason_team is the Team that path names: the Team
-- the recipient is a member or Team owner of, whose Recipients list their
-- address, or whose Subscription matched. It never names an Account's own
-- Subscription, whose rules belong to the Account alone. Deliveries
-- recorded before this have neither.
ALTER TABLE notification_deliveries
    ADD COLUMN reason text CHECK (reason IN (
        'team_member', 'team_owner', 'team_recipient', 'subscription', 'organization_admin',
        'organization_digest', 'invitee', 'requester', 'test'
    )),
    ADD COLUMN reason_team text CHECK (reason_team <> ''),
    ADD CHECK (reason IS NOT NULL OR reason_team IS NULL);

-- +goose Down
ALTER TABLE notification_deliveries DROP COLUMN reason_team, DROP COLUMN reason;
