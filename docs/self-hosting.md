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
- [Rotating the master key](#rotating-the-master-key)
- [Upgrading](#upgrading)
- [Backups](#backups)
- [Troubleshooting](#troubleshooting)

## Architecture

Lookout ships as two images. `lookout-server` holds one Go binary that runs
as one of three commands, chosen by the container's argument. `lookout-web`
is nginx serving the React app.

| Container | Image and command                | What it does                                                                                                                                                                         | Port                               |
| --------- | -------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ---------------------------------- |
| `migrate` | `lookout-server` `migrate`       | Applies database migrations, then exits. Nothing else changes the schema, so it must finish before `api` and `worker` start.                                                         | none                               |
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
over HTTPS. Nothing calls in to Lookout except browsers.

Each server process serves `GET /healthz` (the process is up), `GET /readyz`
(it can query Postgres) and Prometheus `GET /metrics` on its listen address.
The `web` container proxies only `/api/`, so none of these is reachable
through it.

Lookout's features, briefly: it mirrors each registered Entra tenant's app
registrations into Postgres, lets Teams claim them, rotates their client
secrets into Key Vault through Rotation bindings, rotates its own connections'
client secrets (self-rotation), emails Teams and Subscribers about expiring,
rotated and failing client secrets, and sends Team and Organization digests.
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
loud warning at start-up when it's on.

### Server settings

"Commands" says which of `api`, `worker` and `migrate` use a setting. Every
command checks `LOOKOUT_DATABASE_URL`, `LOOKOUT_AZURE`, `LOOKOUT_LOG_LEVEL`,
both listen addresses and `LOOKOUT_KEY_VAULT_EXTRA_SUFFIXES`, even one it
doesn't use, and ignores the settings it doesn't check.

| Variable                           | Commands               | Required                                         | Default                                              | `_FILE` | Purpose |
| ---------------------------------- | ---------------------- | ------------------------------------------------ | ---------------------------------------------------- | ------- | ------- |
| `LOOKOUT_DATABASE_URL`             | all                    | Yes                                              | none                                                 | No      | Postgres connection string, `postgres://user:password@host:5432/lookout?sslmode=verify-full`. To keep the password out of it, see [Database password from a file](#database-password-from-a-file). |
| `LOOKOUT_AZURE`                    | all                    | No                                               | `real`                                               | No      | `real` or `fake`, as above. |
| `LOOKOUT_LOG_LEVEL`                | all                    | No                                               | `info`                                               | No      | `debug`, `info`, `warn` or `error`. Logs are JSON on stdout, with secrets redacted. |
| `LOOKOUT_API_LISTEN_ADDR`          | `api`                  | No                                               | `:8081`                                              | No      | The `host:port` the API, its health checks and its metrics listen on. |
| `LOOKOUT_WORKER_LISTEN_ADDR`       | `worker`               | No                                               | `:8082`                                              | No      | The `host:port` the worker's health checks and metrics listen on. |
| `LOOKOUT_KEY_VAULT_EXTRA_SUFFIXES` | `api`, `worker`        | No                                               | none                                                 | No      | Comma-separated Key Vault DNS suffixes, besides `vault.azure.net`, that Rotation bindings may use, for sovereign clouds, such as `vault.azure.cn,vault.usgovcloudapi.net`. Lookout calls no other Key Vault hosts. |
| `LOOKOUT_PUBLIC_BASE_URL`          | `api`, `worker`        | `api`, in real mode                              | none; `http://localhost:8080` in fake mode           | No      | The URL people open Lookout on, with no path, such as `https://lookout.contoso.example`. It must be `https`, except for `localhost`, because Lookout's cookies are Secure. `api` builds the sign-in redirect URI from it. `worker` uses it, if set, to link its emails back to Lookout: set it for both. |
| `LOOKOUT_SIGNIN_CLIENT_ID`         | `api`                  | In real mode                                     | none; a fake ID in fake mode                         | No      | The client ID (a GUID) of the [sign-in app registration](#1-create-the-sign-in-app-registration). |
| `LOOKOUT_SIGNIN_CLIENT_SECRET`     | `api`                  | In real mode, this or its `_FILE`                | none; unused in fake mode                            | Yes: `LOOKOUT_SIGNIN_CLIENT_SECRET_FILE` | A client secret of the sign-in app registration. Prefer the `_FILE` variant. |
| `LOOKOUT_PLATFORM_OPERATORS`       | `api`                  | No, but without one nobody can create an Organization | none; the fake sign-in page's seeded Platform operator in fake mode | No | Comma-separated `<tenant ID>:<object ID>` pairs: each [Platform operator](#3-name-the-first-platform-operator)'s home Entra tenant ID and object ID. |
| `LOOKOUT_TRUSTED_PROXIES`          | `api`                  | No                                               | none; the Compose network's subnet in Compose        | No      | Comma-separated CIDRs, such as `172.16.123.0/24`, of the proxies in front of `api`: the `web` container's nginx, and any reverse proxy in front of `web`. `api` takes a request's client IP from `X-Forwarded-For` only when the request comes from one of them; see [Client IPs](#client-ips). |
| `LOOKOUT_MASTER_KEY`               | `api`, `worker`        | In real mode, this or its `_FILE`                | none; a well-known key in fake mode                  | Yes: `LOOKOUT_MASTER_KEY_FILE` | The key that encrypts connection client secrets (of Entra connections and Mail connections) in Postgres with AES-256-GCM: a base64-encoded 32-byte key, or a [keyring](#rotating-the-master-key) of versioned keys. `api` and `worker` need the same value. Prefer the `_FILE` variant. |
| `LOOKOUT_FAKE_MAIL_SMTP_ADDR`      | `api`, `worker`        | No; fake mode only                               | `localhost:1025` (`mailpit:1025` in Compose)         | No      | The SMTP server, normally Mailpit, that fake mode delivers notification email to instead of Graph. Real mode ignores it: each Organization's Mail connection sends through Graph. |

**`_FILE` variants.** For the two settings that hold secrets, set either the
variable or its `_FILE` variant, never both. A `_FILE` variant names a file
holding the value; Lookout reads it once at start-up and ignores surrounding
whitespace, so a trailing newline is fine. Use it with Compose secrets or
Kubernetes Secret volumes, so the value isn't in the container's environment.
The file must be readable by the container's user: UID `65532` in the
`lookout-server` image.

#### Database password from a file

`LOOKOUT_DATABASE_URL` has no `_FILE` variant, but Lookout's Postgres driver
(pgx) honours the `passfile` connection parameter. Leave the password out of
the URL and point `passfile` at a
[`.pgpass`-format](https://www.postgresql.org/docs/current/libpq-pgpass.html)
file, one line of `host:port:database:user:password`:

```sh
LOOKOUT_DATABASE_URL='postgres://lookout@db.contoso.example:5432/lookout?sslmode=verify-full&passfile=/run/secrets/pgpass'
```

#### Client IPs

Anyone can start signing in, and each start saves a short-lived sign-in
attempt in Postgres, so `api` lets each client IP start signing in about 10
times a minute, in bursts of up to 20. Past that, it sends the browser back
to the sign-in page, which says how many seconds to wait, and answers an API
client that asks for JSON with 429 and `Retry-After`. Each `api` replica
counts on its own.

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
  Kubernetes, use the cluster's pod CIDR, and keep `api` unreachable from
  outside the cluster. Left unset, every client looks like `web`, and they
  all share one budget.
- **Behind another reverse proxy, add its address.** Caddy, `tailscale
  serve`, a load balancer or an ingress controller in front of `web` passes
  the client's address on in `X-Forwarded-For`, and `api` believes it only
  if the proxy is listed. Otherwise everyone behind that proxy shares one
  budget. In Compose, a proxy in the same project or on the host is already
  covered; to add another, set `LOOKOUT_TRUSTED_PROXIES` to the Compose
  subnet plus the proxy's address.

### Web image settings

The `lookout-web` image's nginx renders these into its config as it starts.

| Variable               | Default            | Purpose |
| ---------------------- | ------------------ | ------- |
| `LOOKOUT_API_UPSTREAM` | `http://api:8081`  | Where nginx proxies `/api/`. nginx resolves it with its own resolver, which ignores DNS search domains, so outside Compose use a fully qualified name. |
| `LOOKOUT_DNS_RESOLVER` | `127.0.0.11`       | The DNS server nginx resolves `LOOKOUT_API_UPSTREAM` with, every 10 seconds, so a recreated `api` is found at its new address. `127.0.0.11` is Docker's embedded DNS; on Kubernetes, use the cluster DNS service. |

### Development-only variables

[`compose.yaml`](../compose.yaml), [`.env.example`](../.env.example) and the
`mise` tasks also use variables the server never reads: `POSTGRES_PASSWORD`,
the host ports `LOOKOUT_WEB_PORT`, `LOOKOUT_POSTGRES_PORT`,
`LOOKOUT_MAILPIT_UI_PORT`, `LOOKOUT_MAILPIT_SMTP_PORT` and
`LOOKOUT_API_PORT`, the image tag `LOOKOUT_IMAGE_TAG` and build version
`LOOKOUT_VERSION`, the Compose network's subnet `LOOKOUT_COMPOSE_SUBNET`
(the `mise` tasks pick one per linked Git worktree, so stacks run side by
side don't clash), and the opt-in test variables `LOOKOUT_TEST_*`,
`LOOKOUT_DEV_*` and `LOOKOUT_E2E_*` that the [README](../README.md) describes.

## Setting up from scratch

You need:

- somewhere to run containers, and a Postgres 17 database (the Compose stack
  includes one);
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
their admins grants it once, at
`https://login.microsoftonline.com/<their tenant ID>/adminconsent?client_id=<client-id>`.

Lookout doesn't rotate the sign-in app registration's client secret, because
it reads it only from deployment config. Note its expiry. Once the app
registration's Entra tenant is registered in an Organization (step 6), you
can claim it with a Team, or subscribe to it, so Lookout emails an Expiry
warning before it expires. Then create a new client secret, update the file,
and restart `api`.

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
3. Optionally, adjust the **Organization defaults**, such as the rotation
   threshold, Lifetime and notification offsets.

To let other people in, invite them by their UPN (user principal name) on
the **Invitations** page; they accept on their Account page after signing
in. Invitations match the UPN only, never the email claim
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

A Rotation binding writes each new client secret into a Key Vault secret,
through the Entra connection of the app registration's Entra tenant.
[`docs/setup/key-vault.md`](setup/key-vault.md) covers it: use a vault in the
same Entra tenant, grant the connection's service principal **Key Vault
Secrets Officer** scoped to that vault only, and give both `api` and `worker`
a network path to it, including private endpoint DNS and the vault firewall.

### 9. Rotate your first client secret

1. Create a **Team** on the **Teams** page. You become its Team owner.
2. Find an app registration on the master list and **claim** it for the Team.
   You can claim it directly if your own Entra account is one of its Entra
   owners; otherwise the claim becomes a claim request for an Organization
   admin to approve ([ADR-0004](adr/0004-claims-require-entra-ownership.md)).
   In Owned-only mode, the Entra connection must also be one of its owners.
3. On the app registration's page, create a **Rotation binding** for one of
   its client secrets, with the vault URI and a Key Vault secret name. Lookout
   checks it can reach the vault, then rotates at once by default: a new
   client secret appears in Entra, its value appears in the Key Vault secret,
   and the old client secret is superseded, valid until it expires.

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
# Set before the first start: Postgres takes it only when it creates its volume.
POSTGRES_PASSWORD=<a long random password, such as openssl rand -hex 32 prints>
# The image tag to build or pull. Use the release you deploy.
LOOKOUT_IMAGE_TAG=1.0.0
LOOKOUT_VERSION=1.0.0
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
- **To use an external Postgres** instead, in the override file set
  `LOOKOUT_DATABASE_URL` under `environment` for `migrate`, `api` and
  `worker`, with `sslmode=verify-full` and a
  [`passfile`](#database-password-from-a-file) mounted as another secret; give
  `postgres` `profiles: [development]` so it doesn't start; and give `migrate`
  `depends_on: !reset {}`.
- **TLS terminates in front of `web`**, which publishes plain HTTP on
  `127.0.0.1:8080` for a proxy on the host. Whatever terminates TLS must serve
  the name in `LOOKOUT_PUBLIC_BASE_URL`; consider adding an HSTS header there.
- **Prebuilt images.** `compose.yaml` builds both images from your checkout,
  so check out the release tag you deploy. To pull the published
  `ghcr.io/joshslawrence/lookout-server` and `lookout-web` images instead, add
  `build: !reset null` and `pull_policy: missing` to `migrate`, `api`, `worker`
  and `web` in the override.

## Running on Kubernetes

Lookout needs no operator or chart. Run:

- `migrate` as a **Job** that must finish before `api` and `worker` roll out:
  with Helm, a `pre-install,pre-upgrade` hook; with Argo CD, a `PreSync` hook;
  with plain `kubectl`, apply it, wait for it, then apply the rest. A Job's
  pod template can't change, so give each release's Job its own name or
  delete the old one first.
- **A hook runs before the release's other resources exist**, so the Job's
  ConfigMap and Secret must exist first: create them beforehand, as below, or
  make them hooks too, with a lower `helm.sh/hook-weight` than the Job's (and
  `helm.sh/hook-delete-policy: before-hook-creation`, so upgrades replace
  them), or with Argo CD, an earlier `argocd.argoproj.io/sync-wave` in the
  same `PreSync` phase.
- `api` and `worker` as **Deployments**. Both are stateless; one replica of
  each is enough, and more are safe.
- `web` as a Deployment behind your ingress, which terminates TLS. Route
  everything to `web`: it proxies `/api/` to `api`. Don't expose `api`'s or
  `worker`'s ports outside the cluster, since they also serve `/metrics`.
- **Secrets as mounted files**, through the `_FILE` variables and the
  database `passfile`.

**nginx needs fully qualified names.** nginx resolves `LOOKOUT_API_UPSTREAM`
with its own resolver, which doesn't apply the pod's DNS search domains. Set
`LOOKOUT_API_UPSTREAM` to the Service's FQDN, such as
`http://lookout-api.lookout.svc.cluster.local:8081`, and `LOOKOUT_DNS_RESOLVER`
to the cluster DNS Service's IP:

```sh
kubectl -n kube-system get service kube-dns -o jsonpath='{.spec.clusterIP}'
```

A minimal example, in the `lookout` namespace, with Postgres outside the
cluster. Create the Secret from the files of steps 1 and 2, and a `.pgpass`
line for the database, so no secret is in a manifest or your shell history:

```sh
printf 'Database password: '; read -rs pw; echo
(umask 077 && printf 'db.contoso.example:5432:lookout:lookout:%s\n' "$pw" > secrets/pgpass); unset pw
kubectl -n lookout create secret generic lookout \
  --from-file=master-key=secrets/master_key \
  --from-file=signin-client-secret=secrets/signin_client_secret \
  --from-file=pgpass=secrets/pgpass
```

Then apply the rest. Replace the image tags, names and the resolver IP with
your own.

```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: lookout
  namespace: lookout
data:
  LOOKOUT_AZURE: real
  LOOKOUT_DATABASE_URL: postgres://lookout@db.contoso.example:5432/lookout?sslmode=verify-full&passfile=/etc/lookout/pgpass
  LOOKOUT_PUBLIC_BASE_URL: https://lookout.contoso.example
  LOOKOUT_SIGNIN_CLIENT_ID: 00000000-0000-0000-0000-000000000000
  LOOKOUT_SIGNIN_CLIENT_SECRET_FILE: /etc/lookout/signin-client-secret
  LOOKOUT_MASTER_KEY_FILE: /etc/lookout/master-key
  LOOKOUT_PLATFORM_OPERATORS: 00000000-0000-0000-0000-000000000000:00000000-0000-0000-0000-000000000000
  # The cluster's pod CIDR, which web reaches api from.
  LOOKOUT_TRUSTED_PROXIES: 10.244.0.0/16
---
apiVersion: batch/v1
kind: Job
metadata:
  name: lookout-migrate-1-0-0
  namespace: lookout
  annotations:
    # With Helm, run it before each install and upgrade.
    helm.sh/hook: pre-install,pre-upgrade
spec:
  backoffLimit: 3
  ttlSecondsAfterFinished: 86400
  template:
    spec:
      restartPolicy: Never
      securityContext: { runAsNonRoot: true, runAsUser: 65532, runAsGroup: 65532, fsGroup: 65532 }
      containers:
        - name: migrate
          image: ghcr.io/joshslawrence/lookout-server:1.0.0
          args: [migrate]
          envFrom: [{ configMapRef: { name: lookout } }]
          volumeMounts: [{ name: secrets, mountPath: /etc/lookout, readOnly: true }]
          securityContext:
            readOnlyRootFilesystem: true
            allowPrivilegeEscalation: false
            capabilities: { drop: [ALL] }
      volumes:
        - { name: secrets, secret: { secretName: lookout, defaultMode: 0440 } }
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: lookout-api
  namespace: lookout
spec:
  replicas: 2
  selector: { matchLabels: { app: lookout-api } }
  template:
    metadata: { labels: { app: lookout-api } }
    spec:
      securityContext: { runAsNonRoot: true, runAsUser: 65532, runAsGroup: 65532, fsGroup: 65532 }
      containers:
        - name: api
          image: ghcr.io/joshslawrence/lookout-server:1.0.0
          args: [api]
          envFrom: [{ configMapRef: { name: lookout } }]
          ports: [{ name: http, containerPort: 8081 }]
          readinessProbe: { httpGet: { path: /readyz, port: http } }
          livenessProbe: { httpGet: { path: /healthz, port: http } }
          volumeMounts: [{ name: secrets, mountPath: /etc/lookout, readOnly: true }]
          securityContext:
            readOnlyRootFilesystem: true
            allowPrivilegeEscalation: false
            capabilities: { drop: [ALL] }
      volumes:
        - { name: secrets, secret: { secretName: lookout, defaultMode: 0440 } }
---
apiVersion: v1
kind: Service
metadata:
  name: lookout-api
  namespace: lookout
spec:
  selector: { app: lookout-api }
  ports: [{ name: http, port: 8081, targetPort: http }]
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: lookout-worker
  namespace: lookout
spec:
  replicas: 1
  selector: { matchLabels: { app: lookout-worker } }
  template:
    metadata: { labels: { app: lookout-worker } }
    spec:
      securityContext: { runAsNonRoot: true, runAsUser: 65532, runAsGroup: 65532, fsGroup: 65532 }
      containers:
        - name: worker
          image: ghcr.io/joshslawrence/lookout-server:1.0.0
          args: [worker]
          envFrom: [{ configMapRef: { name: lookout } }]
          ports: [{ name: http, containerPort: 8082 }]
          readinessProbe: { httpGet: { path: /readyz, port: http } }
          livenessProbe: { httpGet: { path: /healthz, port: http } }
          volumeMounts: [{ name: secrets, mountPath: /etc/lookout, readOnly: true }]
          securityContext:
            readOnlyRootFilesystem: true
            allowPrivilegeEscalation: false
            capabilities: { drop: [ALL] }
      volumes:
        - { name: secrets, secret: { secretName: lookout, defaultMode: 0440 } }
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: lookout-web
  namespace: lookout
spec:
  replicas: 2
  selector: { matchLabels: { app: lookout-web } }
  template:
    metadata: { labels: { app: lookout-web } }
    spec:
      securityContext: { runAsNonRoot: true }
      containers:
        - name: web
          image: ghcr.io/joshslawrence/lookout-web:1.0.0
          env:
            - { name: LOOKOUT_API_UPSTREAM, value: "http://lookout-api.lookout.svc.cluster.local:8081" }
            - { name: LOOKOUT_DNS_RESOLVER, value: "10.96.0.10" }  # the kube-dns Service's IP
          ports: [{ name: http, containerPort: 8080 }]
          readinessProbe: { httpGet: { path: /, port: http } }
          securityContext:
            readOnlyRootFilesystem: true
            allowPrivilegeEscalation: false
            capabilities: { drop: [ALL] }
          # nginx writes only its pid, temp files and the rendered config.
          volumeMounts:
            - { name: tmp, mountPath: /tmp }
            - { name: cache, mountPath: /var/cache/nginx }
            - { name: conf, mountPath: /etc/nginx/conf.d }
      volumes:
        - { name: tmp, emptyDir: {} }
        - { name: cache, emptyDir: {} }
        - { name: conf, emptyDir: {} }
---
apiVersion: v1
kind: Service
metadata:
  name: lookout-web
  namespace: lookout
spec:
  selector: { app: lookout-web }
  ports: [{ name: http, port: 8080, targetPort: http }]
```

Point your Ingress, or Gateway API route, for `lookout.contoso.example` at
the `lookout-web` Service on port 8080, with TLS. In practice, keep the
Secret out of your manifests, for example with the Key Vault provider for the
Secrets Store CSI driver or External Secrets, and add resource requests,
NetworkPolicies allowing egress only to cluster DNS, Postgres, Entra, Graph
and your vaults, and a PodDisruptionBudget to suit your cluster.

## Rotating the master key

`LOOKOUT_MASTER_KEY` (or the file `LOOKOUT_MASTER_KEY_FILE` names) is a
keyring. A single base64 key is version 1. Several keys are written as
comma-separated `<version>:<base64 key>` entries, and the highest version
encrypts new values while every listed version can still decrypt. Each
stored client secret records the version that encrypted it.

1. Generate a new key, `openssl rand -base64 32`, and list it with a higher
   version alongside the current one: `2:<new key>,1:<old key>`. A plain key
   with no version is version 1.
2. Give `api` and `worker` the new value together, and restart both. Until
   both have it, one may encrypt with a key the other doesn't have yet, so
   expect a moment's errors if they restart minutes apart.
3. As `worker` starts, it re-encrypts ("reseals") every Entra connection's
   and Mail connection's client secret under the newest key, and logs how
   many it resealed. If it can't open one, it refuses to start and says which
   version is missing.
4. Before dropping the old key, check nothing still uses it. A self-rotation
   in progress keeps its pending value under the key it started with, and
   brings that key version back when it completes, so run this against
   Postgres and wait until it reports nothing:

   ```sql
   SELECT 'entra_tenants', count(*) FROM entra_tenants WHERE client_secret_key_version <> 2
   UNION ALL
   SELECT 'mail_connections', count(*) FROM mail_connections WHERE client_secret_key_version <> 2
   UNION ALL
   SELECT 'self_rotations', count(*) FROM connection_self_rotations WHERE pending_key_version <> 2;
   ```

   If a count isn't zero after a self-rotation finishes, restart `worker`
   again to reseal it.
5. Set the value to `2:<new key>` alone, and restart `api` and `worker`.

Keep the old key's backup until you've confirmed the new one works and a
database backup taken after step 4 exists: older database backups still need
the old key.

## Upgrading

1. Read the release notes.
2. [Back up](#backups) Postgres.
3. Run the new release's `migrate` to completion.
4. Roll out the new `api`, `worker` and `web`.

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
release's notes say to stop them first. `worker` refuses to start until
`migrate` has run. `GET /api/v1/meta` returns the running version.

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
  works, but every Entra connection's and Mail connection's client secret has
  to be entered again.
- **The deployment config**: your `.env` and override file, or manifests, and
  the sign-in client secret, or a way to create a new one.

The client secrets Lookout rotates live only in your Key Vaults
([ADR-0002](adr/0002-client-secret-values-only-in-memory.md)); keep
soft-delete and purge protection on there. Lookout's copy of each Entra
tenant is rebuilt by sync, so it needs no backup of its own. Restoring an
older backup does lose what Lookout did since: a rotation it made after the
backup looks like a change made outside Lookout, so its binding may show as
broken, to be repaired from the app registration's page.

## Troubleshooting

**A command exits at start-up with `invalid configuration:`.** It lists every
setting that's wrong and how to fix it. Common ones:

| Message says                                                                   | Fix |
| ------------------------------------------------------------------------------ | --- |
| `LOOKOUT_DATABASE_URL is not set` or `is not a valid Postgres URL`             | Set a `postgres://` URL with a host. |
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
credentials and `sslmode` in `LOOKOUT_DATABASE_URL`.

**Postgres rejects the password, or asks for one, with `passfile` set.**
Lookout's driver silently ignores a `passfile` it can't read, or with no
line matching the URL's host, port, database and user exactly, and then
connects with no password. Check UID `65532` can read the file, and that its
line matches the URL; `*` matches any value in a field. In the password, and
any other field, escape `:` as `\:` and `\` as `\\`.

**`relation "…" does not exist`, or `worker` exits saying to check that
`lookout migrate` has run.** The schema is missing or behind: run `migrate`
to completion first. (`worker` may report this while resealing, with a hint
about the master key; the missing schema is the cause.)

**`worker` exits with `sealed with master key version N, which isn't
configured`.** A connection client secret is encrypted under a key you've
dropped. Put that version back in the keyring, alongside the current one, and
see [Rotating the master key](#rotating-the-master-key).

**`FAKE MODE` in the logs.** `LOOKOUT_AZURE` is `fake`. Unset it, or set it to
`real`.

**The browser gets 502 or 504 on `/api/`.** `web` can't reach `api`. Check
`api` is running and ready, and that `LOOKOUT_API_UPSTREAM` and
`LOOKOUT_DNS_RESOLVER` are right; on Kubernetes, that the upstream is a fully
qualified name.

**Sign-in problems.** Entra reports some on its own page; Lookout's sign-in
page explains the rest, and `api` logs each as `sign-in failed`, with the
reason and Entra's error code.

| What you see                                                     | Fix |
| ---------------------------------------------------------------- | --- |
| Entra: `AADSTS50011`, the redirect URI doesn't match             | Register exactly `<LOOKOUT_PUBLIC_BASE_URL>/api/v1/auth/callback` as a **Web** redirect URI. `api` logs the one it uses at start-up. |
| Entra: `AADSTS50194` (not configured as multi-tenant) or `AADSTS700016` (application not found) | The sign-in app registration must accept accounts in any organizational directory, and `LOOKOUT_SIGNIN_CLIENT_ID` must be its client ID. |
| Entra: "Need admin approval"                                     | The person's tenant blocks user consent. One of its admins grants it at `https://login.microsoftonline.com/<tenant ID>/adminconsent?client_id=<client-id>`. |
| Lookout: sign-in failed, with `AADSTS7000215` in the log         | The sign-in client secret is wrong or expired. Use its **Value**, not its Secret ID. |
| Lookout: couldn't reach Microsoft Entra                          | `api` can't reach `login.microsoftonline.com`. Check its egress and DNS. |
| Lookout: doesn't know you yet                                    | The person isn't a Platform operator or Organization member, has no pending Invitation to their UPN, and their Entra tenant isn't registered with **Users may sign in**. For the first operator, check `LOOKOUT_PLATFORM_OPERATORS` against [step 3](#3-name-the-first-platform-operator). |
| Lookout: signed in as a guest                                    | Sign in with a home-tenant account. Guest (B2B) accounts can't sign in. |
| Lookout: personal Microsoft accounts aren't accepted             | Use a work or school account. |
| Lookout: too many sign-in attempts, and `api` logs `rate-limited a sign-in start` | That client IP started signing in more than about 10 times a minute; it can sign in again after the seconds shown. If the logged `client_ip` is a proxy's rather than the person's, add that proxy to `LOOKOUT_TRUSTED_PROXIES`: see [Client IPs](#client-ips). |

**Entra connection, Mail connection and Key Vault errors.** Each setup page
has a table of the messages Lookout shows and what to do:
[Entra connection](setup/entra-connection.md#4-register-the-entra-tenant-in-lookout),
[Mail connection](setup/mail-connection.md#troubleshooting) and
[Key Vault](setup/key-vault.md#what-each-pre-check-failure-means).

**Metrics.** `worker`'s `/metrics` exports `lookout_entra_sync_lag_seconds`
(seconds since each Entra tenant last synced), `lookout_rotations_total` and
`lookout_self_rotations_total` by outcome, and the Graph throttling counters
`lookout_graph_throttled_total` and `lookout_graph_throttle_wait_seconds_total`.
Alert on growing sync lag and on failed rotations.
