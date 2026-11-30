-- Runs on the scale demo's freshly migrated database, as the owner role,
-- before the bootstrap writes anything through the API. See scaledemo.go.
--
-- The audit log lists entries by ID, newest first, and is append-only, so
-- the seed can't re-date the entries that the bootstrap's API calls write.
-- Instead, the API's entries start at ID 1,000,001, and the seed writes a
-- year of history below them, in date order, with IDs of its own.
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM audit_entries) THEN
    RAISE EXCEPTION 'the audit log already has entries, so this database isn''t freshly migrated'
      USING HINT = 'Start the scale demo over with `mise run demo:scale --reseed`.';
  END IF;
END
$$;
ALTER TABLE audit_entries ALTER COLUMN id RESTART WITH 1000001;
