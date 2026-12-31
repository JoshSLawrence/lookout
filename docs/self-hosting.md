# Self-hosting Lookout

This guide takes you from nothing to a Lookout deployment that rotates its
first client secret into Key Vault. This page covers what runs, and setting up
from scratch. To look at Lookout first, [try it with sample data](try-it.md).

The examples use placeholders: `contoso` for your organization,
`lookout.contoso.example` for the address people open Lookout on, and
`00000000-0000-0000-0000-000000000000` for tenant, client and object IDs.
Replace them with your own.

**On this page**

- [Architecture](#architecture)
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

**The rest of the guide**

If a message from Lookout sent you here for a section that isn't on this page,
it's on one of these.

| Page | Read it to |
| --- | --- |
| [Running with Docker Compose](self-hosting/docker-compose.md) | Run Lookout on one host |
| [Running on Kubernetes](self-hosting/kubernetes.md) | Run it with the Helm chart |
| [Configuration reference](self-hosting/configuration.md) | Look up a setting |
| [Database roles](self-hosting/database.md) | Use your own or a managed Postgres |
| [Upgrading](self-hosting/upgrading.md) | Move to a new release |
| [Stopping, restarting and backups](self-hosting/operations.md) | Look after a deployment |
| [Rotating Lookout's own secrets](self-hosting/rotating-secrets.md) | Replace the sign-in client secret or the master key |
| [Troubleshooting](self-hosting/troubleshooting.md) | Find out what an error means |

## Architecture

Lookout ships as two images. `lookout-server` holds one Go binary that runs
as one of three commands, chosen by the container's argument. `lookout-web`
is nginx serving the React app. Each release publishes both, as
`ghcr.io/joshslawrence/lookout-server` and `ghcr.io/joshslawrence/lookout-web`, for
amd64 and arm64.

| Container | Image and command                | What it does                                                                                                                                                                         | Port                               |
| --------- | -------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ---------------------------------- |
| `migrate` | `lookout-server` `migrate`       | Applies database migrations, then exits. Nothing else changes the schema, so it must finish before `api` and `worker` start. It alone connects as the [owner role](self-hosting/database.md). | none                               |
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
[Stopping and restarting](self-hosting/operations.md#stopping-and-restarting)) and Prometheus
`GET /metrics` on its listen address.
The `web` container proxies only `/api/`, so none of these is reachable
through it.

The [documentation index](README.md) lists the pages on what Lookout does, and
[`GLOSSARY.md`](../GLOSSARY.md) defines the terms.

## Setting up from scratch

You need:

- somewhere to run containers, and a Postgres 17 database with Lookout's two
  [database roles](self-hosting/database.md) (the Compose stack includes one, and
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
[Rotating the sign-in client secret](self-hosting/rotating-secrets.md#rotating-the-sign-in-client-secret).

### 2. Generate the master key

Lookout encrypts the client secrets of its connections, which you enter in
steps 6 and 7, under a master key. Generate one, and keep a backup somewhere
safe and separate from your database backups: without it, every connection's
client secret has to be entered again.

```sh
(umask 077 && openssl rand -base64 32 > secrets/master_key)
```

Point `LOOKOUT_MASTER_KEY_FILE` at it, for both `api` and `worker`. The
Compose and Kubernetes pages use `secrets/master_key` and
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
to 3. See [Running with Docker Compose](self-hosting/docker-compose.md) or
[Running on Kubernetes](self-hosting/kubernetes.md). Then open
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
   ([the propagation wait](self-hosting/configuration.md#rotations-and-the-propagation-wait)).
