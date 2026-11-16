# Serve all reads from a Postgres mirror of Entra, with no cache tier

The UI never causes Graph calls. A background worker keeps a Postgres mirror of each Entra tenant up to date: a delta sync every 60 seconds by default, a full sync nightly, and a per-app-registration refresh. The API reads only from Postgres. That way Graph traffic grows with the number of Entra tenants rather than the number of users, and Lookout's own data (claims, bindings, notes) lives alongside the mirrored data it refers to.

## Considered Options

- **Calling Graph live from the API**: rejected. Each browser session would add load, and thousands of app registrations would hit throttling.
- **A Redis cache in front of Postgres**: rejected. The dataset (thousands of app registrations, tens of thousands of client secrets) is small enough for indexed Postgres queries, and a second copy would need invalidating after every sync, claim and rotation. If a slow read turns up, add a summary table in Postgres.
- **Graph change notifications (webhooks)**: deferred. They need a publicly reachable endpoint, which private self-hosted clusters usually don't have.

The job queue (River) also runs on Postgres, so jobs commit in the same transaction as the state they change.

Delta queries of app registrations don't report changes to their Entra owners. So a delta sync reads the owners of only the app registrations the delta reports changed; every app registration's owners are read, in a few paged requests per Entra tenant, by each full sync, plus an owners refresh that a delta sync runs when 15 minutes have passed since the last one. An owner change on its own can therefore take up to 15 minutes to show. The per-app-registration refresh, and the ownership check when a Team claims one, read that app registration's owners live.

## Exception: checking an Entra connection

The API calls Graph in two bounded cases, both actions only an Organization admin can take, and neither ever reads app registrations:

- **Saving a connection.** Registering an Entra tenant, or changing its client ID or client secret, first proves the Organization admin controls that tenant. A tenant ID is public, so without this an admin could claim someone else's tenant, open sign-in to its users and lock out its real owner. A token alone isn't enough: any multi-tenant app gets a service principal, and so a token, in a tenant once a user there consents to it. So Lookout gets a token with the connection in that tenant, then reads its service principal and requires an admin-granted Microsoft Graph application role that reads app registrations (`Application.Read.All` or `Application.ReadWrite.All`), and that its app registration is homed in the tenant (`appOwnerOrganizationId`).
- **Test connection.** It requests a new token and reads the connection's granted permissions, so an admin can check a connection on demand. It runs at most once every 10 seconds per Entra tenant.

Both are a few requests per admin action, so Graph traffic still doesn't grow with the number of users.
