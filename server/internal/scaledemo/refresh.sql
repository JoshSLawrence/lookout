-- Brings a seeded scale demo's recent activity back to now, as the owner
-- role: the stack's worker is off, so nothing else does. `mise run
-- demo:scale` runs it on a stack that's already seeded. See scaledemo.go.
SET client_min_messages = warning;
BEGIN;

-- Every Entra tenant synced a minute ago.
UPDATE entra_tenants SET
  last_sync_started_at = now() - interval '2 minutes',
  last_sync_finished_at = now() - interval '1 minute',
  last_sync_succeeded_at = now() - interval '1 minute',
  write_mode_checked_at = now() - interval '20 minutes',
  sign_in_approval_checked_at = now() - interval '20 minutes';

-- The rotations in progress started four minutes ago, and are still
-- waiting to write their client secrets to Key Vault.
UPDATE rotation_bindings SET rotation_started_at = now() - interval '4 minutes',
  rotation_created_at = now() - interval '3 minutes', rotation_writes_at = now() + interval '27 minutes'
WHERE rotation_lease IS NOT NULL;
UPDATE rotation_pending_client_secrets SET created_at = now() - interval '3 minutes', lease_started_at = now() - interval '4 minutes';

COMMIT;
