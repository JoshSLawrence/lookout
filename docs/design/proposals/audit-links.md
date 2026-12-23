# Links for every object an audit entry names

**Status: approved, with D1 to D8 as recommended, and D9 to D12 as §10 says, and built: slices 1 and 2 in #372, 3 to 5 after it, and 6 after that.** Spike for #294, which follows #293. Since the spike, #369 added three actions, for exemptions; the inventory (§3) has them.

**Mockup:** [`audit-links/mock.html`](audit-links/mock.html). Open it in a browser: no server, no network. It follows the system theme, and has a Light and Dark control. It shows the audit log for an Organization admin, a Team's Activity for a Team member, light and dark side by side, a name's states with what a screen reader hears, and a phone.

Code references are `path:line` in this worktree, at `26eb309b`. A sentence marked *(inference)* is my reasoning, not something I read in the code.

**Slice 6 (§12) is approved and built.** The owner revised D6 and D4: a name with a place in the portal links to that place, and Who links to the member. §12 is the design; §10 has the revised decisions and four new ones. The owner chose the larger option for D11.

## 1. Summary

**Recommended:**

1. **Link what the sentence already names, and nothing else.** A link's text is the object's name. The sentences don't change, with one exception (D3). At most three links in a sentence.
2. **The API says which objects can be opened.** Each page of entries comes with the list of objects it names that still exist and that the reader may open. The web app links a name only if its object is in that list. That's a handful of lookups for a page of entries, not one for each entry, and it answers "is it deleted?" and "may I see it?" in one place.
3. **A name that can't be opened is plain text**, with no mark. That covers an object that's gone, a page that's for Organization admins only, and the page you're already on.
4. **Almost nothing needs storing.** Of the 100 audit actions, 58 gain links. 56 of them already hold every ID a link needs. Two need a new field (§7). There's no schema change, no migration and no backfill.
5. **Five slices: three M and two S** (§9). The first three deliver nearly all of it: app registrations, Rotation bindings and Teams.

There are eight decisions for the owner (§10).

## 2. How it works today

| What | Today | Where |
|---|---|---|
| The sentence | The web app builds it, as one string, from the entry's action and details | `describeAuditEntry`, `web/src/labels.ts:460` |
| The link | One for each entry, to its target, for four target types: Entra tenant, Key Vault connection, Registered vault and Mail connection. The web app finds the name in the sentence by the words before it | `auditObject` and `splitAround`, `web/src/auditLinks.ts:45`; `Sentence`, `web/src/components/AuditTable.tsx:29` |
| Who gets links | Organization admins only, as all four pages are theirs | `web/src/components/Activity.tsx:92` |
| A deleted object | Plain text in the entry that removed it. An older entry still links to it, and the link opens a not-found page | `auditLinks.ts:51` |
| IDs on an entry | `target.type` and `target.id`, and three related IDs: `appRegistrationId`, `teamId` and `entraTenantId`. The rest is in `details` | `AuditEntry`, `openapi.yaml:6838`; `Related`, `server/internal/audit/audit.go:126` |
| Who reads entries | Organization admins: the audit log and every Activity. Team members: their Team's Activity, and the Activity of an app registration their Team claims | `server/internal/tenancy/activity.go:34`, `:68`; `organizations.go:284` |
| What a reader doesn't get | Some entries and some details are left out for a reader who may not see them: another Team's claim requests, a former Team's Registered vault, the connection behind a vault | `TeamDetails` and `AdminDetails`, `server/internal/audit/bindings.go:120`, `:132` |

Two things follow.

- **The IDs are mostly there already.** Between the entry's own fields and its `details`, the API already sends what most links need (§3).
- **Finding a name by the words before it won't stretch to several links.** It's fine for one. With three in a sentence, and an app registration and a Team that may share a name, it needs replacing (§8).

## 3. The inventory

### 3.1 Objects that have a page

| Object | Page | Who may open it |
|---|---|---|
| App registration | `/app-registrations/<id>` | Any member |
| Rotation binding | `/app-registrations/<id>/bindings/<id>` | Any member (`server/internal/bindings/bindings.go:1155`) |
| Team | `/teams/<id>` | Any member. Someone not on the Team sees less of it (`web/src/pages/org/TeamPage.tsx:114`) |
| Member | `/members/<account ID>` | Organization admins (ADR-0012) |
| Entra tenant, and its Entra connection | `/entra-tenants/<tenant ID>` | Organization admins |
| Key Vault connection | `/key-vaults/connections/<id>` | Organization admins |
| Registered vault | `/key-vaults/<id>` | Organization admins (ADR-0013) |
| Mail connection | `/email` | Organization admins |

These have no page of their own, so slices 1 to 5 never link them (D6, since revised: §12 links each to the place that shows it): an Invitation, a claim request, a Membership request, a client secret, an extra address, a Subscription, and settings such as the Organization defaults.

### 3.2 Every action

The table has all 100 actions, in the catalogue's order (`specs`, `server/internal/audit/actions.go:63`). Actions on one row have the same shape.

Where an ID is:

- **target**: the entry's `target.id`.
- **field**: one of the entry's own `appRegistrationId`, `teamId` or `entraTenantId`.
- **`d.x`**: the key `x` in its details.

A Rotation binding's link needs two IDs: the binding's, and its app registration's. Every entry about a binding has both: the binding is the target, and the app registration is a field.

| Action | What its sentence names | Where the ID is today | With this design |
|---|---|---|---|
| **Organization (1)** | | | |
| `organization.created` | The Organization | `d.slug` | No link. It's in the platform audit log only (§3.4) |
| **Platform operators (3)** | | | |
| `platform_operator.granted`, `.revoked` | An Account | target | No link: no page |
| `platform_operator.config_revoked` | Nothing | | |
| **Membership (11)** | | | |
| `member.role_changed` | A member | target | Member |
| `member.removed` | A member | target | Plain: they're no longer a member |
| `invitation.sent`, `.resent`, `.role_changed`, `.revoked`, `.accepted`, `.declined` | An email address | | No link: an Invitation has no page |
| `team.member_added`, `team.member_role_changed` | A member, a Team, and sometimes the member they replace | `d.accountId`, field, `d.replacing.accountId` | Member, Team, member |
| `team.member_removed` | A member and a Team, or the Team alone ("Left the Team…") | `d.accountId`, field | Member, Team |
| `team.ownership_transferred` | A Team and two members | field, `d.from.accountId`, `d.to.accountId` | Team, member, member |
| **Teams (2)** | | | |
| `team.created` | A Team | target | Team |
| `team.deleted` | A Team | target | Plain: it's gone |
| **Membership requests (4)** | | | |
| `membership_request.submitted` | A Team | field | Team |
| `membership_request.approved`, `.denied` | The requester and a Team | `d.accountId`, field | Member, Team |
| `membership_request.cancelled` | A Team, and the requester when Lookout cancelled it | `d.accountId`, field | Member, Team |
| **Connections (15)** | | | |
| `entra_tenant.registered`, `.updated`, `.switched_to_list_sync`, `.switched_to_delta_sync` | An Entra tenant | target | Linked today |
| `entra_tenant.removed` | An Entra tenant | target | Plain today: it's gone |
| `mail_connection.created`, `.updated` | The Mail connection | There's one | Linked today |
| `connection.self_rotation_changed`, `.rotated`, `.rotation_failed`, `.cleaned_up` | A connection: an Entra tenant's, a Key Vault connection, or the Mail connection | target | Linked today |
| `key_vault_connection.created`, `.updated`, `.client_secret_replaced` | A Key Vault connection | target | Linked today |
| `key_vault_connection.removed` | A Key Vault connection | target | Plain today: it's gone |
| **Key Vaults (7)** | | | |
| `key_vault.registered` | A Registered vault, and the connection that reaches it | Vault: target. Connection: **its name and kind only.** An Entra connection's tenant is the field | Vault linked today. The connection too. **Needs `d.keyVaultConnectionId`** for a Key Vault connection |
| `key_vault.updated` | A Registered vault | target | Linked today |
| `key_vault.connection_changed` | A Registered vault, and its old and new connections | Vault: target. Connections: **names and kinds only.** The new one's tenant is the field | Vault linked today. Both connections too. **Needs the old and new IDs** (§7) |
| `key_vault.shared`, `.unshared` | A Registered vault, and a Team or All Teams | target, field | Vault linked today. The Team too |
| `key_vault.removed` | A Registered vault | target | Plain today: it's gone |
| `key_vault_settings.updated` | The connection for unregistered vaults, before and after | `d.from.entraTenantId` or `.keyVaultConnectionId`, and the same in `d.to` | The connection, once if it's the same one |
| **Settings (5)** | | | |
| `organization_defaults.changed`, `.overrides_cleared` | A list of the overrides a Lock cleared, by app registration, binding and Team | In the list | No link: it's a list (§4, rule 5) |
| `organization_defaults.app_registration_defaults_removed` | A count | | |
| `organization.time_zone_changed`, `organization.orphan_handling_changed` | A setting | | |
| **Notifications (16)** | | | |
| `subscription.created`, `.updated`, `.deleted` | Nothing. One from when Teams had Subscriptions names its Team | | No link. Nothing writes a Team's one now |
| `team.digest_changed`, `team.digest_sent`, `team.email_opt_out_changed` | A Team | field | Team |
| `team.extra_address_added`, `.extra_address_changed`, `.extra_address_removed` | A Team and an address | field | Team |
| `organization_digest.changed`, `organization_digest.sent`, `organization.digest_extra_address_added`, `.digest_extra_address_changed`, `.digest_extra_address_removed`, `.digest_extra_schedule_changed`, `.extra_address_settings_changed` | A setting or an address | | |
| **App registrations (2)** | | | |
| `app_registration.dropped` | An app registration | target | Plain: it's gone |
| `note.edited` | An app registration, and a Rotation binding or a client secret | field, target | App registration, binding |
| **Claims (9)** | | | |
| `app_registration.claimed`, `.released` | An app registration and a Team. A release that ended exemptions counts them (`d.exemptionsEnded`) | field, field | App registration, Team. Not the exemptions: a count, and a list (§4, rule 5) |
| `claim_request.submitted`, `.approved`, `.denied`, `.cancelled` | An app registration and a Team | field, field or `d.teamId` | App registration, Team |
| `exemption.set`, `exemption.changed`, `exemption.removed` (#369) | An app registration, or a client secret of one | field, and `d.appRegistrationId`. A client secret is the target | App registration. Not the client secret: no page (D6) |
| **Rotation (18)** | | | |
| `rotation_binding.created` | An app registration, and a binding by its Key Vault secret's name | field, target. Its Registered vault is `d.registeredVaultId` | App registration, binding. The sentence gains the vault, as a link (D3) |
| `rotation_binding.updated` | A binding and an app registration | target, field. Its vault, before and after, is `d.from.registeredVaultId` and `d.to.registeredVaultId` | Binding, app registration. When the vault changed, the sentence gains the new one (D3) |
| `rotation_binding.extra_address_added`, `.broken`, `.recovered`, `.repaired`, `.paused`, `.resumed` | A binding and an app registration | target, field | Binding, app registration |
| `rotation_binding.rotation_forced`, `.rotated`, `.rotation_failed`, `.rotation_refused` | An app registration and a binding | field, target | App registration, binding |
| `rotation_binding.write_now_requested` | A binding | target, with the field for its page | Binding |
| `app_registration.rotation_default_changed` | An app registration | field | App registration |
| `app_registration.rotation_default_removed` | An app registration, and its Team when its vault became the Team's default | field, field | App registration, Team |
| `app_registration.overrides_cleared` | An app registration, the Team whose Lock did it, and a list | field, `d.teamId` | App registration, Team. Not the list |
| `team.rotation_defaults_changed` | A Team, and its default Key Vault before and after, when that changed | field, `d.from.vault.registeredVaultId`, `d.to.vault.registeredVaultId` | Team, vault, vault |
| `team.rotation_defaults_cleared` | A Team, and the vault cleared | field, `d.clearedVault.registeredVaultId` | Team, vault |
| **Cleanup (6)** | | | |
| `rotation_binding.cleanup_forced`, `.cleaned_up`, `.cleanup_failed` | A client secret and an app registration | field | App registration |
| `client_secret.orphan_deleted`, `.orphan_reported`, `.orphan_ambiguous` | A client secret and an app registration | field | App registration |
| **Audit log (1)** | | | |
| `audit_log.exported` | Nothing | | |

`rotation_binding.rotation_refused` can also name another app registration by its application ID ("app 1b2c…'s client secret"). That's Entra's ID, not Lookout's, and the sentence has no name for it. It stays plain.

### 3.3 The totals

| | Actions |
|---|---|
| In the catalogue | **100** |
| Name nothing that has a page. Nothing changes | 25 |
| Fully linked already, by #293 | 17 |
| Gain a link | **58** |
| … of which every ID is stored already | 56 |
| … of which a new stored field is needed | **2**: `key_vault.registered` and `key_vault.connection_changed` |

Three of the 58 name only something that's gone by the time the entry is written: `member.removed`, `team.deleted` and `app_registration.dropped`. They're plain text, by the same rule as everything else, not by a special case.

### 3.4 The platform audit log

It has four actions, read by Platform operators, who needn't be members of the Organization an entry names. It gets no links, as today.

## 4. How a sentence with several links reads

The mockup shows all of this. The rules:

1. **The link is the name.** "Claimed [billing-api] for [Payments]". Never "here", and never the kind word: in "the Rotation binding [payroll-api-client-secret]", "the Rotation binding" isn't underlined. Short underlines keep three links from running together.
2. **It's a data link** (`dataLinkStyles`), as #293's are: the text's own colour with a thin `--fg-3` underline, and `--link` on hover. A sentence in a table cell is data. So a row with three links has no accent colour at rest, and a name is never the colour of the Failed pill before it. `direction.md` §3 (Links) already says this; nothing new is needed in either theme.
3. **The sentences keep their words.** This design doesn't add a name to a sentence so that it can be a link. The exception is a binding's vault (D3).
4. **At most three links.** No sentence in the catalogue names more than three objects once rule 5 applies. Three is the ceiling for a new action too.
5. **A list isn't linked** (kept in slice 6: D10). When a Lock clears the overrides of twelve bindings, the entry lists them. They stay text. The objects a sentence is about link; what a change swept up doesn't.
6. **The page you're on isn't linked.** In the Activity of Payments, "Payments" is plain: every row would otherwise link to the page it's on. The same for an app registration's Activity, an Entra tenant's and a Key Vault connection's. This changes #293's behaviour a little, as an Entra tenant's Activity links to itself today (D5).
7. **A name appears as a link once.** A rename, "Renamed the Registered vault Old to [New]", links the new name, as today.
8. **A name that can't be opened is plain text**: the same colour and weight as the words around it, not greyed, not struck through, and not marked "deleted". Lookout doesn't say whether it's gone or only out of the reader's reach (§5).
9. **The name is the one the entry recorded.** A Team renamed since keeps its old name in old entries, and the link opens the Team as it is now. The log is history.

**Screen readers.** A link's accessible name is its name, then its kind: "billing-api, app registration", "Payments, Team". The kind is visually hidden text inside the link, after the name, so the visible words start the accessible name (WCAG 2.5.3). A list of the page's links then tells a Team from an app registration with the same name, and "payroll-api-client-secret" is known to be a Rotation binding without its sentence. A plain name has nothing added. *As built (slice 2): the link's `aria-label` is the name, a comma, and the kind, rather than hidden text inside it. Chromium set the hidden text apart with a space ("Vault writer , Key Vault connection"), and, absolutely positioned, it sat outside the table's scroll container and widened the page on a phone. Words that describe the object rather than name it, "this Entra tenant" and "Mail connection", say their kind already, so their accessible name is the words alone.*

**On a phone.** Nothing changes. The table scrolls sideways inside its card, as every wide table does (`direction.md` §3, Tables), and the sentence wraps in the What column. That column keeps its 256px minimum, and gets `overflow-wrap: anywhere`, so a long Key Vault secret name breaks rather than widening the table. Links in a sentence are exempt from the 24px target size (WCAG 2.5.8, inline), and the 21px line keeps two wrapped links apart. *Superseded by `audit-table-phone.md` (#365).*

One thing I noticed and left alone: at 375px, When and Who fill the screen, so What starts almost off it and every row needs a sideways scroll. That's true today, with or without links. Stacking When and Who over What on a phone would fix it. It's a change to the audit table, not to links, so it's a follow-up to file, not part of this.

## 5. Knowing an object is gone, and who may open it

The audit log is append-only and keeps no foreign keys: an entry's `teamId` "may since have been deleted" (`openapi.yaml:6897`). So something has to say whether a name still leads anywhere. The same question covers permissions: a link must not lead to a page the reader can't see.

| | A. The API resolves each page (recommended) | B. Soft links | C. Decide when the entry is written |
|---|---|---|---|
| How | With a page of entries, the API returns the objects on it that exist and that the reader may open | Every name with an ID is a link. A dead one opens the page's not-found state | A link unless this entry removed the object. What #293 does |
| Deleted objects | Plain text, as #294 asks | Links that go nowhere | Plain in one entry; a dead link in every older one |
| Lookups | One for each kind of object on the page: at most 8 for up to 100 entries | None | None |
| Permissions | Decided by the API, once | The web app repeats each page's rule | The web app repeats each page's rule |
| Cost | An API change, with tests | Nothing | Nothing |

**Recommended: A.** B and C are free, but they fail the one thing #294 states plainly: a deleted object's name is plain text. And the dead links would be common exactly where people read: releasing a claim deletes the app registration's Rotation bindings, so every earlier rotation entry would point at a missing page.

### 5.1 The shape

`AuditPage` gains one required field, `objects`: the objects this page's entries name that exist now and that the reader may open.

```yaml
AuditPage:
  entries: [...]
  nextCursor: ...
  objects:
    - { type: app_registration, id: 7c1e… }
    - { type: rotation_binding, id: 0f3a… }
    - { type: team, id: 52b9… }
```

`type` is one of `app_registration`, `rotation_binding`, `team`, `account`, `entra_tenant`, `key_vault_connection`, `key_vault` and `mail_connection`: the audit target types that have a page. An `account` is in the list only while it's a member of the Organization.

The web app links a name when its object is in the list, and otherwise shows it plain. It needs no rule of its own about deletion or roles.

A list for the page, not a flag on each entry, because a page repeats itself: all 50 entries of an app registration's Activity name the same app registration.

### 5.2 How the API fills it

1. **Take the entries as they'll be sent**, after what the reader may not see has been left out (`withoutKeys`, `audit.go:499`). So an ID the reader doesn't get is never resolved. This is the part that keeps a former Team's Registered vault, or the connection behind a vault, from leaking through a link.
2. **Collect the IDs**: each entry's target, its three fields, and the details keys that hold an object's ID, at any depth: `accountId`, `teamId`, `appRegistrationId`, `bindingId`, `registeredVaultId`, `keyVaultConnectionId`, `entraTenantId` and `tenantId`. A value is an ID, or a `from` and `to` pair of them.
3. **One lookup for each kind**, by primary key, always within the reader's Organization: `SELECT id FROM teams WHERE organization_id = $1 AND id = ANY($2)`. An Activity already reads its page in one read-only snapshot (`activity.go:121`); the lookups join it.
4. **Drop what the reader may not open.** For anyone but an Organization admin, that's the five kinds whose pages are admins' (§3.1).

Reading the keys by name, rather than keeping a list for each action, means a new action's links work as soon as it names its IDs the usual way. A test should fail on a details key ending in `Id` that's neither one of these nor on a short list of IDs that aren't objects (`keyId`, `clientId`, `appId`, `objectId`, `extraAddressId` and the like). *(inference: I think this is the smaller and safer of the two, but a list for each action beside `specs` would also work. The builder may choose.)*

### 5.3 What's left to chance

An object deleted after the page loaded keeps its link until the page reloads. It opens the object's not-found state, which all seven pages have. That's B, as the fallback for the minute or so it can happen.

## 6. Permissions

**A link is offered only when the reader may open its page** (D2). The API decides, in step 4 above.

In practice:

- **An Organization admin** gets every link.
- **A Team member** reads two Activities. In both they get app registrations, Rotation bindings and Teams, which any member may open. Members, Registered vaults and connections stay plain text: a Team member already sees those names today, and still can't open them.

The case in the brief, a Team member reading an entry that names another Team's object, comes up in one place: an app registration's Activity goes back over the Teams that claimed it before. There the earlier Team's name becomes a link to its page, which any member may open, and which shows someone outside the Team only what the Teams list already does. Its Rotation bindings were deleted when it released the claim, so they're plain. Its Registered vault's name is already left out (`TeamDetails`), and because the API resolves only what it sends, a link can't bring it back.

Nothing in this design shows a reader a name they don't see today. It only makes some of the names they already see into links.

## 7. What must change in what's stored

**Two actions get new details. Nothing else changes, and nothing is backfilled.**

| Action | Today | Add |
|---|---|---|
| `key_vault.registered` | `connection` (its name), `connectionKind`, `clientId` (`server/internal/keyvaults/keyvaults.go:517`) | `keyVaultConnectionId`, when the kind is a Key Vault connection. An Entra connection is already the entry's `entraTenantId` |
| `key_vault.connection_changed` | `changes.connection`, `changes.connectionKind` and `changes.clientId`, each with `from` and `to` (`keyvaults.go:652`) | `changes.keyVaultConnectionId` and `changes.entraTenantId`, each with `from` and `to`, null on the side that isn't that kind |

*As built (slice 5): both are recorded from then on. An older `key_vault.connection_changed` still links its new connection when that's an Entra connection, as the entry's `entraTenantId` is its Entra tenant. A binding's vault's connection, `vaultConnectionId`, isn't linked: no sentence names it, and D3 names the vault. A binding moved to an unregistered vault, or to one the reader doesn't get, gains no words: only a Registered vault is named.*

Both are details only an Organization admin reads, in entries only they read, so there's nothing to add to `AdminDetails`.

**Old entries.** One rule covers them: a name is a link only when its entry holds the ID and the API says it can be opened. So:

- The two actions above, written before the change, keep their connection's name as plain text. The vault still links.
- An entry from before #293's columns that the migration couldn't match has no `teamId` or `appRegistrationId`. Its names are plain.
- Nothing looks broken: an old entry reads as every entry reads today.

**No backfill** (D7). Migration 00024 did rewrite old entries once, to fill the three new columns, and had to switch off the append-only trigger to do it (`00024_audit_related_objects.sql:42`). That was worth it for the filters. Here it would buy a link on the connection's name in the few old entries of two admin-only actions.

## 8. The web app: one definition of a sentence

Today the sentence is a string, and the link is found by searching it for the name after some lead-in words. With several links that gets fragile: the lead-in is a second copy of each sentence's wording, and two objects can share a name.

**Recommended: build the sentence from parts.** `describeAuditEntry` returns text and object references in order, from the same one `switch`:

```ts
case "app_registration.claimed":
  return s`Claimed ${app(e)} for ${team(e)}${claimMethod(text(d, "method"))}`;
```

`app(e)` is the name and the ID to link it by. Joining the parts gives the plain sentence, so `labels.test.ts` keeps pinning every sentence's words through the change. `AuditTable` renders each reference as a link when the page's `objects` has it and it isn't the page's own object, and as text otherwise. `auditObject`, `splitAround` and the special cases for `.removed` actions all go.

## 9. Slices

| # | Slice | Size | What ships |
|---|---|---|---|
| 1 | **API: the objects a page can open.** `AuditPage.objects` (§5), on the audit log and each Activity. Tests: an object gone, an object of another Organization, an admin-only kind for a Team member, and an ID in a detail the reader doesn't get | **M** | Nothing visible |
| 2 | **Web: sentences from parts.** §8, with #293's four kinds moved onto it. The page's own object goes plain (D5), and so does an older entry's link to something since removed. `direction.md` §3 (Detail page layout) says the new rule | **M** | Two small fixes to today's links |
| 3 | **App registrations, Rotation bindings and Teams.** 53 actions: rotation, cleanup, claims and exemptions, Teams, Membership requests, a Team's email, sharing a vault. The first links a Team member gets. e2e and axe in both themes | **M** | Most of #294 |
| 4 | **Members**, for Organization admins. 9 actions | **S** | |
| 5 | **Vaults and connections.** The two new details (§7), then 7 actions: registering a vault and changing its connection, the unregistered-vaults setting, a binding's vault when it's created or moved (D3), and a Team's default Key Vault | **S** | The only slice that changes what's stored |
| 6 | **Places, and Who** (§12). Names with a place but no page, and the Who column. Three parts: M, M and S | **M, M, S** | Proposed |

Each is its own pull request, in this order. 3, 4 and 5 don't depend on each other, only on 2.

I'd keep #294 as the parent and file the five as sub-issues (D8).

## 10. Decisions for the owner

| # | Decision | Recommendation |
|---|---|---|
| D1 | How Lookout knows an object is gone (§5) | **The API resolves each page.** Soft links and deciding at write time are free, but leave dead links wherever a binding or Team has been deleted |
| D2 | Whether to link only what the reader may open (§6) | **Yes, decided by the API.** A Team member never gets a link to a member, a Registered vault or a connection |
| D3 | A binding's vault. #294 says an entry about a Rotation binding links to "its vault". Only two of the 16 binding actions store the Registered vault, and no binding sentence names it | **Name and link the vault where the entry is about choosing it:** when the binding is created, and when it's moved to another vault. Elsewhere the binding's link is one click from its vault. The other way is to store the vault on every binding entry and add "in Payments production" to every rotation's sentence: 14 more actions with new details, and three links in the log's most common row. This differs from the issue |
| D4 | The Who column. It names an Account on every row | ~~Don't link it now.~~ **Revised by the owner: link it**, to the member's page, for Organization admins (§12.4). The log is for getting from an entry to what it names, and Who names someone on every row. The first answer weighed the extra links; the owner weighs the click saved more |
| D5 | The page's own object in its Activity (§4, rule 6) | **Plain text.** It changes an Entra tenant's and a Key Vault connection's Activity, which link to themselves today |
| D6 | Things with a list but no page: a claim request, a Membership request, an Invitation, an extra address, a client secret, the Organization defaults | ~~Not linked.~~ **Revised by the owner: linked to the place that shows it** (§12). Their reasoning: someone reading the log, above all an Organization admin far from the object, should click a name and be reviewing that thing at once. Anything a person can see in the portal is one click from the entry that names it, whether or not it has a page of its own. What's gone stays plain. The platform audit log still gets no links (§3.4) |
| D7 | Backfilling old entries (§7) | **No.** They read as they do today |
| D8 | Splitting #294 | **Five sub-issues**, as §9 |
| D9 | Slice 6: marking the one client secret a link names (§12.3) | **Add `?clientSecret=<key ID>`**, built as `?binding=` is. An app registration keeps its superseded client secrets, and Lookout names them alike, so the tab alone doesn't show which. **S** |
| D10 | Slice 6: the overrides a Lock cleared, a list of up to dozens (§12.5) | **The list stays text; the words for the defaults link to where the Lock is.** Each app registration in the list has an entry of its own beside it, which links it. Linking the list means dropping the cap of three for it |
| D11 | Slice 6: who gets links to a Team's Defaults, digest and extra addresses (§12.2) | ~~Organization admins only, for now.~~ **The owner chose Team members and owners too**: whoever can open the tab. The API checks the reader's role on each Team, read once with a page's objects: a Team's Defaults and Team digest for its Team members, its extra addresses for its Team owners |
| D12 | Slice 6: a decided request opens Requests, Decided, filtered to its kind and Team, with no mark (§12.2) | **Yes, with the parameters there are.** The row is in a short, filtered list. A `?request=<id>` mark is a follow-up if it's needed: Decided shows the newest 100 of each kind, so a very old request may not be in it |

## 11. Unsure of

- **The kind in a link's accessible name** (§4). "The Rotation binding payroll-api-client-secret, Rotation binding" says the kind twice to a screen reader where the sentence already has it. I chose the same rule everywhere over a shorter reading. I haven't tested it with a screen reader.
- **The lookups' cost.** At most 8 primary-key lookups for a page should be small beside the page's own query, but I didn't measure it. `TestAuditLogPerformance` should grow a case.
- **A member who left and came back.** `account` means "is a member now", so their name links again in entries from before they left. I think that's right, since the page is the same person's.
- **A Team's page for someone not on it.** It opens, and shows little. I've counted it as openable because the Teams list links to it for everyone already.
- **I didn't run the app.** The mockup uses the real tokens and the table's real widths, but the rows are drawn by hand, and I read the phone's behaviour from the classes in `AuditTable.tsx`.

## 12. Slice 6: names with a place but no page, and Who

**Approved and built.** It revises D6 and D4 (§10), on the owner's word: the log is for getting from an entry to the thing it names, so anything a person can see in the portal is one click from the entry that names it. Sentences are read from `feat/audit-links-objects` at `689ffa83` (slices 3 to 5); routes and pages from `b5c087a0`. Addresses are under `/o/<slug>`.

No mockup: nothing here looks new. A link is a data link, a marked row is the Rotation bindings table's, and words that are a link are #293's ("this Entra tenant").

### 12.1 The rules

1. **Each thing links to its own place.** A place is a page, a tab of one, or a filtered list. A name's link doesn't depend on its sentence: "Payments" always opens the Team, and the Team's defaults are their own link, to its Defaults tab.
2. **The link is the name, where there is one**: a client secret's name or key ID, an address. Where the sentence only has words for the thing, the words are the link: "claim request", "defaults", "Team digest". The sentences keep their words (§4, rule 3).
3. **The API still decides** (D1, D2). Each kind of thing is a kind in `AuditPage.objects`, there only while it exists and the reader may see it where the link goes. Gone, or out of reach, is plain text, unmarked.
4. **The page's own object is still plain** (§4, rule 6), but a part of it on another tab is a link: in a Team's Activity, "defaults" opens that Team's Defaults tab.
5. **Still at most three links in a sentence, and names come first.** When a sentence would have four, the words-link is the one left plain: "Changed the [Payments] Team’s defaults: Key Vault [Old] → [New]".

### 12.2 The inventory

Every name slices 3 to 5 leave plain, apart from what's gone.

| Still plain | Entries | Place | `objects` kind, and who gets it | The ID the entry holds | Linked? Size |
|---|---|---|---|---|---|
| **A client secret**, by its name or key ID | A Note on one (`note.edited`); `exemption.set`, `.changed`, `.removed`; `rotation_binding.cleanup_forced`, `.cleaned_up`, `.cleanup_failed`, `.repaired`; `client_secret.orphan_reported`, `.orphan_deleted` | `/app-registrations/<id>?tab=client-secrets`. No parameter marks one today. Add `?clientSecret=<key ID>` (§12.3, D9) | New: `client_secret`, its ID the key ID. Any member, as the page is | `d.keyId` or `d.clientSecretKeyId`, and the app registration field. All hold them | **Yes. S**, with the mark. One Lookout deleted is gone from its list, so `.cleaned_up` and `.orphan_deleted` are plain by rule 3 |
| Several client secrets with one name | `client_secret.orphan_ambiguous` | The same tab, no mark | `client_secret`: any of `d.keyIds` | `d.keyIds` | **Yes**, to the tab. XS |
| **A claim request** | `claim_request.approved`, `.denied`, `.cancelled` | `/requests?tab=decided&kind=claim&teamId=<Team ID>`. All three parameters exist | New: `claim_request`. Whoever the Requests list shows it to: Organization admins, the Team's members, the requester (`claims.sql:84`) | target, and the Team field | **Yes**: "claim request" is the link. No mark (D12) |
| **A Membership request** | `membership_request.approved`, `.denied`, `.cancelled`; `team.member_added` by an approved one | `/requests?tab=decided&kind=membership&teamId=<Team ID>` | New: `membership_request`. The same rule | target, or `d.membershipRequestId` | **Yes**: "request", or "Membership request", is the link |
| A request just submitted | `claim_request.submitted`, `membership_request.submitted` | While it's pending, the app registration's page, above its tabs, and the Team's page | | | **Nothing to add.** The sentence has no word for the request, and its links already open the page that shows it |
| **An Invitation**, by its email address | `invitation.sent`, `.resent`, `.role_changed`, `.revoked`, `.accepted`, `.declined` | `/members?tab=invitations`. It lists every Invitation, whatever its status | New: `invitation`. Organization admins | target | **Yes.** No mark: a short table, and the address is in it |
| **A Team's extra address** | `team.extra_address_added`, `.changed`, `.removed` | `/teams/<id>?tab=notifications` | New: `extra_address`. Organization admins (D11) | `d.extraAddressId`, and the Team field | **Yes.** `.removed` is plain: it's gone |
| **An extra address of the Organization digest** | `organization.digest_extra_address_added`, `.changed`, `.removed` | `/email/extra-addresses` | `extra_address`. Organization admins | `d.extraAddressId` | **Yes** |
| **A Team's defaults, and their Locks** | `team.rotation_defaults_changed`, `.rotation_defaults_cleared`; `app_registration.overrides_cleared` by a Team's Lock | `/teams/<id>?tab=defaults` | New: `team_settings`, its ID the Team's. Organization admins (D11) | The Team field, or `d.teamId` | **Yes**: "defaults", or "default Key Vault", is the link |
| **A Team's digest, and who gets its email** | `team.digest_changed`, `.digest_sent`, `.email_opt_out_changed` | `/teams/<id>?tab=notifications` | `team_settings` | The Team field | **Yes**: "Team digest", or the group ("Routine updates"), is the link |
| **The Organization defaults, their Locks, the time zone, Orphan handling** | `organization_defaults.changed`, `.overrides_cleared`; `app_registration.overrides_cleared` by an Organization Lock; `organization.time_zone_changed`, `.orphan_handling_changed` | `/defaults`. One page; no tab | New: `organization`, its ID the Organization's, as the Mail connection's is. Organization admins | None needed | **Yes**: "Organization defaults", "time zone", "Orphan handling" |
| The schedule for extra addresses | `organization.digest_extra_schedule_changed` | `/email/extra-addresses` | `organization` | None needed | **Yes**: "Organization digest to extra addresses" |
| The setting for unregistered vaults | `key_vault_settings.updated` | `/key-vaults` | `organization` | None needed | **Yes**: "what new Rotation bindings may use". Its connections link first (rule 5) |
| An app registration's Note | `note.edited` | `/app-registrations/<id>?tab=details` | `app_registration`, as now | The field | **Yes**: "Note". XS |
| **A Subscription** | `subscription.created`, `.updated`, `.deleted` | `/notifications#subscriptions`, which shows a person only their own | New: `subscription`. Only the person whose it is | target | **Yes, for your own.** Anyone else's is nowhere in the portal, so it's plain. `.deleted` is plain |
| **The overrides a Lock cleared** | The lists in `organization_defaults.changed`, `.overrides_cleared`, `team.rotation_defaults_changed` and `app_registration.overrides_cleared` | Each one's Rotation binding or app registration | | Each item has `id` and `appRegistrationId` | **No: the list stays text** (D10, §12.5) |
| **Who** | Every entry an Account wrote | `/members/<account ID>` | `account`, as now. Organization admins | The entry's actor | **Yes** (D4 revised, §12.4). S |

44 actions name something slice 6 can link, and 16 of them have no link today.

**Requests, without a mark.** A decided entry's request is on the Decided tab. The link filters that tab to the request's kind and Team, so the row is one of a few. The tab shows the newest 100 decided requests of each kind in the Organization (`web/src/api/queries.ts:1521`), so a very old one may be missing: the link then opens the right list without it. I'd accept that and add `?request=<id>` only if it turns out to matter (D12).

**Team parts, for admins.** A Team's Defaults tab and digest are for its members and Organization admins, and its extra addresses for its owners and admins: none of them is everyone who may open the Team's page. To give Team members and owners these links, the API needs the reader's role on each Team an entry names. I'd start with Organization admins (D11): for a Team member these are tabs of the page they're reading.

*As built: the owner chose Team members and owners too (D11). The objects query reads the reader's Teams once, with their roles, so a page still costs one query for its objects. A `team_settings` is offered to the Team's members, a Team's `extra_address` to its Team owners, a `claim_request` to its Team's members and its requester, and a `membership_request` to its Team's owners and its requester: the Requests list shows a Membership request to the Team owners who decide it, not to every Team member, so the link follows the list rather than the claim request's rule. A deleted Team's request stays in the list with no Team, so it's still offered, and its link filters Decided to its kind alone: a Team filter would show nothing. The Organization's settings, `organization`, are offered to an Organization admin on every page with an entry, with no lookup: entries name them in words alone, some without the Organization as their target (`app_registration.overrides_cleared`), and the Organization being read exists. A client secret is looked up by its app registration and key ID together, which the table's unique index serves; a details key ID pairs with the `appRegistrationId` beside it, or else the entry's. Several client secrets with one name (`d.keyIds`) are a list under ObjectIDKeys' `keyIds`.*

### 12.3 Marking one client secret

`?clientSecret=<key ID>` on the app registration's page does what `?binding=<id>` does: it opens the Client secrets tab, scrolls the row into view and marks it (`--surface-2`, a 3px `--accent` inset bar, `aria-current`), and once read it leaves the URL. An ID that isn't there marks nothing. It's the key ID because every entry holds it and the row shows it.

It's worth adding: an app registration keeps its superseded client secrets until they're cleaned up, and Lookout names the ones it creates alike ("Lookout: payroll-secret 2026-11-02"), so an entry names one row among several that differ by a date.

A binding's own client secrets need nothing: "Rotated billing-api’s client secret into [payroll-secret]" already links the binding, whose page lists them. So do a connection's: its page shows its client secret.

### 12.4 Who

The name in the Who column is a data link to the member's page, for Organization admins, at the cell's 500 weight. The role under it isn't part of the link. "Lookout" is plain, and so is anyone who isn't a member now: someone removed, or a Platform operator acting from outside.

The API adds each entry's actor to the IDs it resolves (§5.2, step 2). Nothing else changes: `account` is already a kind, and already admins'. It's outside the sentence, so it doesn't count toward its three links.

### 12.5 Left plain, and why

- **The overrides a Lock cleared** (D10). "Locking cleared 12 overrides: Lifetime 90 days on the Rotation binding payroll of Payroll API; …" would be twelve links or more, and the cap is three. Linking the first three and not the rest reads as a fault. The words for the defaults link to where the Lock is, and each app registration in the list has its own entry, written with it, which links it; its bindings are that page's first tab.
- **What Lookout changed in the allowed domains** (`organization.extra_address_settings_changed`). "Allowed fabrikam.example, and removed tailspin.example" is a list of changes with no word for the setting. A link needs new words, such as "Changed the [Allowed domains]: …". That's a wording change, cheap if the owner wants it.
- **Another app registration, by Entra's application ID** (`rotation_binding.rotation_refused`). Lookout may not have it, and the sentence has no name for it.
- **A binding's extra address, and a member's own Organization digest.** The first is on the binding's page, which the sentence links. The second is on nobody's page but its member's.
- **The platform audit log** (§3.4). Its API has no `objects`, and its readers needn't be members. A separate issue, if wanted.

### 12.6 Back and Forward

Every link here is a plain link to an address the route already checks, so it opens one history entry, as `direction.md` §3 (Back and Forward) says of a link to a tab. Back returns to the log with its filters and scroll.

- `?tab=…` on a Team's, an app registration's and the Members page, `/requests?tab=decided&kind=…&teamId=…`, and the routed `/email/extra-addresses` are all tabs a link may open. None is opened by a redirect or a second navigation.
- **`?clientSecret=` is a one-time instruction**, like `?binding=`. The link opens an entry; the page then opens the Client secrets tab and takes the parameter out by changing that entry, through `useUrlTab` with `replace`. Back and Forward don't mark the row again. `validateAppRegistrationSearch` keeps it alone, as it does `binding`; `direction.md` lists it beside `?binding=`; `web/e2e/history.spec.ts` gets a case.
- **From an Activity to another tab of the same page** (rule 4) is a link too, so it opens an entry, and Back returns to the Activity with its filters, which stay with that entry.
- `/notifications#subscriptions` is a link to a page; the fragment scrolls, as it does from an email.

### 12.7 Copy and accessibility

- **A client secret's link is its name, or its key ID when it has none.** "the superseded client secret [ci] of [billing-api]": the kind words stay outside the link (§4, rule 1). No sentence describes one by its hint, and none should start to.
- **An address is the link**: "Invited [ana@fabrikam.example]", "Added [it-ops@contoso.example] to the email of [Payments]". It's a data link, the text's own colour, so it doesn't read as a link that sends mail.
- **Words that are a link stay short**, so three don't run together: "Approved [Alex Kim]’s [request] to join [Payments]", not "[request to join]".
- **Accessible names** start with the visible words (WCAG 2.5.3), in the `aria-label`, as built in slice 2:

| The link shows | A screen reader hears |
|---|---|
| ci | "ci, client secret" |
| ana@fabrikam.example | "ana@fabrikam.example, Invitation" |
| it-ops@contoso.example | "it-ops@contoso.example, extra address" |
| claim request | "claim request, Payments, billing-api" |
| request | "request, Alex Kim, Payments" |
| defaults | "defaults, Payments" |
| Team digest | "Team digest, Payments" |
| Organization defaults | "Organization defaults" |
| Subscription | "Subscription, yours" |
| Alex Kim, in Who | "Alex Kim, member" |

A name gets its kind, as now. Words get the names in the sentence that say which one, so ten "claim request" links in a list of links can be told apart. Words that say it all, such as "Organization defaults", are alone, as "Mail connection" is.

### 12.8 What's stored

**Nothing new.** Every entry above already holds the ID its link needs. An older entry that doesn't, such as a Note on a client secret from before its key ID was recorded, is plain, by §7's one rule.

In `server/internal/audit/objects.go`, `keyId`, `clientSecretKeyId`, `extraAddressId` and `membershipRequestId` move from `NotObjectIDKeys` to `ObjectIDKeys`. `clientSecretId` stays: it's Lookout's own ID, and the kind goes by key ID. The other key IDs stay too, as no sentence names them.

**New `objects` kinds:** `client_secret`, `claim_request`, `membership_request`, `invitation`, `extra_address`, `team_settings`, `organization` and `subscription`. Only `client_secret` and the two requests go to anyone but an Organization admin, and `subscription` only to its owner.

### 12.9 Parts and size

| Part | What | Size |
|---|---|---|
| 6a | **API.** The eight kinds, each with its own rule for who gets it, and each entry's actor. Tests as slice 1's: gone, another Organization's, and a reader who may not see it | **M** |
| 6b | **Web.** Who; the places of §12.2 in `auditNamePage`; words as links, with their accessible names; names first under the cap. e2e and axe in both themes. `direction.md` §3 (Detail page layout) says the rule | **M** |
| 6c | **Marking a client secret.** `?clientSecret=`, the marked row, and the client secret links | **S** |

6b and 6c need 6a. Nothing is stored, migrated or backfilled.

### 12.10 Unsure of

- **An email address as a link.** It's quiet, but someone may still expect it to open their mail.
- **The accessible names of words** (§12.7). I haven't tested them with a screen reader, as §11 says of the rest.
- **How many links an admin's row now has**: up to three in What, and one in Who. They're data links, with no accent colour at rest, so I expect it to read as it does today. I didn't run it.
- **A Subscription's link** is only ever for the reader's own, in the audit log, so few people will see one. It's here because the rule is the same for everything; it's the first to drop if 6a runs long.
