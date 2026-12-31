# Self-hosting Lookout

This guide takes you from nothing to a Lookout deployment that rotates its
first client secret into Key Vault. It covers what runs, every setting, the
Entra and Exchange setup, running on Docker Compose or Kubernetes, and
looking after the deployment afterwards.

The examples use placeholders: `contoso` for your organization,
`lookout.contoso.example` for the address people open Lookout on, and
`00000000-0000-0000-0000-000000000000` for tenant, client and object IDs.
Replace them with your own.

- [Architecture](#architecture)
- [Configuration reference](#configuration-reference)
- [Database roles](#database-roles)
- [Setting up from scratch](#setting-up-from-scratch)
  1. [Create the sign-in app registration](#1-create-the-sign-in-app-registration)
  2. [Generate the master key](#2-generate-the-master-key)
  3. [Name the first Platform operator](#3-name-the-first-platform-operator)
  4. [Start Lookout](#4-start-lookout)
  5. [Create the first Organization](#5-create-the-first-organization)
  6. [Register an Entra tenant](#6-register-an-entra-tenant)
  7. [Set up the Mail connection](#7-set-up-the-mail-connection)
  8. [Prepare a Key Vault](#8-prepare-a-key-vault)
  9. [Rotate your first client secret](#9-rotate-your-first-client-secret)
- [Running with Docker Compose](#running-with-docker-compose)
- [Running on Kubernetes](#running-on-kubernetes)
- [Rotating the sign-in client secret](#rotating-the-sign-in-client-secret)
- [Rotating the master key](#rotating-the-master-key)
- [Stopping and restarting](#stopping-and-restarting)
- [Upgrading](#upgrading)
- [Backups](#backups)
- [Troubleshooting](#troubleshooting)

## Architecture

Lookout ships as two images. `lookout-server` holds one Go binary that runs
as one of three commands, chosen by the container's argument. `lookout-web`
is nginx serving the React app.

| Container | Image and command                | What it does                                                                                                                                                                         | Port                               |
| --------- | -------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ---------------------------------- |
| `migrate` | `lookout-server` `migrate`       | Applies database migrations, then exits. Nothing else changes the schema, so it must finish before `api` and `worker` start. It alone connects as the [owner role](#database-roles). | none                               |
| `api`     | `lookout-server` `api`           | Serves the HTTP API under `/api/`, signs people in, and queues background jobs. Stateless: sessions live in Postgres, so you can run several.                                          | `8081`                             |
| `worker`  | `lookout-server` `worker`        | Runs the background jobs: Entra sync, rotations, self-rotation, cleanup, notification events and email, and digests. You can run several; they share the work through Postgres.       | `8082` (health and metrics only)   |
| `web`     | `lookout-web`                    | Serves the static web app and proxies `/api/` to `api`, so the browser sees a single origin. It serves plain HTTP: put TLS termination in front of it.                               | `8080`                             |
| Postgres  | `postgres:17`, or a managed one  | Holds everything Lookout knows, and the job queue ([River](https://riverqueue.com/)). No other datastore is needed.                                                                  | `5432`                             |

```mermaid
flowchart LR
    browser([Browser]) -->|HTTPS| tls[TLS proxy or ingress]
    tls -->|HTTP| web["web (nginx, :8080)"]
    web -->|/api/| api["api (:8081)"]
    api --> pg[(Postgres)]
    worker["worker (:8082)"] --> pg
    migrate["migrate (runs once)"] --> pg
    api --> azure["Entra, Microsoft Graph, Key Vault"]
    worker --> azure
```

Both `api` and `worker` call out to `login.microsoftonline.com`,
`graph.microsoft.com` and each Key Vault (`https://<name>.vault.azure.net`)
over HTTPS. Nothing calls in to Lookout except browsers. Lookout keeps these
connections open, checks each one every 15 seconds, and replaces one that
stops answering within about 30 seconds.

Each server process serves `GET /healthz` (the process is up), `GET /readyz`
(it can query Postgres, and isn't stopping: see
[Stopping and restarting](#stopping-and-restarting)) and Prometheus
`GET /metrics` on its listen address.
The `web` container proxies only `/api/`, so none of these is reachable
through it.

Lookout's features, briefly: it mirrors each registered Entra tenant's app
registrations into Postgres, lets Teams claim them, rotates their client
secrets into Key Vault through Rotation bindings, rotates its own connections'
client secrets (self-rotation), emails Teams and Subscribers about expiring,
rotated and failing client secrets, and Organization admins about vaults and Key
Vault connections that fail and work again, and sends Team and Organization
digests.
The [README](../README.md) describes each in more detail, and
[`GLOSSARY.md`](../GLOSSARY.md) defines the terms.

## Configuration reference

The server reads only environment variables. Every command checks its
settings as it starts and, if any is wrong, exits listing every problem and
how to fix it, so a misconfigured deployment fails at once rather than later.

`LOOKOUT_AZURE` decides most defaults. `real`, the default, talks to Entra,
Microsoft Graph and Key Vault. `fake` swaps them, and sign-in and mail, for
seeded in-memory fakes for development: anyone can sign in, and nothing
reaches Azure. Never run a real deployment in fake mode; Lookout logs a
loud warning at start-up when it's on. `api` and `worker` also refuse to
start in fake mode when `LOOKOUT_PUBLIC_BASE_URL` is anything but
`localhost` or a loopback address, since anyone who reaches the fake
sign-in page can sign in as the seeded Platform operator. Only for a
throwaway demo with no real data, set `LOOKOUT_ALLOW_FAKE_ON_PUBLIC_HOST`
to `true` to run it there anyway. The check only reads
`LOOKOUT_PUBLIC_BASE_URL`: it catches a misconfiguration, but it can't see
how the stack is actually reached. A fake-mode stack left at
`http://localhost:8080` behind a reverse proxy or a tunnel is still open
to anyone who reaches it, so never put one behind either, and never expose
`/api/v1/auth/fake/*` anywhere else.

### Server settings

"Commands" says which of `api`, `worker` and `migrate` use a setting. Every
command checks `LOOKOUT_AZURE`, `LOOKOUT_LOG_LEVEL`, both listen addresses,
`LOOKOUT_KEY_VAULT_EXTRA_SUFFIXES`, `LOOKOUT_ROTATION_PROPAGATION_WAIT` and
`LOOKOUT_PROJECT_LINKS`, even one it doesn't use, and ignores
the settings it doesn't check. `migrate` reads `LOOKOUT_MIGRATE_DATABASE_URL`
and never `LOOKOUT_DATABASE_URL`; `api` and `worker` the other way round.

| Variable                           | Commands               | Required                                         | Default                                              | `_FILE` | Purpose |
| ---------------------------------- | ---------------------- | ------------------------------------------------ | ---------------------------------------------------- | ------- | ------- |
| `LOOKOUT_DATABASE_URL`             | `api`, `worker`        | Yes, this or its `_FILE`                         | none                                                 | Yes: `LOOKOUT_DATABASE_URL_FILE` | Postgres connection string of the [app role](#database-roles), `postgres://lookout_app:password@host:5432/lookout?sslmode=verify-full`. `api` and `worker` refuse to start if the role could change the schema or the audit log. See also [Database password from a file](#database-password-from-a-file). |
| `LOOKOUT_MIGRATE_DATABASE_URL`     | `migrate`              | Yes, this or its `_FILE`                         | none                                                 | Yes: `LOOKOUT_MIGRATE_DATABASE_URL_FILE` | Postgres connection string of the [owner role](#database-roles), which owns the schema, `postgres://lookout_owner:password@host:5432/lookout?sslmode=verify-full`. Give it to `migrate` alone. |
| `LOOKOUT_DATABASE_APP_ROLE`        | `migrate`              | No                                               | `lookout_app`                                        | No      | The name of the app role, which `migrate` grants `api`'s and `worker`'s privileges to. |
| `LOOKOUT_AZURE`                    | all                    | No                                               | `real`                                               | No      | `real` or `fake`, as above. |
| `LOOKOUT_LOG_LEVEL`                | all                    | No                                               | `info`                                               | No      | `debug`, `info`, `warn` or `error`. Logs are JSON on stdout, with secrets redacted. |
| `LOOKOUT_API_LISTEN_ADDR`          | `api`                  | No                                               | `:8081`                                              | No      | The `host:port` the API, its health checks and its metrics listen on. |
| `LOOKOUT_WORKER_LISTEN_ADDR`       | `worker`               | No                                               | `:8082`                                              | No      | The `host:port` the worker's health checks and metrics listen on. |
| `LOOKOUT_KEY_VAULT_EXTRA_SUFFIXES` | `api`, `worker`        | No                                               | none                                                 | No      | Comma-separated Key Vault DNS suffixes, besides `vault.azure.net`, that Rotation bindings may use, for sovereign clouds, such as `vault.azure.cn,vault.usgovcloudapi.net`. Lookout calls no other Key Vault hosts. |
| `LOOKOUT_ROTATION_PROPAGATION_WAIT` | `api`, `worker`       | No                                               | `12m`; `30s` in fake mode                            | No      | How long a rotation of a Rotation binding holds a new client secret's value in the worker's memory before it writes it to Key Vault, so that Entra accepts it everywhere by the time an application reads it: a duration from `0`, which turns the wait off, to `30m`. See [Rotations and the propagation wait](#rotations-and-the-propagation-wait). Set the same for both. |
| `LOOKOUT_PUBLIC_BASE_URL`          | `api`, `worker`        | `api`, in real mode                              | none; `http://localhost:8080` in fake mode           | No      | The URL people open Lookout on, with no path, such as `https://lookout.contoso.example`. It must be `https`, except for `localhost`, because Lookout's cookies are Secure. `api` builds the sign-in redirect URI from it, and sign-in only works there: opened at any other address, the web app moves to this URL. `worker` uses it, if set, to link its emails back to Lookout: set it for both. |
| `LOOKOUT_SIGNIN_CLIENT_ID`         | `api`, `worker`        | `api`, in real mode                              | none; a fake ID in fake mode                         | No      | The client ID (a GUID) of the [sign-in app registration](#1-create-the-sign-in-app-registration). `worker` uses it, if set, to check which Entra tenants have [approved Lookout's sign-in](#sign-in-from-other-entra-tenants): set it for both. |
| `LOOKOUT_SIGNIN_CLIENT_SECRET`     | `api`                  | In real mode, this or its `_FILE`                | none; unused in fake mode                            | Yes: `LOOKOUT_SIGNIN_CLIENT_SECRET_FILE` | A client secret of the sign-in app registration. Prefer the `_FILE` variant. |
| `LOOKOUT_PLATFORM_OPERATORS`       | `api`                  | No, but without one nobody can create an Organization | none; the fake sign-in page's seeded Platform operator in fake mode | No | Comma-separated `<tenant ID>:<object ID>` pairs: each [Platform operator](#3-name-the-first-platform-operator)'s home Entra tenant ID and object ID. |
| `LOOKOUT_TRUSTED_PROXIES`          | `api`                  | No                                               | none; the Compose network's subnet in Compose        | No      | Comma-separated CIDRs, such as `172.16.123.0/24`, of the proxies in front of `api`: the `web` container's nginx, and any reverse proxy in front of `web`. `api` takes a request's client IP from `X-Forwarded-For` only when the request comes from one of them; see [Client IPs](#client-ips). |
| `LOOKOUT_MASTER_KEY`               | `api`, `worker`        | In real mode, this or its `_FILE`                | none; a well-known key in fake mode                  | Yes: `LOOKOUT_MASTER_KEY_FILE` | The key that encrypts connection client secrets (of Entra connections, Mail connections and Key Vault connections) in Postgres with AES-256-GCM: a base64-encoded 32-byte key, or a [keyring](#rotating-the-master-key) of versioned keys. `api` and `worker` need the same value. Prefer the `_FILE` variant. |
| `LOOKOUT_FAKE_MAIL_SMTP_ADDR`      | `api`, `worker`        | No; fake mode only                               | `localhost:1025` (`mailpit:1025` in Compose)         | No      | The SMTP server, normally Mailpit, that fake mode delivers notification email to instead of Graph. Real mode ignores it: each Organization's Mail connection sends through Graph. |
| `LOOKOUT_ALLOW_FAKE_ON_PUBLIC_HOST` | `api`, `worker`       | No; fake mode only                               | `false`                                              | No      | `true` lets fake mode run with a `LOOKOUT_PUBLIC_BASE_URL` other than `localhost` or a loopback address, where anyone who reaches it can sign in. Only for a throwaway demo with no real data. |
| `LOOKOUT_PROJECT_LINKS`            | `api`                  | No                                               | `true`                                               | No      | `false` hides the web app's links to the Lookout project: the Help menu's Documentation, Source code on GitHub, Report a bug and Report a security issue, and the sign-in page's Source code and Report a bug. The Help menu stays, with only the running version in it, which signed-in people still see there. The bug link carries only the Lookout version, never anything about your deployment. |

**`_FILE` variants.** For the four settings that hold secrets, set either the
variable or its `_FILE` variant, never both. A `_FILE` variant names a file
holding the value; Lookout reads it once at start-up and ignores surrounding
whitespace, so a trailing newline is fine. Use it with Compose secrets or
Kubernetes Secret volumes, so the value isn't in the container's environment.
The file must be readable by the container's user: UID `65532` in the
`lookout-server` image.

#### Database password from a file

The simplest way to keep a database password out of the environment is to
put the whole URL in a file and point `LOOKOUT_DATABASE_URL_FILE` (or
`LOOKOUT_MIGRATE_DATABASE_URL_FILE`) at it. A password in a URL must be
URL-encoded; one from `openssl rand -hex 32` needs no encoding.

Alternatively, Lookout's Postgres driver (pgx) honours the `passfile`
connection parameter. Leave the password out of the URL and point `passfile`
at a
[`.pgpass`-format](https://www.postgresql.org/docs/current/libpq-pgpass.html)
file, one line of `host:port:database:user:password`. Give each role its own
file, so `api` and `worker` never see the owner role's password:

```sh
LOOKOUT_DATABASE_URL='postgres://lookout_app@db.contoso.example:5432/lookout?sslmode=verify-full&passfile=/run/secrets/pgpass'
```

#### Client IPs

Anyone can start signing in, and each start saves a short-lived sign-in
attempt in Postgres, so `api` lets each client IP start signing in about 10
times a minute, in bursts of up to 20. Past that, it sends the browser back
to the sign-in page, which says how many seconds to wait, and answers an API
client that asks for JSON with 429 and `Retry-After`. Each `api` replica
counts on its own.

Member search is limited the same way, per Account rather than per client
IP: each Account that isn't an Organization admin may search members about
30 times a minute, in bursts of up to 10, across all its Organizations, so
search can't be used to rebuild the member directory
([ADR-0012](adr/0012-member-directory-for-organization-admins.md)). Past
that it answers 429 with `Retry-After`, and `api` logs `rate-limited a
member search`. The budgets are held in memory, so each `api` replica counts
on its own, and a restart resets them.

IPv6 clients count by their `/64`, because one site usually holds a whole
`/64` and could otherwise step around the limit by changing address. A
holder of a larger prefix, such as a `/48`, gets one budget per `/64` in it;
that's an accepted trade-off.

`web`'s nginx appends the address it received each request from to
`X-Forwarded-For`, as every proxy should. `api` reads that header from the
right, skipping each address in `LOOKOUT_TRUSTED_PROXIES`, and takes the
first one that isn't as the client IP. Anything further left came from the
client and is ignored, so a client can't pick its own address. If the
request didn't come from a trusted proxy at all, the client IP is the TCP
peer.

**Any client inside a trusted range can forge its client IP**, by sending
`X-Forwarded-For` itself, and so give itself as many budgets as it likes.
List only your proxies, as narrowly as you can, and never a whole LAN or a
private range such as `192.168.0.0/16`. Lookout refuses `0.0.0.0/0` and
`::/0`. Set `LOOKOUT_TRUSTED_PROXIES` to:

- **The network `web` reaches `api` from.** `compose.yaml` gives its
  network a fixed subnet, `LOOKOUT_COMPOSE_SUBNET` (default
  `172.16.123.0/24`; give each stack on a host its own), and by default
  trusts only that, so the two can't disagree. It also covers a proxy on the
  host, which reaches `web`'s published port from the network's gateway;
  Compose publishes that port on `127.0.0.1` only, so nothing else can. On
  Kubernetes, use the cluster's pod CIDR (the Helm chart's
  `config.trustedProxies`), and keep `api` unreachable from outside the
  cluster, as the chart's NetworkPolicies do. Left unset, every client
  looks like `web`, and they all share one budget.
- **Behind another reverse proxy, add its address.** Caddy, `tailscale
  serve`, a load balancer or an ingress controller in front of `web` passes
  the client's address on in `X-Forwarded-For`, and `api` believes it only
  if the proxy is listed. Otherwise everyone behind that proxy shares one
  budget. In Compose, a proxy in the same project or on the host is already
  covered; to add another, set `LOOKOUT_TRUSTED_PROXIES` to the Compose
  subnet plus the proxy's address.

#### Rotations and the propagation wait

Entra doesn't accept a new client secret everywhere at once: for up to
about 9 minutes, some sign-ins with it are refused at random. So a rotation of
a Rotation binding creates the client secret, then waits
`LOOKOUT_ROTATION_PROPAGATION_WAIT` before it writes the value to Key Vault,
holding it in the worker's memory alone
([ADR-0002](adr/0002-client-secret-values-only-in-memory.md)). It doesn't wait
when the Key Vault secret has no version yet, or when the current client secret
is gone, has expired, or would before the wait ended. A Team owner or
Organization admin can skip the wait for one rotation
([key-vault.md](setup/key-vault.md#reading-the-key-vault-secret-from-your-application)).

- **Set it for both `api` and `worker`.** `worker` waits, and holds the binding
  for as long as its own wait needs; `api` shows how long a rotation waits.
- **Rotations have their own queue**, `rotations`, where `worker` runs up to 25
  at once, so those that wait don't hold up syncs, cleanups or email. With the
  default wait that's about 125 rotations an hour. A waiting rotation holds no
  database connection, and reads one row every 5 seconds.
- **Let `worker` stop in its own time**
  ([Stopping and restarting](#stopping-and-restarting)). A rotation that's
  waiting when `worker` is told to stop gives up at once, so it doesn't hold up
  the stop: it removes the client secret it created from Entra, and is queued
  again, which counts as no failure.
- **Killed sooner, or crashed**, it leaves the client secret valid in Entra, and
  tracked; unless it had just written it, its value is lost, and Key Vault keeps
  the one before. The binding
  doesn't rotate again for about 40 minutes, or until the rotation's lease
  expires if that's later: 2 × (wait + 5 minutes), by the wait of the `worker`
  that ran it, which is 34 minutes with the default wait and up to 70 at `30m`. The job queue counts the rotation as
  running until it rescues it, once it has run for longer than a rotation with
  the longest wait may, and the rotation it then runs leaves the binding alone
  while the lease lasts. That's what forcing a rotation, or the schedule, waits
  for too. The card says Rotating until the lease expires. The
  next rotation then records the client secret as current if it's the one in Key
  Vault; otherwise the next that succeeds supersedes it, and it stays valid until
  it expires, as a late write of it can't be ruled out. Nothing needs doing,
  unless the current client secret expires before the binding can rotate again.
- While a rotation waits, its app registration can't be released.

### Web image settings

The `lookout-web` image's nginx renders these into its config as it starts.

| Variable               | Default            | Purpose |
| ---------------------- | ------------------ | ------- |
| `LOOKOUT_API_UPSTREAM` | `http://api:8081`  | Where nginx proxies `/api/`. nginx resolves it with its own resolver, which ignores DNS search domains, so outside Compose use a fully qualified name. |
| `LOOKOUT_DNS_RESOLVER` | `127.0.0.11`       | The DNS server nginx resolves `LOOKOUT_API_UPSTREAM` with, every 10 seconds, so a recreated `api` is found at its new address. `127.0.0.11` is Docker's embedded DNS; on Kubernetes, use the cluster DNS service. |

### Development-only variables

[`compose.yaml`](../compose.yaml), [`.env.example`](../.env.example) and the
`mise` tasks also use variables the server never reads: the Compose
Postgres's passwords `POSTGRES_PASSWORD` (its superuser, `lookout`),
`POSTGRES_OWNER_PASSWORD` and `POSTGRES_APP_PASSWORD` (see
[Database roles](#database-roles)), the host ports `LOOKOUT_WEB_PORT`,
`LOOKOUT_POSTGRES_PORT`, `LOOKOUT_MAILPIT_UI_PORT`,
`LOOKOUT_MAILPIT_SMTP_PORT`, `LOOKOUT_API_PORT` and `LOOKOUT_WORKER_PORT`, the image tag `LOOKOUT_IMAGE_TAG` and build version
`LOOKOUT_VERSION`, the Compose network's subnet `LOOKOUT_COMPOSE_SUBNET`
(the `mise` tasks pick it and the ports per linked Git worktree, so stacks run
side by side don't clash), and the opt-in test variables `LOOKOUT_TEST_*`,
`LOOKOUT_DEV_*` and `LOOKOUT_E2E_*` that the [README](../README.md) and
[CONTRIBUTING.md](../CONTRIBUTING.md) describe.
The `mise` tasks also refuse to start a Compose project whose containers
another checkout started, as happens when worktrees share a
`COMPOSE_PROJECT_NAME`, because Compose would otherwise recreate them and
reuse that checkout's database. The check sees only containers: once the
other checkout runs `docker compose down` without `-v`, its volume, and so
its database, is still reused, so give each checkout its own project name.

## Database roles

Lookout connects to Postgres as two roles, so that the running app can't
change its own schema, or switch off the trigger that keeps the audit log
append-only:

| Role           | Default name    | Connects as it                                            | What it may do |
| -------------- | --------------- | --------------------------------------------------------- | -------------- |
| The owner role | `lookout_owner` | `migrate`, through `LOOKOUT_MIGRATE_DATABASE_URL`         | Owns every table, and creates and changes them. |
| The app role   | `lookout_app`   | `api` and `worker`, through `LOOKOUT_DATABASE_URL`        | Reads and writes rows. On the audit log it may only insert and read. It owns nothing, so it can't alter or drop a table, function or trigger. |

Neither is a superuser. Lookout never creates roles, so it never needs
administrator credentials: you create the two roles once, and each `migrate`
run grants the app role its privileges on every table, revoking anything else
it holds on them. If the app role isn't called `lookout_app`, name it in
`LOOKOUT_DATABASE_APP_ROLE`. As they start, `api` and `worker` check the role
they connect as, and refuse to start if it is a superuser, owns a table, the
schema or the database, may create objects in the schema, or could change the
audit log.

Lookout's search needs two extensions that ship with PostgreSQL, `pg_trgm`
and `unaccent`. Neither role may create an extension, so whoever creates the
roles creates them too, in Lookout's database, as below; `migrate` stops
before changing anything if they're missing, and says what to run.

River, the job queue, reindexes its jobs table every night from `worker`.
`migrate` grants the app role the `MAINTAIN` privilege (Postgres 17 and
later) on that table alone for it, which allows reindexing, vacuuming and
locking it, but not altering it. If `worker` stops mid-reindex, it leaves
behind an invalid index ending `_ccnew` or `_ccold` that only the owner role
may drop, and River skips reindexing while it's there. Each `migrate` run
drops it.

**With Docker Compose**, `compose.yaml`'s Postgres creates both roles and the
extensions itself, with the passwords in `POSTGRES_OWNER_PASSWORD` and
`POSTGRES_APP_PASSWORD`, when it first creates its data volume. A volume
created before the roles existed needs
[upgrading](#upgrading-to-separate-database-roles), and one created before
the extensions did needs [them added](#upgrading-to-the-search-extensions).

**With your own Postgres**, such as a managed one, connect to Lookout's
database with `psql` as an administrator (`CREATE DATABASE lookout;` first if
it doesn't exist) and run the SQL below. `\password` prompts for each role's
password without echoing it, so it stays out of your shell history; generate
passwords with `openssl rand -hex 32`.

```sql
CREATE ROLE lookout_owner LOGIN;
CREATE ROLE lookout_app LOGIN;
\password lookout_owner
\password lookout_app
-- Only the owner role may create objects in the schema. (Postgres 15 and
-- later already deny it to everyone else.)
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
GRANT USAGE, CREATE ON SCHEMA public TO lookout_owner;
GRANT USAGE ON SCHEMA public TO lookout_app;
-- Search's extensions, which neither role may create.
CREATE EXTENSION IF NOT EXISTS pg_trgm SCHEMA public;
CREATE EXTENSION IF NOT EXISTS unaccent SCHEMA public;
```

Run it as the database's owner, such as the administrator that created it;
if Postgres warns `no privileges were granted`, you aren't. On a managed
PostgreSQL, allow both extensions first, as the service asks: on Azure
Database for PostgreSQL, add `pg_trgm` and `unaccent` to the
`azure.extensions` server parameter, keeping what's already in it. Don't make either
role the database's owner: the owner of the database owns schema `public`,
so it could drop the audit log, and `api` and `worker` refuse to start as it.

Then give `migrate` the owner role's URL and `api` and `worker` the app
role's, and run `migrate` before starting them.

**With the Helm chart**, its optional role setup Job can run this SQL for
you, extensions included, on the first install: see
[Running on Kubernetes](#running-on-kubernetes).

## Setting up from scratch

You need:

- somewhere to run containers, and a Postgres 17 database with Lookout's two
  [database roles](#database-roles) (the Compose stack includes one, and
  creates them);
- a DNS name for Lookout with a TLS certificate, such as
  `lookout.contoso.example`;
- in your Entra tenant, someone who can create app registrations and grant
  admin consent, such as an Application Administrator, and an Exchange Online
  administrator for the Mail connection;
- the [Azure CLI](https://learn.microsoft.com/cli/azure/install-azure-cli)
  (`az`), signed in to that tenant; the steps also say what to do in the
  Entra admin center.

### 1. Create the sign-in app registration

Lookout signs people in with Entra only, through one **sign-in app
registration** per deployment
([ADR-0009](adr/0009-entra-only-sign-in.md)). It's multi-tenant, so people
from every Entra tenant your Organizations register can sign in with it, and
it asks for nothing beyond the person's identity: the delegated `openid`,
`profile` and `email` permissions.

```sh
base_url=https://lookout.contoso.example

# A multi-tenant app ("accounts in any organizational directory") with a Web
# redirect URI. Prints the client ID.
az ad app create --display-name "Lookout" --sign-in-audience AzureADMultipleOrgs \
  --web-redirect-uris "$base_url/api/v1/auth/callback" \
  --query appId -o tsv

# Microsoft Graph delegated permissions openid, profile and email.
az ad app permission add --id <client-id> --api 00000003-0000-0000-c000-000000000000 \
  --api-permissions 37f7f235-527c-4136-accd-4a02d197296e=Scope \
                    14dad69e-099b-42c9-810b-d002981feec1=Scope \
                    64a6cdd6-aab1-4aaf-94b8-3cc8405e90d0=Scope

# A client secret. Prints its value, which Entra shows only once.
az ad app credential reset --id <client-id> --display-name "Lookout sign-in" --years 1 --append \
  --query password -o tsv
```

In the Entra admin center: **App registrations → New registration**, choose
**Accounts in any organizational directory**, and add a **Web** redirect URI
of `https://lookout.contoso.example/api/v1/auth/callback`. Under **API
permissions**, keep only Microsoft Graph's delegated `openid`, `profile` and
`email` (remove the default `User.Read`). Then **Certificates & secrets → New
client secret**, and copy its **Value**, not its Secret ID.

The redirect URI must be exactly `<LOOKOUT_PUBLIC_BASE_URL>/api/v1/auth/callback`.
`api` logs the one it uses in its `sign-in` log line at start-up.

Set `LOOKOUT_SIGNIN_CLIENT_ID` to the client ID, and put the client secret's
value in a file that `LOOKOUT_SIGNIN_CLIENT_SECRET_FILE` names. `read -rs`
keeps it out of your shell history and off the screen:

```sh
mkdir -p secrets && chmod 700 secrets
printf 'Sign-in client secret: '; read -rs secret; echo
printf '%s' "$secret" > secrets/signin_client_secret; unset secret
```

People from other tenants consent to these permissions for themselves the
first time they sign in, unless their tenant blocks user consent; then one of
their admins approves it once. See
[Sign-in from other Entra tenants](#sign-in-from-other-entra-tenants).

Lookout doesn't rotate the sign-in app registration's client secret, because
it reads it only from deployment config. Note its expiry, and replace it
before then: see
[Rotating the sign-in client secret](#rotating-the-sign-in-client-secret).

### 2. Generate the master key

Lookout encrypts the client secrets of its connections, which you enter in
steps 6 and 7, under a master key. Generate one, and keep a backup somewhere
safe and separate from your database backups: without it, every connection's
client secret has to be entered again.

```sh
(umask 077 && openssl rand -base64 32 > secrets/master_key)
```

Point `LOOKOUT_MASTER_KEY_FILE` at it, for both `api` and `worker`. The
Compose and Kubernetes instructions below use `secrets/master_key` and
`secrets/signin_client_secret` as they are.

### 3. Name the first Platform operator

A **Platform operator** can create Organizations. The first one comes from
deployment config, as `<tenant ID>:<object ID>`: the person's home Entra
tenant ID, then their object ID in it. Signed in to the Azure CLI as that
person, in their home tenant (not as a guest):

```sh
echo "$(az account show --query tenantId -o tsv):$(az ad signed-in-user show --query id -o tsv)"
# 00000000-0000-0000-0000-000000000000:00000000-0000-0000-0000-000000000000
```

In the Entra admin center, the tenant ID is on the tenant's **Overview** page
and the object ID on the user's **Overview** page.

Set `LOOKOUT_PLATFORM_OPERATORS` to the result. Separate several with commas.
The list is authoritative for the role it grants: removing someone takes the
role away the next time `api` starts or they sign in, and ends their
sessions. Platform operators can also grant the role to others in the
operator console, at `/platform`. Those grants are separate: config changes
never touch them, and the console can't revoke a config-listed operator.

### 4. Start Lookout

Run `migrate`, then `api`, `worker` and `web`, with the settings from steps 1
to 3. See [Running with Docker Compose](#running-with-docker-compose) or
[Running on Kubernetes](#running-on-kubernetes). Then open
`https://lookout.contoso.example`.

### 5. Create the first Organization

**Organizations** are Lookout's tenancy boundary
([ADR-0007](adr/0007-organizations-from-day-one.md)): each has its own Teams,
Entra tenants, settings, notifications and audit log.

1. Sign in as the Platform operator. Lookout admits Platform operators even
   before any Organization exists.
2. Open the operator console, `/platform`, and create an Organization with a
   name and a URL slug, such as `Contoso` and `contoso`. You become its first
   **Organization admin**. Being a Platform operator gives no access to any
   other Organization.
3. Optionally, adjust the **Organization defaults**: what a new Rotation
   binding starts with, such as its Lifetime. Changing them later changes no
   Rotation binding that exists. The page then counts those that differ, and
   **Review them** lists them, to update many at once.

To let other people in, invite them by their UPN (user principal name) with
**Invite** on the **Members** page, as Organization members or Organization
admins; they accept on their Account page after signing in. Invitations match
the UPN only, never the email claim
([ADR-0010](adr/0010-invitations-match-upn-only.md)). Alternatively, step 6's
**Users may sign in** lets anyone from a registered Entra tenant sign in,
though joining an Organization still takes an Invitation.

### 6. Register an Entra tenant

Lookout reaches each Entra tenant through an **Entra connection**: a
single-tenant app registration in that tenant, with a client secret
([ADR-0003](adr/0003-per-tenant-connections.md)).
[`docs/setup/entra-connection.md`](setup/entra-connection.md) walks through
creating it and registering the tenant. In short:

- **Choose a write mode by what you grant.** Lookout detects it from the
  Microsoft Graph application permissions actually granted, and is never told
  ([ADR-0005](adr/0005-write-mode-detected-from-consent.md)):
  - **Owned-only** (least privilege, recommended): `Application.Read.All` and
    `Application.ReadWrite.OwnedBy`. Lookout can rotate client secrets only on
    app registrations whose Entra owners include the connection's service
    principal, so you add it as an owner of each one you want rotated.
  - **Tenant-wide**: `Application.ReadWrite.All`. Lookout can rotate every app
    registration, with no ownership step, but anyone holding the connection's
    client secret could add credentials to any app registration in the tenant.
  - With only `Application.Read.All`, the tenant is **Read-only**: Lookout
    shows it but rotates nothing.
- **Make the connection an owner of its own app registration.** Lookout
  rotates the connection's own client secret through the connection itself
  (self-rotation). In Owned-only mode that only works once the connection's
  service principal is an Entra owner of its own app registration:

  ```sh
  sp=$(az ad sp show --id <connection-client-id> --query id -o tsv)
  az ad app owner add --id <connection-client-id> --owner-object-id "$sp"
  ```

- As an Organization admin, open **Entra tenants → Register an Entra tenant**,
  enter the tenant ID, client ID and client secret, and choose **Test
  connection**. The worker then syncs the tenant every 60 seconds.

#### Sign-in from other Entra tenants

The sign-in app registration lives in your tenant, but it's multi-tenant, so
people from any Entra tenant can sign in with it
([ADR-0009](adr/0009-entra-only-sign-in.md)). The first time someone from a
tenant signs in, Entra asks them to consent to its `openid`, `profile` and
`email` permissions. Many tenants let people consent only to apps from a
[verified publisher](https://learn.microsoft.com/entra/identity-platform/publisher-verification-overview),
and a self-hosted Lookout's sign-in app registration isn't one. Then people
see **Need admin approval** ("needs permission to access resources in your
organization that only an admin can grant") and can't sign in until one of
that tenant's admins approves Lookout once, for everyone there.

Each Entra tenant's page (**Entra tenants**, then the tenant) shows
Organization admins what they need on its **Details** tab, and its **⋯** menu
copies the admin-consent link:

- The note "People from this tenant may need an admin to approve Lookout's
  sign-in first."
- A **Sign-in approval** status: **Sign-in approved** when the tenant has a
  service principal (enterprise app) for the sign-in app registration,
  **Not yet approved** when it has none, and **Unknown** when Lookout hasn't
  checked yet or Graph refused the check, such as when the Entra connection
  has lost `Application.Read.All` or its client secret no longer works. A
  check that may pass on its own, such as throttling, keeps the last status. The
  worker checks through the tenant's Entra connection, with the
  `Application.Read.All` it already has, every few minutes as it syncs. It
  needs `LOOKOUT_SIGNIN_CLIENT_ID` for that: without it, every tenant shows
  **Unknown**.
- The tenant's **admin-consent link**, to send to one of its admins, such as
  a Cloud Application Administrator or Global Administrator:

  ```text
  https://login.microsoftonline.com/<tenant ID>/v2.0/adminconsent?client_id=<sign-in client ID>&redirect_uri=<LOOKOUT_PUBLIC_BASE_URL>/api/v1/auth/callback&scope=openid%20profile%20email
  ```

The link uses Entra's v2.0 admin-consent endpoint, which needs a redirect URI
registered on the sign-in app registration. It uses the sign-in redirect URI,
`<LOOKOUT_PUBLIC_BASE_URL>/api/v1/auth/callback`, which
[step 1](#1-create-the-sign-in-app-registration) already registered, so
there's nothing to add. After approving, Entra returns the admin to Lookout's
sign-in page, which says the approval went through; it doesn't sign them in.
If they decline, the page says sign-in was cancelled.

A tenant can also have a service principal because someone there consented
for themselves, before the tenant restricted user consent. It then shows as
**Sign-in approved**, though other people there may still be asked; the
admin-consent link fixes that for everyone. Approving Lookout's sign-in
doesn't let anyone in by itself: people still need an Invitation, or their
Entra tenant registered with **Users may sign in**.

### 7. Set up the Mail connection

Each Organization sends its email through its own **Mail connection**: an app
registration that may send as one shared mailbox and nothing else, kept
separate from every Entra connection.
[`docs/setup/mail-connection.md`](setup/mail-connection.md) walks through it:
create a shared mailbox and block sign-in for its account, register a
single-tenant mail app, and limit `Mail.Send` to that one mailbox with
Exchange **RBAC for Applications** (a management scope plus the
`Application Mail.Send` role, with no `Mail.Send` granted in Entra). Then
enter it on the Organization's **Mail connection** tab and send a test email.

Lookout rotates the Mail connection's client secret through the Entra
connection of the same Entra tenant, so register that tenant (step 6) in the
same Organization, with a connection that may write to the mail app
registration.

### 8. Prepare a Key Vault

A Rotation binding writes each new client secret into a Key Vault secret.
[`docs/setup/key-vault.md`](setup/key-vault.md) covers it: grant the service
principal of the Entra connection of the vault's own Entra tenant, or of a
[Key Vault connection](setup/key-vault.md#key-vault-connections) there, **Key
Vault Secrets Officer** scoped to that vault only, and give both `api` and `worker`
a network path to it, including private endpoint DNS and the vault firewall.
Then register the vault under **Administration › Key Vaults** with that
connection, and share it with your Teams: a new Organization's bindings may
use nothing else. Registering it is also how a binding writes to a vault in
another Entra tenant than its app registration's.

### 9. Rotate your first client secret

1. Create a **Team** on the **Teams** page. You become its Team owner.
2. Find an app registration on the master list and **claim** it for the Team.
   You can claim it directly if your own Entra account is one of its Entra
   owners; otherwise the claim becomes a claim request for an Organization
   admin to approve ([ADR-0004](adr/0004-claims-require-entra-ownership.md)).
   In Owned-only mode, the Entra connection must also be one of its owners.
3. On the app registration's page, create a **Rotation binding** for one of
   its client secrets, choosing the vault and a Key Vault secret name. Lookout
   checks it can reach the vault, then rotates at once by default: a new
   client secret appears in Entra, its value appears in the Key Vault secret,
   and the old client secret is superseded, valid until it expires. If the Key
   Vault secret already had a version, its value appears about 12 minutes later
   ([the propagation wait](#rotations-and-the-propagation-wait)).

## Running with Docker Compose

[`compose.yaml`](../compose.yaml) runs the whole stack. By itself it runs in
fake mode, builds the images from your checkout, and adds Mailpit to catch
email. For a real deployment, add an override file that switches to real
mode, mounts the secrets as files, drops Mailpit, and puts TLS in front.

Use the `secrets/master_key` and `secrets/signin_client_secret` files from
steps 1 and 2, next to `compose.yaml`; in a checkout, Git ignores `secrets/`
and `.env`. Compose mounts them as they are, so let the server image's user,
UID `65532`, read them:

```sh
sudo chown 65532:65532 secrets/master_key secrets/signin_client_secret
sudo chmod 400 secrets/master_key secrets/signin_client_secret
```

Write `.env` next to `compose.yaml`. Compose reads it for both files.

```sh
LOOKOUT_AZURE=real
LOOKOUT_PUBLIC_BASE_URL=https://lookout.contoso.example
LOOKOUT_SIGNIN_CLIENT_ID=00000000-0000-0000-0000-000000000000
LOOKOUT_SIGNIN_CLIENT_SECRET_FILE=/run/secrets/signin_client_secret
LOOKOUT_MASTER_KEY_FILE=/run/secrets/master_key
LOOKOUT_PLATFORM_OPERATORS=00000000-0000-0000-0000-000000000000:00000000-0000-0000-0000-000000000000
# Set before the first start: Postgres takes them only when it creates its
# volume. Three different long random passwords, such as openssl rand -hex 32
# prints: the superuser's, the owner role's (migrate) and the app role's (api
# and worker).
POSTGRES_PASSWORD=<random password>
POSTGRES_OWNER_PASSWORD=<another random password>
POSTGRES_APP_PASSWORD=<another random password>
# The image tag to build or pull. Use the release you deploy.
LOOKOUT_IMAGE_TAG=0.1.1
LOOKOUT_VERSION=0.1.1
```

Then `compose.production.yaml`:

```yaml
# Real mode: secrets from files, no Mailpit, and Caddy terminating TLS.
x-real: &real
  secrets: [master_key, signin_client_secret]

services:
  # migrate reads only the database settings, so it needs no secrets.
  api:
    <<: *real
    depends_on: !override
      migrate:
        condition: service_completed_successfully
  worker:
    <<: *real
    depends_on: !override
      migrate:
        condition: service_completed_successfully
  mailpit:
    profiles: [development]

  # Any TLS-terminating proxy works. Caddy gets a certificate for the name
  # from Let's Encrypt, which needs public DNS and ports 80 and 443.
  caddy:
    image: caddy:2.10.2-alpine
    command: ["caddy", "reverse-proxy", "--from", "lookout.contoso.example", "--to", "web:8080"]
    ports: ["80:80", "443:443"]
    volumes: [caddy-data:/data, caddy-config:/config]
    restart: unless-stopped
    depends_on: [web]

secrets:
  master_key:
    file: ./secrets/master_key
  signin_client_secret:
    file: ./secrets/signin_client_secret

volumes:
  caddy-data:
  caddy-config:
```

Start it:

```sh
docker compose -f compose.yaml -f compose.production.yaml up -d
```

Notes:

- **Postgres keeps its data** in the `postgres-data` volume, which survives
  `docker compose down` but not `down --volumes`. Back it up (see
  [Backups](#backups)). It's published only on `127.0.0.1:54329`, for
  `pg_dump` from the host.
- **To use an external Postgres** instead, create the
  [database roles](#database-roles) in it. In the override file, under
  `environment`, set `LOOKOUT_MIGRATE_DATABASE_URL_FILE` for `migrate` and
  `LOOKOUT_DATABASE_URL_FILE` for `api` and `worker`, each naming a URL with
  `sslmode=verify-full` in a [file](#database-password-from-a-file) mounted as
  another secret, mounted only into the service that uses it, and set
  `LOOKOUT_MIGRATE_DATABASE_URL` and `LOOKOUT_DATABASE_URL` to `""` to clear
  `compose.yaml`'s; give `postgres` `profiles: [development]` so it doesn't
  start; and give `migrate` `depends_on: !reset {}`.
- **TLS terminates in front of `web`**, which publishes plain HTTP on
  `127.0.0.1:8080` for a proxy on the host. Whatever terminates TLS must serve
  the name in `LOOKOUT_PUBLIC_BASE_URL`, and pass the browser's `Host` header
  through unchanged, as Caddy does by default; consider adding an HSTS header
  there. `api` sends sign-in started on any other host name to
  `LOOKOUT_PUBLIC_BASE_URL`, once. Behind a proxy that rewrites `Host`, as
  plain nginx `proxy_pass` or a host override does, it starts sign-in after
  that one redirect anyway, and logs a warning naming the `Host` it got.
- **Prebuilt images.** `compose.yaml` builds both images from your checkout,
  so check out the release tag you deploy. To pull the published
  `ghcr.io/joshslawrence/lookout-server` and `lookout-web` images instead, add
  these two lines to each of `migrate`, `api`, `worker` and `web` in the
  override. Write them out in each: Compose ignores a `!reset` that a YAML
  anchor brings in.

  ```yaml
    build: !reset null
    pull_policy: missing
  ```

  You don't need a checkout then, only two files from the release, next to
  your `.env`, `secrets/` and override. Take them from its tag, as they can
  change with it:

  ```sh
  version=0.1.1
  for file in compose.yaml compose/postgres/init-roles.sh; do
    curl -fsSL --create-dirs -o "$file" \
      "https://raw.githubusercontent.com/JoshSLawrence/lookout/v$version/$file"
  done
  chmod +x compose/postgres/init-roles.sh
  ```

  To upgrade, fetch both files again for the new version, set
  `LOOKOUT_IMAGE_TAG` to it, and run `docker compose pull` before `up`.

## Running on Kubernetes

The Helm chart in [`charts/lookout`](../charts/lookout) runs Lookout on
Kubernetes 1.29 or later:

- `migrate` as a **Job** that Helm runs before each install and upgrade (a
  `pre-install,pre-upgrade` hook), as the owner role. The new `api` and
  `worker` roll out only once it succeeds.
- `api`, `worker` and `web` as **Deployments**, with Services for `api` and
  `web`. All three are stateless; one replica each is enough, and more are
  safe.
- Optionally, a **role setup Job** that creates the
  [database roles](#database-roles) before `migrate`, and an **Ingress**.
- **NetworkPolicies**, so only `web` reaches `api`, and only Lookout's
  database clients reach Postgres.

Every pod runs as a non-root user with a read-only root filesystem, no
capabilities, the `RuntimeDefault` seccomp profile and no service account
token, which meets the `restricted` Pod Security Standard. Probes use
`/readyz` and `/healthz`.

**The chart never holds a secret.** You create the Secrets; the chart mounts
each key as a file that a `_FILE` variable names, into only the pods that
use it: `api` gets the app role's database URL, the master key and the
sign-in client secret; `worker` the app role's database URL and the master
key; `migrate` the owner role's database URL alone.

### 1. Create the Secrets

In the `lookout` namespace, with Postgres outside the cluster and its
[database roles](#database-roles) created, create the Secrets from the files
of steps 1 and 2 and the two roles' database URLs, so no secret is in a
manifest or your shell history:

```sh
kubectl create namespace lookout
db='db.contoso.example:5432/lookout?sslmode=verify-full'
printf 'App role password: '; read -rs pw; echo
(umask 077 && printf 'postgres://lookout_app:%s@%s\n' "$pw" "$db" > secrets/database_url)
printf 'Owner role password: '; read -rs pw; echo
(umask 077 && printf 'postgres://lookout_owner:%s@%s\n' "$pw" "$db" > secrets/migrate_database_url); unset pw
kubectl -n lookout create secret generic lookout \
  --from-file=master-key=secrets/master_key \
  --from-file=signin-client-secret=secrets/signin_client_secret \
  --from-file=database-url=secrets/database_url
# The owner role's URL, in a Secret of its own: only migrate mounts it.
kubectl -n lookout create secret generic lookout-migrate \
  --from-file=database-url=secrets/migrate_database_url
```

In practice, keep the Secrets' values out of your cluster's manifests too,
for example with External Secrets or the Key Vault provider for the Secrets
Store CSI driver syncing them into Kubernetes Secrets. The chart only needs
each Secret's name and key.

### 2. Write your values

`values.yaml` in the chart describes every value. A real deployment needs
these, in `lookout-values.yaml`:

```yaml
config:
  publicBaseUrl: https://lookout.contoso.example
  signinClientId: 00000000-0000-0000-0000-000000000000
  platformOperators: 00000000-0000-0000-0000-000000000000:00000000-0000-0000-0000-000000000000
  # The cluster's pod CIDR, which web reaches api from, plus any proxy in
  # front of web that isn't in it. See "Client IPs".
  trustedProxies: 10.244.0.0/16
secrets:
  databaseUrl: { name: lookout, key: database-url }
  migrateDatabaseUrl: { name: lookout-migrate, key: database-url }
  masterKey: { name: lookout, key: master-key }
  signinClientSecret: { name: lookout, key: signin-client-secret }
image:
  # Pin the images you deploy. The tag defaults to the chart's appVersion.
  server: { tag: 0.1.1 }
  web: { tag: 0.1.1 }
ingress:
  enabled: true
  className: nginx
  # The host defaults to config.publicBaseUrl's.
  tlsSecretName: lookout-tls
networkPolicy:
  postgres:
    # Where Postgres is. Empty allows port 5432 to any address.
    to:
      - ipBlock: { cidr: 10.20.0.4/32 }
```

The chart refuses to render, saying what to set, if a value it needs is
missing, and `values.schema.json` rejects values of the wrong shape.

### 3. Install

From a checkout of the release you deploy:

```sh
helm install lookout ./charts/lookout --namespace lookout --values lookout-values.yaml --wait --timeout 15m
```

Helm runs `migrate` first, then rolls out the rest. To upgrade, check out
the new release, update the image tags, and run `helm upgrade` with the same
arguments: `migrate` runs again first, and if it fails, the upgrade stops
before `api` and `worker` change. Its Job stays for a day
(`migrate.ttlSecondsAfterFinished`), so you can read its logs with
`kubectl -n lookout logs job/lookout-migrate`.

Notes:

- **Creating the database roles with the chart.** Instead of running the
  [database roles](#database-roles) SQL yourself, set
  `database.roleSetup.enabled: true` for the first install. A Job then runs
  that SQL before `migrate`, with the `postgres` image, as a Postgres
  administrator. It connects to Lookout's database, which must exist, with
  a [libpq service file](https://www.postgresql.org/docs/current/libpq-pgservice.html)
  rather than a URL, so the administrator's password is never on a command
  line. It also needs the two roles' passwords, the same ones as in the
  database URLs:

  ```sh
  printf 'Administrator password: '; read -rs pw; echo
  (umask 077 && printf '[lookout-admin]\nhost=db.contoso.example\nport=5432\ndbname=lookout\nuser=postgres\npassword=%s\nsslmode=verify-full\n' "$pw" > secrets/pg_service.conf); unset pw
  kubectl -n lookout create secret generic lookout-postgres-admin \
    --from-file=pg_service.conf=secrets/pg_service.conf
  printf 'Owner role password: '; read -rs owner; echo
  printf 'App role password: '; read -rs app; echo
  (umask 077 && printf '%s' "$owner" > secrets/owner_password && printf '%s' "$app" > secrets/app_password); unset owner app
  kubectl -n lookout create secret generic lookout-role-passwords \
    --from-file=owner-password=secrets/owner_password \
    --from-file=app-password=secrets/app_password
  ```

  ```yaml
  database:
    roleSetup:
      enabled: true
      # The service file, and the [section] in it to use.
      adminServiceFile: { name: lookout-postgres-admin, key: pg_service.conf }
      adminService: lookout-admin
      ownerPassword: { name: lookout-role-passwords, key: owner-password }
      appPassword: { name: lookout-role-passwords, key: app-password }
  ```

  It creates only the roles that don't exist yet, and search's extensions,
  `pg_trgm` and `unaccent`, if they don't, and sets both roles'
  passwords; psql hashes them first, so Postgres never receives or logs them
  in plain text. Once the install succeeds, turn it off, and delete both
  Secrets and their files, so nothing in the cluster holds administrator
  credentials. It can't upgrade a deployment from before the
  roles existed: see
  [Upgrading to separate database roles](#upgrading-to-separate-database-roles).
- **nginx needs fully qualified names.** nginx resolves
  `LOOKOUT_API_UPSTREAM` with its own resolver, which doesn't apply the pod's
  DNS search domains. The chart sets it to the `api` Service's fully
  qualified name, `http://<release>-api.<namespace>.svc.cluster.local:8081`,
  and `LOOKOUT_DNS_RESOLVER` to the cluster DNS Service,
  `kube-dns.kube-system.svc.cluster.local`, which nginx looks up once as it
  starts. If your cluster's DNS domain isn't `cluster.local`, set
  `clusterDomain`; if its DNS Service isn't `kube-dns` in `kube-system`, set
  `web.dnsResolver` to its name or IP. To proxy elsewhere, set
  `web.apiUpstream`.
- **TLS and the Ingress.** Whatever terminates TLS must serve the name in
  `config.publicBaseUrl` and pass the browser's `Host` header through
  unchanged, as ingress controllers do by default. `web` already sends the
  Content Security Policy and other security headers; consider adding an
  HSTS header at the ingress controller. Without `ingress.enabled`, point
  your own Ingress or Gateway API route at the `<release>-web` Service, port
  8080.
- **NetworkPolicies** need a CNI that enforces them, such as Calico or
  Cilium. With `networkPolicy.enabled` (the default), the chart allows:

  | Pods                          | May be reached by                    | May reach |
  | ----------------------------- | ------------------------------------ | --------- |
  | `web`                         | anyone on 8080, or `webFrom`         | `api` on 8081, and cluster DNS |
  | `api`                         | `web`, and `apiMetricsFrom`, on 8081 | cluster DNS, Postgres, and HTTPS (443) |
  | `worker`                      | `metricsFrom` on 8082 only           | cluster DNS, Postgres, and HTTPS (443) |
  | `migrate`, role setup         | nothing                              | cluster DNS and Postgres |

  Narrow them for your cluster: `networkPolicy.postgres.to` to where
  Postgres is, `azureTo` to the addresses of Entra, Graph and your vaults
  (or an egress proxy), and `webFrom` to your ingress controller's
  namespace. If cluster DNS isn't the `k8s-app: kube-dns` pods in
  `kube-system`, as with NodeLocal DNSCache, set `networkPolicy.dns.to`. If
  Postgres runs in Lookout's namespace, set `networkPolicy.postgres.podSelector`
  to its pods' labels, and the chart admits only `api`, `worker`, `migrate`
  and the role setup Job to them. NetworkPolicies add up, so another policy
  selecting the same pods can still allow more.

  The policies the Jobs need are also Helm hooks, created before them, so
  the Jobs can reach DNS and Postgres even in a namespace whose other
  policies deny everything by default. In fake mode with
  `config.fakeMailSmtpAddr` set, `api` and `worker` may also reach that
  address's port, for Mailpit or another SMTP server.
- **Changing a Secret doesn't restart anything.** Lookout reads its files
  once at start-up, so after changing one, restart what uses it:
  `kubectl -n lookout rollout restart deployment/lookout-api deployment/lookout-worker`.
  `api` and `worker` mount the same master key Secret, so they always get
  the same keyring, as [Rotating the master key](#rotating-the-master-key)
  needs.
- **Resources.** The chart requests a little CPU and memory for each pod and
  sets no limits; set `api.resources`, `worker.resources`, `web.resources`
  and `migrate.resources` to suit your cluster. For more replicas, set
  `api.replicas`, `worker.replicas` and `web.replicas`, and consider a
  PodDisruptionBudget.
- **Don't expose `api`'s or `worker`'s ports outside the cluster**, since
  they also serve `/metrics`. To scrape `worker`, list your Prometheus in
  `networkPolicy.metricsFrom`, which opens only `worker`'s health and
  metrics port. Scraping `api` needs `networkPolicy.apiMetricsFrom`, which
  opens all of port 8081, the whole API, and NetworkPolicy can't narrow it
  to `/metrics`. Anything listed there whose address is in
  `config.trustedProxies`, as every pod is when it holds the pod CIDR, can
  also set `X-Forwarded-For` and so pick the client IP that `api`
  rate-limits sign-in by (see [Client IPs](#client-ips)). List only your
  Prometheus pods, as narrowly as you can.
- **Argo CD** runs the chart's hooks as `PreSync` hooks, so `migrate` still
  runs first. **Without Helm**, `helm template` renders plain manifests;
  `kubectl apply` ignores the hook annotations, so apply the Jobs first, wait
  for them to complete, then apply the rest. A Job's pod template can't
  change, so delete the last release's Job first.

## Rotating the sign-in client secret

Lookout doesn't rotate the
[sign-in app registration](#1-create-the-sign-in-app-registration)'s client
secret. It belongs to the whole deployment rather than to any one
Organization, it's needed before anyone can sign in, and Lookout can't write
to Docker or Kubernetes secrets. Replace it by hand before it expires.

An app registration can have several client secrets at once, so sign-in
never stops: add the new one, switch `api` to it, check sign-in, and only
then delete the old one. Only `api` reads the sign-in client secret, and only
as it starts, so `worker`, `web` and `migrate` need nothing. Sessions live in
Postgres, so restarting `api` signs nobody out.

> **Tip:** if the sign-in app registration lives in an Entra tenant that an
> Organization has registered ([step 6](#6-register-an-entra-tenant)), let
> Lookout remind you. Create a Subscription that chooses the sign-in app
> registration, or claim it with a Team, and Lookout emails Expiry warnings
> before its client secret expires, at the Organization's Expiry warning
> offsets: 30, 14 and 7 days before, unless an Organization admin changes
> them.

### 1. Add a new client secret

Keep the old client secret. `--append` adds the new one beside it; without
it, `az ad app credential reset` deletes every other client secret, and
sign-in stops until `api` has the new one. This writes the new value
straight to a file, so it isn't on your screen:

```sh
(umask 077 && az ad app credential reset --id <client-id> \
  --display-name "Lookout sign-in $(date +%F)" --years 1 --append \
  --query password -o tsv > secrets/signin_client_secret.new)
```

In the Entra admin center: the app registration's **Certificates & secrets →
New client secret**. Copy its **Value**, not its Secret ID, and write it to
the file:

```sh
printf 'New sign-in client secret: '; read -rs secret; echo
(umask 077 && printf '%s' "$secret" > secrets/signin_client_secret.new); unset secret
```

### 2. Give `api` the new client secret

**Docker Compose.** Replace the secret file, keeping it readable by UID
`65532`, then recreate `api` alone, so it mounts the new file:

```sh
sudo chown 65532:65532 secrets/signin_client_secret.new
sudo chmod 400 secrets/signin_client_secret.new
mv secrets/signin_client_secret.new secrets/signin_client_secret
docker compose -f compose.yaml -f compose.production.yaml up -d --no-deps --force-recreate api
```

Compose runs one `api` container, so API requests fail for the few seconds
it takes to start. Rotations and emails carry on, since `worker` keeps
running.

**Kubernetes.** Put the new value under the Secret key that `api` mounts
as `LOOKOUT_SIGNIN_CLIENT_SECRET_FILE`, `signin-client-secret` in the
`lookout` Secret of [the example](#running-on-kubernetes). How depends on
how you manage the Secret:

- **Created with `kubectl`**, as in the example: patch that one key from
  a file, so the value isn't in your shell history or the process list:

  ```sh
  (umask 077 && printf '{"data":{"signin-client-secret":"%s"}}' \
    "$(base64 < secrets/signin_client_secret.new | tr -d '\n')" > secrets/signin_patch.json)
  kubectl -n lookout patch secret lookout --type merge --patch-file secrets/signin_patch.json
  rm secrets/signin_patch.json
  mv secrets/signin_client_secret.new secrets/signin_client_secret
  ```

- **Synced from a vault**, for example by External Secrets or the Secrets
  Store CSI driver: store the new value in the vault, and wait for the next
  sync before you restart `api`; External Secrets shows it on the
  `ExternalSecret`'s status.
- **Rendered by Helm, Kustomize or another tool**: change the value at its
  source and apply it as usual.

Kubernetes updates the mounted file in running pods after a while, but `api`
reads it only as it starts, so restart it:

```sh
kubectl -n lookout rollout restart deployment/lookout-api
kubectl -n lookout rollout status deployment/lookout-api
```

A rolling restart starts each new pod, and waits for it to be ready, before
it stops an old one, so sign-in keeps working throughout. Old pods keep
using the old client secret until they stop, which is why it stays valid
until step 4.

### 3. Check sign-in works

Your current session doesn't prove anything: `api` uses the client secret
only when someone signs in. Sign in to Lookout in a private browser window.
If sign-in fails with `AADSTS7000215` in `api`'s `sign-in failed` log line,
`api` doesn't have the new value: check the file, or the Secret key, holds
the client secret's **Value**, then restart `api` again.

### 4. Delete the old client secret

Once every `api` runs with the new client secret, and sign-in works, delete
the old one. List the client secrets to find its key ID, then delete it:

```sh
az ad app credential list --id <client-id> \
  --query "[].{name:displayName, keyId:keyId, expires:endDateTime}" -o table
az ad app credential delete --id <client-id> --key-id <old key ID>
```

In the Entra admin center: the app registration's **Certificates & secrets**,
then delete the old client secret. Note the new one's expiry for next time.

## Rotating the master key

`LOOKOUT_MASTER_KEY` (or the file `LOOKOUT_MASTER_KEY_FILE` names) is a
keyring. A single base64 key is version 1. Several keys are written as
comma-separated `<version>:<base64 key>` entries, and the highest version
encrypts new values while every listed version can still decrypt. Each
stored client secret records the version that encrypted it.

Lookout records a key check value for each version (ADR-0011): a known value
encrypted with that version's key. The first `api` or `worker` to start with
a version records it, and from then on `api` and `worker` refuse to start
with any other key for that version. So once you've started either with a
new key, its key is fixed: give the other the very same keyring. A version
stays tied to its key even after you drop it from the keyring, so always
give a new key a version higher than any you've used before.

1. Generate a new key, `openssl rand -base64 32`, and list it with a higher
   version alongside the current one: `2:<new key>,1:<old key>`. A plain key
   with no version is version 1.
2. Give `api` and `worker` the new value together, and restart both. Until
   both have it, one may encrypt with a key the other doesn't have yet, so
   expect a moment's errors if they restart minutes apart.
3. As `worker` starts, it checks its keyring, then re-encrypts ("reseals")
   every Entra connection's, Mail connection's and Key Vault connection's
   client secret under the newest key, and logs how many it resealed. If the keyring is wrong,
   because a key doesn't open its version's key check value, or a stored
   value was sealed with a version the keyring doesn't list, `worker`
   refuses to start, changing nothing, and says which version. If a client
   secret doesn't open with a verified key, it was tampered with or
   corrupted: `worker` logs an error naming the Organization, Entra tenant or
   Key Vault connection, skips it, and starts anyway, so only that connection
   stops working. The Entra tenant's page, the Email page's Mail connection tab
   or the Key Vault connection's page shows the client secret as
   unreadable, with what to do. The mark clears once Lookout uses the client
   secret successfully again, at a later start, sync, email or rotation, or
   when an Organization admin enters it again.
4. Before dropping the old key, check nothing still uses it. A self-rotation
   in progress keeps its pending value under the key it started with, and
   brings that key version back when it completes, so run this against
   Postgres and wait until it reports nothing:

   ```sql
   SELECT 'entra_tenants', count(*) FROM entra_tenants WHERE client_secret_key_version <> 2
   UNION ALL
   SELECT 'mail_connections', count(*) FROM mail_connections WHERE client_secret_key_version <> 2
   UNION ALL
   SELECT 'key_vault_connections', count(*) FROM key_vault_connections WHERE client_secret_key_version <> 2
   UNION ALL
   SELECT 'self_rotations', count(*) FROM connection_self_rotations WHERE pending_key_version <> 2;
   ```

   If a count isn't zero after a self-rotation finishes, restart `worker`
   again to reseal it. `connection_previous_client_secrets` doesn't matter: it
   holds what a connection falls back to for an hour after a self-rotation, and
   `worker` deletes what it can't reseal.
5. Set the value to `2:<new key>` alone, and restart `api` and `worker`.

Keep the old key's backup until you've confirmed the new one works and a
database backup taken after step 4 exists: older database backups still need
the old key.

## Stopping and restarting

It's safe to stop, restart or upgrade Lookout at any time.

- **Give `worker` up to two minutes to stop, and `api` 45 seconds.** Told to
  stop, by SIGTERM as `docker compose stop` and Kubernetes send it, `worker`
  takes no new jobs and lets those running finish for up to 60 seconds. Then it
  cancels what's left and gives each job 30 seconds to tidy up. Meanwhile its
  `/readyz` answers 503 `stopping`, and `/healthz` and `/metrics` still answer.
  `api` answers 503 `stopping` on `/readyz` too, and goes on taking requests for
  5 seconds, so that Kubernetes stops sending it any; then it takes no new
  connections, and lets the requests it's answering finish for up to 35
  seconds. `compose.yaml` and the Helm chart allow them 120 and 45
  seconds (`stop_grace_period` and `terminationGracePeriodSeconds`): keep at
  least as much in a Compose file or manifests of your own. Don't use
  `docker compose kill` or `docker kill`. A second Ctrl-C or SIGTERM stops a
  process at once, as a kill does.
- **What a stop costs.** A sync that's still running at 60 seconds, such as a
  full sync of a large Entra tenant, is stopped. It shows no error, and its
  Entra tenant is still due, so the next `worker` syncs it as it starts;
  `lookout_entra_syncs_total` counts it with the outcome `stopped`. A rotation
  that's waiting to write to Key Vault gives up as soon as `worker` is told to
  stop, and starts again: its app registration briefly gains and loses a client
  secret in Entra, and the rotation finishes one propagation wait later.
  Neither counts as a failure, and nor does anything else a stop cuts off. A
  self-rotation that's still checking, at 60 seconds, that Entra accepts a
  connection's new client secret removes it, and the connection keeps the one
  it has. A rotation whose Key Vault write still hasn't answered at 60 seconds
  leaves its new client secret in Entra, as Key Vault may yet have it: the next
  rotation that succeeds tracks it as superseded, and one that runs once it's
  surely not being removed records it as current, if Key Vault has it.
- **Killed instead**, as when it runs out of memory or its host loses power,
  `worker` loses nothing, but Lookout is slow to notice: an Entra tenant may not
  sync for up to 32 minutes, a rotation starts again after 34 to 70 minutes
  ([Rotations and the propagation wait](#rotations-and-the-propagation-wait)),
  and an email that was being sent shows as Unknown and isn't sent again.

## Upgrading

1. Read the release notes.
2. [Back up](#backups) Postgres.
3. Run the new release's `migrate` to completion.
4. Roll out the new `api`, `worker` and `web`, letting the old ones
   [stop in their own time](#stopping-and-restarting).

With the Helm chart, `helm upgrade` does steps 3 and 4, in order.

**Upgrading to the release with migration 00069, which adds search?** An
install that exists may need one command run once, as the database
superuser, before step 3: see
[Upgrading to the search extensions](#upgrading-to-the-search-extensions).

Migrations are strictly ordered and only move forward. Each release's
`migrate` holds every migration up to that release, numbered, and applies the
ones the database hasn't had, in order, under a Postgres advisory lock, so
skipping releases is fine and two runs at once are safe. It refuses to run if
the database lacks a migration older than the newest one it has had, which
means the database was migrated by a build with a different history, such as
an unreleased branch. There are no down migrations in normal operation:
don't run an older release against a database a newer one has migrated. To go
back, restore the backup from step 2.

The old `api` and `worker` keep running while `migrate` runs, unless a
release's notes, or a section below, say to stop them first. `api` and `worker` refuse to start
until `migrate` has run. Signed in, the Help menu at the top right shows the
running version, with `LOOKOUT_PROJECT_LINKS` on or off; each command also
logs it as it starts. It isn't shown to
anyone who isn't signed in.

### Upgrading to key check values

The first `api` or `worker` to start on a release with key check values
(ADR-0011) records one for each master key version in its keyring, and
trusts the keyring it's given to do so, with one safeguard: if client
secrets are already stored under a version, at least one of them must
decrypt with that version's key. Start it with the keyring you've been
running, unchanged.

### Upgrading to the filterable audit log

Migration 00024 records, for each audit log entry, the app registration,
Team and Entra tenant it relates to, so the audit log can be filtered by
them, and fills them in for the entries already there. Upgrade to it with
`api` and `worker` stopped:

1. [Back up](#backups) Postgres.
2. Stop `api` and `worker`.
3. Run the new release's `migrate` to completion.
4. Start the new `api`, `worker` and `web`.

An old `api` or `worker` that's still running doesn't know the new columns,
so every entry it writes between `migrate` finishing and its own restart
keeps no related objects for good: the backfill has already run, and the
audit log is append-only. Those entries are still in the audit log, but
filtering by app registration, Team or Entra tenant leaves them out.

00024 fills in the existing entries and builds 8 indexes in one
transaction, holding an ACCESS EXCLUSIVE lock on the audit log until it
commits. Nothing can read or write the audit log meanwhile, so every change
that writes an audit entry waits for it. It takes longer the more entries the
audit log has; plan the downtime accordingly.

### Upgrading to the setting for unregistered vaults

Migration 00044 adds an Organization setting: whether a Rotation binding may
be created on a vault that isn't registered, or moved to one, and the
connection Lookout reaches it with
([Unregistered vaults](setup/key-vault.md#unregistered-vaults)). Organizations
that exist, and their bindings, are unchanged: unregistered vaults stay
allowed, with the Entra connection of each app registration's own Entra
tenant. An Organization created from now on starts with Registered vaults
only.

Don't change the setting, or rely on it, until no old `api` or `worker` is
running. Neither knows it: an old `api` still lets bindings use unregistered
vaults whatever the setting says, records no connection on them, and creates
Organizations that allow them, and an old `worker` reaches every unregistered
vault with the app registration's own Entra tenant's connection.

### Upgrading to Key Vault connections

Migration 00045 adds Key Vault connections
([Key Vault connections](setup/key-vault.md#key-vault-connections)). It
changes nothing that exists.

What the API takes changes. Registering a Registered vault, changing one
(`PATCH`), and the setting for unregistered vaults name the connection as an
object, `{"kind": "entra", "id": "<Entra tenant's ID>"}` or `{"kind":
"key_vault", "id": "<Key Vault connection's ID>"}`. It's `connection` on a
vault, in place of `entraTenantId`, and `unregisteredVaultConnection` in the
setting, where `id` is in place of `entraTenantId`. A script that still sends the old fields gets 400 and changes nothing,
as does a browser tab that was open before the upgrade: change the script, and
reload the tab. A vault's connection, as the API returns it, gains `id`.

Don't add one until no old `api` or `worker` is running. Neither knows them:
an old `worker` fails the rotations of bindings on a Registered vault that's
reached with one, and reaches the unregistered vault of a binding that
recorded one with the Entra connection of its app registration's own Entra
tenant instead; an old `api` can't show such a vault, and lets a Team claim
the connection's app registration. For the same reasons, migrating down past
it is refused while one is in use.

### Upgrading to Key Vault connections' self-rotation

Migration 00046 lets Lookout rotate Key Vault connections' client secrets
itself ([Its client secret's rotation](setup/key-vault.md#its-client-secrets-rotation)).
It's on for each one you already have: once the new `worker` runs, it rotates
those whose Entra tenant is registered in the same Organization, when they're
due and the Entra connection may write to the app registration. For the rest,
it starts to email Organization admins that it can't, with Expiry warnings or
weekly reminders. Turn self-rotation off on a connection's card, or on a Key
Vault connection's page, to keep
replacing its client secret by hand.

Once `migrate` has run, the connections' app registrations count as managed,
though nothing rotates until the new `worker` runs: an old `worker` creates no
self-rotation for a Key Vault connection. If one has a self-rotation, because
the new `worker` created it, or someone turned it off or on through the new
`api`, an old `worker` queues looks at it too, and fails those it picks up,
with `unknown connection "key_vault"`, changing nothing; they're tried again,
and work once the new `worker` picks one up. Don't change the master
key until no old `worker` is running: one that starts while a Key Vault
connection's new client secret is pending under another key refuses to start,
with the same message, until a new one finishes it. A client secret entered
through an old `api` is kept, even in the middle of a rotation: at its next
look, within 15 minutes, the new `worker` drops a new client secret that was
pending, and starts afresh with the one entered. Until then the card shows the
old one's expiry.

### Upgrading to the propagation wait

Migration 00047 only adds columns. From then on, a rotation of a Rotation
binding waits 12 minutes before it writes to Key Vault
([Rotations and the propagation wait](#rotations-and-the-propagation-wait)):
set `LOOKOUT_ROTATION_PROPAGATION_WAIT` for `api` and `worker` first to choose
another time. The new `api` and `worker` queue rotations on the `rotations`
queue, which an old `worker` doesn't run: they run once the new `worker` does.

A deployment built from `main` that already runs with the default wait has it
rise from 10 to 12 minutes: set `LOOKOUT_ROTATION_PROPAGATION_WAIT=10m` for
`api` and `worker` to keep the old one.

If you go back to an older release, restore the backup, as
[above](#upgrading): that takes the jobs with it. If you run an older release
against the upgraded database instead, which isn't supported, it never runs the
jobs left on the `rotations` queue, and those stop it queueing other rotations
of the same bindings. Move them to the queue it runs, with both `worker`s
stopped, as the app role:

```sql
UPDATE river_job SET queue = 'default'
WHERE queue = 'rotations' AND state IN ('available', 'pending', 'retryable', 'running', 'scheduled');
```

`running` takes in those a `worker` was killed in the middle of, which are
rescued into the queue they were on, by the older release about an hour after
they began. The new
release runs the jobs of both queues, so moving them back isn't needed.

### Upgrading to the fallback to a connection's previous client secret

Migration 00048 lets Lookout keep a connection's previous client secret,
encrypted, for an hour after a self-rotation, and use it while Entra doesn't
accept the new one everywhere
([ADR-0014](adr/0014-previous-connection-client-secret-kept-for-an-hour.md)).
There's nothing to do. Until the new `api` and `worker` run, a self-rotation
keeps none, and calls from an old one don't fall back. A client secret entered
through an old `api` ends the fallback, as through a new one.

### Upgrading to Team default Key Vaults

Migration 00062 retires app registration defaults: a new Rotation binding
starts from its Team's defaults instead. For each Team whose app
registration defaults all name the same vault, that vault becomes the Team's
default Key Vault, unlocked, unless the Team has one already; the rest is
dropped, and the audit log records each one removed, with all it held, as
the system. No Rotation binding changes, and none rotates at another time.

The migration drops the table an old `api` reads, so upgrade with `api`
stopped:

1. [Back up](#backups) Postgres.
2. Stop `api`.
3. Run the new release's `migrate` to completion.
4. Start the new `api`, `worker` and `web`.

An old `api` that's still running fails to show an app registration's page,
to list what locking an Organization default would clear or Lock one, and to
release an app registration, from `migrate` finishing to its own restart.
`worker` doesn't read the table, so it may keep running.

With the Helm chart, `migrate` is a `pre-upgrade` hook, which runs while the
old `api` pods still serve. Scale `api` to none first, then run `helm upgrade`
with the same arguments as ever: it sets the chart's own replicas again, which
brings the new `api` up once `migrate` is done.

```sh
kubectl scale deployment <release>-api --replicas=0 -n <namespace>
```

If the `migrate` hook fails, the upgrade stops there and `api` stays at none:
scale it back up to the replicas you run, with
`kubectl scale deployment <release>-api --replicas=<n> -n <namespace>`, or
roll back with `helm rollback`, once you've seen why.

Or upgrade as usual, and expect those errors from the old `api` pods until
they're rolled.

### Upgrading to Rotation bindings that keep their numbers

A Rotation binding now has its own Lifetime, Rotation, Grace period and email
timings, and no change to a default, a Lock or the longest Lifetime changes
one that exists
([ADR-0016](adr/0016-bindings-keep-their-rotation-schedule.md)). Migration
00089 gives each one the values it uses that day, so none rotates at another
time. The exception is a binding that a lowered longest Lifetime had stopped:
it rotates again, with its own Lifetime.

The migration drops what an old `api` and `worker` read those values from.
From `migrate` finishing to their own restart, an old `api` fails to list app
registrations and to save some Rotation bindings, defaults and Transfers, and
an old `worker` starts no due rotation, email or clean-up; the new one does
them. A rotation already in progress can fail at its last step, with its
client secret written to Key Vault: the new `worker` finds it there and
records it. So upgrade as usual, and expect those errors until both are
replaced, or stop `api` and `worker` before step 3 of [Upgrading](#upgrading).

The API changes in ways its clients have to follow: a Rotation binding has
`schedule` and `defaults` in place of `overrides`, `effective` and `sources`,
and creating or changing one takes all five values, in `schedule`.

To move the bindings that exist to a new default, or to hold them to a Lock or
a lower longest Lifetime, open **Defaults** and press **Review them** under the
Organization defaults. Filter the list to the value, select all that match, and
**Update to current defaults…** with that value alone. The ones that become due
rotate as any due one does: they wait in the same queue, and each `worker`
rotates 25 at a time. The dialog says how many that is before you start.
Migration 00090 adds this action. Migrating back down past it deletes the
records of those it has done, not what they changed.

### Upgrading to separate database roles

A deployment set up before Lookout split its
[database roles](#database-roles) connects everything as one role, which
owns the tables: with Compose, the superuser `lookout`. Once upgraded,
`migrate` refuses to run until the app role exists, and `api` and `worker`
refuse to start as a role that owns tables. Upgrade once, with `api` and
`worker` stopped.

**With Docker Compose:**

1. [Back up](#backups) Postgres, and check out the new release.
2. Add `POSTGRES_OWNER_PASSWORD` and `POSTGRES_APP_PASSWORD` to `.env`: two
   new long random passwords, such as `openssl rand -hex 32` prints.
3. Stop `api` and `worker`, and recreate Postgres with the new settings. Its
   volume, and your data, stay.

   ```sh
   docker compose stop api worker
   docker compose up -d --wait --no-deps postgres
   ```

4. Create the roles, with the script a new volume runs, then hand the owner
   role Lookout's tables with the SQL below:

   ```sh
   docker compose exec postgres /docker-entrypoint-initdb.d/10-lookout-roles.sh
   docker compose exec -T postgres psql -v ON_ERROR_STOP=1 -U lookout -d lookout <<'SQL'
   <the SQL below>
   SQL
   ```

5. Start everything, with the same `docker compose up -d` you normally use.
   `migrate` now connects as `lookout_owner` and grants `lookout_app` its
   privileges, and `api` and `worker` connect as `lookout_app`.

A development stack whose data you don't need can start afresh instead:
`docker compose down --volumes`.

**With your own Postgres**, such as a managed one, where the role Lookout
used until now (`lookout_legacy` below) owns the database and its tables:

1. [Back up](#backups) Postgres, and stop `api` and `worker`.
2. Connect to Lookout's database with `psql` as an administrator that may
   create roles and databases and holds ADMIN OPTION on the legacy role. On
   Postgres 16 and later, that normally means the administrator that created
   the legacy role. Run everything below in that one session. First, act for
   the legacy role, which owns the database and its tables:

   ```sql
   -- The role Lookout connected as until now.
   \set legacy lookout_legacy
   GRANT :"legacy" TO CURRENT_USER;
   ```

   If Postgres refuses that, you lack ADMIN OPTION on the legacy role.
   Nothing has changed yet: connect as an administrator that has it, or a
   superuser, and start this step again.

3. Create the new roles, and act for the owner role too:

   ```sql
   CREATE ROLE lookout_owner LOGIN;
   CREATE ROLE lookout_app LOGIN;
   \password lookout_owner
   \password lookout_app
   -- Act for the owner role too, to hand it the tables.
   GRANT lookout_owner TO CURRENT_USER;
   REVOKE CREATE ON SCHEMA public FROM PUBLIC;
   GRANT USAGE, CREATE ON SCHEMA public TO lookout_owner;
   GRANT USAGE ON SCHEMA public TO lookout_app;
   ```

4. Run the SQL below, which hands the tables to `lookout_owner`.
5. Take the database from the legacy role too, since its owner owns schema
   `public` and could drop the audit log, and drop the legacy role:

   ```sql
   ALTER DATABASE :"DBNAME" OWNER TO CURRENT_USER;
   REVOKE :"legacy", lookout_owner FROM CURRENT_USER;
   -- Refused, changing nothing, if the role still owns anything.
   DROP ROLE :"legacy";
   ```

6. Set `LOOKOUT_MIGRATE_DATABASE_URL` for `migrate` and
   `LOOKOUT_DATABASE_URL` for `api` and `worker` to the new roles' URLs, run
   `migrate`, and start `api` and `worker`.

If Lookout connected as the administrator itself, skip the `GRANT` in step
2, leave `:"legacy",` out of the `REVOKE`, and skip the `ALTER DATABASE` and
`DROP ROLE`.

The SQL hands every table, view, sequence, function and type in the `public`
schema to `lookout_owner`:

```sql
DO $$
DECLARE
  o record;
BEGIN
  FOR o IN
    SELECT format('ALTER %s %s OWNER TO lookout_owner',
                  CASE c.relkind WHEN 'v' THEN 'VIEW' WHEN 'S' THEN 'SEQUENCE' ELSE 'TABLE' END,
                  c.oid::regclass) AS stmt
    FROM pg_class c
    WHERE c.relnamespace = 'public'::regnamespace
      AND c.relkind IN ('r', 'p', 'v', 'S')
      -- Sequences that belong to a column move with their table.
      AND NOT EXISTS (SELECT 1 FROM pg_depend d
                      WHERE d.classid = 'pg_class'::regclass AND d.objid = c.oid AND d.deptype IN ('a', 'i'))
    UNION ALL
    SELECT format('ALTER ROUTINE %s OWNER TO lookout_owner', p.oid::regprocedure)
    FROM pg_proc p WHERE p.pronamespace = 'public'::regnamespace
    UNION ALL
    SELECT format('ALTER TYPE %s OWNER TO lookout_owner', t.oid::regtype)
    FROM pg_type t WHERE t.typnamespace = 'public'::regnamespace AND t.typtype IN ('e', 'd')
  LOOP
    EXECUTE o.stmt;
  END LOOP;
END $$;
```

### Upgrading to leases that keep their length

Migration 00065 records, with each rotation's hold on its binding (its lease),
how long the hold lasts, from the wait of the `worker` that took it. From then
on, a `worker` with a shorter `LOOKOUT_ROTATION_PROPAGATION_WAIT` never takes
over a rotation that waits longer, and `api` shows it as rotating for as long
as it may run. A hold from before the migration lasts as long as one can, 70
minutes.

**Don't change `LOOKOUT_ROTATION_PROPAGATION_WAIT` in the rollout that applies
this migration.** An old `worker` doesn't record how long its holds last, so
while old and new ones run together, a new one may judge an old one's hold by
a shorter length. Upgrade first, then change the wait in a rollout of its own.

### Upgrading to the search extensions

Migration 00069 adds search, which needs two extensions that ship with
PostgreSQL: `pg_trgm` and `unaccent`. `migrate` connects as the owner role,
which may not create an extension, so each setup's bootstrap creates them as
the database superuser, beside the roles. A new install needs no extra step.
**An install whose bootstrap has already run needs them created once, by
hand, before upgrading.** If they're missing, the new release's `migrate`
stops before changing anything, and prints what to run. What happens then
depends on the setup:

- **With Docker Compose, Lookout is down until you fix it.** `docker compose
  up -d` recreates `api` and `worker` for the new release, and they wait for
  `migrate` to succeed, so they never start. So run the command first.
- **With the Helm chart, the old release keeps running.** `migrate` is a
  hook that runs before anything rolls out, so `helm upgrade` fails and
  changes nothing else.

| Your setup | What to do |
| --- | --- |
| Docker Compose, with the `postgres-data` volume you already have | Run [the Compose command](#search-extensions-with-docker-compose) once |
| Helm, with `database.roleSetup.enabled: true` | Nothing: the role setup Job creates them before `migrate`, on the upgrade. Its password Secrets must still hold the roles' current passwords, as it sets them again. On a managed PostgreSQL, allow both extensions first |
| Helm, with role setup off, its default | Run [the SQL](#search-extensions-on-your-own-or-a-managed-postgresql) once, or turn role setup on for this one upgrade, with the roles' current passwords |
| Your own PostgreSQL, set up from [Database roles](#database-roles) | Run [the SQL](#search-extensions-on-your-own-or-a-managed-postgresql) once |
| A managed PostgreSQL, such as Azure Database for PostgreSQL | Allow both extensions, then run [the SQL](#search-extensions-on-your-own-or-a-managed-postgresql) once |
| A new install of any of these | Nothing |

Both are safe to run twice, and the release you're running now ignores the
extensions, so run them before you upgrade, while it's still running.

00069 adds a column to `accounts`, `teams` and `app_registrations`, which
rewrites each table, and builds an index on each, in one transaction. It
holds an ACCESS EXCLUSIVE lock on all three until it commits, so nothing can
read or write members, Teams or app registrations meanwhile: sign-in, the
pages that list them and the sync all wait for it. It takes longer the more
rows they have, a few seconds at 200,000; plan the downtime accordingly.
00070 adds one more column to `accounts`, each member's name folded, which
rewrites that table the same way, under the same lock, and rebuilds the
indexes it already has, the trigram index among them; it builds no new one.
00074 does the same to `app_registrations`, each one's name folded: it
rewrites the table and rebuilds its indexes, the trigram index among them,
under an ACCESS EXCLUSIVE lock, so the sync and the pages that list app
registrations wait for it.

The extensions must be in schema `public`. If either is in another, as a
database administrator may have put it, `migrate` stops and says so; move it,
as a superuser, with `ALTER EXTENSION unaccent SET SCHEMA public;` (or
`pg_trgm`), and run `migrate` again.

#### Search extensions with Docker Compose

On the host that runs Compose, in the directory with `compose.yaml`, with
Postgres running (`docker compose up -d --wait --no-deps postgres` starts it
on its own, if it isn't):

```sh
docker compose exec -T postgres psql -U lookout -d lookout -c 'CREATE EXTENSION IF NOT EXISTS pg_trgm SCHEMA public; CREATE EXTENSION IF NOT EXISTS unaccent SCHEMA public;'
```

This runs `psql` inside the `postgres` container, as `lookout`, the
superuser that Compose's `POSTGRES_USER` names, connected to Lookout's
database, `lookout` (`POSTGRES_DB`). Both are set in `compose.yaml`, not
`.env`; if you edited them there, use yours. It prints `CREATE EXTENSION`
twice, and if they were there already, a notice that each is. Then upgrade as
usual.

#### Search extensions on your own or a managed PostgreSQL

Connect to Lookout's database, the one in `LOOKOUT_MIGRATE_DATABASE_URL`,
with `psql` as a superuser, or as the administrator that owns the database:
the one that ran the [Database roles](#database-roles) SQL. Not as
`lookout_owner` or `lookout_app`, which may not create extensions. Run:

```sql
CREATE EXTENSION IF NOT EXISTS pg_trgm SCHEMA public;
CREATE EXTENSION IF NOT EXISTS unaccent SCHEMA public;
```

On a managed PostgreSQL, allow both extensions first, as the service asks.
On Azure Database for PostgreSQL, add `pg_trgm` and `unaccent` to the
`azure.extensions` server parameter, keeping the extensions already in it;
its administrator login then runs the SQL. Other services have their own
way: see their documentation.

**With the Helm chart and role setup off**, you can instead set
`database.roleSetup.enabled: true` for this one `helm upgrade`, as
[Running on Kubernetes](#running-on-kubernetes) describes: the Job creates
the extensions as the administrator before `migrate` runs. **It also sets
both roles' passwords again**, from its two Secrets, so they must hold the
roles' current passwords, the ones in `secrets.migrateDatabaseUrl` and
`secrets.databaseUrl`; any other password locks `api`, `worker` and
`migrate` out. If you deleted those Secrets after the install, create them
again with those passwords. Turn role setup off again afterwards, and
delete the Secrets.

#### If `migrate` stopped for the search extensions

It changed nothing. Run the command it printed, then run `migrate` again:
with Compose, the same `docker compose up -d` as before, which also starts
`api` and `worker`, down until then; with the Helm chart, the same `helm
upgrade`.

## Backups

Back up three things, separately:

- **Postgres**, which holds everything Lookout knows: Organizations,
  Accounts, Teams, claims, Rotation bindings, Notes, the audit log, the
  encrypted connection client secrets, and the job queue. Use your managed
  database's backups, or `pg_dump`:

  ```sh
  docker compose exec -T postgres pg_dump -U lookout -Fc lookout > "lookout-$(date +%F).dump"
  ```

- **The master key**, kept apart from the database backups, since together
  they open the connection client secrets. Without it, a restored database
  works, but every Entra connection's, Mail connection's and Key Vault
  connection's client secret has to be entered again.
- **The deployment config**: your `.env` and override file, or Helm values, and
  the sign-in client secret, or a way to create a new one.

The client secrets Lookout rotates live only in your Key Vaults
([ADR-0002](adr/0002-client-secret-values-only-in-memory.md)); keep
soft-delete and purge protection on there. Lookout's copy of each Entra
tenant is rebuilt by sync, so it needs no backup of its own. Restoring an
older backup does lose what Lookout did since: a rotation it made after the
backup looks like a change made outside Lookout, so its binding may show as
broken, to be repaired from the Rotation binding's page.

A backup, or a snapshot you clone, taken in the middle of a rotation can hold
that rotation's attempt to create a client secret without the record that it
succeeded. The restored database then sees an attempt that never resolved,
and its first cleanup run's sweep would take the client secret that rotation
created, which the original deployment may be using, for an orphaned client
secret. So when you restore, or clone, set every Organization's **Orphan
handling** to **Report only** in the restored database before you start the
worker:

```sql
UPDATE organizations SET orphan_handling = 'report_only';
```

After the first cleanup run, ten minutes after the worker starts, check what
it reported, and set Orphan handling back to Delete, on each Organization's
defaults page, where you want it.

## Troubleshooting

**A command exits at start-up with `invalid configuration:`.** It lists every
setting that's wrong and how to fix it. Common ones:

| Message says                                                                   | Fix |
| ------------------------------------------------------------------------------ | --- |
| `LOOKOUT_DATABASE_URL is not set` or `is not a valid Postgres URL`             | Set a `postgres://` URL with a host, for `api` and `worker`. |
| `LOOKOUT_MIGRATE_DATABASE_URL is not set`                                      | Set the owner role's URL for `migrate`; see [Database roles](#database-roles). |
| `LOOKOUT_PUBLIC_BASE_URL is not set`                                           | Set it for `api`; real mode has no default. |
| `LOOKOUT_PUBLIC_BASE_URL is "http://…": use https`                             | Use `https`; plain HTTP works only for `localhost`. |
| `LOOKOUT_PUBLIC_BASE_URL is "…": set it to a URL with no path`                 | Drop any path, query or trailing segment: Lookout must be served at the root of its own host name. |
| `neither LOOKOUT_SIGNIN_CLIENT_SECRET nor LOOKOUT_SIGNIN_CLIENT_SECRET_FILE is set` | Set one, for `api`. |
| `both … and …_FILE are set`                                                    | Set only one of the pair. |
| `…_FILE is "…", which can't be read`                                           | Check the path, and that UID `65532` can read the file. |
| `no master key: set LOOKOUT_MASTER_KEY or LOOKOUT_MASTER_KEY_FILE`             | Real mode needs one for `api` and `worker`; see [step 2](#2-generate-the-master-key). |
| `master key version N isn't a base64-encoded 32-byte key`                      | Generate keys with `openssl rand -base64 32`. |
| `LOOKOUT_PLATFORM_OPERATORS has entries that aren't <tenant ID>:<object ID> pairs of GUIDs` | Check the format in [step 3](#3-name-the-first-platform-operator). |
| `LOOKOUT_TRUSTED_PROXIES has entries that aren't CIDRs`                        | Use CIDRs such as `172.16.123.0/24`, or single IP addresses, separated by commas. |
| `LOOKOUT_TRUSTED_PROXIES has "0.0.0.0/0", which trusts every address`          | List only your proxies' networks; see [Client IPs](#client-ips). |

**`docker compose up` fails with `Pool overlaps with other one on this
address space`.** Another Docker network, often a second Lookout stack on
the same host, already uses this stack's subnet: every stack started from a
main checkout uses `172.16.123.0/24` unless told otherwise. Give each stack
its own `LOOKOUT_COMPOSE_SUBNET`, such as `172.16.124.0/24`, in its `.env`,
then run `docker compose up` again. `LOOKOUT_TRUSTED_PROXIES` follows it by
default; if you set `LOOKOUT_TRUSTED_PROXIES` yourself, change the subnet in
it too.

**`can't reach Postgres`.** Check Postgres is running, and the host, port,
credentials and `sslmode` in `LOOKOUT_DATABASE_URL`, or for `migrate`,
`LOOKOUT_MIGRATE_DATABASE_URL`. With Compose, `password authentication
failed for user "lookout_owner"` (or `"lookout_app"`) usually means the
volume predates the database roles: see
[Upgrading to separate database roles](#upgrading-to-separate-database-roles).

**`api` or `worker` exits saying the database role `has more privileges than
api and worker need`.** It connects as a superuser, or as a role that owns
tables, the schema or the database, may create objects in the schema, or
could change the audit log, such as the owner role or the role Lookout used
before the split. The message says which. Point
`LOOKOUT_DATABASE_URL` at the app role; see [Database roles](#database-roles),
and [Upgrading to separate database roles](#upgrading-to-separate-database-roles)
for a deployment that predates them.

**`migrate` exits saying `the app role "lookout_app" doesn't exist`, or with
`must be owner of table`.** The database roles don't exist yet, or the
owner role doesn't own Lookout's tables: see
[Upgrading to separate database roles](#upgrading-to-separate-database-roles).
If you created the app role under another name, as
[Database roles](#database-roles) describes, set `LOOKOUT_DATABASE_APP_ROLE`
to it. Don't point it at the role Lookout used before the split: that role
owns the tables or the database, and `migrate` refuses it.

**Postgres rejects the password, or asks for one, with `passfile` set.**
Lookout's driver silently ignores a `passfile` it can't read, or with no
line matching the URL's host, port, database and user exactly, and then
connects with no password. Check UID `65532` can read the file, and that its
line matches the URL; `*` matches any value in a field. In the password, and
any other field, escape `:` as `\:` and `\` as `\\`.

**`relation "…" does not exist`, or `api` or `worker` exits saying to run
`lookout migrate`.** The schema is missing or behind: run `migrate` to
completion first.

**`worker` logs `can't decrypt an Entra connection's client secret`,
`can't decrypt a Mail connection's client secret` or `can't decrypt a Key
Vault connection's client secret`.** That connection's
client secret doesn't open with a verified key, so only that connection
stops working; the log line names its Organization, and its Entra tenant or
Key Vault connection. It was
likely tampered with, or restored from another deployment: an Organization
admin enters the connection's client secret again.

**`api` or `worker` exits with `isn't the key this deployment recorded`.**
Its keyring holds a different key for master key version N than the one the
deployment recorded a key check value for, at the time the message gives.
That recorded key is the one that counts, even if you generated the other
key: whichever `api` or `worker` started first with version N recorded it,
and may already have encrypted client secrets with it. **Don't discard the
keyring that opens it.** Find the `api` or `worker` that's running, or last
ran, without this error, and copy its keyring, unchanged, to every other
`api` and `worker`. Then restart them.

Only if nothing has been encrypted with version N yet, and you'd rather use
the other key, can you remove the recorded key check value instead. Stop
every `api` and `worker` first, so nothing encrypts with version N while you
check, then, connected as the owner role, confirm this returns 0:

```sql
SELECT (SELECT count(*) FROM entra_tenants WHERE client_secret_key_version = N)
     + (SELECT count(*) FROM mail_connections WHERE client_secret_key_version = N)
     + (SELECT count(*) FROM key_vault_connections WHERE client_secret_key_version = N)
     + (SELECT count(*) FROM connection_self_rotations WHERE pending_key_version = N);
```

If it does, run `DELETE FROM master_key_checks WHERE version = N;`, and start
everything with the same keyring. If it doesn't, keep the recorded key.

**`api` or `worker` exits with `isn't the key this deployment used`,
`master key version N, which LOOKOUT_MASTER_KEY doesn't list`, or `newer
than version N`.** Its keyring is wrong: its key for a version doesn't open
the client secrets already stored with that version, or it's missing a
version they use. It won't start rather than mark connections as broken or
encrypt values under the wrong key. Give `api` and `worker` the keyring that
saved them, with the original key for every version, and see
[Rotating the master key](#rotating-the-master-key).

**`FAKE MODE` in the logs.** `LOOKOUT_AZURE` is `fake`. Unset it, or set it to
`real`.

**`LOOKOUT_AZURE is fake, which lets anyone sign in`.** Fake mode is on, and
`LOOKOUT_PUBLIC_BASE_URL` isn't `localhost`. For a real deployment, set
`LOOKOUT_AZURE` to `real`. Compose defaults it to `fake`, so set it in
`.env`.

**The browser gets 502 or 504 on `/api/`.** `web` can't reach `api`. Check
`api` is running and ready, and that `LOOKOUT_API_UPSTREAM` and
`LOOKOUT_DNS_RESOLVER` are right; on Kubernetes, that the upstream is a fully
qualified name, and that your NetworkPolicies let `web` reach `api` on port
8081.

**Sign-in problems.** Entra reports some on its own page; Lookout's sign-in
page explains the rest, and `api` logs each as `sign-in failed`, with the
reason and Entra's error code.

| What you see                                                     | Fix |
| ---------------------------------------------------------------- | --- |
| Entra: `AADSTS50011`, the redirect URI doesn't match             | Register exactly `<LOOKOUT_PUBLIC_BASE_URL>/api/v1/auth/callback` as a **Web** redirect URI. `api` logs the one it uses at start-up. |
| Entra: `AADSTS50194` (not configured as multi-tenant) or `AADSTS700016` (application not found) | The sign-in app registration must accept accounts in any organizational directory, and `LOOKOUT_SIGNIN_CLIENT_ID` must be its client ID. |
| Entra: "Need admin approval"                                     | The person's tenant lets people consent only to apps from verified publishers, or not at all. Send one of its admins the tenant's admin-consent link from its page's **Details** tab (**Entra tenants**, then the tenant), or, for a tenant no Organization registers, build it with the tenant's ID; see [Sign-in from other Entra tenants](#sign-in-from-other-entra-tenants). |
| Lookout: sign-in failed, with `AADSTS7000215` in the log         | The sign-in client secret is wrong or expired. Use its **Value**, not its Secret ID. To replace it, see [Rotating the sign-in client secret](#rotating-the-sign-in-client-secret). |
| Lookout: couldn't reach Microsoft Entra                          | `api` can't reach `login.microsoftonline.com`. Check its egress and DNS. |
| Lookout: doesn't know you yet                                    | The person isn't a Platform operator or Organization member, has no pending Invitation to their UPN, and their Entra tenant isn't registered with **Users may sign in**. For the first operator, check `LOOKOUT_PLATFORM_OPERATORS` against [step 3](#3-name-the-first-platform-operator). |
| Lookout: signed in as a guest                                    | Sign in with a home-tenant account. Guest (B2B) accounts can't sign in. |
| Lookout: personal Microsoft accounts aren't accepted             | Use a work or school account. |
| Lookout: your browser didn't send back the cookie; `no sign-in attempt cookie` in the log | Sign-in started at an address other than `LOOKOUT_PUBLIC_BASE_URL`, or the browser blocked the cookie. Open Lookout at `LOOKOUT_PUBLIC_BASE_URL`, and check that the proxy in front of `web` passes the `Host` header through. |
| `api` warns that a proxy in front of Lookout is probably rewriting the `Host` header | The proxy in front of `web` sends a `Host` other than the one in `LOOKOUT_PUBLIC_BASE_URL`, the one the log names. Pass the browser's `Host` header through unchanged. |
| Lookout: too many sign-in attempts, and `api` logs `rate-limited a sign-in start` | That client IP started signing in more than about 10 times a minute; it can sign in again after the seconds shown. If the logged `client_ip` is a proxy's rather than the person's, add that proxy to `LOOKOUT_TRUSTED_PROXIES`: see [Client IPs](#client-ips). |

**Entra connection, Mail connection and Key Vault errors.** Each setup page
has a table of the messages Lookout shows and what to do:
[Entra connection](setup/entra-connection.md#4-register-the-entra-tenant-in-lookout),
[Mail connection](setup/mail-connection.md#troubleshooting) and
[Key Vault](setup/key-vault.md#what-each-pre-check-failure-means).

**Metrics.** `worker`'s `/metrics` exports `lookout_entra_sync_lag_seconds`
(seconds since each Entra tenant last synced), `lookout_rotations_total` and
`lookout_self_rotations_total` by outcome, `lookout_vault_checks_total` by
`kind` (`vault`, `connection`, or `entra_connection` for an Entra connection's
Key Vault token) and `outcome` (`passed` or `failed`), and the
Graph throttling counters
`lookout_graph_throttled_total` and `lookout_graph_throttle_wait_seconds_total`.
Alert on growing sync lag and on failed rotations.
