# Management status: Partially managed, and Exempt

**Status: proposed, for the owner to decide (§10).** Spike for #339. Nothing here is built.

**Mockup:** [`management-status/mock.html`](management-status/mock.html). Open it in a browser. It follows the system theme, and has a Light and Dark control. It shows the list, the app registration page, the exempt flow, the Overview, and the email and Activity wording.

Code references are `path:line` in this worktree, at `da6a7a07`. A sentence marked *(inference)* is my reasoning, not something I read in the code.

## 1. Summary

Today "Managed" on an app registration only means that a Team has claimed it. A claimed app registration with five client secrets and no Rotation binding reads Managed, in green.

**Recommended:**

1. **Four statuses for an app registration**: Managed, **Partially managed** (new), **Exempt** (new) and Unmanaged. Partially managed means claimed, with at least one working client secret that has no Rotation binding and no exemption. The list says how many.
2. **An exemption** is a Team's recorded decision, with a required reason, that Lookout won't manage a client secret, or a whole app registration. An exempt client secret stops counting as unmanaged.
3. **An exemption keeps expiry warnings by default.** Lookout still tracks the expiry and still emails the Team. A tick box turns that off for one exemption, with a clear warning (option C in §4).
4. **Team owners of the claiming Team and Organization admins** set, edit and remove exemptions. Every change is in the audit log and in Activity.
5. **Build the three statuses first** (slices 1 and 2). They fix the overstatement without any new table. Exemptions follow (slices 3 to 5).

## 2. How status is computed today

| What | Rule today | Where |
|---|---|---|
| App registration `managed` | A Team claims it, or it's a connection's with Self-rotation on | `app_registration_view`, `server/internal/db/migrations/00045_key_vault_connections.sql:228` |
| Client secret `managed` | It's the current or a superseded client secret of a Rotation binding, or one a rotation created and hasn't recorded yet | `client_secret_view`, `migrations/00028_orphaned_client_secrets.sql:67` |
| List Pill | `app.managed` gives a green Managed, else a grey Unmanaged | `statusPills`, `web/src/components/AppRegistrationParts.tsx:69` |
| Client secret Pill | Superseded, Self-rotated, Lookout connection, else Managed or Unmanaged | `clientSecretBadge`, `web/src/labels.ts:883` |
| `managed=` filter | Claimed, or self-rotated | `server/internal/entra/masterlist.go:370` |
| `hasUnmanagedClientSecrets=` filter | Has an active client secret with no Rotation binding | `masterlist.go:384` |
| Overview counts | `unmanaged` app registrations are the unclaimed ones; `unmanagedActive` client secrets are active, not superseded and not bound | `GetAppRegistrationSummary`, `server/internal/db/queries/app_registrations.sql:293` |
| Needs attention | Unmanaged client secrets that have expired or expire soon | `attention_client_secret_view`, `migrations/00045_key_vault_connections.sql:250` |
| Expiry warning and Expired emails | Fired for unmanaged client secrets only | `ListDueExpiryWarnings`, `server/internal/db/queries/lifecycle.sql:90` |

So the app registration's status never looks at its client secrets. The two facts already exist; they're just not combined.

One thing to know: a Rotation binding starts from **one** unmanaged client secret. That one becomes the binding's own, and is rotated straight away or adopted as current (ADR-0006). So an app registration with three hand-made client secrets and one new binding still has two unmanaged ones. Under this design it reads Partially managed until each of them has a binding or an exemption, or is gone from Entra. That's true: working credentials are still out there that nothing rotates.

## 3. The statuses

### A client secret

A client secret **counts** if it still works: it has no expiry or hasn't reached it, and it isn't superseded. Each one that counts is exactly one of:

| State | Rule | Pill |
|---|---|---|
| **Managed** | Belongs to a Rotation binding (as today) | Current, in green, "of" its Key Vault secret |
| **Exempt** | Has an exemption of its own, or its app registration has one | Exempt, outline |
| **Unmanaged** | Neither | Unmanaged, grey |

An expired client secret doesn't count towards the status. It's already under "Expired, unmanaged", and what it needs is deleting, not managing. An orphaned client secret counts as unmanaged and can't be exempted: nothing holds its value, so nobody can be "managing it elsewhere".

### An app registration

| Status | Rule | Pill |
|---|---|---|
| **Unmanaged** | No Team claims it | Grey, as now |
| **Partially managed** | Claimed, and at least one client secret that counts is unmanaged | Success outline, new (D3) |
| **Exempt** | Claimed, none unmanaged, no Rotation binding, and an exemption is in force on it or on every client secret that counts | Outline |
| **Managed** | Claimed, and none of the above | Green, as now |

- A claimed app registration with no client secrets is Managed. There's nothing to cover, and a Team owns it.
- **Exempt as a status** is my addition to the issue (D2). The issue would call an app registration Managed when all its client secrets are exempt. But Lookout then manages nothing on it, and a green Managed would overstate it again.
- A connection's app registration is unchanged: Managed while Self-rotation is on, else Unmanaged. It can't be claimed, so it can't be exempt.
- **How many.** The list row says it on the line under the name, "2 unmanaged", linked to the Client secrets tab, with "2 unmanaged client secrets of billing-api" as the link's accessible name. (Built as the short form, rather than "2 unmanaged client secrets", to keep list rows on one line at 1280px.) The page header's Pill says "Partially managed · 2 unmanaged". The Pill in a list row is the two words only, so it never shortens; its accessible name is the full sentence.

### Where Lookout can't write

In a Read-only Entra tenant, or an Owned-only one where Lookout isn't an owner, no Rotation binding can be created. Every claimed app registration there with a client secret reads Partially managed. That's accurate, and a whole-app exemption with a reason is how a Team says "we know". I don't recommend making these exempt automatically: a write mode can change, and an exemption nobody chose has no reason and no owner. Listed under §11.

## 4. What an exemption does

### Options

| Option | Coverage (status, unmanaged counts) | Expiry (warnings, Expired, the two expiry cards, digest) | For | Against |
|---|---|---|---|---|
| **A. Coverage only** | Exempt stops counting | Unchanged, always | Safe: nothing ever expires in silence | A Team retiring something can't stop the email |
| **B. Everything** | Exempt stops counting | All of it stops | "Stops prompting" in full | A client secret that's rotated by hand, which is the commonest reason to exempt, expires with no warning |
| **C. Coverage, and a choice about expiry** (recommended) | Exempt stops counting | Kept by default; one tick box turns it off for that exemption | Fits both reasons people exempt | One more field, and one more branch in each expiry query |

**Recommended: C, with warnings kept by default.** Most exemptions are "Lookout can't rotate this, a person does": a client secret pasted into a vendor's portal, or one another pipeline rotates. For those, the expiry warning is the reason to keep the client secret in Lookout at all. Turning it off is for something being retired.

### Effects, in full

| Place | Exempt, warnings kept | Exempt, warnings off |
|---|---|---|
| App registration status | Counts as covered | Counts as covered |
| "Unmanaged client secrets" (Overview, Team, Your Teams) | Left out; the detail says "12 are exempt" | Left out |
| `hasUnmanagedClientSecrets=` filter | Not matched | Not matched |
| "Expiring in 30 days, unmanaged" and "Expired, unmanaged" | Counted, as now | Not counted |
| Expiry warning and Expired emails | Sent, with one line added: that it's exempt, and the reason | Not sent, to the Team or to Subscribers |
| Digest, Needs attention | Listed, as "…, exempt" in place of "…, unmanaged" | Not listed. One line under the list says how many are left out, linked |
| Expiry Pill on its row | As now (amber, red) | Outline: a value, not a warning, as a superseded one is |
| "Next expiry" in the list | Counts | Doesn't count |
| Health emails (vaults and connections) | Unaffected | Unaffected |

Nothing emails anyone when an exemption is set or removed. Activity and the audit log record it.

### A whole app registration

An exemption on the app registration covers every client secret on it that has no Rotation binding, **and any added later**. That's what it's for: when something outside Lookout rotates the client secrets, each rotation makes a new key ID, and an exemption per client secret would lapse every time.

- Rotation bindings and a whole-app exemption can sit together. The bindings keep rotating; everything else is exempt. The app registration then reads Managed.
- With an exemption on one client secret only, a **new** client secret on that app registration is unmanaged, and the app registration reads Partially managed. That's the prompt working.

### When an exemption ends

| Event | Effect |
|---|---|
| Someone removes it | Gone. Audited |
| The app registration is **released** | Every exemption on it and its client secrets ends, as its Rotation bindings do. The Release dialog says how many, and the release's audit entry records them. The decision was the Team's *(inference)* |
| The client secret is deleted in Entra | Its exemption goes with its row, as its Note does. No audit entry (§11) |
| A Rotation binding is **created** from an exempt client secret, or a Broken one is **repaired** with it | The exemption ends in the same transaction, and the binding's audit entry says so. The binding dialog lists exempt client secrets too, marked "exempt", and says choosing one ends its exemption |
| The app registration becomes a connection's | Its exemptions end; a connection is Lookout's |

**No expiry date and no review date in the first version** (D5). An exemption shows who set it and when; the Team page counts them; Organization admins can filter for them. A "review by" date is a small later slice if exemptions start to pile up.

## 5. Who may do what

| Action | Who |
|---|---|
| See an exemption and its reason | Anyone who can see the app registration |
| Set, edit, remove | Team owners of the claiming Team, and Organization admins (`canManage`, `server/internal/tenancy/teams.go:365`) |

That's the same rule as Rotation bindings and Release. It doesn't depend on write access: exempting matters most where Lookout can't write.

A Team could exempt everything to look green. The guards are that every exemption is audited with its reason, the Overview says how many client secrets are exempt, and an Organization admin can list and remove them. Limiting it to Organization admins is the alternative (D4).

## 6. Data model

One new table. No change to `client_secrets` or `claims`.

```sql
CREATE TABLE exemptions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    app_registration_id uuid NOT NULL REFERENCES app_registrations (id) ON DELETE CASCADE,
    -- NULL: the whole app registration.
    key_id uuid,
    -- The claim it was made under; releasing deletes it.
    team_id uuid NOT NULL REFERENCES teams (id) ON DELETE CASCADE,
    reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
    expiry_warnings boolean NOT NULL DEFAULT true,
    created_by uuid REFERENCES accounts (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_by uuid REFERENCES accounts (id) ON DELETE SET NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE NULLS NOT DISTINCT (app_registration_id, key_id),
    FOREIGN KEY (app_registration_id, key_id)
        REFERENCES client_secrets (app_registration_id, key_id) ON DELETE CASCADE
);
```

- It's keyed by app registration and key ID, as `binding_client_secrets` and `orphaned_client_secrets` are.
- `client_secret_view` gains `exempt` and `expiry_warnings`, from the client secret's own row or its app registration's.
- `attention_client_secret_view`, `ListDueExpiryWarnings` and the Expired query leave out a client secret that's exempt with `expiry_warnings = false`.
- **Turning warnings back on mustn't send a burst.** While warnings are off, the lifecycle scheduler still records each offset as it passes, with no event, as migration 00018 did for the past. So turning them on fires only what comes next.
- `GetAppRegistrationSummary` restates the views for speed, and `TestSummaryMatchesViews` holds it to them. It needs the same new conditions.
- The list needs an unmanaged count per row. Compute it only for claimed rows: an unclaimed one is Unmanaged without looking. The list's own performance tests should run before and after (§11).

## 7. API

All under `/api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}`.

| Method and path | Does |
|---|---|
| `PUT …/exemption` | Sets or edits the app registration's exemption. Body: `reason`, `expiryWarnings` |
| `DELETE …/exemption` | Removes it |
| `PUT …/client-secrets/{keyId}/exemption` | Sets or edits one client secret's |
| `DELETE …/client-secrets/{keyId}/exemption` | Removes it |

Refusals: 403 for anyone but a Team owner of the claiming Team or an Organization admin; 409 `not_claimed`; 409 `client_secret_managed` (bound, superseded or pending); 409 `client_secret_orphaned`; 409 for a connection's app registration; 422 for an empty or too long reason. Each message says what to do instead.

Schema changes:

- `AppRegistration.management`: `managed`, `partially_managed`, `exempt` or `unmanaged`. `AppRegistration.managed` stays, with today's meaning (claimed, or self-rotated), so nothing that reads it breaks.
- `AppRegistration.unmanagedClientSecrets` and `exemptClientSecrets`: counts of those that count (§3).
- `AppRegistration.exemption` and `ClientSecret.exemption`: `reason`, `expiryWarnings`, `setBy`, `setAt`, and on a client secret `inherited`, true when it's the app registration's.
- `AppRegistrationDetail.canExempt`.
- List filters: `management=` (repeatable) and `hasExemptClientSecrets=`. `hasUnmanagedClientSecrets=` now leaves exempt ones out. `managed=` is unchanged, and the Overview's "Unmanaged app registrations" card keeps using it.
- Summary: `appRegistrations.partiallyManaged` and `.exempt`; `clientSecrets.exemptActive` and `.exemptWithoutWarnings`.
- A Subscription's `managed` criterion keeps its meaning, "a Team claims it". Its label in the form becomes "Claimed by a Team", so it isn't read as the new status.

Audit, in the Claims group, each naming the app registration, its Entra tenant and the Team: `exemption.set`, `exemption.changed`, `exemption.removed`. Details hold the scope, the client secret's name and key ID, the reason (old and new on a change) and `expiryWarnings`. They show in the app registration's and the Team's Activity.

## 8. UI

Page rules checked against `direction.md` §3: collections stay tables, every action is in the header or the row's one action group, and forms open a dialog.

- **App registration lists** (mockup 1). One Pill a row, as now. Partially managed ranks where Unmanaged does, ahead of Managed, so it's the Pill a row shows. The line under the name gains "2 unmanaged", a data link named "2 unmanaged client secrets of billing-api" (the short form keeps list rows on one line at 1280px), or "1 exempt client secret" as plain text. The filter "Managed or not" becomes **Management**, with the four statuses.
- **App registration page** (mockup 3). The header Pill. The Client secrets tab's status line counts unmanaged and exempt: "5 client secrets · 2 unmanaged, working · 1 exempt", so the working ones read apart from "1 unmanaged, expired". The Managed column shows Exempt with who, when and why on the lines under it, and "Expiry warnings off" in `--warning-soft-fg` when they are.
- **Row actions.** Those who may exempt get a ghost ⋯ beside Subscribe on unmanaged and exempt rows: "Exempt…", or "Edit exemption…" and "Remove exemption…".
- **Whole app registration** (mockup 6). In the header's ⋯: "Exempt this app registration…", or "Edit exemption…" and "Remove exemption…". While it's exempt, an info `Callout` between the header and the tabs says since when, by whom and why. It holds for every tab, as Deleted in Entra does.
- **Dialogs** (mockups 4, 5 and 7). Title names the object. One paragraph of consequence, a Reason `Field` (required, 500 characters), and a "Keep expiry warnings" `Checkbox`, ticked. Unticking it shows a warning `Callout` with the date it expires. The verb is **Exempt**, primary. Removing asks first; its way out is "Keep exemption", and the verb is primary, not danger, as it's undone with one press.
- **Overview** (mockup 8). No new card. "Unmanaged app registrations" says how many of the claimed ones are Partially managed. "Unmanaged client secrets" says how many are exempt.
- **Team page.** At a glance gains "Partially managed" and "Exempt client secrets", each a count linked to the list.
- **Component gallery.** The new Pill variant, and each status, go on `/dev/components`.

Wording (D1): the Pill and the adjective are **Exempt**; the thing is an **exemption**; the verbs are **Exempt…** and **Remove exemption…**. "Not managed by Lookout" is too long for a Pill and reads like Unmanaged. "Ignored" and "Muted" say Lookout stops watching, which by default it doesn't. "Opt-out" is taken, for Team email.

### Glossary drafts

> **Managed**:
> Describes a client secret that belongs to a Rotation binding; an app registration that a Team has claimed and that has no unmanaged client secret; or a connection's app registration while its Self-rotation is on.
>
> **Partially managed**:
> Describes an app registration that a Team has claimed and that has at least one unmanaged client secret that still works.
>
> **Exemption**:
> A Team's recorded decision, with a reason, that Lookout won't manage a client secret, or any client secret of an app registration that has no Rotation binding. An **Exempt** client secret isn't counted as unmanaged. Lookout still warns before it expires, unless the exemption turns that off. Team owners of the claiming Team and Organization admins set and remove one, and releasing the app registration ends it.
> _Avoid_: Ignore, mute, exclude, opt-out
>
> **Unmanaged**:
> Describes a client secret with no Rotation binding and no exemption, or an app registration that no Team has claimed.

## 9. Slices

| # | Slice | Size | Touches |
|---|---|---|---|
| 1 | **Three statuses, server.** `management` and `unmanagedClientSecrets` on the app registration, the `management=` filter, `partiallyManaged` in the summary. No table | M | `entra/masterlist.go`, `entra/summary.go`, `queries/app_registrations.sql`, `httpapi/appregistrations.go`, `openapi.yaml` |
| 2 | **Three statuses, web.** The Pill variant, the list line, the header Pill, the Management filter, the Overview and Team details, the gallery, GLOSSARY and `direction.md` | M | `AppRegistrationParts.tsx`, `AppRegistrationsPage.tsx`, `AppRegistrationPage.tsx`, `OrgHomePage.tsx`, `TeamPage.tsx`, `ui/Pill.tsx` |
| 3 | **Exemptions, server.** The table and views, the four endpoints, audit, release, binding creation and repair, the summary and filters. Warnings always kept | L | a migration, `queries/`, a new `internal/exemptions`, `claims`, `bindings`, `audit`, `httpapi`, `openapi.yaml` |
| 4 | **Exemptions, web.** The dialogs, the Pills and rows, the whole-app `Callout`, Activity sentences, the Release dialog's line, the counts | M | `AppRegistrationPage.tsx`, `Claims.tsx`, `Activity.tsx`, `TeamPage.tsx`, `OrgHomePage.tsx` |
| 5 | **Expiry warnings off.** The column's effect on the lifecycle, attention and digest queries, the email line, the tick box and its warning | M | `queries/lifecycle.sql`, `queries/digests.sql`, the attention view, `lifecycle`, `digest`, `notify`, `email.md` |

Order: 1, 2, 3, 4, 5. Slices 1 and 2 are worth shipping alone. Slice 5 can be dropped without changing the others (option A).

## 10. Decisions for the owner

| # | Decision | Recommended | Other options |
|---|---|---|---|
| D1 | The word | **Exempt**, "exemption", "Exempt…", "Remove exemption…" | "Not managed by Lookout"; "Excluded" |
| D2 | A claimed app registration with nothing bound and everything exempt | Reads **Exempt**, a fourth status | Reads Managed, as the issue has it |
| D3 | The Partially managed Pill | **Success outline** (mockup 2, A): one new Pill variant, no new token | Warning fill; plain outline |
| D4 | Who may exempt | **Team owners of the claiming Team, and Organization admins** | Organization admins only |
| D5 | Review or expiry of an exemption | **None in the first version.** Show who and when; count and filter them | An optional "review by" date; a forced limit |
| D6 | What it silences | **C: coverage always; expiry warnings kept unless turned off for that exemption** | A: never silences expiry. B: always does |
| D7 | Expired client secrets | **Don't count towards Partially managed.** They stay under "Expired, unmanaged" | Count them too |
| D8 | Unclaimed app registrations | **Can't be exempt.** An exemption needs a Team to own it | Let Organization admins exempt an unclaimed one, to shrink "Unmanaged app registrations" |
| D9 | Releasing an app registration | **Ends its exemptions**, as it ends its Rotation bindings | Keep them for the next Team |
| D10 | The digest | **No "exemptions set" count.** One line where a digest leaves exempt client secrets out | Count exemptions set and removed since the last digest |

## 11. Unsure of

- **List performance.** The row's unmanaged count joins each client secret to its binding and its exemption. I haven't measured it. Computing it for claimed rows only should bound it, but the list's performance tests decide.
- **Read-only and Owned-only tenants** (§3). Every claimed app registration there is Partially managed until it's exempted. That may be most of a tenant's rows on the first upgrade. A one-line note on the Entra tenant's page could say so.
- **A client secret that leaves Entra** takes its exemption with it, with no audit entry. The entry that set it stays. If an auditor needs "when did it stop", the sync would have to write one.
- **Subscribers.** With warnings off, a person's own Subscription to that client secret gets nothing either. The other way, firing the event for Subscribers only, needs the notification pipeline to know why a Team was skipped.
- **Upgrade day.** With slices 1 and 2, many green Managed Pills turn into Partially managed at once. That's the point, but the release note should say it.
- **Known gap, as built.** An app registration with an exemption of its own and a Rotation binding, whose client secrets are all bound, reads Managed, and no list filter finds it by its exemption: Exempt needs no binding, and `hasExemptClientSecrets` needs an exempt client secret that still works. Its page still shows the exemption's Callout. Rare, so left for now; a `hasExemption=` filter would close it.
