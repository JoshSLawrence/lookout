# Rotation bindings keep their Rotation schedule, and defaults apply to new ones

A Rotation binding stores its own Rotation schedule: five numbers, all set. A default, the Organization's or a Team's, is what a new binding starts with. A Lock and the longest Lifetime are rules for saving a binding. Changing any of them changes no binding that exists: a binding's numbers change only when someone changes them on that binding.

This replaces [ADR-0015](0015-team-defaults-are-inherited.md), where a binding stored only the values it set itself and followed its Team's and Organization's defaults for the rest, live. One changed default could then make every binding that followed it rotate at once, or stop rotating because its values no longer fitted together (#549).

Lookout doesn't record whether a number was chosen or came from a default. What a new binding of its Team would get now is worked out when asked, and compared with what the binding has.

What each save checks:

- **Creating a binding:** the ranges and order of all five; each Locked value equals its Lock; the Lifetime is within the longest and the Entra tenant's limit.
- **Editing one, or updating it to the current defaults:** the ranges and order of all five; a Lock, the longest Lifetime and the Entra tenant's limit only for a value this save changes.
- **Rotating:** the order of the binding's five, and the Entra tenant's limit. Not a Lock, nor the longest Lifetime.

A new binding of a Team gets, for each value, the first of these that's set: the Organization default, if it's Locked; the Team default; the Organization default; Lookout's built-in one. `rotationpolicy.ForTeam` has that rule in Go and `forTeam` in `web/src/rotationPolicy.ts`, held to one answer by the vectors in `rotationpolicy/testdata/vectors.json`. No SQL resolves a binding's values: queries read its columns. The one query that compares them with the current defaults, for the list of those that differ, takes `coalesce(Team's, Organization's, built-in)`: it needs no Lock logic, as an Organization Lock clears the Team's value, and a test holds it to `ForTeam`.

## Consequences

- A changed default doesn't reach the bindings that exist, and a Lock or the longest Lifetime isn't true of every binding, until someone changes them. An Organization admin does that by updating the bindings that differ in that value, in one Bulk action. Each binding takes its own Team's current default for the values chosen, saved by the rules above, and one whose values wouldn't then fit together is left as it is, with the reason.
- A binding above a lowered longest Lifetime keeps rotating with its own Lifetime, as does one that differs from a Lock.
- Locking an Organization default still clears each Team's own default of that value, with the Team's Lock of it, and audits each. No Lock clears a binding's value.
- Saving a lower longest Lifetime lowers each Team default Lifetime above it to the new limit, and audits each.
- A Transfer keeps a binding's numbers, and is never refused because of the receiving Team's defaults.
- A binding whose values are out of order, or whose Lifetime is over the Entra tenant's limit, still can't rotate, and says why. Only an edit of the binding, or of the tenant's policy, puts it right.
- Lookout's own connections have no schedule of their own: self-rotation keeps following the Organization defaults, live.
- Unchanged from ADR-0015: a Team Lock is a guard against drift, not a permission; the longest Lifetime is the Organization's alone; and a Team's default Key Vault is where a new binding starts or, Locked, where every new or moved one goes, while one already elsewhere stays. A default Key Vault the Team may no longer use is cleared with its Lock, in the change's transaction, and audited. Its foreign key has no `ON DELETE` action, as `SET NULL` would leave a Lock holding nothing.

## Considered Options

- **Keep inheriting, with stronger warnings**: rejected, as a change to a default would still move every binding at once.
- **Remember which values came from a default**: rejected, as it's more state, and a term to learn, to save someone ticking a box.
