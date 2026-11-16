-- +goose Up

-- An Organization's defaults for rotation and notification timing, and
-- which of them are Locked. An Organization without a row has the built-in
-- defaults (rotationpolicy.Builtin); saving the defaults creates its row.
-- Package rotationpolicy holds the rules relating these values and checks
-- them before every write. The checks here are only a backstop.
CREATE TABLE organization_defaults (
    organization_id uuid PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE,
    lifetime_days integer NOT NULL CHECK (lifetime_days BETWEEN 1 AND 730),
    lifetime_locked boolean NOT NULL,
    -- The Lifetimes a Rotation binding may choose, ascending. Only a Locked
    -- Lifetime narrows them.
    allowed_lifetime_days integer[] NOT NULL
        CHECK (cardinality(allowed_lifetime_days) > 0 AND allowed_lifetime_days <@ ARRAY[90, 180, 365, 545, 730]),
    rotation_threshold_days integer NOT NULL CHECK (rotation_threshold_days > 0),
    rotation_threshold_locked boolean NOT NULL,
    heads_up_offset_days integer NOT NULL CHECK (heads_up_offset_days > 0),
    heads_up_offset_locked boolean NOT NULL,
    deletion_warning_offset_days integer NOT NULL CHECK (deletion_warning_offset_days > 0),
    deletion_warning_offset_locked boolean NOT NULL,
    -- Days before an unmanaged client secret expires that an Expiry warning
    -- goes out, descending. Empty means none.
    unmanaged_expiry_warning_offset_days integer[] NOT NULL
        CHECK (array_position(unmanaged_expiry_warning_offset_days, NULL) IS NULL),
    unmanaged_expiry_warning_offsets_locked boolean NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE organization_defaults;
