-- Notes on app registrations and client secrets. Every query takes the
-- Organization's ID. A client_secret_id of NULL means the app
-- registration's own Note.

-- name: ListNotesOf :many
-- Every Note on one of the Organization's app registrations and its client
-- secrets, with the display name of whoever last edited each.
SELECT notes.*, accounts.display_name AS updated_by_name
FROM notes
LEFT JOIN accounts ON accounts.id = notes.updated_by
WHERE notes.organization_id = @organization_id AND notes.app_registration_id = @app_registration_id
ORDER BY notes.client_secret_id NULLS FIRST;

-- name: GetNoteTarget :one
-- The app registration, or one of its client secrets, that a Note is on,
-- named as the audit log records it. No row means the Organization has no
-- such app registration or client secret.
SELECT a.display_name AS app_registration_name, s.display_name AS client_secret_name, s.key_id AS client_secret_key_id
FROM app_registrations a
LEFT JOIN client_secrets s ON s.app_registration_id = a.id AND s.id = sqlc.narg(client_secret_id)::uuid
WHERE a.organization_id = @organization_id AND a.id = @app_registration_id
  AND (sqlc.narg(client_secret_id)::uuid IS NULL OR s.id IS NOT NULL);

-- name: GetNoteForUpdate :one
SELECT * FROM notes
WHERE organization_id = @organization_id AND app_registration_id = @app_registration_id
  AND client_secret_id IS NOT DISTINCT FROM sqlc.narg(client_secret_id)::uuid
FOR UPDATE;

-- name: InsertNote :one
INSERT INTO notes (organization_id, app_registration_id, client_secret_id, body, version, updated_by)
VALUES (@organization_id, @app_registration_id, sqlc.narg(client_secret_id)::uuid, @body, 1, @updated_by)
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
