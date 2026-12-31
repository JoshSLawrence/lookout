<img src="assets/icon.svg" width="64" height="64" alt="">

# Lookout

Lookout is an open source, self-hosted app that tracks the client secrets on
Entra app registrations, assigns each app registration to a Team that owns it,
and rotates client secrets into Key Vault before they expire.

To run it for real, follow the self-hosting guide,
[`docs/self-hosting.md`](docs/self-hosting.md): it covers the Entra and
Exchange setup, every setting, Docker Compose and the Helm chart for
Kubernetes, master key rotation, upgrades and backups.
[`GLOSSARY.md`](GLOSSARY.md) defines the domain language and
[`docs/adr/`](docs/adr) records the decisions behind it.

## Status

Lookout is young. Until 1.0, a [release](https://github.com/JoshSLawrence/lookout-v3/releases)
can change settings or the API, so read its notes before you upgrade. Each
release publishes the container images `ghcr.io/joshslawrence/lookout-server`
and `ghcr.io/joshslawrence/lookout-web`, for amd64 and arm64.
To contribute, read [`CONTRIBUTING.md`](CONTRIBUTING.md); to report a
vulnerability, follow [`SECURITY.md`](SECURITY.md).

## Quick start

You need [mise](https://mise.jdx.dev/getting-started.html) and Docker.

```sh
git clone --filter=blob:none https://github.com/JoshSLawrence/lookout-v3.git
cd lookout-v3
mise trust              # once per clone: lets mise run this repo's tasks
mise install            # installs the pinned Go, Node, pnpm and tooling
mise run setup          # installs dependencies, pre-commit hooks and .env
```

`--filter=blob:none` leaves old versions of files, mostly screenshots, on
GitHub until a command needs them. That makes the download about a tenth of the
size.

Then run the stack, in fake mode, for development, either way:

- **From source:** `mise run dev` starts Postgres and Mailpit in Docker,
  applies migrations, and runs the API, worker and Vite dev server with
  reloading.
- **In containers:** `docker compose up` builds and runs everything.
  Stop it with `docker compose down`.

Either way, open <http://localhost:8080>. Mailpit's inbox is at
<http://localhost:8025>. In a linked Git worktree, `mise run dev` uses ports of
the worktree's own, and prints them
([several checkouts at once](CONTRIBUTING.md#several-checkouts-at-once)).

## Layout

| Path            | What's there                                                      |
| --------------- | ----------------------------------------------------------------- |
| `openapi.yaml`  | The API contract, and the source of truth for generated code      |
| `server/`       | The Go server: one binary with `api`, `worker` and `migrate` modes |
| `web/`          | The React web app (Vite, TanStack Router and Query, Tailwind)     |
| `compose.yaml`  | Postgres, migrate, api, worker, web and Mailpit                   |
| `compose.test.yaml` | Test-only override that publishes the API for Schemathesis     |
| `compose.scale.yaml` | Override for the scale demo, a fake-mode stack with a large Organization |
| `charts/lookout/` | The Helm chart, for Kubernetes                                  |
| `mise.toml`     | Pinned tool versions and every task                               |
| `mise-tasks/`   | The scripts behind the longer tasks                               |

## Tasks

Run `mise tasks` for the full list. The main ones:

| Task                    | What it does                                                        |
| ----------------------- | ------------------------------------------------------------------- |
| `mise run dev`          | Run the stack from source                                           |
| `mise run gen`          | Regenerate the Go server, TypeScript client and sqlc code           |
| `mise run lint`         | golangci-lint, ESLint, Prettier, Redocly, actionlint, zizmor, shellcheck, and helm lint and kubeconform on the chart |
| `mise run fmt`          | Format Go, web and shell code                                       |
| `mise run test`         | Go tests (with Postgres from Compose), web unit tests, shell helper tests and Compose hardening checks |
| `mise run audit`        | Known vulnerabilities: govulncheck, `pnpm audit` of the production dependencies and a Trivy scan of the built images |
| `mise run test:e2e`     | Playwright against the Compose stack in fake mode                   |
| `mise run test:e2e:update-snapshots` | Re-render the screenshot baselines in the pinned Playwright container; name spec files to re-render only theirs |
| `mise run test:e2e --update-snapshots --all` | Re-render every screenshot baseline, as after a deliberate change to the colour tokens |
| `mise run test:contract`| Schemathesis against the API in the Compose stack, in fake mode     |
| `mise run test:emails`  | Axe-check every email sample and screenshot a representative set, in the pinned Playwright container |
| `mise run email:samples`| Render every email sample, and a gallery page of them all, into `email-samples/` |
| `mise run demo:scale`   | Start the scale demo, a fake-mode stack with a large fake Organization, on <http://localhost:18600> ([see the UI at scale](CONTRIBUTING.md#see-the-ui-at-scale)) |
| `mise run secret-scan`  | Scan the whole commit history for secrets                           |
| `mise run notices`      | Write the third-party notices the images ship, into `third-party-notices/` |

Each image ships the licences of the third-party code it contains at
`/usr/share/doc/lookout/THIRD_PARTY_NOTICES`: the server image for the Go
modules in the binary, the web image for the packages in the bundle. The
image builds generate them, so they always match what's inside.

`mise run test:go` runs every Go test under the race detector, against a
Postgres of its own (`compose.go-test.yaml`) that doesn't wait for the disk, then
the performance tests again without it, when their budgets count. It leaves that
Postgres running, for the next time: stop it with
`docker compose --file compose.go-test.yaml down`, as `docker compose down` doesn't. CI runs it in
parts, as `mise run test:go --shard 1/3` and so on does locally; each part checks
that together they run every test once. Packages, and `go test`'s flags after
`--`, run only what they name, and `--changed` only what your changes could
affect ([run tests while you work](CONTRIBUTING.md#run-tests-while-you-work)).

`mise run test:emails` renders the email samples, runs axe on every one,
and compares a representative set, at 600 and 375 px in light and dark,
with the baselines in `web/e2e/__screenshots__/emails.spec.ts`, in the same
pinned Playwright container (linux/amd64) that renders them.
`mise run test:e2e` runs it last; in CI it's a job of its own, emails. After a
deliberate template change, run `mise run test:emails --update-snapshots`
and review the changed images before committing them.

The Playwright screenshot tests, tagged `@visual`, compare the key pages
with the baselines in `web/e2e/__screenshots__`. Their browser runs in a
pinned Playwright container as linux/amd64, locally and in CI, so the
baselines match everywhere. After a deliberate UI change, run
`mise run test:e2e:update-snapshots` and review the changed images before
committing them. After a deliberate change to the colour tokens, run
`mise run test:e2e --update-snapshots --all`, which rewrites every baseline:
a small change to every colour can stay inside the screenshots' tolerance.

CI runs the Playwright tests in four shards, each that needs one with a stack
of its own: a shard of only the component gallery's tests starts none.
`mise run test:e2e --shard 2/4` runs the second one, and `--workers` sets how
many tests run at once. Spec files, as in `mise run test:e2e key-vaults`, or
`--grep` run only what they match. `web/e2e/shard-seconds.json` says how long each spec
file takes, in seconds, to balance the shards. A file that isn't in it counts
by its number of tests, so it's safe to leave out, and no entry decides whether
a test runs: the e2e check fails unless the shards ran every test between them.
Update the entries when the shards' times drift apart, from CI's own runs,
with `mise run ci:shard-seconds`. Tests run beside each
other, in one file too, so each must make what it uses, with names from
`unique()`, or be in the visual project, whose tests run one after another.

`LOOKOUT_TEST_LIVE_ENTRA=1 mise run test:go ./internal/auth` also checks the
real Entra authority's discovery document and signing keys; it needs network
access to login.microsoftonline.com but no credentials.

Generated code is committed. After changing `openapi.yaml` or a SQL query,
run `mise run gen` and commit the result; CI fails if regenerating produces a
diff.

## Configuration

The server reads `LOOKOUT_*` environment variables and refuses to start, with
a message saying what to fix, if any are wrong. The
[configuration reference](docs/self-hosting.md#configuration-reference) lists
every one, with its default and whether it's required.

### Sign-in

Lookout signs people in with Entra only, through one **sign-in app
registration** per deployment
([ADR-0009](docs/adr/0009-entra-only-sign-in.md)):

a multi-tenant app ("accounts in any organizational directory") with only the
delegated `openid`, `profile` and `email` permissions and a **Web** redirect
URI of `<LOOKOUT_PUBLIC_BASE_URL>/api/v1/auth/callback`. The self-hosting
guide [explains how to create it](docs/self-hosting.md#1-create-the-sign-in-app-registration)
and [name the first Platform operator](docs/self-hosting.md#3-name-the-first-platform-operator)
in `LOOKOUT_PLATFORM_OPERATORS`.

Only `lookout api` reads the sign-in settings; `worker` and `migrate` start
without them. `LOOKOUT_PLATFORM_OPERATORS` is authoritative for the role it
grants: removing an Account from it takes that away when the API next starts
or the Account next signs in, and ends its sessions. Platform operators can
also grant the role to other Accounts in the operator console (`/platform`).
Those grants are separate: config changes never touch them, and the console
can't revoke a config-listed Platform operator.

Lookout admits someone at sign-in if they're a Platform operator, a member of
an Organization, have a pending Invitation addressed to their UPN (user
principal name, compared ignoring case), or their home Entra tenant is
registered to an Organization with "users may sign in" turned on. Signing in
that way doesn't make anyone a member: that still takes an Invitation.
Personal Microsoft accounts never
get in. Invitations match only the UPN, never the `email` claim: any tenant
admin can set a user's email to someone else's address, but Entra lets a
tenant give its members UPNs only in domains it has verified, and a domain
can be verified in only one tenant. Guest UPNs (`…#EXT#@…`) never match, and
guest (B2B) tokens can't sign in at all
([ADR-0010](docs/adr/0010-invitations-match-upn-only.md)).
Sessions live in Postgres behind an HttpOnly, Secure, SameSite=Lax cookie;
they end after 12 hours, or 2 hours unused. Each client IP may start signing
in about 10 times a minute, in bursts of up to 20; past that, the sign-in page
says how long to wait. `LOOKOUT_TRUSTED_PROXIES` says whose `X-Forwarded-For`
to believe: `web`'s nginx, and any reverse proxy in front of it
([Client IPs](docs/self-hosting.md#client-ips)).

Sign-in only works at `LOOKOUT_PUBLIC_BASE_URL`, where Entra sends people
back, so the web app moves there when it's opened at any other address, such
as `http://127.0.0.1:8080`. Without a session, it starts sign-in straight
away, so someone already signed in to Entra gets straight in. It shows the
sign-in page instead after **Sign out**, when there's a sign-in error to
explain, and when it already tried in that browser tab within the last
minute, so it can't loop.

Sign-in returns to the page it started from, such as a link to a Team, and
otherwise lands in the Default Organization. Someone with no Organizations
lands on their Account page, to accept an Invitation, or, as a Platform
operator, on a page that links to the operator console, to create one. The API
keeps the page to return to with the sign-in attempt in Postgres, and accepts
only a path of the web app: one leading `/`, no `//`, backslash, scheme or
control character, even percent-encoded, and nothing under `/api/`. It checks
the path again when sign-in finishes. If sign-in fails, the sign-in page keeps
it, so trying again still returns there. A page in an Organization the person
isn't a member of says it wasn't found, as it would if they'd opened it signed
in.

In fake mode, sign-in opens a fake sign-in page that lists
seeded identities instead: a Platform operator, someone whose Entra tenant
isn't registered, two people from another Entra tenant to invite
(`dana@fabrikam.example` and `robin@fabrikam.example`), someone whose email
claim copies Dana's address but whose UPN doesn't, and a personal Microsoft
account.

### Organizations

Organizations are the tenancy boundary
([ADR-0007](docs/adr/0007-organizations-from-day-one.md)). A Platform operator
creates each one in the operator console and becomes its first Organization
admin; being a Platform operator gives no access to any other Organization.
Organization admins invite people by email, as Organization members or
Organization admins, promote, demote and remove members, and read the
Organization's audit log. The member directory, with each member's role, last
sign-in and Teams, is theirs too; other members search members by name, email
or username, at most 20 at a time and about 30 searches a minute
([ADR-0012](docs/adr/0012-member-directory-for-organization-admins.md)).
Invitations expire after 14 days and can be resent or revoked, and the role
each gives can be changed until it's accepted. Lookout emails each one, with a
link to the Account page, where invitees accept it.

### Mail connection and notifications

Each Organization sends notification email through its own **Mail
connection** ([ADR-0003](docs/adr/0003-per-tenant-connections.md)): an app
registration with `Mail.Send`, limited by Exchange RBAC for Applications to
one shared mailbox. An Organization admin enters it on the Email page's Mail
connection tab and can send a test email from there;
[docs/setup/mail-connection.md](docs/setup/mail-connection.md) explains the
setup. Its client secret is encrypted with AES-256-GCM under
`LOOKOUT_MASTER_KEY` and never returned by the API.

Every notification goes through one pipeline. The change that causes it
records the event and its River job in the same transaction. The worker
then resolves the recipients, sends each person at most one email per
event, retries failures that might pass with backoff, and records every
delivery on the Email page's Deliveries tab. Each delivery is claimed before
it's sent, so it's sent at most once: one whose send was interrupted shows
"May have been sent" and isn't sent again. Events and deliveries are deleted
after 90 days, and each Organization can send 5 test emails a minute. In
fake mode, email goes to Mailpit
instead of Graph.

Some events come from the passage of time rather than a change. Every 5
minutes the worker fires those that are due: **Heads-up**, the heads-up
offset before a binding's current client secret expires, ahead of its
rotation; **Deletion warning**, the deletion-warning offset before a
superseded client secret expires, after which it's cleaned up, at once or when
its grace period has passed; and, for unmanaged client secrets, an **Expiry
warning** at each of the Organization's offsets and **Expired**. Each fires once
per client secret, event and offset, even across worker restarts and several
workers, and none fires for an offset that passed more than a day before Lookout
first saw the client secret, so connecting an Entra tenant, or upgrading an
existing install, doesn't flood anyone. Events
about a binding go to the Team's members and the binding's extra addresses;
unmanaged ones go to the claiming Team's members, if any. Under
`LOOKOUT_PUBLIC_BASE_URL`, an email about a binding opens that Rotation
binding's page, and an Expiry warning or Expired opens the app
registration's page.

**Digests** are scheduled summary emails, separate from the immediate ones.
A digest summarises, so it's the same size however busy the period was. A
**Team digest** covers a Team's claimed app registrations and goes to its
members; Team owners set it off, daily, weekly or monthly (the default is
weekly, Monday 08:00) on the Team's Notifications tab, in the Organization's
time zone, which Organization admins set on the Defaults tab. A monthly
digest on a day a month doesn't have, such as the 31st, goes out on that
month's last day. An **Organization
digest** covers the whole Organization; each member opts in on the
Organization's **Notifications** page, with their own cadence, time and time
zone. That page gathers everything Lookout emails them about the
Organization: their Organization digest, the Team digests of the Teams
they're on, and their Subscriptions; the footer of the email they get as
members links to it. Each digest starts with
**Needs attention**: what needs someone now, as things stand when it's built
(failing, Broken and paused Rotation bindings, unmanaged client secrets that
have expired or expire before the next digest, orphaned client secrets left
in Entra under Report only, and, in an Organization admin's Organization
digest, Entra and Mail connection problems), at most 5 lines, most severe
first, then soonest, then "And N more" with a link to the rest; or one line
saying nothing does. Then "since the last digest" counts rotations, cleanups,
rotation failures, expired client secrets, Broken bindings, app
registrations deleted in Entra and orphaned client secrets, once each
however many events there were, even if people were already emailed about
them; and "coming up before the next digest" counts scheduled rotations,
cleanups and expiries of unmanaged client secrets. Each count links to what
it counts: the Team's Activity, or the audit log for an Organization admin,
filtered to the count's action and the digest's exact period, or the master
list filtered to match. A
Team digest counts an event for the Team that claimed its app registration
when it happened. Every 5 minutes the worker sends the digests that are
due, once their period has been over for 2 minutes, so events that commit
late still land in it. Each period is sent once, even across restarts,
several workers and changes of clocks; a worker that was down sends one
digest covering what it missed, unless the digest's schedule changed
meanwhile and the change didn't keep that send time, when that digest waits
for the next send time; and the first one after a digest is turned on
covers from then. Changing a digest's schedule,
or the time zone it's in, never sends one straight away for a send time
that has already passed: the next goes out at the first send time after
the change, covering everything since the last one, and Send now sends one
sooner. A send time the old and new schedules share, such as Monday's 08:00
when a weekly Monday digest is made daily at 08:00 at 08:03 that Monday,
still sends its digest, once; a change to the Organization's time zone
doesn't keep one. A digest is sent whenever something needs attention;
it's skipped only when nothing happened, nothing is due and nothing needs
attention.

Every Organization's API lives under `/api/v1/orgs/{orgSlug}/`. One
authorization layer resolves the signed-in Account's membership for each of
those requests, and answers 404 to anyone who isn't a member, so an
Organization's existence never leaks.

The audit log is append-only: a Postgres trigger rejects every UPDATE,
DELETE and TRUNCATE on it. The API and worker connect as a database role that
may only insert into and read it, and owns no table, so it can't disable the
trigger; only `lookout migrate` connects as the role that owns the schema
(see [Database roles](docs/self-hosting.md#database-roles)). One migration,
00024, changes existing entries: inside its own transaction, as that role, it
disables the trigger to fill in each entry's related objects, then enables it
again before committing.

Each entry records, besides its target, the app registration, Team and Entra
tenant it relates to, so a rotation, which targets its Rotation binding, also
shows up under its app registration and Team. Organization admins filter the
audit log by date range, actor (an Account or the system), action or action
group, Team, app registration and Entra tenant, in any combination; the
action groups are defined once, in `server/internal/audit/actions.go`, and
listed at `GET /api/v1/orgs/{orgSlug}/audit/actions`. They can download what
the filters keep as CSV or JSON, such as for a compliance review: up to
10,000 entries a download, streamed from Postgres over one connection, with
CSV cells that a spreadsheet would run as formulas neutralised. Each API
process streams a quarter of its database pool's connections' worth of
downloads at once, and answers 429 past that, so downloads can't starve
other requests. Each download is itself audited, with its filters and how
many entries it held.

The whole audit log stays with Organization admins, but Team members read
the parts that concern them, as **Activity**, with the same filters less the
one each fixes. A Team's Activity, on its Team page, holds the entries
related to the Team, and every Team member can read it. An app
registration's Activity, on its page, holds every entry related to it over
its whole history, including from before the current claim; Team members of
the Team that claims it now can read it, so access follows the claim. Like
the Requests page, it shows them only their own Teams' claim requests and
their own, not another Team's request for the same app registration. To
anyone else in the Organization both answer 404.

### Teams

Any Organization member can create a Team and becomes its first Team owner.
Team owners add other Organization members as Team members or Team owners,
and Organization admins can act as a Team owner of any Team. Every member
sees every Team and its Team owners, but a Team's full member list is only
for its own Team members and Organization admins. Every Team keeps
at least one Team owner: demoting, removing or leaving as the last one, or
removing them from the Organization, needs a replacement named in the same
action. Organization admins can also transfer all of a member's Team
ownership to someone else, after a preview. Team changes lock the
Organization and read the acting Account's roles again inside the
transaction, and a deferred Postgres trigger refuses to commit a Team with no
Team owner.

### Entra tenants

Organization admins register each Entra tenant with its **Entra
connection**, a single-tenant app registration there
([ADR-0003](docs/adr/0003-per-tenant-connections.md)). Lookout detects the
connection's write mode, Tenant-wide or Owned-only, from the permissions
actually granted to it
([ADR-0005](docs/adr/0005-write-mode-detected-from-consent.md)). The worker
keeps a Postgres mirror of each Entra tenant's app registrations, client
secrets and certificates: a delta sync every 60 seconds, and a full sync
nightly ([ADR-0001](docs/adr/0001-postgres-mirror-of-entra.md)).
[`docs/setup/entra-connection.md`](docs/setup/entra-connection.md) explains
how to set a connection up.

In fake mode, an in-memory Graph stands in for Entra, seeded with three Entra
tenants: Contoso (Tenant-wide), Fabrikam (Owned-only) and Tailspin Toys
(read-only). The setup page lists their connections.

`LOOKOUT_TEST_LIVE_GRAPH=1 mise run test:go ./internal/entra ./internal/httpapi`
syncs a real Entra tenant through a real connection, read from
`LOOKOUT_DEV_TENANT_ID`, `LOOKOUT_DEV_CONN_CLIENT_ID` and
`LOOKOUT_DEV_CONN_CLIENT_SECRET`, then checks the master list's expiry filters
and refresh against it, the second time through the API. It changes nothing in
Entra.

The **master list** shows every app registration in the Organization's Entra
tenants to every Organization member, filtered, sorted and paged in Postgres,
with the filters in the URL so a filtered list can be shared. Under its name
it says how many Rotation bindings an app registration has, how many are
rotating now and how many need attention, as any member can see on its page.
Each app registration has a page with its Entra owners, client secrets,
certificates and Notes, and any member can refresh it from Entra, once every 10
seconds. App registrations deleted in Entra are flagged, and dropped 30 days
later.

### Rotation bindings

A Team owner of the claiming Team, or an Organization admin, binds one of a
claimed app registration's client secrets to a **Key Vault secret**: a
**Rotation binding** ([ADR-0002](docs/adr/0002-client-secret-values-only-in-memory.md),
[ADR-0006](docs/adr/0006-rotate-on-binding-creation.md)). Lookout checks it
can reach the vault first, and by default rotates at once: Graph
`addPassword` creates a new client secret, its value goes straight into the
Key Vault secret, expiring with it and tagged with the app, tenant and key
IDs, and the selected client secret is superseded. The value is only ever in
the worker's memory. If the Key Vault secret has a version already, which an
application may be reading, the rotation first waits about 12 minutes for Entra
to accept the new client secret everywhere, unless the application is failing
or someone has it written now
([why](docs/setup/key-vault.md#reading-the-key-vault-secret-from-your-application)).
A scheduler queues a rotation when a current client
secret comes within its rotation threshold; a River job, unique per binding
and holding a lease, rotates it. If the Key Vault write fails, Lookout
removes the new client secret from Entra and retries with backoff, unless Key
Vault may have written it after all, which Lookout checks by the tags; if Graph's
answer to `addPassword` is lost, Lookout finds what it created by name and
expiry and removes it. After 5 failures in a row, or the first once the
current client secret expires within 3 days, the binding is **failing**,
tried once an hour, and Rotation failed goes to the Team, its extra addresses
and every Organization admin. A Key Vault secret that holds another app
registration's client secret can't be bound, and one Lookout didn't write
needs confirming. Releasing waits for a rotation in progress. Vault URIs are
limited to `https://<name>.vault.azure.net/`, plus
`LOOKOUT_KEY_VAULT_EXTRA_SUFFIXES`.

The vault is a **Registered vault** shared with the Team, which an
Organization admin registers with the connection Lookout reaches it with, or
an unregistered one, by its URI, where the Organization allows those,
reached with the Entra connection of the app registration's own Entra
tenant or one an Organization admin chose. A new Organization allows only
Registered vaults
([ADR-0013](docs/adr/0013-vault-credential-from-registered-vault.md)). A
connection is an Entra connection, or a **Key Vault connection**, which only
reaches vaults and needs no Microsoft Graph permission. Lookout rotates both
kinds' client secrets itself, a Key Vault connection's if its Entra tenant is
registered too.
[`docs/setup/key-vault.md`](docs/setup/key-vault.md) explains the role and
network access Lookout needs on each vault, how to add a Key Vault
connection, and how to register a vault.

In fake mode, an in-memory Key Vault stands in, and vaults named
`lookout-fake-unreachable`, `lookout-fake-firewall`, `lookout-fake-forbidden`
and `lookout-fake-write-fails` fail as their names say. A Key Vault
connection gets a token with any client secret but
`lookout-fake-rejected-secret`.

`LOOKOUT_TEST_LIVE_GRAPH=1 LOOKOUT_TEST_LIVE_ROTATION=1 mise run test:go -- -run '^TestLiveRotation$' -timeout 30m ./internal/httpapi`
binds `lookout-test-03` to the vault in `LOOKOUT_DEV_KEY_VAULT_URI` and
rotates for real, checks the result in Entra and Key Vault, and removes what
it created.

`LOOKOUT_TEST_LIVE_SELF_ROTATION=1 mise run test:go ./internal/httpapi` creates
a temporary app registration, `lookout-e2e-selfrot-<random>`, in the tenant in
`LOOKOUT_DEV_TENANT_ID`, as the account the az CLI is signed in with (it must
be able to create app registrations and grant admin consent), registers it as an Owned-only Entra connection,
self-rotates its client secret, checks the new one works and a sync uses it,
and deletes the app registration again however the test ends.

`.env.example` lists the settings for local development. Each process serves
`/healthz`, `/readyz` and Prometheus `/metrics` on its listen address; the web
container proxies only `/api/` to the API.

## License

[MIT](LICENSE)

Microsoft, Azure and Microsoft Entra are trademarks of the Microsoft group of
companies. Lookout is not affiliated with or endorsed by Microsoft.
