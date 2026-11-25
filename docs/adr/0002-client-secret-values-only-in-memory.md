# Generated client secret values exist only in memory

A rotation creates the client secret in Entra, writes its value to the binding's Key Vault secret, and only then marks it current. The value is never written to Postgres, logs or the job queue. If the Key Vault write fails, Lookout deletes the client secret it just created and retries the whole rotation later, rather than keeping the value to retry only the Key Vault write. Keeping the value would make Lookout's database a store of live credentials for every managed app registration.

The one exception is the client secret that a rotation generates for an Entra connection or a Mail connection. Its target is Lookout's own credential store, so it is stored encrypted (see ADR-0003). A Key Vault connection's client secret is stored there too, but an Organization admin enters it: Lookout doesn't generate one.
