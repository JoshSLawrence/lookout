# Setting up a Key Vault for Rotation bindings

A **Rotation binding** rotates a claimed app registration's client secret
into a **Key Vault secret**: Lookout creates a new client secret through
Microsoft Graph, writes its value straight into the vault, and keeps the
value nowhere else ([ADR-0002](../adr/0002-client-secret-values-only-in-memory.md)).
Two things decide whether that works: the connection Lookout reaches the
vault with needs a role on it, and Lookout's network needs a path to it.

Which connection depends on the vault
([ADR-0013](../adr/0013-vault-credential-from-registered-vault.md)):

| The binding writes to                                                        | Lookout reaches it with                                                                              |
| ---------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------- |
| A **Registered vault**, one an Organization admin registered and shared with the Team | The connection the Organization admin chose for it: a **Key Vault connection**, or the Entra connection of any of the Organization's Entra tenants |
| An **unregistered vault**, named only by its vault URI, where the Organization allows those | The Entra connection of the app registration's own Entra tenant, or one connection an Organization admin chose for unregistered vaults |

Microsoft Graph is always reached with the Entra connection of the app
registration's own Entra tenant
([entra-connection.md](entra-connection.md)). Either way, the vault's
connection must be from the vault's own Entra tenant: a vault rejects any
other tenant's token.

This page covers the role to grant, the network line-of-sight Lookout needs,
the vault firewall, adding a Key Vault connection, and registering a vault. The examples use the Azure CLI
(`az`), signed in as someone who can assign roles on the vault.

## 1. Use the RBAC permission model

Lookout authorizes with Azure RBAC. Create the vault with the RBAC
permission model, or switch an existing one to it:

```sh
az keyvault update --name <vault-name> --enable-rbac-authorization true
```

Lookout never purges anything, so soft-delete and purge protection can stay
on, as they should.

## 2. Grant Key Vault Secrets Officer on the vault only

Grant the service principal of the vault's connection **Key Vault Secrets
Officer**, scoped to the vault itself. For a Registered vault, that's the
connection on its page, whose client ID is shown there, and no other
connection needs a role. For an unregistered vault, it's the Entra connection
of the Entra tenant of each app registration bound to it, or the connection
an Organization admin chose, which the Key Vaults page names. A Key Vault
connection's client ID is on the page's Connections tab, under its name, and
on its own page. Never the
resource group or subscription: the role on the vault lets Lookout write, and so
overwrite, every secret in it, so give Lookout vaults of its own, or vaults
whose secrets are all rotated by Lookout.

```sh
vault_id=$(az keyvault show --name <vault-name> --query id -o tsv)
sp_id=$(az ad sp show --id <connection-client-id> --query id -o tsv)
az role assignment create --role "Key Vault Secrets Officer" \
  --assignee-object-id "$sp_id" --assignee-principal-type ServicePrincipal \
  --scope "$vault_id"
```

Role assignments can take a few minutes to apply. Assign the role to the
connection's service principal itself, as above, rather than to an Entra group
it's in: whoever manages the group's members would manage who may write to the
vault. Access through a group works too, and so does adding the connection to
one later, with no restart: when a vault refuses a token more than a minute
old, Lookout gets a new one, which carries the connection's groups as they are
now, and tries once more. Entra can take a few minutes to put the group in new
tokens. Lookout needs nothing on the vault's control plane: no Contributor and
no Key Vault Administrator.

A vault that still uses the **access policy** permission model works too:
give the connection's service principal an access policy with the **Get**,
**List** and **Set** secret permissions, and nothing else.

An unregistered vault must be in the Entra tenant of the connection it's
reached with: each app registration's own, unless an Organization admin
chose one connection. If it isn't, Lookout says **"this vault is not in the
app registration's Entra tenant"**, or that it's not in the Entra tenant of
the connection an Organization admin chose: register it instead (step 5).

What Lookout does with the role:

- **Before saving a binding** (and when one moves to another vault or Key
  Vault secret name), it lists the versions of the Key Vault secret it will
  write. That call reads no values, and a secret that doesn't exist yet is
  fine. It proves Lookout can reach the vault, get past its firewall and
  read it, but **not that it may write**: the first rotation proves that.
  Nor does it see a Key Vault secret that was deleted and not purged, which
  the vault lists as if it didn't exist: the first rotation reports that too.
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
- **Each rotation** waits about 12 minutes after it creates the client
  secret, so that Entra accepts it everywhere before anything reads it
  ([below](#reading-the-key-vault-secret-from-your-application)), then writes a
  new version of the Key Vault secret: the client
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
role on the vault, typically **Key Vault Secrets User**: see
[Reading the Key Vault secret from your application](#reading-the-key-vault-secret-from-your-application).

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
it, it says **"Lookout can't reach this vault. Check DNS and private endpoint
line-of-sight from Lookout to the vault, or whether the vault still exists"**:
a deleted vault's name no longer resolves. It never follows a redirect from a vault, and it calls only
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

## 5. Register the vault and share it

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../images/key-vaults-dark.webp">
  <img src="../images/key-vaults-light.webp" alt="The Key Vaults page: the Registered vaults, and how Lookout reaches each one.">
</picture>

Registering a vault says once how Lookout reaches it, and which Teams may
bind to it. Only Organization admins can, under **Administration › Key
Vaults**:

1. Grant the role (step 2) to the connection you're going to choose, and open
   the network path (steps 3 and 4).
2. **Register a vault**: a name people will recognize, its vault URI, the
   **Connection** Lookout reaches it with, and who it's **Shared with**: All
   Teams, or Selected Teams. Choose a [Key Vault connection](#key-vault-connections)
   of the Entra tenant the vault is in, or that Entra tenant's Entra
   connection. Lookout checks it can reach and read the vault with that
   connection before saving.

A vault URI is registered once in an Organization and never changes. A vault
can be registered at any time: Rotation bindings that already write to it are
left as they are, on the connection they have, until someone moves each one.
The vault's page lists them. To move one, edit it and choose the Registered
vault, which checks the vault, and rotates at once.

**Binding to it.** A Team owner's binding dialog lists the vaults shared with
the Team that claims the app registration, and, where the Organization
allows unregistered vaults, **Another vault…** for one that isn't
registered. Nobody chooses a connection there, or sees the
vault's. Sharing is checked for the Team, never for a person, and
Organization admins have no way round it: share the vault with the Team
first. Once a vault is registered, typing its URI means the Registered vault,
so a Team it isn't shared with can't bind to it that way either.

**Who sees it.** The members of the Team that claims an app registration, and
Organization admins, see which Registered vault its Rotation bindings write
to. Other Organization members see only the vault URI, and not why a rotation
failed, as that may name the vault: a Subscriber who is neither gets Rotation
failed without the reason, while the Team's extra addresses get it with. Nor
does a Team that claims the app registration later see it in the app
registration's Activity.

**Unsharing it** stops no Rotation binding. A binding that's already there
keeps rotating, and its other settings can change, but the Team can't create
another, or give one another Key Vault secret name. To stop a binding
writing there, move it to another vault, or release the app registration,
which deletes its bindings.

**Changing its connection** needs the new one to reach the vault first. Each
binding there then shows a warning until it next writes, since only a write
proves the new connection may write.

### A vault in another Entra tenant

A Registered vault is how an app registration in one Entra tenant gets its
client secret into a vault in another: for example, app registrations in the
Fabrikam tenant and a vault in the Contoso one.

1. Register both Entra tenants in Lookout, each with its own Entra connection
   ([entra-connection.md](entra-connection.md)). Fabrikam's needs its
   Microsoft Graph permissions, and no role on the vault.
2. Grant **Contoso's** Entra connection Key Vault Secrets Officer on the
   vault, or a Key Vault connection in the Contoso tenant, which then needn't
   be registered in Lookout.
3. Register the vault with that connection, and share it with the Team that
   claims the Fabrikam app registrations.
4. Bind a Fabrikam app registration's client secret to it. Lookout creates
   client secrets as Fabrikam's Entra connection, and writes them as
   Contoso's, or as the Key Vault connection.

An Entra tenant that can't hold a vault, such as an Azure AD B2C tenant,
needs this: its vault is in another Entra tenant, usually the one that holds
the Azure subscription. This page covers only the vault. Lookout syncs an
Azure AD B2C tenant's app registrations with a list sync, as
[Azure AD B2C tenants](entra-connection.md#azure-ad-b2c-tenants) says, which
also says what isn't confirmed yet, such as creating client secrets there.

## Key Vault connections

An Entra connection can create client secrets on app registrations. As a
vault's connection it can also write to the vault, so whoever holds its client
secret can do both. A **Key Vault connection** keeps them apart: an app
registration and client secret that Lookout uses only to reach vaults. With
one, the Entra connection needs no role on any vault. It's optional: an Entra
connection reaches vaults as it always has.

Organization admins add one under **Administration › Key Vaults ›
Connections**:

1. Create an app registration in the Entra tenant the vaults are in, with
   **Accounts in this organizational directory only** (single tenant). It
   needs no redirect URI, **no Microsoft Graph permission** and no admin
   consent: remove the `User.Read` that the Entra admin center adds.

   ```sh
   app_id=$(az ad app create --display-name "Lookout vault writer" \
     --sign-in-audience AzureADMyOrg --query appId -o tsv)
   az ad sp create --id "$app_id"
   ```

   Use one that nothing else does. A Team can't claim it while it's a
   connection's, and one a Team claims can't be added until it's released.
   It can't be an Entra connection's, which can reach vaults itself, or the
   Mail connection's.

2. Create a client secret on it, and copy its value.

   ```sh
   az ad app credential reset --id "$app_id" --append \
     --display-name "Lookout" --years 1 --query password -o tsv
   ```

3. **Add a Key Vault connection** in Lookout: a display name, the tenant ID,
   the client ID and the client secret's value. Lookout gets a Key Vault token
   with them before it saves, calling neither Microsoft Graph nor a vault,
   and encrypts the client secret. It never shows it again. The tenant ID and
   client ID can't change: to use another app registration, add another Key
   Vault connection, and give the vaults that one.
4. Grant it Key Vault Secrets Officer on **each** vault it's to reach
   ([step 2](#2-grant-key-vault-secrets-officer-on-the-vault-only)), and
   choose it as the vault's connection.

Adding one claims nothing. Its Entra tenant needn't be registered in Lookout,
and the connection can do only what the roles you grant it allow. Only
Organization admins see Key Vault connections; Teams never do.

**Test connection** gets a new Key Vault token, which Lookout's API then uses
in place of the one it held. Whether the connection has its
role on a vault, only **Test vault**, on the vault's page, finds out. Lookout
asks Entra for a token to check one connection at most once every 10 seconds,
to test it or to save a new client secret, and for all an Organization's,
adding one included, 10 at once and then one every 10 seconds. Each `api`
process counts on its own. Lookout also
[checks it on a schedule](#how-lookout-checks-vaults-and-connections).

### Its client secret's rotation

Lookout rotates a Key Vault connection's client secret itself
(self-rotation), through the Entra connection of the same Entra tenant, as it
does the Mail connection's. So the app registration still needs no Microsoft
Graph permission. For that, register its Entra tenant in the same
Organization, with an Entra connection that may write to the app
registration: one that's Tenant-wide, or Owned-only and an Entra owner of it:

```sh
sp=$(az ad sp show --id <entra-connection-client-id> --query id -o tsv)
az ad app owner add --id "$app_id" --owner-object-id "$sp"
```

Lookout finds out which of the app registration's client secrets you entered
by its hint, the first three characters Entra shows. Once its expiry is within
`Rotation` on the Defaults page, Lookout creates a new client secret
with the Organization default Lifetime, and switches to it only once Entra has
issued a Key Vault token for it. It calls no vault. The
vaults that use the connection carry on, with nothing to verify again, and a
rotation under way finishes with the old client secret, which stays valid
until it expires and is then removed. For an hour, Lookout also keeps the old
one, encrypted, and gets its tokens with that if Entra refuses the new one, as
it can now and again for about 10 minutes
([as for an Entra connection](entra-connection.md#3-make-the-connection-an-owner-of-its-own-app-registration)).
The connection's page (Key Vaults › Connections, then its name) shows its
self-rotation on its Connection tab, and turns it off and on.
Organization admins are emailed when it rotates, and if it keeps failing;
their version of the Organization digest lists a connection whose client
secret has expired or expires soon, can't be read, or whose self-rotation is
failing. Nobody else is told of any of it: members see only whether the app
registration is managed, which it is while self-rotation is on.

Whenever Lookout won't rotate, it emails Organization admins instead:

- If the Entra connection can't write to the app registration, or an
  Organization admin turns self-rotation off: Expiry warnings at the
  Organization default offsets. Turning it off mid-rotation removes the new
  client secret instead of switching to it.
- If several client secrets share the stored one's hint: Expiry warnings for
  the soonest of them to expire, saying Lookout can't tell which it is.
- If the Entra tenant isn't registered in the Organization, its Entra
  connection can't read the app registration, or no client secret matches: an
  "Expiry unknown" reminder every week, since Lookout can't see when the client
  secret expires, so can't warn before it does.

Then **replace it by hand, before it expires**. Create another client secret
on the app registration, enter it with **Edit…** on the connection's page, or
in its row's menu on the Connections tab, and
then delete the old one in Entra. The vaults that use the connection carry on,
and self-rotation starts afresh with the one you entered, even if it was in
the middle of one. Once a client secret has expired, the rotations of every
binding that uses the connection fail, saying so, and those bindings become
failing.

### Removing one

A Key Vault connection can't be removed while a Registered vault uses it, the
setting for unregistered vaults names it, or a Rotation binding recorded it.
Removing it changes nothing in Azure, and its client secrets there stay valid
until they expire: remove its role assignments, and its app registration,
there.

## Unregistered vaults

A Rotation binding can write to a vault that isn't registered, by its vault
URI alone, as every binding did before vaults could be registered. Organization
admins choose whether more may, under **Administration › Key Vaults**:

- **Registered vaults only.** A new binding, or one that moves, needs a
  Registered vault shared with the Team that claims its app registration.
  New Organizations start here. Typing a vault URI that isn't one is refused the
  same whether or not the vault is registered, and no vault is called.
- **Registered vaults, or any vault URI**, with the connection Lookout
  reaches an unregistered one with: the Entra connection of the app
  registration's own Entra tenant, or one connection, an Entra tenant's Entra
  connection or a Key Vault connection, for every app registration.
  Organizations from before this setting
  keep it, with each app registration's own.

With the second, any Team owner can bind to any vault that connection may
write to. One connection for every app registration widens that: whichever
Entra tenant an app registration is in, its client secret can be written to
any vault that connection may. Registering a vault, and sharing it with the
Teams that should use it, closes that for the vault: from then on, no other
Team can create a binding there, or move one to it. Only Organization admins
see which connection it is, on the Key Vaults page and in the audit log's
entries for a binding that's created or changed.

**Changing the setting changes no binding.** Each records the connection when
it's created on an unregistered vault, or moved to one, by its vault or its
Key Vault secret name, and keeps it until it moves again. So a binding keeps
rotating with the connection it has when the setting names another, or allows
only Registered vaults. Then its other settings can still change, but not its
Key Vault secret name, unless it moves to a Registered vault. An Entra tenant
can't be removed while the setting names its Entra connection, or a binding
of another Entra tenant's app registration records it; nor can a Key Vault
connection while the setting names it or any binding records it.

The page lists the unregistered vaults in use, with the connections that
reach them and the Teams whose bindings they are. **Register** registers one;
**Review**, once it's registered, shows the bindings that aren't on it yet.

## What each pre-check failure means

| Lookout says                                                               | Cause                                                                 | Fix                                                                                     |
| -------------------------------------------------------------------------- | --------------------------------------------------------------------- | --------------------------------------------------------------------------------------- |
| Lookout can't reach this vault. Check DNS and private endpoint line-of-sight, or whether the vault still exists | DNS, TCP or TLS failure, or the vault was deleted | Step 3; check the vault URI, and that the vault still exists |
| The vault firewall/public access blocks Lookout                            | 403 `ForbiddenByFirewall` or `ForbiddenByConnection`                  | Step 4                                                                                  |
| Grant Lookout's Entra connection Key Vault Secrets Officer on this vault, or Get, List and Set secret permissions | 403 from RBAC or the access policies | Step 2, then wait a few minutes                                                         |
| The connection Lookout reaches the Registered vault with lacks the permissions Lookout needs on it | 403 from RBAC or the access policies                                  | Step 2, for the connection on the vault's page, then wait a few minutes                 |
| This vault is not in the app registration's Entra tenant | 401 from an unregistered vault in another Entra tenant | Ask an Organization admin to register this vault with a connection from its own Entra tenant (step 5), and move the binding there. For a new binding, or one being moved, a vault in the app registration's own Entra tenant works too, if the Organization allows unregistered vaults |
| The vault is not in the Entra tenant of the connection an Organization admin chose for unregistered vaults | 401 from an unregistered vault in another Entra tenant than that connection's | Register the vault with a connection from its own Entra tenant (step 5), and bind to it there |
| The connection an Organization admin chose for unregistered vaults lacks the permissions Lookout needs on the vault | 403 from RBAC or the access policies | Step 2, for that connection, then wait a few minutes. A binding keeps the one that was chosen when it was created or last moved: the Key Vaults page lists what reaches each vault |
| The connection an Organization admin chose for unregistered vaults couldn't get a token for Key Vault, or Key Vault rejected it | The same as for an Entra connection, for that one | Test that connection: an Entra connection on the Entra tenants page, a Key Vault connection on its page under Key Vaults › Connections |
| {Organization} only allows Rotation bindings to be created on, or moved to, Registered vaults shared with the Team | The vault URI isn't a Registered vault's that's shared with the Team. Lookout doesn't say whether it's registered, and calls no vault | Register the vault and share it, or choose one that's shared |
| The Registered vault is not in the Entra tenant of the connection Lookout reaches it with | 401 from a vault in another Entra tenant               | Give the Registered vault a connection from its own Entra tenant                        |
| The Entra connection couldn't get a token for Key Vault, or Key Vault rejected it | The connection's client secret is wrong or expired, or was created minutes ago and Entra doesn't accept it everywhere yet, or another 401 from the vault | Test the Entra connection on the Entra tenants page. If its client secret is new, wait about 10 minutes first |
| The connection Lookout reaches the Registered vault with couldn't get a token for Key Vault, or Key Vault rejected it | The same, for the vault's connection | Test the vault on its page under Key Vaults, and its connection: an Entra connection on the Entra tenants page, a Key Vault connection on its page under Key Vaults › Connections, where a client secret that has expired is replaced |
| {Team} can't bind to this vault. Ask an Organization admin.                | It's a Registered vault that isn't shared with the Team, or has been removed. Lookout doesn't say which, and calls no vault | Share the vault with the Team under Key Vaults, or choose another |
| How Lookout reaches this vault changed while Lookout was checking it       | An Organization admin registered the vault, removed it, or changed the connection for unregistered vaults, during the check | Check the vault, and save again |
| Lookout no longer allows this vault's URI                                  | The Registered vault is under a DNS suffix no longer in `LOOKOUT_KEY_VAULT_EXTRA_SUFFIXES` | Restore the suffix, or choose another vault                              |
| This Key Vault secret holds the client secret of another app registration  | Its latest version is tagged with another `lookout-app-id`            | Choose another Key Vault secret name                                                    |
| This Key Vault secret's latest version has a lookout-app-id tag that isn't an application ID | Something other than Lookout set `lookout-app-id` to text that isn't a UUID | Choose another Key Vault secret name, or, once nothing else uses it, set the tag to this app registration's application ID |
| This Key Vault secret already exists, and Lookout didn't write it          | It exists with no Lookout tags                                        | Confirm it may be overwritten, or choose another name                                   |
| A deleted Key Vault secret with this name is waiting in soft-delete       | A secret of that name was deleted and not purged. The pre-check can't see it: the first rotation says so | Recover or purge it in the vault, or choose another Key Vault secret name               |
| This Key Vault secret has more than 500 versions                           | Lookout can't tell which version is the latest                        | Delete and purge the Key Vault secret, or choose another Key Vault secret name          |

## Reading the Key Vault secret from your application

This is for whoever owns the application whose client secret Lookout rotates.

- **Read the latest version** of the Key Vault secret, by name alone, and read
  it again often enough to see a new one well before the old client secret
  expires, or when a sign-in fails. The superseded client secret stays valid
  until it expires, so there's no moment when neither works. It never works
  after that, whatever its grace period: that's only how long Lookout leaves it
  listed in Entra before deleting it.
- **Lookout waits before it writes a new version.** Entra accepts a new client
  secret at some of its sign-in nodes minutes before others: on an app
  registration that's signing in, it has been seen to refuse one at random for
  up to about 10 minutes. Lookout writes it about 12 minutes after it creates it
  (`LOOKOUT_ROTATION_PROPAGATION_WAIT`), so by the time your application reads
  it, Entra should accept it. Microsoft documents no bound, so treat the wait as
  a margin, not a promise.
- **If Entra still refuses it** (`AADSTS7000215`, `invalid_client`) within
  minutes of a new version, try again after a minute, or fall back to the
  version before it, which still works until it expires.
- **Sometimes Lookout doesn't wait**: when the Key Vault secret has no version
  yet, when the current client secret is gone, has expired or is about to, or
  when a Team owner or Organization admin asks it not to, with **Write now** on
  a binding whose rotation is waiting, or the checkbox when they force a
  rotation. Expect some sign-ins to be refused for up to about 10 minutes then,
  and be ready to try again, or to fall back.
- **Don't force the cleanup of a superseded client secret within an hour of a
  rotation.** An application that hasn't read the new version yet, or that
  Entra refuses it to, still needs it.
- The `lookout-key-id` tag on a version is the key ID of the client secret it
  holds, as Entra shows it.

While a rotation waits, the binding's row on its app registration's page, and
its own page, say when it will write, and update themselves. The value is in
the Lookout worker's memory alone until then. If the worker stops meanwhile,
it removes the new client secret from Entra and starts again, and if someone
moves the binding, or its app registration is deleted in Entra, it removes it
and writes nothing.

## How Lookout checks vaults and connections

Lookout's worker makes the same tests by itself that **Test vault** and **Test
connection** do, so that one that stops working shows without anyone testing
it, and before a rotation needs it. Only Organization admins see it.

- **A Registered vault**: it lists the versions of a Key Vault secret,
  `lookout-connection-test`, that needn't exist, with the vault's connection. It
  reads no value and writes nothing, and needs no more than the role the vault
  already grants. Only a rotation proves Lookout may write.
- **A Key Vault connection**: it gets a new Key Vault token with the connection's
  current client secret, and calls no vault.

It checks no unregistered vault, and no Key Vault secret of a Rotation binding:
those show when a rotation fails. An Entra connection is checked by each sync.

| It's shown as | Which means | Lookout checks again |
| --- | --- | --- |
| **Healthy** | The last check, or test, passed | After 6 hours |
| **Check failed, retrying** | It failed for a reason that may pass: no answer, an unexpected one, a client secret saved less than 12 minutes ago that Entra refused, or one Lookout has just rotated to, which a connection is only ever shown as this for | After 10 minutes, or as soon as those 12 minutes are over |
| **Failing** | It failed for a reason that may pass, 10 minutes or more after it first did, however often it was tested in between; or for one that needs someone: no role, the firewall, another Entra tenant, or a client secret that's invalid, expired or unreadable | After an hour, so it's Healthy within the hour of being fixed, or at once if you press Test. A vault that got no token is checked within a minute of a client secret being saved for its connection |
| **Not checked yet** | It hasn't been tested as it is now, such as once its connection's client ID has changed | Within minutes |
| **Unknown** | It last passed more than 12 hours ago, so the worker may not be running | |

Entra can refuse a client secret that was just created, now and again, for about
9 minutes. Lookout saves one only if Entra takes it then, so if Lookout says that
Entra rejected one you just created, wait a few minutes and save it again. Once
it's saved, **Test connection** and **Test vault** still say at once when Entra
refuses it. But until 12 minutes after, that makes neither the connection nor
its vaults Failing, and vaults that were Failing for the one before are only
being tried again. One that's still refused then is wrong: it was mistyped, or
removed in Entra. An expired client secret, or anything else that needs someone,
is Failing at once, as ever.

A rotation that finds a vault working, or not, when its last check found
otherwise has it checked at once, and so does a connection that works again,
such as once its client secret is rotated, for the vaults that were failing
without it. Saving a client secret has the vaults that got no token with the one
before checked within a minute. Checks aren't in the audit log.

What's failing is on the Overview, for Organization admins, and in the Admin
version of the Organization digest, until it isn't. One cause is listed once: a
vault that fails only because its connection gets no token is listed as that
connection.

Organization admins are emailed too, once when a vault or a Key Vault connection
becomes **Failing** and once when it works again, however long that takes: never
for one that's only being tried again. The first says what's wrong, which
rotations it stops and what to do; the second, what to expect of rotations that
failed meanwhile. A vault that gets no Key Vault token is never emailed about:
a token is its connection's, so that's reported through its connection. A Key
Vault connection's email names its vaults, and so does an Entra connection's,
whose syncs failing, or Entra giving it no Key Vault token, are emailed as one
([Entra connection health](entra-connection.md#health-and-emails)). After an email that
something works again, the next one that it's failing waits for 24 hours, and
then for the hourly check, so about 25 at most: one that comes and goes sends a
pair a day.
A vault that refuses the token Lookout gets for it is emailed about on its own,
as is any other problem of a vault's own. These emails go out
through the Mail connection: if that's down too, **Email › Deliveries** has
them, with why they weren't sent. A rotation that fails is emailed as ever.

What to do about each is what the vault's page, or the connection's page, says;
the table [above](#what-each-pre-check-failure-means) has the causes. A vault
that was **deleted** is shown as one Lookout can't reach, as its name no longer
resolves: telling the two apart would take permissions Lookout doesn't ask for.
A vault that's recovered has lost its role assignments: grant the role again.

## When a rotation fails

If the Key Vault write fails during a rotation, Lookout removes the client
secret it just created from Entra, so no client secret whose value nobody
has is left behind, and tries again with backoff. If another rotation of the
binding took over meanwhile, it leaves the client secret, which that one may have
found in the vault and recorded as current.

A refusal (a 4xx answer such as 400, 401, 403, 409 or 429), or a request that
never reached the vault, means Key Vault didn't write it. Anything else, such
as a timeout, a broken connection or a 5xx, doesn't say: Key Vault may have
written it. Lookout then reads the tags of the Key Vault secret's versions,
never their values, for a few seconds, as a version just written may not be
listed at once:

- If the latest version's `lookout-key-id` tag names the new client secret, the
  write happened: the rotation succeeds, as if Key Vault had said so.
- If it names another, or the latest version is another app registration's,
  the client secret is removed and the rotation fails, as for a refusal. The
  error says that Key Vault didn't say whether it wrote it.
- If Lookout can't read the tags, it leaves the client secret in Entra and the
  rotation fails, saying so with its key ID. The next rotation records it as
  current, if the Key Vault secret's latest version has it and it's older
  than the rotation timeout and two minutes, or, as for a worker that stopped
  mid-rotation, tracks it as superseded, valid until it expires.

What's left: a write that Key Vault makes, or lists, only after those few
seconds has its client secret removed, so applications that read the Key Vault
secret are refused until the next rotation, which the job tries again with
backoff, replaces it. Key Vault can't be asked whether a write is still on its way.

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
what the interrupted one created the same way. If the `lookout-key-id` tag of
the Key Vault secret's latest version names it, it was written, so Lookout
records it as current, with no new client secret, and goes on to another only if
someone asked for a rotation since. Otherwise, its value may still reach the
vault, so it isn't removed: the next rotation that succeeds tracks it as
superseded, valid until it expires. (A worker that's told to stop, rather than
killed, removes it first if the rotation was in its propagation wait. A Key Vault
write that the stop cuts off leaves it pending, as here.)
Graph's reads can lag its writes by a few seconds, so a client
secret Graph created silently and didn't show yet can still be missed. It
then stays, unmanaged, until it expires.

After 5 failures in a row, at the first failure once the current client
secret expires within 3 days, or at once when the tag check refuses a
rotation, the binding is **failing**: its page shows
the Team and Organization admins the last error and what to fix, and Rotation
failed is emailed to the Team,
the binding's extra addresses and every Organization admin. A failing
binding is tried once an hour, a single attempt each time, or when someone
forces a rotation. The current client secret stays valid meanwhile. Once
it's fixed, force a rotation from the Rotation binding's page.

Releasing an app registration, or deleting its Team, is refused while one
of its bindings is rotating, since that would leave the new client secret
unmanaged: try again once the rotation is done. That can take several
minutes, as it waits for Entra; **Write now** on the binding ends the wait.
