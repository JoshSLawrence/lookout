-- name: Ping :one
-- Ping proves the database answers queries. Readiness checks use it.
SELECT 1::integer AS ok;
