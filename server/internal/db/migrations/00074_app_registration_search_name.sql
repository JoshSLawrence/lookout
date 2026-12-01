-- +goose Up

-- An app registration's display name, folded by search_fold as search_text
-- is, in a generated column, so the master list's search ranks its matches
-- by reading it rather than folding each match's name again
-- (lists-at-scale.md §5.3, "As built: slice 8"), as migration 00070 did for
-- members. Its search_text is the name and the application (client) ID
-- together, so it isn't the name's. A search for one letter can match
-- every app registration in an Organization, and folding 5,000 names took
-- most of its time.
ALTER TABLE app_registrations ADD COLUMN search_name text GENERATED ALWAYS AS (search_fold(display_name)) STORED;

-- +goose Down
ALTER TABLE app_registrations DROP COLUMN search_name;
