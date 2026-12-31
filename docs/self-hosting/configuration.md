# Configuration reference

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

## Server settings

"Commands" says which of `api`, `worker` and `migrate` use a setting. Every
command checks `LOOKOUT_AZURE`, `LOOKOUT_LOG_LEVEL`, both listen addresses,
`LOOKOUT_KEY_VAULT_EXTRA_SUFFIXES`, `LOOKOUT_ROTATION_PROPAGATION_WAIT` and
`LOOKOUT_PROJECT_LINKS`, even one it doesn't use, and ignores
the settings it doesn't check. `migrate` reads `LOOKOUT_MIGRATE_DATABASE_URL`
and never `LOOKOUT_DATABASE_URL`; `api` and `worker` the other way round.

| Variable                           | Commands               | Required                                         | Default                                              | `_FILE` | Purpose |
| ---------------------------------- | ---------------------- | ------------------------------------------------ | ---------------------------------------------------- | ------- | ------- |
| `LOOKOUT_DATABASE_URL`             | `api`, `worker`        | Yes, this or its `_FILE`                         | none                                                 | Yes: `LOOKOUT_DATABASE_URL_FILE` | Postgres connection string of the [app role](database.md), `postgres://lookout_app:password@host:5432/lookout?sslmode=verify-full`. `api` and `worker` refuse to start if the role could change the schema or the audit log. See also [Database password from a file](#database-password-from-a-file). |
| `LOOKOUT_MIGRATE_DATABASE_URL`     | `migrate`              | Yes, this or its `_FILE`                         | none                                                 | Yes: `LOOKOUT_MIGRATE_DATABASE_URL_FILE` | Postgres connection string of the [owner role](database.md), which owns the schema, `postgres://lookout_owner:password@host:5432/lookout?sslmode=verify-full`. Give it to `migrate` alone. |
| `LOOKOUT_DATABASE_APP_ROLE`        | `migrate`              | No                                               | `lookout_app`                                        | No      | The name of the app role, which `migrate` grants `api`'s and `worker`'s privileges to. |
| `LOOKOUT_AZURE`                    | all                    | No                                               | `real`                                               | No      | `real` or `fake`, as above. |
| `LOOKOUT_LOG_LEVEL`                | all                    | No                                               | `info`                                               | No      | `debug`, `info`, `warn` or `error`. Logs are JSON on stdout, with secrets redacted. |
| `LOOKOUT_API_LISTEN_ADDR`          | `api`                  | No                                               | `:8081`                                              | No      | The `host:port` the API, its health checks and its metrics listen on. |
| `LOOKOUT_WORKER_LISTEN_ADDR`       | `worker`               | No                                               | `:8082`                                              | No      | The `host:port` the worker's health checks and metrics listen on. |
| `LOOKOUT_KEY_VAULT_EXTRA_SUFFIXES` | `api`, `worker`        | No                                               | none                                                 | No      | Comma-separated Key Vault DNS suffixes, besides `vault.azure.net`, that Rotation bindings may use, for sovereign clouds, such as `vault.azure.cn,vault.usgovcloudapi.net`. Lookout calls no other Key Vault hosts. |
| `LOOKOUT_ROTATION_PROPAGATION_WAIT` | `api`, `worker`       | No                                               | `12m`; `30s` in fake mode                            | No      | How long a rotation of a Rotation binding holds a new client secret's value in the worker's memory before it writes it to Key Vault, so that Entra accepts it everywhere by the time an application reads it: a duration from `0`, which turns the wait off, to `30m`. See [Rotations and the propagation wait](#rotations-and-the-propagation-wait). Set the same for both. |
| `LOOKOUT_PUBLIC_BASE_URL`          | `api`, `worker`        | `api`, in real mode                              | none; `http://localhost:8080` in fake mode           | No      | The URL people open Lookout on, with no path, such as `https://lookout.contoso.example`. It must be `https`, except for `localhost`, because Lookout's cookies are Secure. `api` builds the sign-in redirect URI from it, and sign-in only works there: opened at any other address, the web app moves to this URL. `worker` uses it, if set, to link its emails back to Lookout: set it for both. |
| `LOOKOUT_SIGNIN_CLIENT_ID`         | `api`, `worker`        | `api`, in real mode                              | none; a fake ID in fake mode                         | No      | The client ID (a GUID) of the [sign-in app registration](../self-hosting.md#1-create-the-sign-in-app-registration). `worker` uses it, if set, to check which Entra tenants have [approved Lookout's sign-in](../self-hosting.md#sign-in-from-other-entra-tenants): set it for both. |
| `LOOKOUT_SIGNIN_CLIENT_SECRET`     | `api`                  | In real mode, this or its `_FILE`                | none; unused in fake mode                            | Yes: `LOOKOUT_SIGNIN_CLIENT_SECRET_FILE` | A client secret of the sign-in app registration. Prefer the `_FILE` variant. |
| `LOOKOUT_PLATFORM_OPERATORS`       | `api`                  | No, but without one nobody can create an Organization | none; the fake sign-in page's seeded Platform operator in fake mode | No | Comma-separated `<tenant ID>:<object ID>` pairs: each [Platform operator](../self-hosting.md#3-name-the-first-platform-operator)'s home Entra tenant ID and object ID. |
| `LOOKOUT_TRUSTED_PROXIES`          | `api`                  | No                                               | none; the Compose network's subnet in Compose        | No      | Comma-separated CIDRs, such as `172.16.123.0/24`, of the proxies in front of `api`: the `web` container's nginx, and any reverse proxy in front of `web`. `api` takes a request's client IP from `X-Forwarded-For` only when the request comes from one of them; see [Client IPs](#client-ips). |
| `LOOKOUT_MASTER_KEY`               | `api`, `worker`        | In real mode, this or its `_FILE`                | none; a well-known key in fake mode                  | Yes: `LOOKOUT_MASTER_KEY_FILE` | The key that encrypts connection client secrets (of Entra connections, Mail connections and Key Vault connections) in Postgres with AES-256-GCM: a base64-encoded 32-byte key, or a [keyring](rotating-secrets.md#rotating-the-master-key) of versioned keys. `api` and `worker` need the same value. Prefer the `_FILE` variant. |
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

### Database password from a file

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

### Client IPs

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
([ADR-0012](../adr/0012-member-directory-for-organization-admins.md)). Past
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

### Rotations and the propagation wait

Entra doesn't accept a new client secret everywhere at once: for up to
about 9 minutes, some sign-ins with it are refused at random. So a rotation of
a Rotation binding creates the client secret, then waits
`LOOKOUT_ROTATION_PROPAGATION_WAIT` before it writes the value to Key Vault,
holding it in the worker's memory alone
([ADR-0002](../adr/0002-client-secret-values-only-in-memory.md)). It doesn't wait
when the Key Vault secret has no version yet, or when the current client secret
is gone, has expired, or would before the wait ended. A Team owner or
Organization admin can skip the wait for one rotation
([key-vault.md](../setup/key-vault.md#reading-the-key-vault-secret-from-your-application)).

- **Set it for both `api` and `worker`.** `worker` waits, and holds the binding
  for as long as its own wait needs; `api` shows how long a rotation waits.
- **Rotations have their own queue**, `rotations`, where `worker` runs up to 25
  at once, so those that wait don't hold up syncs, cleanups or email. With the
  default wait that's about 125 rotations an hour. A waiting rotation holds no
  database connection, and reads one row every 5 seconds.
- **Let `worker` stop in its own time**
  ([Stopping and restarting](operations.md#stopping-and-restarting)). A rotation that's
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

## Web image settings

The `lookout-web` image's nginx renders these into its config as it starts.

| Variable               | Default            | Purpose |
| ---------------------- | ------------------ | ------- |
| `LOOKOUT_API_UPSTREAM` | `http://api:8081`  | Where nginx proxies `/api/`. nginx resolves it with its own resolver, which ignores DNS search domains, so outside Compose use a fully qualified name. |
| `LOOKOUT_DNS_RESOLVER` | `127.0.0.11`       | The DNS server nginx resolves `LOOKOUT_API_UPSTREAM` with, every 10 seconds, so a recreated `api` is found at its new address. `127.0.0.11` is Docker's embedded DNS; on Kubernetes, use the cluster DNS service. |

## Development-only variables

[`compose.yaml`](../../compose.yaml), [`.env.example`](../../.env.example) and the
`mise` tasks also use variables the server never reads: the Compose
Postgres's passwords `POSTGRES_PASSWORD` (its superuser, `lookout`),
`POSTGRES_OWNER_PASSWORD` and `POSTGRES_APP_PASSWORD` (see
[Database roles](database.md)), the host ports `LOOKOUT_WEB_PORT`,
`LOOKOUT_POSTGRES_PORT`, `LOOKOUT_MAILPIT_UI_PORT`,
`LOOKOUT_MAILPIT_SMTP_PORT`, `LOOKOUT_API_PORT` and `LOOKOUT_WORKER_PORT`, the image tag `LOOKOUT_IMAGE_TAG` and build version
`LOOKOUT_VERSION`, the Compose network's subnet `LOOKOUT_COMPOSE_SUBNET`
(the `mise` tasks pick it and the ports per linked Git worktree, so stacks run
side by side don't clash), and the opt-in test variables `LOOKOUT_TEST_*`,
`LOOKOUT_DEV_*` and `LOOKOUT_E2E_*` that
[CONTRIBUTING.md](../../CONTRIBUTING.md) describes.
The `mise` tasks also refuse to start a Compose project whose containers
another checkout started, as happens when worktrees share a
`COMPOSE_PROJECT_NAME`, because Compose would otherwise recreate them and
reuse that checkout's database. The check sees only containers: once the
other checkout runs `docker compose down` without `-v`, its volume, and so
its database, is still reused, so give each checkout its own project name.
