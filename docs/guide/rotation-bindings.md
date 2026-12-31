# Rotation bindings

A **Rotation binding** keeps a Key Vault secret supplied with a working client
secret for an app registration. Lookout creates each new client secret in Entra,
writes its value to the vault, and deletes the old one once it has expired.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../images/rotation-binding-dark.webp">
  <img src="../images/rotation-binding-light.webp" alt="A Rotation binding's page: its schedule on a timeline, its client secrets and its details.">
</picture>

## Before you start

- A Team has [claimed](app-registrations.md#claiming) the app registration, and
  you're one of its Team owners, or an Organization admin.
- The Entra connection may write to it: the **Write access** column of the App
  registrations page says Yes
  ([write modes](../setup/entra-connection.md#2-choose-a-write-mode)).
- There's a vault to write to. An Organization admin
  [registers it](../setup/key-vault.md) once, and shares it with your Team. A new
  Organization allows only these **Registered vaults**, but it can
  [allow others](../setup/key-vault.md#unregistered-vaults).

## Create one

On the app registration's page, choose **Create a Rotation binding**, then:

1. **The client secret.** Start from an existing one, which the new one
   supersedes, or from a new one, which leaves the others as they are.
2. **The Key Vault and the Key Vault secret's name.** Lookout checks it can reach
   the vault before saving. It refuses a Key Vault secret tagged as another app
   registration's, and asks you to confirm overwriting one with no such tag. Check
   what uses it before you do: Lookout can't tell.
3. **The schedule**, which starts from the defaults.

Lookout then rotates at once
([ADR-0006](../adr/0006-rotate-on-binding-creation.md)). If the vault already
holds the client secret's value, tick **This vault already holds its value**, and
Lookout keeps it as the current one and writes nothing yet.

## The Rotation schedule

Five values, in days, say what happens in a client secret's life:

| Value | What it sets | At first |
| --- | --- | --- |
| **Lifetime** | How long a new client secret lasts, from 7 to 730 days | 180 |
| **Heads-up email** | How long before expiry Lookout says a rotation is coming | 40 |
| **Rotation** | How long before expiry Lookout creates the next client secret | 30 |
| **Deletion warning email** | How long before expiry Lookout says the superseded one is about to be deleted | 15 |
| **Grace period** | How long after expiry it stays listed in Entra before it's deleted, up to 7 days | 0 |

From a rotation until the superseded client secret expires, **both work**. With the
values above, applications have 30 days to pick up the new one. After it expires,
the old one never works, whatever the grace period.

### Defaults and Locks

A new binding starts with its **Team default** for each value, or the
**Organization default** where the Team sets none. Changing a default never
changes a binding that exists
([ADR-0015](../adr/0015-team-defaults-are-inherited.md),
[ADR-0016](../adr/0016-bindings-keep-their-rotation-schedule.md)).

- **Lock** a default, and new bindings must use it, and so must an existing one
  whose value is edited. The Organization's Locks hold for its Teams too.
- The Organization sets the **longest Lifetime** a Team or binding may choose.
- To move existing bindings to the current defaults, an Organization admin opens
  **Defaults**, chooses **Review them**, and updates as many as they like at once.
  A Team owner does the same for their Team, from the Team's **Defaults** tab.
- A Team can also have a default Key Vault, where its new bindings start.

## What a rotation does

1. Lookout has Microsoft Graph create a new client secret. Its value is only ever
   in the worker's memory
   ([ADR-0002](../adr/0002-client-secret-values-only-in-memory.md)).
2. If the Key Vault secret has a version already, it waits about 12 minutes, as
   Entra takes a while to accept a new client secret everywhere. **Write now**
   skips the wait, and Lookout skips it itself if the current client secret is
   gone, has expired or is about to.
3. It writes the value to the Key Vault secret, expiring with the client secret and
   tagged with the app, tenant and key IDs.
4. The previous client secret is superseded: it works until it expires, and is
   deleted after its grace period.

**Force rotation**, on the binding's page, does this at any time.

If the Key Vault write fails, Lookout removes the new client secret from Entra and
tries again. [When a rotation fails](../setup/key-vault.md#when-a-rotation-fails)
has the details, and the exceptions.

> **Own the application?** Always read the *latest* version of the Key Vault
> secret, and read it again when a sign-in fails.
> [More on that](../setup/key-vault.md#reading-the-key-vault-secret-from-your-application).

## When something's wrong

| State | What it means | What to do |
| --- | --- | --- |
| **Failing** | Five rotations failed in a row, one failed within 3 days of the current client secret's expiry, or something else wrote the Key Vault secret. The current client secret, if there is one, works until it expires, and Lookout keeps trying | Check when it expires, as applications can't sign in after that. Fix what the binding's page says is wrong, then force a rotation |
| **Broken** | The current client secret no longer exists in Entra: something outside Lookout removed it | Repair it from the binding's page |
| **Paused** | The app registration was deleted in Entra | Restore it in Entra within 30 days of its deletion, and the binding resumes. After that, Lookout drops the binding |

An **orphaned client secret** is one Lookout created but no longer has the value
of. Lookout deletes it, or only reports it, as the Organization's **Orphan
handling** says.

## Deleting a binding

Nothing changes in Entra or Key Vault. The Key Vault secret keeps its value, but
the binding's client secrets become unmanaged, so Lookout no longer rotates them.

## Lookout's own connections

Lookout also rotates the client secrets of its own Entra, Mail and Key Vault
connections. This **self-rotation** is on unless an Organization admin turns it
off. The new value goes into Lookout's own encrypted store, not a Key Vault.

It works only where Lookout may write to the connection's own app registration:
that app registration's Entra tenant must be registered in the same Organization,
with a [write mode](../setup/entra-connection.md#2-choose-a-write-mode) that allows
it. With Owned-only, the Entra connection must also
[be one of its owners](../setup/entra-connection.md#3-make-the-connection-an-owner-of-its-own-app-registration).
The connection's page says what's stopping it. Until that's fixed, replace the
client secret yourself before it expires.
