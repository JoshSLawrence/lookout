-- name: InsertAuditEntry :exec
-- The only way rows reach audit_entries: it's append-only.
INSERT INTO audit_entries (organization_id, actor_account_id, acting_role, action, target_type, target_id, details,
    app_registration_id, team_id, entra_tenant_id)
VALUES (@organization_id, @actor_account_id, @acting_role, @action, @target_type, @target_id, @details,
    @app_registration_id, @team_id, @entra_tenant_id);

-- name: ListPlatformAuditEntries :many
-- One page of the platform audit log, newest first: the actions given, such
-- as creating Organizations and granting the Platform operator role.
-- Package audit reads an Organization's audit log with its own query, which
-- adds its filters.
SELECT audit_entries.*, actor.display_name AS actor_name
FROM audit_entries
LEFT JOIN accounts actor ON actor.id = audit_entries.actor_account_id
WHERE audit_entries.action = ANY (sqlc.arg(actions)::text[])
  AND audit_entries.id < sqlc.arg(before)::bigint
ORDER BY audit_entries.id DESC
LIMIT sqlc.arg(page_size)::integer;
