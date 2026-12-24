-- +goose Up

-- A Lifetime is any whole number of days from 7 to 730, no longer one of
-- five, so the Lifetimes a Team or a Rotation binding may choose become the
-- longest of them (docs/design/proposals/rotation-timeline.md §8). A list
-- of 90 and 365 becomes 365. No Lifetime in use changes.
ALTER TABLE organization_defaults ADD COLUMN max_lifetime_days integer;
UPDATE organization_defaults SET max_lifetime_days = (SELECT max(days) FROM unnest(allowed_lifetime_days) days);
ALTER TABLE organization_defaults
    ALTER COLUMN max_lifetime_days SET NOT NULL,
    ADD CONSTRAINT organization_defaults_max_lifetime_days_check CHECK (max_lifetime_days BETWEEN 7 AND 730),
    DROP COLUMN allowed_lifetime_days;

-- +goose Down

-- The list that was there isn't kept, so it's each of the five Lifetimes up
-- to the longest allowed, or 90 days if they're all longer. A Lifetime in
-- use that isn't one of the five stays as it is, and the earlier version
-- won't rotate with it until someone changes it.
ALTER TABLE organization_defaults ADD COLUMN allowed_lifetime_days integer[];
UPDATE organization_defaults SET allowed_lifetime_days = coalesce(
    (SELECT array_agg(days ORDER BY days) FROM unnest(ARRAY[90, 180, 365, 545, 730]) days WHERE days <= max_lifetime_days),
    ARRAY[90]
);
ALTER TABLE organization_defaults
    ALTER COLUMN allowed_lifetime_days SET NOT NULL,
    ADD CONSTRAINT organization_defaults_allowed_lifetime_days_check
        CHECK (cardinality(allowed_lifetime_days) > 0 AND allowed_lifetime_days <@ ARRAY[90, 180, 365, 545, 730]),
    DROP COLUMN max_lifetime_days;
