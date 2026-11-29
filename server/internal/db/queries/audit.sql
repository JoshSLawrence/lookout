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

-- name: ListAuditObjects :many
-- Which of these objects exist in the Organization, each by its primary
-- key: a page of the audit log's objects, as package audit resolves them
-- (Page.Objects). An Account counts while it's a member. The Mail
-- connection, the Organization's one, is asked for by mail_connection.
SELECT 'app_registration'::text AS type, id::text AS id
FROM app_registrations
WHERE organization_id = sqlc.arg(organization_id)::uuid AND id = ANY (@app_registration_ids::uuid[])
UNION ALL
SELECT 'rotation_binding', id::text
FROM rotation_bindings
WHERE organization_id = sqlc.arg(organization_id)::uuid AND id = ANY (@rotation_binding_ids::uuid[])
UNION ALL
SELECT 'team', id::text
FROM teams
WHERE organization_id = sqlc.arg(organization_id)::uuid AND id = ANY (@team_ids::uuid[])
UNION ALL
SELECT 'account', account_id::text
FROM organization_members
WHERE organization_id = sqlc.arg(organization_id)::uuid AND account_id = ANY (@account_ids::uuid[])
UNION ALL
SELECT 'entra_tenant', tenant_id::text
FROM entra_tenants
WHERE organization_id = sqlc.arg(organization_id)::uuid AND tenant_id = ANY (@entra_tenant_ids::uuid[])
UNION ALL
SELECT 'key_vault_connection', id::text
FROM key_vault_connections
WHERE organization_id = sqlc.arg(organization_id)::uuid AND id = ANY (@key_vault_connection_ids::uuid[])
UNION ALL
SELECT 'key_vault', id::text
FROM registered_vaults
WHERE organization_id = sqlc.arg(organization_id)::uuid AND id = ANY (@key_vault_ids::uuid[])
UNION ALL
SELECT 'mail_connection', organization_id::text
FROM mail_connections
WHERE organization_id = sqlc.arg(organization_id)::uuid AND sqlc.arg(mail_connection)::boolean;
