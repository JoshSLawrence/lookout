# Key Vaults: Registered vaults and Key Vault connections

Design proposal, approved 23 Nov 2026 with one change (D3). Mock screens:
[key-vaults-mock.html](key-vaults-mock.html)
(9 tabs; add `#all` to the URL to see them stacked).

Code references are `path:line` from `server/` or `web/` in this worktree. A sentence marked *(inference)* is my reasoning, not something I read in the code.

---

## 1. Summary

### The recommended model

1. **Registered vault** (new). An Organization admin registers a Key Vault once: a name, its vault URI, the **connection** Lookout reaches it with, and the Teams it is **shared with** (All Teams, or Selected Teams). A Rotation binding points at a Registered vault, and the vault decides the credential. The app registration's Entra tenant no longer does. This is what fixes B2C.
2. **A vault's connection is one of two things**: the **Entra connection** of any Entra tenant registered to the Organization (nothing new to set up), or a **Key Vault connection** (new, third kind of connection: an app registration and client secret that only reaches vaults).
3. **Unregistered vaults are off in new Organizations, and kept for existing ones.** An Organization setting says whether *new* bindings may use a raw vault URI, and which connection they use: the Entra connection of the app registration's own Entra tenant (the default, as today), or one connection an Organization admin picks. Each binding keeps the connection it was created or moved with, so changing the setting never changes an existing binding. Every existing binding is unregistered after the migration, untouched.
4. **Only vaults are shared, only with Teams, and only Organization admins manage vaults and connections.**

### Where I changed your idea, and why

| Your idea | Recommendation | Why |
|---|---|---|
| Share connections with Teams, as well as vaults | **Don't share connections at all.** A connection is used only through a Registered vault | "May use this connection" means "may write to every vault that credential can write". That is today's exposure (section 5), and sharing would turn it into a feature. Sharing a vault lends its connection for that one vault, which is the whole point |
| Raw FQDN, then pick a connection | **The admin picks one connection for all raw URIs**, in the Organization setting; the person creating a binding never picks one | Same reason. Letting every Team owner pair an arbitrary host with an arbitrary credential is sharing connections by another name |
| Team owners create connections and vaults | **Organization admins only** in v1 | Every connection in Lookout is admin-managed (GLOSSARY "Organization admin"; ADR-0003). A Team-owned credential needs an owner concept that survives Team deletion and members leaving, and lets a Team owner store credentials for any tenant in Lookout. Teams keep self-service through unregistered vaults while the Organization allows them |
| Share with Teams or users | **Teams only** | A binding belongs to an app registration a Team claims and rotates unattended; a person leaving would have no defined effect |
| Key Vault connection is the first thing to build | **Build Registered vaults first, on Entra connections.** The Key Vault connection is a later slice | B2C rotation is unblocked as soon as a vault can name *another registered tenant's* Entra connection. That needs no new sealed secret, reseal, key check, self-rotation or view change. The Key Vault connection then arrives as a least-privilege option, not a blocker |
| A vault host could be registered several times | **Once per Organization, and the URI can't be edited** | Two registrations of one host with different connections write the same secrets; it only makes the picker ambiguous. An immutable URI lets the database guarantee a binding's `vault_uri` matches its Registered vault |

### Decisions

Approved by the owner on 23 Nov 2026.

| # | Decision | Decided |
|---|---|---|
| D1 | Who manages vaults and connections | Organization admins only |
| D2 | Share connections, or only vaults | Only vaults |
| D3 | Raw URI path | Keep as "unregistered vault" behind an Organization setting, so existing users don't break. The setting also chooses the connection for raw URIs. Existing Organizations stay **Allowed**, with the app registration's own tenant's connection; new Organizations start **Registered vaults only**. Section 5 |
| D4 | May an Entra connection be a vault's connection | Yes, and ship that first; Key Vault connection in slices 5 and 6 |
| D5 | Unsharing a vault from a Team with bindings on it | Existing bindings keep rotating; the Team can't create or move one there. To stop them, delete the bindings |
| D6 | Nav placement | **Administration › Key Vaults** (admins only), not the main group |
| D7 | Terms | "Registered vault", "Key Vault connection", "Unregistered vault" (drafts in section 2) |
| D8 | Bulk "move these bindings onto the Registered vault" | Leave out of v1; show the list, move one at a time by editing |

### Biggest risks

- **Today's exposure is real and this is the chance to close it.** Any Team owner can aim a binding at any host the tenant's Entra connection can write (`internal/bindings/bindings.go:858-872`), and the only guards are the tag check and the Team owner's own overwrite confirmation (`bindings.go:883-890`).
- **Rotation uses one credential for Graph and the vault** (`internal/bindings/rotate.go:299-307`). Splitting it is small, but every advice string that says "Lookout's Entra connection" (`internal/azure/keyvault.go:187`) becomes wrong for a Registered vault.
- **A Key Vault connection has about a dozen plug-in points** (section 9.4). Missing one is silent: an unsealed-forever value after a master key rotation, or a connection app that a Team can claim and bind.
- **Removing an Entra tenant** must now be refused while a Registered vault uses its connection (`internal/entra/entra.go:569`).

---

## 2. Domain model and glossary (Q1)

"Key Vault" stays Azure's word. The thing in Lookout is a **Registered vault**. The nav item and page are "Key Vaults", like "Entra tenants".

Draft entries for `GLOSSARY.md`:

> **Registered vault**:
> A Key Vault that an Organization admin has registered to the Organization: a name, its vault URI, the connection Lookout reaches it with, and the Teams it's shared with. A Rotation binding that writes to it uses that connection, whichever Entra tenant its app registration is in. A vault URI is registered at most once in an Organization and can't be changed.
> _Avoid_: Key Vault object, vault connection, target
>
> **Shared with** (a Registered vault):
> Which Teams may create a Rotation binding on a Registered vault, or move one to it: **All Teams**, or **Selected Teams**. It is checked for the Team that claims the app registration, never for a person, and never stops a binding that already exists.
> _Avoid_: Vault access, permissions, grant
>
> **Key Vault connection**:
> An app registration and client secret that Lookout uses only to write Key Vault secrets in Registered vaults. It needs no Microsoft Graph permission, belongs to one Organization, is never shared with Teams, and its app registration can't be claimed by a Team.
> _Avoid_: Vault credential, service principal, Key Vault credential
>
> **Unregistered vault**:
> A vault that a Rotation binding writes to by vault URI alone. Lookout reaches it with the connection that the Organization's setting named when the binding was created or moved: the Entra connection of the app registration's own Entra tenant, or one connection an Organization admin chose. An Organization admin also chooses whether new bindings to unregistered vaults are allowed.
> _Avoid_: Raw vault, ad-hoc vault, FQDN

Edits to existing entries: **Entra connection** gains "It can also be the connection of a Registered vault in its Entra tenant." **Organization admin** gains "Key Vaults". **Self-rotation** gains the Key Vault connection (through the Entra connection of the same Entra tenant, like the Mail connection). **Rotation binding** says "which Registered vault, or vault URI, and Key Vault secret".

New ADR-0013, "A Rotation binding's vault credential comes from its Registered vault": amends ADR-0003's "can't be claimed or bound" list to include Key Vault connections and records D1 to D5.

---

## 3. Who may do what (Q2)

| Action | Organization admin | Team owner | Team member |
|---|---|---|---|
| Create, edit, test, remove a Key Vault connection | yes | no | no |
| Register, edit, share, test, remove a Registered vault | yes | no | no |
| See the Key Vaults page | yes | no | no |
| See a Registered vault's name and URI | all | those shared with a Team they belong to | same, on a binding |
| See a vault's connection | yes | no | no |
| Bind to a Registered vault | if shared with the claiming Team | if shared with the claiming Team | no |
| Bind to an unregistered vault | if the Organization allows | if the Organization allows | no |

On a binding, only the claiming Team's members and Organization admins see which vault it is, or that it's registered. So everyone else also gets one generic last error for every binding, whatever its vault, and the unverified warning only until its first rotation; a recipient of Rotation failed who is neither, nor an extra address the Team's email goes to, gets it without its error, whichever path reaches them; and a later Team's view of the app registration's Activity leaves out a former Team's vaults and rotation errors (slice 3).

Self-service against security: a Team that wants a new vault today needs someone in Azure to grant the Entra connection a role on it anyway (`docs/setup/key-vault.md` step 2), so an admin step in Lookout adds little friction. If Team-requested vaults are wanted later, the shape that fits is a **Request** an admin approves, like a Claim request. Not in v1.

Platform operators get nothing new.

---

## 4. Sharing (Q3)

**What "use" means.** Using a vault = creating a binding on it, or moving a binding to it. There is no "use" of a connection: a connection is reached only through a Registered vault, so sharing a vault lends its connection for that one host and nothing else.

**Where it's enforced.**

| Moment | Rule |
|---|---|
| Create a binding, or change its vault or secret name (`bindings.go:403`, `:512`) | The Team that claims the app registration must be shared the vault. Checked under the Organization lock that `lockManageable` already takes (`bindings.go:799`) |
| Each rotation | **Not re-checked.** The rotation needs only that the Registered vault and its connection still exist and work |
| Organization admin | **No bypass.** An admin acts as an owner of any Team, so the rule is still "is it shared with that Team"; the admin can share it first. One invariant, no hidden state |

**Why rotation doesn't re-check.** Unsharing is meant to stop a Team spreading further into a vault. An existing binding writes only its own, tag-checked secret name; stopping it causes an outage when the client secret expires. So unsharing freezes exposure rather than breaking production.

**What happens when things change.**

| Event | Effect |
|---|---|
| Vault unshared from a Team | Its bindings keep rotating. It can't create or move a binding there. The vault's page lists them as "no longer shared with" |
| Team deleted, claim released, app re-claimed by another Team | Releasing a claim already deletes its bindings (`internal/claims/claims.go:695-700`), so nothing references the vault afterwards; share rows cascade with the Team. The new Team starts clean and needs its own sharing |
| Team member leaves, or stops being Team owner | Nothing: sharing is per Team |
| Vault's connection changed | Allowed after a passing Test with the new connection, with a confirmation naming the bindings and Teams affected. The vault records when (`connection_changed_at`), and a binding last written before then shows a "not yet verified by a write" warning, which says an Organization admin changed how Lookout reaches the vault and not what to, until its next rotation. Its `vault_verified_at` is kept: it also arms the untagged-secret refusal, which must stay armed, as the vault and the secret are the same. A rotation that wrote with the old connection while it changed doesn't count as verifying the new one: its `vault_verified_at` is when it started, or when the connection changed if that's earlier, which still arms the refusal |
| Registered vault removed | Refused while any binding references it; the refusal counts them per Team |
| Connection removed (Key Vault connection, or an Entra tenant) | Refused while a Registered vault uses it |
| Connection breaks (expired secret, role removed) | Its bindings become **failing** through the existing path, with advice that names the vault |

---

## 5. Raw URI, and the confused deputy (Q4, Q8)

**Today.** A Team owner of any Team types any vault URI. Lookout, holding a credential the Team owner doesn't have, writes there if the tenant's Entra connection has a role on it. The Team owner can (a) create secrets in a vault they have no rights on, and (b) overwrite the latest version of a secret Lookout didn't write, after confirming the overwrite themselves (`bindings.go:883-890`). They can't read anything. This is an integrity and availability problem, not a disclosure one. `lookout-tenant-id` is written (`rotate.go:368`) and never read.

**With this design.**

- The connection is never a choice a Team owner makes. A raw URI means the connection the Organization's setting names.
- **A URI whose host is registered always resolves to that Registered vault.** So once an admin registers a sensitive vault and shares it with one Team, no other Team can newly bind to it by typing its URI. The refusal names no vault, connection or Team: "*{Team} can't bind to this vault. Ask an Organization admin.*" With `registered_only`, a typed URI that isn't a Registered vault's shared with the Team is refused with `unregistered_vaults_not_allowed`, the same whether or not it's registered. While unregistered vaults are allowed, a Team owner who types a host can still infer it's registered, because an unregistered one goes on to the pre-check. That is accepted: the host is one they already knew.
- The Organization setting **Unregistered vaults**: `allowed` or `registered_only`. With `registered_only`, every new binding and every move goes to a Registered vault shared with the Team. Existing unregistered bindings keep rotating and are listed for the admin (mock tab 1). New Organizations start `registered_only`.
- The setting's **connection for unregistered vaults**: the app registration's own tenant's Entra connection (the default), or one connection, an Entra connection from slice 4 and a Key Vault connection from slice 5. It's recorded on each binding when it's created, or its vault or secret name is changed, so neither changing the setting nor turning it off changes an existing binding. *Rejected*: reading the setting at each rotation. One click would then change the credential of every unregistered binding, and break those whose vaults the new connection has no role on.
- Choosing one connection lets every Team owner write to any unregistered host that connection can write, whichever tenant the app registration is in. The setting says so when it's chosen. An admin who wants less registers the vaults.
- A connection named by the setting, or recorded on a binding, can't be removed. As built: the bindings of the Entra tenant's own app registrations don't count, as they're removed with it; and the settings dialog still shows the connection while it has no effect, if the setting names one, so it can be let go.
- Options I rejected: a per-connection list of allowed hosts (that is a Registered vault by another name), and a connection chosen per binding, by anyone (an admin registers the vault instead, and it's then visible and audited).

**Still open inside a shared vault**: a Team it's shared with can overwrite an untagged secret after confirming. A per-vault "never overwrite a secret Lookout didn't write" switch would close it. Cheap, but not needed for B2C; left out of v1.

---

## 6. Existing bindings and defaults (Q5)

- Migration adds `rotation_bindings.registered_vault_id`, NULL for every existing row. NULL means: `vault_uri` with the Entra connection of the app registration's own tenant, which is exactly `rotate.go:299` today. **No existing binding changes credential, host, state or schedule.**
- Nothing ever attaches a binding to a Registered vault implicitly, including registering a host that existing bindings already use. Those bindings stay unregistered until someone edits them; the vault's page shows them (mock tab 5).
- `organizations.unregistered_vaults` is backfilled `allowed`, with the app registration's own tenant's connection (slice 4).
- As built in slice 4: a binding records nothing (NULL) when the setting names its app registration's own Entra tenant. That means the same, and recording it would refuse the removal of that Entra tenant, which removes the binding.
- The Entra connection stays a selectable connection for a Registered vault, chosen by an admin per vault. It is not shared with anyone.
- The app registration default's `vault_uri` (`00015_rotation_bindings.sql`, `app_registration_rotation_defaults`) keeps pre-filling; if it matches a Registered vault shared with the Team, the picker selects that vault.
- With no Registered vault shared and unregistered vaults allowed, the binding dialog is today's dialog, one Vault URI field. Deployments that don't adopt the feature see no change.

**Entra connection or Key Vault connection?**

| | Entra connection as the vault's connection | Key Vault connection |
|---|---|---|
| Setup | None | A second app registration, its secret, a role per vault |
| What one stolen secret can do | Create client secrets (Graph) *and* write vaults: today's position | Vault writes only; the Entra connection then needs no Azure role at all |
| Vault tenant must be registered in Lookout | Yes | No |
| Self-rotation | Existing | Through the same tenant's Entra connection if registered; otherwise by hand |

Recommend offering both; deployments that don't want a second app registration never see the difference.

---

## 7. Hosts, duplicates and edits (Q6)

- `registered_vaults` is unique on `(organization_id, vault_uri)`. `vault_uri` is the normalised form `ParseVaultURI` already produces (`internal/azure/keyvault.go:105-124`): https, lowercase host under `vault.azure.net` or a `LOOKOUT_KEY_VAULT_EXTRA_SUFFIXES` suffix (`internal/config/config.go:67`), trailing slash.
- It is parsed again on every use, so removing a suffix from the deployment makes the vault's bindings fail with the existing "Lookout no longer allows this vault URI" advice (`rotate.go:294-297`).
- The URI is immutable; to change it, register the new vault and move the bindings. Name, connection and sharing are editable.
- The same host may be registered in two Organizations. Lookout can't prevent it without leaking that it's registered elsewhere, each Organization needs its own working credential, and the `lookout-app-id` tag check still refuses a secret another app registration's rotation wrote.
- The existing unique index on `(organization_id, vault_uri, lower(key_vault_secret_name))` keeps one binding per secret across registered and unregistered bindings alike.

---

## 8. Verification, health and self-rotation (Q7)

**Test vault** (admin; also runs on register and on a connection change): `Check(vault, "lookout-connection-test")`, the existing version listing (`keyvault.go:308`). It proves a token, the network path, the firewall and read access; not write, as now (ADR-0006). No new Key Vault method, so `TestKeyVaultCanOnlyCheckAndSet` (`internal/azure/writescope_test.go:47`) stays as it is. Rate-limited per vault like Test connection (`internal/entra/entra.go:181`).

**Test connection** (Key Vault connection): obtain a Key Vault token. That is all that can be known without a vault.

**Health shown on a vault**: last test and its result; last successful write (max `last_rotated_at` of its bindings that have written to it, so not of one moved there that hasn't yet); count of failing bindings. No scheduled probing in v1: a broken vault already surfaces as failing bindings, which are Needs attention and are emailed to the Team and Organization admins. Scheduled checks came later, with [vault-health.md](vault-health.md).

**Proof on creating a Key Vault connection** (Q from the brief): a token is enough. Unlike registering an Entra tenant (`entra.go:140-176`), it claims nothing: it maps no sign-ins, mirrors nothing, and can do only what the vault's own role assignments allow, which the credential's holder could already do outside Lookout. So no admin-consent check, no global uniqueness, and its tenant need not be a registered Entra tenant. Refused: a client ID that is already an Entra connection's or the Mail connection's in the Organization (pick the Entra connection directly; keep mail separate per ADR-0003). As built in slice 5: the reverse is refused too, and the tenant ID and client ID never change. An identity is what a vault's role is granted to, so another one is another connection, which each vault is checked with before it's switched to it. Only the display name and client secret change; a new client secret leaves the vaults' bindings verified, as it's the same identity.

**Key Vault connection's own client secret**
- Unreadable handling, reseal and key check as for the other two (section 9.4).
- Self-rotation follows the Mail connection: through the Entra connection of the same Entra tenant. If that tenant isn't registered, the existing `no_entra_connection` block and `unseen` expiry status apply (`internal/selfrotation/selfrotation.go:98-100`): Lookout can't rotate it or know its expiry, and says so to admins.
- Its superseded client secrets are cleaned up by the existing self-rotation cleanup *(inference: I read the table design in `00017`, not the cleanup code)*.
- Problems join the Admin version of the Organization digest with the other connections' (`internal/digest/content.go:146-203`).

As built in slice 6, it follows the Mail connection's throughout, with these points:
- The new client secret must get Key Vault tokens, three in a row, rather than Graph ones, before the connection switches to it. No vault is called.
- A rotation changes no `version`, `client_secret_set_at` or `updated_at`: it isn't an Organization admin's change, so an edit open meanwhile isn't stale. A new name keeps the client secret it rotated to; a new client secret wins, even one saved through an `api` from before self-rotation: the row keeps when the client secret it's about was saved, and the worker starts afresh when the connection's differs.
- Its app registration is managed while its self-rotation is on, and its orphaned client secrets are listed with the connections' problems rather than the app registrations'.
- Its self-rotation is shown to Organization admins only: unlike the Mail connection's, even its status is left out of the app registration for anyone else. Members do see whether the app registration is managed, so whether self-rotation is on. Its audit entries relate to its Entra tenant and never its app registration, whose Activity a Team sees if it claims it once the connection's gone.
- As for the other connections, a blocked self-rotation and an unknown expiry aren't lines of the digest, as they can be how a connection is meant to stay: they're on the connection's card, and in the weekly reminders and Expiry warnings. The digest lists what's expiring, expired, failing, unreadable or orphaned.

No new Notification event and no change to the definition of Needs attention.

---

## 9. Backend (Q9)

### 9.1 Tables

```sql
-- slice 1
CREATE TABLE registered_vaults (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    name text NOT NULL CHECK (name <> '' AND length(name) <= 100),
    vault_uri text NOT NULL CHECK (vault_uri ~ '^https://[a-z0-9-]+(\.[a-z0-9-]+)+/$' AND length(vault_uri) <= 300),
    entra_tenant_id uuid NOT NULL,                -- nullable from slice 5, beside key_vault_connection_id
    shared_with_all_teams boolean NOT NULL DEFAULT false,
    created_by uuid REFERENCES accounts (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (entra_tenant_id, organization_id)
        REFERENCES entra_tenants (tenant_id, organization_id) ON DELETE NO ACTION,
    UNIQUE (organization_id, vault_uri),
    UNIQUE (id, organization_id),
    UNIQUE (id, organization_id, vault_uri)       -- target of the binding FK
);
CREATE UNIQUE INDEX registered_vaults_name_key ON registered_vaults (organization_id, lower(name));

CREATE TABLE registered_vault_teams (
    registered_vault_id uuid NOT NULL, team_id uuid NOT NULL, organization_id uuid NOT NULL,
    PRIMARY KEY (registered_vault_id, team_id),
    FOREIGN KEY (registered_vault_id, organization_id) REFERENCES registered_vaults (id, organization_id) ON DELETE CASCADE,
    FOREIGN KEY (organization_id, team_id) REFERENCES teams (organization_id, id) ON DELETE CASCADE  -- teams_organization_id_id_key, 00007_teams.sql:13
);

ALTER TABLE rotation_bindings ADD COLUMN registered_vault_id uuid,
    ADD FOREIGN KEY (registered_vault_id, organization_id, vault_uri)
        REFERENCES registered_vaults (id, organization_id, vault_uri) ON DELETE NO ACTION;
```

Deleting an Organization by hand (Lookout never does) must delete its bindings on Registered vaults first, as it must its claims today: the cascade reaches bindings only after the vaults' removal is checked.

The three-column foreign key means a binding's `vault_uri` can never disagree with its Registered vault, and a binding can never point at another Organization's vault.

```sql
-- slice 4. Existing Organizations and bindings keep the defaults; creating an
-- Organization sets registered_only.
ALTER TABLE organizations
    ADD COLUMN unregistered_vaults text NOT NULL DEFAULT 'allowed'
        CHECK (unregistered_vaults IN ('allowed', 'registered_only')),
    ADD COLUMN unregistered_vaults_version integer NOT NULL DEFAULT 1,
    ADD COLUMN unregistered_vault_entra_tenant_id uuid,   -- NULL: the app registration's own tenant's
    ADD FOREIGN KEY (unregistered_vault_entra_tenant_id, id)
        REFERENCES entra_tenants (tenant_id, organization_id) ON DELETE NO ACTION;
ALTER TABLE rotation_bindings
    ADD COLUMN vault_entra_tenant_id uuid,                -- NULL: the app registration's own tenant's
    ADD FOREIGN KEY (vault_entra_tenant_id, organization_id)
        REFERENCES entra_tenants (tenant_id, organization_id) ON DELETE NO ACTION,
    ADD CHECK (registered_vault_id IS NULL OR vault_entra_tenant_id IS NULL);
```

```sql
-- slice 5. Also adds registered_vaults.key_vault_connection_id, with a check
-- that a vault has exactly one connection, and unregistered_vault_key_vault_connection_id and
-- vault_key_vault_connection_id beside the slice 4 columns.
CREATE TABLE key_vault_connections (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    display_name text NOT NULL, tenant_id uuid NOT NULL, client_id uuid NOT NULL,
    client_secret_ciphertext bytea NOT NULL, client_secret_key_version integer NOT NULL,
    client_secret_set_at timestamptz NOT NULL DEFAULT now(),
    client_secret_unreadable_at timestamptz, client_secret_unreadable_reason text,
    UNIQUE (id, organization_id), UNIQUE (organization_id, tenant_id, client_id)
);
```

As built, also with `version`, `created_by`, `created_at` and `updated_at`; and the three columns are `registered_vaults.key_vault_connection_id`, `organizations.unregistered_vault_key_vault_connection_id` and `rotation_bindings.vault_key_vault_connection_id`. Migrating down is refused while one is in use.

Sealed with additional authenticated data `key-vault-connection:<id>`, beside `entra-connection:<tenant>` (`entra.go:301`) and `mail-connection:<org>` (`internal/mailconn/mailconn.go:93`).

### 9.2 The resolver seam

One function, used by the precheck, the rotation and Test vault:

```go
// package vaultcreds
type Target struct { OrganizationID, EntraTenantID uuid.UUID; RegisteredVaultID *uuid.UUID }
func For(ctx, q, keys, Target) (Resolved, error)
type Resolved struct { Credentials azure.Credentials; RegisteredVault string /* its name, for advice */ }
// Slice 4 adds the connection recorded on an unregistered binding, and slice 5
// Ref, which says which connection one is: its kind and ID, as a Key Vault
// connection can be in the same Entra tenant as an Entra connection.
```

- `bindings.go:859-872` (precheck) calls it instead of `GetEntraTenant` + `OpenCredentials`.
- `rotate.go:299-307`: `tg := r.graph.Tenant(appTenantCreds)` unchanged; `kv := r.keyVault.Tenant(resolved.Creds)`. Read after the lease is taken, so an admin's connection change applies to the next rotation.
- `azure.KeyVaultClient.Tenant` already signs in at `creds.TenantID` (`keyvault.go:286`) and keys its token cache by tenant, client, secret and scope (`keyvault.go:275`), so no client change.
- Cleanup, the orphan sweep and state re-reads are Graph only (`cleanup.go:154`, `orphans.go:76`, `state.go:198`) and don't change.
- Advice (`AdviceFor`) takes the Registered vault's name, and never names its connection, as Teams see it. For an unregistered vault it's unchanged until slice 3, which adds "Ask an Organization admin to register it with a connection from the vault's own Entra tenant" to `KeyVaultWrongTenant`.

### 9.3 API (OpenAPI first, ADR-0008)

| Method and path under `/api/v1/orgs/{orgSlug}` | Who |
|---|---|
| `GET, POST /key-vaults` | admin |
| `GET /teams/{teamId}/key-vaults` | that Team's members and Organization admins: `{id, name, vaultUri, allTeams}` of vaults shared with that Team, and `unregisteredVaultsAllowed`. A route of its own rather than `GET /key-vaults?teamId=`, as that response names connections |
| `GET, PATCH, DELETE /key-vaults/{vaultId}` | admin; GET includes counts per Team and up to 200 of the bindings at its URI, unregistered ones first |
| `POST /key-vaults/{vaultId}/test` | admin, rate-limited |
| `GET, POST /key-vault-connections`, `GET, PATCH, DELETE /key-vault-connections/{id}`, `POST …/test`, `PUT …/self-rotation` | admin (slices 5, 6) |
| `GET, PATCH /key-vault-settings` `{unregisteredVaults, unregisteredVaultConnection, version}`; GET adds `unregisteredBindingCount` | admin |
| `GET /unregistered-vaults`: up to 200 vault URIs that unregistered bindings use, most used first, with the totals. Not under `/key-vaults`, where `{vaultId}` would answer its other methods | admin |
| Binding create and update (`openapi.yaml:3343`, `:3440`) | body takes `registeredVaultId` **or** `vaultUri`; response adds `registeredVault: {id, name} \| null` |

New errors: `vault_not_available` (403: not shared, unknown, or a registered host typed as a URI: one code, one message), `invalid_vault` (400: both or neither of `registeredVaultId` and `vaultUri`), `binding_changed` (409, for a vault registered, or a typed one's registration removed, while it was checked, as for a binding moved meanwhile), `unregistered_vaults_not_allowed`, `key_vault_registered`, `key_vault_name_taken`, `key_vault_changed` (its `version`, which counts the changes to its name, connection and sharing and which every change sends back, isn't the one the admin saw, or the connection changed while it was checked), `settings_changed` (409, the setting's `version`, as the Allowed domains'), `key_vault_in_use`, `connection_in_use`. To a non-admin, `/key-vaults/{vaultId}` answers 403 whatever the ID.

As built in slice 5: a connection is `{kind: "entra" | "key_vault", id}` wherever one is named, so registering and changing a vault take `connection` rather than `entraTenantId`, and responses add `entraTenantId`, the Entra tenant it signs in to. `GET /key-vault-connections` also lists the Entra connections with what uses them. New errors: `key_vault_connection_exists`, `key_vault_connection_name_taken`, `key_vault_connection_changed` (its `version`), `client_id_in_use` (an Entra connection's, the Mail connection's or a Key Vault connection's client ID), `app_registration_claimed` and `connection_failed`, as for other connections. Test connection adds the one Key Vault method `CheckToken`, which asks Entra for a token and calls no vault.

### 9.4 Plug-in points for a Key Vault connection (slices 5, 6)

| Where | What to add |
|---|---|
| `internal/reseal/reseal.go:36-40` | a `ResealSecrets` for it in the list |
| `internal/db/queries/reseal.sql` `ListSealedKeyVersions` | a `UNION` arm |
| `internal/keycheck/keycheck.go:167-170` | a `TallySecrets` |
| The reseal coverage test ("seeds every sealed column it finds", `reseal.go:21-24`) | will fail until the above exist: keep it that way |
| `00022`-style unreadable columns, mark and clear | as `mailconn/reseal.go:95-112` |
| `connection_self_rotations.connection` check (`00017`) and `internal/selfrotation` (`selfrotation.go:45`, `rotate.go`, `reseal.go`) | a `key_vault` kind, its pending-secret AAD, its Graph identity |
| `app_registration_view` (`00013_claims.sql:93`, recreated by later migrations) | `is_key_vault_connection` |
| `internal/claims/claims.go:287`, `internal/bindings/settings.go:162`, `internal/bindings/rotate.go:984` | refuse claim and bind, with `ErrConnectionApp` |
| Attention views (`00034`, `00036`) | exclude it from Expired client secrets. As built in slice 5, its orphaned client secrets still counted with the app registrations', until slice 6 listed them with the connections' own problems |
| `internal/httpapi/appregistrations.go:324-331`, `internal/httpapi/selfrotation.go:52-62` | badge and self-rotation view |
| `internal/audit/actions.go` (`GroupConnections`), `internal/digest/content.go:146-203` | audit actions, connection problems |
| `internal/azure/credential_leak_test.go` | a case for its token errors |

### 9.5 Security checklist (Q8)

- **SSRF**: the host comes only from `ParseVaultURI`; `TestVaultURIOnlyFromParse` (`writescope_test.go:481`) keeps holding because Registered vaults store the parsed form and re-parse it. The authority is deployment config (`keyvault.go:208`), the tenant ID is a UUID that is path-escaped (`keyvault.go:286`), the scope derives from the allowed suffix (`keyvault.go:90`), and redirects are never followed (`keyvault.go:235-248`). A Key Vault connection adds no free-text host.
- **Cross-Organization**: every new table carries `organization_id` with composite foreign keys.
- **Credential never returned**: responses carry `clientSecretSetAt` only, as today.
- **Audit**: `key_vault.registered / updated / shared / unshared / connection_changed / removed`, `key_vault_connection.created / updated / client_secret_replaced / removed`, `key_vault_settings.updated`; binding create and update record the Registered vault. They're an action group of their own, Key Vaults. Team Activity shows share and unshare for that Team, and never names the connection; All Teams turned on or off is one entry in no Team's Activity, and while it's on, the share rows only remember the Teams last selected, sharing with nobody. When All Teams ends, or the vault is removed, each remembered Team not selected again is recorded as losing it, and one selected again kept it all along. Removing a vault records an unshare for each Team it was shared with. The Organization audit log shows everything.
- **Error leakage**: one message for not-shared, unknown and registered-host-as-URI. Failing-binding advice shown to a Team names the vault and says to ask an admin; the connection's name and client ID appear only for admins.
- **Rate limiting**: Test vault and Test connection per object. *(Not verified: whether binding prechecks are rate-limited today.)*

### 9.6 Tests worth naming

- Every existing bindings test passes unchanged after slice 1 (the compatibility proof).
- Resolver: NULL vault uses the app's tenant; `entra` vault uses that tenant's connection even when the app is in another tenant; `key_vault` uses the connection.
- A rotation of an app in tenant B writing to a vault of tenant A sends Graph calls with B's credentials and Key Vault calls with A's (fakes in `azure/fakegraph.go`, `azure/fakekeyvault.go`).
- Create and move: not shared; shared with all; shared with another Team; admin with no share; registered host typed as a URI; `registered_only` with a URI.
- Unshare, then rotate: still succeeds. Unshare, then move: refused.
- Remove vault, connection, Entra tenant while in use: refused.
- Migration: seeded bindings have NULL and rotate as before.

---

## 10. Frontend (Q10)

See the mock. All from `web/src/components/ui`.

- **Links** follow `direction.md` §3 Links. Data links (`dataLinkStyles`): a vault's name (to its page), its connection (to the Entra tenant, or the Key Vault connection), each Team it's shared with, a binding count (to the vault's bindings), and app registrations, Entra tenants and Teams on the vault's page. Text links (`linkStyles`) in sentences and callouts. More than two Teams show "+2" as more here (`moreStyles`). Vault URIs and secret names open nothing, so they're never underlined. On a binding card, a vault's name is a data link for Organization admins only, as nobody else can open its page.

- **Nav**: `Key Vaults` in `AdministrationGroup` (`web/src/components/Sidebar.tsx:203`), after Entra tenants. That group renders only for admins (`Sidebar.tsx:147`).
- **Key Vaults page**: `PageHeader`, `Tabs` (Vaults, Connections) like the Email page's layout, a `Table` of vaults, then "Unregistered vaults": the setting as a `Card` and a `Table` of hosts in use with Register.
- **Connections tab**: a `Card` per Key Vault connection, shaped like an Entra tenant's card (`pages/org/EntraTenantsPage.tsx:278`) with `SelfRotationStatus` and `ClientSecretUnreadableAlert`; a read-only `Table` of Entra connections linking to Entra tenants. As built: the tabs have no counts, as the Email page's don't.
- **Register a vault** `Dialog`: Name, Vault URI, Connection (`Select`, grouped), Shared with (two radios; `TeamSearch` and chips for Selected Teams). Primary button "Test and register".
- **Vault detail**: `PageHeader` with Test, Edit, Remove; `DefinitionList`; a warning `Callout` for bindings that still reach the host unregistered; a `Table` of bindings.
- **Binding dialog** (`VaultPicker` in `components/KeyVaults.tsx`): nothing is chosen until the person chooses, unless the app registration default's URI is a shared vault's (the mock shows the first chosen), so no client secret is written somewhere nobody picked. A list that doesn't load shows the error and Try again, with no form. The Vault URI `Field` becomes a "Key Vault" radio list of vaults shared with the Team, plus "Another vault…" (which reveals today's Vault URI field) when allowed. No connection control anywhere. With nothing shared and URIs allowed it is today's field; with nothing shared and `registered_only` it's an `EmptyState` naming who can fix it.
- **Binding card** (`Bindings.tsx:330`): the Registered vault's name above its URI, or an outline `Pill` "Unregistered vault".
- `/dev/components` needs no new component if the radio list is built from existing parts; if it becomes a `VaultPicker`, add it there.

---

## 11. B2C, end to end (Q11)

1. Register the B2C tenant as an Entra tenant (Graph permissions granted in the B2C tenant).
2. Register the vault, which lives in the workforce tenant, choosing the workforce tenant's Entra connection or a Key Vault connection. Share it with the Team.
3. The Team owner binds a B2C app registration to it. Precheck and every rotation call Graph as the B2C tenant's Entra connection and Key Vault as the vault's connection. `KeyVaultWrongTenant` no longer occurs.

Still needed, outside this design:
- **B2C list sync** without delta queries (separate work, as briefed).
- **The two-client-secret cap** on app registrations that allow personal Microsoft accounts: a rotation adds before it removes, so an app already holding two can't rotate. *(Not verified in code; I found no handling of it.)*
- B2C-specific advice and labels. The mock shows none: Lookout doesn't know a tenant is B2C until the B2C sync work detects that it has no delta, and even that doesn't prove it's B2C. Until then slice 3 ships the general wrong-tenant error alone.

---

## 12. Slices (Q12)

| # | Slice | Size | Key tests |
|---|---|---|---|
| 1 | Schema, `vaultcreds` resolver wired into precheck and rotation, advice text takes a description. No behaviour change. GLOSSARY and ADR-0013 | M | all existing binding tests unchanged; resolver; cross-tenant fake rotation |
| 2 | Registered vaults on Entra connections: API, sharing, Test, audit, refusal to remove an Entra tenant in use, Key Vaults page (Vaults tab), vault detail | M | CRUD authz; share rows; in-use refusals; axe and screenshots |
| 3 | Bindings take `registeredVaultId`: create, move, registered-host-as-URI rule, picker, binding card, `key-vault.md` | M | the create and move matrix in 9.6; unshare then rotate |
| 4 | Organization setting (allowed or not, and the connection for raw URIs) and the unregistered-vaults list. New Organizations start `registered_only` | M | `registered_only` refusals; changing the setting leaves existing bindings' connection and rotation alone; in-use refusals |
| 5 | Key Vault connection: table, seal, reseal, key check, unreadable, CRUD, Test, view flag and the three refusals, Connections tab, setup doc | L | reseal coverage test; claim and bind refused; leak test |
| 6 | Key Vault connection self-rotation, expiry warnings, digest connection problems | M | rotate through same-tenant Entra connection; blocked when tenant unregistered |

**Minimum that unblocks B2C rotation: slices 1 to 3.** No new credential type is involved.

**Left out of v1**: Team-created vaults or connections; sharing with people; sharing connections; a connection chosen per raw-URI binding; registering a host twice; editing a vault's URI; bulk move of bindings onto a Registered vault; scheduled vault health checks; per-vault overwrite or name-prefix rules; vault requests; certificate or managed-identity credentials; a second Entra authority (sovereign cloud) per connection.

---

## 13. What I could not verify

- The current definition of `app_registration_view` after later migrations (I read `00013`; `00034` and `00036` touch the attention views).
- Self-rotation's cleanup of superseded connection secrets, and the worker job wiring in `selfrotation/jobs.go`.
- Any rate limit on binding prechecks.
- Azure behaviour: B2C app-only Graph tokens for `addPassword`, and the two-secret cap. No network calls were made.
- Keyboard tab switching in the mock was not exercised. All eight screens were rendered at 728px in light and dark, and stacked at 390px in light.
