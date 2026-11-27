-- +goose Up

-- Tombstones of the client secrets Lookout itself removed from Entra and
-- dropped from the mirror: a Rotation binding's cleanup, a connection's
-- self-rotation cleanup and the orphan sweep (issue #299). A sync never puts
-- one back in the mirror while its tombstone is recent (entra.RemovedWindow):
-- one that read Entra before the removal, or read a Graph replica that hadn't
-- caught up with it yet, would otherwise mirror it again with no binding to
-- track it, an unmanaged client secret, and, expired, announce it as Expired.
-- Entra gives every new client secret a new key ID, so a tombstone hides only
-- a key Lookout removed. Each sync deletes its Entra tenant's old ones.
CREATE TABLE removed_client_secrets (
    app_registration_id uuid NOT NULL REFERENCES app_registrations (id) ON DELETE CASCADE,
    key_id uuid NOT NULL,
    removed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (app_registration_id, key_id)
);

-- +goose Down
DROP TABLE removed_client_secrets;
