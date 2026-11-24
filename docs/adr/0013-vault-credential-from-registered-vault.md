# A Rotation binding's vault credential comes from its Registered vault

Until now, Lookout reached a binding's vault with the Entra connection of its app registration's own Entra tenant (ADR-0003). That fails for an Entra tenant that holds no vaults, such as an Azure AD B2C tenant: a vault only accepts tokens from its own Entra tenant. It also lets any Team owner aim a binding at any vault that connection can write to, guarded only by the overwrite-tag check and their own confirmation.

So an Organization admin can register a vault: a **Registered vault** has a name, its vault URI, the connection Lookout reaches it with, and the Teams it's **shared with**. A Rotation binding on it reaches the vault with that connection. Microsoft Graph is still reached with the Entra connection of the app registration's own Entra tenant. Package `vaultcreds` is the one place that decides.

## Consequences

- Only Organization admins manage vaults and connections. Only vaults are shared, only with Teams: sharing a connection would let a Team write to every vault it reaches.
- A Registered vault's connection is any of the Organization's Entra tenants' Entra connections, or a **Key Vault connection**, which reaches vaults and nothing else. A Key Vault connection's app registration can't be claimed or bound, as other connections' can't (ADR-0003).
- A Key Vault connection claims nothing, so adding one needs only a Key Vault token: no admin consent, no proof of its Entra tenant, and no uniqueness across Organizations. It's therefore matched to app registrations only within its own Organization.
- A Key Vault connection can be in the same Entra tenant as an Entra connection, so a connection is identified by its kind and ID, never by its Entra tenant.
- A Key Vault connection's tenant ID and client ID never change. Another identity is another connection: each vault switched to it is first checked with it, the switch is audited, and the vault's bindings show as not yet verified until they write with it. Only its name and client secret change.
- A vault URI is registered once in an Organization and never changes, and a binding's foreign key includes it, so a binding can't disagree with its Registered vault or point at another Organization's.
- Sharing is checked when a binding is created or moved, never at a rotation: unsharing a vault stops a Team spreading further into it, and must not cause an outage when a client secret expires.
- Every existing binding stays on an **unregistered vault**, reached as before. Registering a vault never attaches a binding to it.
- Unregistered vaults stay, so existing Organizations don't break, behind an Organization setting that also chooses the connection they're reached with. New Organizations start with Registered vaults only. A binding records the connection when it's created on one or moved to one, so changing the setting changes no existing binding. It records nothing when that's the connection of its app registration's own Entra tenant: that Entra tenant and the binding are removed together, and what it records can't be removed.
- Where only Registered vaults are allowed, a vault URI that isn't a Registered vault's shared with the Team is refused the same whether or not it's registered. Where unregistered vaults are allowed, a Team owner who types a URI can still infer that it's registered, as an unregistered one goes on to the pre-check.
- Advice that Teams see names the Registered vault, never its connection. The audit log records the connection of a binding that's created or changed, and shows it to Organization admins only, in a Team's Activity too.
- A vault in use, and a connection in use, can't be removed.
- Lookout rotates a Key Vault connection's client secret itself (ADR-0003) when its Entra tenant is registered to the same Organization. The new one must get Key Vault tokens first, and the old one stays valid until it expires, so no vault is ever out of reach of a rotation under way. It's the same identity, so it leaves the vaults' bindings verified, and it's no change an Organization admin's edit could be stale by. When the Entra tenant isn't registered, Lookout can't rotate it or know when it expires, and says so to Organization admins. Only they're told of any of it: other members see only whether its app registration is managed, as it is while self-rotation is on.

## Considered Options

- **Share connections with Teams**: rejected. "May use this connection" means "may write to every vault it can write to".
- **Pick a connection for each binding**: rejected, for the same reason.
- **Read the unregistered vaults' connection at each rotation**: rejected. Changing the setting would change the credential of every such binding at once, and break those whose vaults the new connection has no role on.
- **Remove unregistered vaults**: rejected. It breaks every existing binding's Organization.
