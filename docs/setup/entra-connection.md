# Setting up an Entra connection

Lookout reaches each Entra tenant through an **Entra connection**: a
single-tenant app registration in that tenant, and a client secret for it
([ADR-0003](../adr/0003-per-tenant-connections.md)). An Organization admin
registers the Entra tenant and its connection in Lookout, and Lookout's
worker then keeps a copy of the tenant's app registrations, client secrets
and certificates in Postgres ([ADR-0001](../adr/0001-postgres-mirror-of-entra.md)).

This page covers creating the connection, choosing its write mode, making it
an owner of its own app registration, and registering it in Lookout. The
examples use the Azure CLI (`az`), signed in to the Entra tenant as someone
who can create app registrations and grant admin consent.

## 1. Create the app registration

Create a single-tenant app registration, its service principal (the
"enterprise app" that permissions are granted to) and a client secret:

```sh
az ad app create --display-name "Lookout Entra connection" --sign-in-audience AzureADMyOrg \
  --query appId -o tsv                      # prints the client ID
az ad sp create --id <client-id>
az ad app credential reset --id <client-id> --display-name "Lookout" --years 1 --append \
  --query password -o tsv                   # prints the client secret's value
```

Keep the client secret's value for step 4: Entra shows it only once. In the
Entra admin center the same steps are **App registrations → New
registration** (accounts in this organizational directory only), then
**Certificates & secrets → New client secret**.

## 2. Choose a write mode

Lookout never asks which write mode to use. It reads the Microsoft Graph
application permissions actually granted to the connection and shows the
result ([ADR-0005](../adr/0005-write-mode-detected-from-consent.md)):

| Write mode     | Application permissions                                   | Lookout can rotate client secrets on              |
| -------------- | --------------------------------------------------------- | ------------------------------------------------- |
| **Tenant-wide** | `Application.ReadWrite.All`                               | every app registration in the Entra tenant        |
| **Owned-only** | `Application.Read.All` and `Application.ReadWrite.OwnedBy` | only app registrations the connection is an Entra owner of |

**The trade-off.** Tenant-wide is simpler: every app registration a Team
claims can be rotated at once. But `Application.ReadWrite.All` lets whoever
holds the connection's client secret add credentials to *any* app
registration, including highly privileged ones, so a compromise of Lookout,
or a bug in it, reaches the whole tenant. Owned-only limits that to the app
registrations you've made the connection an owner of, at the cost of one
extra step per app registration: until the connection owns it, Lookout can
show it but won't let a Team create a rotation binding on it. Prefer
Owned-only unless that step is impractical for you.

Grant the permissions as **application** permissions, with admin consent:

```sh
# Tenant-wide: Application.ReadWrite.All
az ad app permission add --id <client-id> --api 00000003-0000-0000-c000-000000000000 \
  --api-permissions 1bfefb4e-e0b5-418b-a88f-73c46d2cc8e9=Role

# Or Owned-only: Application.Read.All and Application.ReadWrite.OwnedBy
az ad app permission add --id <client-id> --api 00000003-0000-0000-c000-000000000000 \
  --api-permissions 9a5d68dd-52b0-4cc2-bd40-abcf44ac3a30=Role 18a4783c-866b-4cc7-a460-3d5e5662c884=Role

az ad app permission admin-consent --id <client-id>
```

In the admin center: **API permissions → Add a permission → Microsoft Graph →
Application permissions**, then **Grant admin consent**.

A connection with only `Application.Read.All` works too: Lookout shows the
tenant's app registrations as **Read-only** and rotates nothing. Without
`Application.Read.All` (or `Application.ReadWrite.All`) Lookout can't read
every app registration, so it can't sync the tenant and says so.

**Optional:** grant `Policy.Read.ApplicationConfiguration` as well, so
Lookout can read the tenant's default app management policy. When the policy
sets a `passwordLifetime`, Lookout shows it with the Entra tenant, and the
client secrets Lookout creates must not outlive it. Lookout refuses a change
to the default Lifetime if it, or the longest Lifetime a Team or Rotation
binding may choose, is longer, and warns about saved Lifetimes the policy has
since tightened below. Without the permission, Lookout shows the limit as unknown
and can't check it. A tenant that doesn't offer the policy, as Graph may
answer for an Azure AD B2C tenant, shows it as not offered, which no
permission changes.

Permissions changes reach Lookout on its own: the worker checks the granted
permissions again every few minutes and on every full sync.

Lookout keeps each Microsoft Graph token until it expires, 60 to 90 minutes
after Entra issued it, and a token carries the permissions granted by then.
So when Graph refuses a request and the token is more than a minute old,
Lookout gets a new one and tries the request once more. **Permissions you grant
take effect without a restart**, as soon as Entra puts them in new tokens,
which can take a few minutes; until then, requests that need them fail as
before. **Permissions you remove** stay in the tokens Lookout already holds
until those expire, which Entra gives no way to change, but Lookout stops
using them as soon as the worker's next check, or **Test connection**, has
seen they're gone.

## 3. Make the connection an owner of its own app registration

Lookout rotates each connection's own client secret through that same
connection. In Owned-only mode that only works if the connection's service
principal is an Entra **owner of its own app registration**, so add it:

```sh
sp=$(az ad sp show --id <client-id> --query id -o tsv)
az ad app owner add --id <client-id> --owner-object-id "$sp"
```

Do the same for every other app registration you want Lookout to rotate in
Owned-only mode: `az ad app owner add --id <their client ID> --owner-object-id
"$sp"`. Lookout shows, for each app registration, whether the connection is
one of its owners. In Tenant-wide mode none of this is needed, but it does no
harm.

Lookout recognises the connection's own app registration by its client ID and
marks it with a badge. Teams can't claim it, and it can't be bound to a Key
Vault.

Self-rotation is on by default: Lookout matches the client secret you enter to
its password credential by its hint, the first three characters Entra shows,
and once it's within the Organization default rotation threshold, creates a
new one named `Lookout: self-rotation <date> · <attempt>`, where
`<attempt>` is 8 hex digits that name that one attempt, with the Organization default
Lifetime. It keeps the new value encrypted, and switches to it only once Entra
has issued a token for it, within two minutes; otherwise it removes it again,
keeps the old one, and tries again later. The old client
secret stays valid until it expires, and Lookout then removes it. The Entra
tenants page shows each connection's self-rotation and anything stopping it.

Even then, Entra can refuse a new client secret now and again for up to
about 10 minutes. So for an hour after a self-rotation, Lookout keeps the previous one,
encrypted, and gets its tokens with that if Entra refuses the new one
(`AADSTS7000215`): nothing fails, and nothing is shown.
`lookout_connection_secret_fallbacks_total` and the log count it. **Test
connection** tests the new one, so it can say that it's still being accepted
(`secret_propagating`) while the connection works: nothing needs saving. If
both are refused, the sync status says the same, and Lookout keeps trying. If
it's still shown after an hour, test the connection. Entering a client secret,
or turning self-rotation off, deletes the previous one at once.

Whenever Lookout won't rotate, it says so by email to Organization admins:

- **Turned off** by an Organization admin on its Entra tenant's page, or
  **blocked** because the connection may not write to its own app
  registration: Expiry warnings at the Organization default offsets. Turning
  it off mid-rotation removes the new client secret instead of switching to it.
- **Several client secrets share the stored one's hint:** Expiry warnings for
  the soonest of them to expire, saying Lookout can't tell which it is, and a
  one-off notice.
- **No client secret matches,** or Lookout can't read the app registration:
  an "Expiry unknown" reminder every week until it can.
- **Rotations keep failing,** or a rotation left a new client secret that
  Lookout can no longer remove: Self-rotation failed.

## 4. Register the Entra tenant in Lookout

As an Organization admin, open **Entra tenants → Register an Entra tenant**
and enter:

- **Tenant ID:** the directory ID on the tenant's Overview page.
- **Display name:** what Lookout calls the tenant.
- **Client ID** and **Client secret** from step 1.
- **Users may sign in:** whether people whose home Entra tenant this is may
  sign in to Lookout. They still need an Invitation to join an Organization.

Before saving, Lookout checks that you control the tenant, because a tenant
ID is public. It needs all of these, and otherwise saves nothing and says
what to fix:

- Entra issues a token for the connection in that tenant (the problems
  below say why it might not).
- A tenant admin has granted the connection a Microsoft Graph application
  permission that reads app registrations: `Application.Read.All` or
  `Application.ReadWrite.All`, as in step 2. Grant permissions before
  registering.
- The connection's app registration is homed in that tenant, as the
  single-tenant app registration from step 1 is. A multi-tenant app from
  another tenant is refused, even if someone here consented to it.

Changing the client ID or client secret later is checked the same way.

An Entra tenant can belong to only one Organization. Lookout stores the client
secret encrypted with the deployment's master key (`LOOKOUT_MASTER_KEY`) and
never shows it again: to change it, edit the Entra tenant and enter a new one.
When the master key is rotated, the worker reseals stored client secrets with
the new key as it starts; after that, the old key can be dropped.

Then choose **Test connection**, at most once every 10 seconds per tenant. It
gets a new token through the connection, which Lookout's API then uses in
place of the one it held, and reads its permissions, and either shows the
write mode or says what's wrong. For an Entra tenant with list syncs (see
[Sync](#sync)) it then tries a delta query too, and says what it found:

| Problem              | What to do                                                                         |
| -------------------- | ---------------------------------------------------------------------------------- |
| Invalid client secret | Enter the client secret's *value*, not its ID, for this client ID                 |
| Client secret expired | Create a new client secret and save it in Lookout                                  |
| Tenant not found     | Check the tenant ID                                                                |
| App not found        | Check the client ID, and that the app registration is in this tenant               |
| Consent missing      | Grant the permissions in step 2 as application permissions, with admin consent     |
| Unreachable          | Check that Lookout can reach `login.microsoftonline.com` and `graph.microsoft.com` |

For a tenant with list syncs, a test whose delta query Graph answers switches
the tenant back to delta queries. One Graph still refuses as unsupported
leaves it on list sync, and the test still passes. Any other failure of the
delta query fails the test, as any other read does.

## Sync

The worker syncs each Entra tenant with a Microsoft Graph delta query every
60 seconds (an Organization setting; 30 seconds at least), and runs a full
sync after 02:00 UTC each night, after a connection change, and whenever
Graph no longer accepts the last delta link. A full sync also notices app
registrations deleted in Entra that a delta query missed. An app registration
deleted in Entra stays in Lookout, marked deleted, and comes back if it's
restored. Lookout honours Graph's throttling (`Retry-After`).

An Entra tenant that has no delta queries, such as an Azure AD B2C tenant,
gets a **list sync** instead. When Graph refuses a delta query as
unsupported, the same sync reads every app registration, and so does each
sync after it, every **list sync interval**: 5 minutes to start with, an
Organization setting on the Defaults page from 5 minutes to an hour. The sync
interval neither limits it nor follows it. The audit log, and the Entra
tenant's Activity, say when Lookout switched, and the tenant's page says which
sync it gets and how often. To try a delta query again, test the connection,
which switches the tenant back to delta queries at once if Graph answers one,
and records that in the audit log; or save the connection, and the next sync
tries one. A list sync marks an app registration deleted only once reading it
on its own answers 404, and changes nothing if the list lacks the connection's
own app registration. A new app registration, or a client secret added in
Entra, can take up to the list sync interval to show, and
`lookout_entra_sync_lag_seconds` reads up to that many seconds (300 to start
with) for such a tenant, so an alert set tighter needs loosening.

Delta queries don't report changes to app registrations' Entra owners. So a
delta sync reads the owners of only the app registrations that changed, and
every app registration's owners are read on each full sync and every 15
minutes, in a few paged requests. **An owner change on its own can therefore
take up to 15 minutes to show in Lookout.** Refreshing a single app
registration, and the ownership check when a Team claims one, read its
owners live, so they never act on stale owners.

Delta queries can also miss a deleted client secret. So every 10 minutes the
worker reads each app registration that has a Rotation binding from Graph,
one request each and 8 at a time, and drops from Lookout's copy the client
secrets Entra no longer has. **A Broken binding is found, and its recipients
are told, within 10 minutes**, even when the delta query never reports the
deletion. This re-read adds no client secrets, which the next sync picks up,
and never takes from the refresh budgets that people's refreshes use.

The same run sweeps for orphaned client secrets: ones Lookout created but
no longer has the value of. Just before each `addPassword`, a rotation or a
connection's self-rotation records the attempt in Lookout's database, with
the display name it asks for, which ends with 8 hex digits naming that one
attempt, and resolves it once it tracks the client secret it created. A
client secret is orphaned only if it's the one client secret with the exact
display name of an attempt of this deployment that's more than an hour old
and never resolved, and Lookout doesn't track it. So a client secret another
deployment of Lookout, or another Organization, created is never one, nor is
one a released Rotation binding left behind. If several client secrets have
an attempt's display name, Lookout can't tell which it created, so it
deletes and reports none of them, and records that in the audit log. The
sweep reuses what the re-read read, and reads Graph only for the other app
registrations with such an attempt, one request each. Attempts are deleted a
week after the last of their kind. The Organization's Orphan handling, on
the Organization defaults page, decides whether Lookout deletes them from Entra (Delete, the default) or
leaves them and tells their Recipients once (Report only). Deleting one
needs the same write access as rotating.

Each Entra tenant shows when it last synced, when it last had a full sync,
and, if the last sync failed, why. The worker's `/metrics` export
`lookout_entra_sync_lag_seconds` (seconds since each tenant last synced),
`lookout_entra_syncs_total` (by outcome: `success`, `failure`, or `stopped`,
for a sync cut off as the worker stopped, which is no failure) and
`lookout_entra_sync_duration_seconds`, and
`lookout_graph_throttled_total` and `lookout_graph_throttle_wait_seconds_total`
for Graph throttling.

### Health and emails

An Entra connection is **Failing** (GLOSSARY: Health check) when its syncs keep
failing, when its Write mode is Insufficient, or, while vaults are reached with
it, Registered or unregistered, when Entra gives it no Key Vault token, which
its syncs don't need: Azure Key Vault's own enterprise application not enabled
in the tenant, for one. Then the Overview, and the Admin version of the
Organization digest, list it, and every Organization admin is emailed, once,
and once again when it works.

- A problem a person has to fix makes it failing at the first sync that finds
  it: Entra refusing or expiring its client secret, no such tenant or app
  registration, Microsoft Graph refusing its reads, or a client secret that
  Lookout can't decrypt.
- Write mode **Insufficient** (neither `Application.Read.All` nor
  `Application.ReadWrite.All` granted) makes it failing at the first check of
  its permissions that finds it, and it works again at the first that doesn't.
  Every full sync checks them, and a delta sync every few minutes; a sync that
  does stops if they're Insufficient. As a full sync is then always due, every
  sync stops within a day, so Lookout can't sync the tenant.
- What may pass, such as Entra or Microsoft Graph not answering, throttling, or a
  sync that runs out of time, makes it failing only once at least 3 syncs in a
  row have failed, over 10 minutes or more, with none passing between, however
  far apart they ran. One or two failed syncs never do. A sync stopped as the
  worker stops, as at a deploy, or by Write mode Insufficient, counts no
  failure: until its syncs are failing, it starts the run again, so they're
  failing once 3 syncs after it have failed over 10 minutes or more, and the
  time before it doesn't count; once they're failing, they stay failing until a
  sync passes. A downtime that stopped no sync, such as a deploy between syncs
  or a hard kill, records nothing, and its time counts. A worker restarted more
  often than every 10 minutes, each restart stopping a sync, never makes them
  failing: the Entra tenants page shows when the tenant last synced,
  and `lookout_entra_sync_lag_seconds` grows.
- A client secret saved less than 12 minutes ago, or one that a self-rotation
  switched to and Entra doesn't accept everywhere yet, makes nothing failing.
- Lookout checks its Key Vault token as it checks a Key Vault connection's: every
  6 hours, at once when a vault that's reached with it gets none, and hourly
  while that's failing.
- It works again once a sync passes, its permissions are enough and, while
  vaults are reached with it, a check of its Key Vault token after it was
  emailed as failing passes: that check is made as soon as a sync passes. A
  client secret saved meanwhile clears what was known of it, which isn't that it
  works: a sync with it, whose outcome is stored, and a check of its
  permissions, come first. Then its
  vaults that were failing for want of a token are checked at once, so one
  that's still failing for a reason of its own is emailed about within the
  minute. A vault never sends an email for getting no token: that's its
  connection's.
- Once no vault is reached with it, its Key Vault token no longer counts: if
  that's what it was failing for, the email says that it no longer needs one,
  rather than that it works again.
- After the email that it works again, the next that it's failing waits for 24
  hours: one that comes and goes sends a pair a day.

The email says what's wrong, what that stops (syncs, rotations, and the vaults
reached with it, when it gets no token at all), its Registered vaults and how
many Rotation bindings use it, and what to do. Its button opens the Entra tenants
page, or, when it's Key Vault that refuses it, the Key Vaults page.

Removing an Entra tenant deletes its connection and Lookout's copy of its app
registrations. It changes nothing in Entra.

## Azure AD B2C tenants

Lookout syncs an Azure AD B2C tenant with a list sync, which it finds by
itself at the first sync (see [Sync](#sync)): there's nothing to choose. Set
up its connection as for any Entra tenant, as Microsoft's guide to managing
Azure AD B2C with Microsoft Graph describes:

- Create the app registration in the B2C tenant, with **Accounts in this
  organizational directory only**, not one of the audiences for user flows.
- Grant it the Microsoft Graph **application** permissions of step 2, with
  admin consent. No other permission is needed.

What to expect:

- New app registrations, and client secrets added in Entra, show within the
  list sync interval, 5 minutes to start with, rather than the sync interval.
- Many B2C app registrations, those made for user flows, can hold two client
  secrets at most. A rotation adds the new client secret before it removes the
  old one, so it needs one free.
- Not confirmed yet in a real B2C tenant: creating and removing client secrets
  through Microsoft Graph with the connection, and the tenant's app
  management policy, which Lookout shows as not offered if Graph refuses to
  read it.
- Signing in to Lookout from a B2C tenant isn't supported: leave **Users may
  sign in** off.

## Fake mode

With `LOOKOUT_AZURE=fake`, an in-memory Graph stands in for Entra. It knows
four Entra tenants. The first three are the home tenants of the fake sign-in
page's people. Contoso Customers has no delta queries, as an Azure AD B2C
tenant hasn't, so Lookout gives it list syncs, and nobody signs in from it:

| Tenant            | Tenant ID                              | Client ID                              | Client secret                              | Write mode  | Sign-in approval |
| ----------------- | -------------------------------------- | -------------------------------------- | ------------------------------------------ | ----------- | ---------------- |
| Contoso           | `ec843c53-e1e9-48c9-92cf-65c23f43a754` | `5b0c1d2e-3f40-4a51-8b62-c7d8e9f0a1b2` | `fake-contoso-connection-secret`           | Tenant-wide | Sign-in approved |
| Fabrikam          | `2f6a9c1e-5b7d-4e3a-8c0f-9d1b2a3c4e5f` | `6c1d2e3f-4051-4b62-9c73-d8e9f0a1b2c3` | `fake-fabrikam-connection-secret`          | Owned-only  | Sign-in approved |
| Tailspin Toys     | `7c3e5a9d-2b4f-4d6e-a1c8-3f5b7d9e1a2c` | `7d2e3f40-5162-4c73-8d84-e9f0a1b2c3d4` | `fake-tailspin-connection-secret`          | Read-only   | Not yet approved |
| Contoso Customers | `4e8b2d6f-9a1c-4f3e-b7d5-0c2a6e8f1b3d` | `8e3f4051-6273-4d84-9e95-f0a1b2c3d4e5` | `fake-contoso-customers-connection-secret` | Tenant-wide | Not yet approved |

Any other tenant ID also works with one of these connections, as a copy of
that tenant whose connection is homed there, so several Organizations can
each register one. Registering
Contoso with "users may sign in" lets the fake sign-in page's Blake Member
sign in. The sign-in approval column is what each tenant's page shows for
the fake sign-in app registration; a connection shows Unknown only once it
loses `Application.Read.All`. Tests control the fake through
`azure.FakeGraph`: they add and remove app registrations and client secrets,
change owners, change a tenant's write mode, add service principals, and turn
a tenant's delta queries off or on (`SetDeltaUnsupported`).
