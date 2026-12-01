-- +goose Up

-- A member's display name, folded by search_fold as search_text is, in a
-- generated column, so a member search ranks its matches by reading it
-- rather than folding each match's name again (lists-at-scale.md §5.3,
-- "As built: slice 4"). A search for one or two letters can match every
-- member of an Organization, and folding 10,000 names took half its time.
-- A Team's search_text is its name alone, so Teams need no such column.
ALTER TABLE accounts ADD COLUMN search_name text GENERATED ALWAYS AS (search_fold(display_name)) STORED;

-- +goose Down
ALTER TABLE accounts DROP COLUMN search_name;
