# Each master key version has a key check value, and api and worker refuse a key that doesn't open it

Connection client secrets are sealed under a versioned master keyring (ADR-0003). A client secret that doesn't decrypt can mean two very different things: the value was tampered with or corrupted, which breaks one connection, or the process was given the wrong key for a version, which breaks every connection sealed with it. Inferring which from the stored values themselves fails both ways. A rule such as "refuse to start if no value sealed with a version decrypts" turns one tampered value into an outage for every Organization once a rotation has resealed everything else, and it can't see a wrong key for a version nothing is sealed with yet, which is exactly the moment of a rotation, when a worker with the wrong new key would reseal every value under it.

So the deployment records, for each master key version, a **key check value**: a known value sealed with that version's key, bound to `keycheck:<version>`, in the `master_key_checks` table. At start, `api` and `worker` each check every version in their keyring. If the version has a key check value, their key must open it, or they refuse to start, naming `LOOKOUT_MASTER_KEY` and the version. If it has none, they record one with `INSERT … ON CONFLICT DO NOTHING` and read back whichever was recorded first, so two processes starting together agree on one key. The worker checks before it reseals or marks anything. With every key verified, a value that still doesn't decrypt was tampered with or corrupted, and Lookout marks that one connection and carries on.

## Consequences

- The first process to start with a version decides that version's key. A deployment upgrading to a release with key check values has none, so its first start trusts the keyring it's given, with one safeguard: if values are already sealed with a version, at least one of them must decrypt before Lookout records that version's key check value.
- A process checks every version before it records any key check value, so a keyring it refuses records nothing.
- A key check value is never resealed or replaced, so a version's key can't be swapped for another once recorded. The app role may read and insert key check values, but not update or delete them. Removing one is an owner-role step, safe only while nothing is sealed with that version.
- The refusal names when the key check value was recorded, and says to keep the keyring that opens it: the first process to start with a new version may already have sealed values with its key, even if an operator generated the other one.
- A stored value sealed with a version the keyring doesn't list stops both api and worker, as neither can tell that value's key is right.
- Dropping a version from the keyring leaves its key check value behind, so that version number can't be reused for another key: the next new key takes a higher version. The leftover is otherwise harmless, as only versions in the keyring are checked.

## Considered Options

- **Infer a wrong key from stored values, per version**: rejected, for the reasons above.
- **Store a hash of each key**: rejected. A key check value proves the same thing with the code that already seals and opens values, and stores nothing derived from the key but ciphertext.
- **Check only in the worker**: rejected. api seals client secrets that admins enter, so a wrong key in api would seal values the worker can't open.
