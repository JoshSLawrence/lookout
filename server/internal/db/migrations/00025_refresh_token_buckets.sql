-- +goose Up

-- Each Entra tenant's and Account's refresh budget becomes a token bucket
-- rather than a fixed one-minute window, which let through about twice the
-- budget across a window's end. A bucket holds a minute's budget, 30 for
-- an Entra tenant and 10 for an Account, and gains one refresh back every
-- minute / budget. full_at is when it will be full again: until then, it
-- lacks one refresh for every minute / budget left (package ratelimit). A
-- missing row is a full bucket. A refresh locks the row, works out the
-- bucket's next state from Postgres's clock, and writes it, in the same
-- transaction that takes from the app registration's own budget, so the
-- budgets hold across API replicas.
ALTER TABLE refresh_budgets ADD COLUMN full_at timestamptz;

-- A window's refreshes become as many missing from its bucket now. A
-- window that has ended leaves a full bucket.
DELETE FROM refresh_budgets WHERE window_started_at <= now() - interval '1 minute';
UPDATE refresh_budgets
SET full_at = now() + used * CASE scope WHEN 'entra_tenant' THEN interval '2 seconds' ELSE interval '6 seconds' END;

ALTER TABLE refresh_budgets
    ALTER COLUMN full_at SET NOT NULL,
    DROP COLUMN window_started_at,
    DROP COLUMN used;

-- +goose Down
ALTER TABLE refresh_budgets
    ADD COLUMN window_started_at timestamptz,
    ADD COLUMN used integer CHECK (used >= 1);
DELETE FROM refresh_budgets WHERE full_at <= now();
UPDATE refresh_budgets
SET window_started_at = now(),
    used = ceil(extract(epoch FROM full_at - now())
        / CASE scope WHEN 'entra_tenant' THEN 2 ELSE 6 END)::integer;
ALTER TABLE refresh_budgets
    ALTER COLUMN window_started_at SET NOT NULL,
    ALTER COLUMN used SET NOT NULL,
    DROP COLUMN full_at;
