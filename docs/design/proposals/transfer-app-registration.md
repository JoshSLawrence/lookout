# Transfer an app registration to another Team (#408)

**Status: accepted by the owner on 2 Dec 2026, with every recommendation (see Decided 2 Dec 2026, at the end). All four slices are built: slices 1 and 2, the immediate transfer, and slices 3 and 4, the Transfer request.** Read against `origin/main` at `a85e3acc`. The mockups the owner reviewed aren't kept in the repo.

**Changed since, 24 Dec 2026** ([Defaults never break bindings](defaults-grandfathering.md), [ADR-0016](../../adr/0016-bindings-keep-their-rotation-schedule.md)): a Rotation binding keeps its values when it's transferred. What this page says about settings that change under the receiving Team's defaults, and about a Transfer refused because of them, no longer applies; a Registered vault that isn't shared with the receiving Team is still shown.

## 1. Recommendation

A **Transfer** moves a claimed app registration from the Team that claims it to another Team. The claim changes Team; nothing else is rebuilt. Its Rotation bindings, their client secrets and rotation history, its exemptions and its Notes stay as they are. Nothing changes in Entra or Key Vault.

- **Who starts it:** a Team owner of the claiming Team, or an Organization admin. The same people who can release it.
- **Whether the receiving Team must agree:** only when the person starting it can't already speak for that Team.
  - If they can manage both Teams (an Organization admin, or a Team owner of both), the transfer happens at once.
  - Otherwise it becomes a **Transfer request**, and a Team owner of the receiving Team, or an Organization admin, accepts or declines it. Until then nothing changes.
- **One dialog** for both. It names the receiving Team, lists every binding that moves, and shows each setting that will change under the receiving Team's defaults before anything is confirmed.
- **No bulk** in this build.

It's built in two steps, and the first one already meets the owner's use case for admins and for people who own both Teams: slices 1 and 2 are the immediate transfer, slices 3 and 4 add the Transfer request. The owner can stop after slice 2 and see whether the request is needed.

## 2. Behaviour

### 2.1 What moves

| Thing | What happens |
|---|---|
| The claim | Its Team becomes the receiving Team. `method` becomes `transfer`, `claimed_by` whoever completed it, `claimed_at` now. |
| Rotation bindings | Stay, with the same IDs, vault, Key Vault secret name, current and superseded client secrets, state (Active, Failing, Broken), history and Notes. A binding has no Team of its own: it follows its app registration's claim. |
| Binding's own values | Stay, except one the receiving Team **Locks**: that own value is cleared, as locking a Team default clears it (ADR-0015). The dialog lists each one before, and the audit entry keeps them. |
| Exemptions | Stay, with their reason and who set them. Their Team becomes the receiving Team. |
| Notes | Stay. They were always the app registration's. |
| Binding Extra addresses | Stay on their bindings and keep getting those bindings' email. |
| Team email | From the transfer on, the receiving Team's Recipients get its events and its Team digest covers it. The old Team's stop. Each event's recipients are worked out when the event happens, so nothing needs migrating. |
| Subscriptions | Unchanged. They belong to Accounts and are matched when an event happens; one filtered by Team follows the claim. |
| Activity | The app registration's Activity keeps its whole history. Each Team's Activity keeps what happened while it claimed it, and both get the transfer's entry. |

### 2.2 Who may do what

| Action | Who |
|---|---|
| Start a transfer | Team owner of the claiming Team, or Organization admin |
| Transfer at once | The above, when they can also manage the receiving Team |
| Accept or decline a Transfer request | Team owner of the receiving Team, or Organization admin |
| Cancel a Transfer request | Whoever sent it, a Team owner of the claiming Team, or an Organization admin |

Every check is made again inside the transaction, under the Organization's lock, as claims are today.

### 2.3 The hard questions

**Who starts it, and does the receiving Team accept?** Three options:

- A. *Always immediate.* Leanest. But any Team owner could push an app registration, and its Needs attention email, which a Team owner can't opt out of, onto a Team that never agreed.
- B. *Always a request.* What the issue first sketched. An admin who owns the whole thing would still wait for someone to press Accept.
- C. *Immediate when you can manage both Teams, a request otherwise.* **Recommended.** It mirrors a claim: direct when you're entitled, a request when you aren't. An Organization admin can act as owner of any Team already, so asking them to accept their own transfer adds nothing.

**ADR-0004: does the receiving Team need an Entra owner?** No. **Recommended:** a transfer isn't a claim. ADR-0004 stops someone taking an app registration nobody gave them. Here the Team that holds it gives it away, and that Team's claim already passed ADR-0004. Ownership is only ever checked at claim time, and losing it later doesn't undo a claim. A Team owner could already get the same result by adding the other Team's people to their own Team. The alternative, an Organization admin approving every transfer, would put admins back in the path the owner wants to avoid. ADR-0004 gets an amendment that says so.

**A binding whose Registered vault isn't shared with the receiving Team.** Options: refuse the transfer, or keep it working. **Recommended: keep it working, and say so in the dialog.** ADR-0013 already decided this case: the credential is the vault's, not the Team's, and sharing "is checked when a binding is created or moved, never at a rotation", so that unsharing a vault never causes an outage. A transfer neither creates nor moves a binding. The receiving Team gets exactly what a Team gets when a vault is unshared after the fact: the binding keeps rotating into its one Key Vault secret, and the Team can't move it or create another binding on that vault. Refusing would make the owner's use case depend on an admin sharing vaults first. The dialog marks each such binding "Not shared with Payments".

The same goes for a binding on an unregistered vault, which keeps the connection it recorded, and for a receiving Team that Locks its default Key Vault: "bindings already elsewhere stay" (ADR-0015).

**Rotations in progress.** Options: refuse while one runs, as a release does, or let it finish. **Recommended: let it finish.** A release refuses because it deletes the binding the rotation is writing for. A transfer deletes nothing. The rotation finishes with the values it started with, its email goes to whoever claims the app registration when it ends, and the next rotation uses the receiving Team's values. A propagation wait can hold a rotation open for a while, and a transfer or an Accept that fails on it for no reason a person can see would be worse.

**Team defaults (ADR-0015).** A binding's effective Lifetime, rotation threshold, heads-up offset and deletion-warning offset can change, because the Team layer under them changes. The dialog shows, for each binding, each value that changes: what it is now and where it comes from, and what it will be and where that comes from. A binding with no change says "No change".

- *An own value the receiving Team Locks* is cleared in the same transaction (above).
- *A binding whose values wouldn't fit* under the receiving Team (`rotationpolicy.ResolveTeam` fails: a threshold not under the Lifetime, or a Lifetime over the Entra tenant's `passwordLifetime` policy) **stops the transfer**. The dialog names the binding, the reason and the fix: give the binding its own value, or change the Team default. Letting it through would leave a binding that can't rotate, found only when its client secret is about to expire.
- The dialog doesn't work out which bindings would rotate at once under a shorter threshold. The Team's Defaults tab doesn't either (ADR-0015). It says, in one line, that a changed rotation threshold applies from the next check.

Because values can change between opening the dialog and confirming, the preview carries a fingerprint. Confirming with a stale one is refused (409), and the dialog reloads and says what changed.

**Audit and email.** Section 5.

**Bulk.** **Recommended: none.** Each transfer needs its own preview of setting changes, which a bulk dialog can't show for 40 rows. If the need comes up, it goes through the bulk actions mechanism (#399) later, immediate transfers only.

### 2.4 The Transfer request

- One pending Transfer request per app registration.
- It has an optional note from the sender to the receiving Team (2000 characters at most).
- It counts against the sender's Request budget (`tenancy.CheckRequestBudget`), with claim requests and Membership requests.
- While it's pending the claiming Team manages the app registration as before. Its page shows a "Transfer pending" Pill and an info Callout that says who asked, when and who decides; the header's `Transfer…` becomes `Cancel transfer…`.
- It shows in Requests as a third kind, **Transfer**: in To decide for the receiving Team's owners and Organization admins, in Yours for the sender.
- **Accept…** opens the same list of bindings and setting changes, as of now, and transfers on confirm. **Decline…** takes an optional reason.
- It doesn't expire. Claim requests don't either, and the sender or their Team can cancel at any time.
- Lookout cancels it automatically, with a reason, when: the app registration is released, the claim changes Team another way, either Team is deleted, or the app registration leaves the mirror.
- A bulk Approve or Deny in Requests skips Transfer requests, with the reason "Accept a transfer on its own, after reading what it brings."

**Wording.** A Transfer request is **accepted** or **declined**, as an Invitation is: it's an offer, not something asked of an authority. Claim requests and Membership requests stay approved or denied.

### 2.5 Edge cases

| Case | Result |
|---|---|
| Receiving Team is the claiming Team | The Team picker leaves it out; the API refuses (400). |
| App registration isn't claimed | 409, "It isn't claimed. Claim it for the Team instead." |
| Deleted in Entra | Refused, as a claim is: "It's deleted in Entra. Release it instead." |
| Released, or claimed by another Team, while the dialog is open | 409; the dialog says what it is now. |
| A Transfer request is already pending | Start is refused: "A transfer to the Payments Team is pending. Cancel it first." |
| Receiving Team deleted before the request is decided | Cancelled automatically; the sender's Team owners are emailed. |
| The accepter isn't a Team owner any more | 403, checked in the transaction. |
| A bulk action is running over the app registration | Each row checks its own rights when it runs; a row the person can no longer act on is skipped, with the reason. No new work. |
| A binding is Failing or Broken | It moves as it is. The dialog shows its state, so the receiving Team sees what it's taking on. |
| No bindings | The dialog says "It has no Rotation bindings." and still transfers. |
| The app registration has pending claim requests | It can't: a claimed app registration has none. |
| A connection's app registration | Can't be claimed, so can't be transferred. |

## 3. Web

- **App registration page.** `Transfer…`, a secondary button, in the header's action group before `Release`. Shown to whoever can release it. Not on list rows.
- **Transfer dialog** (`TransferDialog`, in `components/Claims.tsx`). Title "Transfer the app registration", the name as its `subject`. A `TeamSearch` of every Team but the claiming one. Once a Team is chosen: one paragraph of consequence, a `ListStatus` line, and a `Table` of the bindings (vault above the name, as #494 has it; state Pill; "Under Payments" changes). Under 640px each row is a block. Footer: `Cancel`, then `Transfer` (primary), or `Send request` with the note field and an info Callout when the receiving Team's owners decide.
- **Requests.** A third kind, Pill "Transfer" (`accent` tone). Row: the app registration, "From Platform Engineering to Payments", who and when; the note in the expander. Row actions `Accept…` and `Decline…`.
- **Accept dialog.** Title "Accept the app registration". The same table, worded for the receiver.
- **Activity and audit log.** New sentences (section 5).
- `direction.md` §Dialogs gains Transfer, Accept and Decline in its list; `/dev/components` needs nothing new, as no component is added.

## 4. API and data

### 4.1 OpenAPI changes (sketch)

```yaml
paths:
  /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/transfer-preview:
    get:
      operationId: previewAppRegistrationTransfer
      parameters:
        - { name: teamId, in: query, required: true, schema: { type: string, format: uuid } }
      responses:
        "200": { content: { application/json: { schema: { $ref: "#/components/schemas/TransferPreview" } } } }
        "403": {}   # can't manage the claiming Team
        "409": {}   # not claimed, deleted in Entra, same Team

  /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/transfer:
    post:
      operationId: transferAppRegistration
      requestBody:
        content:
          application/json:
            schema:
              type: object
              required: [teamId, fingerprint]
              properties:
                teamId: { type: string, format: uuid }
                fingerprint: { type: string }          # from the preview
                note: { type: string, maxLength: 2000 } # used only when it becomes a request
      responses:
        "200": { content: { application/json: { schema: { $ref: "#/components/schemas/TransferResult" } } } }
        "409": {}   # transfer_changed (stale fingerprint), transfer_pending, transfer_blocked, not_claimed
        "429": {}   # Request budget, when it becomes a request

  /api/v1/orgs/{orgSlug}/transfer-requests/{transferRequestId}/preview:
    get: { operationId: previewTransferRequest }       # TransferPreview, for the receiver
  /api/v1/orgs/{orgSlug}/transfer-requests/{transferRequestId}/accept:
    post: { operationId: acceptTransferRequest }       # body: { fingerprint }
  /api/v1/orgs/{orgSlug}/transfer-requests/{transferRequestId}/decline:
    post: { operationId: declineTransferRequest }      # body: { reason? }
  /api/v1/orgs/{orgSlug}/transfer-requests/{transferRequestId}/cancel:
    post: { operationId: cancelTransferRequest }

components:
  schemas:
    TransferPreview:
      type: object
      required: [fromTeam, toTeam, immediate, fingerprint, bindings, exemptions, blocked]
      properties:
        fromTeam: { $ref: "#/components/schemas/TeamRef" }
        toTeam: { $ref: "#/components/schemas/TeamRef" }
        immediate: { type: boolean }        # the caller can manage both Teams
        fingerprint: { type: string }
        exemptions: { type: integer }
        bindings:
          type: array
          items: { $ref: "#/components/schemas/TransferBinding" }
        blocked:                             # empty when it can go ahead
          type: array
          items: { type: object, required: [bindingId, message], properties: { bindingId: { type: string, format: uuid }, message: { type: string } } }
    TransferBinding:
      type: object
      required: [binding, state, vaultShared, changes]
      properties:
        binding: { $ref: "#/components/schemas/NamedBinding" }   # as lists name a binding today
        state: { $ref: "#/components/schemas/BindingState" }
        vaultShared: { type: boolean, nullable: true }           # null for an unregistered vault
        changes:
          type: array
          items:
            type: object
            required: [value, from, to, ownValueCleared]
            properties:
              value: { type: string, enum: [lifetime, rotation_threshold, heads_up_offset, deletion_warning_offset] }
              from: { $ref: "#/components/schemas/RotationValue" }  # days, source, lockedBy: as a binding's Details has them
              to: { $ref: "#/components/schemas/RotationValue" }
              ownValueCleared: { type: boolean }
    TransferResult:
      type: object
      required: [outcome, appRegistration]
      properties:
        outcome: { type: string, enum: [transferred, requested] }
        appRegistration: { $ref: "#/components/schemas/AppRegistrationDetail" }
        transferRequest: { $ref: "#/components/schemas/TransferRequest" }
    TransferRequest:
      type: object
      properties:
        id, appRegistrationId, appRegistrationName, fromTeamId, fromTeamName,
        toTeamId, toTeamName, requestedBy, note, status [pending, accepted, declined, cancelled],
        createdAt, decidedAt, decidedBy, reason, automatic, canDecide, canCancel
```

Changes to what's there:

- `AppRegistration` gains `pendingTransfer` (a `TransferRequest`, or absent) and `canTransfer`.
- `RequestListItem.kind` and `RequestKindFilter` gain `transfer`; the item gains `transferRequest`.
- `claims.method` and its API enum gain `transfer`.

### 4.2 Migration

One migration, `00080_transfers.sql`:

1. `claims.method` check gains `'transfer'`.
2. `exemptions`' foreign key to `claims (app_registration_id, team_id)` is re-created `ON UPDATE CASCADE ON DELETE CASCADE`. Today an update of `claims.team_id` fails on it. With the cascade, updating the claim moves the exemptions.
3. `transfer_requests`: `id`, `organization_id`, `app_registration_id`, `from_team_id`, `from_team_name`, `to_team_id`, `to_team_name`, `requested_by`, `note`, `status`, `created_at`, `decided_at`, `decided_by`, `reason`, `automatic`. Team foreign keys `ON DELETE SET NULL` with the names kept, as `claim_requests` has them. A unique index on `app_registration_id WHERE status = 'pending'`. (Slice 3.)
4. The audit entries table gains `other_team_id uuid`, and a Team's Activity matches `team_id` or `other_team_id`. An entry relates to one Team today, and a transfer belongs in two Teams' Activity. The alternative, two entries for one act, would show twice in the whole audit log and in the app registration's Activity.
5. `bulk_action_rows.object_kind` is left alone: Transfer requests aren't decided in bulk.

No data is migrated. No existing row changes.

### 4.3 Server

- `claims.Service.PreviewTransfer`, `Transfer`, and (slice 3) `AcceptTransfer`, `DeclineTransfer`, `CancelTransfer`.
- `Transfer` in one transaction: lock the Organization and both Teams (`tenancy.LockTeam`, in ID order), lock the app registration and its claim, check rights again, recompute the preview and compare the fingerprint, then clear own values the receiving Team Locks, `UPDATE claims SET team_id…`, cancel a pending Transfer request, record the audit entry and the email events.
- The preview reads each binding's values twice through `rotationpolicy.ResolveTeam`: under the claiming Team and under the receiving Team. No new rule: the one definition in `rotationpolicy` stays the only one.
- `ReleaseTeam` and `release` cancel pending Transfer requests of the app registration or the Team.
- `tenancy.ListRequests` and `CountRequests` take the third kind.
- Docs in the same change: `GLOSSARY.md` (**Transfer**, **Transfer request**; **Request** becomes "a Claim request, a Membership request or a Transfer request"; **Rotation binding** and **Exemption** say a transfer keeps them), ADR-0004's amendment, `direction.md`.

## 5. Audit and email

### 5.1 Audit entries

| Action | Target | Sentence |
|---|---|---|
| `app_registration.transferred` | app registration | "Transferred **payments-api-prod** from **Platform Engineering** to **Payments**, with 3 Rotation bindings and 1 exemption" |
| `transfer_request.submitted` | transfer request | "Asked **Payments** to take **payments-api-prod** from **Platform Engineering**" |
| `transfer_request.accepted` | transfer request | "Accepted the transfer request for **payments-api-prod**, from **Platform Engineering** to **Payments**" |
| `transfer_request.declined` | transfer request | "Declined the transfer request for **payments-api-prod**, from **Platform Engineering** to **Payments**: “We don't run this service.”" |
| `transfer_request.cancelled` | transfer request | "Cancelled the transfer request for **payments-api-prod**…", with "automatically" and the reason when Lookout did it |

`app_registration.transferred` details: `teamId` and `team` as `{from, to}` pairs (so both link, by `ObjectIDKeys`), `method` (`direct` or `transfer_request`), `transferRequestId`, `bindings` (each `bindingId`, vault, Key Vault secret name, `vaultShared`, and its `changes` with from and to days and sources), `ownValuesCleared`, `exemptions`. Its row expands to the list of bindings and changes. The vault's connection stays in admin-only details, as for other binding entries.

An accepted request writes both `transfer_request.accepted` and `app_registration.transferred`, as an approved claim request writes its decision and its claim.

Visibility: the transfer's entry is in both Teams' Activity and the app registration's. A Transfer request's entries are seen by both Teams' members and the sender, as claim requests' are by their Team.

### 5.2 Email

| Kind | To | Subject |
|---|---|---|
| `transfer_request_submitted` | Team owners of the receiving Team | "Platform Engineering wants to transfer payments-api-prod to Payments" |
| `transfer_request_decided` | Team owners of the claiming Team | "Payments declined payments-api-prod" (declined, or cancelled automatically; an acceptance is covered by the next one) |
| `app_registration_transferred` | Team owners of both Teams | "payments-api-prod now belongs to Payments" |

Each says who did it, the two Teams, how many Rotation bindings moved, the sender's note where there is one, and links to the app registration or to Requests. The transferred email to the receiving Team adds one line when settings changed: "2 Rotation bindings now use the Payments Team's defaults." They're sent to Team owners only, not every Recipient: it's a change of responsibility, not a client secret event, and they're not part of any Opt-out group.

## 6. Slices

| # | Slice | Size |
|---|---|---|
| 1 | Server: immediate transfer. Migration (1, 2, 4), `PreviewTransfer` and `Transfer` for people who can manage both Teams, audit entry in both Teams' Activity, `app_registration_transferred` email, ADR-0004 amendment, glossary. | M |
| 2 | Web: `Transfer…` and the dialog with the bindings table and setting changes, audit sentence, toast, docs, e2e. Teams the person can't manage aren't offered yet. | M |
| 3 | Server: Transfer requests. Table, submit, accept, decline, cancel, automatic cancels, Requests list and counts, three audit actions, two emails. | L |
| 4 | Web: the request path in the dialog, the pending Pill, Callout and `Cancel transfer…` on the app registration, the Transfer kind in Requests with Accept and Decline dialogs, e2e. | M |

After slice 2 the owner's sentence works end to end for an Organization admin, and for anyone who is a Team owner of both Teams.

## 7. Decisions for the owner

1. **Accept step.** Immediate when the person can manage both Teams, a Transfer request otherwise. *Rec: yes (option C).*
2. **Entra ownership.** The receiving Team needs no Entra owner and no admin approval; ADR-0004 is amended to say a transfer isn't a claim. *Rec: yes.*
3. **Vault not shared with the receiving Team.** The binding keeps rotating, and the dialog says the Team can't move it or add to that vault. *Rec: keep working, don't refuse.*
4. **Rotation in progress.** The transfer goes ahead and the rotation finishes. *Rec: yes.*
5. **Settings that change.** Shown per binding before confirming; an own value the receiving Team Locks is cleared; a binding whose values wouldn't fit stops the transfer. *Rec: yes to all three.*
6. **Wording.** A Transfer request is accepted or declined, not approved or denied. *Rec: yes.*
7. **Expiry.** A Transfer request doesn't expire; it's cancelled by its sender or automatically. *Rec: no expiry.*
8. **Email.** To Team owners of both Teams only, outside the Opt-out groups. *Rec: yes.*
9. **Bulk.** None now. *Rec: none.*
10. **Build order.** Ship slices 1 and 2, then decide on 3 and 4. *Rec: build all four, in that order.*

## Decided 2 Dec 2026

The owner accepted every recommendation in section 7:

1. **Accept step:** option C. Someone who can manage both Teams, an Organization admin or a Team owner of both, transfers at once; anyone else sends a Transfer request (slices 3 and 4).
2. **Entra ownership:** the receiving Team needs no Entra owner and no admin approval. ADR-0004 has an amendment saying a transfer isn't a claim.
3. **Vault not shared with the receiving Team:** the binding keeps rotating, and the dialog marks it "Not shared with <Team>".
4. **Rotation in progress:** it doesn't block a transfer; the rotation finishes.
5. **Settings that change:** shown per binding before confirming; an own value the receiving Team Locks is cleared; a binding whose values wouldn't fit stops the transfer, with the fix named.
6. **Wording:** a Transfer request is accepted or declined.
7. **Expiry:** a Transfer request doesn't expire.
8. **Email:** to the Team owners of both Teams only, outside the Opt-out groups.
9. **Bulk:** none.
10. **Build order:** slices 1 and 2 first, then 3 and 4.

## As built: slices 1 and 2

- Until slice 3, someone who can't manage the receiving Team isn't offered it in the dialog, whose Team search lists only the Teams they manage, and the API refuses them, the preview included (403 `receiving_team_forbidden`): it shows the receiving Team's defaults, Locks and vault sharing, which that Team's own page shows only to its members. So `immediate` is always true for now; whether a Transfer request's sender may see the preview is for slice 3.
- `AppRegistration.canTransfer` isn't added: the page offers `Transfer…` to whoever may release it, as it already works out for `Release`, unless the app registration is deleted in Entra.
- Each Team's Team owners get their own `app_registration_transferred` email, so a Team owner of both gets two, each saying what it means for that Team.
- Clean up expired became synchronous (#508) while this was built, with no queue for a transfer to drop. A cleanup that a transfer overtakes while Lookout calls Entra finishes, and records its entries under the Team that claims the app registration when it records them, holding the claim until it commits. It locks the Organization for key share first, as a rotation's record does, so a transfer, a release or deleting a Team, which lock the Organization and then the claim, waits for it rather than deadlocking. A claim released while a cleanup calls Entra leaves its entry with no Team: it's in the Organization's audit log and the app registration's Activity only, and its digest event names no Team.
- The audit log has no expander for a transfer's row; its sentence ends with what changed: "…, with 3 Rotation bindings and 1 exemption: 2 with setting changes, 1 own value cleared, 1 on a vault not shared with Payments".
- A Team's Activity reads an entry's `team_id` and `other_team_id` as two branches, each from its own index, so it still reads a page from indexes alone (`TestAuditLogPerformance`, whose seed has transfers naming a second Team).

## As built: slices 3 and 4

- What a Transfer request's sender sees (the question slice 2 left open, decided by the owner on 3 Dec 2026, as relayed for this build): not the receiving Team's settings. The preview for someone who manages the claiming Team but not the receiving one has `settingsShown` false: each binding's `changes` empty, `vaultShared` null and `blocked` empty, with a fingerprint of only what's left, so it changes with nothing the sender can't see. The dialog lists the bindings that would move and says their settings may change under the receiving Team's defaults. Whoever accepts it, a Team owner of the receiving Team or an Organization admin, sees the full preview, binding by binding, before accepting (`GET /transfer-requests/{id}/preview`).
- A binding that would stop the transfer is found when the receiving Team previews it to accept, which names the fix to them; the sender learns of it from them.
- Confirming sends the request (`outcome` `requested`, with `transferRequest`). Accepting confirms the accepter's fingerprint, and the transfer is then made by the same code as a transfer at once (`moveClaim`), with `app_registration.transferred`'s `method` `transfer_request` and its `transferRequestId`.
- Visibility: an Organization admin sees every Transfer request; anyone else those from or to a Team they're on, and their own. The receiving Team's Team members see it, under Teams in Requests, and may neither decide nor cancel it. Anyone else gets 404.
- While one is pending, no other transfer of the app registration starts, at once or as a request, not even an admin's (409 `transfer_pending`, the preview too): cancel it, or accept it, first.
- Lookout cancels one automatically, with a reason, when the app registration is released (by its Team, or as its Team is deleted) or the receiving Team is deleted, and emails the giving Team's Team owners. Dropping an app registration deleted in Entra deletes its request with it, as it does a claim request; the drop records a `transfer_request.cancelled` entry for it first, as the system, and emails no one, as the drop itself doesn't.
- The app registration's page shows any Organization member that a transfer is pending, from which Team to which, sent by whom and when; the note only to those who see the request in Requests.
- A bulk Approve, Deny or Cancel skips a Transfer request it selects, as it's prepared, with the reason `transfer_request`. `bulk_action_items.object_kind` takes `transfer` for those rows (migration 00081), which never run; the web's selection bar doesn't count them as rows an action applies to.
- Lock order: every change takes the Organization's lock first. Accepting then locks both Teams, the app registration and its claim, then the request; declining and cancelling lock the request. Lookout's drop locks the app registration before its cascade reaches the request, so it can't deadlock with an acceptance. `TestTransferRequestRaces` covers an acceptance against a release, a cancellation and deleting either Team, each in both orders.
- Under Yours, a Transfer request from a Team the reader owns but didn't send is among their Teams' other requests, with Cancel, which its giving Team's owners may do; that list's other requests still have none.
- Known gaps, left for later: Lookout's drop of an app registration deleted in Entra doesn't take the Organization's lock, so a drop racing a decline or a cancel of its pending Transfer request can, rarely, leave two entries ending one request: the decision's (`transfer_request.declined` or `.cancelled`), then the drop's `transfer_request.cancelled`. Migration 00081 has no down-and-up test of its own; the bulk actions' down-and-up tests cross it. Their `regrant` helper, which gives the app role its privileges again after migrating, duplicates what the harness's `h.migrate` does.

