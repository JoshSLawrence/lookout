-- +goose Up

-- written is whether a recorded rotation wrote the client secret's value to
-- the binding's Key Vault secret, as it does each one it makes current. One
-- adopted as current, as a binding is created or a Broken one repaired, was
-- never written by Lookout, whatever the binding wrote before: what deleting
-- the binding says of its Key Vault secret claims only what Lookout knows
-- (#377). vault_verified_at stays as it is, as checkVaultSecret relies on it.
--
-- Existing current client secrets were written if the binding has rotated,
-- unless a repair adopted them since, as its audit entry says. A worker from
-- before this migration leaves written false on those it records, which only
-- makes the dialog say less.
ALTER TABLE binding_client_secrets
    ADD COLUMN written boolean NOT NULL DEFAULT false;

UPDATE binding_client_secrets m SET written = true
FROM rotation_bindings b
WHERE b.id = m.binding_id
  AND m.role = 'current'
  AND b.last_rotated_at IS NOT NULL
  AND NOT EXISTS (
      SELECT 1 FROM audit_entries e
      WHERE e.action = 'rotation_binding.repaired'
        AND e.target_id = b.id::text
        AND e.details ->> 'clientSecretKeyId' = m.key_id::text
  );

-- +goose Down
ALTER TABLE binding_client_secrets
    DROP COLUMN written;
