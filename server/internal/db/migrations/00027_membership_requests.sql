-- +goose Up

-- Membership requests: an Organization member asking to join a Team as a
-- Team member. One of the Team's Team owners, or an Organization admin,
-- approves or denies it; approving adds the requester to the Team in the
-- same transaction. Package tenancy changes them under the Organization's
-- lock.
--
-- An Account has at most one pending request per Team. Lookout decides a
-- pending request itself (automatic is true) when a Team owner adds the
-- requester directly, which approves it, and when the Team is deleted or
-- the requester leaves the Organization, which cancel it. A request
-- outlives its Team, for the record: deleting the Team cancels its pending
-- requests first, then sets team_id to NULL on all of them, and team_name
-- keeps what it was called. requested_by outlives nothing: it's NULL once
-- the Account is gone, as on claim_requests.
CREATE TABLE membership_requests (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    team_id uuid,
    team_name text NOT NULL CHECK (team_name <> ''),
    requested_by uuid REFERENCES accounts (id) ON DELETE SET NULL,
    -- The requester's optional message to the Team's owners.
    message text CHECK (message <> '' AND length(message) <= 2000),
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'denied', 'cancelled')),
    created_at timestamptz NOT NULL DEFAULT now(),
    decided_at timestamptz,
    decided_by uuid REFERENCES accounts (id) ON DELETE SET NULL,
    -- Why it was decided as it was: the decider's reason, if they gave
    -- one, or what decided it automatically.
    reason text CHECK (length(reason) <= 2000),
    automatic boolean NOT NULL DEFAULT false,
    FOREIGN KEY (organization_id, team_id) REFERENCES teams (organization_id, id) ON DELETE SET NULL (team_id),
    CHECK ((status = 'pending') = (decided_at IS NULL)),
    CHECK (status <> 'pending' OR team_id IS NOT NULL)
);

CREATE UNIQUE INDEX membership_requests_pending_key ON membership_requests (team_id, requested_by)
    WHERE status = 'pending';
-- The Requests view: the Organization's pending requests, oldest first,
-- and its recently decided ones, newest first.
CREATE INDEX membership_requests_organization_pending_idx ON membership_requests (organization_id, created_at)
    WHERE status = 'pending';
CREATE INDEX membership_requests_organization_decided_idx ON membership_requests (organization_id, decided_at DESC)
    WHERE status <> 'pending';
CREATE INDEX membership_requests_team_idx ON membership_requests (team_id) WHERE team_id IS NOT NULL;
-- Claim requests and Membership requests share one budget per Account per
-- Organization, and asking to join the same Team again within the hour
-- emails nobody. This index answers both checks, as
-- claim_requests_requested_by_idx does for claim requests.
CREATE INDEX membership_requests_requested_by_idx ON membership_requests (organization_id, requested_by, created_at);

-- +goose Down
DROP TABLE membership_requests;
