# Troubleshooting

**A command exits at start-up with `invalid configuration:`.** It lists every
setting that's wrong and how to fix it. Common ones:

| Message says                                                                   | Fix |
| ------------------------------------------------------------------------------ | --- |
| `LOOKOUT_DATABASE_URL is not set` or `is not a valid Postgres URL`             | Set a `postgres://` URL with a host, for `api` and `worker`. |
| `LOOKOUT_MIGRATE_DATABASE_URL is not set`                                      | Set the owner role's URL for `migrate`; see [Database roles](database.md). |
| `LOOKOUT_PUBLIC_BASE_URL is not set`                                           | Set it for `api`; real mode has no default. |
| `LOOKOUT_PUBLIC_BASE_URL is "http://…": use https`                             | Use `https`; plain HTTP works only for `localhost`. |
| `LOOKOUT_PUBLIC_BASE_URL is "…": set it to a URL with no path`                 | Drop any path, query or trailing segment: Lookout must be served at the root of its own host name. |
| `neither LOOKOUT_SIGNIN_CLIENT_SECRET nor LOOKOUT_SIGNIN_CLIENT_SECRET_FILE is set` | Set one, for `api`. |
| `both … and …_FILE are set`                                                    | Set only one of the pair. |
| `…_FILE is "…", which can't be read`                                           | Check the path, and that UID `65532` can read the file. |
| `no master key: set LOOKOUT_MASTER_KEY or LOOKOUT_MASTER_KEY_FILE`             | Real mode needs one for `api` and `worker`; see [step 2](../self-hosting.md#2-generate-the-master-key). |
| `master key version N isn't a base64-encoded 32-byte key`                      | Generate keys with `openssl rand -base64 32`. |
| `LOOKOUT_PLATFORM_OPERATORS has entries that aren't <tenant ID>:<object ID> pairs of GUIDs` | Check the format in [step 3](../self-hosting.md#3-name-the-first-platform-operator). |
| `LOOKOUT_TRUSTED_PROXIES has entries that aren't CIDRs`                        | Use CIDRs such as `172.16.123.0/24`, or single IP addresses, separated by commas. |
| `LOOKOUT_TRUSTED_PROXIES has "0.0.0.0/0", which trusts every address`          | List only your proxies' networks; see [Client IPs](configuration.md#client-ips). |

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
[Upgrading to separate database roles](upgrading.md#upgrading-to-separate-database-roles).

**`api` or `worker` exits saying the database role `has more privileges than
api and worker need`.** It connects as a superuser, or as a role that owns
tables, the schema or the database, may create objects in the schema, or
could change the audit log, such as the owner role or the role Lookout used
before the split. The message says which. Point
`LOOKOUT_DATABASE_URL` at the app role; see [Database roles](database.md),
and [Upgrading to separate database roles](upgrading.md#upgrading-to-separate-database-roles)
for a deployment that predates them.

**`migrate` exits saying `the app role "lookout_app" doesn't exist`, or with
`must be owner of table`.** The database roles don't exist yet, or the
owner role doesn't own Lookout's tables: see
[Upgrading to separate database roles](upgrading.md#upgrading-to-separate-database-roles).
If you created the app role under another name, as
[Database roles](database.md) describes, set `LOOKOUT_DATABASE_APP_ROLE`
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
[Rotating the master key](rotating-secrets.md#rotating-the-master-key).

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
| Entra: "Need admin approval"                                     | The person's tenant lets people consent only to apps from verified publishers, or not at all. Send one of its admins the tenant's admin-consent link from its page's **Details** tab (**Entra tenants**, then the tenant), or, for a tenant no Organization registers, build it with the tenant's ID; see [Sign-in from other Entra tenants](../self-hosting.md#sign-in-from-other-entra-tenants). |
| Lookout: sign-in failed, with `AADSTS7000215` in the log         | The sign-in client secret is wrong or expired. Use its **Value**, not its Secret ID. To replace it, see [Rotating the sign-in client secret](rotating-secrets.md#rotating-the-sign-in-client-secret). |
| Lookout: couldn't reach Microsoft Entra                          | `api` can't reach `login.microsoftonline.com`. Check its egress and DNS. |
| Lookout: doesn't know you yet                                    | The person isn't a Platform operator or Organization member, has no pending Invitation to their UPN, and their Entra tenant isn't registered with **Users may sign in**. For the first operator, check `LOOKOUT_PLATFORM_OPERATORS` against [step 3](../self-hosting.md#3-name-the-first-platform-operator). |
| Lookout: signed in as a guest                                    | Sign in with a home-tenant account. Guest (B2B) accounts can't sign in. |
| Lookout: personal Microsoft accounts aren't accepted             | Use a work or school account. |
| Lookout: your browser didn't send back the cookie; `no sign-in attempt cookie` in the log | Sign-in started at an address other than `LOOKOUT_PUBLIC_BASE_URL`, or the browser blocked the cookie. Open Lookout at `LOOKOUT_PUBLIC_BASE_URL`, and check that the proxy in front of `web` passes the `Host` header through. |
| `api` warns that a proxy in front of Lookout is probably rewriting the `Host` header | The proxy in front of `web` sends a `Host` other than the one in `LOOKOUT_PUBLIC_BASE_URL`, the one the log names. Pass the browser's `Host` header through unchanged. |
| Lookout: too many sign-in attempts, and `api` logs `rate-limited a sign-in start` | That client IP started signing in more than about 10 times a minute; it can sign in again after the seconds shown. If the logged `client_ip` is a proxy's rather than the person's, add that proxy to `LOOKOUT_TRUSTED_PROXIES`: see [Client IPs](configuration.md#client-ips). |

**Entra connection, Mail connection and Key Vault errors.** Each setup page
has a table of the messages Lookout shows and what to do:
[Entra connection](../setup/entra-connection.md#4-register-the-entra-tenant-in-lookout),
[Mail connection](../setup/mail-connection.md#troubleshooting) and
[Key Vault](../setup/key-vault.md#what-each-pre-check-failure-means).

**Metrics.** `worker`'s `/metrics` exports `lookout_entra_sync_lag_seconds`
(seconds since each Entra tenant last synced), `lookout_rotations_total` and
`lookout_self_rotations_total` by outcome, `lookout_vault_checks_total` by
`kind` (`vault`, `connection`, or `entra_connection` for an Entra connection's
Key Vault token) and `outcome` (`passed` or `failed`), and the
Graph throttling counters
`lookout_graph_throttled_total` and `lookout_graph_throttle_wait_seconds_total`.
Alert on growing sync lag and on failed rotations.
