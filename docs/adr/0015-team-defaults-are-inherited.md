# Team defaults are inherited, and a default Key Vault is a starting point

**Superseded by [ADR-0016](0016-bindings-keep-their-rotation-schedule.md)**: a Rotation binding stores its own five values, and a default is only what a new one starts with. The Team's default Key Vault works as described here.

A Team's owners set defaults for its Rotation bindings: a Lifetime, a rotation threshold, a heads-up offset, a deletion-warning offset and a grace period (#336). They're a layer between the Organization defaults and each binding's own values, and they work as the Organization defaults always have: **inherited, live**. A binding stores only the values it sets itself. One that sets none uses its Team's, and where the Team sets none, the Organization's. Changing a Team default changes every binding of the Team that follows it, from its next rotation or notification.

For each of the five values, the first of these that applies wins:

1. the Organization default, Locked;
2. the Team default, Locked;
3. the binding's own value;
4. the Team default;
5. the Organization default, then Lookout's built-in one.

That rule has one definition per language, held to one answer: `rotationpolicy.Layer` in Go, `binding_policy_view` in SQL, which every query that needs a binding's values reads, and `layer` in `web/src/rotationPolicy.ts`. The vectors in `rotationpolicy/testdata/vectors.json` and `TestBindingPolicyViewMatchesRotationpolicy` check them against each other.

A Team's default Key Vault is different. A binding always has a vault of its own, and moving one writes its client secret somewhere new, so a vault can't follow a default live. The Team's vault is where a new binding starts; Locked, it's where every new or moved binding must go, and bindings already elsewhere stay.

## Consequences

- Changing a Team default can change when existing bindings rotate, as changing an Organization default always could. The Team's Defaults tab says so; it doesn't count the bindings that would rotate at once.
- A Team default, or a Team's change, that a binding's own values no longer fit leaves the binding as it is. It shows why, with no effective values, as it does when an Organization default does that. The Team's save refuses only values that break a rule with the Organization's where the Team sets none.
- Locking an Organization default clears each Team's own value of it, with the Team's Lock of it, as it clears the bindings' overrides, and audits each. Unlocking restores nothing.
- A Team default Lifetime is checked against the `passwordLifetime` policy of the Entra tenant of each app registration the Team claims, when it changes, as an Organization default Lifetime is against every Entra tenant's.
- The longest Lifetime allowed stays the Organization's: a Team default and a binding choose one up to it.
- A Team Lock is a guard against drift, not a permission: the people it stops can lift it.
- Locking one of a Team's five values clears its bindings' own values of it, after listing them, as an Organization Lock does. A Lock of the default Key Vault changes no binding: it holds those created or moved after it.
- A default Key Vault the Team may no longer use, unshared from it, removed, registered elsewhere without sharing, or unregistered where the Organization stops allowing that, is cleared with its Lock, in the change's transaction, and audited. The foreign key to the vault has no `ON DELETE` action, as `SET NULL` would leave a Lock holding nothing, so removing a vault clears the defaults that name it first.

## Considered Options

- **Pre-filled**: copy the Team default into a new binding's form, and save it as the binding's own value, as the issue first described. Rejected: the two layers would behave differently, changing a Team default would change none of its bindings, and a Team Lock could hold only bindings made after it.
- **Inherited Key Vault**: rejected, as above: a vault can't move under a binding without writing its client secret somewhere new.
