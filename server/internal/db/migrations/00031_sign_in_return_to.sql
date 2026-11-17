-- +goose Up

-- The page of the web app to return to once a sign-in attempt succeeds,
-- such as /o/contoso/teams. NULL lands in the Default Organization. The API
-- checks it when sign-in starts and again when it finishes
-- (signin.ReturnTo); this only bounds what's stored.
ALTER TABLE sign_in_attempts
    ADD COLUMN return_to text CHECK (left(return_to, 1) = '/' AND length(return_to) <= 2048);

-- +goose Down
ALTER TABLE sign_in_attempts DROP COLUMN return_to;
