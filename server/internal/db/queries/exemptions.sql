-- Exemptions (#339): a Team's decision, with a reason, that Lookout won't
-- manage a client secret (key_id) or a whole app registration (key_id
-- NULL). Package exemptions writes them, under the Organization's lock and
-- the claim's; client_secret_view says which client secrets one is in
-- force on.

-- name: ListExemptionsOf :many
-- The exemptions on some app registrations and their client secrets, each
-- app registration's own first, with who set each and when: editing one
-- changes neither.
SELECT x.id, x.app_registration_id, x.key_id, x.team_id, x.reason, x.expiry_warnings,
    x.created_at AS set_at, x.created_by AS set_by, u.display_name AS set_by_name
FROM exemptions x
LEFT JOIN accounts u ON u.id = x.created_by
WHERE x.app_registration_id = ANY (@app_registration_ids::uuid[])
ORDER BY x.app_registration_id, x.key_id NULLS FIRST;

-- name: GetExemptionForUpdate :one
-- One exemption, the app registration's own when key_id is NULL, locked
-- for the rest of the transaction.
SELECT * FROM exemptions
WHERE organization_id = @organization_id AND app_registration_id = @app_registration_id
  AND key_id IS NOT DISTINCT FROM sqlc.narg(key_id)::uuid
FOR UPDATE;

-- name: InsertExemption :one
INSERT INTO exemptions (organization_id, app_registration_id, key_id, team_id, reason, expiry_warnings, created_by, updated_by)
VALUES (@organization_id, @app_registration_id, sqlc.narg(key_id)::uuid, @team_id, @reason, @expiry_warnings, @account_id, @account_id)
RETURNING *;

-- name: UpdateExemption :one
UPDATE exemptions
SET reason = @reason, expiry_warnings = @expiry_warnings, updated_by = @account_id, updated_at = now()
WHERE id = @id
RETURNING *;

-- name: DeleteExemption :execrows
DELETE FROM exemptions WHERE id = @id;

-- name: DeleteExemptionsOfApp :many
-- Ends every exemption on an app registration and its client secrets, as
-- releasing it does, and returns them, each with its client secret's
-- display name, for the release's audit entry.
DELETE FROM exemptions x
WHERE x.organization_id = @organization_id AND x.app_registration_id = @app_registration_id
RETURNING x.key_id, x.reason, x.expiry_warnings,
    (SELECT s.display_name FROM client_secrets s
     WHERE s.app_registration_id = x.app_registration_id AND s.key_id = x.key_id) AS client_secret_name;

-- name: DeleteClientSecretExemption :many
-- Ends a client secret's own exemption, as a Rotation binding that starts
-- from it, or is repaired with it, does, and returns it, if it had one.
DELETE FROM exemptions
WHERE organization_id = @organization_id AND app_registration_id = @app_registration_id AND key_id = @key_id
RETURNING reason, expiry_warnings;

-- name: ListBoundAppRegistrationsOf :many
-- Which of some app registrations have a Rotation binding.
SELECT DISTINCT b.app_registration_id FROM rotation_bindings b
WHERE b.app_registration_id = ANY (@app_registration_ids::uuid[]);

-- name: GetExemptionTarget :one
-- What an exemption on one of the Organization's app registrations, or one
-- of its client secrets by Lookout's ID, would be on, under the caller's
-- locks: the app registration, and the client secret's state when one is
-- named. A client secret that isn't the app registration's is no row.
SELECT a.id, a.entra_tenant_id, a.display_name, a.team_id, a.team_name, a.deleted_in_entra_at,
    a.is_entra_connection, a.is_mail_connection, a.is_key_vault_connection,
    s.key_id, s.display_name AS client_secret_name, s.managed, s.superseded, s.orphaned
FROM app_registration_view a
LEFT JOIN client_secret_view s ON s.app_registration_id = a.id AND s.id = sqlc.narg(client_secret_id)::uuid
WHERE a.organization_id = @organization_id AND a.id = @app_registration_id
  AND (sqlc.narg(client_secret_id)::uuid IS NULL OR s.id IS NOT NULL);
