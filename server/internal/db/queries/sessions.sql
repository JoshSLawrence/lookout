-- name: CreateSession :exec
INSERT INTO sessions (token_hash, account_id, csrf_token, expires_at)
VALUES ($1, $2, $3, now() + make_interval(secs => sqlc.arg(lifetime_seconds)::integer));

-- name: GetActiveSession :one
-- A session is active until its absolute expiry, and while it has been used
-- within the idle timeout. The Platform operator role is read afresh on
-- every request, from config and from grants made in the app.
SELECT sqlc.embed(accounts), sessions.csrf_token, sessions.last_seen_at,
    (accounts.is_config_platform_operator
        OR EXISTS (SELECT 1 FROM platform_operator_grants g WHERE g.account_id = accounts.id))::boolean AS is_platform_operator
FROM sessions
JOIN accounts ON accounts.id = sessions.account_id
WHERE sessions.token_hash = $1
  AND sessions.expires_at > now()
  AND sessions.last_seen_at > now() - make_interval(secs => sqlc.arg(idle_timeout_seconds)::integer);

-- name: TouchSession :exec
-- Records use of a session, at most once a minute, to keep writes down.
UPDATE sessions SET last_seen_at = now()
WHERE token_hash = $1 AND last_seen_at < now() - interval '1 minute';

-- name: DeleteSession :exec
DELETE FROM sessions WHERE token_hash = $1;

-- name: DeleteAccountSessions :execrows
-- Revokes every session of an Account.
DELETE FROM sessions WHERE account_id = $1;

-- name: DeleteExpiredSessions :exec
DELETE FROM sessions WHERE expires_at <= now();

-- name: CreateSignInAttempt :exec
INSERT INTO sign_in_attempts (token_hash, state, nonce, code_verifier, return_to, expires_at)
VALUES ($1, $2, $3, $4, $5, now() + make_interval(secs => sqlc.arg(lifetime_seconds)::integer));

-- name: TakeSignInAttempt :one
-- Removes and returns an unexpired sign-in attempt, so each is used once.
DELETE FROM sign_in_attempts
WHERE token_hash = $1 AND expires_at > now()
RETURNING state, nonce, code_verifier, return_to;

-- name: DeleteExpiredSignInAttempts :execrows
DELETE FROM sign_in_attempts WHERE expires_at <= now();
