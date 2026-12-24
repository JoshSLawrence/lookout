-- +goose Up

-- The role an Invitation gives (GLOSSARY.md,
-- docs/design/proposals/invitation-roles.md): what the invitee becomes in
-- the Organization when they accept. An Organization admin chooses it when
-- inviting, and can change it until it's answered or revoked. Invitations
-- from before this give the member role, as they always did.
ALTER TABLE invitations ADD COLUMN role text NOT NULL DEFAULT 'member' CHECK (role IN ('member', 'admin'));

-- +goose Down
ALTER TABLE invitations DROP COLUMN role;
