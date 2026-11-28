# Health emails: telling Organization admins that a vault or connection is failing, and works again (#255)

Design for slice 5 (D2) of [vault-health.md](vault-health.md), approved by the owner on 25 Nov 2026 with all of its recommendations:

- One email per cause: a vault that fails only because its connection gets no token sends nothing (D2, D3), and no email combines several vaults (D4).
- After a Working again, the next Failing about the same vault or connection waits for 24 hours, and then for the hourly re-check, so about 25 at most: it's delayed, never dropped (D5).
- No other email stops a Failing one: an expired client secret sends Expired and then Failing (D6).
- No backfill: what's failing at an upgrade emails once, at its next check (D7). Working again goes after a person's fix too, and says how (D8). The wording, and the preheaders' shape (D9, D10).
- Entra connections get the same emails, in a change of their own (D11, D12, #263), whose health includes getting a Key Vault token while vaults are reached with them.
- A client secret that Lookout can't decrypt is a cause like any other, so its connection is checked though it can't be used (D14).
- Self-rotation failed's subject (D13) is a change of its own.

Slices 1 and 2 (§9) are built. What was built differently is under [As built](#as-built), and [slice 2's](#as-built-slice-2-263). What follows is the design as it was approved; its code references are as of `e76b583d`.

---

## 1. Decisions for the owner

Approved as first drawn: D2 (one email per cause, no hold window), D4 (one email per vault, no combined email), D7 (no backfill on upgrade), D8 (Working again after a human fix, with a "how" line), D9 (wording). They're kept below in short. And these:

| # | Decision | Recommendation | Why, and the trade-off |
|---|---|---|---|
| D5 | Quiet period after a Working again | **24 hours** (`QuietAfterRecovery = 24 * time.Hour`, its own constant). A Failing email is delayed, never dropped: the hourly re-check sends it once the period is over, and it says when Lookout last said the object worked. | At most one Failing and one Working again a day per vault or connection. With 6 h, four cycles a day were possible. Cost: `recovered_notified_at` on each table. The owner wanted to confirm 24 h: §3.4 has the cases. |
| D6 | Overlap with existing emails | **Nothing suppresses a Failing email.** An expired client secret: Expired at expiry, Failing at the next check (within 6 h), Working again when fixed. Unreadable: §3.3. | Losing a connection is critical, and "Rotation failed" reads as routine. Bound per connection per day: Expired + Failing, then Working again; vaults still folded. |
| D11 | Entra connection emails | **Yes, own PR after #255's core** (§5). Failing is decided by the same rule as vaults' (definite at once, may-pass 10 minutes after the first failed sync, just-saved and propagating decide nothing), on five new columns of `entra_tenants`. | The only connection with no email at all today. The alternative, emailing each vault under it, is N emails for one cause. |
| D12 | Overview's `sync_failed` row follows the damped state | **Yes, in the same PR**: the row appears when `sync_failing_since` is set, not after one failed sync. | One failed sync shows a callout today; with the email damped and the Overview not, they'd disagree. Small: one `WHERE` clause. Owner may keep the Overview as it is. |
| D13 | Self-rotation failed subject | **`Self-rotation failed: the Key Vault connection X`**, preheader "Fix before 2 Dec 2026, when the connection stops working · X · Lookout couldn't rotate its client secret and still uses the one it has." Title and body unchanged. | The subject prefix "Rotation failed:" is a binding's. "Self-rotation" is the glossary term. Conflicts with the consistency proposal, which left this subject alone (§7). |
| D14 | Unreadable client secret as a cause | **Yes**: the connection's check runs on schedule even when unreadable, finds `client_secret_unreadable` (definite), and emails; the reseal that marks it queues a check so it's within a minute. | The email usually can't be sent (the Mail connection is sealed with the same master key), but the event, the failed delivery and its reason are on the Deliveries page, which is the right record. Alternative: keep skipping unreadable connections and leave it to the Overview, as today. |

Size: **M + M + S** across three PRs (§9).

## 2. Behaviour in one page

- Every Organization admin gets one email when a Registered vault, a Key Vault connection or (PR 2) an Entra connection becomes Failing for a cause of its own, and one when it works again, if the first went. Never for Retrying, `secret_propagating`, or a client secret saved less than 12 minutes ago: those never set `failing_since`.
- A vault that fails only because its connection gets no token is never emailed while the connection is to blame, Retrying, or not yet checked since the vault's trouble began. The connection's email names its vaults and how many Rotation bindings they carry.
- After a Working again, the next Failing for the same object waits up to 24 hours. It is never lost.
- Failing: one sentence of cause, what it stops, the facts, "What to do" with the advice the page shows, one button. Working again: when the check passed, how long it had been failing, what was wrong, how it was fixed if known, and that a retried rotation writes a new value.
- Deliveries page: "Check failing", "Check recovered"; reason "Organization admin".

## 3. Triggers (vaults and Key Vault connections)

### 3.1 Where `failing_since` is written

Each path calls the §3.2 hook in the same transaction, after the write:

| Path | Object | Writes | Code |
|---|---|---|---|
| `keyvaults.record` (Test, `CheckVault`) | vault | `vaulthealth.Next` | `keyvaults/health.go` |
| `kvconn.record` (Test, `Check`) | connection | `vaulthealth.Next` | `kvconn/health.go` |
| `UpdateRegisteredVault` with `connection_changed` | vault | NULL (a test just passed with the new connection) | `keyvaults.Update` |
| `UpdateKeyVaultConnection` with a client secret | connection | NULL (Entra just issued a token) | `kvconn.Update` |
| `SwitchKeyVaultConnectionSecret` (self-rotation) | connection | NULL | `selfrotation/rotate.go:1355` |
| `DeleteRegisteredVault`, `DeleteKeyVaultConnection` | both | row gone | no email |

### 3.2 The rule, evaluated at every write of the object's health

Columns on both tables: `failing_notified_at` (a Failing email went and no Working again since), `recovered_notified_at` (when the last Working again went).

```
reportable := failing_since IS NOT NULL AND NOT suppressed(object)
quiet      := recovered_notified_at IS NOT NULL AND now - recovered_notified_at < QuietAfterRecovery

if reportable AND failing_notified_at IS NULL AND NOT quiet:
    record check_failing (LastRecoveredAt = recovered_notified_at); failing_notified_at = now
elif failing_since IS NULL AND failing_notified_at IS NOT NULL:
    record check_recovered (How = the path's reason); failing_notified_at = NULL; recovered_notified_at = now
else: nothing
```

- Once per state change: `failing_notified_at` guards Failing; Working again needs it. Hourly re-checks while Failing do nothing.
- A cause changing while Failing sends nothing, with one case that falls out of the rule: a vault folded under its dead connection (never emailed) that, once lifted, fails for a cause of its own (a recovered vault has lost its roles: `forbidden`) is reportable with `failing_notified_at` NULL and emails then. Its "Failing since" is the original `failing_since`, which is true.
- A vault emailed for its own cause whose connection then dies: its cause becomes `connection`, the connection emails, the vault stays notified; when the connection recovers and the vault passes, Working again; if it still fails for its own cause, nothing new.

**Suppressed, vault** (only when `vaulthealth.NoToken(problem)`):

- Key Vault connection: `k.last_check_problem IS NOT NULL` (Failing or Retrying, including `secret_propagating` and a just-saved refused secret) OR `k.client_secret_unreadable_at IS NOT NULL` OR **`k.last_checked_at < v.first_failure_at`** (not checked since the vault's trouble began: its check is queued by `keyvaults.record` and decides). The last clause makes the order irrelevant: a vault with a definite no-token cause is Failing seconds before its connection's queued check runs.
- Entra connection: `t.sync_failing_since IS NOT NULL` OR `t.last_sync_problem IS NOT NULL` (Retrying) OR `t.client_secret_unreadable_at IS NOT NULL` (PR 2's columns; until PR 2 ships, the v1 predicate: sync error newer than success, or unreadable).

Not suppressed: a vault whose connection was checked after the vault's first failure and passed (the vault refuses a token the connection gets). `kvconn.Lift` re-checks such vaults when the connection passes, so this is reached within seconds.

**Suppressed, Key Vault connection**: nothing (D6). The `expired` and `unreadable` precedence that `ListConnectionAttention` applies to the Overview does not apply to email.

One query per table, `IsVaultCheckSuppressed(vault_id)`; a test holds it to `ListConnectionAttention`'s vault arm (§8.6).

### 3.3 Unreadable client secret (D14)

Today `ListKeyVaultConnectionsDueCheck` skips a connection whose secret is unreadable (`key_vault_connections.sql:174`), so it is never Failing and its vaults' `client_secret_unreadable` is folded under it: no email anywhere. Change: drop the skip. `kvconn.check` already answers `client_secret_unreadable` without a network call when `OpenCredentials` fails, `OfConnection` classes it Definite, so the next check makes it Failing and emails. `kvconn/reseal.go`'s `markUnreadable` (worker start) queues `CheckConnectionArgs` so that's within a minute, not six hours. When the secret decrypts again (`ClearUnreadable` inside `check`) or is re-entered, the check passes: Working again.

Can the email be sent? The Mail connection's client secret is sealed with the same master key. With the wrong key, `Deliverer` gets `secretbox.ErrOpen`, which is `mail.Permanent`: the delivery is recorded failed with that reason, at once, on the Deliveries page. It is sent only when the Mail connection still decrypts (its secret was re-entered under the new key, or the keyring kept the old version). That is the smallest right answer: the event and the failed delivery are the record, and the worker already warns at startup.

### 3.4 Quiet period (D5): the cases

- **Worst case per object**: Failing, Working again, then nothing for 24 h however it flaps; then at most one more pair. Two emails a day per object.
- **Many objects flapping** (one flaky network behind ten vaults): ten pairs a day to every admin, each about a real outage of ten minutes or more. The Overview shows the same ten. No cross-object cap in v1; grouping vault emails recorded in the same minute (D4's follow-up) is the fix if it happens.
- **Working again minutes after Failing**: only through Test, a lift, a saved secret or a rotation that queues a check (scheduled re-checks are hourly). It's right: it closes the loop, costs one email, and the pair is then quiet for a day.
- **What a held-back email says**: `failing_since` is reset on every recovery, so "Failing since 11:00" is the current failure's start, true. The lede adds "Lookout last told you it was working again at 25 Nov 2026, 10:40 UTC." (`LastRecoveredAt`, set only when the email was held back: `failing_since < recovered_notified_at + QuietAfterRecovery`). An object that fails and recovers inside the quiet period sends neither email: a flap nobody was told about; the Overview showed it.

### 3.5 Where the code lives

- `vaulthealth`: `QuietAfterRecovery`, and `Decide(prev, next, now) action`, pure, table-tested.
- `keyvaults.(*Service).notifyHealth` and `kvconn.NotifyHealth`: read the locked row and the suppression query, `Decide`, build the data, `recorder.Record` in `tx`, update the two columns. Called from the five paths in §3.1; `selfrotation` calls `kvconn.NotifyHealth` after `kvconn.Lift` with how = rotated. Both services gain a `*notify.Recorder` (nil where tests don't care, as `jobs` is).
- `How`: "" for a check; "An Organization admin saved a new client secret."; "Lookout rotated its client secret."; "An Organization admin changed its connection to the Key Vault connection X." / "…to the Entra connection of Contoso."

## 4. The emails

### 4.1 Recipients, footer

`Event{Kind, OrganizationAdmins: true, Data}` as `KindConnectionRotationFailed`. Reason "because you're an Organization admin of Contoso"; links Manage your notifications · Open Lookout. No group, no stop link, no extra addresses, no opt-out: as the connection emails today.

### 4.2 Content

**Subject**: `Failing: the Registered vault Payments prod` · `Failing: the Key Vault connection Vault writer` · `Failing: the Entra connection of Contoso` · `Working again: …`. The object is named as `ConnectionData.Connection` names connections today.

**Preheader**, verdict first, then the object, then one sentence (consistency rule 4):

| Email | Preheader |
|---|---|
| Failing vault | Fix it: rotations into it fail · Payments prod · Lookout can't reach it: check DNS and the private endpoint, or the vault was deleted. 3 Rotation bindings write to it. |
| Failing Key Vault connection | Fix it: its 3 vaults are out of reach · Vault writer · Entra refuses its client secret, so Lookout gets no Key Vault token with it. 7 Rotation bindings write to its vaults. |
| Failing Entra connection | Fix it: sync and rotations in the tenant stop · Contoso · Entra refuses its client secret. 12 Rotation bindings write to its vaults. |
| Working again | Rotations resume · Payments prod · Lookout's check passed at 16 Nov 2026, 09:40 UTC, after about an hour of failing. |

**Eyebrow**: pill danger "Failing" / success "Healthy" (the web's health pill), context "Registered vault · Payments prod", "Key Vault connection · Vault writer", "Entra connection · Contoso".

**Title**: "The Registered vault Payments prod is failing" / "… works again".

**Lede, Failing**: the cause sentence; what it stops ("Rotations into it fail until it's fixed." / "Its 3 Registered vaults are out of reach, so rotations into them fail until it's fixed." / Entra: "Lookout can't sync the Entra tenant or rotate any client secret in it, and its 2 Registered vaults are out of reach, until it's fixed."); "Lookout checks again every hour, and emails you once it works again." (Entra: "syncs again every minute"); and, when held back, "Lookout last told you it was working again at …".

Cause sentences, present tense, from the Overview's (`OrgHomePage.tsx:149`):

| Vault `problem` | Sentence |
|---|---|
| `unreachable` | Lookout can't reach it: check DNS and the private endpoint, or the vault was deleted. |
| `firewall` | Its firewall blocks Lookout. |
| `forbidden` | Lookout's connection lacks permissions on this vault. |
| `wrong_tenant` | It isn't in its connection's Entra tenant. |
| `connection`, `client_secret_unreadable` (not suppressed) | Lookout's connection gets no Key Vault token. |
| `not_allowed` | Lookout no longer allows its vault URI. |
| other | Lookout's checks of it are failing. |

| Connection `problem` | Key Vault connection | Entra connection |
|---|---|---|
| `invalid_secret` | Entra refuses its client secret, so Lookout gets no Key Vault token with it. | Entra refuses its client secret. |
| `secret_expired` | Its client secret has expired, so Lookout gets no Key Vault token with it. | Its client secret has expired. |
| `client_secret_unreadable` | Lookout can't decrypt its client secret. | same |
| `tenant_not_found` | Entra doesn't know its tenant ID. | same |
| `app_not_found` | Entra has no app registration with its client ID in its tenant. | same |
| `consent_missing` | Entra gives it no Key Vault token. | It hasn't been granted the Microsoft Graph permissions Lookout needs. |
| `unreachable` | Lookout can't reach Entra to get a Key Vault token with it. | Lookout can't reach Entra or Microsoft Graph. |
| other (`failed`, `stopped`) | It gets no Key Vault token. | Its syncs keep failing. |

Working again uses the past tense ("Lookout couldn't reach it.", "Entra was refusing its client secret."), stored at record time as `Summary`.

**Definition table**, Failing vault: Vault · Vault URI (mono) · Connection · Rotation bindings ("3 · next rotation due 17 Nov 2026, 02:00 UTC"; left out at 0) · Failing since. Failing Key Vault connection: Connection · Client ID (mono) · Registered vaults (up to 5 names, then "and N more") · Rotation bindings (across its vaults, unregistered ones on it included) · Failing since. Entra: Entra tenant · Client ID · Registered vaults · Rotation bindings (of app registrations in the tenant) · Failing since. Working again: Vault or Connection · (Vault URI, Connection) · Failing from · Working since.

The count is one `count(*)`; the next rotation is `min(end_at - threshold)` over the bindings' current client secrets, the expression `ListDueHeadsUps` uses (`lifecycle.sql:25`). The first cut in §9 if awkward.

**Callout**, Failing: danger, "What to do", the admin-facing advice the page shows (`AdviceForAdmin…`, `ConnectionProblem.KeyVaultAdvice`/`Advice`, `NotAllowedAdvice`).

**Lede, Working again**: "Lookout's check passed at 16 Nov 2026, 09:40 UTC. The vault had been failing for about an hour, since 16 Nov 2026, 08:40 UTC: Lookout couldn't reach it. [How.]" then its own paragraph: "If a rotation into it failed meanwhile, Lookout retries it on its own. That writes a new value, so anything that reads the Key Vault secret only when it starts may need a restart." (connection: "If rotations into its vaults failed meanwhile, Lookout retries them on its own. Each writes a new value, so …"; Entra: "Lookout syncs the tenant again and retries any rotation that failed meanwhile. Each …"). `elapsed`: minutes under 50, "about an hour" / "about N hours" under 36 h, else days.

**Button**: "Open the vault's page" → `/o/{slug}/key-vaults/{id}`; "Open the connection's settings" → `/o/{slug}/key-vaults/connections#{id}`; "Open the Entra tenants page" → `/o/{slug}/entra-tenants`.

**Plain text**: the same, in the same order.

### 4.3 Data

```go
type CheckData struct { OrganizationName, Kind, Label, Name, Object, Noun ("The vault"|"The connection"),
    VaultURI, Connection, ClientID, Problem, Summary, Verdict, Open, URL string }
type CheckFailingData struct { CheckData; Stops, Again, Advice string; FailingSince time.Time;
    LastRecoveredAt *time.Time; Vaults string; VaultCount, Bindings int; NextRotationAt *time.Time }
type CheckRecoveredData struct { CheckData; FailingSince, RecoveredAt time.Time; How, Resume string }
```

Sentences are built in Go at record time (one `summaries` table per object kind in `vaulthealth`), so the templates stay dumb and the goldens show the words. Funcs added: `sentence`, `elapsed`. Templates `check_failing.*`, `check_recovered.*`.

## 5. Entra connections (PR 2, D11)

### 5.1 What "failing" means

Every sync (every `sync_interval_seconds`, default 60) ends in `RecordSyncSucceeded` or `RecordSyncFailed` (`entra/sync.go:245`), which keeps only advice text. The same rule as vaults', with the same constants, needs a problem code and the two health timestamps:

| Sync error | `last_sync_problem` | Class | Failing |
|---|---|---|---|
| `invalid_secret` | same | Refused | at once, unless saved < 12 min ago (#258: decides nothing) |
| `secret_expired`, `tenant_not_found`, `app_not_found` | same | Definite | at once |
| `consent_missing` (what `sync` returns when `WriteModeInsufficient`) | same | Definite | at once; this is also the Overview's `write_insufficient` |
| `secretbox.ErrOpen` (unreadable) | `client_secret_unreadable` | Definite | at once (the reseal queues nothing: the next sync is a minute away) |
| `secret_propagating` | same | Passes | never |
| `unreachable`, 5xx, 429 throttling (`ProblemFailed`), `errStopped`, `ErrDeltaExpired`, anything else | `unreachable` / `failed` / `stopped` | MayPass | 10 minutes after the first failed sync in a row, however many failed between (about ten syncs) |

`vaulthealth.OfSync(err) Outcome` classifies (reusing `OfConnection` and `azure.ProblemOf`); `RecordSyncFailed`/`RecordSyncSucceeded` take the `Next` state. A full nightly sync that fails once (throttled) is Retrying; a tenant that can't sync for ten minutes is Failing. Test connection records nothing today and keeps not recording (a sync is a minute away).

### 5.2 Columns, migration `00051_entra_connection_health.sql`

`entra_tenants`: `last_sync_problem text`, `first_sync_failure_at`, `sync_failing_since`, `failing_notified_at`, `recovered_notified_at`. No backfill: a tenant failing at upgrade is Failing at its next failed sync (definite) or ten minutes later (may-pass), and emails once (D7). `EntraTenant` on the API gains `health` and `failingSince` as vaults have, so the Entra tenants page can show the same pill (small; optional).

### 5.3 Working again, and the vaults under it

A sync that passes clears the state: Working again if notified, within a minute of the fix. `How`: "An Organization admin saved a new client secret." when `client_secret_set_at` is newer than `sync_failing_since`; "Lookout rotated its client secret." when a self-rotation switched since; else "".

Vaults reached with it that are Failing for `connection`/`client_secret_unreadable` were folded (§3.2). On recovery, `AfterSync` (`worker.go:206`, the syncer's `OnSynced`) queues their checks (`ListVaultsFailingForEntraConnection`, the Entra twin of `ListVaultsFailingForConnection`, then `vaulthealth.QueueVaults`), so each is re-checked within seconds: it passes (no email: never notified), or fails for a cause of its own, and that vault's Failing email follows within the minute. Without this they wait up to an hour. Cost: one query and one hook, S.

### 5.4 Email

As §4.2's Entra column: subject `Failing: the Entra connection of Contoso`, eyebrow "Entra connection · Contoso", rows Entra tenant · Client ID · Registered vaults · Rotation bindings · Failing since, advice from `ConnectionProblem.Advice()` (the Graph wording the tenant page shows), button to the Entra tenants page.

### 5.5 Overview and the Mail connection

- D12: `ListConnectionAttention`'s `sync_failed` arm uses `sync_failing_since IS NOT NULL` (and keeps `write_insufficient` and `client_secret_unreadable` as they are), so the callout and the email agree. The `at` becomes `sync_failing_since`.
- The Mail connection has no check and no sync: a send fails on the Deliveries page, and `client_secret_unreadable_at` is listed on the Overview. It can't email about itself. Nothing in this issue; if wanted, a follow-up marks it failing after N consecutive permanent send failures and lists that on the Overview and in the digest.

## 6. Self-rotation failed: subject and preheader (PR 3, D13)

Today `connection_rotation_failed.subject.tmpl` is `Rotation failed: {{.Connection}}`, the prefix a binding's `Rotation failed: Payroll API → payroll-client-secret` uses, and its preheader restates the lede. Proposed:

- Subject: `Self-rotation failed: the Key Vault connection Vault writer` (glossary: **Self-rotation**).
- Preheader: `Fix before 2 Dec 2026, when the connection stops working · Key Vault connection Vault writer · Lookout couldn't rotate its client secret and still uses the one it has.`; without `CurrentExpiresAt`: `Fix it; Lookout keeps trying · …`.
- Title stays "Self-rotation of the Key Vault connection Vault writer is failing"; body unchanged (the consistency proposal's "What to do" callout is its slice 5, not this one).

Tests that match the subject: `httpapi/keyvaultselfrotation_test.go`, `selfrotation_warnings_test.go`, `selfrotation_test.go` (wording only); goldens `connection_rotation_failed*`; `labels.ts` "Connection rotation failed" stays.

## 7. Against the email consistency proposal (not approved yet)

Followed where cheap: preheader = verdict (under 25 characters) · object · one sentence (rule 4); title a sentence with the subject's facts (rule 1); pill words and tones from the app (rule 2); one "What to do" callout in the pill's tone (rule 3); no unconditional "Nothing to do" (round 3). Not depended on: its text-part eyebrow line (slice 3) is not drawn here; if it ships first, these kinds get it for free from the layout.

Conflicts: (1) it keeps `Rotation failed: the Mail connection` ("Fine; shape matches rotation_failed"), D13 changes it; (2) its rule 3 wants a deadline in a Needs attention lede: a failing vault has none, so the lede says what stops instead; (3) its verdict for `connection_rotation_failed` is "Fix before <date>" alone; this adds "when the connection stops working" to say what the date means.

## 8. Tests (no sleeps, parallel-safe)

1. `vaulthealth.Decide`: every combination of failing/notified/recovered/suppressed/quiet; quiet delays, never drops (5 h ago → nothing; 25 h ago → Failing with `LastRecoveredAt`).
2. Once per transition (`httpapi/vaulthealth_test.go` style, fake Key Vault, River test client): unreachable: nothing after one check, `check_failing` after the second 10 min later, nothing after the third; a pass records `check_recovered` with the right times; a pass with nothing notified records nothing; a definite failure at once; data matches a golden.
3. Never for Retrying, propagating, just-saved (#258's tests extended).
4. Cascade, both orders: (a) connection `invalid_secret` with two vaults checked first: vaults record nothing, the connection's queued check records one email naming both; (b) connection Failing first: vaults after it record nothing; (c) connection passes but a lifted vault still gets no token: that vault records; (d) connection recovers by `kvconn.Update`: one Working again with `How`, no vault event; (e) a lifted vault then `forbidden`: one vault Failing.
5. Expired and unreadable (D6, D14): expired → Expired then Failing then Working again; unreadable → check runs, records Failing, delivery fails permanently with the decrypt reason; re-entered → Working again.
6. Suppression parity with `ListConnectionAttention`'s vault arm.
7. Human paths: connection change → Working again with the connection `How`; self-rotation switch → "Lookout rotated…"; delete → nothing.
8. Upgrade: a failing row with `failing_notified_at` NULL → one Failing at the next check.
9. Flapping: fail/recover/fail within 24 h → one pair, then the third sends after 24 h at an hourly re-check with `LastRecoveredAt`.
10. Rendering: samples for each variant (vault unreachable, forbidden held back, connection with vaults and with none, Entra, Working again ×3 with and without `How`), goldens, `TestSamplesCoverEveryKind`, the design checks, an XSS sample.
11. Web: `labels.ts` both kinds (the exhaustive record type fails otherwise).
12. PR 2: `OfSync` table over every `ConnectionProblem` plus stopped/delta-expired; ten failed syncs a minute apart → Failing at the tenth, Retrying before; one throttled sync → Retrying only; just-saved refused → nothing; propagating → nothing; sync passes → Working again within a minute and its folded vaults are queued; a queued vault then `forbidden` → its email; Overview row follows `sync_failing_since` (D12); migration up/down/up.
13. PR 3: subject goldens and the three `httpapi` tests.

## 9. Slices and size

| PR | Content | Size |
|---|---|---|
| 1 `feat(vaults): email admins when a vault or Key Vault connection starts failing or recovers` | Kinds, data, templates, samples, goldens, `labels.ts`, OpenAPI enum; migration `00050` (`failing_notified_at`, `recovered_notified_at` on both tables); `Decide`, `notifyHealth`/`NotifyHealth`, the five call sites, suppression and bindings queries, recorder wiring; unreadable connections checked (D14); docs (key-vault.md, GLOSSARY Health check, vault-health.md As built, email.md §3.6/§3.7) | **M** |
| 2 `feat(entra): email admins when an Entra connection starts failing or recovers` | Migration `00051`, `OfSync`, sync recording, `AfterSync` lift, Entra variant of the templates and samples, Overview arm (D12), `health` on `EntraTenant` (optional), docs | **M** |
| 3 `fix(notify): give Self-rotation failed its own subject and preheader` | Two template lines, goldens, three test strings, email.md | **S** |

Order 1, 2, 3; 3 is independent and can go first. Cuts, in order: the next rotation due (keep the count); the vault names in connection emails (keep the count); `health` on the Entra API; the `How` line.

## 10. Risks

- The `last_checked_at < first_failure_at` clause carries D2; test 4 must cover both orders with the River test client.
- Four SQL paths reset `failing_since` outside `vaulthealth.Next`; each needs the hook or a Working again is missed.
- D14 makes an unreadable connection's check run hourly for as long as the key is wrong; it costs no network call. Its email usually fails to send: by design, recorded.
- PR 2 adds a code column to `entra_tenants` and touches `RecordSyncFailed`, which every sync calls; `OfSync` must never fail a sync (classify, don't error). A sync that fails for one app registration (not the connection) is "failed", may-pass; ten minutes of that would email "Its syncs keep failing", which is true.
- Entra sync and a vault check in the same minute as the Entra secret dies could email the vault once before the sync records; rare.

## As built

Slice 1. It differs from the sections above in these ways:

- **Copy** (§4.2, as the owner asked when approving it): no sentence of the email's body calls the vault or connection "it" before naming it, so the causes are "Lookout can't reach the vault: …" and "Entra refuses the connection's client secret, so …"; "until this is fixed"; "Lookout keeps checking, and emails you once the vault works again", with no interval; and "Lookout last reported the vault working again at …", as whoever reads it may not have been told.
- **Every sentence is true of every cause.** With no Rotation binding, rotations "would fail"; for a problem that Lookout can't tell the cause of (`failed`), they "may fail", and Working again's verdict is "Checks pass again" rather than "Rotations resume". A connection that reaches no vault says so, and one that reaches unregistered vaults says that rotations into those fail too. A vault whose problem is `connection` says "Lookout can't sign in to the vault with its connection", as either Entra gives no token or the vault refuses it. Working again's cause is a sentence of its own rather than after a colon, as a vault can have been failing for another before the last, and it's the last that's named; and what happens to rotations that failed meanwhile is left out when there are no Rotation bindings.
- **What to do is worded for the email** (§4.2), not the page's advice, which says "save it here", "then try again" and "Test the vault again".
- **A vault that gets no token never sends an email** (§3.2, D2, D3, which folded such a vault under its connection while that was to blame, Retrying or not yet checked). A Key Vault token is the connection's, for its tenant and Key Vault, not a vault's, so getting none is the connection's problem whatever its own checks find, and its email, not the vault's. Only a vault's own problems send one: it's unreachable, its firewall blocks Lookout, the connection lacks permissions on it, it's in another tenant, its URI isn't allowed, it refuses the token that it's given, or anything else that a check that got a token finds. `last_test_no_token` tells a token refused by the vault (its own) from none given (its connection's), as both are stored as `connection`. Earlier versions treated none given, while the connection worked, as the vault's own after a day; outages and failed syncs made that wait start again, so it was never sent, and one cause of the whole connection (Key Vault's consent missing in its tenant) would have emailed every vault.

  | The vault's check finds | It's emailed |
  |---|---|
  | no token from Entra, or a client secret that doesn't decrypt | never; the connection's email covers it |
  | the vault refusing the token it's given | as its own problem, which may pass |
  | anything else | as its own problem |

  Health on the pages and the attention list are as vault-health.md has them.
- **Only a token says something new of a vault's health** (§3.2, which kept `failing_since` whatever came next), so what's emailed is true:

  | The last check got no token, and this one finds | The vault is |
  |---|---|
  | no token again | failing since it was: nothing has reached it since |
  | a problem of its own, or the vault refusing the token, when it was failing, or had first failed, on its own before it got none (`failing_own`) | as it was: failing since then, or Retrying from that first failure, as #252 has it |
  | a problem of its own that may pass, or the vault refusing the token, otherwise | a first failure (Retrying), as if it had worked |
  | a problem of its own that a person has to fix, otherwise | failing since now |

  Without the last two rows, one blip met as the vaults were lifted counted as failing since the connection died, and was emailed with that cause and since then. `failing_own` is what keeps #252's "a vault failing for its own reason is still failing, since then, while it gets no token" right, for a problem that may pass as for one that a person has to fix. A check that gets no token for a reason that may pass (Entra not answering for a moment) goes on from a first failure of the vault's own, so a vault whose own problem lasts while Entra comes and goes is failing 10 minutes after it was first found, and emailed, as without the connection's; one that a person has to fix (an expired client secret) is the connection's, and a blip of the vault's after it is a first failure again. It's failing since that first failure of its own, the earliest that Lookout knows it didn't work, not since the check that got no token, which says nothing of the vault. What that costs: a blip of the vault's own, then Entra not answering for 10 minutes or more, for an outage of any length, then another blip of the vault's on the first check that gets a token, make it failing on its own, since the first blip, and emailed, as two blips 10 minutes or more apart with no pass between always have (vault-health.md §4); the vault isn't checked in between with a token, so Lookout can't tell. If the second blip passes, Working again follows within the hour: so an email pair can come of blips at both ends of an outage.
- **For slice 2 (#263): an Entra connection's health must include getting a Key Vault token, when Registered vaults are reached with it.** A vault reached with an Entra connection that Entra gives no Key Vault token for sends nothing, as above, so until then that's on the Overview only (as a failing vault, or a failing sync). Slice 2 checks a Key Vault token as part of the Entra connection's health when it has vaults, and its Failing email names them.
- **A rotation that's due already** is "a rotation is due now", rather than one that's next due in the past.
- **Working again needs a check that passed** (§3.2), not `failing_since` being NULL: a connection whose client secret comes to be propagating, and a vault refused a token just after one was saved, stop counting as failing without working. `notified_failing_since` keeps since when the Failing email said, which those clear, for the Working again that follows, and says, while it's set, that the last email was that it's failing (§3.2's `failing_notified_at` isn't kept: it would say nothing more).
- **The unreadable client secret's check isn't queued by the reseal** (§3.3): the query of what's due has it due once the mark is newer than its last check, so the scheduler, which looks every minute, queues it. It's the same minute, with nothing to lose if the worker stops, and covers one that was marked before the upgrade. After that it's due every hour, as any that's failing, and calls nothing.
- **A check locks its Organization first**, for key share, as a rotation does: the event refers to it, and an Organization admin's Test or change locks it, then the vault or connection, so the two would deadlock.
- **An older worker or api beside this one** may store a pass that sends nothing. This one's next check sends Working again, says it has worked since then, and leaves out how and why, which it can't know.
- **A check that can't record its email isn't recorded either**, and is made again when it's due.
- **The Organization digest doesn't count these events** in "Since the last digest" (vault-health.md §6 said it would): it counts kinds it knows, which are about app registrations. What's failing is in the Admin version's Needs attention already.
- **`TestHealthEmailsAgreeWithTheOverview`** is the parity test (§8.6): a vault is emailed about only for what the Overview lists as the vault's, or, for a vault that refuses the token its connection got before that came to fail, as the connection's.
- **An older worker or api beside this one** leaves `last_test_no_token` and `failing_own` as they were after its test of a vault: they're read as what they say until this one's next check, and a vault that got no token before they were kept is taken to have got none from Entra.

## As built: slice 2 (#263)

Slice 2, Entra connections (§5). It differs from §5, and adds to it, in these ways:

- **An Entra connection's health has three parts, and one email.** Its syncs (§5.1); its permissions, as the syncs that check them find them; and, as the owner required once #255 was built, its Key Vault token, while vaults are reached with it: a vault never emails for getting none, as a token is the connection's, so it's the connection's health, and its email. The syncs' and the token's are each kept as a Key Vault connection's is (`vaulthealth.Next`), in columns of their own on `entra_tenants` (migration `00051`): `last_sync_problem`, `first_sync_failure_at`, `sync_failing_since`, and `key_vault_checked_at`, `key_vault_problem`, `key_vault_first_failure_at`, `key_vault_failing_since`; the permissions' is `write_insufficient_since`. The connection is failing while any part is; the email names the part failing since the earliest, its syncs, then its permissions, if they're since the same time (`vaulthealth.Entra.At`).

  | What's found | Part | Failing | Working again |
  |---|---|---|---|
  | Entra refuses or has expired its client secret, no such tenant or app registration, Graph refusing it its reads (`consent_missing`), a client secret Lookout can't decrypt | syncs | at the first sync that finds it | at a sync that passes |
  | Entra or Graph unreachable, throttled, a sync that ran out of time or failed for anything else | syncs | once at least 3 syncs in a row have failed, and 10 minutes or more have gone from the first to the latest, with none passing between, however far apart they ran (`vaulthealth.NextOfSync`, `sync_failures`) | at a sync that passes |
  | a sync stopped as the worker stops (a deploy), or by Write mode Insufficient | syncs | never: it counts no failure; until the syncs are failing it starts the run again (`sync_failures` 0, `first_sync_failure_at` cleared), and once they are it leaves them failing | |
  | a client secret saved less than 12 minutes ago, refused; one a self-rotation switched to, propagating | syncs | never | |
  | Write mode Insufficient: neither `Application.Read.All` nor `Application.ReadWrite.All` granted | permissions | at the first check of its permissions that finds it, which a full sync, and every few minutes a delta sync, makes; it stops each sync that makes it, and once a full sync is due every sync does; those syncs neither fail nor clear its syncs' part | at the next check that doesn't find it |
  | Entra gives no Key Vault token (Azure Key Vault's enterprise application not enabled: `consent_missing`), or refuses the client secret for it | Key Vault token | as a Key Vault connection's check, while vaults are reached with it | at a check that passes, or once no vault is reached with it |

  And for any part: Working again needs every part to work, a sync and a check of its permissions since its client secret was last saved, and, while vaults are reached with it, a check of its Key Vault token after the Failing email was recorded and after the save.
- **Write mode Insufficient is the permissions part, not a failing sync.** A review found that only the syncs that check its permissions stop for it (`errWriteInsufficient`): Graph lists every app registration to a connection granted `Application.ReadWrite.OwnedBy` alone, so the delta syncs between pass, and when it was stored as the syncs' health it emailed Failing and Working again every day and made `sync_failed` come and go on the Overview. Now such a sync leaves the syncs' health as it was (`keep_health`), and the check of its permissions stores `write_insufficient_since`; the Overview lists `write_insufficient`, steadily, since then. A second review found that a full sync always checks them, and so stops, so `last_full_sync_at` never moves, a full sync is always due once the nightly one is, and every sync stops within a day. The email says so: "The connection hasn’t been granted Application.Read.All or Application.ReadWrite.All, which Lookout needs to sync the tenant", and that Lookout stops every sync that checks its permissions, as every sync does once a full sync is due. We chose not to count those syncs as failing too: it's one cause, the permissions part's, one email and one row on the Overview, whose sentence now says Lookout can't sync it; the Entra tenants page still shows each sync's error. Write mode Read-only, which an Organization admin chose, can sync and never rotate, and sends nothing. The fake Graph now lists app registrations under Insufficient, as real Graph does, and refuses only the reads of the connection's permissions.
- **A saved client secret clears what was known, which isn't that it works** (second and third reviews). Saving one clears the syncs' health, `write_insufficient_since` and the Key Vault token's, and the token's check is due at once, before the next sync: so a save that fixed nothing sent Working again, "An Organization admin saved a new client secret", and the next sync's Failing was held back for a day. Now no part counts as working until it was checked since the save: a sync's outcome must have been stored with the new client secret (a problem, or `last_sync_succeeded_at` since `client_secret_set_at`: not `last_sync_finished_at`, which a sync stopped by a deploy, or one with the old client secret that finished after the save, also sets), and its permissions been checked (`write_mode_checked_at`, which the save clears), as its Key Vault token must have been.
- **A deploy, and a downtime, decide nothing** (second, third and fourth reviews). A sync stopped as the worker stops (its context cancelled, not run out of time) records no error and no finished time, and leaves the syncs' health as it was, as a check of permissions that finds Write mode Insufficient does, but for the run, which both start again: until the syncs are failing (`sync_failing_since` unset), `sync_failures` goes back to 0 and `first_sync_failure_at` is cleared, so the next failure is the first of a new run; once they're failing, the count goes back to 0 and since when they failed stays. So 2 failed syncs, a deploy and 1 more are no outage; a throttled sync, a deploy that stops a sync in flight, 15 minutes down and 3 throttled syncs a minute apart are none either (the fifth review found the downtime counted towards the 10 minutes), though a downtime that stopped no sync, a deploy between syncs or a hard kill, records nothing and counts, as a backed-up queue does; and an outage that a deploy, or days of Insufficient, comes in the middle of is failing once 3 syncs after it have failed over 10 minutes or more. One that runs out of time is a failure that may pass, and counts; it and its email are recorded though its context has ended, within a minute, as the Organization's row may be locked. And what may pass needs at least 3 syncs in a row to have failed (`sync_failures`), besides 10 minutes from the first to the latest: so a throttled sync, a deploy and another throttled sync aren't an outage, however long the deploy, and syncs that keep failing are one however slowly they run, as when the queue is backed up. (The second review's rule, that a sync starting long after the last finished started a new run, let a 9-minute deploy through and hid a 6-hour outage of syncs 12 minutes apart; it's gone.) A worker restarted gracefully more often than every 10 minutes, each restart stopping a sync in flight, as a liveness-probe restart loop during an Entra outage would, sends nothing and the Overview lists nothing (the sixth review; we accepted it as the price of not counting downtime): the Entra tenants page shows when the tenant last synced, and nothing of the stops, and `lookout_entra_sync_lag_seconds` grows, as `lookout_entra_syncs_total` with the outcome `stopped` does. That's the worker's problem, not the connection's, which nothing says is failing. (Superseded in part by D4 of [graceful-shutdown.md](graceful-shutdown.md), #325: a stopped sync used to record that it was stopped before it finished, and a finished time, so that its Entra tenant wasn't due again at once. Now it records neither, the tenant stays due, and the next worker syncs it as it starts. The run still starts again.)
- **The Key Vault token's check** is the worker's, on the vault-check queue (`CheckEntraConnectionArgs`, `kvconn.CheckEntra`), on the same schedule as a Key Vault connection's: every 6 hours, 10 minutes after a first failure that may pass, hourly while failing. It's asked for at once by a vault reached with the connection that comes to get no token (as a Key Vault connection's is), and by a sync that passes after one that didn't, or while the connection is emailed as failing and its token wasn't checked since; and it's due at once once a client secret is saved, found unreadable, or the Failing email is recorded. It's made only while vaults are reached with the connection, Registered or by unregistered-vault Rotation bindings. A sync never waits for it.
- **Working again needs a check of its Key Vault token after the Failing email was recorded** (`failing_notified_at`), while vaults are reached with it, or after a client secret was saved. Without it, the simulation found a Working again sent on a token last got before the outage; and a review found one sent on a check made after the connection became failing but before its Failing email, held back for the quiet period, went. #283's Key Vault connection and vault don't have this: their Working again is the check that has just passed. A check's time is when it's recorded, after Entra answered, so one that was asked as the email was recorded counts only if it was recorded after it, which it is, as both lock the Entra tenant. `notified_problem` keeps what the Failing email was about, as `sync:<problem>`, `permissions:<problem>` or `key_vault:<problem>`, and Working again names that: what admins were told was wrong, not what was last found, which they weren't told of.
- **Once no vault is reached with it**, its Key Vault token is no part of its health: what its checks found is forgotten at its next check (within the hour), which then isn't made again, and it's no longer listed on the Overview, at once. If its token was what it was failing for, the email says so rather than that it works again: its subject is "No longer needs a Key Vault token: the Entra connection of Contoso", its title "The Entra connection of Contoso no longer needs a Key Vault token", its pill a neutral "No vaults", its table row "Found no vault" with when that was found, and its lede "Lookout found no vault reached with the connection at …, so its Key Vault token no longer counts." (`NoVaults`, still a `check_recovered` event): whenever the email was about its token and no vault is reached with it, though a sync forgot its token's health first. A review found such a connection failing for ever, listed with no vault, and its token checked every hour.
- **What a sync writes.** A sync stores its syncs' health in the statement that records it already: one that passes clears it in `RecordSyncSucceeded`, so a sync that passes after one that passed writes nothing more than before. One that fails works it out from what was read as the sync started, and stores it only if the connection is still the one it used, no other sync finished meanwhile, and it wasn't stopped by a check of its permissions; it reads the database's clock once more. Whether an email may be due is worked out from what those statements return; only then does a transaction of its own, after the sync's, lock the Organization for key share and then the Entra tenant (§3's order), decide again from what's stored and record it. One that can't be recorded is logged, never fails or holds up the sync, and is recorded within the hour from what's stored: by the next sync that fails, or, if it works again, the next that passes, or by the next check of its Key Vault token. A Failing email held back for the 24 hours is sent by the first failed sync, or check of its permissions, after them; one about its Key Vault token, by its hourly check.
- **The vaults under it** (§5.3): a check of its Key Vault token that passes, which a sync that passes after one that didn't asks for, queues checks of its vaults failing for want of a token (`entra.Lift`, `ListVaultsFailingForEntraConnection`), so one still failing for a reason of its own emails within the minute. A sync doesn't queue them itself: the check of its token comes first, and the one that passes queues them.
- **The Overview and the digest** (D12): `sync_failed` is listed while `sync_failing_since` is set, since then; `write_insufficient` while the last check of its permissions found it, since the first that did; a connection whose syncs work but that gets no Key Vault token is `check_failing` for the connection ("No Key Vault token" in the digest), while vaults are reached with it, unless its syncs are failing, its Write mode is Insufficient, or its client secret is unreadable or has expired, which say it already: one row per connection. A vault that gets no token isn't listed while any of those is. The Overview's sentence for Insufficient says that the connection hasn't been granted `Application.Read.All` or `Application.ReadWrite.All`, so Lookout can't sync it. An Entra tenant whose last sync had failed as Lookout is upgraded isn't listed until its syncs fail again: at the next for what a person has to fix, and, for what may pass, once 3 syncs in a row have failed and 10 minutes have gone from the first to the latest (no backfill, D7).
- **Copy.** The causes are `vaulthealth.CauseOfEntra`'s: the syncs' name what Entra or Graph does ("Entra refuses the connection’s client secret."); the Key Vault token's are the Key Vault connection's sentences, with advice for an Entra connection (`vaulthealth.EntraAdvice`), which says to press Test vault only when it reaches a Registered vault, and otherwise that Lookout checks again on its own. What it stops is true of the cause (`vaulthealth.EffectOnEntra`): only a connection that gets no token at all stops syncs, rotations and its vaults; Graph refusing its reads, or Entra not answering, stop syncs, and rotations "may fail"; Insufficient stops the syncs that check its permissions; no Key Vault token puts its vaults out of reach and adds "Lookout still syncs the tenant." when its syncs work. No sentence gives a sync interval. The email's button opens the Entra tenants page, or, for its Key Vault token, the Key Vaults page, where its vaults show why (the Entra tenants page doesn't show the token). "How" is only "An Organization admin saved a new client secret.": a self-rotation of an Entra connection needs it to work.
- **An older worker or api beside this one**: an older worker's syncs store none of this, so a failure it records makes nothing failing, and one it passes leaves the health as it was until this worker's next sync, a minute later; it can't run the new check, which the scheduler queues again. An older api's saved client secret leaves the sync's health as it was until the next sync, which decides from the new client secret's save time; its Test connection stores the Write mode without `write_insufficient_since`, which this worker's next check of the permissions sets.
