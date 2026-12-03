# Organization admin email: extra addresses and an Opt-out

**Status: approved, with D1 to D15 as recommended (2026-12-03).** The owner also answered §14's five questions, each as recommended. **All four slices are built**: groups and extra addresses, server; the Email page's tab; the Opt-out, server; and the Opt-out, web (as built: §12). The owner asked for both parts on 2026-12-03, as one feature, with no safeguard that keeps someone receiving.

**Mockup:** [`admin-email/mock.html`](admin-email/mock.html). Open it in a browser. It follows the system theme, and has a Light and Dark control. It shows the Notifications page's new card, the stop link's question, the Email page's new tab with its two tables and its Save, the Add dialog, and the two email footers. Every name in it is a placeholder.

Code references are `path:line` on `main` at `56481269`. A sentence marked *(inference)* is my reasoning, not something I read in the code.

## 1. Summary

**The problem.** Some email goes to every Organization admin only because they're one. It can't go to a distribution list, and no admin can turn it off. In an Organization where most people are admins, the owner wants it to reach a list, and each admin to be able to stop their own copy: Lookout can't tell who is on a list, so it can't remove the double itself.

**Recommended:**

1. **Name it.** "Organization admin email" becomes a glossary term: the email that goes to every Organization admin because they're one. It has **three groups**: **Routine updates**, **Needs attention** and **Claim requests** (D1, D2). The first two are the Team's groups, with the same meaning.
2. **An Organization admin's Opt-out**, one for each group. They set it on their Notifications page, in a new card, **As an Organization admin**, saved with the page's one Save, or from a stop link in the email's footer, which asks first (D5, D12).
3. **Every group can be turned off, Claim requests included, and nothing checks that anyone is left** (D3, D4). No warning, no dialog about being the last. The table of who gets what says "0 of 6" and that's all.
4. **An Opt-out removes the Organization admin path only**, as a Team's removes the Team's paths only. An admin who is also on the Team, or whose Subscription matches, still gets that email, once, with that path's footer (D11).
5. **Organization admin extra addresses**: a list of its own, under the existing guardrails, unchanged: Allowed domains, an Organization member's address refused, 20 at most, 20 additions an hour, Blocked, a first notice, a footer that names the role that can remove it and the Notification contact, `List-Unsubscribe`, and no one-click unsubscribe (D6, D10). Each address has a switch for each group. A new one's groups are chosen in the Add dialog and start as Needs attention only (D9).
6. **A new tab on the Email page, Organization admin email**, holds one card, "Who gets Organization admin email": each Organization admin's choices, read-only, then the extra addresses, with the tab's one Save (D7, D8). Only Organization admins see it.
7. **An admin's Opt-outs end when they stop being an Organization admin** (D13). Each change, to an Opt-out or an address, is in the audit log (D14).
8. **Four slices**, addresses first, since they're what the owner's Organization waits on (§12).

**What doesn't change:** who decides anything, what the emails say in their bodies, the Organization digest and its extra addresses, the Team's Opt-outs, and Subscriptions. No admin gets less email until they turn something off.

## 2. How it works today

| What | Today | Where |
|---|---|---|
| The Organization admin path | A resolver: if the event says `ToOrganizationAdmins`, every Organization admin of its Organization, by their email or else their UPN, with the reason `organization_admin` | `OrganizationAdmins.Resolve`, `server/internal/notify/deliver.go:73`; `ListOrganizationAdminRecipients`, `server/internal/db/queries/notifications.sql:18` |
| The order of the paths | Explicit addresses, Organization admins, Team owners, Team members, Subscribers, a Team's extra addresses. A person on several gets one email, with the first path's reason | `Resolvers`, `deliver.go:194`; `Dedupe`, `deliver.go:218` |
| A Team member's Opt-out | Removed before `Dedupe`, and only from the Team's paths. The comment names what it leaves: "their own Subscriptions, the Organization admin path, the Team owner path" | `withoutOptOuts`, `deliver.go:276`; `server/internal/optout/optout.go:15` |
| The groups | `digest`, `routine` and `attention`, for the kinds a Team's members receive. Every other kind is `GroupNone`, which no Opt-out stops | `server/internal/notify/groups.go:30` |
| Extra addresses' guardrails | One bare ASCII address; in an Allowed domain, checked at add and at each send; not an Organization member's email or UPN, ignoring a +tag; 20 on a list; 20 additions an hour for each Account, counted from the audit log; one first notice a day | `server/internal/extraaddress/extraaddress.go:20`, `:66`; `withinAllowedDomains`, `deliver.go:324`; `isExtraAddress`, `deliver.go:346` |
| The Organization digest's extra addresses | A list of its own, Organization admins only, each the Member or the Admin version | `server/internal/extraaddress/organization.go:19`; `00039_organization_digest_extra_addresses.sql:13` |
| An admin's footer | "…because you’re an Organization admin of Contoso." No stop link, no advice | `Reason.view`, `server/internal/notify/reason.go:238` |
| An extra address's footer | The role that can remove it, the Notification contact if there is one, only "Open Lookout", and a `List-Unsubscribe` `mailto:` of the contact | `reason.go:224`, `stopAdvice` `:265`, `listUnsubscribe` `:293`; `footerLinks`, `server/internal/notify/render.go:1114` |
| A Team member's stop link | `/o/{orgSlug}/notifications?team={teamId}&stop={group}`: signs in, marks the Team's row, asks, changes nothing by itself | `StopPath`, `reason.go:185`; `docs/design/email.md` §3.8 |
| Who may be told a binding's vault | Organization admins, the Team's members, and the Team's extra addresses, by who they are before Opt-outs | `mayKnowVault`, `deliver.go:367` (ADR-0013) |
| The Notifications page | One settings form: the Organization digest and From your Teams. An admin gets a closing paragraph that links to Defaults and Email | `web/src/pages/org/NotificationsPage.tsx:47`, `:107` |
| Who gets a Team's email | One card on the Team's Notifications tab: each member's choices, read-only, with a "Receiving" foot, then the extra addresses with a switch for each group | `TeamEmailCard`, `web/src/components/TeamEmail.tsx:528`; `MemberChoices`, `:619`; `AddTeamExtraAddress`, `:982` |
| The Email page | Three routed tabs: Mail connection, Deliveries, Extra addresses. Extra addresses is one settings form: the Organization digest's addresses, Allowed domains, the Notification contact | `web/src/pages/org/EmailLayout.tsx:16`; `ExtraAddressesPage`, `web/src/pages/org/ExtraAddressesPage.tsx:115` |

**The kinds on the Organization admin path**, each recorded with `OrganizationAdmins: true`:

| Kind | When | Also goes to | Recorded at |
|---|---|---|---|
| `check_failing`, `check_recovered` | A Registered vault, a Key Vault connection or an Entra connection becomes failing, or works again | Nobody | `server/internal/kvconn/email.go:117`; `server/internal/entra/health.go:359` |
| `connection_rotated` | Self-rotation replaced a connection's client secret | Nobody | `server/internal/selfrotation/rotate.go:1605` |
| `connection_rotation_failed` | A connection's self-rotation keeps failing | Nobody | `selfrotation/rotate.go:948`, `:1707` |
| `connection_expiry_warning` | A connection's client secret nears its expiry and Lookout can't or may not rotate it | Nobody | `selfrotation/rotate.go:773` |
| `connection_expiry_unknown` | Lookout can't tell which client secret is the stored one | Nobody | `selfrotation/rotate.go:727` |
| `rotation_failed` | A Rotation binding becomes failing | The claiming Team's members, the binding's extra addresses, Subscribers | `server/internal/bindings/rotate.go:1283` |
| `orphan_reported` | An orphaned client secret is left in Entra, on a connection's app registration or one no Team claims | Nobody, in that case. A claimed one goes to its Team instead | `server/internal/orphans/orphans.go:340` |
| `claim_request_submitted` | A Team asks to claim an app registration | Nobody | `server/internal/claims/claims.go:573` |

`orphan_reported` wasn't in the request's list. It's on the path, so it's in this design.

## 3. The groups

Three, for the Organization admin path only (D1, D2). Mockup 1.

| Group | Its kinds | In one line |
|---|---|---|
| **Routine updates** | `connection_rotated` | Lookout rotated a connection's client secret itself |
| **Needs attention** | `check_failing`, `check_recovered`, `connection_rotation_failed`, `connection_expiry_warning`, `connection_expiry_unknown`, `rotation_failed`, `orphan_reported` | A connection, a Registered vault or a Rotation binding has a problem |
| **Claim requests** | `claim_request_submitted` | A Team asks to claim an app registration, and waits for an Organization admin |

- **Routine updates and Needs attention keep the glossary's meaning**: what Lookout handled itself, and what someone has to act on. `rotation_failed` and `orphan_reported` are already Needs attention for a Team.
- **"It works again" goes with "it's failing".** `check_recovered` needs no action, so by the definition it's routine. But someone who gets the failing email and not the recovery is left wondering, and someone who gets only recoveries learns nothing. So the pair is one group.
- **Claim requests is new.** For a Team, the kinds that wait on a decision are in no group and can't be turned off. Here it's a group, because the owner's case needs it: the request goes to the list too, so an admin on the list gets it twice unless they can stop it (D3).
- **In code**, a second map beside `groups`, `adminGroups`, and `AdminGroupOf(kind)`. A kind on the path must be in it: a test fails on a kind recorded with `OrganizationAdmins` that has no group, so a new admin email can't be one nobody can turn off, by accident. *(inference: that test reads the kinds from a list, as `SubscribableKinds` is one.)*

## 4. An Organization admin's Opt-out

**What it is.** An Organization admin's choice not to receive one group of Organization admin email. Every group starts on, and on is the absence of a row, as for a Team's.

**What it stops.** The Organization admin path to them, and nothing else (D11). It's applied before `Dedupe`, in `withoutOptOuts`, so:

| The admin is also | They turned off | They get |
|---|---|---|
| Nothing else | Needs attention, as an Organization admin | Nothing |
| A member of the binding's Team | Needs attention, as an Organization admin | `rotation_failed` for that Team's bindings, "because you’re a member of the Payments Team", with the Team's stop link. Nothing for other Teams' |
| A member of the binding's Team | That Team's Needs attention only | `rotation_failed`, "because you’re an Organization admin of Contoso", as today |
| A member of the binding's Team | Both | Nothing |
| A Subscriber whose Subscription matches | Needs attention, as an Organization admin | It, "because one of your Subscriptions matched it" |

The order of the paths doesn't change, so an admin who turned nothing off sees no difference: the Organization admin reason still wins over the Team's.

**No safeguard** (D4). Every admin can turn every group off, with nothing listed as an extra address. Then a failing connection emails nobody. It still shows on the Overview's admin callout, on its own page, in the Admin version of the Organization digest, and in the audit log. This is the owner's direction, and the same call as for Team owners, who can now opt out of a Team's Needs attention too (`feat/owner-needs-attention-opt-out`), with no last-owner warning.

**Who may know a vault** doesn't follow the Opt-out. `mayKnowVault` reads the paths before Opt-outs, so an admin who turned Needs attention off and gets a `rotation_failed` by their Subscription is still told which vault.

**When it ends.** When they stop being an Organization admin, by a role change or by leaving the Organization (D13). Made an admin again, they start with every group on.

### 4.1 On the Notifications page

A third card in the page's settings form, after From your Teams: **As an Organization admin**. Mockup 1. Only an Organization admin sees it; nobody else is told it exists.

> **As an Organization admin**
> What Lookout emails every Organization admin of Contoso, and whether you get it.
>
> | | |
> |---|---|
> | **Routine updates**: Lookout rotated a connection's client secret | On |
> | **Needs attention**: A connection, a Registered vault or a Rotation binding has a problem or works again, or Lookout found an orphaned client secret | On |
> | **Claim requests**: A Team asks to claim an app registration | On |
>
> *Footer:* Other Organization admins can see what you turn off. Your Teams and your own Subscriptions still reach you, and you get each email once.

- Three `Setting` rows, each a `Switch`. It isn't a table: it's one person's three settings, not a collection.
- It's in the same `SettingsForm` as the Organization digest and From your Teams, so the page still has **one Save** and one save bar. A switch changes nothing until Save. One more part in `useSettingsForm`, which sends one `PUT` if any of the three changed.
- The footer links "Other Organization admins" to the Email page's new tab, where the choices are.
- The page's closing paragraph for admins stays, and gains nothing.

### 4.2 From the email's stop link

`/o/{orgSlug}/notifications?as=organization-admin&stop={routine|attention|claim_requests}` (D12). It behaves as a Team member's does: it needs a sign-in, which returns to it; the page marks the group's row in As an Organization admin, scrolls to it, and asks in a `Dialog`; then the link leaves the URL. Mockup 2.

> **Turn off Needs attention emails as an Organization admin?**
> You’ll stop getting the emails that go to every Organization admin of Contoso when a connection, a Registered vault or a Rotation binding has a problem. A Team you’re on, or one of your own Subscriptions, still reaches you. You can turn it back on here.
>
> `Keep getting them` · **`Turn off`**

`Turn off` saves at once, as the Team's does: it's the dialog's action, not a setting on the page (#417). A link the page can't act on says why and changes nothing: a group it doesn't know, a reader who isn't an Organization admin ("You aren’t an Organization admin of Contoso"), or a group already off.

## 5. Organization admin extra addresses

**What it is.** A list of mailboxes with no Account that get Organization admin email. Each has a switch for each of the three groups. A list of its own, beside a Team's, a Rotation binding's and the Organization digest's (D6).

**The rules are the existing ones, unchanged** (D10):

| Rule | Here |
|---|---|
| One bare address, printable ASCII, 254 characters at most, stored as typed, compared ignoring case, once on the list | The same (`extraaddress.Clean`) |
| In one of the Allowed domains, when it's added and each time Lookout sends | The same. `isExtraAddress` gains the new reason. Outside them it stays listed, marked **Blocked**, and gets nothing |
| Not an Organization member's email or UPN, ignoring a +tag, when it's added | The same (`checkDomainAndMember`) |
| A limit | 20 (`MaxPerOrganizationAdmins`) |
| 20 additions an hour for each Account, across every list | The same count; the new audit action joins `additionActions` |
| A first notice, `extra_address_added`, unless the Organization sent the address one in the last 24 hours | The same kind, with `list: "organization_admins"`: what it will get, and that an Organization admin can remove it |
| No one-click unsubscribe | The same: a `List-Unsubscribe` `mailto:` of the Notification contact, if there is one |
| A narrowed Allowed domains asks before it blocks addresses | The dry run counts these too, and its question names them: "on Teams, the Organization digest, Organization admin email or Rotation bindings" |

One rule follows the Team's, not the Organization digest's: **an address that's now an Organization admin's email or UPN gets nothing as an extra address**, and is marked with a neutral Pill, "Now an Organization admin", as a Team's "Now a Team member" is. The admin path reaches them, under their own choices, so listing an address can't override an Opt-out. An address that's now a plain member's keeps getting the email until it's removed, as the Organization digest's does.

**Who.** Only Organization admins see, add, change and remove them. Nobody else learns they exist.

**What it reveals.** These emails name connections, Registered vaults, app registrations, the Team that asked and why, and Lookout's errors. Everyone who can read the mailbox sees them. The Add dialog says so in a warning `Callout`, as the Admin version's does. A `rotation_failed` to one names its vault: an admin chose the address to read what admins read (`mayKnowVault` gains the reason, among those it reads as they're emailed).

**Links.** The emails' buttons open pages only an Organization admin can. A reader of the mailbox who is one signs in and gets there; anyone else is told they can't. No body changes for an extra address, but one: a claim request (below). *(inference: that's acceptable because the Admin version of the digest already links the same pages from a mailbox.)*

### 5.1 The Email page's new tab

A fourth routed tab, last: **Mail connection · Deliveries · Extra addresses · Organization admin email**, at `/o/{orgSlug}/email/organization-admins` (D7). Mockup 3. The page's description becomes "How Contoso sends notification email, what it sent, and who else gets it."

One card, **Who gets Organization admin email**, built as a Team's "Who gets this Team’s email" is:

> **Who gets Organization admin email**
> Every Organization admin gets it unless they turn it off on their own Notifications page. Extra addresses get what an Organization admin switches on.

1. **Organization admins’ choices**: a table, read-only (D8). Columns: Organization admin, Routine updates, Needs attention, Claim requests. Each cell is On or Off, as in `MemberChoices`; the reader's own row is marked "(you)". Its foot is "Receiving", with "5 of 6" under each group. Under 600px it's a block for each admin, as the Team's is.
2. **Extra addresses**: a table. Columns: Address, the three groups as switches, Last email, and Remove. An address that gets nothing has a `Pill` and why: one outside the Allowed domains is Blocked (danger), and one that's now an Organization admin's own address is "Now an Organization admin" (neutral), as a Team's "Now a Team member" is. The card's footer has `Add an address` (secondary) and "2 of 20".

- **One Save for the tab.** The switches of every address are one `SettingsForm`; the save bar counts them, and Save sends one `PATCH` for each address that changed, then reloads once. This is the Extra addresses tab's pattern (`ExtraAddressesPage.tsx:107`).
- **Add and Remove are dialogs, at once**, and keep the other changes, as there. Remove asks first: "Remove admins@contoso.example? It stops getting Organization admin email. Lookout doesn’t tell it."
- **Nothing warns when a group reaches nobody** (D4). The foot says "0 of 6". An info line under the tables says only where the admins' own switches are.
- The Allowed domains and the Notification contact stay on the Extra addresses tab. The Add dialog names the domains, as a Team's does, and the card's description links there.

**As built in slice 2** (superseded in slice 4, below), where it follows the code rather than the sketch above. Until slice 4, the card has the extra addresses alone, and says only what's true without an Opt-out: its description is "Every Organization admin gets it. Extra addresses get what an Organization admin switches on, and must be in the Allowed domains.", the footer's line "An address that’s an Organization admin’s own gets nothing here: they get it as an Organization admin.", and the Add dialog's description ends "…should be made an Organization admin instead." (slice 4 adds "so they can choose for themselves"). Blocked reads as the other lists' Pills do: "Blocked: domain not allowed" (danger) with their line on why, and, for an address that's now an Organization admin's own, "Now an Organization admin" (neutral), as a Team's "Now a Team member" is, with a line saying that admin gets the email as one. Last email reads as the Organization digest's Last sent does ("Not emailed yet", a time, "Last email failed"), not as Pills. The field is "Email address" and Remove a ghost `ConfirmDialog`, as the shared dialogs have them. The table is a stacked `Table`, each address a block under 640px. In the audit log, an added or changed address links to the tab while it's listed; once it's removed, those sentences, and the one that removed it, link the words "Organization admin email" to the tab instead.

### 5.2 The Add dialog

The shared `AddExtraAddress` (`TeamEmail.tsx:999`), with its own words and three checkboxes. Mockup 4.

> **Add an address to Organization admin email**
> For a distribution list or shared mailbox with no Lookout Account. Someone who signs in should be made an Organization admin instead, so they can choose for themselves.
>
> **Address** `[ lookout-admins@contoso.example ]`
> Must be in one of the Allowed domains: contoso.example.
>
> **It gets**
> ☐ Routine updates: Lookout rotated a connection's client secret
> ☑ Needs attention: A connection, a Registered vault or a Rotation binding has a problem or works again, or Lookout found an orphaned client secret
> ☐ Claim requests: A Team asks to claim an app registration
>
> ⚠ These emails name connections, Registered vaults, app registrations and Lookout’s errors. Everyone who can read this mailbox will see them.
>
> Lookout emails it once now, to say it was added, what it gets and that an Organization admin can remove it.
>
> `Cancel` · **`Add address`**

It starts as Needs attention only (D9). The groups are chosen here, not after, so the first notice says what it will really get.

## 6. Emails

No body changes, but one. Two footers do, and one first notice gains a case. Mockup 5.

**A claim request to an extra address names no one** (owner decision, 2026-12-03, as built in slice 1). An extra address's email never names a person, since anyone on a distribution list may read it, and a claim request names who asked and quotes their justification, which they wrote for Organization admins and which may name people. So `claim_request_submitted` to an Organization admin email extra address says "A member of the Payments Team asked for the Team to claim…", has no Requested by row, and in place of the justification says "Who asked, and why, is on the Requests page, which only Organization admins can open." (`ClaimRequestSubmittedData.ToExtraAddress`). An Organization admin's own email is unchanged.

**An Organization admin's footer** gains a stop link, first among its links, for the email's group:

> Lookout sent this to alex@contoso.example through Contoso’s Mail connection because you’re an Organization admin of Contoso.
> [Stop Needs attention emails as an Organization admin](#) · [Manage your notifications](#) · [Open Lookout](#)

The labels: "Stop Routine updates as an Organization admin", "Stop Needs attention emails as an Organization admin", "Stop Claim requests as an Organization admin". `Reason.view` builds it for `ReasonOrganizationAdmin` from the `footerContext`'s Organization slug and `AdminGroupOf` the kind. With no public base URL there's no link, as for a Team's.

**An Organization admin extra address's footer**, a new reason, `organization_admin_address`:

> Lookout sent this to lookout-admins@contoso.example through Contoso’s Mail connection because an Organization admin of Contoso added this address to Contoso’s Organization admin email. To stop these emails, ask an Organization admin of Contoso to remove it, or write to lookout-contact@contoso.example.
> [Open Lookout](#)

Without a Notification contact it ends "…to remove it." It links only to Open Lookout: no stop link and no "Manage your notifications", which would lead to a sign-in the mailbox doesn't have. With a contact, its header is:

`List-Unsubscribe: <mailto:lookout-contact@contoso.example?subject=Remove%20lookout-admins%40contoso.example%20from%20Contoso%27s%20Organization%20admin%20email>`

**The first notice** (`extra_address_added`, `list: "organization_admins"`): title "This address now gets Contoso’s Organization admin email", a definition table of the three groups, On or Off, and the same footer. It names no person: "an Organization admin of Contoso added it".

**`docs/design/email.md`** §3.8 gains the two sentences, the link and two rows of its table, and §3.13 the subject. The sample gallery gains `check_failing_stop_link`, `check_failing_admin_address`, `…_admin_address_contact` and `extra_address_added_organization_admins`.

**The Deliveries tab** shows the new reason as a neutral pill, "Organization admin extra address", beside `organization_digest_address`'s (`web/src/labels.ts:117`).

## 7. Glossary

Changed and new terms, to be made in the slice that builds each.

**New: Organization admin email.**

> **Organization admin email**:
> The email Lookout sends to every Organization admin because they're one, in three groups: **Routine updates** (Lookout rotated a connection's client secret), **Needs attention** (a connection, a Registered vault or a Rotation binding has a problem, or an orphaned client secret was left on an app registration no Team claims) and **Claim requests**. It goes to each Organization admin who hasn't opted out of its group, and to the Organization admin Extra addresses that get it.
> _Avoid_: Admin alerts, admin notifications, system email

**Opt-out** gains a second sense. Its Team sentences are that branch's to change: `main`'s "A Team owner can't opt out of Needs attention" goes with `feat/owner-needs-attention-opt-out`, which lets them. The slice that adds this sense leaves the Team sentences as it finds them:

> … An Organization admin's is their choice not to receive one group of Organization admin email. It stops only what reaches them as an Organization admin, never their Teams' email or their own Subscriptions, and ends when they stop being one. They set it on their Notifications page, or from the link in the footer of the email. Nothing keeps a group from reaching nobody.

**Extra address**: after "An Organization admin adds one to the Organization digest, …", add "…, or to Organization admin email, choosing which of its three groups it gets (a new one gets only Needs attention, unless they choose otherwise as they add it)." And in the last sentences: "…only Organization admins the Organization digest's and Organization admin email's. One that's now an Organization admin's own address gets nothing as an Extra address."

**Organization admin** gains: "They get Organization admin email unless they opt out."

**Health check**: "They're emailed once when…" becomes "Organization admin email says so once when…", so it covers the extra addresses and the Opt-out without listing them.

**Notification event** needs no change: Routine updates and Needs attention keep their meaning, and the new term lists the admin kinds.

## 8. API

Openapi-first (ADR-0008). All under `/api/v1/orgs/{orgSlug}/organization-admin-email`, tag `organization-admin-email`. Every one is for Organization admins only: anyone else gets 403 `forbidden`.

| Operation | Path | What |
|---|---|---|
| `getOrganizationAdminEmail` | `GET /` | `choices` (each Organization admin, by name: `account`, `receives`), `receiving` and `admins` (the counts), `extraAddresses`, `extraAddressLimit`, `allowedDomains` |
| `getMyOrganizationAdminEmail` | `GET /me` | `receives`: `{routine, attention, claimRequests}` |
| `setMyOrganizationAdminEmail` | `PUT /me` | The same body, all three required; a body that leaves one out gets 400. Answers what they get now. Each group that changes is audited; the same choices again record nothing |
| `addOrganizationAdminExtraAddress` | `POST /addresses` | `{address, receives}`. Answers the address and `noticeSent`. Refused as a Team's is, in the same order: 400 `invalid_address`, 429 `rate_limited`, 409 `already_listed`, 409 `limit_reached`, 409 `no_allowed_domains`, 400 `domain_not_allowed`, 409 `is_organization_member` |
| `setOrganizationAdminExtraAddress` | `PATCH /addresses/{addressId}` | `{routine, attention, claimRequests}`, all three required, as a Team's extra address takes them. As built: PATCH, as `setTeamExtraAddress` and `setOrganizationDigestExtraAddress` are |
| `removeOrganizationAdminExtraAddress` | `DELETE /addresses/{addressId}` | 204 |

- `OrganizationAdminEmailReceives` is a schema of its own, not `TeamEmailReceives`: its third group differs.
- An extra address has `id`, `address`, `receives`, `addedAt`, `lastDelivery` and `blocked` (`domain` or `organization_admin`), as a Team's has.
- The dry run of `setExtraAddressSettings` (`dryRun`, `openapi.yaml:6497`) counts this list's addresses among those a change would block.
- The delivery reason enum gains `organization_admin_address`.

## 9. Data

One migration for each of slices 1 and 3. A sketch:

```sql
-- Slice 1
CREATE TABLE organization_admin_extra_addresses (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    address text NOT NULL CHECK (char_length(address) BETWEEN 3 AND 254 AND address = btrim(address)),
    address_key text NOT NULL CHECK (address_key <> ''),
    receives_routine boolean NOT NULL DEFAULT false,
    receives_attention boolean NOT NULL DEFAULT true,
    receives_claim_requests boolean NOT NULL DEFAULT false,
    added_by uuid REFERENCES accounts (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (organization_id, address_key)
);
-- notification_deliveries.reason: add 'organization_admin_address' to its
-- CHECK (00038:36), and a partial index on it for the Last email column,
-- as 00038 and 00039 each add one.

-- Slice 3
CREATE TABLE organization_admin_email_opt_outs (
    organization_id uuid NOT NULL,
    account_id uuid NOT NULL,
    email_group text NOT NULL CHECK (email_group IN ('routine', 'attention', 'claim_requests')),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (organization_id, account_id, email_group),
    FOREIGN KEY (organization_id, account_id)
        REFERENCES organization_members (organization_id, account_id) ON DELETE CASCADE
);
```

- Leaving the Organization deletes the Opt-outs by the foreign key. A change of role to member deletes them in the role change's transaction (`server/internal/tenancy/organizations.go:105`).
- **Delivery.** `ListOrganizationAdminRecipients` takes the event's admin group and leaves out the admins with an Opt-out of it, so `OrganizationAdmins.Resolve` stays one query. A new resolver, `OrganizationAdminExtraAddresses`, last in `Resolvers`, lists the addresses that get the group and aren't an Organization admin's email or UPN. `mayKnowVault` still needs every admin before Opt-outs: the resolver returns them all with a mark, and `withoutOptOuts` drops the marked ones. *(inference: that's the smaller change; the other is a second query in `withoutOptOuts`, as the Team's has.)*

## 10. Audit

All in the Notifications group, with no related object, so only in the Organization's audit log, which only Organization admins see.

| Action | Who | Details |
|---|---|---|
| `organization.admin_email_opt_out_changed` | The admin, for themselves | `group`, `receiving` |
| `organization.admin_extra_address_added` | An Organization admin | `extraAddressId`, `address`, `receives`, `noticeSent`. Counted by the hourly limit |
| `organization.admin_extra_address_changed` | An Organization admin | `from`, `to` |
| `organization.admin_extra_address_removed` | An Organization admin | `receives`, what it got until then |

- Sentences, as `auditSentence` builds them: "Alex Morgan turned off Needs attention emails as an Organization admin"; "Alex Morgan added lookout-admins@contoso.example to Organization admin email".
- A role change that ends Opt-outs says so in its own entry: `member.role_changed` gains `adminEmailOptOutsEnded`, the groups. No entry of its own.

## 11. Decisions

**The owner chose every one as recommended, on 2026-12-03.** The alternatives stay here as the record of what was weighed.

| # | Decision | Recommended | Alternatives, and what they cost |
|---|---|---|---|
| D1 | How fine is the choice? | **Three groups**: Routine updates, Needs attention, Claim requests | **One switch** for all of it: simplest, but a list that wants problems also gets every "rotated" email, and an admin can't keep Claim requests while dropping the rest. **A switch for each kind** (nine): no one wants to read nine, and each new kind is a new switch |
| D2 | Which kind is in which group? | §3's table. **"Works again" travels with "failing"**, in Needs attention | `check_recovered` in Routine updates, by the strict definition: then someone can get a problem and never its end |
| D3 | Can Claim requests be turned off? | **Yes**, as a group. The owner confirmed that a Claim request may then be emailed to nobody, and waits until someone opens Requests: no safeguard | Always sent, as Membership requests are to Team owners. Then an admin on the list always gets them twice, which is what the owner asked to end |
| D4 | What if a group reaches nobody? | **Nothing.** No refusal, no dialog, no callout. The table's foot says "0 of 6" (owner's direction) | A warning `Callout` on the tab while Needs attention reaches no admin and no unblocked address. It's not a safeguard, since it stops nothing, but it's a last-one warning, which the owner just declined for Team owners |
| D5 | Where does an admin opt out? | **Notifications page**, a card after From your Teams, in the page's one Save | The Account page: but it's about one Organization, and the email's "Manage your notifications" lands on Notifications. The new Email tab: but that's the Organization's settings, and this is a person's |
| D6 | One list or two? | **A list of its own**, beside the Organization digest's. The owner confirmed it: not merged, even for a mailbox that's on both | **One list of the Organization's extra addresses**, each row with an Organization digest version (Off, Member, Admin) and the three switches. One row for the owner's list, one table. But it renames the digest's table, API paths and three audit actions, changes a reason and a footer that are sent today, and puts the digest's shared schedule in a table where most columns ignore it: an L slice before anything new works. Worth it if a third Organization-level list ever appears |
| D7 | Where are the addresses managed? | **A new tab on the Email page**, Organization admin email, last | **A second card on the Extra addresses tab.** It keeps every extra address beside the Allowed domains, but that tab would hold three tables, chips and a field, and the admins' choices aren't extra addresses |
| D8 | Do admins see each other's choices? | **Yes, by name, read-only**, on the new tab, as Team owners see their members'. The owner confirmed it, knowing most people in their Organization are admins | **Counts only** ("5 of 6"): more private, but when a problem reaches nobody, nobody can see who to ask. **Nothing**: then the list's switches are set blind |
| D9 | What does a new address get? | **Chosen in the Add dialog, starting as Needs attention only.** The owner confirmed it: a list that should get everything has its boxes ticked once, as it's added | **Everything**: the owner's case in one click, but a noisy default for the next Organization. **Needs attention, fixed, changed after in the table**, as it was before a Team's dialog had its checkboxes: then the first notice can be wrong within a minute |
| D10 | Extra address rules | **The existing ones, exactly**, with the Team's rule that an address that's now an Organization admin's gets nothing as an extra address, marked "Now an Organization admin" (neutral), as a Team's "Now a Team member" is | The Organization digest's rule, never blocked: then listing an admin's own address overrides their Opt-out |
| D11 | A person reached two ways | **The Opt-out removes the Organization admin path only; the paths keep their order.** A Team or a Subscription still reaches them | **The Opt-out stops the event for them altogether**: one switch really means quiet, but it then overrides their own Subscriptions and their Team's choices, which no Opt-out does. **The Team's path first**: a more exact reason, but every admin on a Team sees their footers change for nothing |
| D12 | The stop link | **In an admin's footer, first; it signs in, asks, and turns off that group.** Its words, as the owner confirmed: "Stop Needs attention emails as an Organization admin", not naming the Organization | No link, only "Manage your notifications": one more click, and the Team's emails would have a link this one lacks |
| D13 | An admin made a member, then an admin again | **Starts with every group on** | Keep the choices: fewer surprises for someone moved by mistake, but a new admin can then be one who gets nothing, without having chosen it as an admin |
| D14 | Audit | **Four actions**, §10, in the Organization's audit log | No entry for an admin's own Opt-out: but a Team's is audited, and it's how "who turned this off, and when" is answered once the choices table says Off |
| D15 | Build order | **Extra addresses first**, then the Opt-out | Opt-out first: admins could go quiet before any list exists. Nothing prevents it either way; this order just doesn't invite it |

## 12. Slices

Serial, one pull request each. Each updates `GLOSSARY.md`, `direction.md` and `email.md` for what it builds.

| # | Slice | Size | What |
|---|---|---|---|
| 1 | **Groups and extra addresses, server** | M | `adminGroups` and `AdminGroupOf`, with the test that every admin kind has one. The table, the `extraaddress` service for the list under the existing guardrails, the resolver, `organization_admin_address` in `isExtraAddress`, `mayKnowVault`, the footer, `List-Unsubscribe` and the first notice. The Allowed domains dry run counts the list. An address on this list and on a Team's gets one email for an event, with the Team's footer (§12.1), tested. API, audit, samples, `email.md`, glossary: Organization admin email, Extra address, Health check |
| 2 | **The Email page's tab** | M | The route and tab, the card with the extra addresses table, its switches in a `SettingsForm` with the save bar, Add and Remove dialogs, Blocked. The Deliveries reason pill. e2e in `settings-save.spec.ts`. `direction.md`: the tab, in Saving settings' list of forms. TODO: link the `organization.admin_extra_address_*` audit sentences' addresses to the tab (`auditLinks.ts`), which slice 1 names by address alone |
| 3 | **The Opt-out, server** | M | The table, `GET`/`PUT /me`, `choices` and the counts in `GET /`, delivery without the opted-out admins before `Dedupe`, the role change that ends them, the admin footer's stop link, audit, samples, `email.md`, glossary: Opt-out, Organization admin. Restore the end of the `is_organization_member` refusal for this list (`organizationadminemail.go`): "…Make them an Organization admin instead, so they choose what they get for themselves.", which slice 1 leaves out until the Opt-out exists |
| 4 | **The Opt-out, web** | M | The Notifications page's card in its one form, the stop link's marking, question and refusals, and the choices table on the Email tab. `direction.md`: Switches' "From an email's stop link" gains the admin's. e2e. If slice 3 hasn't, restore the end of the `is_organization_member` refusal, "…, so they choose what they get for themselves.", once this ships |

Slices 1 and 2 alone give the owner's Organization the list. Slices 3 and 4 remove the doubles.

### As built: slice 3

Where slice 3 departs from the text above, or settles what it left open:

- **The choices are a paged list of their own** (§13, #390): `GET /organization-admin-email/choices` (`listOrganizationAdminEmailChoices`), with `limit` (25 by default, 1 to 100) and `cursor`, answering `choices`, `total` and `nextCursor`, by folded display name, then Account ID, as the member directory orders by name. §8 put `choices` in `GET /`; there it would be a list that grows with the Organization's people, which `TestListEndpointsTakeALimit` refuses, and paging `GET /` itself would page its extra addresses too. `GET /` keeps the counts: `admins`, the Organization admins Lookout can email (with an email address or UPN), and `receiving`, how many of them get each group, so "5 of 6" never comes from the rows. `total` counts every Organization admin, with or without an address, as a Team's choices list every member. Each page and the counts read the Organization's memberships and each one's Account by its key (`TestAdminChoicesPlansReadOnlyTheOrganization`, at 10,000 members, two in three of them admins). Slice 4's choices table pages it with `usePagedList` and `ListFoot`.
- **`GET` and `PUT /me`** answer `{receives}` (`MyOrganizationAdminEmail`). Anyone but an Organization admin gets 403 `organization_admin_required` from the router, as for slice 1's routes, and the service refuses them again under the Organization's lock, so an admin made a member mid-request saves nothing.
- **Delivery** follows §9's second half: `ListOrganizationAdminRecipients` takes the event's group (`AdminGroupOf`) and returns every admin, each with `opted_out`; `OrganizationAdmins` marks them (`Recipient.OptedOut`), and `withoutOptOuts` drops the marked ones before `Dedupe`, after `mayKnowVault` has read them all. It doesn't leave them out in the query, as §9's first sentence has it. Only the Organization admin path carries the mark, so a Team or a Subscription still reaches them.
- **The role change**: `member.role_changed` has `adminEmailOptOutsEnded`, the groups in order, only when it ended any. The audit log's sentence ends ", ending their Opt-outs of Organization admin email (Needs attention, Claim requests)".
- **The audit entry** targets the Organization, with the admin as actor: "Turned off Needs attention emails as an Organization admin". Its label is "Organization admin email turned on or off".
- **The footer**: every Organization admin's email has the stop link, so every Organization admin's sample shows it, and the email screenshots of `check_failing_connection`, `check_recovered_connection`, `claim_request_submitted_long` and `connection_expiry_unknown` were re-rendered. `check_failing_stop_link` is the sample `email.md` names. The link's page half (marking, the question, the refusals) is slice 4's, below.
- **The `is_organization_member` refusal** says "…Make them an Organization admin instead, so they choose what they get for themselves." again.
- **Known, and left:** an extra address listed before its owner became an Organization admin, that differs from their email or UPN only by a +tag, such as `erin+lookout@contoso.example` for `erin@contoso.example`, still reaches an admin who opted out: the check that leaves an admin's own address out (`ListOrganizationAdminExtraAddressRecipients`) matches exactly, ignoring case. A Team's extra addresses and a Team member's Opt-out have the same gap. Adding one is refused, as the check as it's added ignores a +tag.

### As built: slice 4

Where slice 4 departs from the text above, or settles what it left open:

- **The card** is §4.1's, its help lines `adminEmailGroupKinds`, the Email tab's and the Add dialog's words, so Claim requests reads "A Team asks to claim an app registration." without the mockup's "and waits for an Organization admin". Each row is the group's name over its line, with its `Switch` at the right ("Needs attention as an Organization admin"), not a `Setting`, which is for a field with a Lock column. It saves with the page's one Save, one `PUT /me` of all three, then reloads the Email tab's counts and choices.
- **The stop link** reads `as` beside `team` and `stop` (`validateStopSearch`); `splitStopSearch` gives `as=organization-admin` to the card and anything else to From your Teams, which reads Team links exactly as before. Its question is §4.2's for Needs attention. For Routine updates and Claim requests it leaves out "A Team you’re on, or one of your own Subscriptions, still reaches you.", as neither can bring `connection_rotated` or `claim_request_submitted` (§2). Its toast is "Needs attention as an Organization admin turned off.", as a Team's is "Needs attention from the Payments Team turned off.". An already-off link says "You’ve already turned off Needs attention emails as an Organization admin"; one with a group it doesn't know, "Lookout can’t read that link". A reader who isn't an Organization admin has no card, so "You aren’t an Organization admin of Contoso" is an info `Callout` where the card would be, scrolled into view; the page asks the API nothing about Organization admin email for them.
- **The choices table** is a stacked `Table`, as the extra addresses' under it is, each admin a block under 640px, rather than `MemberChoices`' table and list: a paged list must have one table for `ListFoot` to move focus into. The foot's "Receiving" row is then a line under the table. Each name links to the member's page. It's paged with its own Rows at a time, `admin-email-choices`. There's no search: the endpoint has none.
- **Wording restored**: the card's description ("…unless they turn it off on their own Notifications page…", linking there), the footer's "…gets nothing here: their own choices apply.", the Add dialog's "…instead, so they can choose for themselves.", the empty list's "Organization admins get what they choose without one." in place of "Every Organization admin gets it without one.", and the line under "Now an Organization admin", "Gets nothing as an extra address: that Organization admin’s own choices apply.", as a Team's says "Their own choices apply."

### 12.1 A mailbox on two lists

A distribution list can be an Organization admin extra address and a Team's extra address, or a Rotation binding's, at once. **It gets one email for an event, with the Team's footer.**

- **Why one.** `Dedupe` keeps one recipient for each address (`deliver.go:218`), and every path's recipients go through it together.
- **Why the Team's footer.** `Dedupe` keeps the first path's reason, and the new resolver, `OrganizationAdminExtraAddresses`, is last in `Resolvers`: after a Rotation binding's extra addresses (explicit addresses, first) and a Team's (`TeamExtraAddresses`). So the footer says "because a Team owner of the Payments Team added this address to the Team’s notifications", names that Team's owners as who can remove it, and its `List-Unsubscribe` subject names the Team. Removed from the Team, the mailbox still gets the email, as an Organization admin extra address, and the footer then says so.
- **Only `rotation_failed` can do this.** It's the one kind on the Organization admin path that also goes to a Team (§2). `orphan_reported` goes to the Team or to Organization admins, never both, and the other kinds go to Organization admins alone.
- **The address must match exactly**, ignoring case and the spaces around it (`addressKey`, `deliver.go:210`). A +tag makes another address: `ops+lookout@contoso.example` on one list and `ops@contoso.example` on the other are two recipients, and the mailbox gets two emails. That's how every extra address is deduplicated today; only the check against Organization members' addresses, as one is added, ignores a +tag.
- **Blocked on one list isn't blocked on the other.** The Allowed domains apply to both alike, so that can't differ. But a Team's address that's now one of its members' gets nothing by the Team's path, and an Organization admin's own gets nothing by this one (D10). Each is dropped by its own resolver, before `Dedupe`, so the other path still reaches it, with its own footer.

**Testing, in slice 1** (`server/internal/notify`, beside `extra_addresses_test.go` and `resolvers_test.go`):

1. A `rotation_failed` for a binding of a Team, with one address listed for Needs attention on both the Team and Organization admin email: one delivery row, reason `team_address`, `reason_team` the Team.
2. The same with the address in a different case on each list: still one.
3. The same with a +tag on one list only: two delivery rows, one of each reason.
4. The address switched off for Needs attention on the Team, on for Organization admin email: one delivery, reason `organization_admin_address`.
5. The address also on the binding itself: one delivery, reason `team_recipient`.
6. A `check_failing`, which no Team gets: one delivery, reason `organization_admin_address`, whatever the Team's switches say.

## 13. Unsure of

- **How long the choices table gets.** A Team's choices come whole, in one answer (`choices`, `openapi.yaml:8853`). The owner's Organization has most people as admins. *(inference)* If that's more than a page of rows, the table needs the keyset page flow the Members page has, and the counts must come from the server, not from the rows. Slice 3 should check how `choices` passes the rule that every list has a limit (#390) and do the same.
- **`check_recovered` after an Opt-out changes.** Lookout records one failing and one recovery for each object, not for each recipient. An admin who turns Needs attention on between the two gets the recovery alone. I'd leave it.
- **Self-rotation's own emails about the Mail connection.** If the Mail connection is what's failing, no email leaves, to admins or to a list. That's true today and this changes nothing about it.
- **The label "Claim requests".** Only `claim_request_submitted` goes to every admin today. Membership requests and Transfer requests go to Team owners, though an admin can decide them. If one of those is ever sent to admins, the group becomes "Requests"; the stored value `claim_requests` would then be wrong. Storing `requests` now is the cheap hedge. *(inference)*

## 14. The owner's answers

Asked with the proposal, and answered on 2026-12-03, each as recommended.

1. **D9, a new address's groups:** it starts with Needs attention only, chosen in the Add dialog.
2. **D8, other admins' choices:** every Organization admin sees them, by name, read-only.
3. **D3, Claim requests:** they may reach nobody. No safeguard.
4. **D6, one list or two:** a separate list, not merged with the Organization digest's.
5. **The stop link** reads "Stop Needs attention emails as an Organization admin".
