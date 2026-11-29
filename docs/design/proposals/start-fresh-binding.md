# A Rotation binding that starts with a new client secret

**Status: proposal, awaiting the owner's decisions (§13).** Spike for #298.

**Mockup:** [`start-fresh-binding/mock.html`](start-fresh-binding/mock.html). Open it in a browser. It follows the system theme, and has a Light and Dark control. It shows the Create form's new choice on the Team defaults form, the form on an app registration with no client secret, an existing Key Vault secret, the binding while its first client secret is on its way, a first rotation that Graph refused, and Activity.

Code references are `path:line` on the branch `feat/team-defaults-locks-vault` at `d5544275`, which holds the Create form this sits on (Team defaults slices 3 to 5, #336). A sentence marked *(inference)* is my reasoning, not something I read in the code.

## 1. Summary

**Recommended:**

1. **The Create form's "Client secret" becomes a choice of two**: an existing client secret, as today, or **a new client secret**. With a new one, Lookout creates a client secret, writes its value to the Key Vault secret and makes it the binding's current client secret. Nothing already on the app registration is touched.
2. **Lookout creates it as the binding's first rotation, in the worker**, not inside the Create request. The binding is saved with no current client secret and a rotation requested. Everything a rotation already does then applies unchanged: the overwrite-tag check, the propagation wait, the Key Vault write and its verification, removing the client secret if the write fails, and retries.
3. **Nothing new is needed in Entra or Key Vault.** Creating a binding already needs a write mode that lets Lookout create client secrets, because creating one rotates by default (ADR-0006).
4. **A failed rotation says what Microsoft Graph said, word for word**: its status, code and message, on the binding, in the audit entry and in the Rotation failed email. That is what the owner needs to capture the Azure AD B2C error, and it's worth having for every rotation.
5. **That last part can ship first, alone.** It's small, and it captures the B2C error with today's Create form too (§9).

The server change is small because the rotation already allows a binding with no current client secret (§2). Most of the work is the form and the words.

## 2. How it works today

| What | Today | Where |
|---|---|---|
| The Create form | A `Select` of the app registration's unmanaged client secrets, required: "Choose the client secret to start from." With none, the form can't be sent: "Every client secret already belongs to a Rotation binding." | `web/src/components/Bindings.tsx:1250`, `:1348`, `:1435` |
| The two ways to start | **Rotate** (the default): the selected client secret is recorded as current, and a rotation is queued in the same transaction; when it succeeds, the selected one is superseded. **Adopt** ("This vault already holds the current value"): the selected one is current as it is, and nothing is written | `bindings.Create`, `server/internal/bindings/bindings.go:745`, `:817`, `:859`; the checkbox, `Bindings.tsx:1602`; ADR-0006 |
| Before saving | The Account must manage the claiming Team; the app registration must be claimed, in Entra, not a connection's, and writable in its Entra tenant's write mode; the vault must be one the Team may use, and is pre-checked with a real call | `checkManageable`, `bindings.go:1189`; `precheck`, `bindings.go:1282` |
| A Key Vault secret that exists | Tagged as another app registration's: refused. Not tagged by Lookout: the person must confirm "Overwrite the existing Key Vault secret". Tagged as this app registration's: allowed | `checkOwner`, `bindings.go:1350`; the `Callout`, `Bindings.tsx:1620` |
| A rotation | Checks the tags, records the attempt, `addPassword`, records the client secret as pending, waits the propagation wait if it must, checks the tags again, `SetSecret`, then records it as current | `Rotator.Rotate`, `server/internal/bindings/rotate.go:287`; `:414`, `:453`, `:476`, `:565` |
| The propagation wait | Skipped if the Key Vault secret has no version, if the binding is Broken, or if the current client secret expires too soon. Otherwise 12 minutes, which a Team owner can skip with Write now | `mustWait`, `server/internal/bindings/propagation.go:231` |
| A Key Vault write that fails | The client secret just created is removed from Entra, and the whole rotation runs again later. The value is never kept (ADR-0002) | `rotate.go:570` |
| Retries | The job retries up to 5 times. After 5 failures in a row the binding is Failing, Rotation failed is emailed once, and the scheduler tries again hourly, or when someone presses Rotate now | `rotate.go:39`, `:76`; `ListBindingsDueForRotation`, `server/internal/db/queries/bindings.sql:453` |
| What a person sees of a failure | A sentence Lookout wrote. For a refusal Graph answered with a 4xx, only "Microsoft Graph didn't create the client secret. Lookout tries again; if it keeps failing, check Lookout's logs." Graph's own code and message are in the worker's log alone | `describeGraph`, `rotate.go:1364`; the log line, `rotate.go:1234` |

Three things follow.

- **"Rotate" already creates a brand-new client secret.** Starting fresh differs from it in one way only: no existing client secret is recorded, so none is superseded and cleaned up later.
- **The rotation already copes with a binding that has no current client secret.** Its queries `LEFT JOIN` the current one (`bindings.sql:240`, `:465`), `retireCurrent` does nothing without one (`rotate.go:1266`), the Rotated audit entry and email leave out what was superseded when nothing was (`rotate.go:1097`, `:1122`), and a binding with none can't be taken for Broken (`ListBrokenCandidates` joins the current one, `bindings.sql:647`). The web already shows "None · No current client secret" (`web/src/components/RotationBindings.tsx:713`). It happens today only for a moment, when a Broken binding is repaired.
- **GLOSSARY says a Rotation binding "always has one current client secret."** A binding that starts fresh has none until its first rotation succeeds. The glossary and ADR-0006 change (§11).

## 3. The form

The choice sits where the client secret is chosen today, at the top of the Team defaults form. Everything under it (the Key Vault with its "Team default" row and Lock, the Key Vault secret name, the four values with their sources, extra addresses and the Note) stays as #336 leaves it.

| Option | How it looks | For | Against |
|---|---|---|---|
| A. One more row in the `Select` | "A new client secret" under the unmanaged ones | The smallest change | The adopt checkbox, at the foot of the form, has to vanish when that row is chosen. A `Select` can't say what each choice does, and this choice has consequences |
| **B. Two radio rows** (recommended) | "An existing client secret", with the `Select` and the adopt checkbox inside it, and "A new client secret". The rows are the Key Vault picker's | Each row says what happens. The adopt checkbox moves beside the client secret it's about. One pattern for both choices in the dialog | The adopt checkbox moves, so people who know the form find it somewhere new |
| C. Three radio rows | "A new client secret", "Rotate an existing one", "Adopt an existing one", and one `Select` under the last two | The three ways to start are all named | A third row for what's a detail of the second. The `Select` belongs to two rows |

**Recommended: B** (mockup 1).

- **An existing client secret.** The `Select` of unmanaged client secrets, then the checkbox "This vault already holds its value". Help: "Lookout rotates at once: it creates a new client secret and writes it to the vault. The selected one is superseded: it stays valid until it expires, and Lookout then deletes it."
- **A new client secret.** Help: "Lookout creates a client secret and writes its value to the vault. The client secrets on the app registration now aren't changed, and stay unmanaged."

**Which is chosen to start.** "An existing client secret" when the app registration has an unmanaged one, as today: binding it is what makes the app registration Managed, and leaving it out makes it Partially managed. "A new client secret" when there is none, with the other row disabled and saying why: "This app registration has no unmanaged client secret." (mockup 2). That replaces today's warning, which stopped the form.

**"A new client secret" is always offered**, also when unmanaged client secrets exist. A second application that needs its own client secret in its own vault is one reason. The owner's B2C capture is another: it needs a new one on an app registration that already holds two.

**The submit button** says "Create and rotate" for an existing client secret, and "Create" when adopting or starting with a new one, where nothing is rotated: a Rotation replaces a current client secret (GLOSSARY), and there is none yet.

## 4. What Lookout creates, and when

| Option | How it works | For | Against |
|---|---|---|---|
| **A. As the first rotation** (recommended) | Create saves the binding with no current client secret and queues a rotation, in one transaction. The worker does the rest | No second code path that creates client secrets. Every guard a rotation has applies: the attempt recorded before Graph is asked, orphan handling, the tag checks, the wait, a write Key Vault didn't confirm, a worker that stops mid-way. ADR-0002 holds as written | Create answers before Entra has been asked. A refusal shows on the binding seconds later, not in the dialog |
| B. Inside the Create request | The API process calls `addPassword` and `SetSecret`, then saves the binding | A refusal shows in the dialog | A second, weaker copy of the rotation. The value would be held in the API process, which has never held one. A 12-minute wait can't fit in a request. A request cut off after `addPassword` leaves a client secret no binding knows of |
| C. Create the client secret in the request, write it in the worker | | | Not possible: the value may not go through the database or the job queue (ADR-0002) |

**Recommended: A.** What happens, in order:

1. **Create** checks what it checks today (§2), except that no client secret is selected. It saves the binding with a rotation requested, records `rotation_binding.created`, and queues the job. The dialog closes with a toast.
2. **The worker** takes the lease, runs the overwrite-tag check, records the attempt, and asks Graph for a client secret named as every rotation's is (`Lookout: <Key Vault secret name> <date>`), with the binding's effective Lifetime.
3. It records the client secret as pending, **before the value goes anywhere**.
4. It waits, or doesn't (§6), checks the tags again, and writes the value to the Key Vault secret with the `lookout-app-id`, `lookout-tenant-id` and `lookout-key-id` tags.
5. It records the client secret as the binding's current one, mirrors it, records `rotation_binding.rotated`, and emits Rotated. The vault and name are now verified, as after any first write.

From then on it's a binding like any other. Lookout never shows the value, and never stores it.

## 5. A Key Vault secret that already exists

The same rules as today. Nothing here is new, and it's the same code: the pre-check when the binding is created, and the tag check before each write.

| The Key Vault secret | When creating | At the first write |
|---|---|---|
| Doesn't exist | Allowed | Written at once (§6) |
| Latest version tagged as **this** app registration's | Allowed, no question. It's what an earlier binding of this app registration left | Waits, then overwrites |
| Latest version tagged as **another** app registration's, or with a tag that isn't an application ID | Refused, 409 `key_vault_secret_in_use` | Refused if it became so since: the binding is Failing at once |
| Exists, **not tagged** by Lookout | 409 `key_vault_secret_exists` until the person ticks "Overwrite the existing Key Vault secret" (mockup 3) | Waits, then overwrites |
| Deleted and not purged | The pre-check can't see it. The binding is saved, and its first rotation fails with a `lastError` that says to recover or purge it, as today | |

- **"This vault already holds its value" isn't offered with a new client secret.** There's no value yet for the vault to hold. In option B it's inside the other row, so it can't be ticked.
- **The overwrite `Callout`'s words change with the choice.** Today: "Every rotation will overwrite it with this app registration's new client secret, so whatever reads it now will get that instead." With a new client secret, add when: "Lookout overwrites it once the new client secret is ready, about 12 minutes after creating it."

## 6. Does the first write wait?

A rotation waits 12 minutes between creating a client secret and writing it, so Entra accepts it everywhere by the time an application reads it (#228, ADR-0002). It doesn't wait while the Key Vault secret has no version, "as nothing can be reading it" (ADR-0006).

**Recommended: the same rule, with no exception for a first write.**

- **A new Key Vault secret** (the usual case for a new app registration): written at once. The binding has its first client secret seconds after Create.
- **A Key Vault secret that has a version**: the write waits. Something may be reading it. Whatever that reads now keeps its value for 12 more minutes, and then gets one Entra accepts everywhere. A Team owner or Organization admin can press Write now, as for any rotation.

`mustWait` already answers this way for a binding with no current client secret (`propagation.go:231`). The other choice, never waiting on a first write, would publish a value Entra may still refuse to whatever reads that Key Vault secret now, which is the bug #228 fixed.

## 7. Failure and retry

All of it is what a rotation does today. What's different is only what state the binding is left in: it has no current client secret, so nothing works until a rotation succeeds.

| What fails | What Lookout does | What's left |
|---|---|---|
| Create's own checks, or the vault pre-check | Refuses. Nothing is saved, and nothing is created in Entra | Nothing |
| Graph refuses `addPassword` (write mode, a policy, a cap on client secrets) | Records the failure with Graph's words (§9). Tries again | The binding, with no client secret. Nothing in Entra or the vault |
| Graph's answer is lost | Looks for the client secret by the name and expiry it recorded, and removes it, or reports it under Report only (Orphan handling) | As above |
| The tag check refuses the write | Removes the client secret it just created. The binding is Failing at once | The binding. The Key Vault secret as it was |
| Key Vault refuses the write, or can't be reached | **Removes the client secret it just created**, and tries the whole rotation again later. The value isn't kept (ADR-0002) | The binding. Nothing in Entra |
| Key Vault doesn't say whether it wrote | Reads the tags, never a value. Its key ID there: it's current. Surely not there: removed. Can't tell: left pending for the next rotation, which sorts it out | As a rotation leaves it |
| The worker stops during the wait | Removes the client secret, and the next worker starts again | The binding |
| Someone deletes the binding while it runs | Removes the client secret it created | Nothing |

- **Retries.** The job retries up to 5 times, over a few minutes *(inference: River's default backoff)*. Then the binding is Failing, Rotation failed goes once to its Recipients and every Organization admin, and the scheduler tries hourly. Rotate now tries at once. No new rule.
- **A binding that never gets its first client secret stays**, Failing, until someone fixes the cause or deletes the binding. Lookout doesn't delete it: the binding is where the error is shown, and what the person set up. Deleting it leaves nothing behind in Entra or the vault.
- **Its page says where it stands** (mockup 5). Above the last error: "This Rotation binding has no client secret yet. Nothing is in the vault from it." Under it, the two ways out: Rotate now, once the cause is fixed, or Delete the binding.

## 8. What the person sees

| When | Where | What |
|---|---|---|
| On Create | A toast | "Created billing-api-client-secret. Lookout is creating its first client secret; its page says when the value is in the vault." |
| Until it's written | The Rotation bindings table | The binding's row with the Rotating `Pill`, as for any rotation, and "None yet · Its first client secret is on its way" where the expiry goes (mockup 4) |
| | The binding's page | The progress line every rotation has: "Started at 10:14. Creating the new client secret.", then "Created the new client secret at 10:14. Writes it to Key Vault at about 10:26, once Entra has had time to accept it everywhere.", with Write now beside it |
| Once written | Both | Active, with the new client secret as current and its expiry. The page updates itself |
| If it fails | Both | "Last rotation failed: …" with the cause, and Graph's words where Graph refused (§9). Failing after five |

The dialog doesn't stay open while Lookout works. A dialog asks for input and closes (direction.md, Principles 3), and the wait can be 12 minutes.

## 9. Graph's exact error, and the B2C capture

**The need.** Azure AD B2C list sync slice 3 (#299) turns a rotation that fails because an app registration is at its cap of two client secrets into a clear message. The code Graph answers with isn't documented (`docs/design/proposals/b2c-sync.md` §6.3), so the owner has to capture it from a real B2C tenant.

**Today it's hidden.** `graphError` reads the status, code and message of Graph's answer (`server/internal/azure/graphclient.go:451`). `describeGraph` then drops them for a general sentence (`rotate.go:1364`). They reach only the worker's log.

**Recommended, for every rotation, not only a first one:**

1. **The binding's last error ends with what Graph said.** After Lookout's own sentence: `Graph said: 400 <code>: <message>`. Graph's words are shown as plain text, never as markup, on one line: control and bidirectional characters become spaces. They're cut to a fixed length, and withheld if they may echo the request's token (`tokenerr.SafeMessage`).
   - **An `addPassword` answer's message is withheld more often**, as a success holds the new client secret's value, which Lookout never sent and so can't look for. It's kept only from an error shaped like Graph's own, whose `innerError` has a request ID as a UUID: a proxy that inspects TLS, or one that prevents data loss, may quote Graph's answer as an error of its own. And it's withheld if the answer names `secretText` anywhere, or a word of the message is shaped like a value: 8 characters or more with one of `~+=%&<>\|^$#*{}` (every value Entra makes has a `~`); 20 or more mixing capitals, small letters and digits; or 32 or more of letters and digits alone, in any case. A UUID as Graph writes it, with hyphens, is none of these.
   - **What's withheld says so**: `Graph said: 400 <code>, with a message that Lookout withheld as it may hold a token or a client secret.` An answer with no code or message says that instead: `Graph said: 502, with no error code or message.`
   - Lookout's own words are cut to fit the last error's length, never Graph's.
2. **The audit entry holds it in fields**: `rotation_binding.rotation_failed`, `rotation_binding.rotation_refused` and `connection.rotation_failed` gain `graphStatus`, `graphCode`, `graphMessage` and `graphMessageWithheld`, and `graphRequestId`, `graphClientRequestId` and `graphDate` from the answer's `innerError`, or its headers, which Lookout didn't read before. A support case with Microsoft needs the request ID.
3. **The Rotation failed email carries the same last error**, as it does today.
4. **Who sees it**: who sees a binding's last error today. That's the claiming Team's members and Organization admins. Anyone else already gets "Its Team members and Organization admins can see why." (`bindings.go:289`).

Once slice 3 of #299 recognises the cap, its clear message replaces Lookout's sentence, and "Graph said" stays after it.

**How the owner captures it:**

1. In the B2C tenant, pick an app registration that holds two client secrets, claimed by a Team.
2. Create a Rotation binding on it with **A new client secret**, on a Key Vault secret name that doesn't exist.
3. Open the binding's page. Within seconds it says "Last rotation failed: Microsoft Graph didn't create the client secret. Graph said: …" (mockup 5).
4. Copy that line. The audit log's entry has the same in fields, with the request ID.
5. Delete the binding. Nothing was created in Entra or written to the vault.

**It doesn't have to wait for the new choice.** With today's form, selecting either of the two client secrets and pressing "Create and rotate" makes the same `addPassword` call, and it fails the same way. So slice 1 (§12) alone is enough to capture the error. Before it, nothing had Graph's message for an `addPassword` failure: the worker's log line "a rotation failed" ended with `Microsoft Graph answered <status> <code>`, as Lookout dropped every write's message. With slice 1, the log has the message too, as the last error keeps it.

## 10. Audit, email and permissions

**Audit**, all in the Rotation group, in the app registration's and the Team's Activity (mockup 6):

| Entry | Change |
|---|---|
| `rotation_binding.created` | Gains `startedFrom`: `new` or `existing`. With `new` there's no `clientSecretKeyId`, and `adopted` is false. Reads "Bound billing-api to the Key Vault secret billing-api-client-secret, starting with a new client secret" |
| `rotation_binding.rotated` | As today. It already leaves out `supersededKeyId` when nothing was superseded. Gains `first: true`, so it reads "Created billing-api's first client secret for billing-api-client-secret and wrote it to Key Vault" |
| `rotation_binding.rotation_failed` | Gains Graph's fields (§9) |

**Email.** No new kind.

- **Rotated** (Routine updates) goes to the binding's Recipients when the first client secret is written. Its template already copes with nothing superseded; the builder checks that it doesn't say "replaced".
- **Rotation failed** (Needs attention) goes once when the binding becomes Failing, with the last error.
- Heads-up, Deletion warning and Deleted follow later, as for any binding.

**Permissions.** Nothing new.

- **In Lookout**: Team owners of the claiming Team, and Organization admins, as for any binding.
- **In Entra**: the Entra connection must be able to create client secrets on the app registration: Tenant-wide, or Owned-only with Lookout one of its Entra owners. Create already refuses otherwise, with 409 and what to do (`WriteModeAdvice`, `rotate.go:1351`), because creating a binding has always rotated by default. Only adopting never needed it.
- **In Key Vault**: what a rotation needs today.

## 11. API, data and the words

**API.** `CreateRotationBindingRequest` (`openapi.yaml:10804`):

- New `startFrom`: `existing` (the default) or `new`.
- `clientSecretId` is no longer always required: it's required with `existing`.
- With `new`, sending `clientSecretId`, or `adoptCurrentValue: true`, answers 400 `invalid_start`. A client that forgets `clientSecretId` gets 400, as today, and never a client secret it didn't ask for.
- Every other answer is as today.

**Data.** No migration. A binding that awaits its first client secret is one with no current client secret that isn't Broken; the web can tell from `currentClientSecret` and `brokenAt`.

**Glossary drafts:**

> **Rotation binding**:
> … It outlives every client secret it manages and has one current client secret, from its first rotation on: one created with a new client secret has none until Lookout has written the first. Each rotation replaces that current client secret with a new one.

> **Failing binding**:
> … Its current client secret still works, if it has one, and Lookout keeps trying; it's active again once a rotation succeeds.

**ADR-0006** gets an amendment: "A binding can also start with no client secret of the app registration's: its first rotation creates one. Creating a binding still rotates unless the person opts out."

## 12. Slices

| # | Slice | Size | Touches |
|---|---|---|---|
| 1 | **A failed rotation says what Graph said.** `graphError` reads `innerError`; `describeGraph` ends with Graph's status, code and message; the audit fields; the Activity label. Tests with the fake Graph answering a 400 | S | `azure/graphclient.go`, `bindings/rotate.go`, `audit`, `web/src/labels.ts`, `openapi.yaml` |
| 2 | **Create with a new client secret, server.** `startFrom`, Create without a client secret, the audit details, `first` on Rotated, the Rotated email's words, the glossary and ADR-0006. Tests: a new Key Vault secret is written at once; an existing one waits; an untagged one needs `overwriteExisting`; a failed write removes the client secret and leaves the binding with none; a refusal leaves nothing in Entra | M | `bindings/bindings.go`, `httpapi`, `openapi.yaml`, `notify`, `GLOSSARY.md`, `docs/adr/0006` |
| 3 | **The form and the binding's states, web.** The two rows, what's chosen to start, the button and toast, "None yet", the page's line for a binding with no client secret, the overwrite `Callout`'s words, the component gallery if a component changes. e2e: create with a new client secret on an app registration that has none, and on one that has some; a refused first rotation shows Graph's words | M | `web/src/components/Bindings.tsx`, `RotationBindings.tsx`, `pages/org/BindingPage.tsx`, `labels.ts`, `web/e2e/bindings.spec.ts` |

Order: 1, 2, 3. Slice 1 stands alone and unblocks the B2C capture (§9). Slices 2 and 3 build on `feat/team-defaults-locks-vault` once it's merged.

## 13. Decisions for the owner

| # | Decision | Recommended | Other options |
|---|---|---|---|
| D1 | How the form offers it | **Two radio rows**, with the `Select` and the adopt checkbox inside "An existing client secret" (§3, B) | One more row in the `Select`; three radio rows |
| D2 | What's chosen to start | **An existing client secret when there's an unmanaged one; a new one when there's none** | Always a new one |
| D3 | Offered when unmanaged client secrets exist | **Yes, always** | Only when there are none |
| D4 | When Lookout creates it | **As the binding's first rotation, in the worker** (§4, A) | Inside the Create request |
| D5 | Does the first write wait | **The rule every rotation has**: at once into a Key Vault secret with no version, 12 minutes into one that has one, with Write now (§6) | Never wait on a first write |
| D6 | An existing Key Vault secret | **Today's rules, unchanged** (§5) | Refuse a new client secret into any Key Vault secret Lookout didn't write |
| D7 | A first rotation that keeps failing | **The binding stays, Failing, and is retried**, until someone fixes it or deletes it (§7) | Lookout deletes the binding after it becomes Failing |
| D8 | Graph's exact words | **In the last error, wherever it's shown, and in the audit entry, for every rotation** (§9) | On the page and in the audit log only; the email keeps Lookout's sentence |
| D9 | Ship slice 1 first, to capture the B2C error with today's form | **Yes** | Wait for slices 2 and 3 |

**Accepted with D8:** a message Lookout keeps can hold a bare URL, such as `https://aka.ms/…`, and mail clients show a bare URL in an email's text as a link. Only something in the path to Graph could put one there, and the same could already write the rest of the message, so it's accepted. In an `addPassword` answer, a URL with a query string is withheld, by the rules above; in other answers it's kept.

## 14. Unsure of

- **Whether `addPassword` works at all with an app-only token in a B2C tenant.** Microsoft's B2C list neither includes nor excludes it (`b2c-sync.md` §11, item 4). If it doesn't, the capture shows that instead, which is as useful.
- **How long five retries take.** I read `MaxAttempts: 5` but not a retry policy, so I take it to be River's default backoff, a few minutes in all.
- **Many bindings on one app registration.** Today an app registration can have at most as many bindings as it has client secrets. With a new client secret each, there's no such bound, and each binding adds a client secret that's replaced at every rotation. A Team owner can already add client secrets by forcing rotations, so it's no new power, but Entra limits how many credentials an app registration holds. I've added no cap.
- **Graph's message in an email to an Extra address.** It describes the app registration that mailbox already hears about, and it's plain text. D8's other option keeps it out of email if the owner would rather.
- **The fake Graph in e2e.** Slice 3's last test needs it to refuse `addPassword` with a chosen code. I didn't check whether it can today.
