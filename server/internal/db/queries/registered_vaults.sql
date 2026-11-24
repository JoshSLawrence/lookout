-- Registered vaults (GLOSSARY.md, ADR-0013).

-- name: GetRegisteredVaultConnection :one
-- A Registered vault's name, and the Entra connection it's reached with.
SELECT v.name, t.tenant_id, t.client_id, t.client_secret_key_version, t.client_secret_ciphertext
FROM registered_vaults v
JOIN entra_tenants t ON t.tenant_id = v.entra_tenant_id AND t.organization_id = v.organization_id
WHERE v.organization_id = @organization_id AND v.id = @id;
