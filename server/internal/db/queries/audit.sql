-- name: InsertAuditEntry :exec
-- The only way rows reach audit_entries: it's append-only.
INSERT INTO audit_entries (organization_id, actor_account_id, acting_role, action, target_type, target_id, details,
    app_registration_id, team_id, other_team_id, entra_tenant_id)
VALUES (@organization_id, @actor_account_id, @acting_role, @action, @target_type, @target_id, @details,
    @app_registration_id, @team_id, @other_team_id, @entra_tenant_id);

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
-- key, and may be opened by the reader: a page of the audit log's objects,
-- as package audit resolves them (Page.Objects). An Account counts while
-- it's a member. The Mail connection, the Organization's one, is asked for
-- by mail_connection. A client secret is asked
-- for by its app registration and key ID, pair by pair, and is named by its
-- key ID.
--
-- Package audit asks an Organization admin's kinds only for one (admin).
-- The kinds below whose reader depends on the object are checked here,
-- against the reader's Teams, read once (mine): a claim request for its
-- Team's members and its requester, a Transfer request for either of its
-- Teams' members and its sender, a Membership request for its Team's
-- owners and its requester, as the Requests list shows them; a Team's
-- settings, its Defaults and its digest, for its members; a Team's extra
-- address for its owners; a Subscription only for the member whose it is;
-- and a bulk action's result page, kept 30 days after it ends, for the
-- member who prepared it, as the result page is (bulk.Service.Get). An
-- Organization admin may open every one but another's Subscription.
WITH mine AS (
    SELECT team_id, role
    FROM team_members
    WHERE organization_id = sqlc.arg(organization_id)::uuid AND account_id = sqlc.arg(reader)::uuid
)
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
WHERE organization_id = sqlc.arg(organization_id)::uuid AND sqlc.arg(mail_connection)::boolean
UNION ALL
SELECT 'client_secret', cs.key_id::text
FROM client_secrets cs
JOIN app_registrations a ON a.id = cs.app_registration_id
WHERE a.organization_id = sqlc.arg(organization_id)::uuid
  AND (cs.app_registration_id, cs.key_id) IN (
      SELECT unnest(@client_secret_app_registration_ids::uuid[]), unnest(@client_secret_key_ids::uuid[]))
UNION ALL
SELECT 'claim_request', r.id::text
FROM claim_requests r
WHERE r.organization_id = sqlc.arg(organization_id)::uuid AND r.id = ANY (@claim_request_ids::uuid[])
  AND (sqlc.arg(admin)::boolean OR r.requested_by = sqlc.arg(reader)::uuid
       OR r.team_id IN (SELECT team_id FROM mine))
UNION ALL
SELECT 'transfer_request', r.id::text
FROM transfer_requests r
WHERE r.organization_id = sqlc.arg(organization_id)::uuid AND r.id = ANY (@transfer_request_ids::uuid[])
  AND (sqlc.arg(admin)::boolean OR r.requested_by = sqlc.arg(reader)::uuid
       OR r.from_team_id IN (SELECT team_id FROM mine) OR r.to_team_id IN (SELECT team_id FROM mine))
UNION ALL
SELECT 'membership_request', r.id::text
FROM membership_requests r
WHERE r.organization_id = sqlc.arg(organization_id)::uuid AND r.id = ANY (@membership_request_ids::uuid[])
  AND (sqlc.arg(admin)::boolean OR r.requested_by = sqlc.arg(reader)::uuid
       OR r.team_id IN (SELECT team_id FROM mine WHERE role = 'owner'))
UNION ALL
SELECT 'invitation', id::text
FROM invitations
WHERE organization_id = sqlc.arg(organization_id)::uuid AND id = ANY (@invitation_ids::uuid[])
UNION ALL
SELECT 'extra_address', x.id::text
FROM team_extra_addresses x
WHERE x.organization_id = sqlc.arg(organization_id)::uuid AND x.id = ANY (@extra_address_ids::uuid[])
  AND (sqlc.arg(admin)::boolean OR x.team_id IN (SELECT team_id FROM mine WHERE role = 'owner'))
UNION ALL
SELECT 'extra_address', id::text
FROM organization_digest_extra_addresses
WHERE organization_id = sqlc.arg(organization_id)::uuid AND id = ANY (@extra_address_ids::uuid[])
  AND sqlc.arg(admin)::boolean
UNION ALL
SELECT 'extra_address', id::text
FROM organization_admin_extra_addresses
WHERE organization_id = sqlc.arg(organization_id)::uuid AND id = ANY (@extra_address_ids::uuid[])
  AND sqlc.arg(admin)::boolean
UNION ALL
SELECT 'team_settings', t.id::text
FROM teams t
WHERE t.organization_id = sqlc.arg(organization_id)::uuid AND t.id = ANY (@team_settings_ids::uuid[])
  AND (sqlc.arg(admin)::boolean OR t.id IN (SELECT team_id FROM mine))
UNION ALL
SELECT 'subscription', id::text
FROM subscriptions
WHERE organization_id = sqlc.arg(organization_id)::uuid AND id = ANY (@subscription_ids::uuid[])
  AND account_id = sqlc.arg(reader)::uuid
UNION ALL
SELECT 'bulk_action', id::text
FROM bulk_actions
WHERE organization_id = sqlc.arg(organization_id)::uuid AND id = ANY (@bulk_action_ids::uuid[])
  AND (sqlc.arg(admin)::boolean OR account_id = sqlc.arg(reader)::uuid);

-- name: AuditFilterOwnedTeam :one
-- Whether id is a Team of the Organization's, now or in its audit log, such
-- as one since deleted: audit.Filter.RecordedParams for a download's filters.
SELECT (EXISTS (SELECT 1 FROM teams WHERE organization_id = sqlc.arg(organization_id)::uuid AND id = sqlc.arg(id)::uuid)
    OR EXISTS (SELECT 1 FROM audit_entries WHERE organization_id = sqlc.arg(organization_id)::uuid AND team_id = sqlc.arg(id)::uuid))::boolean AS owned;

-- name: AuditFilterOwnedAppRegistration :one
-- Whether id is an app registration of the Organization's, now or in its
-- audit log, such as one since deleted: audit.Filter.RecordedParams for a download's filters.
SELECT (EXISTS (SELECT 1 FROM app_registrations WHERE organization_id = sqlc.arg(organization_id)::uuid AND id = sqlc.arg(id)::uuid)
    OR EXISTS (SELECT 1 FROM audit_entries WHERE organization_id = sqlc.arg(organization_id)::uuid AND app_registration_id = sqlc.arg(id)::uuid))::boolean AS owned;

-- name: AuditFilterOwnedEntraTenant :one
-- Whether id is the tenant ID of an Entra tenant of the Organization's, now
-- or in its audit log, such as one since deleted: audit.Filter.RecordedParams for a download's filters.
SELECT (EXISTS (SELECT 1 FROM entra_tenants WHERE organization_id = sqlc.arg(organization_id)::uuid AND tenant_id = sqlc.arg(id)::uuid)
    OR EXISTS (SELECT 1 FROM audit_entries WHERE organization_id = sqlc.arg(organization_id)::uuid AND entra_tenant_id = sqlc.arg(id)::uuid))::boolean AS owned;

-- name: AuditFilterOwnedActor :one
-- Whether id is an Account that's a member of the Organization, or an actor
-- in its audit log, such as a member since removed: audit.Filter.RecordedParams for a download's filters.
SELECT (EXISTS (SELECT 1 FROM organization_members WHERE organization_id = sqlc.arg(organization_id)::uuid AND account_id = sqlc.arg(id)::uuid)
    OR EXISTS (SELECT 1 FROM audit_entries WHERE organization_id = sqlc.arg(organization_id)::uuid AND actor_account_id = sqlc.arg(id)::uuid))::boolean AS owned;
