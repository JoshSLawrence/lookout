# Setting up a Key Vault for Rotation bindings

A **Rotation binding** rotates a claimed app registration's client secret
into a **Key Vault secret**: Lookout creates a new client secret through
Microsoft Graph, writes its value straight into the vault, and keeps the
value nowhere else ([ADR-0002](../adr/0002-client-secret-values-only-in-memory.md)).
Lookout reaches the vault with the same **Entra connection** it uses for the
app registration's Entra tenant
([entra-connection.md](entra-connection.md)): the connection's service
principal is what needs a role on the vault, and Lookout's network is what
needs a path to it.

This page covers the role to grant, the network line-of-sight Lookout needs,
and the vault firewall. The examples use the Azure CLI (`az`), signed in as
someone who can assign roles on the vault.

## 1. Use the RBAC permission model

Lookout authorizes with Azure RBAC. Create the vault with the RBAC
permission model, or switch an existing one to it:

```sh
az keyvault update --name <vault-name> --enable-rbac-authorization true
```

Lookout never purges anything, so soft-delete and purge protection can stay
on, as they should.

## 2. Grant Key Vault Secrets Officer on the vault only

Grant the Entra connection's service principal **Key Vault Secrets Officer**,
scoped to the vault itself. Never the resource group or subscription: the
role on the vault lets Lookout write, and so overwrite, every secret in it,
so give Lookout vaults of its own, or vaults whose secrets are all rotated
by Lookout.

```sh
vault_id=$(az keyvault show --name <vault-name> --query id -o tsv)
sp_id=$(az ad sp show --id <entra-connection-client-id> --query id -o tsv)
az role assignment create --role "Key Vault Secrets Officer" \
  --assignee-object-id "$sp_id" --assignee-principal-type ServicePrincipal \
  --scope "$vault_id"
```

Role assignments can take a few minutes to apply. Lookout needs nothing on
the vault's control plane: no Contributor, no Key Vault Administrator, and
no access policies.

What Lookout does with the role:

- **Before saving a binding** (and when one moves to another vault), it
  lists the versions of the Key Vault secret it will write. That call reads
  no values, and a secret that doesn't exist yet is fine. It proves Lookout
  can reach the vault, get past its firewall and is authorized.
- **Each rotation** writes a new version of the Key Vault secret: the client
  secret's value, content type `text/plain`, expiring (`exp`) when the
  client secret does, and tagged `lookout-app-id`, `lookout-tenant-id` and
  `lookout-key-id`, so you can tell which app registration and client secret
  a version holds.

Whatever reads the value, such as the application itself, needs its own
role on the vault, typically **Key Vault Secrets User**.

## 3. Give Lookout network line-of-sight

Lookout's worker writes the secret, and its API runs the pre-check, so both
must reach the vault over HTTPS (TCP 443).

- **Public endpoint:** nothing to do unless the vault firewall restricts
  access; see step 4.
- **Private endpoint:** Lookout must resolve
  `<vault-name>.vault.azure.net` to the private endpoint's address. Link the
  `privatelink.vaultcore.azure.net` private DNS zone to the virtual network
  Lookout runs in, or forward that zone from the DNS servers Lookout uses.
  Check from where Lookout runs:

  ```sh
  nslookup <vault-name>.vault.azure.net   # should answer the private IP
  curl -sS -o /dev/null -w '%{http_code}\n' https://<vault-name>.vault.azure.net/healthstatus
  ```

When Lookout can't resolve the vault, connect to it, or complete TLS with
it, it says **"Lookout can't reach this vault: check private endpoint/DNS
line-of-sight"**. It never follows a redirect from a vault, and it calls only
`https://<name>.vault.azure.net/` hosts, plus any DNS suffixes the
deployment lists in `LOOKOUT_KEY_VAULT_EXTRA_SUFFIXES` for sovereign clouds,
such as `vault.azure.cn` or `vault.usgovcloudapi.net`.

## 4. Allow Lookout through the vault firewall

If the vault's networking allows only selected networks, or disables public
access, allow Lookout's path to it:

- add the virtual network or subnet Lookout runs in, or its public egress IP
  addresses, to the vault's firewall; or
- reach the vault through a private endpoint, as in step 3.

```sh
az keyvault network-rule add --name <vault-name> --ip-address <lookout-egress-ip>/32
```

When the firewall refuses Lookout, Key Vault answers 403 with
`ForbiddenByFirewall` (or `ForbiddenByConnection` when public access is
off), and Lookout says **"vault firewall/public access blocks Lookout"**.

## What each pre-check failure means

| Lookout says                                                               | Cause                                                                 | Fix                                                                                     |
| -------------------------------------------------------------------------- | --------------------------------------------------------------------- | --------------------------------------------------------------------------------------- |
| Lookout can't reach this vault: check private endpoint/DNS line-of-sight   | DNS, TCP or TLS failure                                               | Step 3; check the vault URI                                                             |
| The vault firewall/public access blocks Lookout                            | 403 `ForbiddenByFirewall` or `ForbiddenByConnection`                  | Step 4                                                                                  |
| Grant Lookout's Entra connection Key Vault Secrets Officer on this vault   | 403 from RBAC                                                         | Step 2, then wait a few minutes                                                         |
| The Entra connection couldn't get a token for Key Vault, or Key Vault rejected it | The connection's client secret is wrong or expired, or 401 from the vault | Test the Entra connection on the Entra tenants page                               |
| A deleted Key Vault secret with this name is waiting in soft-delete       | A secret of that name was deleted and not purged                      | Recover or purge it in the vault, or choose another Key Vault secret name               |

## When a rotation fails

If the Key Vault write fails during a rotation, Lookout removes the client
secret it just created from Entra, so no client secret whose value nobody
has is left behind, and tries again with backoff. After 5 failures in a
row, or at the first failure once the current client secret expires within
3 days, the binding is **failing**: its page shows the last error and what
to fix, and Rotation failed is emailed to the Team, the binding's extra
recipients and every Organization admin. The current client secret stays
valid meanwhile. Once it's fixed, force a rotation from the app
registration's page.
