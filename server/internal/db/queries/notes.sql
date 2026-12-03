-- Notes on app registrations, client secrets and Rotation bindings. Every
-- query takes the Organization's ID. A client_secret_id and binding_id
-- both NULL means the app registration's own Note.

-- name: ListNotesOf :many
-- Every Note on one of the Organization's app registrations, its client
-- secrets and its Rotation bindings, with the display name of whoever last edited each.
SELECT notes.*, accounts.display_name AS updated_by_name
FROM notes
LEFT JOIN accounts ON accounts.id = notes.updated_by
WHERE notes.organization_id = @organization_id AND notes.app_registration_id = @app_registration_id
ORDER BY notes.client_secret_id NULLS FIRST, notes.binding_id NULLS FIRST;

-- name: GetNoteTarget :one
-- The app registration, or one of its client secrets or Rotation
-- bindings, that a Note is on, named as the audit log records it. No row
-- means the Organization has no such app registration, client secret or
-- binding. team_id and team_name are the Team that claims the app
-- registration, if one does. A binding is named by its vault too: its
-- Registered vault, if it's on one, and its vault URI.
SELECT a.display_name AS app_registration_name, s.display_name AS client_secret_name, s.key_id AS client_secret_key_id,
    b.vault_uri AS binding_vault_uri, b.key_vault_secret_name AS binding_key_vault_secret_name,
    v.id AS binding_registered_vault_id, v.name AS binding_registered_vault_name,
    a.entra_tenant_id, c.team_id, tm.name AS team_name
FROM app_registrations a
LEFT JOIN claims c ON c.app_registration_id = a.id
LEFT JOIN teams tm ON tm.id = c.team_id
LEFT JOIN client_secrets s ON s.app_registration_id = a.id AND s.id = sqlc.narg(client_secret_id)::uuid
LEFT JOIN rotation_bindings b ON b.app_registration_id = a.id AND b.id = sqlc.narg(binding_id)::uuid
LEFT JOIN registered_vaults v ON v.id = b.registered_vault_id AND v.organization_id = b.organization_id
WHERE a.organization_id = @organization_id AND a.id = @app_registration_id
  AND (sqlc.narg(client_secret_id)::uuid IS NULL OR s.id IS NOT NULL)
  AND (sqlc.narg(binding_id)::uuid IS NULL OR b.id IS NOT NULL);

-- name: GetNoteForUpdate :one
SELECT * FROM notes
WHERE organization_id = @organization_id AND app_registration_id = @app_registration_id
  AND client_secret_id IS NOT DISTINCT FROM sqlc.narg(client_secret_id)::uuid
  AND binding_id IS NOT DISTINCT FROM sqlc.narg(binding_id)::uuid
FOR UPDATE;

-- name: InsertNote :one
INSERT INTO notes (organization_id, app_registration_id, client_secret_id, binding_id, body, version, updated_by)
VALUES (@organization_id, @app_registration_id, sqlc.narg(client_secret_id)::uuid, sqlc.narg(binding_id)::uuid, @body, 1, @updated_by)
RETURNING *;

-- name: UpdateNote :one
-- Saves a new body over the version the editor started from. No row means
-- someone saved another version meanwhile.
UPDATE notes
SET body = @body, version = version + 1, updated_by = @updated_by, updated_at = now()
WHERE id = @id AND version = @version
RETURNING *;

-- name: GetEditorName :one
SELECT display_name FROM accounts WHERE id = @id;
