-- The mirror of each Entra tenant's app registrations, client secrets and
-- certificates. The worker's sync writes it; the API reads it, always
-- scoped to the Organization, and writes only one app registration a person
-- refreshes or claims (ADR-0001).

-- name: UpsertAppRegistration :one
-- Mirrors one app registration. It returns no row if the Entra tenant has
-- been removed meanwhile. An app registration seen again after being
-- deleted in Entra has been restored, so its deletion is cleared. With
-- keep_owners, one already mirrored keeps the Entra owners it has: a list
-- sync that didn't read every app registration's owners leaves them as they
-- are.
INSERT INTO app_registrations (
    organization_id, entra_tenant_id, object_id, app_id, display_name, created_in_entra_at, owner_object_ids
)
SELECT entra_tenants.organization_id, entra_tenants.tenant_id,
    @object_id, @app_id, @display_name, @created_in_entra_at, @owner_object_ids::uuid[]
FROM entra_tenants
WHERE entra_tenants.tenant_id = @entra_tenant_id
ON CONFLICT (entra_tenant_id, object_id) DO UPDATE
SET app_id = EXCLUDED.app_id,
    display_name = EXCLUDED.display_name,
    created_in_entra_at = EXCLUDED.created_in_entra_at,
    owner_object_ids = CASE WHEN sqlc.arg(keep_owners)::boolean THEN app_registrations.owner_object_ids ELSE EXCLUDED.owner_object_ids END,
    deleted_in_entra_at = NULL,
    last_synced_at = now()
RETURNING id;

-- name: MarkAppRegistrationDeleted :execrows
UPDATE app_registrations
SET deleted_in_entra_at = now(), last_synced_at = now()
WHERE entra_tenant_id = @entra_tenant_id AND object_id = @object_id AND deleted_in_entra_at IS NULL;

-- name: ListMirroredAppRegistrationIDs :many
-- The object IDs of the Entra tenant's mirrored app registrations not deleted
-- in Entra, for a list sync to find those its list lacks.
SELECT object_id FROM app_registrations
WHERE entra_tenant_id = @entra_tenant_id AND deleted_in_entra_at IS NULL
ORDER BY object_id;

-- name: MarkAppRegistrationsDeletedExcept :execrows
-- A full sync saw every app registration in seen; the rest are gone.
UPDATE app_registrations
SET deleted_in_entra_at = now(), last_synced_at = now()
WHERE entra_tenant_id = @entra_tenant_id
  AND deleted_in_entra_at IS NULL
  AND NOT (object_id = ANY (@seen::uuid[]));

-- name: UpdateAppRegistrationOwners :execrows
-- Sets the Entra owners of the Entra tenant's app registrations from owners,
-- a JSON object of object ID to an array of owner object IDs, changing only
-- those that differ. Delta queries don't report owner changes, so every
-- full sync, and every 15 minutes, reads all owners and applies them this way.
UPDATE app_registrations
SET owner_object_ids = given.owners, last_synced_at = now()
FROM (
    SELECT o.key::uuid AS object_id,
        ARRAY(SELECT e.value::uuid FROM jsonb_array_elements_text(o.value) WITH ORDINALITY AS e(value, n) ORDER BY e.n) AS owners
    FROM jsonb_each(sqlc.arg(owners)::jsonb) AS o
) AS given
WHERE app_registrations.entra_tenant_id = sqlc.arg(entra_tenant_id)::uuid
  AND app_registrations.object_id = given.object_id
  AND app_registrations.owner_object_ids IS DISTINCT FROM given.owners;

-- name: SetAppRegistrationOwners :execrows
-- Sets one of the Organization's app registrations' Entra owners, as just
-- read live.
UPDATE app_registrations
SET owner_object_ids = sqlc.arg(owners)::uuid[], last_synced_at = now()
WHERE organization_id = sqlc.arg(organization_id)::uuid
  AND entra_tenant_id = sqlc.arg(entra_tenant_id)::uuid
  AND object_id = sqlc.arg(object_id)::uuid;

-- name: UpsertClientSecret :exec
INSERT INTO client_secrets (app_registration_id, key_id, display_name, hint, start_at, end_at)
VALUES (@app_registration_id, @key_id, @display_name, @hint, @start_at, @end_at)
ON CONFLICT (app_registration_id, key_id) DO UPDATE
SET display_name = EXCLUDED.display_name,
    hint = EXCLUDED.hint,
    start_at = EXCLUDED.start_at,
    end_at = EXCLUDED.end_at;

-- name: MirrorClientSecret :exec
-- UpsertClientSecret, for what a sync or a refresh read from Entra: a client
-- secret Lookout removed from Entra less than removed_window_secs ago
-- (removed_client_secrets) isn't put back, as the read may predate the
-- removal, or come from a Graph replica that hasn't caught up with it.
INSERT INTO client_secrets (app_registration_id, key_id, display_name, hint, start_at, end_at)
SELECT @app_registration_id, @key_id, @display_name, @hint, @start_at, @end_at
WHERE NOT EXISTS (
    SELECT 1 FROM removed_client_secrets r
    WHERE r.app_registration_id = @app_registration_id AND r.key_id = @key_id
      AND r.removed_at > now() - make_interval(secs => sqlc.arg(removed_window_secs)::integer)
)
ON CONFLICT (app_registration_id, key_id) DO UPDATE
SET display_name = EXCLUDED.display_name,
    hint = EXCLUDED.hint,
    start_at = EXCLUDED.start_at,
    end_at = EXCLUDED.end_at;

-- name: DropRemovedClientSecrets :execrows
-- Drops from the mirror any client secret of one app registration that Lookout
-- removed from Entra less than removed_window_secs ago, should one have got
-- back in: a write that raced the removal's own. A refresh runs it.
DELETE FROM client_secrets c
USING removed_client_secrets r
WHERE c.app_registration_id = @app_registration_id
  AND r.app_registration_id = c.app_registration_id AND r.key_id = c.key_id
  AND r.removed_at > now() - make_interval(secs => sqlc.arg(removed_window_secs)::integer);

-- name: DropRemovedClientSecretsOfTenant :execrows
-- DropRemovedClientSecrets for every app registration of the Entra tenant, as
-- a sync runs it once it has written them all.
DELETE FROM client_secrets c
USING removed_client_secrets r, app_registrations a
WHERE a.entra_tenant_id = @entra_tenant_id AND c.app_registration_id = a.id
  AND r.app_registration_id = c.app_registration_id AND r.key_id = c.key_id
  AND r.removed_at > now() - make_interval(secs => sqlc.arg(removed_window_secs)::integer);

-- name: PurgeRemovedClientSecrets :execrows
-- Deletes the Entra tenant's tombstones older than removed_window_secs, which
-- no longer keep anything out of the mirror.
DELETE FROM removed_client_secrets r
USING app_registrations a
WHERE a.id = r.app_registration_id AND a.entra_tenant_id = @entra_tenant_id
  AND r.removed_at <= now() - make_interval(secs => sqlc.arg(removed_window_secs)::integer);

-- name: DeleteClientSecretsExcept :execrows
-- Drops the client secrets of one app registration that a read of it didn't
-- list (keep). With mirrored_before, one first mirrored at or after it is kept:
-- the read may have come before the write that created it, such as a
-- rotation's, which mirrors its new client secret at once.
DELETE FROM client_secrets
WHERE app_registration_id = @app_registration_id AND NOT (key_id = ANY (@keep::uuid[]))
  AND (sqlc.narg(mirrored_before)::timestamptz IS NULL OR first_synced_at < sqlc.narg(mirrored_before)::timestamptz);

-- name: UpsertCertificate :exec
INSERT INTO certificates (app_registration_id, key_id, display_name, end_at)
VALUES (@app_registration_id, @key_id, @display_name, @end_at)
ON CONFLICT (app_registration_id, key_id) DO UPDATE
SET display_name = EXCLUDED.display_name,
    end_at = EXCLUDED.end_at;

-- name: DeleteCertificatesExcept :execrows
DELETE FROM certificates
WHERE app_registration_id = @app_registration_id AND NOT (key_id = ANY (@keep::uuid[]));

-- name: GetAppRegistration :one
-- One of the Organization's app registrations, as the master list shows it.
SELECT * FROM app_registration_view
WHERE organization_id = @organization_id AND id = @id;

-- name: ListClientSecretsOf :many
-- The client secrets of some app registrations, soonest to expire first.
SELECT * FROM client_secret_view
WHERE app_registration_id = ANY (@app_registration_ids::uuid[])
ORDER BY app_registration_id, end_at NULLS LAST, key_id;

-- name: ListGracePeriodsOf :many
-- The Grace period in force on each superseded client secret of the Rotation
-- bindings of some app registrations: how many days after it expires
-- cleanup deletes it. A connection's own superseded ones have none.
SELECT m.app_registration_id, m.key_id,
    coalesce(p.grace_period_days, sqlc.arg(builtin_grace_period_days)::integer)::integer AS grace_period_days
FROM binding_client_secrets m
JOIN binding_policy_view p ON p.binding_id = m.binding_id
WHERE m.app_registration_id = ANY (@app_registration_ids::uuid[]) AND m.role = 'superseded';

-- name: ListCertificatesOf :many
SELECT * FROM certificates
WHERE app_registration_id = ANY (@app_registration_ids::uuid[])
ORDER BY app_registration_id, end_at NULLS LAST, key_id;

-- name: ClaimAppRegistrationRefresh :execrows
-- Claims a refresh of one of the Organization's app registrations: it
-- updates no row if the app registration was refreshed less than
-- interval_seconds ago. A concurrent claim waits for this row's lock and
-- then sees the new refreshed_at, so the limit holds across API replicas.
UPDATE app_registrations
SET refreshed_at = now()
WHERE organization_id = @organization_id AND id = @id
  AND (refreshed_at IS NULL OR refreshed_at <= now() - make_interval(secs => sqlc.arg(interval_seconds)::integer));

-- name: GetAppRegistrationRefreshWait :one
-- How many whole seconds until the app registration may be refreshed again.
SELECT greatest(ceil(extract(epoch FROM
    coalesce(refreshed_at, now()) + make_interval(secs => sqlc.arg(interval_seconds)::integer) - now())), 1)::integer AS retry_after_seconds
FROM app_registrations
WHERE organization_id = @organization_id AND id = @id;

-- name: LockRefreshBudget :one
-- Locks an Entra tenant's or an Account's refresh budget until the
-- transaction ends, creating it full if it's new, and returns when it will
-- be full again with Postgres's clock, so every API replica reads the
-- bucket by the same clock. It reads the clock once it holds the lock, not
-- as of when the transaction began (now()), so a refresh that waited on the
-- lock isn't judged as of before the refreshes it waited for, which would
-- make the bucket look emptier than it is.
INSERT INTO refresh_budgets (scope, subject_id, full_at)
VALUES (@scope, @subject_id, clock_timestamp())
ON CONFLICT (scope, subject_id) DO UPDATE SET full_at = refresh_budgets.full_at
RETURNING full_at, clock_timestamp()::timestamptz AS now;

-- name: SetRefreshBudget :exec
-- Records a refresh budget's next state, once it's locked.
UPDATE refresh_budgets SET full_at = @full_at
WHERE scope = @scope AND subject_id = @subject_id;

-- name: DropAppRegistrationsDeletedBefore :many
-- Deletes up to max_rows app registrations deleted in Entra before
-- deleted_before, with their client secrets, certificates and Notes, and
-- their Rotation bindings with everything those track, and returns what
-- the audit log records of each: bindings lists the bindings deleted, as
-- a JSON array of {id, vaultUri, keyVaultSecretName}, and team_ids the
-- Team that claimed it, if one did: an array of none or one, because sqlc
-- can't tell that a column of a CTE in RETURNING may be NULL.
-- pending_transfers lists its pending Transfer requests, which go with it,
-- as a JSON array of {id, fromTeamId, fromTeam, toTeamId, toTeam}, so the
-- audit log records each one's cancellation. Entra keeps a
-- deleted app registration restorable for 30 days; after that Lookout drops
-- it too.
WITH doomed AS (
    SELECT d.id FROM app_registrations d
    WHERE d.deleted_in_entra_at < @deleted_before
    ORDER BY d.deleted_in_entra_at
    LIMIT sqlc.arg(max_rows)::integer
    FOR UPDATE SKIP LOCKED
), doomed_claims AS (
    SELECT c.app_registration_id, c.team_id FROM claims c WHERE c.app_registration_id IN (SELECT id FROM doomed)
), doomed_transfers AS (
    SELECT t.app_registration_id,
        jsonb_agg(jsonb_build_object('id', t.id, 'fromTeamId', t.from_team_id, 'fromTeam', t.from_team_name,
            'toTeamId', t.to_team_id, 'toTeam', t.to_team_name) ORDER BY t.created_at, t.id) AS transfers
    FROM transfer_requests t
    WHERE t.app_registration_id IN (SELECT id FROM doomed) AND t.status = 'pending'
    GROUP BY t.app_registration_id
), doomed_bindings AS (
    SELECT b.app_registration_id,
        jsonb_agg(jsonb_build_object('id', b.id, 'vaultUri', b.vault_uri, 'keyVaultSecretName', b.key_vault_secret_name)
            ORDER BY b.created_at, b.id) AS bindings
    FROM rotation_bindings b
    WHERE b.app_registration_id IN (SELECT id FROM doomed)
    GROUP BY b.app_registration_id
)
DELETE FROM app_registrations
USING doomed
LEFT JOIN doomed_bindings ON doomed_bindings.app_registration_id = doomed.id
LEFT JOIN doomed_claims ON doomed_claims.app_registration_id = doomed.id
LEFT JOIN doomed_transfers ON doomed_transfers.app_registration_id = doomed.id
WHERE app_registrations.id = doomed.id
RETURNING app_registrations.id, app_registrations.organization_id, app_registrations.entra_tenant_id,
    app_registrations.object_id, app_registrations.app_id, app_registrations.display_name,
    app_registrations.deleted_in_entra_at, coalesce(doomed_bindings.bindings, '[]'::jsonb)::jsonb AS bindings,
    array_remove(ARRAY[doomed_claims.team_id], NULL)::uuid[] AS team_ids,
    coalesce(doomed_transfers.transfers, '[]'::jsonb)::jsonb AS pending_transfers;

-- name: ListEntraTenantsToReread :many
-- The Entra tenants with at least one app registration, not deleted in
-- Entra, that has a Rotation binding or an addPassword attempt that never
-- resolved: those a cleanup run re-reads the client secrets of, and sweeps
-- for orphaned client secrets.
SELECT DISTINCT a.entra_tenant_id
FROM app_registrations a
WHERE a.deleted_in_entra_at IS NULL
  AND (EXISTS (SELECT 1 FROM rotation_bindings b WHERE b.app_registration_id = a.id)
    OR EXISTS (SELECT 1 FROM client_secret_attempts x WHERE x.app_registration_id = a.id AND x.resolved_at IS NULL))
ORDER BY a.entra_tenant_id;

-- name: ListAppRegistrationsWithBindings :many
-- Up to max_rows of the Entra tenant's app registrations that have a
-- Rotation binding and aren't deleted in Entra, in ID order after after,
-- for a re-read of their client secrets. read_started_at is the
-- database's clock as the batch is listed, before Graph is read.
SELECT a.id, a.object_id, now()::timestamptz AS read_started_at
FROM app_registrations a
WHERE a.entra_tenant_id = @entra_tenant_id
  AND a.deleted_in_entra_at IS NULL
  AND a.id > @after
  AND EXISTS (SELECT 1 FROM rotation_bindings b WHERE b.app_registration_id = a.id)
ORDER BY a.id
LIMIT sqlc.arg(max_rows)::integer;

-- name: LockEntraTenantForReread :one
-- Locks the Entra tenant's row while a re-read of client secrets writes
-- the mirror, and says whether a sync of it is running: started, not
-- finished, and started less than stale_secs ago, after which it's taken
-- to have died. A sync records its start, and its success in the
-- transaction that writes the mirror, on this row, so while the lock is
-- held no sync can start, or finish writing.
SELECT (last_sync_started_at IS NOT NULL
    AND (last_sync_finished_at IS NULL OR last_sync_finished_at < last_sync_started_at)
    AND last_sync_started_at > now() - make_interval(secs => sqlc.arg(stale_secs)::integer))::boolean AS syncing
FROM entra_tenants
WHERE tenant_id = @tenant_id
FOR NO KEY UPDATE;

-- name: DropClientSecretsGoneFromEntra :many
-- Drops from the mirror the client secrets of one app registration that a
-- live read of it no longer lists (keep), and returns their key IDs. One
-- first mirrored at or after mirrored_before is kept: the read may lag the
-- write that created it.
DELETE FROM client_secrets
WHERE app_registration_id = @app_registration_id
  AND NOT (key_id = ANY (@keep::uuid[]))
  AND first_synced_at < @mirrored_before
RETURNING key_id;

-- name: RecordClientSecretsReread :exec
-- Records that a re-read that started at read_started_at read the app
-- registration's client secrets, unless a later one already has.
UPDATE app_registrations
SET client_secrets_reread_at = greatest(client_secrets_reread_at, sqlc.arg(read_started_at)::timestamptz)
WHERE id = @id;

-- name: GetAppRegistrationSummary :one
-- The Overview's counts, in an Organization or, when team_id isn't NULL,
-- one Team's claimed app registrations, as of now, looking ahead to until.
--   - Client secrets: those on app registrations that still exist in Entra
--     and aren't a connection's, superseded ones left out. Of them, the
--     unmanaged ones attention_client_secret_view defines that have expired
--     (end_at at or before now) or are expiring (after now, at or before
--     until), as ListDigestAttention counts them; the active ones, which
--     haven't expired, and those of them that are unmanaged; and the
--     orphaned ones still in Entra, as
--     attention_orphaned_client_secret_view defines them. Each time
--     compares as the master list's filters do.
--   - Superseded client secrets: those a Rotation binding has replaced that
--     are still in Entra and haven't expired, so still work.
--   - Exempt client secrets: the active ones above that an exemption is in
--     force on (client_secret_view's exempt), which aren't unmanaged, and
--     those of them it turns expiry warnings off for (expiry_warnings),
--     which the expired and expiring counts leave out, as
--     attention_client_secret_view does.
--   - App registrations: all of them, as the master list counts them, those
--     that aren't managed, those Partially managed (entra.ManagementOf: a
--     Team claims them, and one of the active client secrets above on them
--     is unmanaged), those Exempt (a Team claims them, none is unmanaged,
--     they have no Rotation binding, and they have an exemption of their
--     own or an exempt client secret above), and those with each kind of
--     client secret above.
--   - Rotation bindings, and those Broken, failing and paused, as
--     ListDigestAttention counts them, and the app registrations with any
--     in a state that needs attention (entra.AttentionBindingStates); and those whose current client secret crosses its rotation
--     threshold by until, as ListUpcomingRotations lists them, and the app
--     registrations with any.
--   - The Entra tenants the app registrations are in.
-- team_found is false if team_id isn't one of the Organization's Teams.
--
-- It restates what the views say, rather than reading their columns, where
-- those are EXISTS subqueries, correlated with each row. Postgres charges
-- the query for running them for every row, even when it doesn't, so an
-- Organization of thousands of app registrations crossed jit_above_cost,
-- and compiling the query took longer than running it; and where a filter
-- needs one, it runs it for every Organization's rows. As joins and
-- uncorrelated INs, each is read once, and the client secrets are counted
-- in one pass. TestSummaryMatchesViews holds it to:
--   - app_registration_view's managed, is_mail_connection and
--     is_key_vault_connection;
--   - client_secret_view's managed and exempt;
--   - attention_client_secret_view and
--     attention_orphaned_client_secret_view, which
--     TestAttentionViewsMatchClientSecretView holds to client_secret_view's
--     orphaned.
WITH apps AS (
    SELECT a.id, a.entra_tenant_id, a.team_id IS NOT NULL AS claimed,
        (a.team_id IS NOT NULL OR a.app_id IN (
            SELECT r.client_id FROM self_rotated_client_view r WHERE r.organization_id = @organization_id
        ))::boolean AS managed,
        (a.deleted_in_entra_at IS NULL AND NOT a.is_entra_connection AND NOT a.app_id IN (
            SELECT mc.client_id FROM mail_connections mc WHERE mc.organization_id = @organization_id
            UNION ALL
            SELECT k.client_id FROM key_vault_connections k WHERE k.organization_id = @organization_id
        )) AS in_entra,
        a.id IN (SELECT b.app_registration_id FROM rotation_bindings b WHERE b.organization_id = @organization_id) AS bound,
        (w.id IS NOT NULL)::boolean AS whole_exempt,
        w.expiry_warnings AS whole_expiry_warnings
    FROM app_registration_view a
    -- Each app registration has at most one exemption of its own.
    LEFT JOIN exemptions w ON w.app_registration_id = a.id AND w.key_id IS NULL
    WHERE a.organization_id = @organization_id
      AND (sqlc.narg(team_id)::uuid IS NULL OR a.team_id = sqlc.narg(team_id)::uuid)
), secrets AS (
    -- Each client secret matches at most one row of each table it's joined
    -- to, which are unique by app registration and key ID. Pending ones
    -- aren't, so they're an IN.
    SELECT s.app_registration_id, s.end_at, s.superseded,
        (m.key_id IS NOT NULL OR (s.app_registration_id, s.key_id) IN (
            SELECT p.app_registration_id, p.key_id FROM rotation_pending_client_secrets p
        ))::boolean AS managed,
        coalesce(m.role = 'superseded', false)::boolean AS replaced,
        (o.key_id IS NOT NULL)::boolean AS found_orphaned,
        (x.id IS NOT NULL OR a.whole_exempt)::boolean AS has_exemption,
        -- Its own exemption's expiry warnings, or else its app
        -- registration's.
        coalesce(x.expiry_warnings, a.whole_expiry_warnings, true)::boolean AS exemption_warns
    FROM client_secrets s
    JOIN apps a ON a.id = s.app_registration_id
    LEFT JOIN binding_client_secrets m ON m.app_registration_id = s.app_registration_id AND m.key_id = s.key_id
    LEFT JOIN orphaned_client_secrets o ON o.app_registration_id = s.app_registration_id AND o.key_id = s.key_id
    LEFT JOIN exemptions x ON x.app_registration_id = s.app_registration_id AND x.key_id = s.key_id
    WHERE a.in_entra
), covered AS (
    -- Each client secret, and whether it's exempt, as client_secret_view
    -- says: an exemption is in force on it, and it's neither managed,
    -- superseded nor orphaned.
    SELECT s.*, (s.has_exemption AND NOT s.managed AND NOT s.superseded AND NOT s.found_orphaned)::boolean AS exempt
    FROM secrets s
), working AS (
    -- The active client secrets that count towards an app registration's
    -- status, unmanaged or exempt.
    SELECT c.app_registration_id, c.exempt, c.exemption_warns
    FROM covered c
    WHERE NOT c.superseded AND NOT c.managed AND (c.end_at IS NULL OR c.end_at > sqlc.arg(now)::timestamptz)
), attention AS (
    SELECT s.app_registration_id, s.end_at <= sqlc.arg(now)::timestamptz AS expired
    FROM secrets s
    WHERE NOT s.managed AND NOT s.superseded AND NOT s.found_orphaned AND s.end_at <= sqlc.arg(until)::timestamptz
      -- Not one an exemption turns expiry warnings off for.
      AND NOT (s.has_exemption AND NOT s.exemption_warns)
), orphans AS (
    SELECT s.app_registration_id
    FROM secrets s
    WHERE s.found_orphaned AND NOT s.managed AND NOT s.superseded
), superseded AS (
    SELECT s.app_registration_id
    FROM secrets s
    WHERE s.replaced AND (s.end_at IS NULL OR s.end_at > sqlc.arg(now)::timestamptz)
), rotating AS (
    SELECT b.app_registration_id
    FROM rotation_bindings b
    JOIN apps a ON a.id = b.app_registration_id
    JOIN binding_client_secrets c ON c.binding_id = b.id AND c.role = 'current'
    JOIN binding_policy_view p ON p.binding_id = b.id
    WHERE b.organization_id = @organization_id
      AND c.end_at IS NOT NULL AND b.paused_at IS NULL AND b.broken_at IS NULL
      AND c.end_at - make_interval(hours => 24 * coalesce(p.rotation_threshold_days, sqlc.arg(builtin_threshold_days)::integer))
          <= sqlc.arg(until)::timestamptz
), bindings AS (
    SELECT b.app_registration_id, b.state
    FROM rotation_bindings b
    JOIN apps a ON a.id = b.app_registration_id
    WHERE b.organization_id = @organization_id
)
SELECT
    (SELECT count(*) FROM secrets WHERE NOT superseded)::integer AS client_secrets,
    (SELECT count(*) FROM attention WHERE expired)::integer AS expired_unmanaged,
    (SELECT count(*) FROM attention WHERE NOT expired)::integer AS expiring_unmanaged,
    (SELECT count(*) FROM secrets
        WHERE NOT superseded AND (end_at IS NULL OR end_at > sqlc.arg(now)::timestamptz))::integer AS active,
    (SELECT count(*) FROM working WHERE NOT exempt)::integer AS unmanaged_active,
    (SELECT count(*) FROM working WHERE exempt)::integer AS exempt_active,
    (SELECT count(*) FROM working WHERE exempt AND NOT exemption_warns)::integer AS exempt_without_warnings,
    (SELECT count(*) FROM orphans)::integer AS orphaned,
    (SELECT count(*) FROM superseded)::integer AS superseded,
    (SELECT count(*) FROM apps)::integer AS app_registrations,
    (SELECT count(*) FROM apps WHERE NOT managed)::integer AS unmanaged_app_registrations,
    (SELECT count(*) FROM apps WHERE claimed AND id IN (
        SELECT app_registration_id FROM working WHERE NOT exempt
    ))::integer AS partially_managed_app_registrations,
    (SELECT count(DISTINCT app_registration_id) FROM working WHERE NOT exempt)::integer AS with_unmanaged_active,
    (SELECT count(*) FROM apps WHERE claimed AND NOT bound
        AND id NOT IN (SELECT app_registration_id FROM working WHERE NOT exempt)
        AND (whole_exempt OR id IN (SELECT app_registration_id FROM working WHERE exempt))
    )::integer AS exempt_app_registrations,
    (SELECT count(DISTINCT app_registration_id) FROM attention WHERE expired)::integer AS with_expired_unmanaged,
    (SELECT count(DISTINCT app_registration_id) FROM attention WHERE NOT expired)::integer AS with_expiring_unmanaged,
    (SELECT count(DISTINCT app_registration_id) FROM orphans)::integer AS with_orphaned,
    (SELECT count(DISTINCT app_registration_id) FROM bindings
        WHERE state = ANY (@attention_states::text[]))::integer AS with_binding_attention,
    (SELECT count(DISTINCT app_registration_id) FROM superseded)::integer AS with_superseded,
    (SELECT count(DISTINCT app_registration_id) FROM rotating)::integer AS with_rotating,
    (SELECT count(*) FROM bindings)::integer AS rotation_bindings,
    (SELECT count(*) FROM rotating)::integer AS rotating,
    (SELECT count(*) FROM bindings WHERE state = 'broken')::integer AS broken,
    (SELECT count(*) FROM bindings WHERE state = 'failing')::integer AS failing,
    (SELECT count(*) FROM bindings WHERE state = 'paused')::integer AS paused,
    (SELECT count(DISTINCT entra_tenant_id) FROM apps)::integer AS entra_tenants,
    (sqlc.narg(team_id)::uuid IS NULL OR EXISTS (
        SELECT 1 FROM teams t WHERE t.id = sqlc.narg(team_id)::uuid AND t.organization_id = @organization_id
    ))::boolean AS team_found;
