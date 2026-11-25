# Generated client secret values exist only in memory

A rotation creates the client secret in Entra, writes its value to the binding's Key Vault secret, and only then marks it current. The value is never written to Postgres, logs or the job queue. If the Key Vault write fails, Lookout deletes the client secret it just created and retries the whole rotation later, rather than keeping the value to retry only the Key Vault write. Keeping the value would make Lookout's database a store of live credentials for every managed app registration.

The one exception is the client secret that a rotation generates for an Entra connection, a Mail connection or a Key Vault connection. Its target is Lookout's own credential store, so it is stored encrypted (see ADR-0003).

## Amendment (2026-11-24): the propagation wait

Entra accepts a new client secret at some of its sign-in nodes minutes before others. On an app registration that's signing in, it was measured to refuse one at random for up to about 9 minutes. So a rotation may hold the value in memory for up to the propagation wait (12 minutes by default, at most 30) between creating the client secret and writing it. It is still never written anywhere but the Key Vault secret, and never read back from there: the database knows only that a rotation is waiting, and until when. (The default was 10 minutes until 2026-11-25, when a connection's self-rotation, run live for #248, was still refused 9 min 1 s after it switched, which is somewhat longer from creation; 8 min 21 s after creation was the longest before.)

A rotation interrupted during the wait removes the client secret it created, whose value went nowhere, and runs again. If the worker is killed instead, the value is lost and the client secret stays valid, tracked as pending: the next rotation that succeeds tracks it as superseded, as for any other interrupted rotation.

Rejected: storing the value to write it later, for the reason above; signing in as the application to see whether Entra accepts it, which proves nothing (refusals come at random, between successes) and shows in that application's sign-in logs; and Key Vault's not-before date, which is informational and holds no reader back. The design is in [secret-propagation.md](../design/proposals/secret-propagation.md).
