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
the vault's control plane: no Contributor and no Key Vault Administrator.

A vault that still uses the **access policy** permission model works too:
give the Entra connection's service principal an access policy with the
**Get**, **List** and **Set** secret permissions, and nothing else.

The vault must be in the same Entra tenant as the app registrations it
holds client secrets of: Lookout reaches it with that tenant's Entra
connection, and a vault in another tenant rejects its token. Lookout says
**"this vault is not in the app registration's Entra tenant"**.

What Lookout does with the role:

- **Before saving a binding** (and when one moves to another vault or Key
  Vault secret name), it lists the versions of the Key Vault secret it will
  write. That call reads no values, and a secret that doesn't exist yet is
  fine. It proves Lookout can reach the vault, get past its firewall and
  read it, but **not that it may write**: the first rotation proves that.
  By default a new binding rotates at once; one that adopts a client secret
  the vault already holds shows a warning until its first rotation.
- **If the Key Vault secret already exists**, the tags on its latest
  version decide. One tagged `lookout-app-id` with another app
  registration's application ID is that app's rotated client secret, so
  Lookout refuses to bind it, as it does one whose `lookout-app-id` isn't
  an application ID at all. The tag may hold this app registration's
  application ID in any form a UUID takes: canonical, in braces, as a
  `urn:uuid:` URN, or as 32 hex digits. One Lookout didn't write is
  overwritten by the binding's first rotation, so Lookout asks you to
  confirm that first.
- **Each rotation** writes a new version of the Key Vault secret: the client
  secret's value, content type `text/plain`, expiring (`exp`) when the
  client secret does, and tagged `lookout-app-id`, `lookout-tenant-id` and
  `lookout-key-id`, so you can tell which app registration and client secret
  a version holds.
- **Before each rotation writes**, it checks the latest version's tags
  again, both before it creates the client secret and just before the
  write. It refuses to write over a version tagged with another
  `lookout-app-id`, or with one that isn't an application ID, or, once the
  binding has written to the Key Vault secret, a version with no
  `lookout-app-id` tag: every version Lookout writes has one, so something
  else wrote it. The binding is then **failing** at once (see below). To
  free the Key Vault secret, add a version tagged `lookout-app-id` with
  this app registration's application ID once nothing else uses it, or
  point the binding at another Key Vault secret name. A Key Vault secret
  with more than 500 versions fails the check, and the rotation with it,
  since Lookout can't tell which version is the latest.
- **The check can't close every race.** Key Vault has no conditional write
  (no `If-Match`), and a version's `created` time is only to the second, so
  a version written in the moment between Lookout's last check and its
  write can still be overwritten. The window is the length of one Key Vault
  call.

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
| Grant Lookout's Entra connection Key Vault Secrets Officer on this vault, or Get, List and Set secret permissions | 403 from RBAC or the access policies | Step 2, then wait a few minutes                                                         |
| This vault is not in the app registration's Entra tenant                   | 401 from a vault in another Entra tenant                              | Use a vault in the app registration's own Entra tenant                                  |
| The Entra connection couldn't get a token for Key Vault, or Key Vault rejected it | The connection's client secret is wrong or expired, or another 401 from the vault | Test the Entra connection on the Entra tenants page                         |
| This Key Vault secret holds the client secret of another app registration  | Its latest version is tagged with another `lookout-app-id`            | Choose another Key Vault secret name                                                    |
| This Key Vault secret's latest version has a lookout-app-id tag that isn't an application ID | Something other than Lookout set `lookout-app-id` to text that isn't a UUID | Choose another Key Vault secret name, or, once nothing else uses it, set the tag to this app registration's application ID |
| This Key Vault secret already exists, and Lookout didn't write it          | It exists with no Lookout tags                                        | Confirm it may be overwritten, or choose another name                                   |
| A deleted Key Vault secret with this name is waiting in soft-delete       | A secret of that name was deleted and not purged                      | Recover or purge it in the vault, or choose another Key Vault secret name               |
| This Key Vault secret has more than 500 versions                           | Lookout can't tell which version is the latest                        | Delete and purge the Key Vault secret, or choose another Key Vault secret name          |

## When a rotation fails

If the Key Vault write fails during a rotation, Lookout removes the client
secret it just created from Entra, so no client secret whose value nobody
has is left behind, and tries again with backoff.

Just before it asks Graph for a client secret, a rotation records the
display name (`Lookout: <Key Vault secret name> <date> · <attempt>`, where
`<attempt>` is 8 hex digits that name that one attempt) and expiry it asks
for. If Graph's answer is lost (a server error, a timeout, or a broken
connection), Graph may have created the client secret anyway: Lookout reads
the app registration back, and if exactly one client secret has that display
name and an expiry within an hour of that one, and no binding tracks it,
that's an orphaned client secret, which it removes, or reports, as the
Organization's Orphan handling says.
If the worker stops mid-rotation, the next rotation of the binding finds
what the interrupted one created the same way. Its value may already be in
the vault, so it isn't removed: it's tracked as superseded, valid until it
expires. Graph's reads can lag its writes by a few seconds, so a client
secret Graph created silently and didn't show yet can still be missed. It
then stays, unmanaged, until it expires.

After 5 failures in a row, at the first failure once the current client
secret expires within 3 days, or at once when the tag check refuses a
rotation, the binding is **failing**: its page shows
the last error and what to fix, and Rotation failed is emailed to the Team,
the binding's extra recipients and every Organization admin. A failing
binding is tried once an hour, a single attempt each time, or when someone
forces a rotation. The current client secret stays valid meanwhile. Once
it's fixed, force a rotation from the app registration's page.

Releasing an app registration, or deleting its Team, is refused while one
of its bindings is rotating, since that would leave the new client secret
unmanaged: try again a minute later.
