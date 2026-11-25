# Creating a Rotation binding rotates its client secret by default

Lookout never knows the value of a client secret it didn't generate, so it can't put an existing client secret into Key Vault. Creating a binding therefore generates a new client secret and writes it to the vault straight away, leaving the existing one valid until it expires. This is also the only check that proves Entra write access, Key Vault permissions and network reachability all work together. A dry run can't prove Key Vault write access without writing. The user can opt out ("this vault already holds the current value") and adopt the existing client secret as current instead.

A rotation normally waits for Entra to accept the new client secret everywhere before writing it ([ADR-0002](0002-client-secret-values-only-in-memory.md)). It doesn't while the Key Vault secret has no version, as nothing can be reading it, so a binding on a new Key Vault secret still rotates straight away.
