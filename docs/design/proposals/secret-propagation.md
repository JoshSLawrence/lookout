# New client secrets reach Key Vault and connections before Entra accepts them everywhere (#228)

Design proposal, approved 24 Nov 2026, with these decisions. The Rotation binding half (§3, §4, §4a) is built; the connection half (§5, §6) comes later. What was built differently is under [As built](#as-built).

- 10-minute propagation wait, kept as a setting (`LOOKOUT_ROTATION_PROPAGATION_WAIT`; e2e needs a short one). **Raised to 12 minutes** on 25 Nov 2026, after a longer refusal was measured ([why](#why-12-minutes)).
- The skip exceptions (§4): empty Key Vault secret, deadline pressure, disabled.
- One-hour fallback for connection client secrets (§6).
- Show the Rotating pill and row on the binding card (§7).
- **Not** adding a Previous client secret row or a `previousClientSecret` API field.
- The resume rule after a hard crash is a **separate follow-up issue** (#235), not part of this one. Its first half has since been built: see [As built](#as-built).
- **New requirement**: a person must be able to override the wait and have the value written to Key Vault right now, whatever the state (§4a). The Force rotation checkbox stays.
- **New requirement**: the binding card updates itself while a rotation is queued or running, so its words don't ask anyone to reload.

### Where client secret values live

| Value | Where | For how long | What ends it |
|---|---|---|---|
| A Rotation binding's new client secret | The worker's memory only, in the rotation's goroutine. Never Postgres, logs, the job queue, audit, notifications or the API. Never read back from Key Vault | From `AddPassword`'s answer until `SetSecret` returns: today about a second; with this design up to `PropagationWait` (12 min) plus the write, or less with the override | `created.Value = ""` right after the write or its failure; a cancelled wait removes the client secret from Entra and drops the value; a crash loses it (the client secret stays, tracked as pending, as today) |
| A connection's current client secret (Entra, Mail, Key Vault connection) | Postgres, sealed with AES-256-GCM under the master key (ADR-0003), one row per connection | Until replaced by a self-rotation or an admin's save | The switch or save overwrites it |
| A connection's new client secret during a self-rotation | Postgres, sealed, `pending_*` on `connection_self_rotations` (as today) | From creation until the switch, or until it's removed | `succeed`, or removal when self-rotation is turned off or a rotation fails |
| A connection's **previous** client secret (new) | Postgres, sealed, `previous_client_secret_*` on the connection's row, with `previous_client_secret_until` | **One hour after the switch**, enforced twice: the query that opens credentials returns the previous columns only `WHERE previous_client_secret_until > now()` (the database clock, so neither process's clock matters), and the scheduler nulls the columns once past `until`. If the scheduler is down, the ciphertext stays until it runs again but **cannot be used**: no code path opens it except that query | The scheduler's clearing statement (every minute); an admin saving a client secret; self-rotation turned off; the switch after the next self-rotation overwrites it |
| Tokens for either secret | Each process's memory (Graph client and Key Vault client caches) | About an hour, as issued by Entra | Expiry, or a changed current secret, which keys a new cache entry |


## 1. Problem

Entra accepts a freshly created client secret on some token-service nodes before others. For a few minutes a sign-in with the new value fails at random with `AADSTS7000215` (Lookout: `invalid_secret`), including after earlier sign-ins with it succeeded. Lookout hits this twice:

1. **Rotation bindings** (`server/internal/bindings/rotate.go`): `AddPassword`, record pending, `SetSecret` at once. An application that reads the latest Key Vault version in the next minutes can be refused by Entra with a value Lookout has already published.
2. **Self-rotation** (`server/internal/selfrotation/rotate.go`): switches after 3 tokens in a row 5 s apart (`VerifySuccesses`, `VerifySpacing`, within `VerifyFor` = 2 min), then every call from both the `api` and `worker` processes uses the new value only. A refusal after the switch fails syncs, vault writes and Test connection, and the advice says to copy and save the client secret again, which is wrong.

Constraints that shape the answer: ADR-0002 (a binding's value exists only in memory, never in Postgres, logs or the job queue); `RotateTimeout` 5 min and a lease of twice that; the superseded client secret stays valid until expiry (cleanup is a separate job); one worker process with River `MaxWorkers: 10` on one default queue.

## 2. Measurements (a test tenant, 2026-11-24)

Method: throwaway app registrations, each with a service principal. Tokens requested with `client_credentials` for `https://graph.microsoft.com/.default` every 3–5 s, for at least 6 minutes after the last refusal. Only timings and AADSTS codes were recorded; nothing identifying was printed or kept. All of them were deleted afterwards, including from deleted items.

| Case | Samples | Refusals | Last refusal after creation |
|---|---|---|---|
| **A.** First client secret on a brand-new app (created ~90 s earlier, never signed in) | 5 | 0 of 345 requests | none in 6 min |
| **B.** Second client secret on an app that is already signing in with its first (Lookout's rotation case) | 3 | 96 / 258, 121 / 260, 72 / 260 requests (28–47%) | **8 m 16 s, 8 m 21 s, 8 m 20 s**, then 6 clean minutes |
| **C.** Second client secret on an app that exists for 7 min but never signed in | 1 | 0 of 107 requests | none in 6 min |

Observations:

- A client secret on an app registration that has **never signed in** is accepted everywhere at once (cases A and C), however old the app is.
- A client secret added to an app registration that **is signing in** is refused by a steady 30–90% of requests for about **8 m 20 s**, in all three samples within 5 s of each other, and then by none. The refusal rate does not decay over the window; it stops abruptly. This looks like a per-node cache of the app's credentials, filled by sign-ins and expiring on a fixed TTL, rather than directory replication. The pattern inside a sample is a random mix of refusals and successes, not a clean cut-over: a run of successes proves nothing, which is exactly what the issue saw with `VerifySuccesses = 3`.
- Case C rules out "the app is new" as the cause and confirms that prior sign-ins are what create the window. Every app Lookout rotates is signing in (that is why it has a client secret), and every Lookout connection signs in, so Lookout always sits in case B.
- The issue's single earlier measurement (refusals up to 3 m 13 s) was a shorter poll of the same window: refusals are random per request, so a poll that stops early under-reads the bound.

So the risk is specific to **rotation**: adding a credential to an app registration whose credentials the token service already has cached per node. That is every rotation Lookout performs, and every rotation-case sample was refused until about 8 m 20 s and never after.

**Later measurement (added 25 Nov 2026).** In two live self-rotations of a connection, run for #248, the last token request that Entra refused, and that fell back, came **9 m 1 s** after the switch in the first and **8 m 29 s** in the second. They're timed from the switch, which comes within two minutes after the client secret is created, so from creation they're somewhat longer. So the 8 m 20 s above is not a bound, and the window is not as fixed as these samples, all within 5 s of each other, suggested.

**Microsoft documentation.** No Microsoft page states a bound. Microsoft's identity blog, [Designing for eventual consistency for Microsoft Entra](https://devblogs.microsoft.com/identity/designing-for-eventual-consistency-for-microsoft-entra/) (24 Mar 2026), says directory writes are "accepted first and replicated asynchronously across directory replicas" and recommends retry with backoff, with no time bound. The Graph [application: addPassword](https://learn.microsoft.com/en-us/graph/api/application-addpassword?view=graph-rest-1.0) reference has no propagation note. The [AADSTS error reference](https://learn.microsoft.com/en-us/entra/identity-platform/reference-error-codes) defines 7000215 only as "Invalid client secret is provided". A third-party note estimates 10–30 s, which our data contradicts. Treat the wait as an engineering margin over measurement, not a guarantee.

**Key Vault `nbf`.** [About Azure Key Vault secrets](https://learn.microsoft.com/en-us/azure/key-vault/secrets/about-secrets): "The nbf (not before) attribute sets the time before which the secret data SHOULD NOT be retrieved … This field is for informational purposes only" and "A secret's get operation works for not-yet-valid and expired secrets". So `nbf` holds no reader back. `enabled: false` is worse: GET of the latest version then fails with 403 for every reader instead of returning the previous version.

## 3. Options for Rotation bindings

| Option | Protects consumers | Cost / risk | Verdict |
|---|---|---|---|
| **W. Wait in memory** between `AddPassword` and `SetSecret` for a fixed `PropagationWait` | Yes, for every reader of "latest" | A worker slot per rotation for the wait; value held in memory longer; restart mid-wait loses the value (orphan to clean) | **Recommend**, with the exceptions in §4 |
| **V. Verify by signing in as the bound app** until a run of successes spans minutes | Partly: still not proof (§2: successes are interleaved with refusals) | Lookout would sign in as a customer's application: appears in that app's sign-in logs, subject to its Conditional Access, needs a service principal in the tenant (many bound apps have none, multi-tenant apps have theirs elsewhere), needs a resource to ask a token for (`.default` of what?). Fails or lies for many apps | **Reject** |
| **N. Key Vault `nbf` / `enabled`** | No: `nbf` is informational; disabled breaks every reader | | **Reject** |
| **D. Write at once, document** | No; tells owners to retry with the previous version | Zero code | Do the docs regardless; **not enough alone** |
| **S. Store the value and write later** (change ADR-0002) | Yes | Postgres becomes a store of live customer credentials for every managed app; the job queue would need to carry or reference it | **Reject**: the ADR's reasoning stands |
| **P. Publish both**: write the new version, and keep the old as a second named secret | No: readers of "latest" still get the new one | Doubles secrets per binding | **Reject** |

## 4. Recommendation for Rotation bindings: wait in memory, with exceptions

### Rule

After `trackPending` and before the second tag check and `SetSecret`, the rotation **waits `PropagationWait`** (default **12 min**, from `LOOKOUT_ROTATION_PROPAGATION_WAIT`, 0–30 min, `0` disables), holding the value in memory only. It writes at once, without waiting, when any of these hold:

1. **Nothing can be reading the Key Vault secret yet**: the Key Vault secret has no version (the first tag check already returns `state.Exists`). A binding being created on a new Key Vault secret still rotates "at once" (ADR-0006) as far as the person watching can tell.
2. **Deadline pressure**: the current client secret has expired, or expires before `now + PropagationWait + 1 min`, or the binding is broken (its current client secret is gone, so the application is already failing). A sometimes-refused value beats a dead one.
3. The wait is disabled by configuration.

A **forced rotation still waits by default**. Forcing doesn't revoke the old client secret (cleanup does), so waiting costs nothing in security, and a leaked secret's replacement is only useful once Entra accepts it. The person can override it (§4a), and the Force rotation dialog and what it says afterwards say so (§7).

### Why 12 minutes

The longest refusal measured so far came **9 m 1 s** after the switch, in a connection's self-rotation run live for #248 (§2). Twelve minutes is that plus a margin of at most about a third. The wait runs from creation, and the switch comes up to two minutes (`VerifyFor`) after it, so counted from creation the margin is less: down to about 9% if the switch took its full two minutes.

The default was first 10 minutes. Three of three rotation-case samples in §2 saw their last refusal between 8 m 16 s and 8 m 21 s (the issue's earlier 3 m 13 s was a shorter poll of the same window), and ten minutes was that bound plus a 20% margin. Against 9 m 1 s it left at most about 11%, and less counted from creation, so it was raised on 25 Nov 2026.

Longer waits buy little and cost worker time; shorter ones trade away the margin. Configurable because a deployment can observe its own tenant and because the default may need to move if Microsoft's behaviour changes.

### Interruptions

- **Graceful shutdown or `RotateTimeout`** during the wait (context cancelled): remove the client secret Lookout just created (its value went nowhere), forget it as pending, and **snooze** the job (`river.JobSnooze`) rather than fail it, so a deploy during a wait neither counts a failure nor emails anyone. Removal uses `context.WithoutCancel`, as `remove` already does.
- **Hard stop** (crash, OOM, `kill -9`): the value is lost but the client secret is recorded as pending and the lease expires after `LeaseTimeout`. The next rotation reads the Key Vault secret's latest `lookout-key-id` tag (#235): it records the client secret as current if it's the one written, and otherwise tracks it as **superseded** until it expires. It isn't deleted sooner: a late write can't be ruled out. Nothing is untracked. [As built](#as-built) has the rule.

### Timeouts, leases, throughput

- `RotateTimeout` = `PropagationWait + 5 min` (17 min by default); `LeaseTimeout` = 2 × that (34 min); River `Timeout` = `RotateTimeout + 1 min`, as today.
- Rotations move to their own River queue `rotations` with `MaxWorkers: 25`. A waiting rotation holds a goroutine, not CPU; with the default queue's 10 workers, ten waiting rotations would starve syncs, cleanups and digests. 25 waiting rotations is 125 rotations/hour, far above any plausible due rate (bindings fall due days before expiry, and the scheduler spreads them by the minute).
- Self-rotation keeps its own timeouts; it doesn't wait (§6).

### Overlap and cleanup

Unchanged: the superseded client secret stays valid until it expires and `Cleanup` removes it then. **Forced cleanup** is the one way to remove it early; the docs tell people to wait at least the propagation time after a rotation before forcing it. No code guard: a person forcing a cleanup minutes after a rotation has read the warning in the dialog.

## 4a. Override: write the value now

### Need and entry points

Two moments need it, and one mechanism serves both:

1. **Forcing a rotation that must not wait**: a leaked client secret whose owner wants the new value out now, or a person testing a binding. The **Force rotation dialog** gets a checkbox, off by default: "Write to Key Vault immediately."
2. **A rotation that is already waiting**, scheduled or forced: a **Write now** button on the binding's card while it shows Rotating, with a small confirmation dialog.

Both are needed: without the checkbox an urgent force is two actions and a reload apart (force, wait for Rotating, write now); without the button a scheduled rotation can't be hurried. **Binding creation and move dialogs get nothing**: they almost always hit the empty-Key-Vault-secret exception and write at once; when they don't (the Key Vault secret already has a version someone reads), the wait is wanted, and Write now is on the card a moment later.

**Not a per-binding setting.** The wait protects the application that reads the Key Vault secret; a standing "never wait" on a binding would silently reintroduce the bug for that application at every scheduled rotation, with nobody present to judge the urgency. Urgency is a property of a moment, so the override is a one-shot request recorded against the rotation it affects. The deployment-wide setting exists for environments (e2e, demo) where the wait itself is unwanted.

### Mechanism

- **Schema**: `rotation_bindings.rotation_write_now_at timestamptz` and `rotation_write_now_by uuid` (the Account; NULL for the system). Nullable; set together.
- **Setting it**: `POST …/bindings/{bindingId}/rotate` takes an optional JSON body `{ "writeNow": true }`, which sets the columns in the same transaction as `rotation_requested_at`. `POST …/bindings/{bindingId}/write-now` sets them on a binding whose rotation is **waiting**: lease active, a pending client secret recorded, and `rotation_write_now_at` NULL or set (idempotent). If no rotation holds the lease, or it holds it without a pending client secret (it hasn't created one yet, or has written already and is recording), it answers 409 `not_waiting`: there is nothing to write, or it is being written. Paused bindings answer 409 `deleted_in_entra` / `binding_paused` as `rotate` does.
- **Consuming it**: during the wait the worker polls, every **5 s** (more often in a wait too short for that), `SELECT rotation_write_now_at, rotation_write_now_by FROM rotation_bindings WHERE id = $1 AND rotation_lease = $2`. A non-NULL value ends the wait; the rotation does the second tag check and `SetSecret` at once. Expected latency from the click to the Key Vault version: under 7 s (poll interval plus one Key Vault call). The rotation also reads the columns **once before deciding to wait**, so a `writeNow` set on `rotate` skips the wait entirely. LISTEN/NOTIFY is rejected: it needs a dedicated connection per waiting rotation or a shared listener with fan-out, for a saving of at most 5 s on a 12-minute wait. One indexed single-row read every 5 s per waiting rotation is negligible (25 rotations → 5 reads/s).
- **Clearing it**: `succeed` and `fail` (`record`) null the columns in the transaction that ends the lease, so the request applies to exactly one rotation's outcome and never to a later scheduled rotation. A **snooze** (graceful stop during the wait) leaves them set: the person asked for no wait, and the re-run honours it. A **crash** also leaves them set; the rotation that resumes after `LeaseTimeout` honours it, then clears it.
- **Audit**: `rotation_binding.write_now_requested` with the actor, in the API transaction, details `{ waiting: bool }` (false when set on `rotate`). The Rotated entry's details gain `waited: bool` and, when the wait was cut short, `writeNowBy` (the Account ID) and `writeNowAt`. Activity shows "Alex asked Lookout to write payments-api-secret to Key Vault without waiting" and the Rotated line as today.

### Races and idempotency

| Case | Outcome |
|---|---|
| Pressed as the wait ends | The worker's next poll or the wait's end, whichever first: one write either way |
| Pressed after the write, before the outcome is recorded | The API still sees lease + pending and accepts (202); the outcome transaction clears the columns. Honest enough: the value is written within seconds either way |
| Pressed after the outcome | 409 `not_waiting`; the UI says the rotation has already finished, and the card shows its outcome |
| Two people | Second request finds the columns set: 202, same binding, no second audit entry (the UPDATE is `WHERE rotation_write_now_at IS NULL`, and the API records audit only when it changed a row) |
| Pressed, then the worker is stopped gracefully (snooze) | Columns stay; the re-run skips the wait; cleared at its outcome |
| Pressed, then the worker crashes | Columns stay; the resumed rotation (after `LeaseTimeout`) skips the wait; cleared at its outcome |
| Set with `rotate` body, then the rotation hits the tag-check refusal or `SetSecret` fails | Cleared by `fail`; the retry waits normally unless asked again. The failure message is unchanged |
| Another binding on the same app registration | Unaffected: columns are per binding |

### Permission, CSRF, API

- **Who**: exactly who can force a rotation: Team owners of the claiming Team, and Organization admins. Same `checkManageable` / `lockManageable` path; the role-matrix test gets rows for `POST …/write-now` (`teamOwners`) and for `POST …/rotate` with a body.
- **CSRF**: `security: session + csrf`, like `rotate`.
- **openapi**: `forceRotation` gains an optional `application/json` request body `ForceRotationRequest { writeNow?: boolean }` (no body means false). New `writeNow` operation, `operationId: writeRotationNow`, `202` → `RotationBinding`, `400`, `403`, `404`, `409` (`not_waiting`, `deleted_in_entra`, `binding_paused`). `RotationBinding.rotation` (nullable): `{ startedAt, writesAt: string | null, writeNow: { at, by: AccountRef | null } | null }`; `writesAt` is null once the wait is over or skipped. Audit completeness test gets the new action.

### Copy and UI

Force rotation dialog (existing, `ForceRotationDialog`): below the description, a `Checkbox` "Write to Key Vault immediately", help: "Skips the 12-minute delay before writing to Key Vault. Entra may refuse the new client secret for some sign-ins during that time. Applications that still have the current client secret keep working." The number is the deployment's setting. The primary button stays "Force rotation". Toast when unchecked: "Rotation queued. Lookout creates the client secret, waits about 12 minutes for Entra to accept it everywhere, then writes it to Key Vault." Toast when checked: "Rotation queued. Lookout creates the client secret and writes it to Key Vault immediately."

Binding card while `rotation` is set: the footer action group shows `Rotating…` (disabled, spinner) in place of Force rotation, then a secondary **Write now** button (`sm`) while `rotation.writesAt` is set and `rotation.writeNow` is null. It opens a `Dialog`: title "Write the new client secret to Key Vault now?", description "Lookout is waiting until about 14:12, so that Entra accepts the new client secret everywhere, before it writes it to Key Vault. Writing it now skips the rest of that delay. Entra may refuse the new client secret for some sign-ins during that time. Applications that still have the current client secret keep working." Footer: Cancel, primary **Write now** (`loading` "Asking…"). Confirmation is kept because the consequence lands on another team's application. Success: "Writing now. Lookout writes it to Key Vault within a few seconds." and the card's Rotation row becomes "Writing it to Key Vault now, as Alex asked at 14:05." Once `rotation.writeNow` is set the button is gone. Error: `ErrorAlert` in the dialog; for 409 `not_waiting` the text "This rotation has already written the client secret, or isn't running." On phones the footer wraps and the dialog is full width, as every dialog. The checkbox and button are reachable by keyboard and named by their text; the row text is in the card's definition list, so a screen reader reads it with the card.

### State / sequence (rotation)

```
lock + lease ─► tag check (Exists?) ─► RecordAttempt ─► AddPassword ─► trackPending
   ─► [wait PropagationWait unless (¬Exists ∨ deadline ∨ disabled ∨ broken ∨ write_now set)]
         │ every 5 s: write_now set? ─► stop waiting
         │ ctx cancelled ─► remove created, forget pending, JobSnooze (write_now kept)
   ─► tag check again ─► SetSecret ─► succeed (current, superseded, Rotated{waited, writeNowBy}; write_now cleared)

api: POST rotate {writeNow} ─► requested_at + write_now_at/by, audit, queue job
     POST write-now ─► lease active ∧ pending exists ? set write_now (if NULL), audit : 409 not_waiting

resume after a crash (lease expired, pending exists): current if the tag names it, or tracked as superseded, as today (#235)
```

## 5. Options for self-rotation (Entra, Mail, Key Vault connections)

| Option | Keeps the connection working | Cost / risk | Verdict |
|---|---|---|---|
| **F. Fallback**: keep the previous sealed client secret for a grace period; on `AADSTS7000215` with the current one, get the token with the previous one | Yes, in both processes, with no wait | Two sealed secrets of the same identity in Postgres for the grace period; small change in the two Azure clients | **Recommend** |
| **L. Longer verification** (e.g. no refusal for 5 min) before switching | Mostly, but §2 shows successes interleave with refusals, so it's still not proof, and it holds a worker slot | More `VerifyFor`, more Entra sign-ins as our own app (fine), still a residual window | Reject as the main fix; keep today's check |
| **Wait-then-switch** (as bindings) | Same as L without the evidence | | Reject |
| **Delay cleanup of the old secret** | Already the case: removed only at expiry | | Nothing to do |

The fallback is the only option that is correct whatever the propagation time turns out to be, and it needs no estimate.

## 6. Recommendation for self-rotation: fallback for one hour, same verification, honest message

### Rule

1. `verify` stays as it is (3 tokens, 5 s apart, within 2 min). Its job is now only to prove the client secret is real and reaches the right endpoint; propagation is the fallback's job.
2. `succeed` switches the connection and, in the same transaction, moves the **previous** sealed client secret into `previous_client_secret_{key_version,ciphertext,until}` on the connection's row (`entra_tenants`, `mail_connections`, `key_vault_connections`), with `until = now + FallbackFor` (**1 h**). `previous_key_id` is already tracked as superseded on the self-rotation row.
3. The queries that read a connection row return the previous columns only `WHERE previous_client_secret_until > now()` (database clock), as NULL otherwise. `entra.OpenCredentials` returns `azure.Credentials{…, Fallback: &azure.Fallback{Secret, Until}}` when they are present. All 13 call sites go through it; `vaultcreds.For` too. So the previous value is unusable after the hour even if nothing has cleared it yet.
4. In the Azure clients (`GraphClient` token source and `KeyVaultClient.token`): on a token refusal with `7000215` for the current secret, if `Fallback` is set and `now < Until`, request the token with the fallback secret once. Success: use that token, log at info, count `lookout_connection_secret_fallbacks_total{connection}`. Refusal of both: return the error for the **current** secret (§6 message). Cache keys stay keyed by the current secret, so a connection whose current secret changes gets a fresh client, as today. The next token refresh tries the current first again, so the connection converges on the new secret by itself.
5. **Clearing**: the self-rotation `ScheduleWorker` (runs every minute) also runs `UPDATE … SET previous_* = NULL WHERE previous_client_secret_until < now()` on the three tables, so the ciphertext is gone within a minute of the hour; if the worker is down it stays, unreadable by point 3, until the worker is back. An Organization admin saving a client secret by hand (`startAfresh`), or turning self-rotation off, clears `previous_*` in the same statement that saves. The reseal job (`kvconn/reseal.go`, `selfrotation/reseal.go`) reseals `previous_*` too when present.
6. **Message**: when the refused current secret has a `Fallback` (i.e. it was switched less than `FallbackFor` ago), the Azure client returns `ProblemSecretPropagating` (`secret_propagating`, `Retryable: true`) instead of `ProblemInvalidSecret`. Its `Advice()` and `KeyVaultAdvice()`: "Entra refused the client secret Lookout rotated to N min ago. A new client secret can take a few minutes to be accepted everywhere; Lookout keeps trying, with the previous one as well. If this is still shown after an hour, test the connection." The `invalid_secret` advice ("…then save it again") is unchanged for a secret a person saved, where it's right.

### Why one hour

Measured propagation is up to about 9 minutes (§2) and the wait only needs to cover the token endpoint, which the fallback does per call; a token obtained with either secret lasts about an hour, so after an hour every cached token has been refreshed at least once with the new secret preferred. 24 h would only extend how long two secrets are stored. The previous client secret itself stays valid in Entra until its expiry, as today, so the fallback's window changes nothing in Entra.

### Security of two sealed secrets

Both belong to the same identity, are sealed under the same master key with the same AAD, and are never returned by the API. A reader of the database already holds the current one, so the previous adds no capability. Exposure is bounded to an hour per rotation, enforced at read time, and the columns are NULL the rest of the time. Nothing in the API or UI shows that a previous client secret is kept (decided: no row, no field); the log line and the metric are the only trace. ADR-0003 already allows connection client secrets in Postgres; a short new ADR records the fallback (§9).

### api and worker as separate processes

Both open credentials from the row on each use and share nothing but Postgres, so both see `previous_*` immediately after the switch commits, and both stop using it after the clearing statement. Neither needs a signal from the other. The `GraphClient` cache in each process keys on the current secret, so each process starts a new client for the new secret on its next call and the fallback lives inside that client.

### Interaction with #233

#233 refreshes the Graph token once on a 401/403 **from Graph** (a token issued before a permission change). The fallback acts on a refusal **at the token endpoint**. They compose: #233's refresh calls the token source, which applies the fallback. Nothing in #233 needs to change; the fallback should land after it to avoid touching the same lines twice.

### Sequence (self-rotation)

```
rotate: lease ─► AddPassword ─► seal + store pending ─► verify (as today)
   ─► succeed: SET current = new, previous = old (until now+1h), superseded += old key, Rotated

any call (api or worker): OpenCredentials ─► client(current, fallback?)
   token(current) ok ─► use
   token(current) 7000215 ∧ fallback ∧ now<until ─► token(previous) ok ─► use, log, count
                                                  ─► 7000215 ─► ProblemSecretPropagating (retryable)
   token(current) 7000215 ∧ no fallback ─► ProblemInvalidSecret (as today)

scheduler (1/min): previous_* = NULL where until < now()
admin saves secret / turns self-rotation off: previous_* = NULL
```

## 7. Schema, API and UI changes

**Schema** (one migration):

- `entra_tenants`, `mail_connections`, `key_vault_connections`: `previous_client_secret_key_version integer CHECK (>= 1)`, `previous_client_secret_ciphertext bytea`, `previous_client_secret_until timestamptz`, with a CHECK that the three are NULL together.
- `rotation_bindings`: `rotation_write_now_at timestamptz`, `rotation_write_now_by uuid REFERENCES accounts (id) ON DELETE SET NULL`, CHECK that `by` is NULL when `at` is. The wait itself is in memory; the pending table already exists.

**Config**: `LOOKOUT_ROTATION_PROPAGATION_WAIT` (duration, default `12m`, max `30m`, `0` disables), read in `config` and passed to `bindings.NewRotator`. The e2e and demo Compose files set a short one.

**API** (`openapi.yaml`, regenerate `api.gen.go` and `schema.gen.ts`):

- `RotationBinding.rotation` (nullable object): `{ startedAt, writesAt: string | null, writeNow: { at, by } | null }`, derived from the active lease, the pending row and the write-now columns. `writesAt` is `startedAt + PropagationWait` while waiting; null once writing or skipped.
- `forceRotation` takes an optional body `{ writeNow?: boolean }`; new `writeRotationNow` operation (§4a).
- `ConnectionProblem` enum gains `secret_propagating`.
- No `SelfRotation` change (decided).

**UI** (`web/src/components/Bindings.tsx`, `SelfRotation.tsx`, `labels.ts`):

1. Binding card: the `Rotation queued` info pill becomes **Rotating** while `rotation` is set; a `Rotation` definition-list row: "Created the new client secret at 14:02. Writes it to Key Vault at about 14:12, once Entra has had time to accept it everywhere." Force rotation shows `Rotating…`, `aria-disabled`, while `rotation` is set; **Write now** beside it while `writesAt` is set and `writeNow` is null.
2. Write now confirmation dialog and its toast, the row's "Writing it to Key Vault now, as Alex asked at 14:05".
3. Force rotation dialog: the checkbox and the two toasts.
4. The `secret_propagating` advice text appears wherever connection problems appear today; no new component. `/dev/components`: no new component; the Bindings story, if one exists, gains the Rotating variant.

No notification or email changes. The Rotated audit entry's details gain `waited` and, when overridden, `writeNowBy` / `writeNowAt`; a new audit action records the request (§4a).

## 8. ADR and docs changes

- **ADR-0002** amendment (not a reversal): "A rotation may hold the value in memory for up to the propagation wait before writing it; it is still never written anywhere but the Key Vault secret. A rotation interrupted during the wait removes the client secret it created, or the next rotation treats it as orphaned."
- **New ADR-0014: a connection's previous client secret is kept sealed for an hour as a fallback.** Context (propagation), decision (fallback, 1 h, both processes, clearing), consequences (two sealed values briefly; `secret_propagating`), alternatives rejected (longer verification, wait).
- **GLOSSARY**: under Rotation add **Propagation wait** ("how long a rotation holds a new client secret's value in memory before writing it to Key Vault, so that Entra accepts it everywhere by the time an application reads it"), and extend **Superseded client secret** with "For a connection, Lookout also keeps the superseded client secret's value sealed for an hour and uses it if Entra refuses the new one."
- **docs/setup/key-vault.md**: new section "Reading the Key Vault secret from your application": read the latest version; Lookout writes it about 12 minutes after creating the client secret so Entra accepts it; if your application still gets `AADSTS7000215` / `invalid_client` within minutes of a new version, retry after a minute or fall back to the previous version, which stays valid until its expiry; don't force a cleanup within an hour of a rotation; a Team owner or Organization admin can skip the wait with Write now or when forcing a rotation, and then this advice matters. Note the `lookout-key-id` tag identifies the client secret a version holds.
- **docs/setup/entra-connection.md**, **mail-connection.md**, key-vault.md's Key Vault connections section: one paragraph on the fallback and the `secret_propagating` message.
- **docs/self-hosting.md**: the new environment variable and the `rotations` queue.

## 9. Failure matrix

| Situation | Bindings (with wait) | Self-rotation (with fallback) |
|---|---|---|
| Entra refuses the new secret for < wait | Value not yet in Key Vault; readers unaffected | Calls use the previous secret; nothing shown; metric +1 |
| Entra refuses for > 12 min (beyond measurement) | Value published; readers may be refused until Entra catches up; docs say retry/fall back | Same fallback, up to 1 h; after that `invalid_secret` as today |
| Graceful worker stop during the wait | Created secret removed, job snoozed, no failure counted | n/a (no wait) |
| Crash during the wait | Pending recorded; the next rotation tracks it as superseded, as today, or as current if it was written after all (#235) | Pending stored sealed; finished by the next rotation, as today |
| Write now pressed while waiting | Written within ~7 s; Rotated says who skipped the wait | n/a |
| Write now pressed after the outcome | 409 `not_waiting`; the card shows the outcome | n/a |
| Write now pressed, worker stops or crashes before writing | Request kept; the re-run or resumed rotation skips the wait, then clears it | n/a |
| Clearing job down after a connection switch | n/a | Previous ciphertext stays but is never returned after `until` (read-time check); cleared when the worker returns |
| Current secret expired / expires within wait / binding broken | Wait skipped, write at once | Verify as today, then switch; fallback can't help (old is dead); same as today |
| Key Vault secret has no version yet (new binding) | Wait skipped | n/a |
| Tag check refuses after the wait | Created secret removed, failing at once, as today | n/a |
| `SetSecret` fails after the wait | Created secret removed, retry, as today (the retry waits again) | n/a |
| Many bindings due at once | 25 concurrent waits on the `rotations` queue, 150/h | unchanged |
| Admin saves a client secret by hand within the hour | n/a | `previous_*` cleared; admin's value is the only one |
| Self-rotation turned off within the hour | n/a | `previous_*` cleared; pending removed as today |
| Master key rotated within the hour | n/a | reseal covers `previous_*`; if it can't, `previous_*` is cleared, losing only the fallback |
| Both secrets refused within the hour | n/a | `secret_propagating` (retryable); after the hour, `invalid_secret` and the save-again advice, now correct |
| Previous secret expires within the hour (rotation at the deadline) | n/a | Fallback refused with 7000222; current error returned; same as today |

## 10. Test plan (no real-time sleeping)

Bindings (`bindings` package, fake Graph and fake Key Vault, `Rotator.Now` injected):

- Add `Rotator.Wait func(ctx, d) error` (default `time.After`); tests inject one that records `d` and returns nil, or returns `ctx.Err()` to simulate a shutdown.
- Waits `PropagationWait` when the Key Vault secret has a version and the current secret is far from expiry; records `waited: true`.
- Skips the wait when: no version exists; current expired; current expires within `wait + 1 min`; binding broken; wait configured 0. One table test.
- Cancelled during the wait: the fake Graph has no new credential afterwards, the pending row is gone, the job result is a snooze, `consecutive_failures` unchanged, no notification.
- Forced rotation waits; the toast text is asserted in the web test.
- Override: `Wait` is injected as `func(ctx, d, poll func(context.Context) (bool, error)) (skipped bool, err error)`; tests drive `poll`. With the columns set before the rotation: no wait, `waited: false`, `writeNowBy` in the Rotated details, columns NULL afterwards. Set during the wait (the fake `Wait` calls `poll` after a test sets the columns): write at once. Columns survive a snooze and are cleared by `fail`.
- API (`httpapi`): `rotate` with `{writeNow:true}` sets the columns and audits once; `write-now` answers 202 and is idempotent (one audit entry for two calls); 409 `not_waiting` without a lease, with a lease but no pending row, and after the outcome; 409 for paused; 403 for Team members and other Teams' owners (role matrix); CSRF required; audit completeness.
- Web: the checkbox sends the body; Write now shows only while `writesAt` is set and `writeNow` is null; the dialog's confirm calls the endpoint and shows the toast; the 409 text; axe on the dialog in both themes via `/dev/components` if the dialog is added there, otherwise in the Bindings test.
- `RotateTimeout`/`LeaseTimeout` derive from the configured wait; River `Timeout` > `RotateTimeout`.
- Queue: a worker test asserts `rotate_binding` runs on the `rotations` queue.

Azure clients (`azure` package, `httptest` token endpoint):

- Current refused with 7000215, fallback accepted → token used, metric incremented, no error.
- Both refused, fallback present → `ProblemSecretPropagating`, retryable; fallback absent → `ProblemInvalidSecret`.
- Fallback past `Until` → not tried.
- Concurrent callers → exactly one token request per secret (`-race`).
- Credential-leak test extended: the fallback value never appears in errors or logs.
- Same for `KeyVaultClient.token`.

Self-rotation (`selfrotation`, fake Graph's "hasn't propagated" mode at `fakegraph.go:326`):

- After `succeed`, the connection row holds `previous_*` with `until = now + 1h`, and `OpenCredentials` returns a `Fallback`.
- A row whose `until` is in the past (inserted directly by the test) yields no `Fallback` even before the scheduler runs; the scheduler then nulls it (clock injected; no sleep).
- `startAfresh` and turning self-rotation off clear `previous_*`.
- Reseal reseals `previous_*`.
- A binding rotation whose vault connection was switched moments ago, with the fake refusing the new secret, succeeds via the fallback.
- API: `RotationBinding.rotation` present while the lease is active, with `writesAt` and `writeNow` as specified; no `SelfRotation` change (the secret-leak test keeps asserting no ciphertext or value ever leaves the API).

Live (existing `-tags live` Azure tests, skipped without credentials): one test that rotates a `lookout-live-*` app's secret and asserts the fallback path is taken at least once if a refusal occurs; it must not assert that a refusal occurs.

## 11. Implementation slices

| # | Slice | Size | Depends on |
|---|---|---|---|
| 1 | `azure`: `Credentials.Fallback`, token fallback in Graph and Key Vault clients, `ProblemSecretPropagating` + advice, metric, tests | S | after #233 merges |
| 2 | Schema + queries (read-time `until` check) + `OpenCredentials` with previous; `succeed` writes `previous_*`; scheduler clears; `startAfresh`/off clears; reseal; docs for connections; ADR-0014 | S–M | 1 |
| 3 | Bindings wait: config, `Wait` hook, exceptions, snooze on cancel, timeouts, `rotations` queue, `waited` audit detail, API `rotation`, UI Rotating pill/row/toast, key-vault.md app-owner section, ADR-0002 amendment, GLOSSARY | M | none (parallel with 1–2) |
| 4 | Override: columns, `rotate` body, `write-now` endpoint, polling in `Wait`, clearing in outcomes, audit action, role matrix, dialog checkbox, Write now button and dialog, toasts, tests | M | 3 |
| 5 | self-hosting.md, e2e/demo Compose wait setting, `/dev/components` touch-ups, release note | XS | 2, 3, 4 |
| — | Resume rule after a hard crash | S | separate issue, after 3 |

Slices 1–2 close the live incident (connections); slices 3–4 close the customer-app risk and must ship together or 3 first with 4 close behind, since a 10-minute wait with no override is what the owner rejected. 1–2 and 3–4 can ship in either order.

## 12. Minimal version: what could be dropped (decided where marked)

| Piece | Drop it? | What is lost |
|---|---|---|
| The wait itself (12 min, skipped for an empty Key Vault secret or under deadline pressure) | **No** | The whole customer-app fix: every rotation would publish a value that 30–90% of sign-ins refuse for 8 to 9 minutes |
| Dedicated `rotations` queue (or a higher `MaxWorkers`) | **No** | Ten waiting rotations would block every sync, cleanup and digest for 12 minutes |
| Fallback for connections (1 h) and the `secret_propagating` message | **No** | The live incident recurs on every self-rotation; the save-again advice stays wrong |
| `LOOKOUT_ROTATION_PROPAGATION_WAIT` | **Decided: keep** (e2e needs a short wait) | A deployment can't shorten it (a demo, a tenant that measures differently) or lengthen it if Microsoft's TTL grows, without a release. Tests don't need it: they inject `Wait`. About 15 lines |
| Resume rule (vault tag decides finish vs orphan) | **Decided: separate follow-up issue** (#235), the finish half of which is built | After a hard crash during a wait, a valid, unused client secret stays on the customer's app until it expires, tracked as superseded, as today. Nothing is untracked; it is only wasteful. Graceful stops already remove it |
| `RotationBinding.rotation` API object and the Rotating pill/row | **Decided: keep** (it also carries Write now's state) | For 12 minutes after Force rotation the card says "Rotation queued" with no explanation of the delay; the toast and the docs carry it. Support questions likely |
| `SelfRotation.previousClientSecret` API field and its row | **Decided: drop** | Admins can't see that a fallback is active; only the log and metric show it. Nothing to act on anyway |

| Force rotation dialog checkbox (`rotate` body `writeNow`) | Yes | An urgent force becomes two actions: force, then Write now once the card shows Rotating (seconds later, after a reload). The `write-now` endpoint and button must stay: they are the only way to hurry a scheduled rotation |

With the decisions above, the remaining optional piece is the checkbox.

## 13. Out of scope

- Signing in as a customer's application to verify its secret (rejected, §3).
- Any Key Vault-side gating (`nbf`, `enabled`, soft-delete tricks).
- Changing ADR-0002 to store binding values.
- Lengthening self-rotation verification.
- A code guard on forced cleanup shortly after a rotation (documented instead).
- Certificates, multi-version readers, and the Graph token refresh on 401/403 (#233).
- A per-binding or per-Team "never wait" setting (§4a says why).
- The resume rule after a hard crash (a follow-up issue, #235, whose first half has since been built).
- Per-Organization or per-binding wait settings: one deployment-wide value is enough until someone asks.

## As built

The Rotation binding half differs from the sections above in these ways:

- **When a rotation waits is stored**: `rotation_bindings.rotation_created_at` and `rotation_writes_at`, set in the transaction that tracks the new client secret as pending and cleared when the wait ends. Neither process can work out from the lease and the pending row alone whether a rotation waits, or skipped the wait because the Key Vault secret has no version. Write now is refused (`not_waiting`) from the moment the wait ends, which the worker does under the binding's row lock, rather than until the outcome is recorded.
- **`rotation.createdAt`** joins `startedAt`, so the card doesn't say the client secret was created before it was. `writesAt` is `createdAt` plus the wait.
- **`AppRegistrationDetail.rotationPropagationWaitSeconds`**, so the checkbox and the words after forcing a rotation say the wait there is, and neither speaks of one that's off.
- **Fake mode's default wait is 30 s**, so the demo and the end-to-end tests have a short one by configuration alone.
- **After the wait, the binding is read again** under its row lock. If it's paused or deleted in Entra, its claim ended, its app registration became a connection's, it moved, its new client secret is no longer tracked, or the lease is lost or has expired, the client secret is removed and nothing is written, which is no failure. Moving or pausing it ends the wait early. The connections are opened again too, as their client secrets may have changed. Lost write access in Entra doesn't stop the write: the client secret couldn't be removed either.
- **A request to write now is withdrawn** by a move and a pause, as it was for what the binding wrote to, and when the rotation it was for turns out not to be due.
- **A hard stop (#235)**: a rotation with a client secret pending that the latest version's `lookout-key-id` names, by the tag check it makes anyway, records it as current exactly as a rotation records its own, with its expiry from Entra, and `last_rotated_at` and `vault_verified_at` when it was created. The Rotated audit entry says `interrupted`, and no `waited`. A request for a rotation made before it was created is done; one made since stays asked for, and the job goes on to it. A request to write now made before this rotation recorded the interrupted one's client secret is cleared, as with any rotation's outcome. So the rotation that follows waits, unless someone presses Write now for it: after a hard stop, press Write now again. If Graph can't be read, the rotation fails and tries again, rather than create a second one.
  - **Not** if that version is disabled, so no application can read it; Entra no longer has the client secret, or it has expired; the binding moved since; or it's younger than `RotateTimeout` and two minutes, when the rotation that created it may still be removing it. The rotation then goes on as before.
  - **Any other pending client secret** is superseded by the next success, and stays valid until it expires, as before. It's not handed to Orphan handling, the second half of #235: Key Vault has no conditional write, so a write of it can land after the tags were read, and deleting it would then break the application that reads it.
  - **A write that fails without saying whether it happened** (#259; `azure.SetSecretMayHaveWritten`: anything but a 4xx other than 408, or a request that surely never reached the vault) makes the rotation read the tags again, with the tag check, up to `WrittenReads` (5) times `RemoveWait` (3 s) apart, as a version just written may not be listed at once, and never a value. If the latest version names its client secret, it's recorded as current exactly as a write Key Vault answered is, with how the rotation waited. If the last read fails, the client secret stays in Entra, pending, for the next rotation's rule above; the request to write now is cleared with the failure, as for any. Only if the tags surely name another, or another application's version is the latest, is it removed, as for a refusal. What's left: a write that Key Vault makes, or lists, later than that is removed, and applications are refused until the next rotation, the job's retry, replaces it, as before #259. Keeping it pending instead was rejected: a vault whose writes always fail that way, behind a proxy that cuts them off, say, would gain a valid client secret on each try until they expired.
  - **Once it's surely unwritten**, such a client secret is removed from Entra, but only by a rotation that holds its lease with at least two minutes left, which then renews the lease: otherwise another may have found the write and recorded that client secret as current, so it stays, unless nothing tracks it. What's left: a worker that stalls between that check and the removal for a whole lease (34 minutes with the default wait) removes a client secret that another has recorded since, and the binding is Broken until it's repaired. So does a worker of an earlier release, without the check, beside one of this release during an upgrade, if its write fails that way while it's stalled past its lease.
- **The card's row**: while a rotation is in progress its Rotation row comes first and the usual one is called Schedule. Force rotation stays focusable, and Write now stays while it has focus or its dialog is open, so that the card updating itself never loses focus or closes a dialog.
- **The card reloads every 3 s** while a rotation is queued or in progress, and 30 s if it's queued on a failing binding, which Lookout may leave for an hour; not while the tab is hidden, nor for a paused binding.
