# App registrations

The **App registrations** page lists every app registration in the Organization's
Entra tenants, to every member of the Organization.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../images/app-registrations-dark.webp">
  <img src="../images/app-registrations-light.webp" alt="The App registrations page: a searchable, filterable table with each one's Team, client secrets and next expiry.">
</picture>

Search, filter and sort it to find, say, those with an unmanaged client secret
that expires within 30 days. The filters are in the page's address, so you can
share a filtered list. **Subscribe to this filter** starts a
[Subscription](notifications.md#subscriptions) from the filters that one can
follow, and says which it can't.

The **Overview** counts what needs attention, and each count opens the list
behind it.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../images/overview-dark.webp">
  <img src="../images/overview-light.webp" alt="The Overview, with counts of expired and expiring client secrets, Rotation bindings that need attention and orphaned client secrets.">
</picture>

## Where the list comes from

Lookout keeps a copy of each Entra tenant's app registrations, client secrets and
certificates in its own database. The copy never holds a client secret's value,
as Entra doesn't show it. Lookout asks Entra for changes every 60 seconds by default, and
reads everything again each night
([ADR-0001](../adr/0001-postgres-mirror-of-entra.md)). Azure AD B2C tenants
[sync differently](../setup/entra-connection.md#azure-ad-b2c-tenants).

Any member can refresh one app registration from its page, once every 10 seconds.
One that's deleted in Entra is marked as deleted, and leaves the list 30 days
later.

To add an Entra tenant, an Organization admin follows
[Setting up an Entra connection](../setup/entra-connection.md).

## An app registration's page

It shows the app registration's Rotation bindings, client secrets, certificates,
details such as its Entra owners, and Activity. **Notes** are shared text that
Lookout stores and never writes to Entra. Lookout shows when certificates expire,
but never changes them.

## Claiming

To **claim** an app registration is to make a Team responsible for it. It belongs
to that Team alone until it's released or transferred.

- **A Team owner** claims it at once if they're one of its owners in Entra.
  Otherwise, **Request** sends a Claim request for an Organization admin to
  approve or deny ([ADR-0004](../adr/0004-claims-require-entra-ownership.md)).
- **An Organization admin** can claim it for any Team.

The **Requests** page lists the requests you can decide, those you sent and those
already decided.

**Releasing** it ends the claim, deletes its Rotation bindings and ends its
exemptions. Nothing
changes in Entra or Key Vault: the client secrets they managed stay, unmanaged.

## Transferring

**Transfer** moves an app registration to another Team, with its Rotation
bindings, exemptions and Notes, and its bindings keep their schedules. If you're a
Team owner of both Teams, or an Organization admin, it happens at once. Otherwise
the other Team's Team owners, or an Organization admin, accept or decline your
Transfer request.

## Managed or not

| Management | What it means |
| --- | --- |
| **Managed** | A Team has claimed it, it has no unmanaged client secret that still works, and it isn't Exempt |
| **Partially managed** | A Team has claimed it, but at least one client secret that still works has no Rotation binding and no exemption |
| **Exempt** | A Team has claimed it, and decided that Lookout manages nothing on it |
| **Unmanaged** | No Team has claimed it |

The app registrations of Lookout's own connections are Managed while their
[self-rotation](rotation-bindings.md#lookouts-own-connections) is on, and can't be
claimed.

An **exemption** records, with a reason, that Lookout won't manage a client
secret, or any on an app registration that has no Rotation binding. Lookout still
warns before an exempt client secret expires, unless the exemption turns that off.

An **Expired client secret** that nothing manages can be cleaned up from Lookout
once a Team has claimed its app registration: by a Team owner or an Organization
admin, where the Entra tenant's write mode allows, and on many app registrations
at once. Exempt ones are left alone, as is any that expired less than 5 minutes ago.

Next: [rotate its client secrets](rotation-bindings.md).
