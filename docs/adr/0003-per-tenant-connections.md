# One app registration per Entra tenant, with a separate one for mail

Lookout reaches each Entra tenant through its own **Entra connection**: a single-tenant app registration and client secret that an Organization admin registers in the UI. Notification email goes through a separate **Mail connection**: its own app registration, with `Mail.Send` limited to one shared mailbox by Exchange RBAC for Applications. Lookout is open source and self-hosted, so a single multi-tenant app run by a vendor doesn't fit. Splitting mail from app management means a compromise of one identity can't both create app credentials and send phishing from the Organization's mailbox.

## Consequences

- Connection client secrets are entered in the UI, so they are stored in Postgres, encrypted with AES-256-GCM under a master key supplied at deployment. Each value records its key version so the master key can be rotated. The API never returns them. For an hour after Lookout rotates one, the previous one is kept too ([ADR-0014](0014-previous-connection-client-secret-kept-for-an-hour.md)).
- Lookout rotates connection client secrets itself. It rotates a Mail connection or a Key Vault connection ([ADR-0013](0013-vault-credential-from-registered-vault.md)) through the Entra connection of the same Entra tenant, so neither's app registration ever needs app-write permissions. That Entra tenant must be registered to the same Organization: another Organization's Entra connection is never used, and whether there is one is never told.
- Connection app registrations are recognised by client ID, shown with a badge, and can't be claimed or bound to a Key Vault. That includes those of Key Vault connections ([ADR-0013](0013-vault-credential-from-registered-vault.md)), within their own Organization, as a Key Vault connection's client ID proves nothing.
- A Key Vault connection's app registration is neither an Entra connection's nor the Mail connection's in the same Organization, and theirs aren't its.
- Managed identity and certificate credentials are left out of v1 to keep the setup simple.
