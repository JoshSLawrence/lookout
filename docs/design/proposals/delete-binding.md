# Delete a single Rotation binding

**Status: approved, with D1 to D9 as recommended, and built in one slice (§11).** Spike for #377. As built, the binding's queued rotation and cleanup jobs are also cancelled when it's deleted; the binding's API answer counts what an interrupted rotation left pending (`interruptedClientSecrets`), for the dialog's row of them; the delete answers 200 with what it left in Entra (`leftInEntra`, `exempt`), which the toast says, so it agrees with the audit entry; and the action shows to whoever may manage the bindings (`canManageBindings`), even where the other actions are hidden, such as a Paused binding or a Read-only Entra tenant (D7).

**Mockup:** [`delete-binding/mock.html`](delete-binding/mock.html). Open it in a browser. It follows the system theme, and has a Light and Dark control. It shows the action in the binding page's header, the confirm dialog, three of the dialog's other states, and the app registration afterwards.

Code references are `path:line` on `main` at `b5c087a0`. A sentence marked *(inference)* is my reasoning, not something I read in the code.

## 1. Summary

**Recommended:**

1. **"Delete Rotation binding…" is the last action in the binding page's header group**, a red ghost button, confirmed in a dialog. No name is typed.
2. **Deleting changes nothing in Entra or Key Vault**, as releasing doesn't. The binding's current client secret, its superseded ones, and any that an interrupted rotation left pending all stay in Entra and become unmanaged. The Key Vault secret keeps its value.
3. **No exemption is restored, and none is ended.** The app registration's own exemption, if it has one, covers the client secrets the binding leaves, at once.
4. **A rotation or cleanup in progress refuses the delete**, as it refuses a release: 409 `rotation_in_progress`, nothing changed. That includes a rotation that's waiting to write. A rotation that's only queued or due doesn't.
5. **Who:** Team owners of the claiming Team and Organization admins, as for editing. Unlike editing, it works in every state: Paused, Broken, Failing, and when Lookout can no longer write to the app registration.
6. **One audit entry, no email.** `rotation_binding.deleted` names the binding, links its app registration and its Registered vault, and lists each client secret it left.
7. **One M slice.**

The server part is small: it's `releaseBindings` for one binding (§2). Most of the design is the words, because what a delete leaves behind depends on the binding's state.

## 2. How it works today

| What | Today | Where |
|---|---|---|
| The only way a binding goes | Releasing its app registration, or deleting its Team, which releases every claim. `releaseBindings` locks the app registration's bindings, refuses if any holds an unexpired lease, then deletes them all | `server/internal/claims/bindings.go:42`; `release`, `server/internal/claims/claims.go:705` |
| What goes with a binding | By foreign key: the client secrets it tracks as current and superseded, those a rotation left pending, and its Note | `server/internal/db/migrations/00015_rotation_bindings.sql:89`, `:106`, `:135` |
| What doesn't | The record of each `addPassword` attempt, which belongs to the app registration. A client secret whose attempt never resolved is still found by the orphan sweep after the binding is gone | `00028_orphaned_client_secrets.sql:27`; `SweepOrphans`, `server/internal/bindings/orphans.go:57` |
| Entra and Key Vault | Untouched: "the client secrets the bindings managed become unmanaged, and stay valid until they expire" | `claims/bindings.go:40` |
| Exemptions on release | Every one on the app registration ends, its own and its client secrets', and the audit entry keeps their reasons | `exemptions.EndAll`, `server/internal/exemptions/exemptions.go:380` |
| Audit on release | One `app_registration.released` entry, with `bindingsDeleted` (ID, vault URI, Key Vault secret name) and `exemptionsEnded` | `claims.go:722` |
| Email on release | None | no release kind in `server/internal/notify/notify.go:59` on |

**How a binding's client secrets are tracked.**

| Kind | Where | What cleanup does |
|---|---|---|
| **Current** | `binding_client_secrets`, role `current`. At most one. None before a first rotation succeeds (#298), and gone from Entra while the binding is Broken | Never touched |
| **Superseded** | `binding_client_secrets`, role `superseded`. Stays valid until it expires | Deleted from Entra when it expires, or when someone forces it. Then no longer tracked, audited, and Deleted is emitted (`Cleanup`, `server/internal/bindings/cleanup.go:90`) |
| **Pending** | `rotation_pending_client_secrets`: one a rotation created and hasn't recorded as current. Normally there only while a rotation runs. One left by an interrupted rotation is sorted out by the next rotation | Never touched (`cleanup.go:84`) |
| **Orphaned** | Not the binding's. `client_secret_attempts` and `orphaned_client_secrets` are the app registration's, and the sweep deletes or reports each by the Organization's Orphan handling | Not cleanup's: the sweep's |

**The lease.** A rotation and a cleanup take the same lease on the binding (`TakeRotationLease`, `TakeCleanupLease`, `server/internal/db/queries/bindings.sql:307`, `:608`), so they never run at once. A rotation holds it through the propagation wait, 12 minutes by default. Release checks it, under the bindings' row locks (`LockBindingsForRelease`, `bindings.sql:514`). Repair checks it too (`ErrBindingBusy`, `server/internal/bindings/lifecycle.go:160`).

**The worker already copes with a binding that vanishes.** A queued rotation that finds no binding does nothing (`server/internal/bindings/rotate.go:301`). One that loses its binding before it writes removes the client secret it created (`rotate.go:489`, `:513`). One that loses it after the write leaves that client secret in Entra (`rotate.go:1036`). This is for a lease that ran out, and it's why §6 has a choice at all.

## 3. The action

**Where.** In the binding page's header group, last: `Write now` (while a rotation waits), `Repair` (while Broken), `Force rotation`, `Edit`, then **`Delete Rotation binding…`** as a red ghost (`danger`, `md`). There's no divider: a divider separates ghost utilities, and this group has none (`direction.md` §3, Buttons and action groups). Mockup 1.

**Who sees it.** Whoever may manage the binding's app registration's Rotation bindings: `canManageBindings` (`web/src/pages/org/BindingPage.tsx`), a Team owner of the claiming Team or an Organization admin. That's more than see the other actions, which also need Lookout able to rotate (`canManage`): Delete shows on a Paused binding and in a Read-only Entra tenant, where nothing else does (D7).

**In every state.** Active, Failing, Broken and Paused. A Failing binding that never got its first client secret is the case #377 was opened for.

## 4. The confirm dialog

Title **Delete the Rotation binding**, with the Key Vault secret name under it as the `subject`. Footer: `Cancel`, then **`Delete Rotation binding`** as `danger-solid`, "Deleting…" while it runs. Mockup 2.

> **Delete the Rotation binding**
> billing-api-client-secret
>
> Lookout stops rotating billing-api’s client secret into this Key Vault secret. Nothing changes in Entra or Key Vault.
>
> | | |
> |---|---|
> | **Current client secret** | `Lookout: billing-api-client-secret 2026-10-02` · expires 2 Oct 2027. It stays in Entra and becomes unmanaged. Nothing replaces it before it expires. |
> | **1 superseded client secret** | It stays in Entra and becomes unmanaged. Lookout no longer deletes it when it expires, on 16 Dec 2026. To have Lookout delete it first, cancel and use Clean up. |
> | **Key Vault secret** | Keeps its value. Whatever reads it works until 2 Oct 2027. |
> | **In Lookout** | The binding’s settings, its Note and its 2 extra addresses are deleted. Its history stays in Activity. |
>
> To rotate it again later, create a Rotation binding from the same client secret and tick “This vault already holds its value”.

The Key Vault secret row and that last line say only what Lookout knows. "Keeps its value. Whatever reads it works until …" needs a recorded rotation to have written the current client secret to the Key Vault secret, in its vault and name, since the binding was created or last moved (`keyVaultSecretWritten`: never one adopted, at creation or by a repair), and no client secret a rotation left pending (`pendingClientSecrets`, gone from Entra or not), any of which may have been written to it. The last line shows only then too, and not for a Broken or Paused binding, whose client secret can't be chosen.

The rows change with the binding. Mockup 3 shows the first, fourth and fifth.

| The binding | What the dialog says instead |
|---|---|
| **No client secret yet** (a first rotation that never succeeded, #298) | Current client secret: "None. Lookout hasn’t recorded one for this binding." Key Vault secret: "Keeps whatever it holds. Lookout has no record of writing to it." No superseded row |
| **No client secret yet, and its first rotation was interrupted** | Current client secret: "None. Its first rotation was interrupted before Lookout recorded one." Key Vault secret: as above. With the row below for the interrupted rotation's client secret |
| **Not written since it was created or moved** (no recorded write, `keyVaultSecretWritten` false) | Key Vault secret: "Keeps whatever it holds. Lookout has no record of writing to it." No last line |
| **Repaired by adopting another client secret** (Lookout wrote the Broken one, never the one adopted: `keyVaultSecretWritten` false, as for a binding created by adopting one) | Key Vault secret: "Keeps whatever it holds. Lookout has no record of writing to it." No last line |
| **Broken** | Current client secret: "Already gone from Entra." Key Vault secret: "Keeps its value, which no longer works." No last line |
| **Paused** | Under the description: "billing-api was deleted in Entra. If it’s restored, its client secrets come back unmanaged." If billing-api has an exemption of its own, "exempt" instead of "unmanaged". Key Vault secret: "Keeps its value, which works only if billing-api is restored in Entra." No last line |
| **An interrupted rotation left one pending** | One more row, "1 client secret from an interrupted rotation": "It stays in Entra and becomes unmanaged. The rotation may have written its value to a Key Vault secret." It names no vault: before a move, the rotation may have written to another. With several, "They stay in Entra and become unmanaged. A rotation may have written one of their values to a Key Vault secret." Whenever a rotation left one pending, in Entra or since gone, the Key Vault secret row says "Keeps whatever it holds. A rotation was interrupted, so Lookout can’t say which client secret’s value that is, or whether it still works." No last line |
| **The app registration has its own exemption** | An info `Callout`: "billing-api is exempt, so these client secrets will be Exempt, not Unmanaged." If that exemption turns expiry warnings off, a warning `Callout` instead, adding: "Its exemption turns expiry warnings off, so Lookout won’t say when they’re about to expire." |
| **A rotation is in progress** (§6) | A warning `Callout` replaces the rows, and the confirm button is disabled. Waiting: "Lookout is rotating this binding’s client secret, so it can’t be deleted yet. It writes the new one to Key Vault at about 10:26. Delete the binding after that." Otherwise: "…so it can’t be deleted yet. Try again in a minute." |

**No name is typed.** `direction.md` asks for one when removing something "takes other things with it" (a Team, an Entra tenant, a Registered vault). A binding takes only its own Note and settings. Nothing changes in Entra or Key Vault, and adopting the same client secret brings the binding back without a rotation. Release, which deletes every binding of an app registration, asks for no name either (`ReleaseDialog`, `web/src/components/Claims.tsx:470`).

**Afterwards** the person lands on the app registration's page, with a toast: "Deleted the Rotation binding billing-api-client-secret." and "Its 2 client secrets stay in Entra, unmanaged." Under the app registration's own exemption it ends "…, exempt." With none left behind, the second line is "It left nothing in Entra." The toast says what the server's answer says (§7), not what the page last loaded.

## 5. Entra's client secrets, and the Key Vault secret

| Option | What happens | For | Against |
|---|---|---|---|
| **A. Keep everything** (recommended) | Lookout stops tracking the current, superseded and pending client secrets. All stay in Entra and read Unmanaged | What release does. Nothing an application uses can break. Nothing is asked of Entra, so it works whatever the write mode, and when the app registration is gone from Entra. One transaction, no worker | The superseded ones are no longer cleaned up. Each gets an Expiry warning, then counts as an Expired client secret until someone deletes it in Entra |
| B. Keep the current one, delete the superseded ones now | The delete also removes each superseded client secret from Entra | No leftovers | A superseded client secret stays valid until it expires because an application may still hold it. Deleting it on the way out can break one. It needs Graph, so a delete could half-fail |
| C. Keep them, and offer "Also delete its superseded client secrets from Entra" in the dialog | B, when ticked | The person decides | The binding must outlive its own delete until the worker is done, or the delete must call Graph. Forced cleanup already does this, one client secret at a time, with the app registration's name typed (`CleanupDialog`, `web/src/components/Bindings.tsx:674`) |
| D. Keep them, and let Lookout still clean the superseded ones up when they expire | Tracking that outlives the binding | The promise "stays valid until it expires and is then deleted" holds | A new kind of tracking with no binding: who's told, whose lease, whose page. Size L. And Lookout would delete from Entra for a binding that someone deleted to make it stop |

**Recommended: A.** The dialog's superseded row points at Clean up for anyone who wants them gone first. That's two steps, and it needs nothing built.

**Each kind, under A:**

- **Current.** Kept, unmanaged. An application may be using it, and the Key Vault secret holds its value, if a recorded rotation wrote that client secret there, rather than adopting it, and none was interrupted since (§4). It now expires with nothing to replace it. Lookout says so three times: in the dialog, in an Expiry warning before it expires, and as an Expired client secret after.
- **Superseded.** Kept, unmanaged. They stop reading "Superseded", so until each expires it counts as an unmanaged client secret that still works (`countsTowardsManagement`, `server/internal/entra/management.go:64`).
- **Pending, from an interrupted rotation.** Kept, unmanaged, as release leaves it. Its value may or may not have reached Key Vault. Keeping both it and the current one is the only safe choice.
- **A client secret whose attempt never resolved.** The orphan sweep still finds it by its name, and deletes or reports it by the Organization's Orphan handling. Nothing changes.

**The Key Vault secret is left untouched.** Lookout never deletes or disables a Key Vault secret, and whatever reads it keeps working until the client secret whose value it holds expires, while its app registration is in Entra. The dialog says until when only where Lookout knows which client secret that is (§4). Its `lookout-app-id` tag stays, so a later binding of the same app registration to the same name is allowed without the overwrite question, and another app registration's is refused, as today (`checkOwner`, `server/internal/bindings/bindings.go:1361`). The name is free for another binding in the Organization at once.

**Exemptions (#339).**

- **An exemption the binding ended isn't restored.** A binding that starts from an exempt client secret ends that exemption (`EndForBinding`, `exemptions.go:406`). Deleting the binding doesn't bring it back, for three reasons. That client secret is usually not the current one any more: the first rotation superseded it. An exemption is a decision someone makes, with a reason; the old reason is in the audit entry that ended it. And an exemption can turn expiry warnings off, which is the wrong default for a client secret that just lost its rotation.
- **The app registration's own exemption stays, and covers what's left.** It's in force on every client secret no binding tracks (`client_secret_view`, `00064_exemption_expiry_warnings.sql:183`), so the kept ones are Exempt from the moment the binding goes. The dialog says so (§4), and warns if that exemption has expiry warnings off.
- **Nothing is exempted in the dialog.** Afterwards each kept client secret has `Exempt…` on its row, as any unmanaged one does.

## 6. A rotation in progress, waiting to write, or a cleanup

| Option | How | For | Against |
|---|---|---|---|
| **A. Refuse** (recommended) | Lock the binding, and answer 409 `rotation_in_progress` while its lease is held. Nothing changes | What release and Repair do. The binding's client secrets are never in doubt when it's deleted, so the audit entry is exact | During a propagation wait the person waits, up to 12 minutes |
| B. Wait | The request holds until the lease is free | | A request can't wait 12 minutes |
| C. Abandon | Delete anyway. The worker notices and removes the client secret it created | No waiting. It would also stop a write someone regrets | If Graph refuses that removal, the client secret is stranded: its attempt is resolved, so the sweep never finds it, and the fallback, "the next successful rotation tracks it as superseded" (`rotate.go:982`), needs a binding. A delete during the Key Vault write itself leaves the new client secret in Entra and its value in the vault, with an audit entry that names the old one |

**Recommended: A**, with these edges:

- **Waiting to write** is a rotation in progress: refused. The dialog knows it from the page and says when the write is due (§4). `Write now` ends the wait, but writes the new client secret to Key Vault. The dialog says that too.
- **A cleanup** holds the same lease for at most two minutes (`CleanupTimeout`, `cleanup.go:29`): refused. The page can't see a cleanup, so the dialog shows the API's message when it answers.
- **Queued or due, not started:** deleted. The job finds no binding and does nothing.
- **An interrupted rotation**, whose lease ran out: deleted, as release does. What it left pending is kept, and named (§4, §5).

**The API's message**, which the dialog shows if a rotation started after it opened: "Lookout is rotating this Rotation binding’s client secret, or cleaning up its superseded ones, right now, so nothing was deleted. Try again once it’s done. A rotation can take several minutes, as Lookout waits for Entra before it writes to Key Vault." Today's `ErrBindingBusy` message says "Try again in a minute", which is wrong during a wait.

## 7. Permissions and the API

- **Who:** Team owners of the claiming Team, and Organization admins. It's `lockManageable`'s check of the Team (`bindings.go:1229`).
- **But not `Rotatable`** (`server/internal/bindings/settings.go:173`), which `lockManageable` ends with. A delete asks nothing of Entra, so it must work when the write mode is Read-only, when Lookout is no longer an Entra owner, and when the app registration was deleted in Entra. Those are the bindings people most need to delete.
- **Nor the vault.** No pre-check, and no "Shared with" check.

`DELETE /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}`

| Answer | When |
|---|---|
| 200 `{ leftInEntra, exempt }` | Deleted. `leftInEntra` is how many of its client secrets stay in Entra, counted as the audit entry's `kept` lists say `inEntra` (§8); `exempt` is whether the app registration's own exemption covers them |
| 400 | A malformed request, such as an ID that isn't one |
| 401 | Not signed in |
| 403 | Not a Team owner of the claiming Team, nor an Organization admin |
| 404 `binding_not_found` | No such binding, or already deleted |
| 409 `not_claimed` | Released, or claimed by another Team, meanwhile |
| 409 `rotation_in_progress` | §6 |

It runs in one transaction: the Organization's lock, the app registration's, then the binding's row lock (`LockBindingForDelete`, which also says whether a lease is held), in Repair's order. No migration.

## 8. Audit

One entry, `rotation_binding.deleted`, in the Rotation group, in the app registration's Activity, the Team's, and the audit log. Its target is the binding; its actor says whether they acted as a Team owner or an Organization admin (`ManagerActor`).

| Detail | Holds | Who sees it |
|---|---|---|
| `appRegistrationId`, `appRegistration`, `team` | As every binding entry (`bindingDetails`, `bindings.go:1447`) | Everyone who sees the entry |
| `vaultUri`, `keyVaultSecretName` | Where it wrote | Everyone |
| `registeredVaultId`, `registeredVault` | Its Registered vault, if it was on one | The Team's members and Organization admins (`TeamDetails`, `server/internal/audit/bindings.go:121`) |
| `vaultConnection…` | The connection that reached the vault (`connectionDetails`) | Organization admins (`AdminDetails`, `:133`) |
| `state` | Active, Failing, Broken or Paused when deleted | Everyone |
| `kept` | `current`, `superseded` and `pending`: each client secret's `keyId`, display name, expiry and `inEntra`. Empty lists when there were none. `inEntra` is whether it was in Entra when Lookout last saw it: Lookout's mirror has it; or it's the current one and the binding isn't Broken, as a sync can miss it for a while; or it's pending, unless the Entra tenant's latest sync started more than `BrokenGrace` (10 minutes) after it was created, and succeeded, without finding it | Everyone |
| `keyVaultSecretWritten` | Whether a recorded rotation wrote the binding's current client secret to its Key Vault secret, in its current vault and name, since the binding was created or last moved: never one adopted, at creation or by a repair. False says only that none is recorded: an interrupted rotation may have written, there or, before a move, elsewhere | The Team's members and Organization admins (`TeamDetails`): a move clears it, so it would tell a move onto a Registered vault at the vault URI the binding had, as `rotationQueued` would. The binding's own `keyVaultSecretWritten` says, to anyone else, only whether it has ever rotated, as `warning` does |
| `settings` | Its overrides and extra addresses, as `rotation_binding.updated` records them, so it can be set up again | As `rotation_binding.updated` |
| `noteDeleted` | Whether it had a Note with something in it: a cleared one doesn't count | Everyone |

**The sentence**, built from parts (#294):

- "Deleted the Rotation binding billing-api-client-secret of [billing-api], which wrote to [Payments production], leaving [2 client secrets] in Entra", counting only those `inEntra`
- With none tracked at all: "Deleted the Rotation binding … of [billing-api] in [Payments production]: the binding had no client secret yet"
- With some tracked, none of them in Entra any more, such as a Broken binding's only one: "… of [billing-api], which wrote to [Payments production], leaving nothing in Entra"
- The sentence says Lookout wrote to the vault only when a recorded rotation shows it: "which wrote to [Payments production]" when `keyVaultSecretWritten` is true. Otherwise it only names the vault, "in [Payments production]", claiming nothing: an interrupted rotation may have written there, or, before a move, to another vault, and a binding that adopted its client secret and never rotated hasn't. An entry without the field, as none should be, also only names the vault.
- On an unregistered vault, or for a reader who doesn't get the vault: no vault clause.

**Links (#294).** The app registration links, by `appRegistrationId`. The Registered vault links for Organization admins, by `registeredVaultId`, which `ObjectIDKeys` already resolves (`server/internal/audit/objects.go:42`). The binding's own name is plain text: it's gone. On the app registration's own Activity its name is plain too. Since #381 `keyId` resolves to a client secret (`ObjectIDKeys`), by the entry's app registration, so "[2 client secrets]" links to its Client secrets tab: as words, heard with the app registration's name, opening the one row for a single client secret, and the tab, unmarked, for several (`anyOf`). Only those `inEntra` are counted and linked.

## 9. Email

| Option | For | Against |
|---|---|---|
| **A. None** (recommended) | Release sends none. A Team owner or an Organization admin did it on purpose, and Activity records it. What needs acting on later arrives by itself: an Expiry warning before a kept client secret expires, then Expired, both Needs attention, which a Team owner can't opt out of | An Organization admin can delete a Team's binding without the Team hearing. The binding's own extra addresses stop getting email without being told |
| B. One "Rotation binding deleted" email to the binding's Recipients | Closes both gaps | A new notification kind, template and opt-out group, for an event people cause themselves. Size S to M on its own |

**Recommended: A.** The Team digest already shows the result: the app registration counts as Partially managed, and its unmanaged client secrets are counted.

## 10. Afterwards

**The app registration's page.**

- **Rotation bindings:** the row is gone. With none left, the table's empty state.
- **Client secrets:** the kept ones read Unmanaged. Each has `Exempt…` on its row, and can start a new Rotation binding, as any unmanaged client secret can. A superseded one no longer reads Superseded. Their own Notes stay.
- **Activity:** the entry (§8).

**Management** (`ManagementOf`, `management.go:116`). The app registration is still claimed, so it's never Unmanaged: that's the client secret's word here.

| What the binding leaves | Other bindings remain | It was the last binding |
|---|---|---|
| A client secret that still works, not exempt | Partially managed | Partially managed |
| The same, on an app registration with its own exemption | Managed | Exempt |
| Nothing that still works (no client secret yet, Broken, or all expired) | As it was | Managed, or Exempt if it has an exemption or an exempt client secret |

**Overview.** Nothing is built for it: every count is read live.

- **Bindings needing attention** drops by one if the binding was Failing, Broken or Paused.
- **Unmanaged client secrets** rises by each kept one that still works and isn't exempt, and so does its app registration count. The App registrations card's "of them Partially managed" rises by one.
- **Expiring** rises when a kept client secret comes within its expiry warning, and **Expired** when it passes it. For a superseded one that can be days away.
- **Your Teams** shows the same for the Team.

## 11. Slices

| # | Slice | Size | Touches |
|---|---|---|---|
| 1 | **Delete a Rotation binding.** Server: `bindings.Delete` under the locks of §7, the `DeleteBinding` query, `rotation_binding.deleted` with its `TeamDetails` and `AdminDetails`, the endpoint and its errors. Web: the header action, `DeleteBindingDialog` with its states (§4), the move to the app registration's page with a toast, the audit label and sentence. Docs: the glossary (below). Tests: each kind of client secret is untracked and nothing is asked of Graph or Key Vault; a held lease refuses, for a rotation, a wait and a cleanup; a queued rotation then does nothing; Paused, Broken and Read-only can delete; a Team member can't; no exemption is ended or restored, and an app registration's own covers what's left; management and the Overview counts after. e2e: delete from the binding's page, in both themes with axe | **M** | `server/internal/bindings`, `db/queries/bindings.sql`, `audit`, `httpapi`, `openapi.yaml`, `web/src/components/Bindings.tsx`, `pages/org/BindingPage.tsx`, `labels.ts`, `web/e2e/bindings.spec.ts`, `GLOSSARY.md` |

Not recommended now, each a slice of its own if the owner wants it: the email (§9 B, S to M), deleting superseded client secrets from the dialog (§5 C, M), and abandoning a waiting rotation (§6 C, M).

**Glossary draft:**

> **Rotation binding**:
> … Each rotation replaces that current client secret with a new one. It ends when its app registration is released, or when a Team owner of the claiming Team or an Organization admin deletes it. Either way nothing changes in Entra or Key Vault: the client secrets it managed become unmanaged, and its Key Vault secret keeps its value.

## 12. Decisions for the owner

| # | Decision | Recommended | Other options |
|---|---|---|---|
| D1 | Entra's client secrets | **Keep all of them, unmanaged**: current, superseded and pending (§5, A) | Delete the superseded ones; offer that in the dialog; keep cleaning them up after |
| D2 | The Key Vault secret | **Untouched** | None worth building |
| D3 | An exemption the binding ended | **Not restored.** The kept client secrets read Unmanaged, with `Exempt…` on each | Restore it with its old reason |
| D4 | The app registration's own exemption | **Stays and covers the kept client secrets**, and the dialog says so, warning if expiry warnings are off | Refuse to delete until the exemption is removed |
| D5 | A rotation or cleanup in progress | **Refuse**, as release does, waiting to write included (§6, A) | Abandon a rotation that's waiting |
| D6 | Typing a name to confirm | **No** (§4) | Type the Key Vault secret's name |
| D7 | Who | **Team owners of the claiming Team and Organization admins, in every state**, whatever the write mode (§7) | Only where the binding could be edited |
| D8 | Email | **None** (§9, A) | One email to the binding's Recipients |
| D9 | The audit entry keeps the binding's settings | **Yes**, so it can be set up again (§8) | Only what was left in Entra |

## 13. Unsure of

- **How loud the superseded ones are afterwards.** Under D1 each gets an Expiry warning and then counts as Expired until someone deletes it in Entra. I read the definitions, not a run. If that's too loud in practice, §5 C is the fix.
- **A pending client secret after a delete.** It reads Unmanaged, though nothing may hold its value, which is what the glossary calls orphaned. Release leaves the same today. I haven't proposed marking it.
- **A disabled confirm button.** While a rotation is in progress the dialog disables it and says why. The other choice is to leave it enabled and show the API's 409. The page already knows, so I chose not to offer a button that fails.
- **#298's later slices.** "No client secret yet" exists only once they merge. The dialog's row for it is written here so that either order works.
- **Extra addresses in `settings`.** I record them as `rotation_binding.updated` does. I didn't check who that entry shows them to.
