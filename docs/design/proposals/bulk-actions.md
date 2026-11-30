# Bulk actions, and cleaning up expired client secrets

**Status: proposal, awaiting the owner's decisions (§15).** Design for #399 and #400. Nothing is built.

**Mockup:** [`bulk-actions/mock.html`](bulk-actions/mock.html). Open it in a browser. It follows the system theme and has a Light and Dark control. Its first frame works: tick rows, tick the heading's box, press "Select all 886 that match", press an action, confirm it, and watch it run. The rest shows the selection bar state by state, the confirm dialogs, the result page, one app registration's Client secrets tab, two more tables, 390px, and the alternatives.

Code references are `path:line` at `0046d5dc` (`origin/main`); web paths are under `web/src/`, server paths under `server/internal/`. Figures marked *measured* are from the local scale demo's database, read with a read-only query. A sentence marked *(inference)* is my reasoning, not something I read or measured.

It builds on three proposals, and uses their words: lists at scale (#390–#394, `lists-at-scale.md`, approved, with its page size becoming 25, 50 or 100 a table), settings save (#388, `settings-save.md`, approved) and the UI review at scale (#395–#398, `ui-review-at-scale.md`, awaiting the owner).

## 1. Summary

**The owner's three questions, answered first.**

1. **What does select all mean with a search applied?** The box in the table's heading selects the rows shown. A link then offers the rest: "Select all 886 that match". Pressed, the selection is every row that matches the search and the filters, loaded or not, and the bar says so with the number. It's two steps so that nobody acts on 886 rows by pressing one box above 25 (§4).
2. **What happens to rows I can't act on?** They can be ticked, and they're skipped, never refused as a whole and never silently. The confirm dialog counts them and says why before anything happens ("Claim 12 of 15. 3 are skipped: 2 already claimed, 1 is a connection's"), and the result lists each one with its reason (§6).
3. **Is it 100 requests, or one?** One. The browser sends one request that names the rows, or the search and filters. The server works out the list, checks each row, and stores it. The worker then does each row on its own: its own permission check, its own outcome, its own audit entry. The browser only watches the count (§8).

**Recommended:**

- **A selection bar** takes the place of the table's status line while rows are ticked, so nothing moves. It has the count, Clear, and the actions that apply (§3, option B).
- **Every bulk action is the same three steps**: a dialog that says exactly what will happen and what's skipped, a line above the table that counts progress and can be stopped, and a result page that lists every row (§7, §9).
- **A row that fails doesn't stop the others**, and nothing is rolled back. "Try the failed ones again" takes only those (§8.5).
- **First tables** (§2): the three app registration lists (Clean up expired, Claim, Request), Requests (Approve, Deny, Cancel), Teams (Delete), a Team's members and Members (Remove), Invitations (Revoke, Resend).
- **Clean up expired client secrets (#400)** deletes exactly what GLOSSARY calls an Expired client secret: unmanaged, expired, still in Entra. It never touches one a Rotation binding has, a superseded, pending or orphaned one, or a connection's. Entra is read live before each delete (§10).
- **No general deletion** of a client secret that still works (§10.7).

**The plan:** eight slices (§13). The first three close #400.

**At the demo's scale** *(measured)*: 5,000 app registrations, 3,487 of them claimed, 13,662 client secrets. **1,003 expired client secrets on 886 app registrations**, at most 5 on one. 689 of them are on claimed app registrations and 314 on unclaimed ones; 25 are exempt. Six Entra tenants: four Tenant-wide, one Owned-only, one Read-only. 80 claim requests are pending.

## 2. The audit: which tables, which actions

A table gets selection when both are true:

1. **It pages.** It can grow with the Organization, so "do this to many" is a real need. A list that's small by nature (`lists-at-scale.md` §3.4) gets no boxes.
2. **It has a row action that means the same thing on every row**, and needs at most one answer for all of them: a Team, a reason, or nothing.

| Table | Row actions today | In bulk | Why, or why not |
|---|---|---|---|
| **App registrations**: the master list, a Team's tab, an Entra tenant's tab (`pages/org/AppRegistrationsPage.tsx:1186`, `components/Claims.tsx:91`) | Claim, Request, Release | **Clean up expired** (#400), **Claim**, **Request**. Release: not now (D9) | The owner's examples. One Team, or one justification, serves every row |
| **Requests › To decide** (`pages/org/RequestsPage.tsx:452`) | Approve, Deny, each with a reason | **Approve**, **Deny**, with one reason | A bulk Request makes many of these, so deciding must be bulk too |
| **Requests › Yours** | Cancel | **Cancel** | The way back from a bulk Request |
| **Teams** (`pages/org/TeamsPage.tsx`) | None in the row. Delete Team… is on the Team's page, and asks for its name (`pages/org/TeamPage.tsx:893`) | **Delete** | The owner's example. The confirmation is §7.3 |
| **A Team's members** (`pages/org/TeamPage.tsx:508`) | Make Team owner or Make member, Remove | **Remove** | Clearing out a Team. A role change is a grant, and stays one at a time |
| **Members** (`pages/org/MembersPage.tsx:371`) | Make Organization admin or Make member, Remove | **Remove** | Offboarding. Not a role change, as above |
| **Invitations** (`pages/org/MembersPage.tsx:481`) | Resend, Revoke | **Revoke**, **Resend** | It pages in `lists-at-scale.md`'s last slice |
| An app registration's **Client secrets** (`pages/org/AppRegistrationPage.tsx:848`) | Subscribe, Exempt…, Clean up (a superseded one) | No boxes. **Clean up expired…** is the tab's action, and each expired row gets **Clean up** (§10.5) | Small by nature: at most 5 expired on one app registration *(measured)* |
| An app registration's and a Registered vault's **Rotation bindings** | Write now, Repair, Force rotation, Edit | No | A rotation is heavy and waits 12 minutes. "Rotate everything on this vault" is a real need after an incident, and wants its own design |
| A binding's **client secrets** | Clean up, with the app registration's name typed | No | A superseded client secret may still be in use. Each needs its own look (§10.7) |
| Entra tenants, Key Vault connections, Registered vaults | Test, Edit…, Remove… | No | Small, and each removal takes other things with it |
| Subscriptions, extra addresses, Unregistered vaults, Platform pages | Edit, Delete, Remove | No | Small by nature, or capped at 20 or 50 |
| Audit log, each Activity, Deliveries, Overview's tables | None | No | Nothing to act on. The audit log already exports what its filters show |

**The actions, by what each needs:**

| Action | Asks for | Calls Entra | Can't be undone | Emails |
|---|---|---|---|---|
| Clean up expired | Nothing | Yes: one read and up to 5 deletes an app registration | Yes | None (D22) |
| Claim | A Team | For a Team owner who isn't an Organization admin: one read each, to check Entra ownership (ADR-0004) | No: Release | The Teams whose pending requests it decides |
| Request | A Team and a justification | No | No: Cancel | Every Organization admin, once (§8.7) |
| Approve, Deny | A reason, optional as today | No | Approve: Release. Deny: request again | The Team's owners, once for each Team |
| Cancel a request | Nothing | No | Request again | None |
| Delete a Team | A typed phrase | No | Yes | None today |
| Remove a member | Nothing | No | Add them again | None today |
| Revoke, Resend an Invitation | Nothing | No | Invite again | Resend: the invited address |

## 3. The selection bar: options

All four have a box on each row and one in the table's heading. They differ in where the count and the actions are.

| Option | How it looks | For | Against |
|---|---|---|---|
| A. In the table's heading row | The column headings give way to "3 selected" and the actions | No movement. Compact | The headings go exactly when a person is reading columns to choose rows. #404 will make headings sort, and they'd be gone while selecting |
| **B. In the status line's place** (recommended) | The line above the table, "**886** app registrations · matching these filters", becomes the bar: the count selected, Clear, and the actions. The line is 40px tall on a table with selection, so the table doesn't move when the bar comes | It's "a ribbon at the top", as the owner asked. Nothing moves under the pointer. The headings stay. The bar says what the line said, the total, and adds how many are selected | The status line is 16px taller on these tables than on the others |
| C. A bar at the bottom of the window | Like the save bar of `settings-save.md` | In reach however far down the person has scrolled. Under the thumb on a phone | It's the save bar's place, and would look like it. It's the furthest point from the box just pressed. The owner asked for the top |
| D. A command bar that's always there | The actions sit above the table from the start, disabled until something is ticked, as in the Azure portal | The actions can be seen before anything is selected | Greyed-out buttons on every table, which the owner turned down for Save (`settings-save.md` D2). A disabled button can't say why on a phone |

**Recommended: B.** The mockup's frame 9 draws A, C and D.

**B, exactly** (mockup frames 1 and 3):

- **Where.** In the status line's row, above the table and below the search and filters. While anything is selected it sticks under the top bar as the page scrolls, so the actions stay in reach on a list of 100.
- **How it looks.** `--surface`, a 1px `--border-strong`, `--radius-md`, `--shadow-md` once it's stuck: level 2, as the save bar is. No new token.
- **On the left:** the heading's own state again as words, "**3** selected", then `Clear`, a text button.
- **On the right:** one action group of small buttons. Secondary for each action, then a red ghost for one that deletes, last (`direction.md` §3, Buttons and action groups). **It has no primary**: a row's own `Claim` is still the view's primary, and the bar's verbs are confirmed in a dialog.
- **An action is there only if it applies to at least one selected row.** Nothing in the bar is ever disabled.
- **Each label ends in "…"**, since each opens a dialog. When it applies to fewer rows than are selected, it says so: `Claim 12 of 15…`, `Clean up expired on 19 of 25…`. When the selection is "all that match" the browser can't know, so the label has no count and the dialog gives it (§6).
- **The rows.** A selected row is `--surface-2`, with its box ticked in `--accent`. It isn't `--accent-soft`, on which `--fg-3` text fails contrast in dark, as the stop-link row found (`direction.md` §3, Switches).
- **Row actions stay.** A row keeps its own `Claim` and `Request` while others are ticked.

## 4. What "select all" means

Mockup frame 3 shows each state.

### 4.1 The steps

| The person | The selection | The bar says |
|---|---|---|
| Ticks three rows | Those 3, by ID | "**3** selected" · `Clear` |
| Ticks the heading's box | Every row shown: 25, or 75 after two "Show 25 more" | "All **25** shown are selected." · `Select all 886 that match` · `Clear` |
| Presses "Select all 886 that match" | **The search and the filters**, not a list of IDs | "All **886** that match are selected." · `Clear` |
| Then unticks two rows | The search and the filters, except those 2 | "**884** of 886 that match are selected." · `Clear` |
| Presses "Show 25 more" | Unchanged. New rows arrive ticked if the selection is "all that match", and unticked otherwise | The heading's box becomes a dash if they're unticked |

- **The link names what it matches**, as `ListStatus` does: "Select all 213 that match “pay”", "Select all 886 that match these filters".
- **A list with no search or filter** offers "Select all 5,000 app registrations" the same way. It's the same thing: every row of the list.
- **"All that match" is what matches when the action is pressed**, not when the link was. A row that starts to match in between is in; one that stops is out. The confirm dialog shows the true count before anything happens (§7).
- **The link is only there once every shown row is ticked.** It's the second step, never the first.

### 4.2 More rows than Lookout does at once

A bulk action takes **at most 1,000 rows** (D7). When more match, the link isn't offered:

> **5,000** match. Lookout acts on at most 1,000 at once, so narrow the search or the filters to select them all.

"All" always means all. It never quietly means "the first 1,000".

### 4.3 What clears the selection

- **A change of search, filter or sort clears it**, and so does the page size. What's selected is then always in the list on screen, and a person can't act on rows they can no longer see (D3).
- **"Show 25 more" keeps it.** It only adds rows.
- **A reload of the list keeps it**, by ID. A row that has left the list leaves the selection.
- **An action that starts clears it.**
- **Leaving the page clears it**, and it doesn't ask. A selection holds no data, unlike an unsaved setting.

### 4.4 Back, Forward and the URL

**Selection isn't in the URL, and isn't kept with the history entry. It's never restored.** It's "what you were doing" (`direction.md` §3, Back and Forward): bringing back 886 ticked rows on Back would put a bulk action one press away, about rows the person last thought about a page ago. A copied link never carries a selection. A page reached by Back shows its rows as they were, per the lists-at-scale rule, with none ticked.

### 4.5 Sorting and filters (#404)

This design doesn't design them. It only needs one thing from them, and gives one thing back:

- **Selection is of the list's own query.** The server works out "all that match" with the same code that lists the rows: one function turns a list's parameters into its filter, and both the list endpoint and the bulk action call it (§8.2). A filter that #404 adds to a list works for select all without a line of bulk code.
- **Sorting doesn't change what's selected**, so it needn't clear it. I clear it anyway (§4.3), to keep one rule: any change to the query starts afresh.

## 5. Selecting, in detail

- **The box column** is the table's first, 40px wide, its heading the tri-state box. The whole cell is the target, so it's 40px by the row's height, well over the 24px that WCAG 2.5.8 asks.
- **Every row has a box**, including one no action applies to (§6.1).
- **Shift and a click**, or Shift and Space, tick every row between the last box pressed and this one.
- **Nothing else on the row selects it.** A row is never clickable (`direction.md` §3, Tables); its name is a link.
- **A table with selection in a narrow container** keeps the box beside the name, at the top of the row's block.
- `Table` gets a `selection` prop, and one hook, `useSelection`, holds the IDs, the "all that match" state with its exceptions, and the last box pressed. A page passes it the list's query, so the hook clears itself when that changes.

## 6. Permissions, and rows that are skipped

### 6.1 The rule

**A row a person can see can be ticked. An action does what it may, skips the rest, and says which and why, before and after.**

- **Never "can't be ticked".** Whether a row can be acted on depends on the action: an app registration another Team claims can't be claimed, and may well have expired client secrets to clean up. A box that's disabled for some rows and not others would need a reason on each, for an action not yet chosen.
- **Never "the whole action is refused".** One row out of 150 the person doesn't manage shouldn't stop 149.
- **Never silent.** The count is on the button when the browser knows it, in the dialog always, and in the result for each row.

### 6.2 Three checks

| When | Who checks | Against | What it's for |
|---|---|---|---|
| As rows are ticked | The browser | The row's data, by the same functions that decide which buttons a row shows (`canBeClaimed`, `components/Claims.tsx:143`) | The count on the bar's button: `Claim 12 of 15…` |
| As the dialog opens | The server, from the database only | The person's roles and each row's state, now | The dialog's exact counts, and the skipped rows by reason |
| As each row is done | The worker, in the transaction that changes it | The same, again, and Entra where the action needs it | **The one that counts.** It's the same function the single action calls, as the person, with the roles they hold at that moment |

The worker never has more authority than the person. Someone who stops being a Team owner while their bulk action runs sees the remaining rows fail with that reason.

### 6.3 The reasons

One line each, in the dialog and the result. Each says what to do when there's something to do.

| Action | A row is skipped because | The line |
|---|---|---|
| Claim, Request | A Team claims it | "Already claimed by Billing" |
| | It's a connection's | "A connection’s app registration can’t be claimed" |
| | It's gone from Entra | "Deleted in Entra" |
| Claim, as it runs | The person isn't an Entra owner of it | "You aren’t one of its Entra owners. Request it instead." |
| Request, as it runs | The Team already asked | "The Payments Team already has a pending request for it" |
| Clean up expired | Nothing on it has expired | "No expired client secrets" |
| | The person doesn't manage its Team | "Claimed by Billing. Only its Team owners and Organization admins can clean it up." |
| | Nobody claims it, and the person isn't an admin | "Not claimed. Only Organization admins can clean it up." |
| | Its Entra tenant is Read-only | "Lookout can only read Fabrikam (Read-only)" |
| | Owned-only, and Lookout isn't an owner | "Lookout isn’t one of its Entra owners (Owned-only)" |
| | Only exempt ones have expired | "Its 2 expired client secrets are exempt" |
| Approve, Deny | Already decided or cancelled | "Already approved by Sam Rivera" |
| Delete a Team | The person doesn't manage it | "Only its Team owners and Organization admins can delete it" |
| Remove a member | They're a Team's only Team owner | "The only Team owner of Payments. Choose who takes over on their page first." |
| | It's the person themself | "That’s you. Leave from the Team’s page." |

## 7. Confirmation

Every bulk action asks first, in a `Dialog`, whatever its single action does. One press must never act on 886 rows.

### 7.1 The dialog's shape

Mockup frame 4. It's the Dialogs rule (`direction.md` §3) with one part added, the skipped rows.

1. **Title:** the verb and the count that will be acted on, not the count selected. "Claim 12 app registrations".
2. **One paragraph of consequence**, with the numbers.
3. **Fields**, where the action needs an answer: a Team (`TeamSearch`, the Teams the person manages), a justification or a reason.
4. **Skipped**, when any are: a neutral block, "3 of the 15 selected are skipped", then a line for each reason with its count. A count is a "more here" link that opens the names, as `ui-review-at-scale.md` §6.3 proposes for any count that stands for a list.
5. **Footer:** `Cancel`, then the verb with its count: "Claim 12 app registrations" (primary), or "Delete 984 client secrets" (danger-solid).

While the server works the counts out, the dialog shows its title without a count, skeleton lines, and a disabled verb. That's the one disabled button in this design, and it's for about a second.

If nothing can be acted on, there's no verb: "None of the 15 selected can be claimed", the reasons, and `Close`.

### 7.2 The words

**Clean up expired, from a list:**

> **Clean up expired client secrets**
>
> Lookout deletes 984 expired client secrets from 870 app registrations in Entra. None of them can sign in any more, so nothing that works today stops working. This can’t be undone.
>
> **16 of the 886 selected are skipped**
> - 9 · Lookout can only read Fabrikam (Read-only)
> - 4 · Its expired client secrets are exempt
> - 3 · Lookout isn’t one of its Entra owners (Owned-only)
>
> `Cancel` · `Delete 984 client secrets`

**Claim**, for a Team owner who isn't an Organization admin:

> **Claim 12 app registrations**
>
> Lookout checks with Entra that you’re one of each one’s Entra owners, and claims those for the Team. At the last sync you were an owner of 9 of them. Afterwards you can request the rest.
>
> Team `Payments ▾`
>
> **3 of the 15 selected are skipped**
> - 2 · Already claimed by another Team
> - 1 · A connection’s app registration can’t be claimed
>
> `Cancel` · `Claim 12 app registrations`

For an Organization admin the paragraph is "They’re claimed for the Team directly. Pending claim requests for them from other Teams are denied."

**Request:**

> **Request 6 app registrations**
>
> Organization admins get one email about all 6, and decide each one.
>
> Team `Payments ▾`
> Justification `One reason for all of them…`
>
> `Cancel` · `Request 6 app registrations`

**Approve** and **Deny**: "Approve 40 requests", "The Teams’ owners are emailed once for each Team.", a Reason field, optional as today.

### 7.3 An action that asks for a name today

Deleting one Team asks for its name to be typed, because it releases every claim and deletes every Rotation binding the Team has. Typing three names is a chore, and typing none drops the guard. So a bulk delete lists what goes, and asks for one phrase (D10):

> **Delete 3 Teams**
>
> Their 61 claims are released, and the 14 Rotation bindings on those app registrations are deleted. Nothing changes in Entra or Key Vault. This can’t be undone.
>
> | Team | Members | Claims | Rotation bindings |
> |---|---|---|---|
> | Checkout | 12 | 40 | 9 |
> | Legacy Billing | 3 | 21 | 5 |
> | Sandbox | 1 | 0 | 0 |
>
> Type **delete 3 Teams** to confirm `……`
>
> `Cancel` · `Delete 3 Teams`

The table scrolls inside the dialog past eight rows. The phrase has the count in it, so it can't be typed from habit.

**Clean up expired asks for nothing to be typed** (D21). The forced Clean up of a superseded client secret does ask for the app registration's name, because that client secret may still be in use. An expired one can't be.

## 8. How it's sent, and how the worker does it

### 8.1 The options

| | A. A request for each row, from the browser | B. One request, done before it answers | **C. One request, handed to the worker** (recommended) |
|---|---|---|---|
| 886 rows | 886 requests, a few at a time. Minutes, with the tab open | One request that runs for minutes, and times out at the proxy | One request, answered at once |
| Closing the tab | Stops it halfway, with no record of where | May or may not finish | Finishes |
| All that match, not loaded | Can't: the browser doesn't have the rows | Yes | Yes |
| Entra throttling | The browser can't pace against it | Paced, while the person waits on a spinner | Paced, in the background |
| A row that fails | The browser decides what to do, in each page's own way | All or nothing, or a long answer | The row records why, and the rest go on |
| New server work | None | Small | A table, a queue, a result page |

**Recommended: C, for every bulk action**, including the ones that never call Entra. An Organization admin claiming 40 app registrations is 40 small transactions and would finish inside one request, but one mechanism means one dialog, one progress line, one result page and one set of tests. Those rows are simply done within a second or two.

### 8.2 The API

All under `/api/v1/orgs/{orgSlug}`. All new, so nothing existing changes.

| Request | What it does |
|---|---|
| `POST /bulk-actions` | **Prepares** one. Body: `action`, and a `selection` that's either `{ "ids": […] }` or `{ "query": { …the list's own parameters… }, "except": […] }`. The server works the rows out, checks each from the database, and stores the list. Answers 201 with its ID, `status: "prepared"` and the counts: to do, and skipped by reason. **Nothing has happened yet.** This is what the dialog shows |
| `POST /bulk-actions/{id}/start` | **Starts** it. Body: what the dialog asked for (`teamId`, `justification`, `reason`, `confirm`). Queues the rows and answers 202. Starting one that's already started answers 200 with its state and starts nothing |
| `GET /bulk-actions/{id}` | Its state and counts: `total`, `skipped`, `waiting`, `done`, `failed`, `notStarted`. The progress line asks every 2 seconds while it runs |
| `GET /bulk-actions/{id}/items?outcome=&limit=&cursor=` | Its rows, paged as every list is: the object's ID and name, its outcome, its reason |
| `POST /bulk-actions/{id}/stop` | Stops it. Rows not yet started are marked so. Rows done stay done |
| `GET /bulk-actions?mine=true&status=running` | What the person has running, so a page can show its progress line after a reload |

- **Actions** are named for their table: `app_registrations.clean_up_expired`, `app_registrations.claim`, `app_registrations.request`, `requests.approve`, `requests.deny`, `requests.cancel`, `teams.delete`, `team_members.remove`, `members.remove`, `invitations.revoke`, `invitations.resend`.
- **`query` is the list endpoint's own query string**, as an object. The server parses it with the function the list endpoint uses and runs the same query, so "all that match" is the list's rows by construction, with the list's own rules about who may see what.
- **Why prepare and start are two requests.** The list can change between the dialog opening and the verb being pressed. With the list stored when the dialog opens, **what was confirmed is exactly what runs**: not one row more. The other way, sending the selection again on confirm, could act on 887 after showing 886.
- **A prepared one that isn't started is deleted after 15 minutes.** Starting it later answers 409 `bulk_action_expired`: "This was prepared more than 15 minutes ago, and the list may have changed. Close this and choose the action again."
- **Who may read one:** the person who started it, and Organization admins. Anyone else gets 404, as for anything that isn't theirs.
- Other refusals, each saying what to do: 422 `bulk_action_too_large` ("That selects 5,000 app registrations, and Lookout acts on at most 1,000 at once. Narrow the search or the filters."); 429 `bulk_actions_running` ("You have 3 bulk actions running. Wait for one to finish, or stop one."); 422 `confirmation_mismatch` for the typed phrase.

### 8.3 What's stored

Two tables.

- **`bulk_actions`**: the Organization, the Account, the action, what the dialog was given, the query it came from (for the result page's line, and the audit entry), its status (`prepared`, `running`, `stopped`, `finished`) and its times.
- **`bulk_action_items`**: a row for each object. Its ID and its **name as it was**, so the result page still reads after a Team is deleted; its state (`skipped`, `waiting`, `running`, `done`, `failed`, `not_started`); a reason code and a message; and what was done, such as the key IDs deleted.

Items are deleted 30 days after the action finishes. The audit entries are the lasting record (§8.8).

### 8.4 The worker

- **A River job for each row**, `bulk_item`, inserted in the transaction that starts the action. It's unique by its arguments, as a cleanup job is (`bindings/cleanup.go:387`), so a row is never queued twice.
- **A queue of its own**, `bulk`, with 4 workers. Rotations have their own queue of 25 and everything else shares 10 (`worker/worker.go:364`). A thousand queued rows can't delay a rotation or a sync.
- **Each job**: locks its row, stops if the action was stopped, loads the person's membership as it is now, and calls the action's handler. The handler is the existing service function: `claims.Claim` (`claims/claims.go:197`), `claims.Request` (`:449`), `tenancy.DeleteTeam` (`tenancy/teams.go:594`) and so on. So the permission checks, the locks and the audit entry are the single action's, not a copy.
- **Rows run in the list's order**, a few at a time.

### 8.5 A row that fails, and doing it twice

- **Each row succeeds or fails alone.** There's no rollback of the rows already done: a claim that's made stays made. All-or-nothing isn't possible for anything that calls Entra, and one rule for all is easier to trust (D6).
- **A failure that may pass**, such as Entra throttling or a timeout, is tried again by River, 3 times, with its backoff. Then the row is `failed`, with a message that says what to do.
- **A failure that won't pass**, such as "You aren’t one of its Entra owners", fails the row at once.
- **"Try the failed ones again"**, on the result page, prepares a new bulk action from the failed rows only.

**Doing it twice does nothing the second time.**

| Where it could repeat | What stops it |
|---|---|
| The verb pressed twice, or pressed again after a lost answer | `start` moves the action from prepared to running once, under a lock. The second answers 200 and queues nothing |
| The dialog opened twice | Two prepared actions. Only one is started; the other is deleted in 15 minutes |
| A job delivered twice, or retried after it did the work and before it said so | The row has a state, and a job that finds it `done` stops. Each handler also treats "already so" as done: an app registration already claimed by that Team, a client secret Entra no longer has (`removeSuperseded`, `bindings/cleanup.go:193`), a Team already deleted |
| Two people act on the same row | The second finds it already so, and its row says "Already claimed by Payments" |
| An answer from Entra that's lost | The retry asks again. For a delete, "it isn't there" is success, once a read confirms it |

### 8.6 Entra throttling

Only two bulk actions call Entra: Clean up expired, and Claim by a Team owner who isn't an Organization admin.

What's there today:

- **The Graph client retries a write Entra says it didn't make** (429, or a directory concurrency conflict), up to 5 times, waiting as long as `Retry-After` says, up to 2 minutes, and counts each throttling (`azure/graphclient.go:413`, `:445`).
- **A claim's ownership check takes from the refresh budgets**: 30 a minute for an Entra tenant, 10 a minute for an Account (`entra/refresh.go:21`). Past them it answers "try again in N seconds".

What bulk adds:

- **A budget for bulk writes, for each Entra tenant**: 60 app registrations a minute to start with, kept in Postgres as the refresh budgets are (`ratelimit`). A job that finds it spent snoozes until it isn't, as a cleanup snoozes for a rotation today (`bindings/cleanup.go:428`). So 886 app registrations take about 15 minutes, however many people start bulk actions at once.
- **A throttled answer pauses that tenant's budget** for as long as `Retry-After` says, so the other rows don't each find out for themselves.
- **A bulk Claim uses the budgets a single claim does.** A Team owner's 100 claims take about 10 minutes at 10 a minute. That's the budget doing its job. An Organization admin's claims call nothing and are done in seconds.
- **Rotations come first.** They're on another queue, and they don't take from the bulk budget.

The progress line says when it's waiting on Entra: "Waiting for Entra: 412 of 886 done."

### 8.7 Email

A bulk action must not turn into a hundred emails.

- **A bulk Request emails every Organization admin once**: "The Payments Team asks for 6 app registrations", with the justification and the list. It counts **once** against the 10 Requests an hour that an Account may submit (`tenancy/membership_requests.go:41`). That budget exists because each request emails every admin (`claims/claims.go:89`); with one email, one is the honest count (D11).
- **A bulk Approve or Deny emails each Team's owners once**: "Sam Rivera approved 40 claim requests for the Payments Team."
- **A bulk Claim** emails a Team whose pending request it decided once, however many of theirs it decided.
- **How.** The recorder gets the bulk action's ID with each event. Events with the same ID, kind and recipient are sent as one email when the action finishes or stops. It's the one new thing the notifier needs, and it isn't needed until slice 5.
- Each object still has its own audit entry.

### 8.8 Audit

- **One entry for each object**, written by the single action's own code in the transaction that changes it, with the person as its actor. Its details gain `bulkActionId`. So an app registration's Activity reads as it does today: "Avery Operator claimed billing-api for the Payments Team."
- **One entry when a bulk action starts**, `bulk_action.started`: who, the action, how many rows, how many skipped, and the search and filters it came from. Its sentence links to the result page: "Avery Operator started cleaning up expired client secrets on 870 app registrations."
- **One when it ends**, `bulk_action.finished` or `bulk_action.stopped`, with the counts.
- A row that's skipped or fails changes nothing, so it has no entry of its own. It's in the result, and in the end entry's counts.
- An object's entry is in its Team's and its own Activity as now. The two bulk entries are for Organization admins, in the audit log.

## 9. Progress, and the result

### 9.1 While it runs

Mockup frames 1 and 5. When the verb is pressed, the dialog closes, the selection clears, and **a line appears above the table**, where a page says what an action did:

> ◌ **Cleaning up expired client secrets.** 412 of 870 app registrations done. · `See each result` · `Stop`

- It's an info `Callout` with a spinner, in a `role="status"` region. It reads its count every 2 seconds, and the table reloads as rows change, as it does while a binding rotates.
- **The page isn't blocked.** The person can search, open a row, or leave. The line is there on coming back, and after a reload, until it's dismissed.
- **`Stop`** asks nothing and stops at once: "Stopped. 412 of 870 were done, and stay done. 458 weren't started." Rows already running finish.

### 9.2 When it ends

The line becomes its result:

| Outcome | The line |
|---|---|
| Everything done | Success: "Cleaned up 984 expired client secrets on 870 app registrations." · `See each result` · `Dismiss` |
| Some failed | Warning: "Cleaned up 981 expired client secrets on 867 app registrations. 3 failed." · `See the 3 that failed` · `Dismiss` |
| A Team owner's claims, some refused | Warning: "Claimed 9 app registrations for the Payments Team. You aren’t an Entra owner of the other 3." · `Request those 3…` · `Dismiss`. The link opens the Request dialog for those rows |
| Nothing done | Danger: "Nothing was cleaned up. Entra refused every one: Lookout’s Entra connection for Contoso may not write. Check its write mode on its page." |
| Stopped | Info, as above |

It's an alert only when something failed. Focus isn't moved: the person may be anywhere by then. A short action that ends within 2 seconds of starting shows only its result line.

### 9.3 The result page

Mockup frame 6. `/o/<slug>/bulk-actions/<id>`.

- **Header:** the action as its title, "Clean up expired client secrets", a `Pill` (info dot "Running", success "Finished", neutral "Stopped"), and one line: "Started by Avery Operator, 29 Nov 2026, 14:05 · from App registrations · Expired, unmanaged". Its action group: `Stop` while it runs; afterwards `Try the 3 failed again`, when any failed.
- **A `ListStatus`:** "**886** app registrations · 867 done · 16 skipped · 3 failed".
- **A filter**, as chips: All, Done, Skipped, Failed. In the URL.
- **A `Table`**, paged as every list: the object's name, a data link to its page while it exists; its outcome as a `Pill` (success dot "Done", neutral "Skipped", danger dot "Failed", info dot "Waiting", outline "Not started"); and one line of what was done or why not ("Deleted 2 client secrets", "Lookout can only read Fabrikam (Read-only)").
- **Its crumb** is the list it came from, then the action: App registrations › Clean up expired client secrets.
- **There's no list of bulk actions**, and no sidebar item. A result is reached from its line, and from the audit log's entry. If that proves too hidden, a list is a small addition (D13).

## 10. Cleaning up expired client secrets (#400)

### 10.1 What exists, and what's missing

- **Cleanup today** deletes a Rotation binding's *superseded* client secrets: on schedule once each has expired, or forced, one at a time, with the app registration's name typed (`bindings/cleanup.go:90`, `bindings/lifecycle.go:50`).
- **An Expired client secret** (GLOSSARY) is something else: an *unmanaged* one whose expiry has passed and that's still in Entra. Lookout warns about it and counts it as Needs attention. The only thing a person can do is go to the Azure portal and delete it there.
- At the demo's scale that's 1,003 of them on 886 app registrations *(measured)*, so the Overview's "Expired, unmanaged" card stays red until someone makes 886 visits to the portal.

### 10.2 Which client secrets qualify

**Exactly the Expired client secrets**, by GLOSSARY's definition and by the view that already counts them (`attention_client_secret_view`, `db/migrations/00064_exemption_expiry_warnings.sql:88`). So what Clean up deletes is what the Overview's card, the digest and the list's filter count.

| A client secret that is… | Cleaned up? | Why |
|---|---|---|
| Unmanaged, and expired | **Yes** | It can't sign in. Nothing that works depends on it |
| Unmanaged, and still working, whenever it expires | **No** | Deleting it would break whatever uses it. That's general deletion (§10.7) |
| A Rotation binding's **current** one, even expired, as on a Broken or Failing binding | **Never** | The binding still uses it. Repair or a rotation deals with it |
| **Superseded** | **No** | Cleanup already deletes it when it expires, and tries again every hour if Entra refuses |
| **Pending**: one a rotation created and hasn't recorded | **Never** | The next rotation sorts it out |
| **Orphaned** | **No** | The Organization's Orphan handling decides, and under Delete the sweep already removes it |
| On a **connection's** app registration | **Never** | Lookout's own. Self-rotation cleans up after itself |
| **Exempt**, and expired | **No**, and the row says why (D16) | An exemption is a Team's recorded decision that Lookout won't manage it. Remove the exemption first |
| With **no expiry** | **No** | It never expires |
| On an app registration **deleted in Entra** | **No** | Entra can't be written to. If it's restored, they're back, and can be cleaned up then |

**No grace period, either way** (D17).

- *Before* expiry: a client secret that expires tomorrow works today. Deleting it early is general deletion.
- *After* expiry: it's dead the moment it expires, so there's nothing to wait for. Its name, key ID, hint and expiry are kept in the audit entry, for anyone asking later which one it was.
- The worker allows for clocks: it deletes only what Entra itself says expired at least 5 minutes ago (§10.4).

### 10.3 Who, and in which write modes

**Who:**

- **Team owners of the Team that claims the app registration, and Organization admins.** The same people who create its Rotation bindings and force a cleanup (`canManage`, `bindings/settings.go:205`).
- **On an app registration no Team claims: Organization admins only** (D18). Lookout doesn't write to an unclaimed app registration today (`Rotatable`, `bindings/settings.go:173`). But 314 of the 1,003 are on unclaimed ones *(measured)*, and making an admin claim 274 app registrations for a Team they don't belong to, only to delete dead credentials, would put wrong claims in the record. Deleting an expired client secret gives nobody a credential, which is what ADR-0004's claim check protects.

**Write modes.** Lookout may delete a client secret where it may create one (`bindings/cleanup.go:150`).

| Write mode | Clean up expired |
|---|---|
| **Tenant-wide** | Yes, on every app registration |
| **Owned-only** | Only where the Entra connection is one of the app registration's Entra owners. Others are skipped with that reason |
| **Read-only** | No. Skipped: "Lookout can only read Fabrikam (Read-only)" |
| **Insufficient** | No. Lookout can't sync the tenant at all |

On one app registration's page the action isn't offered where Lookout can't write, and the tab says why in one line: "Lookout can’t delete these: it can only read Fabrikam (Read-only). Delete them in Entra." It's the same reason the page gives for not rotating (`whyNotRotatable`).

### 10.4 What happens

For each app registration, in the worker:

1. **Check again**, under the app registration's lock: the person's role, the claim, the write mode.
2. **Read the app registration live from Entra.** The mirror can be 15 minutes old.
3. **Choose** the client secrets that Entra lists, that expired at least 5 minutes ago by Entra's own date, and before the moment the person confirmed. One that expired after they pressed the verb isn't theirs to have agreed to.
4. **Leave out**, from the database under the same lock, any that a Rotation binding tracks as current or superseded, any a rotation has pending, any that's orphaned or matches an `addPassword` attempt that never resolved, and any that's exempt.
5. **Delete each** with Graph's `removePassword`. One that Entra no longer has counts as deleted.
6. **Record**, in one transaction: drop it from the mirror at once, as everything Lookout writes to Entra is, and with it what hangs on it, such as its Note; and write **one audit entry for each client secret**, `client_secret.cleaned_up`, with the person as the actor and its display name, key ID, hint, expiry, `expired: true`, and `bulkActionId` if there is one.

- **It's one function**, called by one app registration's page and by the bulk action's rows alike.
- **A rotation running on the same app registration** isn't in the way: it only adds a client secret, and what it adds is pending, and not expired. If Entra answers with a concurrency conflict, the Graph client already retries it.
- **Partly done is fine.** If the third of five deletes fails, two are gone and audited, and the row says "Deleted 2 of 5. Microsoft Graph didn’t delete the others: …". Trying again takes the three that are left.
- **Afterwards** the app registration's "N unmanaged, expired" falls, and the Overview's card, the digest's Needs attention and the list's filter with it. They all read the same view.
- **No email** (D22). An Expired email went out when each expired. Cleaning up is the answer to it, and is in Activity. The next digest's "since the last one" counts them: "31 expired client secrets cleaned up".

### 10.5 Where it appears

**On one app registration**, its Client secrets tab (mockup frame 7):

- **Each expired row gets `Clean up`**, an extra-small red ghost under its Pills, where a superseded row has its own Clean up today. Its accessible name is "Clean up the expired client secret legacy-deploy-2024".
- **The tab gets an action in the page's header**, `Clean up expired…`, a red ghost, while the tab is open and two or more can be cleaned up. It's a tab's own action (`direction.md` §3, Page header), so it comes before the page's own: `Clean up expired…` · `Release`.
- **Both open one dialog:**

> **Clean up expired client secrets**
> billing-api
>
> Lookout deletes these 3 from billing-api in Entra. None of them can sign in any more, so nothing that works today stops working. This can’t be undone.
>
> | Client secret | Expired |
> |---|---|
> | legacy-deploy-2024 · `aB3…` | 14 Mar 2026 |
> | ci-runner · `x9Q…` | 2 Jul 2026 |
> | (unnamed) · `Kp7…` | 30 Sep 2026 |
>
> 1 more has expired and is exempt, so it stays.
>
> `Cancel` · `Delete 3 client secrets`

- From a row, it lists that one, and the verb is "Delete from Entra", as the forced Clean up's is.
- **Afterwards** the tab says, in the success `Callout` it already uses for a forced cleanup: "Cleanup queued. Lookout deletes 3 expired client secrets from Entra within a minute; reload to see it." If any fail, the row says why under its name, as a failed cleanup does today (`CleanupError`).
- This table gets no boxes (§2). With at most a handful of rows, the tab's action is "all of them" and the row's is "this one".

**In bulk**, from the three app registration lists: `Clean up expired…` in the selection bar (§3). The way there is one press from the Overview: its "Expired, unmanaged" card opens the list filtered to them, then the heading's box, "Select all 886 that match", and the action.

### 10.6 The word

**"Clean up"** (D23). GLOSSARY's **Cleanup** becomes: "Deleting from its app registration a client secret that's finished with: a superseded one, on schedule when it expires or on demand as a **Forced cleanup**, or an Expired client secret, when someone asks." One verb for "Lookout deletes from Entra what's done with", and the object always says which: "Clean up expired client secrets".

### 10.7 Deleting a client secret that still works

**Not in this design** (D20). The owner isn't sure they want it, and it's a different risk:

- An expired client secret can break nothing. A working one can take an application down the moment it's deleted, and Lookout can't see what uses it.
- It should never be a bulk action. It would want what forced Clean up has: one at a time, the app registration's name typed.
- If the owner wants it later, it's one row action, "Delete client secret…", on an unmanaged working one, and its own issue. Nothing here gets in its way: it would call the same delete, with a different check and a different dialog.

### 10.8 How it relates to #377 and #401

- **#377, deleting a Rotation binding**, leaves the binding's client secrets in Entra, unmanaged, and says of its superseded ones "Lookout no longer deletes it when it expires". Each then becomes an Expired client secret that nothing removes. **This is what removes it.** `delete-binding.md`'s own "unsure of" says they may be loud afterwards; with #400, the answer is one press. The same goes for what a released app registration, or a deleted Team, leaves behind.
- **#401, checking the Key Vault secret's `lookout-key-id` tag before a Clean up**, is about a *superseded* client secret that may still be valid and that a vault may still be serving. **It doesn't apply here.** An Expired client secret has no binding, so no vault to read; and a vault serving an expired value is already broken, whether or not the client secret is deleted. The two share only the last step, the delete. If #401 is built, its check goes in the forced Clean up's path and the scheduled one's, not in this one's.
- **Neither changes what a bulk action may do.** Forced Clean up stays one at a time (§2).

## 11. Accessibility, and phone width

### 11.1 Keyboard and screen readers

- **Each box is a real checkbox**, named for its row: "Select Payroll API". The heading's is named "Select all 25 shown", and is `aria-checked="mixed"` when some are ticked.
- **The count is announced.** A `role="status"` line, always in the page and empty while nothing is selected, says "3 selected", "All 25 shown are selected", "All 886 that match are selected", "Selection cleared". `ListStatus` stays in the page for screen readers while the bar covers it, so the list's own count isn't lost.
- **The bar is a `role="toolbar"`** named "Actions for the selected app registrations", the next thing after the filters in Tab order and before the table. One Tab stop, with the arrow keys between its buttons.
- **Focus doesn't move when the bar appears.** The person is in the table, choosing. It moves only when they go to it.
- **No shortcut is bound.** Escape belongs to dialogs and menus, and Ctrl+A to the browser. `Clear` is a button.
- **The dialog** is the Dialogs rule: focus to its first field, or to `Cancel` when it has none and the verb deletes, so Enter doesn't delete. It returns to the bar's button on Cancel, and to the table's heading once the action starts, as the bar has gone.
- **The progress line** is `role="status"`, and says its count when it changes by a tenth, not every 2 seconds. Its result is an alert only if something failed.
- **Colour is never the only sign.** A selected row has its ticked box, and each outcome `Pill` its word.
- **Contrast.** The bar and a selected row use pairs that are already tested: `--fg` and `--fg-2` on `--surface`, `--fg-3` on `--surface-2`, `--danger` on `--surface`. The box is the existing `Checkbox`'s (`components/ui/Field.tsx:149`): the browser's own, 16px, with `accent-color: var(--accent)`, so its border and tick are the browser's and follow the theme. No pair is added.

### 11.2 At 390px

Mockup frames 2 and 7.

- **The box sits beside the name**, at the top of the row's block. Its target is 40px wide and the block's height.
- **The bar is two lines**: the count and `Clear`, then the actions. With more than two actions, the first is a button and the rest are behind one `More` menu, with the one that deletes last in it.
- **It sticks under the top bar**, as at any width.
- **"Select all 886 that match" wraps** to its own line under the count.
- **The dialog's buttons stack**, the verb first, as `settings-save.md` §4.10 has it. A table in a dialog becomes blocks.
- **The result page's table** puts the outcome `Pill` and its line under the name.
- Nothing scrolls sideways: the box column is 40px taken from the name's column, which is the one that gives (`ui-review-at-scale.md` §6.1).

## 12. The wording for `direction.md`, and GLOSSARY

**§3, Page rules**, first paragraph: add "Selection and bulk actions" to the list of rules to read.

**§3, a new section "Selection and bulk actions", after Tables** (after "Lists and search", once that's there):

> ### Selection and bulk actions
>
> A table that pages, and has a row action that means the same on every row, lets a person select rows and act on them together. A table that's small by nature has no boxes.
>
> - **Selecting.** The table's first column is a 40px box, named for its row ("Select Payroll API"). The heading's box selects the rows shown, and is a dash when only some are ticked. Shift and a click ticks the rows between. Every row has a box, whatever can be done to it. A selected row is `--surface-2`.
> - **The selection bar** (`SelectionBar`) takes the status line's place while anything is selected: the count, `Clear`, and one action group of small buttons, the one that deletes last, as a red ghost. The row is 40px tall with or without it, so the table doesn't move. It's `--surface` with a `--border-strong` border, sticks under the top bar, and has no primary. An action is there only if it applies to a selected row, each ends in "…", and one that applies to fewer says so ("Claim 12 of 15…"). Nothing in it is disabled.
> - **All that match.** Once every shown row is ticked, the bar offers the rest by number: "All **25** shown are selected. Select all 886 that match". The selection is then the list's search and filters, less any row unticked after, and is worked out by the server when the action is chosen. It's never offered for more than 1,000 rows, which is the most one action takes.
> - **A change of search, filter, sort or page size clears the selection**, and so does leaving. Show more keeps it. It's not in the URL and never comes back with Back (Back and Forward): it's what you were doing.
> - **A bulk action always asks**, in a `Dialog`: its title is the verb and the number it will act on ("Claim 12 app registrations"), then one paragraph of consequence with the numbers, any fields, and the rows that are skipped, counted by reason. The verb repeats the count. One whose single action asks for a name to be typed asks for a phrase with the count in it ("delete 3 Teams").
> - **Rows the person can't act on are skipped, with the reason**, in the dialog before and in the result after. They're never unselectable, the action is never refused for them, and they're never dropped silently.
> - **It's one request.** The server stores the rows and the worker does each one as the person, with its own check, outcome and audit entry. A row that fails doesn't stop the rest, and nothing is undone.
> - **Progress** is a `Callout` above the table, in a `role="status"` region, with the count, "See each result" and `Stop`. It becomes the result when the action ends, and stays until dismissed. Each row's outcome is on the action's result page.

**§3, Tables**, after the sentence about `ListStatus`: "On a table with selection the line is 40px tall, and the selection bar takes its place while rows are ticked (Selection and bulk actions)."

**§3, Dialogs**, in "Used for": add "and every bulk action".

**§3, Back and Forward**, in "What you were doing is never restored": add "a selection".

**§3, Detail page layout**, the app registration page's paragraph, after "Create a Rotation binding (primary, while its tab is open)": add "Clean up expired… (red ghost, while Client secrets is open and two or more can be cleaned up)". And in the Client secrets sentences: "An expired, unmanaged row has Clean up under its Pills, as a superseded one has."

**GLOSSARY.md:**

> **Bulk action**:
> One action a person applies to several rows of a table at once, such as claiming 40 app registrations. Lookout does each row on its own, as that person: its own check, its own outcome and its own audit entry. A row the person can't act on is skipped, with the reason.
> _Avoid_: Batch, mass action, multi-edit

> **Cleanup**:
> Deleting from its app registration a client secret that's finished with: a superseded one, on schedule when it expires or on demand as a **Forced cleanup**, or an Expired client secret, when a Team owner or Organization admin asks.

And **Expired client secret** gains: "A Team owner of the claiming Team, or an Organization admin, can clean it up from Lookout where its Entra tenant's write mode allows."

## 13. Slices

One pull request each, in this order.

| # | Slice | Size | Closes |
|---|---|---|---|
| 1 | **Clean up expired, on one app registration.** The function of §10.4, its job and its endpoint. The row's `Clean up`, the tab's `Clean up expired…`, the dialog. Audit, GLOSSARY, `direction.md`'s two sentences. No selection, no bulk | M | #400's first half |
| 2 | **Bulk actions on the server.** The two tables, the six endpoints, the `bulk` queue, the per-tenant budget, the purge, the audit entries. One action: `app_registrations.clean_up_expired`, calling slice 1's function. The master list's parameters parsed in one place for the list and for a selection. Nothing a person sees | L | |
| 3 | **Selection in the web app.** `Table`'s box column, `useSelection`, `SelectionBar`, the confirm dialog, the progress line, the result page, in the gallery. On the three app registration lists, with Clean up expired. `direction.md`'s new section | L | #400 |
| 4 | **Claim, in bulk.** The action, its dialog, the ownership estimate from the mirror, the "Request the rest" step on the result page | M | |
| 5 | **Request, in bulk.** One justification. The notifier sends one email for a bulk action's events. The budget counts it once | M | |
| 6 | **Requests: Approve, Deny and Cancel in bulk.** Selection on To decide and Yours. One email for each Team | M | |
| 7 | **Teams: Delete in bulk.** Selection on Teams, the typed phrase, the table of what goes | M | |
| 8 | **Members.** Remove from a Team, Remove from the Organization, Revoke and Resend Invitations | M | #399 |

- **Slice 1 needs nothing else**, and can ship first, alone.
- **Slice 3 needs `ListFoot` and `usePagedList`** from `lists-at-scale.md`'s slice 1, since "the rows shown" is theirs. Slices 6, 7 and 8 need that proposal's slices for Requests, Teams and Members, which is why they're last.
- Slices 4 to 8 each add an action to what 2 and 3 built, and don't depend on each other, except that 6 should follow 5.

## 14. Tests for the builder

**Go**

- **Clean up expired, against the fake Graph** (`azure/fakegraph.go`): it deletes an unmanaged expired one; and never a current, superseded, pending, orphaned or exempt one, one with an unresolved attempt's name, one on a connection's app registration, one with no expiry, one that expires in a minute, or one that expired after the person confirmed. A table-driven test with a row for each line of §10.2.
- The live read wins: a client secret the mirror says expired and Entra doesn't list is counted as gone; one the mirror doesn't have and Entra lists as expired is deleted.
- Who: a Team owner of the claiming Team may; a Team member, another Team's owner and a plain member may not; only an Organization admin may on an unclaimed one. Add each to `rolematrix_test.go`.
- Write modes: Tenant-wide, Owned-only with and without ownership, Read-only, Insufficient. As `writescope_test.go` does for rotation.
- One audit entry for each client secret, with the person as actor. `audit_completeness_test.go` knows the new actions.
- A delete that fails partway leaves the rest, records why, and a second run deletes only what's left. A delete whose answer is lost is retried and counts "not there" as done.
- **Bulk actions:** prepare stores exactly the list's rows for a query, with `except` left out; a second Organization's rows can never be selected (`isolation_test.go`); a query's selection equals what the list endpoint returns for the same parameters, row for row.
- Start is idempotent: two concurrent starts queue each row once. A prepared action older than 15 minutes answers 409. Over 1,000 rows answers 422.
- Each row is authorized as the person, now: revoke their Team owner role mid-run and the remaining rows fail with that reason.
- Stop leaves done rows done and marks the rest. A job delivered twice does the work once.
- The budget: a spent tenant budget snoozes the job and doesn't fail it; a 429 pauses the tenant's budget for `Retry-After`. Checked with the fake clock, not the wall clock.
- Rotations aren't delayed: with 1,000 bulk rows queued, a rotation job starts at once (`jobtimeouts_test.go`'s shape).
- A bulk Request records one email to the admins and takes one from the budget. A bulk Approve records one for each Team.
- Only the starter and Organization admins can read a bulk action; anyone else gets 404.
- Nothing a row records can hold a client secret's value (`secret_leak_test.go`).

**Web, unit**

- `useSelection`: ticking, the heading's three states, Shift range, all-that-match with exceptions, cleared by a change of query and kept by Show more and by a reload.
- `SelectionBar`: each state of §4.1; an action that applies to none isn't there; the count on a button; no count when all that match.
- The confirm dialog: the counts from the server, the skipped block, no verb when nothing can be done, the typed phrase.
- The progress line: running, each ending of §9.2, Stop.
- The Client secrets tab: `Clean up` on expired unmanaged rows only; the tab's action at two or more; neither where Lookout can't write, and the line that says why.
- `tokens.test.ts` needs nothing: no token is added.

**e2e**

- A new `web/e2e/bulk.spec.ts`, seeded with 60 app registrations, 30 of them with expired client secrets, in a Tenant-wide and a Read-only Entra tenant:
  - Tick three, the bar says so, and the table hasn't moved (the first row's `y` is unchanged).
  - The heading's box, then "Select all 30 that match", then Clean up expired: the dialog's counts, the skipped Read-only rows, confirm, the line counts up, the result page lists every row, and the list's status line falls.
  - Changing the search clears the selection. Back never restores one (`history.spec.ts`).
  - Stop midway: the done rows stay done.
  - As a Team owner: the rows of another Team are skipped with the reason.
  - At 390px and 320px the list, the bar and the dialog don't scroll sideways.
  - Keyboard only: Space ticks, Tab reaches the bar, Enter in the dialog doesn't delete.
  - axe on the list with the bar, on each dialog, and on the result page, in both themes.
- `components.spec.ts`: `SelectionBar`, the box column and the progress line in the gallery, screenshotted in every scheme and both themes.

**At scale, by hand, before closing #400:** on the demo, select all 886, clean up, and check that a rotation started meanwhile isn't delayed and that the Graph client's throttling count stays at zero.

## 15. Decisions for the owner

| # | Decision | Recommended | Other options |
|---|---|---|---|
| D1 | Where the ribbon is | **In the status line's place above the table**, sticking under the top bar while rows are selected (§3, B) | In the table's heading row (A). A bar at the bottom of the window (C). A command bar that's always there, disabled until something is ticked (D) |
| D2 | What select all means | **Two steps: the heading's box selects the rows shown, then "Select all 886 that match" selects every row that matches the search and filters, loaded or not** (§4.1) | One step: the box selects all that match at once. Or only the rows shown, with no way to the rest |
| D3 | A change of search, filter or sort | **Clears the selection** (§4.3) | Keeps it, so rows can be gathered across several searches, with "5 selected, 3 not shown" |
| D4 | Rows the person can't act on | **Can be ticked, and are skipped with the reason**, in the dialog before and the result after (§6) | Their boxes are disabled. Or the action is refused until they're unticked |
| D5 | How it's sent | **One request; the server stores the list and the worker does each row**, for every bulk action (§8.1, C) | A request for each row from the browser (A). One request that does everything before it answers (B) |
| D6 | A row that fails | **The others go on, nothing is undone, and "Try the failed ones again" takes only those** (§8.5) | All or nothing, which can't hold for anything that calls Entra |
| D7 | The most rows in one bulk action | **1,000** (§4.2) | 200, to keep a mistake small. No limit |
| D8 | Which tables get it | **The app registration lists, Requests, Teams, a Team's members, Members and Invitations** (§2) | Only the app registration lists and Requests, which are the owner's first examples and slices 1 to 6 |
| D9 | Release in bulk | **Not now.** It deletes every Rotation binding on each app registration | Add it to a Team's App registrations tab, with a typed phrase as for Teams |
| D10 | Confirming a bulk action whose single action asks for a typed name | **A table of what goes, and one phrase with the count: "delete 3 Teams"** (§7.3) | Type each name. Or no bulk for such actions at all |
| D11 | A bulk Request, against the 10 Requests an hour | **Counts once, and emails the Organization admins once** (§8.7) | Each row counts, so a bulk Request stops at 10. Or a separate, larger budget |
| D12 | Emails from a bulk action | **One for each recipient, for the whole action** (§8.7) | One for each row, as the single actions send today |
| D13 | Where a result lives | **The line above the table, and a result page that the audit log links to. Rows kept 30 days. No list of bulk actions** (§9) | Only a dialog, lost on leaving. Or a "Bulk actions" page in the sidebar |
| D14 | Stopping one | **`Stop`, at once, with no question. Done rows stay done** (§9.1) | No Stop: once confirmed it runs to the end |
| D15 | Which client secrets Clean up expired deletes | **Expired client secrets only, as GLOSSARY defines them: unmanaged, expired, still in Entra** (§10.2) | Also an orphaned one that has expired, under Report only |
| D16 | An expired client secret that's exempt | **Left alone, and the row says so.** Remove the exemption first | Cleaned up like any other: it's dead either way |
| D17 | A grace period | **None.** It qualifies once it has expired; never before (§10.2) | Only 7, or 30, days after it expired, in case someone is still looking for it |
| D18 | Who may clean up | **Team owners of the claiming Team, and Organization admins. On an unclaimed app registration, Organization admins only** (§10.3) | Claimed app registrations only, so an admin claims first |
| D19 | Where Lookout can't write (Read-only, or Owned-only without ownership) | **Skipped in bulk with the reason; not offered on the app registration's page, which says why** (§10.3) | Offered and refused, with the reason in an error |
| D20 | Deleting a client secret that still works | **Not in scope.** If wanted later: one at a time, with the name typed, as its own issue (§10.7) | Add it now as a row action |
| D21 | Confirming Clean up expired | **A dialog that lists or counts them. Nothing typed** (§7.3) | The app registration's name typed, as forced Clean up asks |
| D22 | Email when expired client secrets are cleaned up | **None.** It's in Activity and counted in the next digest (§10.4) | A Deleted email to the Team, as for a superseded one |
| D23 | The word | **"Clean up"**, with GLOSSARY's Cleanup widened (§10.6) | "Delete expired client secrets", keeping Cleanup for superseded ones |
| D24 | On an app registration's Client secrets tab | **`Clean up` on each expired row, and `Clean up expired…` in the header for two or more** (§10.5) | Only the header's action, with a box for each in its dialog |
| D25 | Bulk actions that never call Entra, such as an admin's claims | **Go through the worker too**, for one mechanism (§8.1) | Done in the request, so they're instant and have no progress line |
| D26 | How far to go | **All eight slices** | Slices 1 to 3, which close #400 and prove the mechanism. Or 1 to 6, the owner's own examples less Teams |

## 16. Unsure of

- **Entra's write limits.** I didn't look up Microsoft Graph's current throttling numbers for app registrations, and didn't call Entra. 60 app registrations a minute for a tenant is a cautious guess that the code makes easy to change. Slice 2 should try it against a test tenant (`live_cleanup_test.go` has the shape) and watch the throttling count.
- **Whether a client secret's expiry can change in Entra.** I believe a client secret's end date can't be edited once it's created, so an expired one stays expired. *(Inference, from memory of Graph's `addPassword` and `removePassword`; I didn't check the documentation.)* The design doesn't lean on it: the worker reads Entra live and goes by the date it finds.
- **"An expired client secret can't sign in."** The dialog says so. It's true of Entra's token endpoint as I understand it. If any Microsoft service honours an expired one, the wording is wrong, though deleting it would then be the right thing to do anyway.
- **Unclaimed app registrations (D18).** Letting an Organization admin's press write to an app registration no Team claims is new. I think it's right for dead credentials, and it's bounded by the write mode, but it's the one place this design widens where Lookout writes.
- **Exempt and expired (D16).** I've read an exemption as "hands off". The owner may read it as "don't rotate it, and don't nag", in which case cleaning up is welcome and D16's other option is right. 25 of the 1,003 are exempt *(measured)*, so it's a small set either way.
- **What a superseded client secret reads as after #377.** `client_secrets.superseded` is a stored flag (`db/migrations/00021_superseded_client_secrets.sql`). §10.8 assumes that deleting a binding clears it, as `delete-binding.md` §5 says ("They stop reading Superseded"). If #377 leaves it set, those client secrets never count as Expired and this design wouldn't reach them.
- **The 16px taller status line** (D1). On a page with several tables with selection it adds up. If it reads as a gap, the bar can instead overlay the line and the table's first 16px, which moves nothing either but covers the top of the heading.
- **A job for each row, or one job for the whole action.** I chose a job a row, as cleanups are queued today, for River's own retries. One job that walks the list would make pacing simpler and Stop trivial. A builder who finds a thousand inserts at `start` slow should say so.
- **One email for a bulk action** (§8.7) is the largest unknown in size. The notifier sends an event an email today. I sized slice 5 as M on the strength of the digest already building one email from many events, without reading how much of that can be shared.
- **The result page's place.** A page with no list that leads to it is unusual here. I think the line and the audit log are enough, and D13 has the alternative.
- **Selection inside a form with unsaved changes.** No table that gets selection is in a form with a save bar today, so the bar at the top and the save bar at the bottom never meet. If one ever is, a bulk action is an action: it runs from its dialog and leaves the unsaved changes as they were (`settings-save.md` §5).
- **The first check's cost on a big selection.** Preparing 1,000 rows is one query and 1,000 inserts. I expect well under a second, and didn't measure it.
- **The mockup** stands a script in for the server. Its counts are made up to match the demo's, and its "Entra" is a timer.
