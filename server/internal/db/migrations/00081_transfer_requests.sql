-- +goose Up

-- Transfer requests (#408, docs/design/proposals/transfer-app-registration.md
-- §2.4): a Team owner of the Team that claims an app registration, who
-- can't manage the Team they want to give it to, asks that Team to take
-- it. A Team owner of the receiving Team, or an Organization admin,
-- accepts or declines it; accepting transfers it, as an immediate transfer
-- does (00080). Package claims changes them under the Organization's lock.
--
-- An app registration has at most one pending Transfer request. It doesn't
-- expire: its sender, a Team owner of the giving Team or an Organization
-- admin cancels it, or Lookout does (automatic is true) when the app
-- registration is released or either Team is deleted. A request outlives
-- its Teams, for the record, as claim_requests does: deleting a Team
-- cancels its pending requests first, then sets that Team's ID to NULL,
-- and the names keep what they were called. It goes with its app
-- registration when Lookout drops one deleted in Entra, whose entry
-- records the cancellation first.
CREATE TABLE transfer_requests (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL,
    app_registration_id uuid NOT NULL,
    -- The giving Team, which claimed the app registration when it was sent.
    from_team_id uuid,
    from_team_name text NOT NULL CHECK (from_team_name <> ''),
    -- The receiving Team.
    to_team_id uuid,
    to_team_name text NOT NULL CHECK (to_team_name <> ''),
    requested_by uuid REFERENCES accounts (id) ON DELETE SET NULL,
    -- The sender's optional note to the receiving Team.
    note text CHECK (note <> '' AND length(note) <= 2000),
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'accepted', 'declined', 'cancelled')),
    created_at timestamptz NOT NULL DEFAULT now(),
    decided_at timestamptz,
    decided_by uuid REFERENCES accounts (id) ON DELETE SET NULL,
    -- Why it was decided as it was: the decliner's reason, if they gave
    -- one, or what cancelled it automatically.
    reason text CHECK (length(reason) <= 2000),
    automatic boolean NOT NULL DEFAULT false,
    FOREIGN KEY (app_registration_id, organization_id)
        REFERENCES app_registrations (id, organization_id) ON DELETE CASCADE,
    FOREIGN KEY (organization_id, from_team_id) REFERENCES teams (organization_id, id) ON DELETE SET NULL (from_team_id),
    FOREIGN KEY (organization_id, to_team_id) REFERENCES teams (organization_id, id) ON DELETE SET NULL (to_team_id),
    CHECK ((status = 'pending') = (decided_at IS NULL)),
    CHECK (status <> 'pending' OR (from_team_id IS NOT NULL AND to_team_id IS NOT NULL)),
    CHECK (from_team_id <> to_team_id)
);

CREATE UNIQUE INDEX transfer_requests_pending_key ON transfer_requests (app_registration_id)
    WHERE status = 'pending';
-- The Requests view: the Organization's pending requests, oldest first,
-- and its decided ones, newest first, as claim_requests has them.
CREATE INDEX transfer_requests_organization_pending_idx ON transfer_requests (organization_id, created_at)
    WHERE status = 'pending';
CREATE INDEX transfer_requests_organization_decided_idx ON transfer_requests (organization_id, decided_at DESC)
    WHERE status <> 'pending';
-- Deleting a Team cancels the pending requests from it and to it.
CREATE INDEX transfer_requests_from_team_idx ON transfer_requests (from_team_id) WHERE from_team_id IS NOT NULL;
CREATE INDEX transfer_requests_to_team_idx ON transfer_requests (to_team_id) WHERE to_team_id IS NOT NULL;
-- Transfer requests share the Request budget with claim requests and
-- Membership requests (GetRecentRequestsBy).
CREATE INDEX transfer_requests_requested_by_idx ON transfer_requests (organization_id, requested_by, created_at);

-- A bulk Approve, Deny or Cancel in Requests skips each Transfer request
-- it selects, with the reason (bulk-actions.md §6.3): a transfer is
-- accepted on its own, after reading what it brings. Its row is never
-- done.
ALTER TABLE bulk_action_items DROP CONSTRAINT bulk_action_items_object_kind_check;
ALTER TABLE bulk_action_items ADD CONSTRAINT bulk_action_items_object_kind_check
    CHECK (object_kind IN ('claim', 'membership', 'transfer'));

-- +goose Down
DELETE FROM bulk_action_items WHERE object_kind = 'transfer';
ALTER TABLE bulk_action_items DROP CONSTRAINT bulk_action_items_object_kind_check;
ALTER TABLE bulk_action_items ADD CONSTRAINT bulk_action_items_object_kind_check
    CHECK (object_kind IN ('claim', 'membership'));
DROP TABLE transfer_requests;
