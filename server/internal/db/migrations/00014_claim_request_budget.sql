-- +goose Up

-- Claim requests email every Organization admin, so each Account may
-- submit only a few an hour in an Organization, and a Team submitting
-- again for the same app registration within the hour emails nobody.
-- These indexes answer both checks.
CREATE INDEX claim_requests_requested_by_idx ON claim_requests (organization_id, requested_by, created_at);
CREATE INDEX claim_requests_team_app_idx ON claim_requests (team_id, app_registration_id, created_at)
    WHERE team_id IS NOT NULL;

-- +goose Down
DROP INDEX claim_requests_team_app_idx;
DROP INDEX claim_requests_requested_by_idx;
