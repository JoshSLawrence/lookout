-- +goose Up

-- The Invitations tab pages, newest first, by keyset (lists-at-scale.md
-- slice 9): an Organization's Invitations by when they were sent first,
-- then by ID, so a page reads only its own rows, whatever every other
-- Organization has. Invitations are kept once answered, so an Organization
-- that has invited for years has thousands.
CREATE INDEX invitations_organization_created_idx ON invitations (organization_id, created_at DESC, id DESC);

-- +goose Down
DROP INDEX invitations_organization_created_idx;
