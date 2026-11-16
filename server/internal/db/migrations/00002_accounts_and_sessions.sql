-- +goose Up

-- One person's Lookout identity, keyed on their home Entra tenant ID and
-- object ID. Accounts are global: they exist independently of any
-- Organization.
CREATE TABLE accounts (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    entra_tenant_id uuid NOT NULL,
    entra_object_id uuid NOT NULL,
    display_name text NOT NULL CHECK (display_name <> ''),
    -- From the ID token's email claim, when Entra supplies one.
    email text,
    -- The ID token's preferred_username, usually the UPN.
    username text,
    is_platform_operator boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now(),
    last_sign_in_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT accounts_entra_identity_key UNIQUE (entra_tenant_id, entra_object_id)
);

-- A signed-in browser. The session cookie holds a random token; only its
-- SHA-256 is stored, so a database read can't be turned into a session.
-- Deleting a row revokes the session immediately.
CREATE TABLE sessions (
    token_hash bytea PRIMARY KEY CHECK (length(token_hash) = 32),
    account_id uuid NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    -- Returned only in the body of GET /api/v1/me, and required back in the
    -- X-Lookout-CSRF header on state-changing requests.
    csrf_token text NOT NULL CHECK (csrf_token <> ''),
    created_at timestamptz NOT NULL DEFAULT now(),
    last_seen_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL
);

CREATE INDEX sessions_account_id_idx ON sessions (account_id);
CREATE INDEX sessions_expires_at_idx ON sessions (expires_at);

-- An OIDC authorization-code flow in progress, between GET /auth/login and
-- GET /auth/callback. The browser holds a random token in a short-lived
-- cookie; only its SHA-256 is stored. Each row is used at most once.
CREATE TABLE sign_in_attempts (
    token_hash bytea PRIMARY KEY CHECK (length(token_hash) = 32),
    state text NOT NULL,
    nonce text NOT NULL,
    code_verifier text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL
);

CREATE INDEX sign_in_attempts_expires_at_idx ON sign_in_attempts (expires_at);

-- +goose Down
DROP TABLE sign_in_attempts;
DROP TABLE sessions;
DROP TABLE accounts;
