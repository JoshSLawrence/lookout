# Graceful shutdown: stop the worker and the API without cutting off a sync or a rotation (#325)

**Status: accepted on 2026-11-28, with every recommendation: D1, a 60 s drain and 30 s to tidy up, as constants; D2, a rotation in its propagation wait gives up at once and runs again; D3, no drain command; D4, a stopped sync shows nothing and its Entra tenant stays due; D5, the API drains for 35 s, with `stop_grace_period: 45s`; D6, a Key Vault write cut off by a stop leaves the client secret in Entra.** Slices 1 to 5 are built (§7). Code references are as of `af55cbcc`; paths are under `server/`.

## 1. Summary

**The main finding.** The worker doesn't drain today. `client.Start(ctx)` gets the signal context (`cmd/lookout/main.go:358`), and River, with no `SoftStopTimeout`, treats a cancelled start context as a hard stop: every running job's context is cancelled the moment SIGTERM arrives. The 20 seconds of `shutdownTimeout` are only for cancelled jobs to tidy up. So every upgrade cuts off every running job, however short.

**Recommendation.**

1. **Drain for 60 seconds, then cancel, then allow 30 seconds to tidy up.** Set River's `SoftStopTimeout` (in v0.51.2, which Lookout already uses): on SIGTERM the worker takes no new jobs and lets running ones finish. After 60 s it cancels what's left. Compose gives the worker `stop_grace_period: 120s`.
2. **A rotation in its propagation wait gives up at once**, as it does today: it removes the client secret it created and runs again on the new worker. The value is only in memory (ADR-0002), so the alternative is a grace period of up to 35 minutes.
3. **A stop is never recorded as a failure.** A sync that's cancelled leaves its Entra tenant due, with no error shown, so the new worker syncs it within seconds. A rotation or self-rotation that's cancelled ends its lease and runs again, with no failure counted.
4. **A stop never cancels a Key Vault write**, because the write and its record fit in the 60 seconds. If one is cancelled anyway, Lookout leaves the client secret in Entra rather than remove it.
5. **No drain command, no resumable jobs.** After 1 to 4, an upgrade at any moment costs at most one propagation wait. Neither is worth its cost (§3).

### Decisions for the owner

| # | Decision | Recommendation | Trade-off |
|---|---|---|---|
| D1 | Drain and tidy-up times | **60 s and 30 s, constants** | 60 s covers a delta sync, an email, a health check and a rotation's write. A setting helps only a deployment whose full sync often takes minutes, and it must be kept in step with `stop_grace_period` by hand |
| D2 | A rotation in its propagation wait when the worker stops | **Give up at once and run again** | The rotation is delayed by one wait (12 minutes by default) and Entra's audit log shows a client secret created and removed. Waiting it out needs a grace period of up to 35 minutes on every upgrade. Writing early breaks what the wait is for |
| D3 | A drain command (`lookout drain`) | **Don't build it** | It would save the delay in D2 and nothing else. It needs a "draining" flag the schedulers obey, which must expire by itself or a failed upgrade leaves the deployment idle. Slice 6 if wanted |
| D4 | What a stopped sync shows | **Nothing**: the status stays as it was and the Entra tenant stays due | The alternative, "Stopped for a restart", is honest but is gone within seconds, and needs a new state in the API and UI |
| D5 | The API's drain | **35 s**, with `stop_grace_period: 45s` | Longer than `writeTimeout` (30 s), so every request in flight, Test the connection included, finishes. Today Compose kills the API after its default 10 s |
| D6 | A cancelled Key Vault write while stopping | **Leave the client secret in Entra** | It may stay unused until it expires, tracked as superseded. Removing it, as today, risks removing one that Key Vault holds (§5) |

## 2. What happens today on SIGTERM

**The API** (`serve`, `main.go:384`): stops accepting, and waits up to 20 s for requests in flight. `writeTimeout` is 30 s, so a slow request can outlast the drain. `compose.yaml` sets no `stop_grace_period` for `api`, so Docker kills it after 10 s. The Helm chart sets no `terminationGracePeriodSeconds` for either, so Kubernetes allows 30 s.

**The worker** (`runWorker`, `main.go:358-372`):

1. SIGTERM cancels the context. River cancels every job's context at once.
2. `serve` shuts down the ops server first, so `/readyz` and `/metrics` are gone while jobs tidy up.
3. `client.Stop` then waits up to 20 s for the jobs to return. Compose kills the worker at 30 s.

What each job does when its context is cancelled, and when the process is killed outright (SIGKILL, out of memory, power). A killed job stays `running` in River until the rescuer takes it: after 5 minutes, or the job's own timeout if that's longer (`worker.RescueStuckJobsAfter`).

| Job | Usual time | Longest | Cancelled | Killed |
|---|---|---|---|---|
| Entra sync (`sync_entra_tenant`) | Delta or list: seconds. Full, large tenant: minutes | 30 min | Nothing is written: the mirror and the delta link change in one transaction at the end (`entra/sync.go:521`). It records "The sync was stopped before it finished…" as the sync's error, without changing the connection's health or sending email (`sync.go:330-353`), and stamps the sync finished. The next sync is due a full sync interval later | The job is unique per Entra tenant, so nothing syncs it until River rescues the job: **32 min** |
| Rotation (`rotate_binding`) | Seconds, plus the propagation wait: 12 min by default, up to 30 | 35 min | By phase, below | The lease blocks the binding until it expires: **34 min** at the default wait, 70 at the longest (`LeaseTimeout`). Then recovered, below |
| Self-rotation (`selfrotation.CheckWorker`) | Seconds, plus up to 2 min checking Entra accepts the new client secret | 6 min | While it checks: removes the new client secret and **records a failure** (`selfrotation/rotate.go:1121-1138`) | The next look finishes it, or finds what it created, after the lease: 10 min |
| Cleanup, re-read | Seconds | 2 min | Stops part way; what it did counts; River runs it again | Runs again after rescue; idempotent |
| Notification delivery | Under a second per email | 1 min | The send in flight is recorded as a failed attempt and tried again. If the mail server had accepted it, the recipient gets it twice | The delivery stays claimed, becomes Unknown after 15 min and is **never sent again** (`notify/deliver.go:417`) |
| Health checks | Seconds | 1 min | Not a failure; still due (`worker/vaultchecks.go:136`) | Due again after rescue, 5 min |
| Schedulers, digests, scheduled events, purges, heartbeat | Milliseconds | 1 min | The transaction rolls back; each runs again when the worker starts (`RunOnStart`) | The same |

The usual times are read from the code and its timeouts, not measured. `lookout_entra_sync_duration_seconds` has a deployment's real sync times.

**A cancelled rotation, by phase** (`bindings/rotate.go:265`):

| Phase | Cancelled today | Left behind |
|---|---|---|
| Reading the vault's connection, the first tag check, or recording the attempt (`:375-417`) | **Recorded as a failed rotation** (`fail`, `failCheck`): no check for a stop | Nothing in Entra. One failure counted; the binding is Failing, with an email, if it was the fifth in a row, or the first with the current client secret expiring within 3 days |
| Creating the client secret (`AddPassword`, `:419`) | Recorded as a failed rotation. If Graph may have created it, Lookout looks for it for up to a minute, longer than the 20 s it has | Possibly an orphaned client secret, which the next rotation or the sweep finds by the attempt's name |
| The propagation wait, and the tag check after it (`:468-530`) | Interrupted: removes the client secret, ends the lease, and the job runs again 15 s later. No failure, nobody told. This is the path the tests cover (`TestWorkerShutdownDuringTheWait`) | Nothing |
| The Key Vault write (`SetSecret`, `:531`) | Key Vault didn't answer, so Lookout reads the tags up to 5 times. Found: recorded as rotated. Not found: **removes the client secret and records a failure**. Can't read: leaves it pending | See §5 |
| Recording the outcome | Runs on its own context for up to a minute | Nothing |

So today's problems are four: every job is cancelled at once; a sync that's stopped shows an error for a sync interval (the 110 seconds in the issue: 60 s interval, plus the restart, plus the 10 s scheduler); some rotation phases and the self-rotation count a stop as a failure; and the API is killed before its own drain ends.

## 3. Options

| Option | Verdict |
|---|---|
| **A longer grace period alone** | No. With no soft stop, jobs are cancelled at once however long the grace period is |
| **River's soft stop, then hard stop** (`SoftStopTimeout`) | **Yes.** One config field. Producers stop fetching, running jobs finish, and after the timeout River cancels the rest with a cause (`ErrStop`) that tells a stop from a timeout. A worker that returns `context.Canceled` then has its job made available again without using an attempt |
| **Refuse new long jobs once a stop begins** | Comes with the soft stop: nothing is fetched after SIGTERM. A rotation that hasn't created its client secret yet should also stop there (slice 3) |
| **Cancel at safe points** | **Yes, for rotations.** A stop signal ends the propagation wait at once, instead of holding the worker for the whole drain. The safe points exist already: before the client secret is created, and during the wait |
| **Checkpointed or resumable jobs** | No. A sync holds what it read in memory and writes once; resuming means storing pages and owners part way, for a job that takes seconds and restarts for free. A rotation can't resume its wait: the value is in memory only (ADR-0002) |
| **A drain long enough for everything** (35 min) | No. Every upgrade, and every `docker compose down`, could take 35 minutes |
| **A pre-upgrade drain command or endpoint** | Not now (D3). River's `QueuePause` is stored in the database and outlives the upgrade, so a failed upgrade leaves queues paused; a flag of Lookout's own would need an expiry. The gain is one propagation wait |
| **Readiness during the drain** | Yes, small. `/readyz` answers 503 "stopping" from SIGTERM, `/healthz` stays 200, and the ops server stays up until the jobs have stopped, so the drain can be watched and scraped. Compose doesn't use either; Kubernetes stops routing to an API that isn't ready |
| **A maintenance banner** | No. The API is back within seconds, and nothing is lost that a person must act on |

## 4. Recommendation

**The worker, on SIGTERM:**

1. `/readyz` answers 503. River fetches no more jobs. Rotations are told to stop: one in its propagation wait gives up now (removes its client secret, ends its lease, runs again in 15 s); one that hasn't created its client secret ends its lease and runs again.
2. For up to **60 s**, everything else runs on: syncs, deliveries, cleanups, checks, and a rotation that's past its wait.
3. At 60 s River cancels what's left. Each job has **30 s** to tidy up. Nothing records a failure for it.
4. The ops server shuts down, and the process exits 0. Past 90 s it gives up on the jobs left and logs which, and exits within 102 s in all: 5 s to list them, 5 s for the ops server's requests, and 2 s for database connections still in use (`workerStopTimeout`).

**Time budget per job:**

| Job | In the drain | If still running at 60 s |
|---|---|---|
| Delta or list sync | Finishes | n/a |
| Full sync of a large tenant | May not finish | Cancelled. No error shown, the Entra tenant stays due, and the new worker syncs it within 10 s of starting |
| Rotation, in the wait | Gives up at once, within 15 s (`interruptTimeout`) | n/a |
| Rotation, past the wait: tag check, write, record | Finishes: two Key Vault calls of at most 20 s each (`azure.RequestTimeout`), and one transaction | Cancelled only if Key Vault hangs. The client secret is left pending (§5) |
| Self-rotation | Usually finishes; the check of the new client secret can take 2 min | Removes the new client secret, ends its lease, no failure |
| Delivery, cleanup, re-read, health check | Finishes | Runs again; a cleanup or re-read is idempotent, and an email may arrive twice |

**Grace periods:**

| Service | In the code | `stop_grace_period` (Compose) and `terminationGracePeriodSeconds` (Helm) |
|---|---|---|
| `worker` | 60 s drain + 30 s tidy-up, then up to 12 s to list the jobs left, finish the ops server's requests and close the database pool: 102 s | **120 s** |
| `api` | 5 s taking requests with `/readyz` answering 503, then a 35 s drain (longer than `writeTimeout`), then up to 2 s to close the database pool: 42 s | **45 s** |

A test fails if either file allows less than the code needs, as `TestServicesHaveThePropagationWait` does for the wait.

**The self-hosting guide** gains a short "Stopping and restarting" section, and Upgrading links to it:

- It's safe to stop or upgrade Lookout at any time. The worker takes up to two minutes to stop; let it. Don't use `docker compose kill` or `docker kill`, and keep the grace periods if you write your own Compose file or manifests.
- What a stop costs: a rotation that was waiting to write to Key Vault starts again, so its app registration briefly gains and loses a client secret in Entra, and it finishes one propagation wait later. A full sync of a large tenant starts again.
- If the worker is killed instead (out of memory, a host that loses power), nothing is lost, but it's slow to notice: an Entra tenant may not sync for up to 32 minutes, a rotation resumes after 34 to 70 minutes, and an email that was being sent shows as Unknown and isn't sent again.

## 5. Can a rotation be left worse than "interrupted, recovered later"?

**Stopped before the write: no.** The value went nowhere and the client secret is removed. If it can't be removed it stays pending, and the next rotation that succeeds tracks it as superseded.

**Killed outright, at any point: no, but slowly.** Each case is found again once the lease expires:

- *Before the client secret is tracked:* the attempt was recorded before Graph was asked, so the next rotation or the orphan sweep finds it by name and handles it as the Organization's Orphan handling says.
- *In the wait:* the value is lost. The client secret stays in Entra, valid and known to nobody, until it expires; the next rotation that succeeds tracks it as superseded. Litter, not a hazard.
- *After the write, before it's recorded:* the Key Vault secret has the new value, which works. The next rotation reads the `lookout-key-id` tag, finds its own pending client secret there and records it as current (`findWritten`). Applications never notice; Lookout shows the old one as current until then.

**Cancelled during the write: one case is worse, and a stop makes it more likely.** When Key Vault doesn't answer, Lookout reads the tags up to 5 times, about 12 seconds. If the latest version still isn't its own, it removes the client secret from Entra. If Key Vault applied the write after those reads, the Key Vault secret holds a client secret that no longer exists, and the application fails until the next rotation writes another. That window exists today for any timeout; today's shutdown walks into it whenever SIGTERM lands during a write, and then has 20 s for a tail that can take over 3 minutes (`RotateTail`).

To close it:

1. The soft stop keeps a stop from cancelling a write at all: the write and its record fit in the drain.
2. If a write is cancelled by a stop anyway, don't remove: leave the client secret pending and end without a failure (D6). The next rotation that succeeds tracks it as superseded; one that runs once it's surely not being removed (`findWritten`, about 37 minutes at the default wait) records it as current, if Key Vault has it. That path is already built and tested (`interrupted_rotation_test.go`).

The same window for an ordinary Key Vault timeout, with no stop involved, is unchanged and out of scope here.

## 6. Tests

- **Rotation, each phase** (the existing harness and hooks in `httpapi/propagation_test.go`): stop it before the first tag check, as the client secret is created, in the wait, at the second tag check, during the write and after it. Each asserts: no failure counted, no Rotation failed event or audit entry, the lease ended, no client secret left in Entra except the pending one after a cut-off write, and that the next run finishes the rotation.
- **Self-rotation:** stopped while it checks the new client secret: removed, no failure counted.
- **Sync, with a real River client** (`worker` tests) and a short `SoftStopTimeout`: a sync that finishes inside the drain is recorded as a success; one held past it by the fake Graph is cancelled, leaves no sync error and its Entra tenant due, and a second client syncs it at once.
- **The process:** build `lookout`, run `worker` in fake mode against a test database, force a rotation, wait for `rotation_writes_at`, send SIGTERM. Assert it exits 0 inside its budget, the binding has no failure and no lease, and its job is due again. A second run, with a job that ignores cancellation, asserts the worker still exits inside 102 s. This is the only test of the wiring: signal, drain, cancel, exit. *As built* (`TestWorkerStopsOnSIGTERM`), the worker runs as `main` runs it (`start`), in the test's own process, which the test sends SIGTERM; it also checks `/readyz` and `/healthz` during the stop. The job that ignores cancellation is `worker`'s `TestStopNamesTheJobsItLeaves`.
- **The API:** a request in flight when SIGTERM arrives gets its answer; `/readyz` is 503 meanwhile.
- **The grace periods:** `compose.yaml` and the chart allow at least what the constants need.

## 7. Slices

| # | Slice | Size | Depends on | Status |
|---|---|---|---|---|
| 1 | Worker soft stop: `SoftStopTimeout` 60 s, 30 s tidy-up, wait for River before closing the ops server, `/readyz` 503 while stopping. API drain 35 s. Grace periods in `compose.yaml` and the chart, with the test that ties them to the constants. The self-hosting section | M | none | Built (#328) |
| 2 | A stopped sync isn't a failure: no error, the Entra tenant stays due, and `lookout_entra_syncs_total` counts it as `stopped` | S | none | Built (#328) |
| 3 | Rotations: a stop signal ends the propagation wait at once and stops a rotation that hasn't created its client secret; a stop in any phase is interrupted, never failed; a write cut off by a stop leaves the client secret pending. The per-phase tests | M | 1 | Built |
| 4 | Self-rotation: a stop removes the new client secret and ends the lease without a failure | S | none | Built |
| 5 | The process test: SIGTERM to a real `lookout worker` | S | 1, 3 | Built |
| 6 | *Optional (D3):* `lookout drain`, with a flag that expires by itself | M | 1 | Not built (D3) |

Slices 1 and 2 fix what the issue reports. Slice 3 closes §5.

## 8. Not sure of

- **Job times are estimates** from timeouts and code, not measurements. If full syncs in real deployments often run past a minute, 60 s is still right (they restart at no cost), but it's worth reading the duration histogram before choosing D1.
- **River's soft stop is new to this code.** It's read from the v0.51.2 source, not yet run here. Slice 1 should confirm that a job returning `context.Canceled` after the drain is made available again without using an attempt, since a sync has `MaxAttempts: 1`.
- **More than one worker replica.** The chart defaults to one. With several, a rolling update hands jobs to the other replicas during the drain, which is fine, but the "new worker syncs it within 10 s" claims assume the scheduler runs on start.
- **The web container** returns 502 for the few seconds the API restarts. That's unchanged, and outside this proposal.
