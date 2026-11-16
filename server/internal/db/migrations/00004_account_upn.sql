-- +goose Up

-- The Account's user principal name, when its ID token's preferred_username
-- is a UPN in a domain the home tenant has verified (auth.VerifiedUPN). It's
-- set at each sign-in. Invitations are matched against it, ignoring case,
-- and never against the email claim, which a tenant admin can set to
-- anyone's address.
ALTER TABLE accounts ADD COLUMN upn text CHECK (upn <> '');
CREATE INDEX accounts_lower_upn_idx ON accounts (lower(upn));

-- +goose Down
ALTER TABLE accounts DROP COLUMN upn;
