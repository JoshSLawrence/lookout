-- Key check values (package keycheck, ADR-0011).

-- name: GetMasterKeyCheck :one
SELECT check_value, created_at FROM master_key_checks WHERE version = $1;

-- name: InsertMasterKeyCheck :exec
-- Records a master key version's key check value, unless another process
-- recorded one first: the caller reads it back and checks that one.
INSERT INTO master_key_checks (version, check_value) VALUES ($1, $2)
ON CONFLICT (version) DO NOTHING;
