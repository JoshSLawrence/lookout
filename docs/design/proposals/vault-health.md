# Vault health: scheduled checks of Registered vaults and Key Vault connections (#230)

Design proposal, approved 25 Nov 2026, with these decisions. Slices 1 to 5 (§11) are built, slice 5 as [health-emails.md](health-emails.md) designs it. What was built differently is under [As built](#as-built).

- Checks every 6 hours, 10 minutes after a first failure that may pass, and hourly while failing: constants (D1).
- No email on a change of state at first (D2); slice 5, approved later (#255), sends one. Nothing for Teams (D3, slice 6).
- A rotation that disagrees with the recorded health queues one check (D4), and a connection that works again lifts its vaults.
- The unreachable advice says the vault may have been deleted (D5).
- No binding-level detection of deleted Key Vault secrets.

What follows is the proposal as it was approved; its code references are as of `44cc2946`.

---

## 1. Summary

**Recommendation.** Run the test Lookout already has, on the worker, on a schedule, and record it in the columns it already writes. A Registered vault is checked with `keyvaults.Service.check` (`internal/keyvaults/keyvaults.go:933`: list the versions of `lookout-connection-test`, read-only, no value read). A Key Vault connection is checked with `CheckToken` (`internal/kvconn/kvconn.go:771`: one new Key Vault token, no vault called). Results land in `registered_vaults.last_tested_at / last_tested_client_id / last_test_problem` (`00043`), plus one new column, `failing_since`, and the same four on `key_vault_connections`, which has none today.

Three things make it honest without alarming anyone over a blip:

1. **One rule for every failure, manual or scheduled.** A *definite* problem (no role, firewall, wrong tenant, invalid or expired client secret, app or tenant gone, consent missing, unreadable client secret) makes the object **Failing** at once. A problem that *may pass* (unreachable, an unexpected answer, Entra not reachable, `secret_propagating`) makes it Failing only when the previous recorded check also failed. Until then it shows as **Check failed, retrying**, and Lookout checks again in 10 minutes. A pass clears everything.
2. **Three fixed intervals, not a backoff machine.** Healthy: every 6 hours. One failure that may pass: 10 minutes later. Failing: hourly, so recovery shows within the hour (the same cadence as `RetryFailingEvery`, `internal/bindings/rotate.go:49`).
3. **Fresh evidence queues a check rather than writing health itself.** When a rotation's vault call disagrees with the recorded health (a vault-level failure on a Healthy vault, or a successful write on one that isn't Healthy), the worker queues that vault's check now. One `Check` call, within seconds, through the same code path; `last_tested_at` keeps meaning "Lookout tested it".

Failing vaults and connections join the attention pipeline that already exists for connections: `ListConnectionAttention` (`internal/db/queries/digests.sql:366`) gains two arms, so the Overview's callout (`web/src/pages/org/OrgHomePage.tsx:152`) and the Admin version of the Organization digest (`internal/digest/content.go:280`) show them with no new plumbing. A vault that fails only because its connection got no token is listed once, under the connection, never on every vault. Organization admins see all of it; Teams see nothing new in v1 (optional slice 6 adds a hint in the vault picker). No new email in v1: the Overview and the digest carry it, and a rotation that actually fails still emails Rotation failed at once (optional slice 5 adds one email per state change).

### Decisions for the owner

| # | Decision | Recommendation | Trade-off |
|---|---|---|---|
| D1 | Healthy check interval | **6 hours** (constant, no setting) | Daily, as the issue suggests, halves the already tiny load (one GET per vault, four sign-ins a day per connection) but means up to a day before a dead vault shows. 6 h keeps "same working day" true. Not per-Organization: nothing to decide per Organization, and a setting needs UI, API and docs |
| D2 | Email on state change | **None in v1**; slice 5 optional | Without it, an admin who reads neither the Overview nor the digest learns of a dead vault when a rotation fails (which does email). With it: a new notification kind, two templates (failing, recovered), golden tests, and recipients = Organization admins as `ConnectionRotationFailed` does. At most one email per transition either way |
| D3 | What Teams see | **Nothing new in v1**; slice 6 optional | ADR-0013: Teams never see a vault's connection, and admins own vaults. A Team owner can still bind to a Failing vault and the first rotation fails with the existing advice. Slice 6 shows a warning Pill in the vault picker and on the binding card ("Lookout's last check of this vault failed. Organization admins have been told.") for about half a day of work |
| D4 | Rotation evidence | **Queue a check**, don't write health from the rotation | Writing directly would be a second author of `last_test_problem` with a different error vocabulary (binding-level causes mixed in). Queuing costs one extra `Check` call only when the two disagree, which is rare |
| D5 | "Unreachable" advice | Add **"or the vault was deleted"** | A deleted vault no longer resolves in DNS; naming it as deleted needs Azure Resource Manager, which Lookout's connections deliberately lack. The sentence is the whole fix |

---

## 2. What is checked, and what isn't

| Object | Check | Proves | Doesn't prove | Code |
|---|---|---|---|---|
| Registered vault | `Check(vault, "lookout-connection-test")` with the vault's connection | A token for the vault's Entra tenant; DNS, TCP, TLS; the firewall; a role or access policy that allows `list` | Write permission (only a rotation does; ADR-0006 and `TestKeyVaultCanOnlyCheckAndSet`, `internal/azure/writescope_test.go:47`, stay strict); anything about a binding's own Key Vault secret | `keyvaults.go:933` as today; `CheckWithin` with `azure.RequestTimeout` (20 s) |
| Key Vault connection | `CheckToken` | Entra issues a Key Vault token for this tenant ID, client ID and client secret now | Which vaults it may reach: each vault's own check does | `kvconn.go:771` as today |
| Entra connection as a vault's connection | Nothing new | Its sync already records `last_sync_error` every minute (`internal/entra/sync.go`); its vaults' checks exercise its Key Vault token | | |
| Unregistered vaults | Nothing | There is no object to hang state on; each binding reaches one with its own recorded connection, and a failing binding already shows the advice | | |
| Rotation bindings' Key Vault secrets | Nothing | A soft-deleted secret can't be seen by `Get` or `List` (a real vault answers as for none, #229), only by a write's 409, and Lookout never reads `deletedsecrets`. **Binding-level deleted-secret detection is out of scope**; #229 reports it from the first rotation | | |

Why reuse the existing test rather than something lighter (a `HEAD`, a `GET /secrets?maxresults=1`): the version listing of a secret that needn't exist is the smallest call that exercises the role (`list` on secrets) and is what the admin's Test button runs, so the pill means one thing. Why not a write check with a canary secret: it would change the vault, need `set`, break `writescope_test.go`, and ADR-0006 already says a rotation is the write proof.

#233 interplay: `Check` uses the cached token, so after an admin grants a role in Entra through a group, the first 403 with a token over 60 s old gets one refresh and retry. A vault check therefore reflects a grant within one check, not within an hour. `CheckToken` always fetches a new token (`keyvault.go:49`), so a connection check is never stale.

#228 interplay: right after a self-rotation switches, a token for the new client secret can be refused for minutes. With #228 that is `secret_propagating`, which §4 classes as "may pass": the connection shows Check failed, retrying for ten minutes at most, then passes. No special-casing of self-rotation.

#229 interplay: none. Someone soft-deleting `lookout-connection-test` makes the vault answer as if it never existed, which the check accepts.

---

## 3. When: scheduling

All on the **worker**, as River jobs, following `entrasync.go` exactly. The API process runs only the manual Test buttons, which also record (§4), and queues an immediate check in one case (§5).

| Constant | Value | Why |
|---|---|---|
| `ScheduleVaultChecksInterval` | 10 min | A periodic job (`RunOnStart`) lists what's due and queues one job per vault and per Key Vault connection. 10 min bounds how late a check is; 1 min, as sync uses, buys nothing for a 6-hour cadence |
| `CheckEvery` | 6 h (D1) | Healthy objects |
| `RetryAfterFailure` | 10 min | After one failure that may pass |
| `RecheckFailingEvery` | 1 h | While Failing, so recovery shows within the hour |
| Job `Timeout` | 1 min | `CheckWithin` is bounded to 20 s and the token fetch to its own; the job never hangs a worker slot |
| `MaxAttempts` | 1 | A failed check is recorded on the object, as a failed sync is on the Entra tenant (`entrasync.go:107`), so the job itself never fails or retries |
| `UniqueOpts` | by args, over available/pending/running/retryable/scheduled | One check per vault at a time, whether the scheduler, a rotation (§5) or a connection test (§5) queued it |

**Due** is computed, not stored. The scheduler's query, over every Organization (as `DueTenants` is):

```sql
-- A Registered vault is due a check when it has never been tested with the client ID its
-- connection has now, or its last test is older than the interval its state sets.
SELECT v.id
FROM registered_vaults v
LEFT JOIN entra_tenants t ON t.tenant_id = v.entra_tenant_id AND t.organization_id = v.organization_id
LEFT JOIN key_vault_connections k ON k.id = v.key_vault_connection_id AND k.organization_id = v.organization_id
WHERE v.last_tested_at IS NULL
   OR v.last_tested_client_id IS DISTINCT FROM coalesce(t.client_id, k.client_id)
   OR v.last_tested_at < sqlc.arg(now)::timestamptz - CASE
        WHEN v.failing_since IS NOT NULL THEN make_interval(secs => @recheck_failing_secs)
        WHEN v.last_test_problem IS NOT NULL THEN make_interval(secs => @retry_secs)
        ELSE make_interval(secs => @check_every_secs) END
ORDER BY v.last_tested_at NULLS FIRST
LIMIT @max_rows;
```

The same shape for `key_vault_connections` on `last_checked_at`, without the client-ID clause (its client ID never changes; a new client secret is recorded by `Update`, §4). A connection whose client secret is unreadable (`client_secret_unreadable_at IS NOT NULL`) is skipped: the check can't run, and the unreadable problem is already listed.

- **Jitter**: the scheduler gives each queued job `ScheduledAt = now + rand(0, ScheduleVaultChecksInterval)`. Two lines; it spreads the herd after the migration (every vault is due at the first run) and keeps the daily pattern from aligning. Optional but cheap; I'd include it.
- **Per-object isolation**: one job per vault. A vault that times out costs 20 s of one worker slot and nothing else. No shared state between checks except the token cache.
- **Concurrency**: the default River queue. A check is a single bounded call; River's `MaxWorkers` bounds the parallelism. A dedicated queue with a small `MaxWorkers` is a few lines if a deployment with thousands of vaults wants it; not in v1 (rejected as premature).
- **Throttling**: Key Vault allows thousands of reads per vault per 10 s; one list call per vault per 6 hours is nothing. Entra tokens are cached per (tenant, client, secret, scope) by `KeyVaultClient.Tenant` (`keyvault.go:275`), so N vaults on one connection share one token per hour in the worker; connection checks fetch one fresh token each, four a day. A refused token isn't cached, so a dead connection costs one token request per vault check; at 6-hourly that's still nothing.
- **Many Organizations and vaults**: the due query is one scan of `registered_vaults`, which is small (hundreds, not millions). 10,000 vaults at 6-hourly is about 28 checks a minute, each a 20 s-bounded GET. No index needed; if it ever is, a partial index on `(last_tested_at)` is the one.
- **Backoff**: none beyond the three intervals. A failing vault is tried hourly for as long as it's failing; a check is cheaper than deciding when to stop.
- **Stale**: if the worker is down, `last_tested_at` ages. Past `2 × CheckEvery` (12 h) the API reports health `unknown` and the pill says so (§8). The top bar's "Synced … ago" already shows a dead worker; this keeps the vault from claiming Healthy on old evidence.

---

## 4. What counts as Healthy, Failing, retrying, not checked

One function records every check, manual or scheduled, under the Organization's lock (`tenancy.LockAsAdmin` or the worker's org transaction) so the previous row is read consistently:

```
record(prev row, outcome):
  passed:              problem = NULL, failing_since = NULL
  failed, definite:    problem = p,   failing_since = coalesce(prev.failing_since, now)
  failed, may pass:    problem = p,   failing_since = prev.last_test_problem IS NOT NULL
                                                      ? coalesce(prev.failing_since, now) : NULL
  always:              last_tested_at = now, last_tested_client_id = connection's client ID
```

`failing_since` is kept across repeated failures (it's "since"), and a later *different* failure doesn't reset it.

**Definite** (Failing at once) and **may pass** (Failing on the second failure in a row), for a vault check:

| `KeyVaultProblem` | Class | Why |
|---|---|---|
| `forbidden`, `firewall`, `wrong_tenant` | definite | The vault answered and refused; nothing changes without a person |
| `connection` with `invalid_secret`, `secret_expired`, `tenant_not_found`, `app_not_found`, `consent_missing` | definite | Entra answered and refused |
| `connection` with `unreachable`, `failed`, `secret_propagating` (#228) | may pass | Network, 5xx, or propagation |
| `client_secret_unreadable` (`keyvaults.ProblemClientSecretUnreadable`) | definite | Lookout's own master key; a person must re-enter the secret |
| `unreachable` | may pass | DNS, TCP or TLS. A **deleted vault** looks exactly like this, so it becomes Failing 10 minutes later, with advice that now says so (§8) |
| `failed`, `too_many_versions`, `deleted_secret` | may pass | 5xx, timeouts, lost answers; the last two can't happen for the probe name on a real vault but are classed with the unexpected |
| vault URI no longer allowed (`ErrVaultNotAllowed`, a suffix removed from `LOOKOUT_KEY_VAULT_EXTRA_SUFFIXES`) | definite, recorded as `not_allowed` (new problem code) | Otherwise it's due every 10 minutes forever and logs each time. Its advice is the existing "Lookout no longer allows this vault URI" sentence from `rotate.go:294` |

For a connection check, the `ConnectionProblem` rows above apply directly, plus `client_secret_unreadable` definite.

The sub-problem of `connection` isn't stored today (`keyvaults.go:190`: "Which of its problems it was isn't kept") and still isn't: the class is decided in memory at record time. The stored `last_test_problem` stays the coarse code the API already exposes (`RegisteredVaultProblem`, `openapi.yaml:8761`).

Health, as the API derives it (one place, Go, so the pill, the Overview and the digest agree):

| `health` | Condition | Pill |
|---|---|---|
| `healthy` | last test passed, within `2 × CheckEvery` | success, dot, "Healthy" |
| `failing` | `failing_since IS NOT NULL` | danger, dot, "Failing" |
| `retrying` | last test failed, `failing_since IS NULL` | warning, dot, "Check failed, retrying" |
| `not_tested` | no test with the connection's current client ID | neutral, "Not checked yet" |
| `unknown` | last test passed but older than `2 × CheckEvery` | outline, "Unknown"; detail says "Last checked 3 days ago" |

`not_tested` is rare once checks run: registering and changing a connection already test, and the scheduler picks up a vault whose Entra connection's client ID changed within 10 minutes.

A manual **Test vault** and **Test connection** record through the same function, so a person's test counts as evidence and a transient failure they see shows as retrying, not Failing. Their 10 s rate limits (`keyvaults.TestInterval`, `kvconn.TestInterval`) are per API process and don't apply to the worker, which has no button to mash. `kvconn.Update` with a new client secret already calls `CheckToken` (`kvconn.go:535`); it records too, so a connection fixed by a new secret is Healthy the moment it's saved, and a `Create` records its first check.

---

## 5. Interaction with real use

**A rotation is fresh evidence, and it's free.** After a rotation's vault call (`internal/bindings/rotate.go`, around `describeKeyVault` at `:1096`), the rotator compares the outcome with the vault's recorded health and, when they disagree, inserts a `CheckVaultArgs{VaultID}` job (unique, so a hundred bindings on one vault queue one check):

| Rotation outcome | Vault health | Action |
|---|---|---|
| `SetSecret` succeeded | `failing`, `retrying`, `unknown` or `not_tested` | queue a check: it will pass and clear |
| Vault-level `KeyVaultError` (`unreachable`, `firewall`, `forbidden`, `connection`, `wrong_tenant`) | `healthy` or `unknown` | queue a check: it will fail and start the rule |
| Binding-level error (`deleted_secret`, `too_many_versions`, the tag refusal, Graph errors) | any | nothing: that's the binding's problem, which its state already shows |
| any | agrees | nothing |

Rejected: writing the rotation's result into `last_test_problem` directly. It mixes vocabularies (a rotation's error can be about the binding), it would make "tested at" lie, and the saving is one GET on a rare day. Also rejected: lowering the check interval instead. A rotation happening is the one moment we know the truth; using it costs nothing.

Unregistered vaults get none of this: there's no row.

**A connection passing its test lifts its vaults.** When a Key Vault connection's check passes (manual, `Update` or scheduled) and any of its vaults is Failing with problem `connection`, their checks are queued now (the API process already inserts River jobs, as it does rotations). Otherwise those vaults wait up to an hour to recover. Same primitive, one query.

**Self-rotation** of a Key Vault connection changes nothing here: the next connection check, or the one it triggers, sees the new secret. `secret_propagating` is "may pass" (§4).

---

## 6. Attention, digest, Teams, notification

**Where it shows.** `ListConnectionAttention` (`digests.sql:366`) feeds three things today: the Overview callout for admins, the Admin version of the Organization digest, and `ConnectionCounts`. Two new arms:

```sql
UNION ALL  -- a Key Vault connection whose checks fail, unless a listed problem already explains it
SELECT 'key_vault', NULL, k.id, k.display_name, 'check_failing', k.failing_since, k.last_check_problem
FROM key_vault_connections k
WHERE k.organization_id = @organization_id AND k.failing_since IS NOT NULL
  AND k.client_secret_unreadable_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM connection_self_rotations r
                  WHERE r.key_vault_connection_id = k.id AND r.end_at < sqlc.arg(now)::timestamptz)
UNION ALL  -- a Registered vault whose checks fail, unless its connection is listed for getting no token
SELECT 'vault', v.entra_tenant_id, v.key_vault_connection_id, v.name, 'check_failing', v.failing_since, v.last_test_problem
FROM registered_vaults v
WHERE v.organization_id = @organization_id AND v.failing_since IS NOT NULL
  AND NOT (v.last_test_problem IN ('connection', 'client_secret_unreadable') AND (
        EXISTS (SELECT 1 FROM key_vault_connections k WHERE k.id = v.key_vault_connection_id
                 AND (k.failing_since IS NOT NULL OR k.client_secret_unreadable_at IS NOT NULL))
     OR EXISTS (SELECT 1 FROM entra_tenants t WHERE t.tenant_id = v.entra_tenant_id AND t.organization_id = v.organization_id
                 AND (t.client_secret_unreadable_at IS NOT NULL
                      OR (t.last_sync_error_at IS NOT NULL AND (t.last_sync_succeeded_at IS NULL OR t.last_sync_error_at > t.last_sync_succeeded_at))))))
```

The row gains `registered_vault_id` and `check_problem` (the coarse code, for the sentence); `connection` gains the value `vault`. Severity 1, as every stopper: a dead vault stops every rotation into it, alongside a Broken binding. `CountConnections` (`digests.sql:457`) adds the Registered vaults, so the callout's "N of M" stays a true fraction, and its title becomes "2 of 9 connections and vaults have problems". The parity test `summary_connections_test.go` holds the Overview to the query, as today.

**Don't double-report one cause.** The rule in words: a vault failing because its connection got no token is listed only if that connection isn't already listed for a problem of its own. A vault failing for a reason of its own (`forbidden`, `unreachable`, `firewall`, `wrong_tenant`) is listed even when its connection is failing too: those are two facts. A connection is listed once: its unreadable or expired client secret, which the existing arms list, takes precedence over `check_failing`, which would say the same thing.

**Overview** (`OrgHomePage.tsx:120`, `problemSentence`): new sentences, with a fourth link "Open Key Vaults" (`/key-vaults`, or `/key-vaults/{id}` for the first problem when it's a vault):

| `check_problem` | Sentence |
|---|---|
| vault `unreachable` | Lookout can't reach the Registered vault *Payments prod*: check DNS and the private endpoint, or the vault was deleted. |
| vault `firewall` | The firewall of the Registered vault *Payments prod* blocks Lookout. |
| vault `forbidden` | The connection Lookout reaches the Registered vault *Payments prod* with lacks permissions on it. |
| vault `wrong_tenant` | The Registered vault *Payments prod* isn't in its connection's Entra tenant. |
| vault `connection` | The connection Lookout reaches the Registered vault *Payments prod* with gets no Key Vault token. |
| vault other | Lookout's checks of the Registered vault *Payments prod* are failing. |
| connection `invalid_secret` / `secret_expired` | The client secret of the Key Vault connection *kv-rotator* is refused by Entra. / … has expired. |
| connection `app_not_found` / `tenant_not_found` / `consent_missing` | Entra gives the Key Vault connection *kv-rotator* no Key Vault token. |
| connection other | The Key Vault connection *kv-rotator* gets no Key Vault token. |

**Digest, Admin version** (`content.go:280`): `Name` the vault's name, `Detail` "Registered vault", `What` "Checks failing" with the problem word in parentheses where it's a distinct cause ("Checks failing (unreachable)"), `At` since, `Danger: true`, linking to the vault's page. For a connection, `Detail` "Key Vault connection" as now. The Member version is unchanged: vaults are admin matter, as their connections are.

**Teams** (D3): nothing new in v1. A Team's bindings on a Failing vault keep rotating on schedule and fail with the advice they get today, which names the vault and says to ask an Organization admin. Slice 6, optional: in the `VaultPicker` (`components/KeyVaults.tsx`), a warning Pill "Failing" beside a vault whose health is `failing`, and on a binding card one line, "Lookout's last check of this vault failed. Organization admins have been told." That exposes only that the vault is unwell, never why or through what, which ADR-0013 allows (Teams already see a vault's name). `GET /teams/{teamId}/key-vaults` would add `health: healthy | failing` only, collapsing the other states to `healthy`.

**Notification** (D2): none in v1. If wanted, slice 5: `KindVaultCheckFailing` and `KindVaultCheckRecovered`, `OrganizationAdmins: true`, recorded in the same transaction as the transition into or out of `failing_since IS NOT NULL` (so exactly once per state change, never per check), modelled on `ConnectionRotationFailed` (`selfrotation/rotate.go:876`). Not `retrying`: that's the whole point of the damping. The Organization digest doesn't count it in "Since the last digest", which counts kinds it knows, about app registrations; it lists what's failing in Needs attention.

**Permission and tenancy.** Worker checks run as the system, each inside the vault's or connection's Organization; `vaultcreds.For` already scopes by `OrganizationID`. Only Organization admins see health, the vault list and detail, the Connections tab, the Overview callout and the Admin digest, as today. No new endpoint; no new actor.

**Audit.** None for checks, scheduled or manual: a check is an observation, not an action, and `Test` writes no audit entry today. The state is on the object and in the digest. Rejected: an audit entry per transition. It would be the only system entry about something nobody did.

**Logs and metrics.** `check` already logs Info "a check of a vault failed" with the problem (`keyvaults.go:949`) and `Test connection: no token` (`kvconn.go:773`); the worker adds Debug on pass and Warn when a check can't run (unreadable client secret, disallowed URI). One counter: `lookout_vault_checks_total{kind="vault"|"connection", outcome="passed"|"failed"}`, registered in `internal/azure/metrics.go`'s style and listed in `docs/self-hosting.md:1521`. Optional: a gauge `lookout_vaults_failing` updated by the scheduler as `UpdateLag` is; not needed to meet the acceptance list.

---

## 7. Schema, API, migration

```sql
-- 00047_vault_health.sql
ALTER TABLE registered_vaults
    ADD COLUMN failing_since timestamptz,
    ADD CONSTRAINT registered_vaults_failing_check CHECK (failing_since IS NULL OR last_test_problem IS NOT NULL);

-- The same four columns as registered_vaults' last test (00043), for the connection's own check:
-- a new Key Vault token. Recorded by Test connection, by Create and Update with a client secret,
-- and by the worker's scheduled check.
ALTER TABLE key_vault_connections
    ADD COLUMN last_checked_at timestamptz,
    ADD COLUMN last_check_problem text,
    ADD COLUMN failing_since timestamptz,
    ADD CONSTRAINT key_vault_connections_last_check_check CHECK (
        (last_check_problem IS NULL OR last_checked_at IS NOT NULL)
        AND (failing_since IS NULL OR last_check_problem IS NOT NULL));
```

No backfill. A vault whose last manual test is old is due at the scheduler's first run, so the migration's only visible effect is that every pill becomes true within 10 minutes (jittered). Down drops the columns. `RegisteredVaultProblem` gains `not_allowed`; `connection_self_rotations`, bindings and the views don't change.

**API** (OpenAPI first, ADR-0008), all admin-only as today:

| Where | Change |
|---|---|
| `RegisteredVault` | `health: healthy \| failing \| retrying \| not_tested \| unknown`, `failingSince: date-time \| null`. `lastTest` unchanged (`ok`, `problem`, `message`, `testedAt`) |
| `KeyVaultConnection` | `health`, `failingSince`, `lastTest: {ok, problem: ConnectionProblem \| null, message, testedAt} \| null` |
| `POST /key-vaults/{id}/test`, `POST /key-vault-connections/{id}/test` | unchanged shape; now both record. The connection's result gains `testedAt` |
| `ConnectionCounts` | `total` counts Registered vaults too; `vaultsWithProblems: integer` |
| `ConnectionAttention` | `connection` enum adds `vault`; `problem` enum adds `check_failing`; `registeredVaultId`, `checkProblem` optional |
| `GET /teams/{teamId}/key-vaults` | slice 6 only: `health: healthy \| failing` |

---

## 8. UI

All from `web/src/components/ui`. Copy keeps "test" for the buttons people press (Test vault, Test connection) and "checks" for what Lookout does on its own, so the two aren't confused; one glossary entry (§9) ties them.

- **Key Vaults › Vaults table** (`KeyVaultsPage.tsx:50`): a **Health** column between Connection and Bindings: the health `Pill`, and under it 12px `--fg-3` "Checked 2 h ago" (`Time`, relative in addition to the tooltip's full timestamp, as §2.2 of direction.md allows) or "Failing since 24 Nov". A failing vault's row shows the same "3 failing" bindings Pill it does today; the two are different facts. The `role="status"` line above the table adds "· 1 failing" when any is. Phone: the table scrolls inside its container, as every table.
- **Vault page** (`RegisteredVaultPage.tsx:103`): the header Pill becomes the health Pill (today "Reachable" / "Test failed" / "Not tested"). The danger `Callout` for a failed last test stays and gains the time and the cadence: "Lookout's last check failed at 25 Nov 2026, 09:40. *advice*. Lookout checks again every hour while it's failing." For `retrying`, a warning `Callout`: "A check failed at …: *advice*. It may pass: Lookout checks again in about 10 minutes before counting the vault as failing." Details' "Last tested" row says "25 Nov 2026, 09:40 · Lookout checks this vault every 6 hours." and keeps "A rotation last wrote here …". Test vault stays the small secondary button in the header.
- **Connections tab** (`KeyVaultConnectionsPage.tsx:146`): the card's pills gain the health Pill after "Key Vault connection" and the self-rotation badge. The `DefinitionList` gains "Last tested": "25 Nov 2026, 09:40 · Lookout checks this connection every 6 hours." A failing connection shows a persistent danger `Callout` with the advice (the one-shot result `Callout` after pressing Test stays as it is). The Entra connections table under it is unchanged: their health lives on Entra tenants.
- **Overview** (`OrgHomePage.tsx:152`): the callout's title counts vaults; the first problem's sentence from §6; the links gain "Open Key Vaults". No new card: a vault isn't a client secret, and the callout is where stoppers go.
- **Digest, Admin version**: one line per failing vault or connection in Needs attention, as connection problems render today.
- **Advice** (`keyvault.go:264`, `KeyVaultUnreachable`): "Lookout can't reach this vault. Check DNS and private endpoint line-of-sight from Lookout to the vault, or whether the vault still exists: a deleted vault's name no longer resolves. Then try again." Shown wherever that problem is shown, to Teams too; it names nothing new.
- **`/dev/components`**: no new component. The health Pill is a `Pill`; if the pill-plus-time pair is extracted as `HealthPill`, add it there and to `components.spec.ts`'s page.
- **Slice 6, optional**: `VaultPicker` row gets a warning Pill "Failing" with a `title` "Lookout's last check of this vault failed. Organization admins have been told."; the binding card gets that sentence under the vault name.

Phone notes: pills wrap under the card title as the self-rotation badge does today; the Health cell is `whitespace-nowrap` for the Pill with the time on its own line; the Overview callout's four links wrap (`flex-wrap`, as now).

---

## 9. Docs

- `GLOSSARY.md`: new entry **Health check**: "Lookout's own scheduled test of a Registered vault (listing the versions of a Key Vault secret that needn't exist, without reading a value) or of a Key Vault connection (getting a Key Vault token). It runs every 6 hours, 10 minutes after a failure that may pass, and hourly while the object is **Failing**. The same test runs when an Organization admin presses Test. *Avoid*: probe, ping, monitor." **Organization digest** gains "and Registered vaults'" after "its connections' problems". **Needs attention** is unchanged (it's the Team-facing definition; the Admin digest adds connections' and vaults' problems on top, as today).
- `docs/setup/key-vault.md`: a section "How Lookout checks vaults and connections" before "When a rotation fails": what's checked, the cadence, the five states, that a deleted vault shows as unreachable, and what to do for each problem (the advice text).
- `docs/design/direction.md`: the Key Vaults paragraph (line 212) gains the Health column, the health Pill's five states and the two callouts.
- `docs/design/proposals/key-vaults.md` §8: a line saying scheduled probing arrived in this design, linking it; this document goes to `docs/design/proposals/vault-health.md`.
- `docs/self-hosting.md`: the metric.
- `openapi.yaml`: as §7. No ADR: nothing in ADR-0013 changes; this is behaviour on top of it.

---

## 10. Test plan (no real sleeps, parallel-safe)

Every service takes `Now func() time.Time` already (`keyvaults.go:135`, `kvconn.go`), the due query takes `now`, and the fake Key Vault has `FailVault`, `RejectConnection` and `TokenChecks` (`internal/azure/fakekeyvault.go:239,271,283`). Each `httpapi` test copies the migrated template database (#223), so nothing shares rows.

1. **Record rule** (unit, `keyvaults` and `kvconn`): pass clears; one may-pass failure sets the problem and leaves `failing_since` NULL; a second sets it to now; a definite failure sets it at once; a different later failure keeps the original `failing_since`; a pass after Failing clears both; `secret_propagating` is may-pass (table test over every `KeyVaultProblem` and `ConnectionProblem`, failing on an unclassified new value).
2. **Due query** (db test with injected `now`): never tested; healthy at 5 h 59 (not due) and 6 h 01 (due); retrying at 9 and 11 min; failing at 59 and 61 min; Entra connection's client ID changed (due); connection unreadable (not due); ordering oldest first; `LIMIT`.
3. **Worker jobs** (`worker_test.go` style, River test client): a vault the fake fails with `unreachable` is `retrying` after one run and `failing` after two; the job returns nil both times (never retried); unique insert dedupes a second queue; the job's `Timeout` is 1 min; the scheduler's `ScheduledAt` lies within the interval.
4. **Rotation evidence** (`bindings` tests with the fake): a vault-level failure on a Healthy vault inserts one `CheckVaultArgs` (assert the River job row); `deleted_secret` inserts none; a successful write on a Failing vault inserts one; a successful write on a Healthy vault inserts none.
5. **Connection lifts vaults**: a passing `Test connection` with two vaults Failing on `connection` inserts two check jobs; a vault Failing on `forbidden` gets none.
6. **Attention and dedupe** (`summary_connections_test.go`, `digest` tests): a vault Failing with `connection` under a Failing Key Vault connection → one row, the connection's; the same vault under a healthy Entra connection → the vault's row; a vault Failing with `forbidden` under a Failing connection → both rows; a connection Failing whose secret is also expired → the expired row only; `CountConnections` includes vaults; `ConnectionCounts.vaultsWithProblems`; the Overview parity test passes.
7. **API**: `health` for each of the five states with `now` injected (`unknown` at 12 h 01); non-admin sees nothing new (403 as today); `Test` endpoints record and return `testedAt`.
8. **Digest rendering**: a golden for the Admin version with one failing vault and one failing connection (`notify/golden_test.go`).
9. **Migration**: up, insert rows in each state, down refused by nothing (columns only), up again.
10. **Web** (Vitest): the health Pill for each state; the vault page's two callouts; the Overview sentences; the connection card's row. Playwright: the existing Key Vaults screenshots and axe runs in both themes cover the new column and pills.
11. **Live** (`entra/live_test.go` style, tagged, not in CI): one scheduled check against the test tenant's vault records a pass; not required to merge.

Nothing sleeps: the fake answers at once, `Now` moves, and River jobs are run by the test, not a ticker.

---

## 11. Slices

| # | Slice | Size | Key tests |
|---|---|---|---|
| 1 | Vault checks: `failing_since`, the record rule shared by Test and the worker, due query, `ScheduleVaultChecks` and `CheckVault` jobs, `not_allowed`, the counter, `health` on the API, the Health column, the header Pill and the two callouts, the "or it was deleted" advice, docs | M | 1, 2, 3, 7, 10 |
| 2 | Key Vault connection checks: four columns, `Test`/`Create`/`Update` record, `CheckKeyVaultConnection` job, card Pill, Last tested row, persistent callout | S–M | 1, 2, 3, 7 |
| 3 | Attention: the two arms with dedupe, `CountConnections`, `ConnectionCounts`, Overview sentences and link, digest item, parity test, golden | M | 6, 8 |
| 4 | Rotation evidence queues a check; a passing connection lifts its vaults | S | 4, 5 |
| 5 | *Optional*: one email per transition (failing, recovered) to Organization admins | M | golden, once-per-transition |
| 6 | *Optional*: Team-facing Pill in `VaultPicker` and binding card line; `health` on the Team route | S | Vitest, axe |

**Smallest version that meets the acceptance list: slices 1 to 3.** Slice 1 alone makes "a vault that stops working shows as failing without anyone testing it" true on the Key Vaults pages; slice 2 does the same for connections; slice 3 is "where it shows" beyond those pages. Slice 4 is small and makes the pill right within seconds of a rotation; I'd ship it with 1.

---

## 12. Rejected as over-engineering

- A health history table, uptime percentages or charts: the question is "does it work now", which one row answers.
- Per-Organization or per-vault intervals, a pause switch, a "Check all now" button: three constants and the existing Test buttons do the job.
- An exponential backoff state machine: three intervals, each tied to a state, are enough and are explainable in one sentence of copy.
- Marking every vault Failing when its connection fails: the vault checks find it within the hour at a cost of one refused token each, and the dedupe rule keeps the list clean.
- A separate health service or process: the worker already schedules eight kinds of job.
- Writing a canary secret to prove write access: changes the vault, needs `set`, and ADR-0006 already makes the rotation the write proof.
- Detecting a deleted vault by name through Azure Resource Manager: new permission, new client, new consent; the sentence "or the vault was deleted" covers it.
- A binding-level scheduled check of each Key Vault secret: nothing readable distinguishes a soft-deleted secret from none, and reading `deletedsecrets` is banned; #229 handles it on the first rotation.
- Auditing each check or transition.
- An email per failed check.

---

## 13. Out of scope

Binding-level deleted-secret detection; deleted-vault detection beyond the advice; write checks; checks of unregistered vaults; checks of Entra connections' Key Vault scope on their own (their vaults' checks exercise it, and sync covers Graph); health for Teams beyond slice 6; a managed-identity or certificate credential; configurable cadence.

## 14. What I could not verify

- River's `ScheduledAt` with `UniqueOpts` over the scheduled state: I read `entrasync.go:70`, not River's docs; if a scheduled duplicate isn't deduped, drop the jitter or dedupe in the scheduler's query *(inference)*.
- Whether the API process already holds a River client where `kvconn` lives (bindings in `httpapi` queue rotations, so one exists in the process; the wiring into `kvconn.Service` is a constructor argument).
- Key Vault's answer for a version listing of a soft-deleted probe secret: the issue states it answers as for none; not tested here.
- No network calls, test suites or stacks were run; everything above is from reading the code.

## As built

It differs from the sections above in these ways:

- **The scheduler looks every minute, and there's no jitter** (§3). Looking every 10 minutes would have made "10 minutes after" between 10 and 20, and jitter up to 30. River does treat a job scheduled for later as a duplicate of the same one (§14: `TestOneCheckOfAVault`), so a check a rotation asks for would also have waited behind a jittered one. What spreads many checks due at once is that each look queues 200 vaults and 200 connections at most, the longest ago first, and the next bullet.
- **Checks have a River queue of their own**, `vault_checks`, with 10 workers. On the default queue, ten vaults that don't answer would hold every worker for 20 seconds at a time, and with them notifications and syncs.
- **A job the scheduler queued does nothing if its vault isn't due any more**, as when someone pressed Test vault while it was queued: otherwise one blip could count twice within seconds. A check that something else asked for always runs. Either kind of job stands for both.
- **A failure that may pass counts only 10 minutes after the first** (§4), kept in `first_failure_at`, rather than when the check before it failed too: two vaults that get no token each ask for a check of their connection, and Test can be pressed twice, so one blip would count within seconds. Failures in between keep it retrying and don't start the 10 minutes again, or put off the check that ends them.
- **A check recorded while a scheduled one is made stands**: what was recorded is as new. A manual test is always recorded, unless the connection has another client secret by then.
- **`secret_propagating` never makes a connection Failing** (§4). Its check asks with the current client secret alone, while calls go on with the previous one, so it's Retrying at most, for an hour at most, after which it's `invalid_secret`; a connection failing for another reason is Retrying once it's that, as Entra has answered. It's no first failure of two, either. A vault's check is refused only when Entra refuses the previous one as well, so a vault does become Failing then. Its card says it doesn't count, and the Overview has a sentence that doesn't say its vaults are out of reach.
- **Entra refusing a client secret that was just saved isn't definite** (§4, #252). Entra refuses a new one at random, for 9 minutes and a second at the longest measured, and it was Failing, with its vaults, for the hour until the next check. For 12 minutes after an Organization admin saves one (`JustSavedFor`, from `client_secret_set_at`, which a rename, a self-rotation and a reseal leave alone), `invalid_secret` decides nothing: it's no first failure, makes nothing failing, and leaves a vault that's failing for a reason of its own failing since it was. What gets no token within the 12 minutes is due again after 10, as ever, and as soon as they're over, when the same refusal is definite. So one that's wrong is Failing 12 or 13 minutes after it was saved, if a check has met it. Only `invalid_secret`: everything else is as it was, `secret_propagating` included. The client secret had got a token as it was saved, as nothing else is saved, so it's rarely wrong. Test still says at once what it found.
- **A vault that got no token with the client secret before the one that's just been saved isn't failing for that any more** (§4, #252), once it's been checked and refused again: it's Retrying, until it's Healthy or, refused, the 12 minutes are over. Left Failing, each such vault would have been listed for its connection's one cause, as saving it made that Healthy. It's due a check at once, whichever connection it has: §5's lift covered Key Vault connections' alone, so one reached with an Entra connection waited an hour. Two kinds of vault can be hidden by it for a while:
  - One that's failing as it refuses its connection's tokens has the same stored problem (`connection`), so if it's refused a token within the 12 minutes, it reads Retrying for up to about 22 minutes after the save: until they're over, and then 10 more from its first failure, as that problem may pass.
  - One that's failing for a reason of its own, and that has since been refused a token, reads as one that got none. So if it's refused again after a save that followed (the first refusal being before that save, or between two), it reads Retrying, and its original `failing_since` is lost, until the next token Entra gives it, at most about 12 minutes. Its own problem is then found again, failing since then.
- **A vault's check with an Entra connection that's given a client secret meanwhile is made again** (#252), as with a Key Vault connection.
- **A vault has its Key Vault connection checked when it comes to be failing for want of a token, too**, and when it first gets none with a client secret saved since its last check (#252), or a connection that a lucky check had found Healthy would stay so for hours while each of its vaults was listed.
- **A self-rotation that switches a Key Vault connection is a check that passed** (§5): it has just got a token, so the connection is Healthy, and its vaults are lifted, in the same transaction.
- **A connection whose checks are failing isn't listed for a failing self-rotation too** (§6): the first is what stops its vaults, and saving a client secret ends both.
- **A vault that comes to get no token has its Key Vault connection checked at once** (§5). A vault's checks and its connection's are hours apart, so a dead connection would be listed as each of its vaults until its own check. Only when it has just come to, so the two don't check each other for ever when a vault refuses the token of a connection that gets one.
- **A connection that works again also lifts vaults failing for `client_secret_unreadable`**. A vault's check that's refused while its connection is given a working client secret is made again, as the check that saving it asks for can't be queued beside the one that's running.
- **The attention list leaves out a vault that gets no token under a connection whose client secret has expired**, too, or whose Entra connection's is unreadable or has expired: those rows explain it. It also leaves out one whose last check was of another client ID. A vault's row has no `tenant_id` or `key_vault_connection_id`, which stay a connection's (§6).
- **No constraint that `failing_since` needs a problem on `registered_vaults`** (§7): an `api` from before it, during an upgrade, stores a test that passed without clearing `failing_since`, and would fail. It's read as failing only with both.
- **A deleted vault's `404 VaultNotFound` is `unreachable`** (§2). A real vault that was deleted answers that, rather than nothing, for about two and a half minutes until its name no longer resolves, and for as long as a connection to it is kept alive. A `404` means that a Key Vault secret doesn't exist, which is fine, so a check passed, and would have been Healthy for six hours. A recovered vault has lost its role assignments, so it's `forbidden` until they're granted again.
- **`ConnectionAttention.vaultCount`**, for the Overview's "so its 2 vaults are out of reach".
- **`Time` has `ago`** (§8), for "Checked 2 h ago". The callout on load has no alert role, as the one it replaces had none. A connection whose client secret is unreadable says so once, and that Lookout can't check it.
- **The vault page has no Registered row**, which the mock drew, as nothing keeps who registered a vault where the page reads it.
- **Slice 5** is its own design, [health-emails.md](health-emails.md), with its own As built. It changes one thing here: a connection whose client secret is unreadable is checked too (§3 skipped it), as any other that's failing. And a vault that was failing only because its connection got no token starts afresh once a check of it gets one (As built there), so a blip met as it's lifted is Retrying; one that was failing, or had first failed, on its own before goes on as it was.
