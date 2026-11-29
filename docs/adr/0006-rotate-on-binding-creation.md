# Creating a Rotation binding rotates its client secret by default

Lookout never knows the value of a client secret it didn't generate, so it can't put an existing client secret into Key Vault. Creating a binding therefore generates a new client secret and writes it to the vault straight away, leaving the existing one valid until it expires. This is also the only check that proves Entra write access, Key Vault permissions and network reachability all work together. A dry run can't prove Key Vault write access without writing. The user can opt out ("this vault already holds the current value") and adopt the existing client secret as current instead.

A rotation normally waits for Entra to accept the new client secret everywhere before writing it ([ADR-0002](0002-client-secret-values-only-in-memory.md)). It doesn't while the Key Vault secret has no version, as nothing can be reading it, so a binding on a new Key Vault secret still rotates straight away.

## Amendment: starting with a new client secret (#298)

A binding can also start with no client secret of the app registration's: its first rotation creates one. Creating a binding still rotates unless the person opts out.

That first rotation is an ordinary one, run by the worker after Create has saved the binding with no current client secret, never inside the Create request: the tag checks, the propagation wait, the Key Vault write and its check, removing the client secret when the write fails, and the retries all apply as they are, and the value stays in the worker's memory alone ([ADR-0002](0002-client-secret-values-only-in-memory.md)). It waits as any rotation does: not into a Key Vault secret with no version, and into one that has one, unless someone asks to write now. A first rotation that keeps failing leaves the binding Failing, with no client secret, until someone fixes the cause or removes it; the client secrets already on the app registration aren't changed. It needs no permission that creating a binding didn't already: the write mode must let Lookout create client secrets on the app registration either way.
