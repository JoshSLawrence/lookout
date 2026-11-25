# A connection's previous client secret is kept sealed for an hour as a fallback

Entra accepts a new client secret on some of its token service before the rest. On an app registration that is signing in, as every connection's is, 28–47% of sign-ins with the new one were refused, at random, with `AADSTS7000215`, until about 8 minutes 20 seconds after it was created, and then none (#228, measured 2026-11-24). (2026-11-25: that was no bound. In two live self-rotations of a connection, run for #248, the last token request that fell back came 9 min 1 s after the switch in the first and 8 min 29 s in the second, which are somewhat longer from creation.) A run of successes proves nothing, so a self-rotation can't tell when it's safe to switch, and after it switched, syncs, vault writes and emails failed for minutes. Nor could it always switch: needing three successes in a row within two minutes, it failed four times running on a connection that was signing in.

So a self-rotation keeps the client secret it replaced, sealed as the current one is (ADR-0003), for **one hour**. When Entra refuses a token request with the current one as invalid, Lookout asks once more with the previous one. That applies to Entra, Mail and Key Vault connections. It never applies to a Rotation binding, whose client secrets Lookout doesn't store (ADR-0002).

## Consequences

- For an hour after a self-rotation, Postgres holds two sealed client secrets of one identity. Whoever can open the current one gains nothing from the other: the superseded client secret stays valid in Entra until it expires, with or without this. A database backup taken in that hour holds it too.
- The hour is enforced as it's read, by the database's clock, each time one is needed. A stopped clearing job leaves a row that nothing can use, and neither process's clock, nor a job that has run for long, extends it. The database refuses a row that lasts longer.
- It's a table of its own, read by its own queries only. As columns of each connection's table, every query that reads a connection would return it, past the hour too.
- Saving a client secret, changing the Mail connection's app registration, and turning self-rotation off delete it in the same transaction. It's tied to the self-rotation's generation, so one saved through an `api` that doesn't know of it ends it too. The scheduler deletes the rest, every minute. The next self-rotation replaces it, so there's never more than one.
- A token got with it is used for 5 minutes at most, and never past the hour. So Lookout is back on the new client secret minutes after Entra accepts it everywhere, and a new client secret that never works shows as soon as the hour is over. `lookout_connection_secret_fallbacks_total` and the log say so until then; nothing in the API or the UI does.
- Refused with both, a connection's problem is `secret_propagating`, which may pass, instead of `invalid_secret`, whose advice is to save the client secret again. Teams whose vault another connection reaches are told only that Entra doesn't accept its client secret everywhere yet, as they're never told of its self-rotation (ADR-0013).
- A self-rotation switches as soon as Entra has issued one token with its new client secret, within two minutes. One proves the client secret is right, which is all that can be proved; the fallback covers the rest.
- A self-rotation's check of its new client secret, Test connection, a test email and the check of a client secret being saved ask with that client secret only, and never with a token a fallback got. For up to about 9 minutes after a self-rotation, Test connection can fail with `secret_propagating` while the connection works.
- The start-up reseal opens only those that another master key version than the current one sealed, and deletes, with a warning, one it can't open. One under the current version that doesn't open is left until its hour is over, and can't be used. Their master key versions aren't checked at start. Either way, only the fallback is lost.

## Considered Options

- **Verify for longer before switching**: rejected. Refusals are mixed with successes until the last one, so no run of successes is proof, and it holds a worker for minutes.
- **Wait a fixed time before switching**: rejected, for the same reason: it's an estimate of something Microsoft doesn't document, where the fallback needs none.
- **Keep it for longer**: rejected. Every cached token has been renewed within the hour, with the new client secret tried first.
