# Team defaults with Locks

**Status: approved, D1–D9 as recommended. Built: slices 1 and 2 (§12), and 3 to 5 (§13).** Spike for #336.

**Changed since, 24 Dec 2026** ([Defaults never break bindings](defaults-grandfathering.md), [ADR-0016](../../adr/0016-bindings-keep-their-rotation-schedule.md)): a default is only what a new Rotation binding starts with, and a Lock clears no binding's value. The precedence, and what this page says about bindings that follow a default, no longer apply; the default Key Vault does.

**Mockup:** [`team-defaults/mock.html`](team-defaults/mock.html). Open it in a browser. It follows the system theme, and has a Light and Dark control. It shows the precedence, the Team's Defaults tab for a Team owner and a Team member, the binding dialog, Organization defaults, the app registration and binding pages, and Activity.

Code references are `path:line` in this worktree, at `da6a7a07`. A sentence marked *(inference)* is my reasoning, not something I read in the code.

## 1. Summary

**Recommended:**

1. **A Team default is a real layer between the Organization default and a Rotation binding**, for the four values a binding already inherits: Lifetime, rotation threshold, heads-up offset and deletion-warning offset. A binding with no value of its own follows its Team's, and where the Team sets none, the Organization's. It's inherited live, as the Organization default is today, not copied into the binding when it's created.
2. **A Team can Lock each of them**, unless the Organization has. A Lock means what it means today: every binding below uses the value, and Locking clears the overrides, after showing them.
3. **A Team has a default Key Vault**: a Registered vault shared with it, or a vault URI where the Organization allows unregistered vaults. It's where a new binding starts. Locked, every new or moved binding of the Team must use it. Bindings already elsewhere stay.
4. **Extra addresses are not a Team default.** A Team's own Extra addresses already get every binding's email. This differs from the issue (D4).
5. **App registration defaults go away.** On upgrade, a Team's default vault is set where its app registration defaults agree on one; everything else is dropped, and each one is recorded in the audit log.
6. **It lives on a new Defaults tab of the Team page**, before Activity. Team owners and Organization admins change it; Team members read it.

## 2. How it works today

| What | Today | Where |
|---|---|---|
| Organization defaults | Lifetime (with the allowed Lifetimes), rotation threshold, heads-up offset, deletion-warning offset, each with a Lock. Expiry warning offsets, with no Lock | `organization_defaults`, `server/internal/db/migrations/00008_organization_defaults.sql` |
| A binding's values | It stores **overrides only**. An empty one follows the Organization default, live: change the default and the binding follows | `rotation_bindings`, `migrations/00015_rotation_bindings.sql:27`; `rotationpolicy.Resolve`, `server/internal/rotationpolicy/rotationpolicy.go:364` |
| A Lock | "The value every Rotation binding uses." Locking clears every override of it, lists them first, and audits each | `tenancy.SetDefaults`, `server/internal/tenancy/defaults.go:103`; `web/src/pages/org/DefaultsPage.tsx:329` |
| App registration default | A template for one app registration: a raw vault URI, the four values and extra addresses. It only pre-fills the dialog for a new binding, and never changes one that exists | `app_registration_rotation_defaults`, `migrations/00015_rotation_bindings.sql:116`; `AppDefaultRow`, `web/src/components/Bindings.tsx:1526` |
| The binding's vault | A Registered vault shared with the Team, or a vault URI where the Organization allows unregistered vaults | `VaultPicker`, `web/src/components/KeyVaults.tsx:346` |
| Who sets a binding | Team owners of the claiming Team, and Organization admins | `canManage`, `server/internal/bindings/settings.go:205` |
| Lock-aware SQL | Eight queries work out a binding's effective value themselves, each with its own `CASE WHEN … _locked` | `queries/lifecycle.sql`, `bindings.sql`, `digests.sql`, `app_registrations.sql`, `entra_tenants.sql`, `registered_vaults.sql` |

Two things follow.

- The issue says new bindings are "pre-filled". But the four values aren't pre-filled today: they're inherited. Only the app registration default pre-fills. So the middle layer has to choose one of the two (§3).
- The app registration default takes a vault URI only. Where the Organization allows only Registered vaults, it can hold a vault no binding may use. That's the confusion in the issue.

GLOSSARY already says an Organization default "applies when a Team doesn't set its own", and can be Locked "so that Teams cannot override it". The words were waiting for this.

## 3. Inherited, or pre-filled

| Option | How it works | For | Against |
|---|---|---|---|
| **A. Inherited** (recommended) | A binding with no value of its own uses the Team's, live. Changing the Team default changes those bindings | The same as the Organization default today, so one rule for both layers. A Team changes one number, and its bindings follow. A Lock has something to hold | Changing a Team default can change when existing bindings rotate. The tab has to say so |
| B. Pre-filled | The Team default is copied into the dialog and saved as the binding's own value | What the issue describes. Nothing existing ever changes | Two layers that behave differently. Changing a Team default touches nothing, so a Team with 30 bindings edits 30. A Team Lock could only bind new bindings, leaving two kinds |

**Recommended: A for the four values, and B for the Key Vault.** A binding always has a vault of its own, and moving one writes a client secret somewhere new, so a vault can't be inherited live. For the vault, the default is a starting point and the Lock is a rule for new and moved bindings.

### Which value a binding uses

For each of the four values, the first that applies (mockup 1):

1. The **Organization default, Locked**.
2. The **Team default, Locked**.
3. The **binding's own** value.
4. The **Team default**.
5. The **Organization default**, then Lookout's built-in.

The allowed Lifetimes stay the Organization's: a Team default and a binding choose among them. The rules between the values (threshold below Lifetime, heads-up above threshold, and so on) and the Entra tenant's `passwordLifetime` policy are checked on the result, as now.

### What a Lock does

| | Organization Lock (today) | Team Lock (new) |
|---|---|---|
| The four values | Every binding in the Organization uses the value. Locking clears the overrides | Every binding of the Team uses the value. Locking clears the overrides of the Team's bindings |
| …and Team defaults | Locking also clears each Team's own value and its Lock for that setting. New | — |
| Before saving | The page lists what will be cleared | The tab lists what will be cleared |
| Audit | One entry for the change, and one for each app registration whose override went | The same, and a Team whose default an Organization Lock cleared gets an entry too |
| Key Vault | Not a default. The Organization already decides which vaults a Team may use: what's shared with it, and whether unregistered vaults are allowed | New and moved bindings must use the Team's vault. Existing bindings elsewhere stay, and the tab counts them |

So **a Lock on one of the four values reaches existing bindings**, as it does today, and **a Lock on the Key Vault doesn't**. That matches what the vault rules already say: sharing "never stops a binding that already exists" (GLOSSARY, Shared with).

**What a Team Lock is for.** The people who can create a binding are the people who can change the Team's defaults. So a Team Lock isn't a permission: anyone it stops could remove it. It's a guard against drift. It makes every binding of the Team the same, keeps a co-owner from setting a one-off by accident, and leaves an audit entry when someone does lift it.

### Changes that follow from another change

| When | Then |
|---|---|
| The Organization Locks a value | Each Team's own value and Lock for it are cleared, with the overrides. Listed before saving, and audited |
| The Organization unlocks | Nothing comes back by itself. The audit log has what was cleared |
| A Team default or Lock changes, and a binding's own values no longer fit the rules | The binding is shown as it is today when an Organization default does that: `effective` is null and `invalidReason` says why (`openapi.yaml:10089`). The tab's save refuses a value that breaks a rule against the Team's own values |
| The Team's default vault is no longer shared with it, or is removed | The default and its Lock are cleared. The dialog that unshares or removes it says so, and the audit entry records it (D8) |
| The Organization stops allowing unregistered vaults | A Team default that's a vault URI is cleared, with its Lock, as above |
| An app registration is released and claimed by another Team | Its bindings are deleted on release, as now. New ones follow the new Team |

## 4. Extra addresses

The issue lists extra addresses among the Team defaults. **I recommend leaving them out.**

A Team already has its own Extra addresses, on its Notifications tab. Each chooses the Team digest, Routine updates and Needs attention, and gets them for every app registration the Team claims (GLOSSARY, Extra address). A Team default that put the same address on every new binding would do the same job a second way, and only for bindings made after it was set. Two lists with one purpose is how a mailbox ends up getting an email nobody can find the setting for.

A binding keeps its own Extra addresses, for the mailbox that should hear about that binding alone. The binding dialog's help can point to the Team's: "For a mailbox that should hear about every binding, add it to the Team's Extra addresses."

If the owner wants them anyway, it's a small addition: a list on the Defaults tab that pre-fills the dialog, with no Lock (D4).

## 5. Data model

```sql
CREATE TABLE team_rotation_defaults (
    team_id uuid PRIMARY KEY,
    organization_id uuid NOT NULL,
    lifetime_days integer CHECK (lifetime_days BETWEEN 1 AND 730),
    lifetime_locked boolean NOT NULL DEFAULT false,
    rotation_threshold_days integer CHECK (rotation_threshold_days BETWEEN 1 AND 730),
    rotation_threshold_locked boolean NOT NULL DEFAULT false,
    heads_up_offset_days integer CHECK (heads_up_offset_days BETWEEN 1 AND 730),
    heads_up_offset_locked boolean NOT NULL DEFAULT false,
    deletion_warning_offset_days integer CHECK (deletion_warning_offset_days BETWEEN 1 AND 730),
    deletion_warning_offset_locked boolean NOT NULL DEFAULT false,
    -- The default Key Vault: a Registered vault, or a vault URI, or neither.
    registered_vault_id uuid,
    vault_uri text,
    vault_locked boolean NOT NULL DEFAULT false,
    version integer NOT NULL DEFAULT 1,
    updated_by uuid REFERENCES accounts (id) ON DELETE SET NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (organization_id, team_id) REFERENCES teams (organization_id, id) ON DELETE CASCADE,
    FOREIGN KEY (registered_vault_id, organization_id) REFERENCES registered_vaults (id, organization_id),
    -- A Lock needs a value to hold.
    CHECK (NOT lifetime_locked OR lifetime_days IS NOT NULL),
    CHECK (NOT rotation_threshold_locked OR rotation_threshold_days IS NOT NULL),
    CHECK (NOT heads_up_offset_locked OR heads_up_offset_days IS NOT NULL),
    CHECK (NOT deletion_warning_offset_locked OR deletion_warning_offset_days IS NOT NULL),
    CHECK (num_nonnulls(registered_vault_id, vault_uri) <= 1),
    CHECK (NOT vault_locked OR num_nonnulls(registered_vault_id, vault_uri) = 1)
);
```

- A Team with no row follows the Organization in everything. Saving an empty form deletes the row.
- `version` lets the tab refuse a save over someone else's, as a Note does.
- **One definition of the effective values.** Eight queries each restate the Lock rule today. Adding a layer to eight places is where this goes wrong. A view, `binding_policy_view`, should give each binding's four effective values and where each comes from, and the eight read it. `rotationpolicy.Resolve` takes the Team's values as a new argument, `web/src/rotationPolicy.ts` mirrors it, and `testdata/vectors.json` gains cases for all five steps of §3, so Go, TypeScript and SQL are held to one answer.
- `app_registration_rotation_defaults` is dropped in the last slice (§8).

## 6. API

| Method and path | Does |
|---|---|
| `GET /api/v1/orgs/{orgSlug}/teams/{teamId}/rotation-defaults` | The Team's own values and Locks, its default vault, `version`, who last changed it, and `effective`: for each setting the value in force, its `source` (`organization` or `team`) and `lockedBy` (`organization`, `team` or null). For the Team's members and Organization admins |
| `PUT …/rotation-defaults` | Replaces them. Takes `version`. Team owners and Organization admins. 422 with the same `Violation`s as Organization defaults; 409 `locked_by_organization` for a setting the Organization Locks; 409 `vault_not_available` for a vault that isn't shared with the Team; 409 `unregistered_vaults_not_allowed`; 409 `version_conflict` |
| `GET …/rotation-defaults/overrides` | The Team's bindings' own values, one item each, as `GET …/defaults/overrides` lists the Organization's. The tab uses it to say what a Lock clears. Team owners and Organization admins |

Changes elsewhere:

- A binding's `effective` values each gain a `source`: `binding`, `team` or `organization`, and `lockedBy`.
- A `locked` violation's message names who Locked it: "Locked by the Payments Team's defaults. A Team owner can change it there." or "Locked by the Organization defaults. Ask an Organization admin."
- Creating or moving a binding to a vault other than a Locked Team vault: 409 `vault_locked_by_team`, naming the vault.
- The Team's Key Vault list (`TeamKeyVaultList`) gains `defaultVault` and `vaultLocked`, so the dialog needs no second request.
- `GET …/defaults/overrides` also lists Team defaults, with `kind: team_default`, so the Organization defaults page can say what a Lock clears.
- `PUT …/app-registrations/{id}/rotation-default` and `AppRegistrationDetail`'s default are removed in the last slice.

Audit, in the Rotation group, each naming the Team:

- `team.rotation_defaults_changed`: `from`, `to` and `clearedOverrides`, as `organization_defaults.changed` has them.
- `app_registration.overrides_cleared` (it exists): one for each app registration whose binding lost an override to a Team Lock, with `lockedBy: team`.
- `team.rotation_defaults_cleared`: an Organization Lock, an unshared or removed vault, or the unregistered-vault setting cleared part of a Team's defaults. It says which and what the value was.
- `app_registration.rotation_default_removed`: the upgrade removed an app registration default, as the system, with everything it held (§8).

All of them show in the Team's Activity, and the app registration ones in the app registration's.

## 7. UI

Page rules checked against `direction.md` §3: the Team page keeps one header and one action group; a settings form is a card with its Locked boxes in a fixed column; Activity stays the last tab.

- **Team page, Defaults tab** (mockup 2). Tabs become Members, App registrations, Notifications, **Defaults**, Activity. One `Card`, "Rotation bindings", with one line: "What this Team's Rotation bindings use unless one sets its own. A blank value follows the Organization default." Each setting is a row of the Organization defaults page's `Setting`: label, control, help, and the Locked box.
  - The Key Vault is the binding dialogs' `VaultPicker`, with a first row "No default". "Another vault…" shows only where the Organization allows unregistered vaults.
  - A blank number shows "Organization default: 15" as its placeholder. The Lifetime `Select` has "Organization default (180 days)" first.
  - A setting the Organization Locks shows its value, disabled, with a lock and "Locked by the Organization defaults", and no Locked box.
  - Ticking Locked shows a warning `Callout` listing the overrides it clears. Locking the Key Vault shows an info `Callout` counting the bindings on other vaults.
  - One Save, in the card's footer, with "Not saved yet." while it differs.
- **For a Team member** (mockup 3). A `DefinitionList` of what's in force and where each value comes from. No form.
- **Binding dialogs** (mockup 4). Each field's help says its source: "Payments Team default.", "This binding's own. The Organization default is 15.", or a lock and who Locked it. A Team owner's Locked field links to the Team's defaults. The Team's vault is chosen to start, with a neutral `Pill` "Team default". With the vault Locked, it's the only row; a binding already on another vault has that as its first row, "Where it is now", and may stay or move to the Team's.
- **Organization defaults** (mockup 5). Each unlocked setting gains a line naming the Teams that set their own. The Lock `Callout` lists Team defaults beside overrides.
- **App registration page** (mockup 6). The "App registration default" row under the bindings table goes. In its place, one line: "New Rotation bindings start from the Payments Team's defaults.", linked.
- **Binding page.** Its Details say each value's source.

### Glossary drafts

> **Organization default**:
> A value that applies when neither a Team nor a Rotation binding sets its own. It can be **Locked**, so that no Team and no binding can.
>
> **Team default**:
> A value a Team's owners set for the Team's Rotation bindings: a Lifetime, a rotation threshold, a heads-up offset or a deletion-warning offset. A binding that doesn't set its own uses it. The Team can **Lock** it, unless the Organization has, and then every binding of the Team uses it. A Team also has a default Key Vault, where a new binding starts; Locked, every new or moved binding of the Team writes there, and bindings already elsewhere stay.
> _Avoid_: Team policy, Team template, app registration default

"App registration default" leaves the glossary, `direction.md` and the package comments that mention it.

This is worth an ADR when it's built: "Team defaults are inherited, and a default Key Vault is a starting point", recording §3.

## 8. Existing app registration defaults

An app registration default changes no binding that exists. So removing one changes no rotation. What's lost is what the next binding's dialog would have started from.

| Option | What happens | For | Against |
|---|---|---|---|
| Drop them all | Removed, each recorded | Simplest. Nothing existing changes | A Team that set the same vault on each loses it |
| **Vault where they agree, drop the rest** (recommended) | For each Team: if every app registration default on its claimed app registrations that names a vault names the same one, it becomes the Team's default vault, unlocked. Values and extra addresses are dropped | Keeps the part people set most, and it's safe: a default vault only pre-fills | A little more migration |
| Values too, where they agree | As above, and a value every default agrees on becomes the Team default | Keeps more | **Unsafe.** Team defaults are inherited, so this would change every existing binding of the Team that follows the Organization default. An upgrade mustn't change when anything rotates |

For the recommended option:

- A vault URI that's registered and shared with the Team becomes that Registered vault. One that isn't, where the Organization allows unregistered vaults, stays a vault URI. Otherwise it's dropped.
- Every removed default gets an `app_registration.rotation_default_removed` entry, as the system, holding all it held and whether its vault became the Team's. It shows in the app registration's and the Team's Activity (mockup 7). The Organization's audit log gets one entry listing them all, as migration 00029 did for cleared overrides.
- The release note says it. Nothing in the app needs a banner: the entries are where an admin would look.

## 9. Slices

| # | Slice | Size | Touches |
|---|---|---|---|
| 1 | **Team defaults for the four values, server.** The table, `binding_policy_view` and the eight queries moved onto it, `Resolve` and its vectors, the two endpoints, audit, and an Organization Lock clearing a Team's value. No Team Locks, no vault | L | a migration, `rotationpolicy`, `tenancy`, `bindings`, `queries/*.sql`, `httpapi`, `openapi.yaml`, `web/src/rotationPolicy.ts` |
| 2 | **The Defaults tab and the sources, web.** The tab for owners and members, the dialog's help lines, the binding page's sources, the Organization defaults page's Team lines | M | `TeamPage.tsx`, `Bindings.tsx`, `BindingPage.tsx`, `DefaultsPage.tsx`, `direction.md`, GLOSSARY |
| 3 | **Team Locks on the four values.** Clearing overrides, the overrides endpoint, the Locked column and its `Callout`, locked fields in the dialog | M | `tenancy/overrides.go`, `rotationpolicy`, `httpapi`, `TeamPage.tsx`, `Bindings.tsx` |
| 4 | **The Team's default Key Vault, and its Lock.** The columns' use, the picker on the tab, the dialog's starting row and Locked state, unsharing and removing a vault, the setting for unregistered vaults | M | `keyvaults`, `bindings`, `KeyVaults.tsx`, `Bindings.tsx`, `TeamPage.tsx` |
| 5 | **Retire app registration defaults.** The migration of §8, the endpoint, the row, the table, the docs | M | a migration, `bindings`, `httpapi`, `openapi.yaml`, `RotationBindings.tsx`, `Bindings.tsx` |

Order: 1, 2, 3, 4, 5. Slice 5 needs 4, for the vault. Between slices 1 and 5 both middle layers exist: the dialog starts from the app registration default where there is one, else the Team's. Slice 1 is the risky one, and it changes no behaviour until a Team sets a value.

## 10. Decisions for the owner

| # | Decision | Recommended | Other options |
|---|---|---|---|
| D1 | Inherited or pre-filled | **Inherited** for the four values; a starting point for the Key Vault (§3) | Pre-filled for all, as the issue words it |
| D2 | Does a Lock reach existing bindings | **Yes for the four values**, as an Organization Lock does today: it clears overrides, after listing them. **No for the Key Vault**: new and moved bindings only | New bindings only, for everything |
| D3 | Team Locks at all | **Yes**, as a guard against drift, built after the defaults (slice 3) | Leave Locks to the Organization |
| D4 | Extra addresses as a Team default | **No.** Use the Team's own Extra addresses | A list that pre-fills the dialog, with no Lock |
| D5 | Existing app registration defaults | **The vault where a Team's agree; drop the rest; audit each** (§8) | Drop them all |
| D6 | Where it lives | **A Defaults tab on the Team page**, before Activity | A card in the rail; a section of Notifications |
| D7 | Who may change them | **Team owners and Organization admins.** Team members read | Organization admins only |
| D8 | A default vault that's unshared or removed | **Cleared, with its Lock**, and the dialog that does it says so | Kept and shown as "no longer shared", blocking new bindings while Locked |
| D9 | Expiry warning offsets for unmanaged client secrets | **Stay Organization-wide.** Not a Team default | Let a Team set its own |

## 11. Unsure of

- **A change that makes bindings due at once.** Raising a Team's rotation threshold, or Locking a higher one, can put several bindings past their threshold together, and they'd all rotate on the next run. The Organization default does this today with no warning. The tab could count them before saving ("4 Rotation bindings would rotate now"); I've left it out of the slices.
- **`binding_policy_view` and speed.** The summary query restates the views on purpose, because correlated subqueries were slow there (`queries/app_registrations.sql:317`). The view may need the same care, or a plain join in that one query, held to the view by a test.
- **Which Entra tenants' policies a Team default is checked against.** The Organization default is checked against every tenant's `passwordLifetime`. For a Team I'd check the tenants its claimed app registrations are in, and warn rather than refuse, since a binding is still held to its own tenant's policy.
- **The Organization defaults page naming Teams** (mockup 5). It's useful before Locking, but it's one more query on a page that already has several. It could wait.
- **Per-Team Locks set by an Organization admin**, which a Team owner couldn't lift, aren't in this design. If that's what "a higher level can lock a setting" should also mean, it's a second Lock flag per setting and a third line in the precedence.

## 12. As built (slices 1 and 2)

Where the build differs from the sections above, and why:

- **Saving an empty form keeps the row** (§5), with its values NULL, rather than deleting it. Its `version` goes on counting, so a save from before someone cleared the defaults can't land on a later version that starts again at 1. A row of NULLs follows the Organization in everything, as no row does.
- **A binding's sources are a sibling of `effective`** (§6): `RotationBinding.sources` gives each value's `days`, `source` and `lockedBy`, and `effective` stays four numbers. `effective` is null when the values don't resolve, and the sources are still worth showing then.
- **`GET …/defaults/overrides` lists Team defaults in a list of their own**, `teamDefaults`, rather than as `kind: team_default` items of `overrides`, whose items all name an app registration. The Organization's audit entry lists them as `details.clearedTeamDefaults`, beside `clearedOverrides`.
- **A Team default Lifetime is refused** when it's over the `passwordLifetime` policy of the Entra tenant of an app registration the Team claims (§11 suggested a warning). That's how an Organization default is checked, and a binding that followed it would be refused anyway. As for the Organization, only a changed Lifetime is checked.
- The rule of §3 is `rotationpolicy.Layer`, the SQL functions `rotation_policy_days`, `rotation_policy_source` and `rotation_policy_locked_by` behind `binding_policy_view`, and `layer` in `web/src/rotationPolicy.ts`. `rotationpolicy.Resolve` keeps its signature for a binding whose Team sets nothing; `ResolveTeam` takes the Team's defaults.
- Team Locks are in the table, the rule, the vectors and the messages, but nothing sets them yet, and the API doesn't show them: slice 3 adds them to the request, the response and the tab.


### Notes for slice 4

- `team_rotation_defaults.registered_vault_id`'s foreign key has no `ON DELETE` action, so removing a Registered vault that's a Team's default fails until the Team's default is cleared. `ON DELETE SET NULL` won't do: with `vault_locked` still true, it breaks `CHECK (NOT vault_locked OR num_nonnulls(registered_vault_id, vault_uri) = 1)`. So removing a vault, and unsharing one, must clear each Team default that names it, with its Lock, in the same transaction and before the vault goes, and audit each as `team.rotation_defaults_cleared` (D8). Slice 4 needs a test that removes a vault that's a Team's Locked default and finds the default and its Lock cleared, and the removal through.

## 13. As built (slices 3 to 5)

Where the build differs from the sections above, and why:

- **A Lock needs a value** (§5's check), and the API says so with a new rule, 422 `lock_needs_value`, against the value's field, or `vault` for the Key Vault. On the tab, ticking Locked on a blank value fills in the value in force, the Organization's, so the Lock has something to hold.
- **A Team Lock clears only bindings' overrides.** Slice 3 shipped while app registration defaults still existed; it left their overrides, which slice 5 then removed with them.
- **The vault's refusals are the binding's** (§6): 403 `vault_not_available` and `unregistered_vaults_not_allowed`, and 400 `invalid_vault_uri` and `invalid_vault`, rather than new 409s, so one vault gets one answer wherever it's named. A Locked Team vault refuses another with 409 `vault_locked_by_team`, as §6 has it.
- **Only a change of vault is a move, for the vault's Lock.** A binding already elsewhere may stay, be edited, and take another Key Vault secret name in its own vault; moving it to another vault needs the Team's.
- **D8 covers what else takes a vault from a Team**, in the same transaction, audited as `team.rotation_defaults_cleared` with the reason: unsharing (`vault_unshared`), removing (`vault_removed`, before the vault goes, as §12's note says), registering a vault URI that's a Team's default without sharing it with the Team (`vault_registered`), and allowing only Registered vaults (`unregistered_vaults_not_allowed`). A vault URI registered and shared with the Team becomes that Registered vault: the same vault, but a change to the Team's defaults, so it's audited as `team.rotation_defaults_changed` with reason `vault_registered`, the Team's defaults before and after, a new version, and the Organization admin who registered it as who last changed them. The Register dialog says beforehand which Teams' defaults it changes and which it clears.
- **The Callout that counts the bindings a vault Lock leaves** reads `bindingVaults`, which `GET …/rotation-defaults/overrides` returns beside the overrides.
- **Under a Lock to a vault URI, the dialog doesn't narrow its rows**: it starts there, says it's Locked, and shows the API's refusal of another under the vault. Under a Lock to a Registered vault it narrows them as mockup 4 shows.
- **The vault's page, not only its dialogs, names the Teams whose default it is** (`teamDefaults` in its detail), and its remove and sharing dialogs say what they clear. The setting for unregistered vaults, turned to Registered vaults only, lists the Teams whose default Key Vault that clears, from `teamDefaultVaultUris` in the setting, and each Team's Activity records it.
- **Components.** `Setting` gained `group`, for a control that's a group, such as a radiogroup, which its label names. `VaultPicker` gained a first row that chooses none ("No default"), neutral `Pill`s per row ("Team default", "Where it is now"), and a label and description from outside. The component gallery shows each.
- **The migration** (00062) records the Organization's list as `organization_defaults.app_registration_defaults_removed`, and each app registration's as `app_registration.rotation_default_removed`, with `vaultBecameTeamDefault`. A Team that already had a default Key Vault keeps it. Migrating down recreates the empty table; nothing comes back.
- **`RotationOverride.kind`** is now only `rotation_binding`; older audit entries that name an app registration default are still described.
