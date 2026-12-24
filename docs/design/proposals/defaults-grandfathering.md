# Defaults never break bindings

**Status: approved 2026-12-24, and built.** It replaces
[ADR-0015](../../adr/0015-team-defaults-are-inherited.md) with
[ADR-0016](../../adr/0016-bindings-keep-their-rotation-schedule.md). Where slice 3 settled something this
page leaves open, section 10 says so.

**Mockup:** [`defaults-grandfathering/mock.html`](defaults-grandfathering/mock.html). Seven frames, light
and dark, down to 390px. Code references are `path:line` at `900aec12`.

## 1. The rule

A Rotation binding stores its own Rotation schedule: five numbers, all set. A default is what a new binding
starts with. A Lock and the longest Lifetime are rules for saving a binding. Changing any of them changes
no binding that exists. A binding's numbers change only when someone edits it or updates it to the current
defaults.

Lookout doesn't record whether a number was chosen or came from a default. "Differs" compares, when asked,
a binding's number with what a new binding of its Team would get today.

- **The state**, everywhere: a binding's values "differ from the current defaults".
- **The action**, everywhere: "Update to current defaults…".

## 2. Screens

**Organization defaults** (frame 1). Description: "What a new Rotation binding starts with, unless its Team
sets its own. A Rotation binding that exists keeps its values." The longest Lifetime's help ends: "A
Rotation binding that already has a longer one keeps it." Card footer, slice 1: "Lookout’s own connections
always rotate by these values." (`server/internal/selfrotation/rotate.go:575`; that stays.) Slice 3 adds:
"**412** of 2,318 Rotation bindings differ from the current defaults. Review them", hidden at zero.

**Before saving** (frame 6). No count of bindings; two Callouts.

- A Lock: today's warning for Teams ("Locking clears 3 Teams’ own Lifetime: …"), then info: "**Saving
  changes no Rotation binding.** From then on a new one, or one whose Lifetime is edited, must use 90 days.
  One that has another Lifetime keeps it."
- A lower longest Lifetime: warning "This lowers 2 Teams’ default Lifetime to 200 days: …", then info:
  "**Saving changes no Rotation binding.** One with a longer Lifetime keeps it, and keeps rotating."

That save lowers only those Teams' Lifetime. If a Team's other defaults then don't fit, its line in the
warning says so ("Its Heads-up email, 250 days, then doesn’t fit…"), and its Defaults tab and its new
bindings' form show the existing error until a number is changed. No binding is touched. An Organization
default that stops fitting a Team's values does the same today.

**A Team's Defaults tab** (frame 1). Card description: "What a new Rotation binding of this Team starts
with. One that exists keeps its values." Slice 3 adds the count to its footer, for that Team.

**Binding page** (frame 2). Details shows five values with no source after them. Beside a value that
differs, one 12px line: "New bindings use 45 days.", or under a Lock "New bindings use 90 days, Locked by
the Organization." Nothing else: no Pill, no status, nothing in the app registration's table of bindings.
On a binding's line, on its page and in its dialogs, every point is filled, because every value is the
binding's; a lock symbol marks a Locked row, as today. Hollow points remain only on a Team's Defaults tab.

**Create and Edit dialogs** (frame 7). Create opens filled with the current defaults, Edit with the
binding's numbers. The "Organization default: …" lines and "Use the … default" links go. Beside a box whose
number differs: "New bindings use 45 days." and one link, "Use 45 days" (accessible name "Use 45 days for
the Rotation"), which fills the box. On Edit:

- Above the longest Lifetime: "New bindings use 180 days, and 200 at most. This binding can keep 365 days;
  to change it, choose 200 or less."
- Locked since it was saved, box disabled at the saved number: "New bindings use 90 days, Locked by the
  Organization defaults. This binding can keep 180 days." "Use 90 days" still works.

**Update one** (frame 3, slice 2). In the binding page's header and its row's ⋯, only while a value
differs. Dialog "Update to current defaults": a table of Value, Saved, New bindings use. A value that
differs has a tick box, ticked; the rest are greyed, with no box. Then what happens:

- warning: "**It rotates straight away.** Its current client secret expires in 41 days, on 3 Feb 2027,
  which is inside the new 45. The superseded one keeps working until then."
- warning, for a shorter Grace period: "Its superseded client secret is deleted on 4 Feb 2027, not 7 Feb."
- quiet line: "Its next client secret lasts 180 days. The current one still expires on 3 Feb 2027."

If the ticked and kept numbers don't fit together, a red Callout says why ("… Tick Heads-up email too, or
untick Rotation.") and the verb is disabled. An unticked value never changes. Verb: "Update 3 values".

**The list** (frame 4, slice 3). "Rotation bindings that differ from the current defaults", under Defaults,
for whoever may edit those bindings. Columns: tick box, Rotation binding, Team, Differs ("**Rotation** 30
days · new bindings use 45", with "Would rotate straight away" or "Over the longest allowed, 365 days"
beneath). Filters: SearchBox, Team, and "Differs in": Any value, each of the five, and Lifetime over the
longest allowed. Paged by 25. Under 640px the box that selects the rows shown sits above the list.

**Update many** (frame 5, slice 3). The existing Bulk action as it is: typed phrase, progress, Stop, a
result per row, each row checked when it runs. Its dialog adds five tick boxes, "Values to update". From
"Any value" all five start ticked; from one value, that one; from "over the longest allowed", Lifetime.
Ticking Lifetime, Rotation or Grace period adds its line (the mock has each), such as "**212 rotate
straight away**…". Always: "A binding whose values wouldn’t fit together is left as it is, and its result
says why." Phrase: "update 1,204 rotation bindings". Results: Updated (values listed), Nothing to update,
or Left as it is, with the reason. To enforce a Lock: filter by that value, select all that match, update
that value alone; the count reaches zero.

**Transfer.** A binding keeps its values, and no Transfer is refused over defaults. The dialog says "Its
Rotation bindings keep their values."

## 3. Save rules

- **Create:** ranges and order of all five; each Locked value equals its Lock; Lifetime within the longest
  and the Entra tenant's limit.
- **Edit, and Update to current defaults:** ranges and order of all five; a Lock, the longest Lifetime and
  the Entra limit only for a value this save changes.
- **Rotation:** order of the binding's five, and the Entra limit. No Lock, no longest Lifetime.

The form sends all five numbers, so what's on the screen is what's saved. If a default, Lock or limit
changed meanwhile and forbids a number, the save is refused with the reason, as today. An Organization Lock
still clears Teams' own defaults of that value; no Lock clears a binding's value. A stricter Entra policy
can still fail a rotation, as now.

## 4. API (breaking: `feat!`)

A binding in every response:

```json
"schedule": { "lifetimeDays": 365, "headsUpOffsetDays": 40, "rotationThresholdDays": 30,
              "deletionWarningOffsetDays": 15, "gracePeriodDays": 0 },
"defaults": { "lifetimeDays": { "days": 180, "lockedBy": null }, "…": {},
              "maxLifetimeDays": 365 }
```

`defaults` is what a new binding of its Team would get now. Create and `PUT` take a required `schedule` of
five integers. Removed: `overrides`, `effective` and `sources` on a binding; `overrides` in both requests;
bindings from `GET /defaults/overrides`; `GET /teams/{teamId}/rotation-defaults/overrides`; `changes` on a
Transfer's binding and `blocked` on its preview. `invalidReason` stays, for values out of order or over the
Entra limit. `app_registration.overrides_cleared` is no longer written; old entries still read.

Slice 3 adds `GET /orgs/{slug}/rotation-bindings` (`q`, `teamId`, `differs`, `limit`, `cursor`), a counts
call for the footers, and Bulk action `rotation_bindings.update_to_defaults`. Its selection is the list's
query; `values` goes to start, as a Claim's Team does; prepare returns how many would rotate straight away.

## 5. Migration

`00089`: fill each binding's five columns from `binding_policy_view`, with the built-in defaults (180, 40,
30, 15, 0) where it gives none; set them `NOT NULL`; drop the view and `rotation_policy_days`, `_source`
and `_locked_by`. Every binding keeps the numbers it uses that day, so nothing becomes due that wasn't,
except a binding a lowered longest Lifetime had stopped, which rotates again. A binding whose values were
already out of order stays stopped and says why.

Down: recreate the view and functions as in `00088` and make the columns nullable. Every number stays the
binding's own, so the old code reads the same values, except where a Lock takes over.

## 6. What stays, what goes

Stays, in Go and mirrored in TypeScript for checks as you type: `ValidateDefaults`, `ValidateTeamDefaults`,
`ForTeam` (what a Team's new binding gets), and one check of a binding's five numbers by section 3. The
list's SQL compares with `coalesce(Team's, Organization's, built-in)`; it needs no Lock logic, since an
Organization Lock clears the Team's value, and one test holds it to `ForTeam`.

Goes: the view and its functions; `Layer`'s binding branch, `Overrides`, `WithoutLockedBy`, `ResolveTeam`;
TypeScript `layer`, `resolve`, `resolveTeam`; the `resolve` and `resolveTeam` vectors, `policytest/`,
`db/policyview_test.go` and `db/policyquery_test.go`; `clearLockedOverrides` and `listOverrides` for
bindings; the Transfer preview of changes and its refusal; source tags on a binding.

## 7. Alternatives rejected

- **Keep inheriting, warn harder (ADR-0015).** A default change still moved every binding at once.
- **Remember which values came from a default.** Extra state and a term to learn, to save a tick.
- **Frozen previews and revision tokens for the Bulk action.** Each row is checked when it runs already.

## 8. What this makes worse

- A default change no longer reaches existing bindings, and a Lock or limit isn't true of every binding,
  until someone updates them.
- Deliberate values count as differing, so the total rarely reaches zero; the filter by value does.
- Updating a Lifetime over the limit sets the default, not the limit.
- Bulk can't say before it runs which rows won't fit; the results do.

## 9. Slices

**1. Bindings keep their numbers** (`feat!`). In: sections 3 to 6 less the slice 3 additions; frames 1, 2,
6 and 7 without counts or the action; Transfer; ADR-0016, `GLOSSARY.md`, `direction.md`. Not in: any update
action or count; no wording promises one. Mainly: migration `00089`, the six `db/queries/*.sql` that join
the view and `entra/masterlist.go`, which does too, `rotationpolicy/`, `bindings/`, `tenancy/`,
`claims/transfer.go`, `httpapi/`, `openapi.yaml`, `web/src/rotationPolicy.ts`, `components/Bindings.tsx`,
`pages/org/BindingPage.tsx`. Done when:

- an API test creates a binding, then changes and Locks every Organization and Team default, lowers the
  longest Lifetime and transfers it, and its five numbers and every due date are unchanged;
- a binding above a lowered limit rotates;
- a migration test seeds each old precedence case and finds the same numbers and due rows after, bar the
  stopped one, and again after migrating down and up.

**2. Update one.** In: frame 3. Web only: the dialog reads `schedule` and `defaults` and sends the normal
`PUT`. Not in: the list. Mainly: `components/Bindings.tsx`, `pages/org/BindingPage.tsx`. Done when: tests
cover ticked-only changes, the refusal, and each effect line.

**3. Update many.** In: frames 4 and 5, both footers' counts, the list endpoint, the Bulk action. Not in:
previews, tokens, new Bulk mechanics. Mainly: `bulk/`, `httpapi/bulkactions.go`, `db/queries/bindings.sql`,
a new page. Done when: an e2e test Locks a Lifetime, filters, updates Lifetime alone and sees zero, with
other values untouched; a row that won't fit is left with its reason.

Fix on the way, in slice 2 or 3: `web/src/dev/ComponentGallery.tsx:1976` shows a Team's default twice;
`docs/setup/entra-connection.md:124`, `key-vault.md:322` and `mail-connection.md:214` say "rotation
threshold"; the audit log says "Expiry warning offsets" (`web/src/labels.ts:1800`) where the page says
"Expiry warning emails".

## 10. As built: slice 3

- **Who sees the list.** An Organization admin, every binding; a Team owner, their own Teams'. Anyone else,
  or a Team owner asking for another Team's, gets 403.
- **The API.** `GET /orgs/{slug}/rotation-bindings/counts` (`teamId`) has the footers' numbers. A prepared
  bulk action has `rotations`: for each choice of values that would make any rotate, how many. The dialog
  picks the one that's ticked, so it's right for every combination without asking again. A started one has
  its `values`, so "Try the failed ones again" updates the same ones.
- **Rotate straight away** is by the scheduler's own rule. It counts a binding whose saved values, or its
  Entra tenant's limit, had stopped it and which the update lets run, so updating Lifetime alone can count
  some. It leaves out one that wouldn't fit, and one rotating now. A failing one counts, though Lookout tries
  it again within the hour rather than at once.
- **As each row runs** it takes the binding as it is then: its vault, secret name, Extra addresses and
  unticked values. Someone who may no longer edit it by then makes that row fail.
- **Left as it is** covers every reason an edit is refused, the Entra tenant's limit among them. It's a
  skipped row, not a failed one, as trying again would change nothing.
- **Lifetime over the longest allowed** lists only those that differ. A Locked Lifetime may be longer than
  the longest, and a binding that has it is as a new one would be.
- **Filtered to one value**, a row shows that value alone. A Locked Lifetime over the longest allowed says
  only who Locks it, unless the list is filtered to those over the longest.
- **Migration `00090`** allows the action and stores its values. No index was needed: at 10,000 differing
  bindings a page takes under 50 ms, a searched one under 150 ms, the closest matches to a search that
  nothing matches 190 ms, and the counts under 20 ms *(measured)*. A performance test budgets each at 200 ms.
