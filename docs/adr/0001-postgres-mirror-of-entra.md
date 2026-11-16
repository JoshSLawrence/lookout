# Serve all reads from a Postgres mirror of Entra, with no cache tier

The UI never causes Graph calls. A background worker keeps a Postgres mirror of each Entra tenant up to date: a delta sync every 60 seconds by default, a full sync nightly, and a per-app-registration refresh. The API reads only from Postgres. That way Graph traffic grows with the number of Entra tenants rather than the number of users, and Lookout's own data (claims, bindings, notes) lives alongside the mirrored data it refers to.

## Considered Options

- **Calling Graph live from the API**: rejected. Each browser session would add load, and thousands of app registrations would hit throttling.
- **A Redis cache in front of Postgres**: rejected. The dataset (thousands of app registrations, tens of thousands of client secrets) is small enough for indexed Postgres queries, and a second copy would need invalidating after every sync, claim and rotation. If a slow read turns up, add a summary table in Postgres.
- **Graph change notifications (webhooks)**: deferred. They need a publicly reachable endpoint, which private self-hosted clusters usually don't have.

The job queue (River) also runs on Postgres, so jobs commit in the same transaction as the state they change.
