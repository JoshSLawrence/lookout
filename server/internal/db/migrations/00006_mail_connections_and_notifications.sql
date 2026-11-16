-- +goose Up

-- An Organization's Mail connection (ADR-0003): the app registration and
-- shared mailbox it sends notification email through. Each Organization has
-- at most one. The client secret is sealed with AES-256-GCM under the
-- deployment master key (package secretbox), bound to this row by its
-- additional authenticated data, and the API never returns it.
CREATE TABLE mail_connections (
    organization_id uuid PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE,
    tenant_id uuid NOT NULL,
    client_id uuid NOT NULL,
    sender_mailbox text NOT NULL
        CHECK (sender_mailbox ~ '^[^@[:space:]]+@[^@[:space:]]+$' AND length(sender_mailbox) <= 254),
    client_secret_ciphertext bytea NOT NULL CHECK (length(client_secret_ciphertext) > 0),
    -- The version of the master key that sealed the client secret, so the
    -- master key can be rotated.
    client_secret_key_version integer NOT NULL CHECK (client_secret_key_version > 0),
    client_secret_set_at timestamptz NOT NULL DEFAULT now(),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    updated_by uuid NOT NULL REFERENCES accounts (id)
);

-- Something people are emailed about. Domain code records it in the same
-- transaction as the change that caused it, together with the River job
-- (deliver_notification) that delivers it, so neither lands without the
-- other. data is what the email says and never holds secrets.
CREATE TABLE notification_events (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    kind text NOT NULL CHECK (kind <> ''),
    -- Recipients named explicitly, such as an Invitation's address. Later
    -- resolvers add Team members and Subscribers.
    addresses text[] NOT NULL DEFAULT '{}',
    data jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(data) = 'object'),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX notification_events_organization_id_idx ON notification_events (organization_id, created_at DESC);

-- One email of an event to one person, and how sending it went. The unique
-- key means each person gets at most one delivery per event, however many
-- recipient paths reach them. A delivery is claimed (status sending) before
-- it's sent, so each claim sends it at most once; one whose send was
-- interrupted is marked unknown rather than sent again.
CREATE TABLE notification_deliveries (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    event_id uuid NOT NULL REFERENCES notification_events (id) ON DELETE CASCADE,
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    -- The address the email goes to, as it was resolved.
    recipient text NOT NULL CHECK (recipient <> ''),
    -- Identifies the person, for deduplication: their lowercased address.
    recipient_key text NOT NULL CHECK (recipient_key <> ''),
    -- pending: not sent yet, or a retry is scheduled. sending: claimed by
    -- an attempt that is sending it now. sent: Graph (or, in fake mode,
    -- Mailpit) accepted it. failed: Lookout gave up. unknown: an attempt was
    -- interrupted while sending it, so it may have been sent, and Lookout
    -- won't risk a second copy.
    status text NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'sending', 'sent', 'failed', 'unknown')),
    -- When the current or last attempt claimed it.
    claimed_at timestamptz,
    subject text NOT NULL DEFAULT '',
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    last_error text,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    sent_at timestamptz,
    CONSTRAINT notification_deliveries_event_recipient_key UNIQUE (event_id, recipient_key),
    CHECK ((status = 'sent') = (sent_at IS NOT NULL)),
    CHECK (status <> 'sending' OR claimed_at IS NOT NULL)
);

CREATE INDEX notification_deliveries_organization_id_idx ON notification_deliveries (organization_id, created_at DESC);
-- The purge job deletes events older than 90 days, and their deliveries.
CREATE INDEX notification_events_created_at_idx ON notification_events (created_at);

-- +goose Down
DROP TABLE notification_deliveries;
DROP TABLE notification_events;
DROP TABLE mail_connections;
