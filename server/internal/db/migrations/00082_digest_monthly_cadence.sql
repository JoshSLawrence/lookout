-- +goose Up

-- A digest may go out monthly, on a day of the month (month_day, 1 to 31)
-- at its time of day. In a month without that day, such as 31 April, it
-- goes out on the month's last day, so every month gets exactly one.
-- month_day is used only when cadence is monthly, as weekday is only when
-- it's weekly. Rows that exist now, and a Team or Organization that has
-- saved none, have the 1st.
ALTER TABLE team_digest_settings
    DROP CONSTRAINT team_digest_settings_cadence_check,
    ADD CONSTRAINT team_digest_settings_cadence_check CHECK (cadence IN ('off', 'daily', 'weekly', 'monthly')),
    ADD COLUMN month_day integer NOT NULL DEFAULT 1 CHECK (month_day BETWEEN 1 AND 31);

ALTER TABLE organization_digest_settings
    DROP CONSTRAINT organization_digest_settings_cadence_check,
    ADD CONSTRAINT organization_digest_settings_cadence_check CHECK (cadence IN ('off', 'daily', 'weekly', 'monthly')),
    ADD COLUMN month_day integer NOT NULL DEFAULT 1 CHECK (month_day BETWEEN 1 AND 31);

ALTER TABLE organization_digest_extra_schedule
    DROP CONSTRAINT organization_digest_extra_schedule_cadence_check,
    ADD CONSTRAINT organization_digest_extra_schedule_cadence_check CHECK (cadence IN ('off', 'daily', 'weekly', 'monthly')),
    ADD COLUMN month_day integer NOT NULL DEFAULT 1 CHECK (month_day BETWEEN 1 AND 31);

-- +goose Down
-- A monthly digest becomes the default weekly one, on its weekday, which
-- it kept.
UPDATE team_digest_settings SET cadence = 'weekly' WHERE cadence = 'monthly';
UPDATE organization_digest_settings SET cadence = 'weekly' WHERE cadence = 'monthly';
UPDATE organization_digest_extra_schedule SET cadence = 'weekly' WHERE cadence = 'monthly';

ALTER TABLE organization_digest_extra_schedule
    DROP COLUMN month_day,
    DROP CONSTRAINT organization_digest_extra_schedule_cadence_check,
    ADD CONSTRAINT organization_digest_extra_schedule_cadence_check CHECK (cadence IN ('off', 'daily', 'weekly'));

ALTER TABLE organization_digest_settings
    DROP COLUMN month_day,
    DROP CONSTRAINT organization_digest_settings_cadence_check,
    ADD CONSTRAINT organization_digest_settings_cadence_check CHECK (cadence IN ('off', 'daily', 'weekly'));

ALTER TABLE team_digest_settings
    DROP COLUMN month_day,
    DROP CONSTRAINT team_digest_settings_cadence_check,
    ADD CONSTRAINT team_digest_settings_cadence_check CHECK (cadence IN ('off', 'daily', 'weekly'));
