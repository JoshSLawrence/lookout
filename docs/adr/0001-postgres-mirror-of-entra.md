# Serve all reads from a Postgres mirror of Entra, with no cache tier

Browsing never causes Graph calls. A background worker keeps a Postgres mirror of each Entra tenant up to date: a delta sync every 60 seconds by default, and a full sync nightly. The API reads only from Postgres, except in the few bounded cases listed below. That way Graph traffic grows with the number of Entra tenants rather than the number of users, and Lookout's own data (claims, bindings, notes) lives alongside the mirrored data it refers to.

## Considered Options

- **Calling Graph live from the API**: rejected. Each browser session would add load, and thousands of app registrations would hit throttling.
- **A Redis cache in front of Postgres**: rejected. The dataset (thousands of app registrations, tens of thousands of client secrets) is small enough for indexed Postgres queries, and a second copy would need invalidating after every sync, claim and rotation. If a slow read turns up, add a summary table in Postgres.
- **Graph change notifications (webhooks)**: deferred. They need a publicly reachable endpoint, which private self-hosted clusters usually don't have.

The job queue (River) also runs on Postgres, so jobs commit in the same transaction as the state they change.

Delta queries of app registrations don't report changes to their Entra owners. So a delta sync reads the owners of only the app registrations the delta reports changed; every app registration's owners are read, in a few paged requests per Entra tenant, by each full sync, plus an owners refresh that a delta sync runs when 15 minutes have passed since the last one. An owner change on its own can therefore take up to 15 minutes to show. The per-app-registration refresh, and the ownership check when a Team claims one, read that app registration's owners live.

Delta queries can also miss a deleted client secret, which would leave a Broken binding unnoticed until the nightly full sync. So every cleanup run, every 10 minutes, the worker re-reads each app registration that has a Rotation binding: one request each, 8 at a time, as a sync reads. It only drops from the mirror the client secrets Entra no longer has, then reconciles the bindings as a sync does. An app registration Graph can't find is left to sync, which delta queries tell of a deletion, so a passing 404 never pauses its bindings. It writes only while no sync of the Entra tenant is running, so a sync that read Entra before it can't write back what it dropped. The same run sweeps for orphaned client secrets: the one client secret with the exact display name of an addPassword attempt of this deployment, recorded in Postgres just before the call and named after it, that never resolved, if Lookout doesn't track it. It uses what the re-read just read, and reads Graph again only for the other app registrations with such an attempt, such as a connection's own, one request each. This traffic grows with the number of app registrations that have a Rotation binding, not with the number of people browsing.

Some Entra tenants have no delta queries: Azure AD B2C tenants refuse them. When Graph refuses a delta query as unsupported (`Request_UnsupportedQuery`), Lookout records it on the Entra tenant, and in its audit log, and syncs it with a **list sync** instead, from that same sync on: every 5 minutes, whatever the Organization's sync interval, it reads every app registration in a few paged requests. It is detected and never set, and saving the connection makes Lookout try a delta query again. A list is not a snapshot, so an app registration it lacks is marked deleted only once a direct read answers 404, a list without the connection's own app registration is discarded, and a client secret first mirrored under 10 minutes ago is never dropped. No sync of any kind drops a client secret first mirrored after it began reading Entra, as a rotation's new one is. Graph traffic still grows with the number of Entra tenants, not of people browsing.

Considered for list sync: reading the tenant type (`organization.tenantType`): rejected, as it needs `Organization.Read.All` for something the refusal already says. Letting the Organization admin choose: rejected, as they can't know, and a wrong choice fails or wastes work quietly.

## Exceptions: when the API calls Graph

The API calls Graph in four bounded cases. Two check an Entra connection; they're actions only an Organization admin can take, and neither reads app registrations:

- **Saving a connection.** Registering an Entra tenant, or changing its client ID or client secret, first proves the Organization admin controls that tenant. A tenant ID is public, so without this an admin could claim someone else's tenant, open sign-in to its users and lock out its real owner. A token alone isn't enough: any multi-tenant app gets a service principal, and so a token, in a tenant once a user there consents to it. So Lookout gets a token with the connection in that tenant, then reads its service principal and requires an admin-granted Microsoft Graph application role that reads app registrations (`Application.Read.All` or `Application.ReadWrite.All`), and that its app registration is homed in the tenant (`appOwnerOrganizationId`).
- **Test connection.** It requests a new token and reads the connection's granted permissions, so an admin can check a connection on demand. It runs at most once every 10 seconds per Entra tenant.

The other two read one app registration live, when someone asks for it:

- **Refresh.** Any Organization member can refresh one app registration: the API reads it, its client secrets, certificates and Entra owners from Graph, and writes them to the mirror at once. Postgres enforces three budgets with atomic conditional updates, so they hold across API replicas: once every 10 seconds per app registration, 30 refreshes a minute per Entra tenant, and 10 a minute per Account. Over any of them, the API answers 429 with `Retry-After`.
- **The ownership check when claiming.** Claiming an app registration reads its Entra owners live (`RefreshAppOwners`), because a mirrored owner can be up to 15 minutes old (ADR-0004). It's one request per claim attempt, and claims are Team owner actions.

Each case is a few requests per person's action, capped per Entra tenant where any member can trigger it, so Graph traffic still doesn't grow with the number of people browsing.
