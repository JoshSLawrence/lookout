-- +goose Up

-- The one search (lists-at-scale.md §5): pg_trgm lets a GIN index serve
-- LIKE '%…%' and close matches, and unaccent folds accents. Both ship with
-- PostgreSQL. The owner role may not create them, as it has no CREATE on the
-- database, so each setup's bootstrap creates them as the database
-- superuser, beside the roles (docs/self-hosting.md, "Database roles"), and
-- these two lines find them and do nothing. On an install whose bootstrap ran
-- before they were added, migrate stops before applying anything, and says
-- how to create them (db.checkSearchExtensions).
CREATE EXTENSION IF NOT EXISTS pg_trgm;
CREATE EXTENSION IF NOT EXISTS unaccent;

-- search_fold is the matching rules' folding (§5.2), for the rows and for
-- what was typed alike: lower case, accents removed, spaces trimmed and
-- collapsed. unaccent() isn't immutable, as its dictionary could change, so
-- it can't be indexed directly; naming the dictionary makes it safe to mark
-- this immutable, which is the documented way. Every name is qualified, so it
-- folds the same whatever the search_path, as in a restore. If a PostgreSQL
-- upgrade changes unaccent's rules, REINDEX the indexes below.
-- +goose StatementBegin
CREATE FUNCTION search_fold(text) RETURNS text
    LANGUAGE sql IMMUTABLE PARALLEL SAFE STRICT
    AS $$ SELECT pg_catalog.btrim(pg_catalog.regexp_replace(pg_catalog.lower(public.unaccent('public.unaccent', $1)), '\s+', ' ', 'g')) $$;
-- +goose StatementEnd

-- Each searched list's fields, folded, in one generated column, so no write
-- path has to remember it: the members' name, email and username; a Team's
-- name; an app registration's name and application (client) ID (§5.7).
ALTER TABLE accounts ADD COLUMN search_text text GENERATED ALWAYS AS
    (search_fold(display_name || ' ' || coalesce(email, '') || ' ' || coalesce(username, ''))) STORED;
CREATE INDEX accounts_search_trgm_idx ON accounts USING gin (search_text gin_trgm_ops);
-- The members' order by name, for paging them (§4).
CREATE INDEX accounts_sort_name_idx ON accounts (search_fold(display_name), id);

ALTER TABLE teams ADD COLUMN search_text text GENERATED ALWAYS AS (search_fold(name)) STORED;
CREATE INDEX teams_search_trgm_idx ON teams USING gin (search_text gin_trgm_ops);

ALTER TABLE app_registrations ADD COLUMN search_text text GENERATED ALWAYS AS
    (search_fold(display_name || ' ' || app_id::text)) STORED;
CREATE INDEX app_registrations_search_trgm_idx ON app_registrations USING gin (search_text gin_trgm_ops);

-- +goose Down
-- The extensions stay: the owner role didn't create them, and may not drop
-- them.
DROP INDEX app_registrations_search_trgm_idx;
ALTER TABLE app_registrations DROP COLUMN search_text;
DROP INDEX teams_search_trgm_idx;
ALTER TABLE teams DROP COLUMN search_text;
DROP INDEX accounts_sort_name_idx;
DROP INDEX accounts_search_trgm_idx;
ALTER TABLE accounts DROP COLUMN search_text;
DROP FUNCTION search_fold(text);
