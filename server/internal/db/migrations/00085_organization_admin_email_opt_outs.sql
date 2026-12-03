-- +goose Up

-- An Organization admin's Opt-out (GLOSSARY.md,
-- docs/design/proposals/admin-email.md §4): their choice not to receive one
-- group of Organization admin email, the email Lookout sends to every
-- Organization admin because they're one: its Routine updates, its Needs
-- attention emails or its Claim requests (notify.AdminGroupOf). No row
-- means they receive it, so a new Organization admin needs none. It stops
-- only the Organization admin path to them: a Team they're on, or their own
-- Subscription, still reaches them. Leaving the Organization deletes their
-- rows (the foreign key), and so does being made a member
-- (tenancy.SetMemberRole), so an Organization admin made one again starts
-- with every group on. The Deliverer reads only Organization admins' rows.
CREATE TABLE organization_admin_email_opt_outs (
    organization_id uuid NOT NULL,
    account_id uuid NOT NULL,
    email_group text NOT NULL CHECK (email_group IN ('routine', 'attention', 'claim_requests')),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (organization_id, account_id, email_group),
    FOREIGN KEY (organization_id, account_id)
        REFERENCES organization_members (organization_id, account_id) ON DELETE CASCADE
);

-- +goose Down
DROP TABLE organization_admin_email_opt_outs;
