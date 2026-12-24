# Defaults never break bindings

**Status: proposal, awaiting the owner (§6).** It would replace [ADR-0015](../../adr/0015-team-defaults-are-inherited.md).

**Mockup:** [`defaults-grandfathering/mock.html`](defaults-grandfathering/mock.html). Five frames, light and dark, down to 390px. Code references are `path:line` at `421c44d3`.

## 1. The rule

> A Rotation binding keeps the five values it was last saved with. Defaults fill in a new binding; changing one changes no binding that exists. Only editing a binding, or applying the current defaults to it, changes its values.

- **Kept:** all five, as numbers on the binding, from its last save. What its page shows is what it does, so a default can't leave a binding with no values.
- **Each value remembers whether it's the binding's own or came from a default.** As today, nobody chooses: a value equal to the default when it's saved came from it (`web/src/components/Bindings.tsx:1380`).
- **Earlier defaults** describes a binding with a value that came from a default and no longer equals it, one that differs from a default Locked since, or a Lifetime longer than is now allowed. It's worked out, never stored. A binding's own value of an unlocked default never counts.
- **Defaults, Locks and the longest Lifetime are rules for saving a binding.** None reaches into a saved one.

This is the owner's leaning, plus the second bullet, so that "differs" can tell an old default from a choice.

## 2. Answers

**1. The rule.** §1.

**2. Bringing bindings up to date: "Apply current defaults…".** It sets each value that puts a binding on earlier defaults to the current default, and a Lifetime over a limit to the limit. Own values stay.

- _One_ (frame 3): on the binding's page and its row's ⋯, only while it's on earlier defaults. A dialog lists each value now and after, what stays, and whether it rotates straight away, its current client secret being already inside the new rotation date.
- _Many_ (frame 4): a page, "Rotation bindings on earlier defaults", opened from a count on the Organization defaults and on a Team's Defaults tab. 25 rows at a time, with search, Team and "Would rotate at once"; each row shows what would change and its effect. Selection, the typed phrase and results are the existing bulk action's. A binding whose own values wouldn't fit is skipped, with the reason.
- _Who:_ whoever may edit the binding. Team owners for their Teams', Organization admins for any.

**3. Locks** (frame 5). A Lock holds new bindings and edits: the value can't be saved as anything else, and Teams can't set their own, as now. It rewrites nothing. To hold every binding to a value, an admin Locks it, saves, then applies it from the count beside the Lock ("1,204 saved before the Lock have another Lifetime. Review them"), seeing each change and each immediate rotation first.

**4. Lowering the longest Lifetime** (frame 5). _Now:_ no binding changes, and the page counts those above it. _Next rotation:_ it rotates, with its own Lifetime. _Editing something else:_ it saves. A save checks Locks and limits only on the values it changes; the order rules between the five are always checked. _Changing its Lifetime:_ the limit or less. Applying brings it to the limit. A Team whose default Lifetime is longer has it lowered to the limit by the save, listed first. That closes #549.

**5. What the pages say** (frames 1 and 2).

| Place | Wording |
|---|---|
| Organization defaults | "What a new Rotation binding starts with, unless its Team sets its own. A Rotation binding that exists keeps its values." Footer: "**412** of 2,318 Rotation bindings were saved under earlier defaults, and keep working as they are. Review them" |
| A Team's Defaults tab | The same, for its own bindings |
| Before saving a Lock or a lower limit | "Saving changes no Rotation binding. …", in place of "Locking clears 2 overrides" |
| Binding list and page header | An outline Pill, "Earlier defaults": a value, not a status, and never Needs attention |
| Binding's Details and edit dialog | "30 days before expiry · an earlier default. The Organization default is now 45 days.", with today's "Use the Organization default" link |

A binding's own values are never remarked on.

**6. Edges.**

- _Transfer:_ the bindings keep their values. The dialog's list of values that change, and its refusal when they don't fit (`server/internal/claims/transfer.go:492`), go.
- _A stricter Entra policy:_ the one thing Lookout can't grandfather. As now, the binding says its next rotation will fail, and it does. It counts as on earlier defaults, so applying brings its Lifetime to the tenant's limit.
- _A default changing while a binding is created:_ a value left at the default takes the one in force when it's saved, as now.

**7. Migration.** Each binding's five columns are filled with what `binding_policy_view` gives it at upgrade, marked own where the binding set them. Nothing behaves differently that day, and nothing is on earlier defaults. A "following" binding holds the default's number and says it came from a default; from then on a default change doesn't move it. One repair: a binding stopped by a lowered longest Lifetime rotates again. One whose values are already out of order stays so, and still says why.

**8. Model, API, the three copies.**

- `rotation_bindings`: the five `*_days` become NOT NULL, with five `*_own` booleans.
- `binding_policy_view` and its three SQL functions go. The 11 queries that join it (rotation, lifecycle emails, cleanup, digests, counts) read the binding's columns.
- The five-step rule shrinks to "the Team's value, else the Organization's". It fills a form and works out Earlier defaults, and never decides a rotation. Go keeps the save rules, TypeScript the form's, SQL one comparison for the list.
- Gone: clearing bindings' values on a Lock (`server/internal/tenancy/overrides.go:145`), the transfer's preview of values, and "no effective values" from a default.
- API: a value's `source` stays as it is, with `defaultDays` added when that default is now another number. A `PUT` that sends a value unchanged keeps its source. New: `POST …/apply-defaults` with a dry run, a paged `GET …/rotation-bindings?earlierDefaults=true`, and the bulk action `rotation_bindings.apply_defaults`.

## 3. Options considered

- **Per-secret: the current client secret keeps the old values, the next takes the new.** Rejected. It needs four values stamped on every client secret, two schedules to show for one binding, and a rule for which an edit acts on. It still breaks, as the next rotation resolves live and can fail. And what it guards against, a rotation sooner than expected, does no harm: the superseded client secret works until it expires.
- **Live, with guard rails:** preview or refuse a default change that hurts. Rejected: every save of a default has to weigh thousands of bindings, and a default can't change for new bindings alone.
- **Follow or pin, chosen for each binding.** Rejected: a new choice, the three copies stay, and a following binding can still break.
- **Snapshot without the source.** Rejected: a binding with deliberate values is flagged for good, and a bulk apply flattens it.
- **Snapshot, remembering the source.** Chosen.

## 4. What this makes worse

- A default change no longer rolls out by itself. Fixing a bad default takes a second step, and an installation nobody tends collects generations of values.
- A Lock no longer means every binding has the value, only that none is saved with another. Compliance becomes a count to watch.
- Five more columns, a page and a bulk action.
- Migrating down makes default-sourced values follow again, so they jump to the current defaults.
- "Earlier defaults" is a new term, and slightly off for a transferred binding.

## 5. Slices

1. **Bindings hold their values (L).** The migration; rotation, emails, cleanup and digests read the binding; the save rules; Locks and transfers change no binding; the view goes; the pages' wording; ADR-0016 and the glossary. The fixed requirement holds from here.
2. **Earlier defaults on one binding (M).** `defaultDays`, the Pill, Details, the edit dialog's line, and applying to one.
3. **The list and bulk apply (M).** The paged endpoint and page, the counts on both defaults forms, the bulk action. Bindings have no Organization-wide list today.
4. **Locks and the longest Lifetime say who differs (S).** Their counts, the Teams lowered on save (#549), and the edit dialog's two lines.

## 6. Decisions for the owner

| | Decision | Recommended | Main alternative |
|---|---|---|---|
| 1 | The model | Bindings hold their values; defaults fill new ones | Per-secret (§3) |
| 2 | Remember each value's source | Yes, so only old defaults are flagged | No: any difference counts, and apply sets all five |
| 3 | A Lock and existing bindings | Holds new and edited ones; apply does the rest | Saving a Lock rewrites every binding, after a preview |
| 4 | Bindings over a lowered longest Lifetime | Keep theirs until applied | Shortened at their next rotation |
| 5 | Teams over it | Lowered by the save, listed first | Refuse the save until they're lowered |
| 6 | A stricter Entra policy | Fails as now; apply fixes it | Create the client secret at Entra's limit |
| 7 | Transfer | Values stay | Take the new Team's defaults, as now |
| 8 | Names | "Earlier defaults", "Apply current defaults…" | "Out of date", "Sync with defaults" |

Not measured: hundreds of rotations started by one bulk apply. They queue as due ones do now.
