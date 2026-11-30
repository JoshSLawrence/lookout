# lookout-scale: a throwaway demo at scale

Not for merging. A second, local Lookout stack in fake mode, filled with large,
fake data, to see how the web UI handles overflow, long lists and pagination.
Nothing reaches Entra, Key Vault or Microsoft Graph.

- Web: <http://localhost:18600>
- Compose project: `lookout-scale` (Postgres on `127.0.0.1:54600`, Mailpit UI on
  `127.0.0.1:18625`)
- The worker is off (`compose.scale.yaml`), so nothing syncs, rotates, cleans
  up or sends email: the seed stays as written. Actions in the UI still write
  to the database; any email they'd send waits in the job queue.

## Rebuild from scratch

From the repository root:

```sh
./scale-demo/reseed.sh
```

It removes the `lookout-scale` stack and its volume, builds and starts it,
makes the Organizations, Entra tenants, Key Vault connections and Mail
connection through the API as Avery (`bootstrap.sh`), then seeds the rest by
SQL (`seed.sql`). It takes about a minute once the images are built.

## Sign in

Open <http://localhost:18600>. The fake sign-in page lists identities; choose:

| Persona | Pick | What they are |
| --- | --- | --- |
| Organization admin | **Avery Operator** | Contoso admin and Platform operator; owns two Teams, member of two |
| Team owner | **Blake Member** | Plain Contoso member; owns Payments Platform (502 members, 420 app registrations, ~110 bindings) and Notifications Ops |
| Plain member | **Dana Invitee** | Plain member of three Teams; also in Fabrikam Partners, so she has an Organization switcher |

To switch persona, open <http://localhost:18600/api/v1/auth/login> and pick
another. Mallory and Casey are always rejected, as in normal fake mode.

## Tidy up

```sh
docker compose -p lookout-scale down -v
```

## Keeping it looking fresh

With the worker off, "Synced … ago" grows. To reset it:

```sh
docker exec lookout-scale-postgres-1 psql -U lookout -d lookout -c \
  "UPDATE entra_tenants SET last_sync_started_at = now() - interval '2 minutes', last_sync_finished_at = now() - interval '1 minute', last_sync_succeeded_at = now() - interval '1 minute'"
```
