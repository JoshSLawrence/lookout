# Bulk actions, and cleaning up expired client secrets

**Status: decided by the owner on 29 Nov 2026 (§15).** D1 to D29 are decided: D7, D18, D27 and D29 changed, the rest as recommended. One recommendation, D30, is recorded for the owner to change if they wish. Design for #399 and #400. Slices 1 (§10.9), 2 (§8.9), 3 (§9.4), 4 (§8.10), 5 (§8.11), 6 (§8.12), 7 (§8.14) and 8 (§8.13) are built: all eight.

**Mockup:** [`bulk-actions/mock.html`](bulk-actions/mock.html). Open it in a browser. It follows the system theme and has a Light and Dark control. Its first frame works: tick rows, tick the heading's box, press "Select all 886 that match", press an action, confirm it, and watch it run. It also runs the owner's workflow of §10.3: search, select all that match, claim for a Team, clean up. The rest shows the selection bar state by state, the confirm dialogs, the result page, one app registration's Client secrets tab, two more tables, 390px, and the alternatives.

Code references are `path:line` at `0046d5dc` (`origin/main`); web paths are under `web/src/`, server paths under `server/internal/`. Figures marked *measured* are from the local scale demo's database, read with a read-only query, or, in §4.2, from a throwaway PostgreSQL 17.12, the demo's version, loaded with made-up rows. A sentence marked *(inference)* is my reasoning, not something I read or measured.

It builds on three proposals, and uses their words: lists at scale (#390–#394, `lists-at-scale.md`, approved, with its page size becoming 25, 50 or 100 a table), settings save (#388, `settings-save.md`, approved) and the UI review at scale (#395–#398, `ui-review-at-scale.md`, awaiting the owner).

## 1. Summary

**The owner's three questions, answered first.**

1. **What does select all mean with a search applied?** The box in the table's heading selects the rows shown. A link then offers the rest: "Select all 886 that match". Pressed, the selection is every row that matches the search and the filters, loaded or not, and the bar says so with the number. It's two steps so that nobody acts on 886 rows by pressing one box above 25. There's no limit on how many: select all selects all (§4).
2. **What happens to rows I can't act on?** They can be ticked, and they're skipped, never refused as a whole and never silently. The confirm dialog counts them and says why before anything happens ("Claim 12 of 15. 3 are skipped: 2 already claimed, 1 is a connection's"), and the result lists each one with its reason (§6).
3. **Is it 100 requests, or one?** One. The browser sends one request that names the rows, or the search and filters. The server works out the list, checks each row, and stores it. The worker then does each row on its own: its own permission check, its own outcome, its own audit entry. The browser only watches the count (§8).

**Recommended:**

- **A selection bar** takes the place of the table's status line while rows are ticked, so nothing moves. It has the count, Clear, and the actions that apply (§3, option B).
- **Every bulk action is the same three steps**: a dialog that says exactly what will happen and what's skipped, and asks for a phrase with the count to be typed; a line above the table that counts progress and can be stopped; and a result page that lists every row (§7, §9).
- **A row that fails doesn't stop the others**, and nothing is rolled back. "Try the failed ones again" takes only those (§8.5).
- **First tables** (§2): the three app registration lists (Clean up expired, Claim, Request), Requests (Approve, Deny, Cancel), Teams (Delete), a Team's members and Members (Remove), Invitations (Revoke, Resend).
- **Clean up expired client secrets (#400)** deletes exactly what GLOSSARY calls an Expired client secret: unmanaged, expired, still in Entra, on an app registration a Team has claimed. It never touches one a Rotation binding has, a superseded, pending or orphaned one, or a connection's. Entra is read live before each delete (§10).
- **No general deletion** of a client secret that still works (§10.7).

**The plan:** eight slices (§13). The first three close #400.

**At the demo's scale** *(measured)*: 5,000 app registrations, 3,487 of them claimed, 13,662 client secrets. **1,003 expired client secrets on 886 app registrations**, at most 5 on one. 689 of them are on 612 claimed app registrations, which Clean up reaches; the other 314 are on 274 unclaimed ones, which are claimed first (§10.3). 25 are exempt. Six Entra tenants: four Tenant-wide, one Owned-only, one Read-only. 80 claim requests are pending.

**At 10,000 rows** *(measured, §4.2)*: the list is worked out, checked and stored by one request in about 0.15 s, takes 3.3 MB while it's kept, and is paced against Entra's write limit, which makes 10,000 app registrations' worth of deletes about 40 minutes.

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
| Clean up expired | Its phrase | Yes: one read and up to 5 deletes an app registration | Yes | None (D22) |
| Claim | A Team, and its phrase | No. A Team owner's Entra ownership is checked against Lookout's mirrored owners (§8.6, ADR-0004) | No: Release | The Teams whose pending requests it decides |
| Request | A Team, a justification and its phrase | No | No: Cancel | Every Organization admin, once (§8.7) |
| Approve, Deny | A reason, optional as today, and its phrase | No | Approve: Release. Deny: request again | The Team's owners, once for each Team |
| Cancel a request | Its phrase | No | Request again | None |
| Delete a Team | A typed phrase | No | Yes | None today |
| Remove a member | Its phrase | No | Add them again | None today |
| Revoke, Resend an Invitation | Its phrase | No | Invite again | Resend: the invited address |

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

### 4.2 No limit

**"Select all 5,000 app registrations" selects all 5,000.** There's no most a bulk action takes, and no message asking for a narrower search (D7, changed: the first version of this proposal stopped at 1,000).

A large action is safe because of what the rest of the design already does:

- **One stored list.** The list is worked out and written by the database in one statement. The server never holds it in memory, and what was confirmed is exactly what runs (§8.2).
- **Paced work.** The worker takes rows as fast as Entra's write limit allows and no faster, on a queue of its own, so rotations and syncs aren't delayed (§8.4, §8.6).
- **Exact counts first.** The dialog says how many will be acted on, how many are skipped and why, and about how long it will take (§7.4).
- **A typed phrase**, with the count in it, before any bulk action starts (§7.3).
- **Stop**, which halts within one row (§9.1).

**What 10,000 rows looks like**, end to end. *Measured* on a throwaway PostgreSQL 17.12 with 120,000 app registrations in the Organization and 2.7 client secrets each, on one laptop: read them as sizes, not promises.

| Step | At 10,000 rows | At 100,000 |
|---|---|---|
| **Prepare**: work out the rows a search matches, check each one's claim, write mode and expired client secrets, and store the list. One request, one `INSERT … SELECT` | 0.15 s (110 to 147 ms over 5 runs) | 1.1 s |
| **Stored**, with its indexes, until it's purged | 3.3 MB | 33 MB |
| **The counts** the progress line reads | 1.1 ms | |
| **A page of 25 results**, filtered, from the middle of the list | under 0.1 ms | |
| **The worker's own bookkeeping**: take the next waiting row, record its outcome | 0.08 ms a row | |
| **Purge**, 30 days after it ends: one `DELETE` | 2 ms | 21 ms |
| **The work itself, when it calls Entra**: 300 writes a minute for each Entra tenant (§8.6) | Clean up expired on 10,000 app registrations with the demo's 1.13 expired client secrets each is 11,300 deletes: **about 40 minutes** in one Entra tenant, less when they're spread over several | |
| **The work itself, when it doesn't**: an Organization admin's claims, approving requests | A short transaction a row. About a minute *(inference: I didn't run 10,000 claims)* | |

**No hard ceiling is proposed**, because nothing here has a cliff: 100,000 rows prepare in a second and store in 33 MB. What bounds a bulk action in practice:

- **The list.** The longest lists in the demo are Members at 9,999 and app registrations at 5,000.
- **Rows ticked by hand** are sent as IDs in a request of at most 1 MB (`httpapi/body.go:13`), which is about 25,000 IDs. "All that match" is sent as the search and filters, so it isn't bounded by that.
- **Three bulk actions running at once** for one Account (§8.2). That's a limit on how many, not on how large.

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
| As the dialog opens | The server, from the database only | The person's roles and each row's state, now, and for a Team owner's Claim, the mirrored Entra owners | The dialog's exact counts, and the skipped rows by reason |
| As each row is done | The worker, in the transaction that changes it | The same, again, and Entra where the action needs it | **The one that counts.** It's the same function the single action calls, as the person, with the roles they hold at that moment |

The worker never has more authority than the person. Someone who stops being a Team owner while their bulk action runs sees the remaining rows fail with that reason.

### 6.3 The reasons

One line each, in the dialog and the result. Each says what to do when there's something to do.

| Action | A row is skipped because | The line |
|---|---|---|
| Claim, Request | A Team claims it | "Already claimed by Billing" |
| | It's a connection's | "A connection’s app registration can’t be claimed" |
| | It's gone from Entra | "Deleted in Entra" |
| Claim, by a Team owner | The person isn't among its Entra owners in Lookout's copy | "You aren’t one of its Entra owners, as of the last sync. Request it instead." |
| | Lookout's copy of its Entra tenant's owners isn't fresh (§8.6) | "Lookout’s copy of its Entra owners is out of date. Try again after the next sync." |
| Request, as it runs | The Team already asked | "The Payments Team already has a pending request for it" |
| Clean up expired | Nothing on it has expired | "No expired client secrets" |
| | The person doesn't manage its Team | "Claimed by Billing. Only its Team owners and Organization admins can clean it up." |
| | No Team claims it | "Not claimed by a Team. Claim it first." |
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
5. **The phrase**: one field, last, "Type **claim 12 app registrations for Payments** to confirm" (§7.3).
6. **Footer:** `Cancel`, then the verb with its count: "Claim 12 app registrations" (primary), or "Delete 668 client secrets" (danger-solid). The verb can't be pressed until the phrase is typed, as Delete Team's can't until its name is.

While the server works the counts out, the dialog shows its title without a count and skeleton lines, for about a second.

If nothing can be acted on, there's no verb: "None of the 15 selected can be claimed", the reasons, and `Close`.

### 7.2 The words

**Clean up expired, from a list:**

> **Clean up expired client secrets**
>
> Lookout deletes 668 expired client secrets from 596 app registrations in Entra. None of them can sign in any more, so nothing that works today stops working. This can’t be undone.
>
> About 2 minutes. You can leave this page while it runs.
>
> **290 of the 886 selected are skipped**
> - 274 · Not claimed by a Team. Claim it first.
> - 9 · Lookout can only read Fabrikam (Read-only)
> - 4 · Its expired client secrets are exempt
> - 3 · Lookout isn’t one of its Entra owners (Owned-only)
>
> Type **clean up 668 expired client secrets** to confirm `……`
>
> `Cancel` · `Delete 668 client secrets`

**Claim**, for a Team owner who isn't an Organization admin:

> **Claim 9 app registrations**
>
> Lookout’s last sync, 6 minutes ago, has you as an Entra owner of these 9, so they’re claimed for the Team directly. You can request the others afterwards.
>
> Team `Payments ▾`, chosen: the field starts empty
>
> **6 of the 15 selected are skipped**
> - 3 · You aren’t one of its Entra owners, as of the last sync. Request it instead.
> - 2 · Already claimed by another Team
> - 1 · A connection’s app registration can’t be claimed
>
> Type **claim 9 app registrations for Payments** to confirm `……`
>
> `Cancel` · `Claim 9 app registrations for Payments`

For an Organization admin the paragraph is "They’re claimed for the Team directly. Pending claim requests for them from other Teams are denied.", and nobody's ownership is checked.

**Request:**

> **Request 6 app registrations**
>
> Organization admins get one email about all 6, and decide each one.
>
> Team `Payments ▾`
> Justification `One reason for all of them…`
>
> Type **request 6 app registrations** to confirm `……`
>
> `Cancel` · `Request 6 app registrations`

**Approve** and **Deny**: "Approve 40 requests", "Each Team’s owners are emailed about their Team’s requests once it’s done." (as built: a Team gets an email for each thing said of its requests, §8.12), a Reason field, optional as today, and "Type **approve 40 requests** to confirm".

### 7.3 The phrase

**Every bulk action asks for a phrase to be typed before its verb can be pressed, whatever the action and however many rows** (D27, changed: I had proposed it only above 1,000 rows, and the owner asked for one experience at every size).

- **The phrase is the verb, the count and the noun**, in the words of the dialog's own button, so it can't be typed from habit: the count is different every time. A Claim's names the Team too, as it's chosen, so the Team can't be the wrong one by habit either; no Team is chosen for the person, and until one is there's no phrase to type. The server checks it against the Team that `start` is sent.

| Action | The phrase |
|---|---|
| Claim, Request | "claim 9 app registrations for Payments", "request 6 app registrations" |
| Clean up expired | "clean up 668 expired client secrets" |
| Approve, Deny, Cancel | "approve 40 requests", "deny 40 requests", "cancel 5 requests" |
| Delete Teams | "delete 3 Teams" |
| Remove members | "remove 12 members" |
| Revoke, Resend | "revoke 8 Invitations", "resend 8 Invitations" |

- **The count is what will be acted on**, the number in the title and on the verb, not the number selected.
- **It's forgiving about how it's typed.** Capitals, extra spaces and the comma in "9,112" don't matter. The words and the number do.
- **It's the dialog's last field**, under the skipped rows, so the person has read past them. Its label is the instruction: "Type **claim 9 app registrations for Payments** to confirm". The verb is disabled until it matches, and Enter in the field presses the verb once it does.
- **The server checks it too.** `start` takes the phrase as `confirm`, and answers 422 `confirmation_mismatch` if it isn't the one for the count it stored.
- **It starts at two rows.** A bulk action that will act on exactly one row asks what the single action asks: nothing for Claim, Request and Clean up expired, and the Team's name for Delete.

**Single actions don't change.** Clean up expired on one app registration types nothing (D21). Delete Team, on a Team's page, still asks for its name. The forced Clean up of a superseded client secret still asks for the app registration's name.

**An action that already asks for a name** gets one more thing in bulk, the table of what goes (D10). Deleting one Team asks for its name because it releases every claim and deletes every Rotation binding the Team has, so a bulk delete lists each Team with what it takes with it:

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

The table scrolls inside the dialog past eight rows.

### 7.4 A long run

With no limit (§4.2), the dialog says about how long the work will take, when that's more than a minute, on a line of its own under the consequence:

> About 40 minutes. You can leave this page while it runs.

- It's worked out when the dialog opens, from what the server just counted: the writes each Entra tenant needs, at the pace of §8.6, taking the slowest tenant, since tenants are worked side by side.
- It's rounded to what a person would say: "About 2 minutes", "About 40 minutes", "About 3 hours".
- An action that doesn't call Entra has no line. It's done in seconds, or about a minute at 10,000 rows. Only Clean up expired calls Entra (§8.6).
- The progress line then counts down from it (§9.1).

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
| `POST /bulk-actions/{id}/start` | **Starts** it. Body: what the dialog asked for (`teamId`, `justification`, `reason`, `confirm`). Queues its one job and answers 202. Starting one that's already started answers 200 with its state and starts nothing |
| `GET /bulk-actions/{id}` | Its state and counts: `total`, `skipped`, `waiting`, `done`, `failed`, `notStarted`. The progress line asks every 2 seconds for the first minute, then every 10 |
| `GET /bulk-actions/{id}/items?outcome=&limit=&cursor=` | Its rows, paged as every list is: the object's ID and name, its outcome, its reason |
| `POST /bulk-actions/{id}/stop` | Stops it. Rows not yet started are marked so. Rows done stay done |
| `GET /bulk-actions?mine=true&status=running` | What the person has running, so a page can show its progress line after a reload |

- **Actions** are named for their table: `app_registrations.clean_up_expired`, `app_registrations.claim`, `app_registrations.request`, `requests.approve`, `requests.deny`, `requests.cancel`, `teams.delete`, `team_members.remove`, `members.remove`, `invitations.revoke`, `invitations.resend`.
- **`query` is the list endpoint's own query string**, as an object. The server parses it with the function the list endpoint uses and runs the same query, so "all that match" is the list's rows by construction, with the list's own rules about who may see what.
- **Why prepare and start are two requests.** The list can change between the dialog opening and the verb being pressed. With the list stored when the dialog opens, **what was confirmed is exactly what runs**: not one row more. The other way, sending the selection again on confirm, could act on 887 after showing 886.
- **A prepared one that isn't started is deleted after 15 minutes.** Starting it later answers 409 `bulk_action_expired`: "This was prepared more than 15 minutes ago, and the list may have changed. Close this and choose the action again."
- **Who may read one:** the person who started it, and Organization admins. Anyone else gets 404, as for anything that isn't theirs.
- **Preparing is one statement in the database**, however many rows: 0.15 s for 10,000 *(measured, §4.2)*. There's no "too many rows" refusal.
- Other refusals, each saying what to do: 429 `bulk_actions_running` ("You have 3 bulk actions running. Wait for one to finish, or stop one."); 422 `confirmation_mismatch` ("That isn’t the phrase for this action. Type “claim 9 app registrations for Payments”.").

### 8.3 What's stored

Two tables.

- **`bulk_actions`**: the Organization, the Account, the action, what the dialog was given, the query it came from (for the result page's line, and the audit entry), its status (`prepared`, `running`, `stopped`, `finished`) and its times.
- **`bulk_action_items`**: a row for each object. Its place in the list; its ID and its **name as it was**, so the result page still reads after a Team is deleted; its Entra tenant, where the action calls Entra; its state (`skipped`, `waiting`, `running`, `done`, `failed`, `not_started`); a reason code and a message; how often it was tried and when it may be tried again; and what was done, such as the key IDs deleted.

**How much.** 10,000 rows are 3.3 MB with their indexes *(measured)*. An Organization that ran a 10,000-row action every working day would hold about 70 MB of them at any time.

**The purge.** A daily job deletes each bulk action 30 days after it ended, and its rows with it: one `DELETE`, 2 ms for 10,000 rows *(measured)*. A prepared one that was never started goes after 15 minutes. The audit entries are the lasting record (§8.8).

### 8.4 The worker

**One River job for each running bulk action, not one for each row.** With no limit, a job a row would put 10,000 jobs in the queue that mostly wait on Entra's budget, each fetched and put back again and again. Instead the rows wait in their own table, and one job works through them.

- **The job**, `bulk_action_run`, is queued in the transaction that starts the action, and is unique by the action's ID, as a cleanup job is by its binding (`bindings/cleanup.go:387`).
- **A queue of its own**, `bulk`, with 4 workers, so 4 bulk actions are worked at once. Rotations have their own queue of 25 and everything else shares 10 (`worker/worker.go:364`). A 10,000-row action can't delay a rotation or a sync.
- **What it does**, over and over: take the next waiting row, in the list's order, whose Entra tenant has budget (§8.6); do it; record its outcome. It works a few rows at once, 4 to start with.
- **It works for 2 minutes, then queues itself again** at the back, or for the moment the next budget comes back if every row left is waiting on Entra. So several long actions take turns, a deploy or a restart loses nothing, and no job runs for hours. Everything it needs to carry on is in the rows.
- **Each row**: it checks that the action wasn't stopped, loads the person's membership as it is now, and calls the action's handler. The handler is the existing service function: `claims.Claim` (`claims/claims.go:197`), `claims.Request` (`:449`), `tenancy.DeleteTeam` (`tenancy/teams.go:594`) and so on. So the permission checks, the locks and the audit entry are the single action's, not a copy. One thing differs: a Team owner's bulk Claim is given the app registration's owners from Lookout's mirror, where a single claim reads them from Entra (§8.6).
- **It needs no browser.** The action runs as the person's Account, with the roles it holds as each row is done. Their session can end, and the page can be closed.

### 8.5 A row that fails, and doing it twice

- **Each row succeeds or fails alone.** There's no rollback of the rows already done: a claim that's made stays made. All-or-nothing isn't possible for anything that calls Entra, and one rule for all is easier to trust (D6).
- **A failure that may pass**, such as Entra throttling or a timeout, is tried again 3 times, after 1, 5 and 15 minutes, while the rest of the rows go on. Then the row is `failed`, with a message that says what to do.
- **A failure that won't pass**, such as a Team that was deleted meanwhile, fails the row at once.
- **"Try the failed ones again"**, on the result page, prepares a new bulk action from the failed rows only.

**Doing it twice does nothing the second time.**

| Where it could repeat | What stops it |
|---|---|
| The verb pressed twice, or pressed again after a lost answer | `start` moves the action from prepared to running once, under a lock. The second answers 200 and queues nothing |
| The dialog opened twice | Two prepared actions. Only one is started; the other is deleted in 15 minutes |
| The job run twice, or restarted after it did a row's work and before it said so | The row has a state, and one found `done` is passed over. A row left `running` by a job that died is taken again after 5 minutes, and each handler treats "already so" as done: an app registration already claimed by that Team, a client secret Entra no longer has (`removeSuperseded`, `bindings/cleanup.go:193`), a Team already deleted |
| Two people act on the same row | The second finds it already so, and its row says "Already claimed by Payments" |
| An answer from Entra that's lost | The retry asks again. For a delete, "it isn't there" is success, once a read confirms it |

### 8.6 Entra: throttling, and a bulk Claim's ownership check

**Only one bulk action calls Entra: Clean up expired.**

**Entra's limits**, as Microsoft documents them for identity and access ([Microsoft Graph service-specific throttling limits](https://learn.microsoft.com/en-us/graph/throttling-limits)): for one app in one tenant, which is one Entra connection, **3,000 writes every 2 minutes 30 seconds**, so 1,200 a minute; and for a tenant across all its apps, 18,000 writes every 5 minutes. Reads are counted separately and are far from the limit here.

**What's there today:** the Graph client retries a write Entra says it didn't make (429, or a directory concurrency conflict), up to 5 times, waiting as long as `Retry-After` says, up to 2 minutes, and counts each throttling (`azure/graphclient.go:413`, `:445`).

**What bulk adds:**

- **A write budget for bulk, for each Entra tenant: 300 writes a minute** (D28, decided). That's a quarter of what Entra allows the connection, and leaves the rest to rotations, cleanups and self-rotation. It's kept in Postgres, as the refresh budgets are (`ratelimit`), and each delete takes one from it. A row whose tenant has none left waits, and the worker goes on with rows of other tenants.
- **A throttled answer pauses that tenant's budget** for as long as `Retry-After` says, so the other rows don't each find out for themselves.
- **Rotations come first.** They're on another queue, and they don't take from the bulk budget.

**A bulk Claim reads nothing from Entra** (D29, changed: I had proposed a live read for each row, from a budget of its own).

- **A single claim** by a Team owner who isn't an Organization admin reads the app registration's Entra owners live, within the refresh budgets (ADR-0004; `OwnersForClaim`, `entra/claimowners.go:90`). That stays as it is.
- **A bulk Claim checks each row against the owners Lookout has mirrored.** Every sync of an Entra tenant reads its app registrations' owners, every 15 minutes (`OwnersRefreshInterval`, `entra/sync.go:39`).
- **Only while the mirror is fresh**, by the rule a single claim already uses when it falls back to the mirror (`mirroredOwners`, `entra/claimowners.go:127`): the Entra tenant's last sync succeeded, and its owners were read within 17 minutes (`MirroredOwnersMaxAge`, `entra/claimowners.go:39`).
- **If it isn't fresh, those rows are skipped**, in the dialog before anything happens: "Lookout’s copy of its Entra owners is out of date. Try again after the next sync." Freshness is the Entra tenant's, so it's every row of that tenant or none.
- **It's checked again as each row is claimed**, in the claim's own transaction, so a sync that fails in between stops the rows left.
- **The audit entry says which check it was**: `ownerCheck: "mirrored"` and when the owners were read, as a single claim's entry already does when it used the mirror.
- **What it costs.** In bulk, ownership is as of the last sync, not as of the claim. Someone removed as an Entra owner in the last 15 minutes or so can still claim in bulk until the next sync sees it. That's the security side of this choice, and the owner accepted it. Someone just added as an owner can't claim in bulk until the next sync, and can claim that one app registration singly at once.
- **What it buys.** No Graph reads, so no budget, no waiting and no estimate: a Team owner's 1,000 claims are done as fast as an Organization admin's.
- **It amends ADR-0004**, in the slice that builds it (slice 4). The wording is in §12.

**How long things take:**

| Bulk action | Entra work | Takes |
|---|---|---|
| Clean up expired on the demo's 596 app registrations that qualify | 668 deletes, across 5 Entra tenants | About 2 minutes |
| Clean up expired on 10,000 app registrations, one Entra tenant | 11,300 deletes | About 40 minutes |
| A Team owner, or an Organization admin, claims 10,000 | None | About a minute *(inference)* |
| "About 3 hours" | 54,000 deletes in one Entra tenant | About 48,000 app registrations' worth, at the demo's rate |

**A worked example, from a production deployment.** The numbers are from a read-only count the owner had made; I didn't run it. About 4,400 expired, unmanaged, non-exempt client secrets, on about 4,190 app registrations, across 5 Entra tenants. About 4,350 of them are in one tenant. None of the app registrations is claimed.

| Step | Work | Takes |
|---|---|---|
| 1. An Organization admin searches, selects all that match, and claims them for a Team | About 4,190 claims. No Entra | About a minute |
| 2. From the Team's app registrations: select all, Clean up expired | About 4,350 deletes in the large tenant, at 300 a minute, and one live read for each app registration | **15 to 20 minutes** |
| | The other four tenants, some 50 deletes between them, worked side by side | Under a minute |

So the dialog would say "About 15 minutes", and the person could leave the page.

The progress line says when it's waiting on Entra: "Waiting for Entra: 412 of 596 done."

### 8.7 Email

A bulk action must not turn into a hundred emails.

- **A bulk Request emails every Organization admin once**: "The Payments Team asks for 6 app registrations", with the justification and the list. A long list names the first 20 and counts the rest, with a link to Requests. It counts **once** against the 10 Requests an hour that an Account may submit (`tenancy/membership_requests.go:41`). That budget exists because each request emails every admin (`claims/claims.go:89`); with one email, one is the honest count (D11).
- **A bulk Request has no row limit either** (D30, recommended). Limits belong where something is scarce, and each scarce thing here has its own:

  | What's scarce | What protects it |
  |---|---|
  | Entra's write limit | Pacing (D28). A Request writes nothing to Entra |
  | People's attention | One email for the whole action (D12), counted once against the budget (D11), and bulk Approve and Deny (slice 6) |
  | Lookout's server | The stored list, the 1 MB body, and three bulk actions at once for an Account (§4.2) |

  A cap would guard only against a Team owner filling To decide. One bulk Deny empties it again, and the audit log names who filled it.
- **A bulk Approve or Deny emails each Team's owners once**: "Sam Rivera approved 40 claim requests for the Payments Team."
- **A bulk Claim** emails a Team whose pending request it decided once, however many of theirs it decided.
- **How.** The recorder gets the bulk action's ID with each event. Events with the same ID, kind and recipient are sent as one email when the action finishes or stops. It's the one new thing the notifier needs, and slice 5 built it, for bulk Request and bulk Claim alike (§8.11).
- Each object still has its own audit entry.

### 8.8 Audit

- **One entry for each object**, written by the single action's own code in the transaction that changes it, with the person as its actor. Its details gain `bulkActionId`. So an app registration's Activity reads as it does today: "Avery Operator claimed billing-api for the Payments Team."
- **One entry when a bulk action starts**, `bulk_action.started`: who, the action, how many rows, how many skipped, and the search and filters it came from. Its sentence links to the result page: "Avery Operator started cleaning up expired client secrets on 596 app registrations."
- **One when it ends**, `bulk_action.finished` or `bulk_action.stopped`, with the counts.
- A row that's skipped or fails changes nothing, so it has no entry of its own. It's in the result, and in the end entry's counts.
- An object's entry is in its Team's and its own Activity as now. The two bulk entries are for Organization admins, in the audit log.

### 8.9 As built (slice 2)

Slice 2 follows §8 but for what's said here. Nothing a person sees yet: the web side is slice 3.

- **What's stored.** Migration `00071_bulk_actions.sql`: `bulk_actions`, `bulk_action_items` (§8.3), `bulk_write_budgets`, one token bucket a tenant as the refresh budgets have, and `bulk_action_id` on `expired_client_secret_cleanups`, so each cleanup's audit entry names its bulk action (`bulkActionId`, in `NotObjectIDKeys` until slice 3's result page links it). A row keeps what came of each of its client secrets by key ID, `outcomes`: deleted, failed, unconfirmed or skipped, with why, the latest for each, apart from its own progress message.
- **One parser.** The master list's query string and a selection's `query`, the same parameters as an object (`AppRegistrationListQuery`), go through one function, and `entra.MatchingSQL` turns them into the list's own filter and order. A test holds the two shapes together, and another compares the selection with the list's pages, row for row.
- **Preparing** is one `INSERT … SELECT`: each row is checked as the person from the database, with the reasons of §6.3, and waits with the Expired client secrets it has, by the mirror. A selection by ID that names none of the Organization's rows answers 404; one that names some leaves the others out.
- **Who.** Any member prepares, and reads and stops their own. Only the Account that prepared one may start it, as it runs as them: an Organization admin gets 403, anyone else 404. Organization admins read, list and stop anyone's.
- **Start** asks for `confirmPhrase` at two rows or more, "clean up 668 expired client secrets", its count the client secrets to delete, and answers 422 `confirmation_mismatch` otherwise, in §8.2's words. One whose every row is skipped answers 409 `nothing_to_do`: there's nothing to confirm. `estimatedSeconds` is the slowest tenant's writes at the budget's pace, 270 a minute.
- **A row asks once, for what it counted.** Preparing stores each row's client secrets by key ID, those it counted, which the person confirms. The first time a row is taken, it asks, as the person now, for those only, so it deletes no more than was confirmed, however long it runs: not one that expired since, nor one that was exempt, bound, orphaned or an unfinished rotation's as it was prepared and isn't now. It asks through Clean up expired's own checks, and records, in the same transaction, that it asked and each one it left, with why: exempt since, held by another cleanup, or an unfinished rotation's. It never asks again: a refusal stays final, and a row taken again, after a crash or a Stop, only does what it asked for. It asks only while its bulk action runs, checked under the bulk action's lock, which Stop waits for; and Stop marks not started a row that a job took and that never asked, such as one whose job died first.
- **Stop ends what's asked and not decided.** In its own transaction, Stop ends, as failed, each cleanup its rows asked for that no job holds or has decided to delete: the app registration's page keeps it ("The bulk action that asked for this cleanup was stopped before Lookout deleted it. Ask again if it should go."), and its row records it: "Stopped before Lookout deleted it." Only what a job holds or has decided still finishes, as each must be recorded; and any job about to take an app registration's cleanups, a row's or a single ask's, first ends, under the Organization's lock that Stop holds, those a stopped bulk action asked for that nothing holds or has decided, so one a job held as Stop came, and queued again after a try that failed, ends then too and is never deleted. A row nothing was deleted from ends not started: "Stopped before Lookout deleted its 2 expired client secrets." Each take does what's queued at once, rather than by a job of its own, so its tenant's budget paces it, and Clean up expired checks the person's rights again under the Organization's lock.
- **What a row says.** Each client secret's outcome is recorded on the row in the transaction that audits it, so the row's result is read from there and never claims a deletion that wasn't recorded: "Deleted 2 client secrets.", or "Deleted 1 of 2 client secrets. The other one is exempt: …", in slice 1's words, done; or failed, with why, if any wasn't deleted. Every result is a sentence, with its full stop. One deleted outside Lookout meanwhile counts as deleted, as in slice 1. One that someone asks for again, on its own or in another bulk action, is theirs from then, and the cleanup keeps the tries it has had: the row says who asked, "Avery Operator asked for the other one to be cleaned up again, so Lookout cleans it up for them.", or "… for 2 of them …"; and a row whose every one was asked for again ends skipped, `asked_again`.
- **Retries (§8.5).** A row that fails as a whole, in a way that may pass, is tried again after 1, 5 and 15 minutes, then fails: in one transaction it ends, as failed, what it asked for that's still queued and that no job holds or has decided to delete, which the page keeps ("The bulk action that asked for this cleanup hit an error Lookout didn't expect each time it tried, so Lookout stopped trying to clean it up. Check Lookout's logs, then ask again."), and records each on the row, with "Lookout hit an error it didn't expect each time it tried, so it stopped. Check Lookout's logs.", so nothing is deleted after it says it failed, and its result counts every one. One a job holds or has decided to delete must be settled, so the row waits for it first. Waiting on what it asked for isn't a retry: while any is still queued, the row waits, a minute, or by the cleanup's own tries, 1, 5 or 15 minutes, and Clean up expired's own limits bound it: 3 tries, 3 unclear tries and 5 recoveries for each client secret.
- **The budget.** At most 300 writes to an Entra tenant in any minute (D28): a burst of 30, then 270 a minute. A row of more writes than the burst is taken only once the budget has been full for as long as the writes it's over by take to come, so no minute has more than 300, whatever the rows, up to 300 writes each; rows of 50 alone go at about 193 a minute. A single row of more than 300 writes can't be split, so the minute it's taken in may have more than 300. A row takes its writes before it starts, each candidate in a savepoint, so no two budgets are held at once. A throttled answer empties its tenant's budget for Retry-After at once, then its refill (`azure.OnThrottled`). The cleanup scheduler leaves a live bulk action's queued cleanups to its job.
- **The job** works 4 rows at once for 2 minutes, then snoozes to the back of the `bulk` queue, or until the soonest row or spent budget is due. A row's lease is 5 minutes.
- **The sweep** runs every 15 minutes, not daily, so a prepared one goes about 15 minutes on rather than up to a day later; it also queues a job for any running bulk action without one.
- **Audit.** `bulk_action.started` and `bulk_action.stopped` as the person, in their Organization role; `bulk_action.finished` as the system. Their own group, Bulk actions.

### 8.10 As built (slice 4)

Slice 4 follows §6, §7, §8.6, §9.2 and §12 for Claim, the second action, but for what's said here.

- **What's stored.** Migration `00072_bulk_claim.sql` allows `app_registrations.claim`, and adds to `bulk_actions` the Team it claims for, `team_id` and `team_name`, set as it starts, and `owners_read_at`. The Team is the Organization's own, by its composite key; deleted, `team_id` goes and the name stays, so the line still reads. Going down deletes the bulk Claims, which an earlier version doesn't know; what each claimed stays, with its audit entry.
- **Preparing** is one `INSERT … SELECT`, as for a cleanup, checking each row as one Claim does and in its order: a connection's, `connection_app_registration`; claimed, `already_claimed` ("Already claimed by Billing."); `deleted_in_entra`. For a Team owner who isn't an Organization admin, then: the Entra tenant's mirror isn't fresh, `owners_out_of_date`, by the rule a single claim uses, now one function (`entra.MirroredOwnersFresh`: the last sync succeeded and read the owners within 17 minutes); or their home Entra identity, tenant and object ID, isn't among the mirrored owners, `not_entra_owner`. A row skipped as it's claimed says the same words, from one place (`claimSkips`). `owners_read_at` is the oldest time the waiting rows' Entra tenants' owners were read, which the dialog says; none for an Organization admin's.
- **The Team is chosen as it starts** (§8.2): `start` takes `teamId`, which a Claim needs (400 without it) and no other action takes (400). A Team the Organization doesn't have answers 404 `team_not_found`; one the person can't claim for, 403. It's checked before `nothing_to_do`. The phrase names the Team: `confirmPhrase` is "claim 9 app registrations", and `start` asks for it followed by "for" and the name of the Team it's sent, "claim 9 app registrations for Payments", so a phrase typed for one Team doesn't start it for another (422, naming the phrase for the Team sent). A Claim takes nothing from a write budget and has no estimate.
- **Each row** is `claims.ClaimForBulk`: Claim's checks, in the claim's own transaction under the Organization's lock, with the mirror's freshness and owners read there too, and no call to Graph, so no refresh budget. In the same transaction, under the lock Stop waits for, it checks the bulk action still runs, and marks the row as having claimed (`asked_at`): a job that dies after the claim commits leaves a row the next job finds done, not claimed twice, and Stop leaves it alone. A §6.3 reason found then skips the row, as it ran; a lost Team owner role, a Team deleted, or an app registration gone fails it, saying so ("The Payments Team was deleted, so Lookout left it.").
- **Audit.** A claim's entry is one Claim's, with `bulkActionId`, and for a Team owner `ownerCheck: "mirrored"` and `ownersReadAt`. A single claim that fell back to the mirror records `ownersReadAt` now too. The bulk action's own entries name the Team (`teamId`, `team`).
- **Skipped as it ran.** Each count of skipped rows now says whether they were skipped as it ran (`asItRan`, from the row's `finished_at`), as a Claim's reasons can be either; the line goes by it rather than by a list of reasons.
- **Email.** A claim that decided other Teams' pending requests emailed each Team as one Claim does, once a request, until slice 5 built the notifier's grouping: now each Team gets one email for the whole action (§8.7, §8.11).
- **The bar.** `Claim…` comes first, a secondary, before `Clean up expired…`. Its guess is the row's own Claim button's, unclaimed, not a connection's, not deleted in Entra, for someone who manages a Team; for someone who manages none it isn't there, even with all that match.
- **The dialog.** Its title is "Claim 9 app registrations", or "Claim app registrations" while it counts, and "None of the 15 selected can be claimed". The Team is its first field, with focus once the counts are there, and starts empty (the owner's decision): until a Team is chosen the dialog says "Choose the Team first: the phrase to type names it.", or "Choose the Team to claim for." for one row, and once one is, the phrase and the verb name it, "Type **claim 9 app registrations for Payments** to confirm" and "Claim 9 app registrations for Payments". Its paragraph is §7.2's, with the time as "6 minutes ago", "a minute ago" or "less than a minute ago", and "of this one, so it’s claimed" for one row; "You can request the others afterwards." only when some were skipped for ownership. The verb is primary, and waits for the Team and the phrase.
- **The line.** Running: "Claiming for the Payments Team." Ended: "Claimed 9 app registrations for the Payments Team." with "3 were skipped: you aren’t one of their Entra owners." (or "1 was … its …"), counting those skipped as prepared and as it ran. Other rows skipped as it ran: "2 were already claimed by the time Lookout came to them.", "1 wasn’t claimed: Lookout’s copy of its Entra owners went out of date. Try again after the next sync.", "1 more was skipped as Lookout came to it." With failures, a warning, "3 failed."; none claimed, "Nothing was claimed.", danger if any failed ("All 3 failed."). It offers `Request those 3…` ("Request it…" for one) when any were skipped for ownership, and `Open the Team’s app registrations` (the Team page's App registrations tab) when any were claimed, both when both apply, and keeps `See each result`, as the line is the way to the result page (D13). The result page's line adds "· for the Payments Team"; Try the failed again starts with no Team chosen, as any Claim does.
- **"Request those 3…"** reads the rows skipped for ownership. Until slice 5, it opened the single Request dialog made to take several rows, which sent a claim request for each, one after another, warned that each was emailed and counted against the 10 an hour, and sent at most 10 ("Send the first 10"). That interim is gone: slice 5 made it one bulk Request of those rows, by ID, for the Claim's Team, with one email and one count, and no cap or warning (§8.11). The single Request dialog is again for one app registration only.
- **Tests.** The fake Graph counts its reads of an app registration's owners (`OwnerReads`), so a test sees a bulk Claim make none and a single claim make one. The Team owner's e2e is in `claims.spec.ts`, beside the other test that registers fake Fabrikam itself, which only one Organization can have at a time; that file now runs its tests in order.
- **Not yet:** a rotation started while a 10,000-row Claim runs (§14) isn't tested on its own: a Claim runs on the `bulk` queue as a cleanup does, which `jobtimeouts_test.go`'s shape already covers. Claim at 10,000 rows isn't measured.

### 8.11 As built (slice 5)

Slice 5 follows §6, §7, §8.7, §9.2 and §15's D11, D12 and D30 for Request, the third action, and builds §8.7's emails for Request and Claim alike, but for what's said here. It replaces slice 4's interim "Request those 3…" (§8.10).

- **What's stored.** Migration `00073_bulk_request.sql` allows `app_registrations.request`, and adds to `bulk_actions` its `justification`, set as it starts with its Team (`team_id`, `team_name`, as a Claim's). A claim request a bulk Request submitted names it, `claim_requests.bulk_action_id`, set to NULL when the bulk action is purged, 30 days after it ends. Notification events gain `bulk_action_id` and `held` (below); neither has a foreign key, as an event outlives its bulk action. Going down deletes the bulk Requests, which an earlier version doesn't know; the claim requests they submitted stay, with their audit entries. With `bulk_action_id` gone, each of those claim requests counts against the hour's Requests again, as one Request's does: someone who ran a large bulk Request in the last hour can't submit a Request or a Membership request for up to an hour after going down. An email a bulk Request or a bulk Claim still held as Lookout is downgraded, as one ran, stays unsent: an earlier version sends no held event.
- **Preparing** is one `INSERT … SELECT`, checking each row as one Request does and in its order: a connection's, `connection_app_registration`; claimed, `already_claimed` ("Already claimed by Billing."); `deleted_in_entra`; in the same words as a Claim's (`claimSkips`). Who may request for which Team depends on the Team, chosen as it starts, so nothing here depends on who the person is. A Request writes nothing to Entra, so takes nothing from a write budget and has no estimate.
- **Start** takes `teamId`, which a Request needs, as a Claim does (400 without it; 404 `team_not_found`; 403 for a Team the person can't request for: "Only the Ops Team's Team owners and Organization admins can request for it. Choose one of your own Teams."), and `justification`, which only a Request takes (400 for any other action) and which it needs: trimmed, and checked as one Request's (`claims.CleanJustification`: 400 if empty, longer than 2,000 characters or not text). Its phrase is §7.3's, "request 6 app registrations", without the Team, unlike a Claim's.
- **The budget counts it once, atomically** (D11). Start checks the hour's Requests (`tenancy.CheckRequestBudget`) under the Organization's lock, which it holds until it has started, and starting is what counts: `GetRecentRequestsBy` counts each bulk Request the Account started in the hour, by `started_at`, and none of the claim requests its rows submit. So two bulk Requests started at once, with one Request left, start one and refuse the other, 429 `claim_requests_rate_limited` with `Retry-After`, in one Request's words. A bulk Request of one row counts once, as one Request does; one prepared and never started counts nothing; one whose every row is skipped as it runs still counted, as it started. There's no row limit (D30): a test requests 2,000 and counts one.
- **Each row** is `claims.RequestForBulk`: Request's checks, in the claim request's own transaction under the Organization's lock, but for the hour's budget, which the bulk Request took from as it started. As a Claim's row does, it checks the bulk action still runs, under the lock Stop waits for, and marks the row as having asked (`asked_at`) in the same transaction, so a job that dies after the request commits leaves a row the next job finds done. The Team already having a pending request for it skips the row as it runs, `request_pending`: "The Payments Team already has a pending request for it." (§6.3); claimed or deleted meanwhile skip it as a Claim's do; a lost Team owner role, a Team deleted, or an app registration gone fail it, in a Claim's words ("The Payments Team was deleted, so Lookout left it."). A done row says "Requested for the Payments Team."
- **Audit.** A claim request's entry is one Request's, `claim_request.submitted` as the person, with `bulkActionId`; the bulk action's own entries name the Team. The audit log says "Started requesting 6 app registrations for the Payments Team, skipping 1", "Stopped requesting for the Payments Team: 2 app registrations requested, 4 not started", "Requested 6 app registrations for the Payments Team".
- **Email: held, then sent as one** (§8.7, D12). An event recorded with a bulk action's ID (`notify.Event.BulkActionID`) is held: written, with no delivery queued. When the bulk action ends, in the transaction that ends it, or is stopped, in Stop's, `notify.Recorder.SendHeld` sends what its rows held: events of one kind, for the same recipients (Organization admins; one Team's owners; one Team's members; the same addresses), that say the same but for the app registration, go as one new event, of the same kind, listing the app registrations, the first 20 by name, with how many in all; every other goes as itself, and one alone is sent as the email for one. An event about one app registration that Subscriptions match on never merges. Each held event is sent once: they're locked as they're read and let go as they're sent, and no row records one after its bulk action has stopped or ended, as each checks under the lock that ends it. Its recipients are resolved as any event's, as it's delivered, so Opt-outs and Allowed domains apply.
  - *A bulk Request* emails the Organization admins once: "Claim requests: the Payments Team wants 6 app registrations", "The Payments Team wants to claim 6 app registrations", "Avery Operator asked for the Payments Team to claim these 6 app registrations, all at once. An Organization admin approves or denies each one.", then Team, Requested by and each app registration, the first 20, with "…and 6 more" under them for the rest, the justification, and Open the Requests page. A row the Team asked for within the hour emails no one, as one Request doesn't (`adminsEmailed: false`), so it isn't listed; a bulk Request whose every row is such emails no one.
  - *A bulk Claim* emails each Team whose pending requests it decided once: "Claim requests denied: 3 app registrations for the Operations Team", "The Platform Team claimed these 3 app registrations directly, so the Operations Team’s requests for them were denied automatically.", each app registration, and Open the Requests page. It names only that Team's own requests, and the claiming Team, which one Claim's reason already names. A Team it decided one request of gets one Claim's email.
  - The emails for an approval or a denial by an admin have the same plural wording, ready for slice 6, though only a bulk Claim sends them so far.
  - Emails go only once the bulk action ends: a 10,000-row bulk Request emails nobody until its last row is done, then once. Stop sends at once what was requested by then.
- **The bar.** `Request…` comes second, a secondary, after `Claim…` and before `Clean up expired…`, by the same guess as Claim's: unclaimed, not a connection's, not deleted in Entra, for someone who manages a Team. Below 640px of its own width, with three actions, the bar shows the first and a `More` menu ("More actions for the selected app registrations") of the rest, the one that deletes last (§11.2); it measures itself (`useWidth`), so it's the bar's width that counts, not the window's.
- **The dialog.** Its title is "Request 6 app registrations" (or "Request app registrations" while it counts, "None of the 7 selected can be requested" when nothing can be); its paragraph "Organization admins get one email about them once it’s done, and decide each one." ("Organization admins get an email about it once it’s done, and decide it." for one). Unlike §7.2's, it doesn't count them: a row the Team requested in the last hour emails no one, and the email goes only once the bulk action ends. Then the Team, first, with focus, none chosen; a Justification, "One reason for all of them." under it from two rows; the skipped rows; and the phrase. Until there are a Team and a justification, a line says what's missing, "Choose the Team, and say why it should have them.", "Choose the Team to request for." or "Say why the Team should have them.", which describes the verb while it's `aria-disabled`. The verb is "Request 6 app registrations", primary. The hour's limit shows inside it, in the server's words.
- **"Request those 3…"** on a Claim's line now opens this dialog for those rows, by ID, with the Claim's Team chosen and focus on the justification (the owner chose no Team for a Claim; this one is chosen because the person chose it for the Claim moments before, and the phrase doesn't name it). Once it starts, the Request's own line comes above the list.
- **The line.** Running: "Requesting for the Payments Team." Ended: "Requested 6 app registrations for the Payments Team.", then what was skipped as it ran: "2 were skipped: the Payments Team already has pending requests for them." ("1 was skipped: … a pending request for it."), "1 was already claimed by the time Lookout came to it.", "1 more was skipped as Lookout came to it."; with failures a warning, "3 failed."; none requested, "Nothing was requested.", danger if any failed ("All 3 failed."). It has no link but See each result. Try the failed again opens the same dialog with no Team chosen, as a Claim's does.
- **Tests.** `bulk_request_test.go` counts the emails: one to each Organization admin for a bulk Request of 2 rows and of 2,000, which names the first 20 and "and 1,980 more"; a stopped one's email at Stop; one to each Team a bulk Claim decided, naming neither the other Team nor its app registrations, and nothing sent before it ends or twice. It proves the count: refused starts count nothing, a bulk Request counts once and its rows not at all, and two starting at once with one Request left start one. `held_test.go` covers which events merge.
- **Not yet:** the Requests page doesn't group a bulk Request's claim requests, or say which bulk action submitted one; slice 6's bulk Approve and Deny decide them. The email for a bulk Request doesn't link to its result page, which an Organization admin may read, until the audit log's link to it is built (§9.4, Not yet).

### 8.12 As built (slice 6)

Slice 6 follows §6, §7, §8.7, §8.8, §9.2 and §12 for Approve, Deny and Cancel, on the Requests view's To decide and Yours, but for what's said here.

- **What's stored.** Migration `00076_bulk_decide_requests.sql` allows `requests.approve`, `requests.deny` and `requests.cancel`, adds to `bulk_actions` an Approve's or a Deny's `reason`, and to `bulk_action_items` `object_kind`, `claim` or `membership`, as a request's two kinds are two tables. Going down deletes them; what each decided or cancelled stays, with its audit entry. (00075 is another open pull request's.)
- **Selecting.** `selection` takes `requestQuery`, the `GET /requests` list's own parameters as an object (`RequestListQuery`: `tab`, `kind`, `teamId`, `q`), which the list endpoint and the selection parse with one function, and `tenancy.RequestsMatchingSQL` turns into the tab's own query, by the code `ListRequests` runs. An Approve's or a Deny's tab must be `decide`, a Cancel's `yours` (400 otherwise); `query`, an app registration list's, is refused for them, and `requestQuery` for the others. `TestBulkRequestSelectionIsTheTab` holds a selection to the tab's pages, row for row and in order, for an Organization admin, two Team owners, a Team member and a member on no Team, unfiltered, by kind, by Team and searched. By ID, a selection is of the requests the person sees, on any tab, in To decide's order; one that names none of them answers 404, so a request the person can't see is never named. The API takes a request's ID bare; the web keys rows by kind and ID (`requestKey`), and sends the ID.
- **Preparing** is one `INSERT … SELECT`, checking each row from the database as one decision, or one Cancel, by the person would (§6.3): `not_pending`, decided or cancelled already, "Already approved by Sam Rivera.", with, for one Lookout decided itself, its reason after ("Already denied by Sam Rivera. The Payments Team claimed this app registration."); for an Approve or a Deny, `own_request` ("You asked to join, so one of the Team's Team owners or another Organization admin decides it."), `not_decider` ("Only Organization admins can approve or deny claim requests.", or "Only the Payments Team's Team owners and Organization admins can decide it.") and `request_gone`, which says who's gone: "The person who asked to join is gone, so no one can decide it." (a pending request always has its Team, by a CHECK on each table, so "Its Team is gone, so no one can decide it." is there only for completeness); for an Approve of a claim request, what one Approve's claim checks, `connection_app_registration`, `already_claimed` and `deleted_in_entra`, and of a Membership request, `already_on_team`; for a Cancel, `not_requester` ("Only the person who asked can cancel it."). A row is named for what it asks, as it was: "Contoso Payroll API, for the Payments Team", "Sam Rivera, to join the Payments Team". `waitingRequests` counts the rows to do of each kind, which the dialog says what becomes of.
- **Start** takes `reason`, optional, as one decision's is: trimmed, and checked as one's (`tenancy.CleanRequestReason`: 400 if longer than 2,000 characters); any other action, 400. The phrases are §7.3's.
- **Each row** is the single decision's own code, in its own transaction under the Organization's lock: `claims.DecideForBulk` and `CancelForBulk`, `tenancy.DecideMembershipRequestForBulk` and `CancelMembershipRequestForBulk`, each the single action's code given the bulk action's ID. Under the lock Stop waits for, each checks the bulk action still runs, and records on its row that it decided (`asked_at`) in the decision's transaction, so a row taken again after a crash is found done, not decided twice. A §6.3 reason found then skips the row, in the same words; a request decided meanwhile says how; someone no longer an Organization admin, or no longer the Team's Team owner, sees the rows left fail ("The person who started this bulk action is no longer an Organization admin, so Lookout left it."). A done row says "Approved.", "Denied." or "Cancelled.". Approving one Team's claim request denies other Teams' pending requests for its app registration, as one Approve does, so a row of the same bulk action for one of those finds it decided, and is skipped as it ran.
- **Audit.** Each decision's entries are one decision's, with `bulkActionId`: the claim request's or Membership request's, `app_registration.claimed`, `team.member_added` for a Membership request approved, and those an approval decides automatically, as a bulk Claim's now are too. The audit log says "Started approving 40 requests, skipping 2", "Stopped denying requests: 1 request denied, 4 not started", "Cancelled 5 requests; 1 failed".
- **Email** (§8.7). Each decision's email is held (§8.11) and sent once the bulk action ends or stops: one to each Team's owners for their claim requests approved, with the reason ("Claim requests approved: 2 app registrations for the Payments Team"), and one for those denied; and to each person who asked to join, one about theirs, as each is about one Team. Other Teams' requests that an approval denied go as one for each Team approved: a new field, `approvedFor`, names it, and the email about several says "Avery Operator approved the Ledger Team's requests for these 2 app registrations, so the Payments Team's requests for them were denied automatically." in place of one approval's reason, which says "this app registration". Cancelling emails no one. **Not one email for each Team in every case**: a Team with requests approved and others denied automatically in one bulk Approve gets one email for each, and one whose requests were denied for two Teams approved gets one for each Team approved, as each says something different, and the held grouping merges only what says the same. `TestBulkApproveClaimRequests` counts them, and checks that none names another Team's requests.
- **The page.** To decide and Yours have the box column and the selection bar, "Actions for the selected requests"; Decided and Your Teams' pending requests have none. On To decide, `Approve…`, a secondary, then `Deny…`, a red ghost, as the row's own Deny is; on Yours, `Cancel…`, a red ghost. The guess is the row's own `canDecide` or `canCancel`. All that match is the tab's search and filters, named as its status line names them ("Select all 30 that match “payroll”"). The lines of the person's bulk actions on requests are above the tabs, and reload Requests, Teams and app registrations as rows change.
- **The dialog.** "Approve 40 requests", "Deny 40 requests", "Cancel 5 requests", or "Approve requests" while it counts, and "None of the 7 selected can be approved". An Approve's paragraph says what becomes of each kind and who's emailed: "Each Team claims the app registration it asked for, and other Teams’ pending requests for those are denied. Each Team’s owners are emailed about their Team’s requests once it’s done.", and with Membership requests, "Each person who asked to join becomes a Team member." and "… and each person who asked to join about theirs". It doesn’t say once for each Team, which isn’t so in every case (Email, above). A Deny's says only who's emailed; a Cancel's, "No one will decide them any more, and no one is emailed. You can ask again later." An Approve and a Deny ask for "Reason (optional)", first, with focus: "One reason for all of them, emailed with each decision."; a Cancel's first field is its phrase. The verb is primary for an Approve, danger-solid for a Deny and a Cancel. A Cancel's dismissal is "Keep requests" ("Keep request" for one), as one Cancel's is, as its verb is Cancel.
- **The line.** "Approving requests." "12 of 40 requests done."; ended, "Approved 38 requests.", then "2 were already decided or cancelled by the time Lookout came to them." and "1 more was skipped as Lookout came to it."; with failures, a warning; none done, "Nothing was approved.", danger if any failed.
- **The result page** of an action on requests is at `/o/<slug>/requests/bulk-actions/<id>`, a route of its own, so its crumb is Requests › Approve requests; its line says "from Requests · To decide · Claim requests · “payroll”", linking the tab with its filters. A request's row is named, unlinked: a request has no page of its own. Reached at the app registrations' path, which nothing links to, it shows App registrations as its crumb.
- **Tests.** `bulk_decide_test.go` approves claim requests and denies Membership requests, counting the emails and what each names; prepares each skip by its reason, and never a request the person can't see; holds the selection to the tab; runs each row as the person now; stops, and finds a crashed row done; and takes migration 00076 down and up. `held_test.go` covers which of a bulk Approve's emails merge. The web's `RequestsBulk.test.tsx`, `bulkActions.test.ts` and `labels.test.ts`; `bulk.spec.ts` approves from To decide and cancels from Yours at 390px, with axe; the gallery has an Approve's line.
- **Not yet:** e2e doesn't select all that match past 25 requests, as each member may submit 10 Requests an hour (as lists-at-scale.md's slice 7 found); the web's unit test and `TestBulkRequestSelectionIsTheTab` cover it. The Requests view still doesn't say which bulk Request submitted a claim request (§8.11).

### 8.13 As built (slice 8)

Slice 8 follows §6, §7, §8.7, §8.8, §9.2 and §12 for Remove from a Team, Remove from the Organization, Revoke and Resend, on a Team's Members tab, the Organization's Members and its Invitations, but for what's said here.

- **What's stored.** Migration `00078_bulk_members.sql` allows `team_members.remove`, `members.remove`, `invitations.revoke` and `invitations.resend`. Its list of actions is 00077's, slice 7's, with these four added, and going down restores 00077's. A `team_members.remove` is of one Team, set as it's prepared, as the Team is the list's: `team_id` and `team_name`, as a Claim's, which `start` now keeps (it set them to NULL for an action that isn't for a Team). Going down deletes the four actions; who each removed stays removed, and each Invitation stays as it was left, with their audit entries.
- **Selecting.** `selection` takes `memberQuery`, the member directory's and a Team's member list's own parameters as an object (`q`), or `invitationQuery`, the Invitations list's (`q`), and a `team_members.remove` takes `selection.teamId`, the Team whose list it is, which it needs and no other action takes. Each is turned into its list's own query by the code the list runs (`tenancy.TeamMembersMatchingSQL`, `MembersMatchingSQL`, `InvitationsMatchingSQL`), in its order. Only those who may see the list select from it, as for the list: a Team's members and Organization admins for a Team's (403 `team_member_required` for anyone else, 404 `team_not_found` for a Team that isn't the Organization's); Organization admins for the directory and the Invitations (403 `forbidden`, as `organization_admin_required` is the authorization layer's, and the route is open to members). By ID, a selection is of the list's own rows, in its order with no search; one that names none answers 404. Close matches aren't "all that match": a search that matches nothing selects nothing. `TestBulkMemberSelectionIsTheList` holds each list's selection to its pages, row for row and in order, for seven searches, with and without a row unticked.
- **Preparing** checks each row as one Remove, Revoke or Resend by the person would be checked now, each on its own, with §6.3's reasons: `self`, the person themself, "That's you. Leave from the Team's page." on a Team's, as §6.3 has it, and "That's you. To leave the Organization, remove yourself from your own row." on the Organization's, which §6.3 doesn't word; on a Team's, `forbidden` for a Team member who isn't one of its Team owners nor an Organization admin ("Only the Payments Team's Team owners and Organization admins can remove its members."), and `last_team_owner` for its only Team owner ("The Payments Team's last Team owner. Remove them on their own, from their row, to choose who takes over.", as the Team's tab has no page of theirs to go to); on the Organization's, `last_team_owner` for the only Team owner of any Team, in §6.3's words, naming each Team as ListAccountTeams orders them ("The only Team owner of Billing and Payments. Choose who takes over on their page first."); and for an Invitation accepted, declined or revoked already, `answered`, "Already accepted.". An expired Invitation is pending still, and is revoked or resent, as one would be. Two Team owners who are each other's only other Team owner both wait as it's prepared; the second is skipped as it runs (below).
- **The Organization's last Organization admin can't be reached in bulk.** The person is skipped, and must be an Organization admin as each row runs, so one stays. The single action's check stays in the code each row runs, and a row it refused would be skipped, `last_admin`, "The Organization's last Organization admin.": a test reaches it only with the run-time check of the person themself taken out.
- **Start** takes nothing but the phrase: "remove 12 members" for either Remove, "revoke 8 Invitations", "resend 8 Invitations" (§7.3); `teamId` is refused (400), as a Team's Remove is for the Team it was prepared for. One whose Team was deleted after it was prepared isn't started: 404 `team_not_found`, "This Team was deleted after its members were chosen, and they went with it: there's no one left to remove. Close this."
- **Each row** is the single action's own code, given the bulk action's ID: `tenancy.RemoveTeamMemberForBulk`, `RemoveMemberForBulk`, `RevokeInvitationForBulk` and `ResendInvitationForBulk`, over `removeTeamMemberIn`, `removeMemberIn`, `revokeInvitationIn` and `resendInvitationIn`, which the single actions now call too. In the action's own transaction, under the Organization's lock, each checks the bulk action still runs, so a Stop that lands between the job's look and the lock still stops it (`TestBulkMembersStopReachesTheAct`), and records on its row that it acted (`asked_at`, by slice 7's `MarkBulkItemActed`), so a row taken again after a crash is found done (`TestBulkMembersCrashedRowIsNotDoneTwice`). As it runs, a row is skipped, in the words it was prepared with, for the person themself, a Team's last Team owner (so two rows that would together leave a Team with none can't: `TestBulkRemoveMembersSkipsWithReasons`), and an Invitation answered meanwhile; and `not_member` for someone already gone ("No longer on the Payments Team.", "No longer a member of the Organization."). It fails for a person no longer an Organization admin, or no longer the Team's Team owner ("The person who started this bulk action is no longer a Team owner of the Payments Team or an Organization admin, so Lookout left it."), and for a Team deleted meanwhile ("The Payments Team was deleted, so Lookout left it."). A done row says "Removed from the Payments Team.", "Removed from the Organization.", "Revoked." or "Resent.".
- **Audit.** Each entry is the single action's, with `bulkActionId`: `team.member_removed`, `member.removed` and, as one Remove from the Organization writes them, a `team.member_removed` for each Team they leave and a `membership_request.cancelled` for each request of theirs; `invitation.revoked`; `invitation.resent`. A Team's Remove's own entries name the Team. The audit log says "Started removing 12 members from the Payments Team, skipping 1", "Stopped revoking Invitations: 3 Invitations revoked, 2 not started", "Removed 1 member from the Organization; 2 failed".
- **Email** (§8.7). A Resend's Invitation emails aren't held: each is queued as its row's resend commits, as one Resend's is, on its own, to its own address. Holding would buy nothing, as an Invitation never merges, and it would send an Invitation revoked or accepted while the Resend ran a fresh one at the end (`TestBulkResendEmailsAsEachRowCommits`). The audit entry still names the bulk action. A bulk Resend names the person as who invited them, as one Resend does. Removes and Revokes email no one, as the single actions don't. **No resend limit:** there's no limit on resending an Invitation to respect, as one Resend has none, so no row is skipped for one.
- **The pages.** The Organization's Members and its Invitations have the box column and the bar, "Actions for the selected members" and "… Invitations"; a Team's Members tab has them for its Team owners and Organization admins, who alone have its row actions; a Team member who manages nothing sees none, as no action could apply (§2's first rule). `Remove…` is a red ghost on both lists of people, its guess every row but the person's own; on the Invitations, `Resend…`, a secondary, then `Revoke…`, a red ghost, their guess an Invitation pending or expired, as the row's own buttons are. Two actions fit a phone; there's no More menu until there are three (§11.2). All that match is the list's search ("Select all 30 that match “pat”"). The lines of the person's Removes, Revokes and Resends are above Members' tabs; those of a Team's Removes, that Team's only, above its Members tab.
- **The dialog.** "Remove 12 members", "Revoke 8 Invitations", "Resend 8 Invitations", or "Remove members" while it counts, and "None of the 7 selected can be removed". Its paragraph is one Remove's or Revoke's own, for several: "They each leave the Payments Team. You can add them back."; "They each lose access to this Organization and leave every Team they’re on, and their pending requests to join Teams are cancelled. You can invite them again."; "Their links stop working, so none of them can be used to join. You can send new Invitations later."; and a Resend's, "Each can be accepted for 14 days from now, and is emailed again, on its own, to its own address.". It asks for nothing but its phrase, which is its first field. The verb is danger-solid for a Remove and a Revoke, and primary for a Resend.
- **The line.** "Removing members from the Payments Team.", "Removing members from the Organization.", "Revoking Invitations." with "12 of 40 members done."; ended, "Removed 38 members from the Payments Team.", then what was skipped as it ran: "1 was skipped: removing them too would have left the Payments Team with no Team owner." ("… left a Team with no Team owner." for the Organization's), "2 were already gone by the time Lookout came to them.", "1 was already answered or revoked by the time Lookout came to it."; none done, "Nothing was removed.", danger if any failed.
- **The result page** is under the list's own page, so its crumb is that list's: `/o/<slug>/members/bulk-actions/<id>` (Members › Remove members), for the Organization's and the Invitations', and `/o/<slug>/teams/<teamId>/bulk-actions/<id>` (Teams › Payments › Remove members), for a Team's, which a Team owner who isn't an Organization admin can open. Its line says "from the Payments Team’s members · “pat”", "from Members" or "from Invitations", linked with the search. Its rows are "Member" or "Invitation", named unlinked: someone removed has no page here any more, and an Invitation has none.
- **Tests.** `bulk_members_test.go` removes a Team's members and the Organization's, revokes and resends Invitations, counting the emails and when they go; prepares each skip by its reason; holds each list's selection to its pages; checks who may select from each list, and the selection's shape; runs each row as the person now; skips the person as their own row runs, should one wait; stops inside a row's transaction; finds a crashed row done; and takes migration 00078 down and up. The role matrix and the audit rules know the three lists' prepares. The web's `MembersBulk.test.tsx`, `bulkMembers.test.ts` and `labels.test.ts`; `bulk.spec.ts` revokes Invitations, removes a Team's members and the Organization's at 390px and 320px, with axe on the list and the dialog in both themes.
- **Not yet:** the gallery shows no Remove's line, as its line is drawn by the same `BulkLineView`. The audit log's link to a result page is built since (§9.4, #467).

### 8.14 As built (slice 7)

Slice 7 follows §6, §7.3, §8, §9 and §12 for Delete, on the Teams list, but for what's said here.

- **What's stored.** Migration `00077_bulk_delete_teams.sql` allows `teams.delete`, and adds to `bulk_action_items` `takes`, what a Team's row takes with it as it was prepared: its members, its claims, the Rotation bindings on the app registrations it claims, and its pending requests, claim requests and Membership requests together. A row to do as it was prepared has it, and keeps it whatever becomes of it; a row skipped then has none. Going down deletes the Deletes; the Teams they deleted stay deleted, with their audit entries.
- **Selecting.** `selection` takes `teamQuery`, the `GET /teams` list's own search and toggle as an object (`TeamListQuery`: `q`, `mine`), which the list endpoint and the selection parse with one function (`teamListFilter`), and `tenancy.TeamsMatchingSQL` turns into the list's own conditions and order (`buildTeamList`), best match first with a search, then by name. Close matches, which the list shows when nothing matches a search, are never selected: the list's total is then 0, so there's no "Select all" to press, and a `teamQuery` of such a search selects none. By ID, a selection is of the Organization's Teams, by name; one that names none answers 404. `query` and `requestQuery` are refused for a Delete, and `teamQuery` for every other action (400). `TestBulkTeamSelectionIsTheList` holds a selection to the list's pages, row for row and in order, for an Organization admin, a Team owner and a Team member, by name, Your Teams and searched.
- **Preparing** is one `INSERT … SELECT`, checking each Team as one Delete Team by the person would: a Team they aren't a Team owner of, unless they're an Organization admin, is skipped, `forbidden`: "Only its Team owners and Organization admins can delete it." (§6.3). Every member sees every Team, so nothing else is checked. A Team someone else deletes first is skipped as it runs, `already_deleted`: "Already deleted.", as §8.5's two people acting on the same row has it; a row whose own delete committed is found done by its mark, not by the Team being gone.
- **What goes is counted as it's prepared**, for the table: a Team that gains a claim before its turn still has it released, as one Delete Team releases what the Team has then. `teamsTake` sums the rows to do; each row's own is its `takes`.
- **Start.** The phrase is §7.3's, "delete 3 Teams". A Delete of one Team asks what one Delete Team asks, the Team's name, and, as Delete Team does, compares it exactly, capitals and spaces included: its `confirmPhrase` is the name, where other actions have none for one row. It takes no Team, justification or reason (400). It writes nothing to Entra, so takes nothing from a write budget and has no estimate.
- **Each row** is `tenancy.DeleteTeamForBulk`: one Delete Team's own code (`deleteTeamIn`, which `DeleteTeam` now calls after checking the name), given the bulk action's ID. In its own transaction it takes the Organization's lock, checks under it that the bulk action still runs (`CheckBulkActionRunning`, Stop waiting for the lock), then that the person is a Team owner of the Team or an Organization admin, as they are now, and records on its row that it deleted (`asked_at`, `MarkBulkItemActed`), so a row taken again after a crash is found done, not deleted twice. A lost role fails the row: "The person who started this bulk action is no longer a Team owner of the Payments Team or an Organization admin, so Lookout left it." What holds one Delete Team up holds the row up too: a rotation of one of its app registrations' Rotation bindings, or a job cleaning up one's expired client secret. The row then waits, saying so ("Lookout is rotating the client secret of one of its app registrations' Rotation bindings, and will try again once it's done."), and is tried again after 1, 5 and 15 minutes, then fails: "Lookout was rotating the client secret of one of its app registrations' Rotation bindings each time it tried, so it left it. Delete it once the rotation is done." (or "Lookout was cleaning up an expired client secret of billing-api each time it tried, so it left it. Delete it once that's done."). A done row says "Deleted.".
- **Audit.** Every entry the delete writes is one Delete Team's, with `bulkActionId`: `team.deleted`, and those it writes for what goes, `app_registration.released`, `claim_request.cancelled` and `membership_request.cancelled`. The audit log says "Started deleting 3 Teams, skipping 1", "Stopped deleting Teams: 1 Team deleted, 2 not started", "Deleted 3 Teams; 1 failed".
- **Email.** None, as one Delete Team sends none: cancelling a Membership request or a claim request emails no one. `TestBulkDeleteTeams` checks that nothing is sent, or held to send.
- **The page.** The Teams list has the box column and the selection bar, "Actions for the selected Teams", with `Delete…`, a red ghost, its one action, so never a More menu. The guess is the Team's own `canManage`, which offers Delete Team… on its page: `Delete 1 of 2…` when the person manages some of those ticked, and no `Delete…` when they manage none. All that match names the search, "Select all 30 that match “pay”", or with none, "Select all 12 Teams": the toggle is the list's own scope, which its status line already says. The lines of the person's Deletes are above the list, and reload Teams, app registrations and Requests as rows change.
- **The dialog.** Its title is "Delete 3 Teams" ("Delete Teams" while it counts; "None of the 7 selected can be deleted"), and for one Team, "Delete the Payments Team", one Delete Team's title without its question mark. Its paragraph says what one Delete Team says, summed, and the bindings, as §7.3 asks: "This ends their 16 memberships, releases the 61 app registrations they claim, deleting the 14 Rotation bindings on them, and cancels their 3 pending requests. Nothing changes in Entra or Key Vault. This can’t be undone.", each part only when there's any, and "Nothing changes in Entra or Key Vault." only with claims. That departs from §7.3's "Their 61 claims are released, and the 14 Rotation bindings on those app registrations are deleted": one Delete Team's own words are "ends every membership", "releases every app registration it claims" and "cancels its pending Claim requests". The table is §7.3's, Team, Members, Claims and Rotation bindings; pending requests are in the paragraph only. It scrolls inside the dialog past eight rows under its sticky heading, reads 100 Teams at a time ("Showing 100 of 130. Show 30 more"), and under 400px of its own width each Team is a block, its counts on a line under its name ("4 members · 40 claims · 9 Rotation bindings"). Then the skipped rows, and the phrase, "Type **delete 3 Teams** to confirm", or "Type **Payments** to confirm". The verb is "Delete 3 Teams", or "Delete Team", danger-solid.
- **The line.** "Deleting Teams." "1 of 3 Teams done."; ended, "Deleted 3 Teams.", then "2 were already deleted by the time Lookout came to them." and "1 more was skipped as Lookout came to it."; with failures, a warning; none deleted, "Nothing was deleted.", danger if any failed.
- **The result page** of a Delete is at `/o/<slug>/teams/bulk-actions/<id>`, so its crumb is Teams › Delete Teams; its line says "from Teams · All Teams · “legacy”", linking the list with its search and toggle. A Team's row links to the Team's page, but for one deleted, by the action or first, which has none.
- **Tests.** `bulk_delete_teams_test.go` deletes Teams as an Organization admin, checking the counts, what each takes, the phrase, the release of their claims and bindings, the cancelling of their requests, each audit entry's `bulkActionId`, and no email; asks one Team's name exactly; prepares and runs each skip by its reason, and checks every reason written is one the rows endpoint knows; holds the selection to the list; runs each row as the person now; stops inside the delete's transaction (`TestBulkDeleteTeamsStopReachesTheDelete`, by `WithBeforeBulkDelete`); finds a crashed row done, not deleted twice, every real delete marking its row; waits for a rotation; and takes migration 00077 down and up. The role matrix starts a Delete as each persona. The web's `TeamsBulk.test.tsx`, `bulkActions.test.ts` and `labels.test.ts`; `bulk.spec.ts` deletes four Teams at 390px and 320px, with axe on the dialog and the result page; the gallery has a Delete's line.
- **Not yet:** a Delete at 10,000 Teams isn't measured; it reads the same tables as one Delete Team, one Team a transaction. `MarkBulkItemActed` is slice 6's `MarkBulkRequestDecided` but for its parameter's name; one could serve both. Slice 8's rows use it (§8.13).

## 9. Progress, and the result

### 9.1 While it runs

Mockup frames 1 and 5. When the verb is pressed, the dialog closes, the selection clears, and **a line appears above the table**, where a page says what an action did:

> ◌ **Cleaning up expired client secrets.** 412 of 596 app registrations done. · `See each result` · `Stop`

- It's an info `Callout` with a spinner, in a `role="status"` region. It reads its count every 2 seconds for the first minute and every 10 seconds after that, and the table reloads as rows change, as it does while a binding rotates. Each read is one small query, 1 ms at 10,000 rows *(measured)*.
- **A long run says how long is left**, from the pace it's keeping: "4,120 of 9,112 app registrations done. About 20 minutes left."
- **The page isn't blocked.** The person can search, open a row, or leave. The line is there on coming back, and after a reload, until it's dismissed.
- **`Stop`** asks nothing and stops at once: "Stopped. 412 of 596 were done, and stay done. 184 weren't started." The worker checks before each row, so it halts within one row, whatever the size. The few rows already running finish.

### 9.2 When it ends

The line becomes its result:

| Outcome | The line |
|---|---|
| Everything done | Success: "Cleaned up 668 expired client secrets on 596 app registrations." · `See each result` · `Dismiss` |
| Some failed | Warning: "Cleaned up 665 expired client secrets on 593 app registrations. 3 failed." · `See the 3 that failed` · `Dismiss` |
| A Team owner's claims, some skipped for ownership | Success: "Claimed 9 app registrations for the Payments Team. 3 were skipped: you aren’t one of their Entra owners." · `Request those 3…` · `Dismiss`. The link opens the Request dialog for those rows |
| A bulk Claim, all done | Success: "Claimed 42 app registrations for the Payments Team." · `Open the Team’s app registrations` · `Dismiss`. The link is the next step of the owner's workflow (§10.3) |
| Nothing done | Danger: "Nothing was cleaned up. Entra refused every one: Lookout’s Entra connection for Contoso may not write. Check its write mode on its page." |
| Stopped | Info, as above |

It's an alert only when something failed. Focus isn't moved: the person may be anywhere by then. A short action that ends within 2 seconds of starting shows only its result line.

### 9.3 The result page

Mockup frame 6. `/o/<slug>/bulk-actions/<id>`.

- **Header:** the action as its title, "Clean up expired client secrets", a `Pill` (info dot "Running", success "Finished", neutral "Stopped"), and one line: "Started by Avery Operator, 29 Nov 2026, 14:05 · from App registrations · Expired, unmanaged". Its action group: `Stop` while it runs; afterwards `Try the 3 failed again`, when any failed.
- **A `ListStatus`:** "**886** app registrations · 593 done · 290 skipped · 3 failed". The counts are the action's own, read in one query.
- **A filter**, as chips: All, Done, Skipped, Failed. In the URL.
- **A `Table`**, paged as every list is, with the lists-at-scale foot under it ("Showing **25** of 9,112" and **Show 25 more**), by the row's place in the list, so a page from the middle of 10,000 rows costs what the first does: the object's name, a data link to its page while it exists; its outcome as a `Pill` (success dot "Done", neutral "Skipped", danger dot "Failed", info dot "Waiting", outline "Not started"); and one line of what was done or why not ("Deleted 2 client secrets", "Lookout can only read Fabrikam (Read-only)").
- **Its crumb** is the list it came from, then the action: App registrations › Clean up expired client secrets.
- **There's no list of bulk actions**, and no sidebar item. A result is reached from its line, and from the audit log's entry. If that proves too hidden, a list is a small addition (D13).

### 9.4 As built (slice 3)

Slice 3 follows §3 to §9 and §11 for Clean up expired, the one action there is, but for what's said here.

- **Where.** `AppRegistrationList`, which the master list, a Team's App registrations tab and an Entra tenant's share, so the three lists have it at once. `Table` takes `selection`, the heading's box, and each row starts with a `SelectCell`; a selected row has `data-selected`. `useSelection` holds the IDs, or all that match with the rows unticked, keyed by the list's query with its page size, so any change to either starts afresh; a row ticked by ID that's no longer shown, as after Refresh, leaves it. `SelectionBar` lays the bar over `ListStatus`, which is then `covered`: kept for its height, out of sight and out of reach, but for its count, which a screen reader still has. The bar is a toolbar, one Tab stop with the arrow keys, Home and End along it. What's selected is said in a hidden `aria-live="polite"` region, always there, rather than a second `role="status"` line (§11.1): a screen reader hears it the same, and the list keeps one status line, its count. Below 640px of its own width its actions take a line of their own, full width. On a phone, where each row is a block of lines, the row's expander goes under its box, in the box's 40px column, rather than in a 24px column of its own: the name keeps that room, which the row's counts need on a 320px phone (`bindings.spec.ts` asks for 24px to spare beside each, for the wider fonts of CI's Linux), and the name has no left padding there, the box's column leaving 12px beside it. With one action, there was no More menu yet: slice 5's third action, Request, added it (§8.11).
- **The count on the button** is the browser's guess, `cleanUpExpired.applies`: claimed, by a Team the person manages, with write access, not a connection's nor deleted in Entra, and with an expired client secret that isn't exempt. Which Teams the person manages is asked for once a row is ticked, not before (`useManageableTeams`).
- **One more thing from the server.** A count of skipped rows opens their names (§7.1), so the rows endpoint takes `reason`, as it takes `outcome`: `GET …/bulk-actions/{id}/items?outcome=skipped&reason=not_claimed`. A reason can say different things, such as which Team claims a row, so the dialog keeps the rows whose message is the line's, and names the first 20, then "and 254 more". Nothing else on the server changed.
- **The dialog** is rendered only while it's open, so each opening prepares afresh. Its title is "Clean up expired client secrets", without a count, as §7.2 has it, and "None of the 15 selected can be cleaned up" when every row is skipped. Its consequence and estimate are one paragraph, and the phrase is the server's `confirmPhrase`, which also decides whether there is one: none for one row. The verb is `aria-disabled` and described by the phrase's label until they match; the server's refusals, such as 409 `bulk_action_expired` and 429 `bulk_actions_running`, show inside it. Started, focus goes to the heading's box.
- **The line.** Each line is one of the person's own bulk actions on app registrations (`GET …/bulk-actions`), on every app registration list, not only the one it came from: a selection by ID doesn't say which that was. It shows while it runs, and once it ends until it's dismissed or a day has passed, so a result nobody dismisses doesn't stay for the 30 days the rows are kept. What's dismissed is kept in this browser (`localStorage["lookout-bulk-dismissed"]`, the last 50, reads wrapped in `try`), as nothing on the server records it. Under a running line is a thin bar of how far it has got, as the mockup has it. "Waiting for Entra" isn't said: the API doesn't say that a row waits on the budget. As rows finish, the lists are reloaded at most every 10 seconds, and once when it ends.
- **How far.** "412 of 596 done" counts the rows with an outcome, failed and skipped-as-it-ran included, of those it set out to do: the total less the rows skipped as it was prepared. Its hidden status line says the line's words with the true count, taken afresh, while it runs, only as the count passes a tenth, and otherwise whenever its words change, as when rows still finishing after Stop fail; an ending that failed is said in an alert beside it, there from the start, so it's read out. It's read while it runs, and once stopped while rows it had started still finish, and not after.
- **Endings** not worded in §9.2. A row skipped as it ran says which: "2 had nothing left to clean up.", or "2 were asked for again, and are cleaned up by that request." ("1 was …, and is …"), as the server says it. None done and some failed, danger, "Nothing was cleaned up. All 3 failed." (or "It failed."), or, when others were skipped as they ran, "Nothing was cleaned up. 3 failed." then those sentences; with "See the 3 that failed", as the reasons differ from row to row. None done and none failed, info: "Nothing was cleaned up. Each one had nothing left to clean up by the time Lookout came to it.", "… Each one was asked for again, and is cleaned up by that request." ("It was …" for one), or both sentences when some were each. Stopped is info, as §9.2 says, not the mockup's neutral, which isn't a tone the system has, and says only the rows done are done: "Stopped. 412 of 596 were done, and stay done. 3 failed. 1 had nothing left to clean up. 2 are still finishing. 178 weren’t started.", or "Stopped. None of the 5 were done." ("It wasn’t done." for one), each later part only when there are any; with failures it's a warning, with "See the 3 that failed". The result page's Done chip with no rows says "None of its rows is done yet." while it runs, and "None of its rows was done." once it has ended.
- **The result page**, `/o/<slug>/bulk-actions/<id>`, crumb App registrations › the action. Its line says the filters it came from in the master list's chip words, or "· 3 ticked" for rows ticked by hand, and links App registrations with that query. Its chips are `ToggleChip`s with the action's own counts, `?outcome=` in the URL. Its `ListStatus` adds "184 still to do" and "184 not started" when there are. Rows are by place in the list, a page at a time, with `ListFoot` and their own Rows at a time (`bulk-action-items`); a row that's running has an info dot "Running" Pill, and the header's Pill is an outline "Prepared" for one never started. Under 640px the Pill and the line go under the name. A name links to the app registration's page whether or not it's still there. Under it, in 12px, one line, cut, as the master list has it, is its Entra tenant (`entraTenantName`), so the same name in two tenants reads as two; a row whose tenant has since been removed says none (#468). "Try the 3 failed again" reads every failed row's ID, opens the same dialog for them, and, once started, opens the new action's result page.
- **Not yet:**
  - *The audit log's link to the result page* (§9.3). Built since (#467): a bulk action is one of the audit log's objects, `bulk_action`, which its preparer and Organization admins may open while it's kept, as they may read it. Its own entries' first count ("596 app registrations") links to its result page, where its list is (`bulkResultPage`), and is plain once it's purged. A change a bulk action made names it under `bulkActionId`, which stays in `NotObjectIDKeys`: that sentence doesn't name it.
  - *e2e*: Stop midway, a Team owner's rows of another Team, and Read-only rows aren't in `bulk.spec.ts`. The fake Graph's five rows finish before a Stop can land, and it has no expired client secret in a Read-only or Owned-only tenant; the Go tests (`bulk_actions_test.go`) and the web's unit tests cover each. The owner's workflow needs bulk Claim, slice 4.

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
| On an app registration **no Team claims** | **No**, and the row says why (D18) | Lookout doesn't write to an app registration nobody has claimed. Claim it first (§10.3) |
| On an app registration **deleted in Entra** | **No** | Entra can't be written to. If it's restored, they're back, and can be cleaned up then |

**No grace period, either way** (D17). In plain words: a client secret that expired yesterday is deleted when you press Clean up, and nothing is deleted until someone does. Lookout's automatic cleanup of a Rotation binding's superseded client secrets is separate, and doesn't change.

- *Before* expiry: a client secret that expires tomorrow works today. Deleting it early is general deletion.
- *After* expiry: it's dead the moment it expires, so there's nothing to wait for. Its name, key ID, hint and expiry are kept in the audit entry, for anyone asking later which one it was.
- The worker allows for clocks: it deletes only what Entra itself says expired at least 5 minutes ago (§10.4).

### 10.3 Who, and in which write modes

**Who** (D18, changed: the first version also let an Organization admin clean up an unclaimed app registration):

- **Only on an app registration a Team has claimed**, by **Team owners of that Team, and Organization admins.** The same people who create its Rotation bindings and force a cleanup (`canManage`, `bindings/settings.go:205`), under the same rule that keeps Lookout from rotating an unclaimed one (`Rotatable`, `bindings/settings.go:173`). So Lookout still writes only to app registrations a Team is responsible for.
- **An unclaimed app registration is unmanaged, and is claimed first.** In a bulk selection it's skipped, with "Not claimed by a Team. Claim it first." On its own page the action isn't offered, and the Client secrets tab says why in one line: "Lookout cleans up expired client secrets once a Team has claimed the app registration. Claim it first."
- At the demo's scale that's 314 of the 1,003, on 274 app registrations *(measured)*.

**The owner's workflow**, which slices 3 and 4 make whole (mockup frame 1 runs it):

| Step | The person | What it uses |
|---|---|---|
| 1 | Searches App registrations for a name, such as "ledger" | The list's own search |
| 2 | Ticks the heading's box, then "Select all 62 that match “ledger”" | §4.1 |
| 3 | `Claim…`, chooses the Team, confirms. An Organization admin's claims are direct, so they're done in seconds | Slice 4 |
| 4 | Presses "Open the Team’s app registrations" in the result line. Or stays: the same search now shows the same rows, claimed | §9.2 |
| 5 | Ticks the heading's box, "Select all", then `Clean up expired…`, and confirms | Slice 3 |

Nothing in step 5 depends on the rows having just been claimed: it's the Team's tab, or any list, with rows a Team claims.

**Write modes.** Lookout may delete a client secret where it may create one (`bindings/cleanup.go:150`).

| Write mode | Clean up expired |
|---|---|
| **Tenant-wide** | Yes, on every app registration |
| **Owned-only** | Only where the Entra connection is one of the app registration's Entra owners. Others are skipped with that reason |
| **Read-only** | No. Skipped: "Lookout can only read Fabrikam (Read-only)" |
| **Insufficient** | No. Lookout can't sync the tenant at all |

On one app registration's page the action isn't offered where Lookout can't write, and the tab says why in one line: "Lookout can’t delete these: it can only read Fabrikam (Read-only). Delete them in Entra." It's the same reason the page gives for not rotating (`whyNotRotatable`). An unclaimed one has its own line, above.

### 10.4 What happens

For each app registration, in the worker:

1. **Check again**, under the app registration's lock: that a Team claims it, the person's role in that Team or as an Organization admin, and the write mode.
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
- **Afterwards** the tab says, in the success `Callout` it already uses for a forced cleanup: "Lookout is deleting 3 expired client secrets from Entra. Reload the app registration in a minute to see how it went.", then why any others were left *(as built, §10.9)*. If any fail, the row says why under its name, as a failed cleanup does today (`CleanupError`).
- This table gets no boxes (§2). With at most a handful of rows, the tab's action is "all of them" and the row's is "this one".

**In bulk**, from the three app registration lists: `Clean up expired…` in the selection bar (§3). The way there is one press from the Overview: its "Expired, unmanaged" card opens the list filtered to them, then the heading's box, "Select all 886 that match", and the action. The 274 that no Team claims are skipped and named, and the owner's workflow above is how they're reached.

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

### 10.9 As built (slice 1)

Slice 1 follows §10 but for what's said here.

- **What's stored.** Migration `00068_expired_client_secret_cleanups.sql` adds one table, `expired_client_secret_cleanups`: a row for each client secret someone asked to clean up, by app registration and key ID, with who asked, when and for which Team while it's queued, the job's lease on it, its decision to delete it, its tries, and why the last one failed. The cleanup drops it once it has recorded the deletion; it isn't tied to the client secret's mirror row, which a sync may drop first. One that failed, of a client secret the mirror no longer has, the cleanup scheduler drops. The page reads it as `clientSecretCleanups` on the app registration: a queued one has a "Cleanup queued" `Pill` and no Clean up, and a failed one says "Last cleanup failed: …" under its key ID and offers Clean up again, as a superseded one does.
- **The endpoint** is `POST …/app-registrations/{id}/client-secrets/clean-up-expired`, with the key IDs the dialog listed. It answers 202 with those queued and those left, each with its reason, and `skippedSummary`, the same sentences the 409 gives for them, which the tab shows after what it's deleting: "Lookout is deleting 3 expired client secrets from Entra. Reload the app registration in a minute to see how it went. Of the others, 2 are exempt: remove their exemptions, then ask again.", or for one left "The other one is exempt: remove the exemption, then ask again."; one already being cleaned up says only that, after the toast's own reload; 409 `nothing_to_clean_up` if none qualify, with one's reason whole, or how many were left for each reason, the most first, each with its next step where it has one ("None of these can be cleaned up now. 2 are exempt: remove their exemptions, then ask again. 1 is no longer in Entra, as of Lookout's last read."), `not_claimed` with §10.3's line, `no_write_access`, `connection_app_registration` or `deleted_in_entra`; 403 for anyone else. It's in the role matrix as Team owners'.
- **Only what the person confirmed** *(departure from §14)*. §14 asks that one Entra lists as expired and the mirror doesn't have is deleted too. The dialog lists what it deletes ("Lookout deletes these 3"), so the job deletes only the key IDs it was given, which the mirror had. One that isn't mirrored yet is offered once the next sync has it. Slice 2 can ask for every one the mirror has for a row, which is the same.
- **The 5 minutes** of §10.4 allow for clocks that differ, Lookout's and Entra's, not a grace period. They're kept twice: the page and the endpoint leave out one that expired less than 5 minutes ago, by the mirror (`expired_recently`), and the job leaves one that Entra says did, saying to try again in a few minutes. Nothing waits.
- **One job for each app registration**, `clean_up_expired_client_secrets`, unique while it's queued or running, takes everything queued for it under a lease. Anything asked for while it runs, it does next; the cleanup scheduler queues a job for anything left queued with no job, such as after a crash. Pressing twice queues nothing more, but the latest asker takes the request over, with the Team that claims the app registration then: the job checks their rights, and the audit entry names them. If they've lost their rights by then, it fails with why, though an earlier asker might still have them; asking again settles it.
- **Checked again as the job runs**, under the Organization's lock and the app registration's, for each person who asked: the Team that claimed it when they asked still does ("now claimed by another Team" if not), they're still a Team owner of it or an Organization admin, and the write mode (`lockManageable`, as forced Clean up has). Then, by the mirror, still unmanaged, not orphaned, not exempt and not an unresolved attempt's. Then the live read.
- **One lock for the checks and the delete** (§10.4 step 4), without holding it over Graph: the job takes each client secret under the Organization's lock, with a lease, and every change that would undo a check runs under the same lock and asks first (`expiredcleanup.Yield`). While the job holds a client secret, the change is refused, 409 `cleanup_in_progress`: "Lookout is cleaning up an expired client secret of billing-api. Try again in a few minutes, once it's done.", the same on every endpoint, but removing an Entra tenant, which says how many: "Lookout is cleaning up expired client secrets of 2 app registrations in this Entra tenant, including billing-api. Try again in a few minutes, once it's done."; while it's only queued, the change goes ahead and drops it from the queue. The changes are: adopting it into a Rotation binding, as one is created or repaired; exempting it, or its app registration; releasing the app registration, or deleting the claiming Team; and the orphan sweep claiming it to delete under Orphan handling Delete, which leaves one a cleanup holds for its next run. These need nothing:
  - *Orphaned, or an unresolved attempt's name*: both need an `addPassword` attempt with its exact name, and an attempt made after the job's check has a name of its own that an existing client secret can't have.
  - *The write mode*: it's checked under the lock, and the job deletes within the 2 or 3 minutes that follow. A grant withdrawn in that window is withdrawn as the delete runs, as it would be had the delete come a moment earlier; and if Graph refuses because of it, that refusal isn't tried again, and the row says why.
  - *A connection's client secret*: a connection's app registration is refused before anything is queued, and its working client secret can't be one Entra says expired at least 5 minutes ago, which is all the job deletes.
  - *The person's role*: it's checked under the lock as the job takes the client secret. A role lost after that doesn't stop the delete, which runs as the person who asked, as any job runs as whoever queued it.
  - *Its expiry*: Entra's own date is read live, after the check.
- **Every deletion is audited.** The job records its decision to delete each client secret, the role it acts in, and the client secret's name, hint and expiry, under the lock and before it calls Graph, and clears it in the transaction that writes the audit entry. Recording is tried 3 times, a quarter of a second, then half a second, apart; if it still fails, the worker comes back once its lease has run out, about 5 minutes on, and records it then. A job whose lease another job took meanwhile records nothing, and leaves the decision to that job. Until a decision is settled, no change may undo it, nobody may ask for it again ("It's already being cleaned up. Reload the app registration in a minute to see how it went."), and removing the Entra tenant waits.
- **Taking up a decision an earlier job left**, a job checks it again, as for a new one. If it passes, the job goes on as now: it reads Entra and deletes it if Entra still lists it, as the person who asked, now. If it doesn't pass, because the person lost their role, the Team released it, or it's exempt now, the job never calls Graph: it reads Entra, and records the deletion the earlier job made, as that job's, if Entra no longer lists it, with `recovered: true` in the audit entry, as any decision a later job settles has; if Entra still lists it, it fails with the reason, and the decision ends, unless an earlier try for it may already have deleted it (below).
- **When Lookout can't tell whether it was deleted**, the decision stays, and the row says so: "Lookout couldn't tell whether this was deleted: Microsoft Graph failed when Lookout read the app registration. Lookout will look again in a few minutes and finish the cleanup if it can. Graph said: …". A failed read says what happened: Lookout couldn't get a token for the Entra connection (any failed token request, Conditional Access, a code Entra says to retry, or a token endpoint it can't reach), or Microsoft Graph failed (a server's error), was too busy to answer (a 408 or 429), refused (another 4xx), or didn't answer (a network failure or a timeout); what Graph said follows, if it answered. A read failure that won't be tried again says what to do: ask again in a few minutes, check that Lookout can reach Microsoft Graph, ask an Organization admin to test the Entra connection, or the connection problem's own advice. When removePassword fails and the read after it fails too, the row says both, and names the call each "Graph said" belongs to: "Lookout couldn't tell whether this was deleted: Microsoft Graph didn't confirm that it deleted it, and then the read of the app registration failed. … When Lookout tried to delete it, Graph said: …. When Lookout then read the app registration, Graph said: …". The read's part never names Microsoft Graph a second time: "… and then the read of the app registration failed", "went unanswered", "was too busy to answer the read …", "refused the read …", or "Lookout couldn't get a token …". There are two such cases, each with its own count:
  - *Entra can't be read* for a decision an earlier job left: the read fails, consent was withdrawn, or the master key fails. That's a recovery, not a try. Graph saying the app registration itself is gone (404) isn't one: the decision settles at once, as gone.
  - *removePassword fails in a way that may have deleted it all the same*, and the read after it still lists it, which may be stale, Entra being eventually consistent: a server's error, a timeout, no answer, a 400, or a 409 that the Graph client's retries didn't clear. A 404 is the app registration gone: the Graph client answers it as done, so the client secret is recorded as deleted. We assume, without Microsoft documenting it, that Graph answers 400 for a key ID it doesn't know, as it would to a try whose earlier answer was lost. That's an unclear try, counted on its own, apart from a new request's tries ("Microsoft Graph didn't confirm that it deleted it, and Entra may not show it yet"). If the read after it fails too, it's a recovery. Only Graph refusing outright, a 401, a 403, consent missing, or another 4xx but 408 and 429, ends the decision, with what Graph said, as an ordinary failure, unless an earlier try may already have deleted it. If the read after an unclear answer shows it gone, it's recorded as deleted, with `answerLost: true`: Lookout sent the delete, so it most likely did it. If Graph refused the delete, or answered 400, and the read after shows it gone all the same, something else, or an earlier try, deleted it: it's recorded as plain gone, with `alreadyGone: true`, and `recovered: true` if an earlier job decided it.
  - The worker comes back a minute later to read Entra again. After 5 recoveries, the last writes an entry that says so, "Tried to clean up the expired client secret … of …: it may have been deleted from Entra, but Lookout couldn't confirm it" (an action of its own, `client_secret.cleanup_unconfirmed`, "Expired client secret cleanup unconfirmed", with `error` "Lookout couldn't tell whether this was deleted: …."), logs at error level with why, and lets go, so the app registration's changes are no longer held up. After 3 unclear tries with Entra still listing it every time, it ends one of two ways. If removePassword answered 400 at any time, whatever the read after it showed, an earlier try may have deleted it and every read since been stale, so the last ends as after 5 recoveries: the unconfirmed entry, and the row dropped. The row keeps what Graph said to the 400 (`bad_request_said`), and the entry quotes it, and the last answer if that wasn't a 400: "Earlier, when Lookout tried to delete it, Graph said: 400 …. The last time Lookout tried to delete it, Graph said: …". Whenever it quotes the 400, each quote names its call, the read's too ("When Lookout read the app registration, Graph said: …"), and a failure that never reached Graph, such as a token or the master key, has none. Otherwise the last is an ordinary failure, with what Graph said: "Lookout tried 3 times to delete the client secret, and Entra still lists it. Ask again, or delete it in Entra. Graph said: …", not tried again, and no unconfirmed entry. Asking again, or a try that surely failed, sets both counts, and the 400, back to none.
  - *An earlier try may already have deleted it*: a job records its decision before it calls removePassword, so any decision an earlier job left, without recording what came of it, may have been carried out. A check that fails, or Graph refusing, with Entra still listing it, which may be stale, doesn't end it as an ordinary failure, as "so Lookout left it" may not be true. It ends as after 5 recoveries, with the unconfirmed entry, as the person who asked, and the row dropped: "<why>, so Lookout stopped. It may already have deleted it.", then what Graph said, each quote naming its call: "The person who asked is no longer a Team owner of the Team that claims it, or an Organization admin, so Lookout stopped. It may already have deleted it. Earlier, when Lookout tried to delete it, Graph said: 400 …". The 400 rule wins over Graph refusing outright. Only 3 unclear tries with no 400 still end as an ordinary failure, as above. A check never blames Microsoft Graph, which it doesn't ask: the app registration deleted in Entra ("Lookout's last sync found the app registration deleted in Entra"), or a connection's ("It's now the app registration of an Entra connection, the Mail connection or a Key Vault connection"), says so, and on the row as the 409 does; an error no check expects says "The cleanup hit an error Lookout didn't expect, before it asked Microsoft Graph to delete the client secret".
  - On the page, a row whose decision a job kept says so in `--warning-soft-fg`, an uncertain state, not "Last cleanup failed" in red, which only a failure gets (`cleanupUncertain`). A row a job is only working on, decided or not, isn't uncertain: only a keep after the decision makes it so.
- **Asked for while a job holds it**, it isn't queued again, and the answer says so (`running`).
- **A failure that may pass**, such as Entra unreadable for a new request, before any delete, is tried again, up to 3 tries in all. That count, `tries`, is apart from the unclear tries and recoveries above. The next try comes by River's backoff, or a minute later when the same job has also kept a decision. Its row says "Lookout will try again.", and neither that Lookout left it nor to try again; one that won't be tried again says Lookout left it, and what to do. A refusal, whether the connection's or Graph's own 403 or other 4xx, a write mode, or a person who may no longer, isn't tried again. Lookout's own delete, `removeExpired`, reads the app registration after any error, as above.
- **Known, and accepted:**
  - A 404 on the app registration settles a decided client secret as gone. If the app registration is restored from Entra's recycle bin, the client secret comes back with it, shows as Expired again, and can be cleaned up again.
  - A request that never reached Graph, a token failure or a context that ended before it was sent, counts as unclear. That's safe: the next job reads Entra.
  - A new request whose app registration is gone at the first read is left alone, saying so. After a removePassword that failed, a 404 on the app registration is recorded as gone.
- **Audit**: `client_secret.cleaned_up` ("Expired client secret cleaned up") for a deletion, and `client_secret.cleanup_unconfirmed` ("Expired client secret cleanup unconfirmed") for one Lookout gave up on without knowing, both in the Cleanup group, so its filter shows both, and the action filter and the CSV tell them apart. Each targets the app registration, with the person as actor in the role they acted in (`team_owner`, or `organization_admin`), and its Entra tenant and app registration related, and its Team: the one that claims it, or else the one that claimed it when they asked, which a change that drops the claim waits for. `bulkActionId` comes with slice 2, which must place it in `NotObjectIDKeys`. Asking, and a try that fails, write nothing, as §8.8 says of a row.
- **The digest** counts them through a digest-only notification event, `expired_cleaned_up`, as Orphan handling's deletions are: "Expired client secrets cleaned up", linking to the Team's Activity or the audit log filtered to the action.
- **The lines of §10.3** are an info `Callout` above the table: the mockup's neutral one isn't a tone the system has. Each shows only while there are expired client secrets that would otherwise qualify. Where Lookout hasn't detected the write mode, or it's Insufficient, the line says so in those words.
- **One named like an unresolved `addPassword` attempt** is offered Clean up on the page, which can't tell, and the endpoint skips it (`attempted`) saying to try again once that rotation is done. It's rare and brief, and saying so took less than a field on every client secret.
- **The dialog** from a row is titled "Clean up the expired client secret", from the tab "Clean up expired client secrets", each with the app registration's name under it (`subject`).

## 11. Accessibility, and phone width

### 11.1 Keyboard and screen readers

- **Each box is a real checkbox**, named for its row: "Select Payroll API". The heading's is named "Select all 25 shown", and is `aria-checked="mixed"` when some are ticked.
- **The count is announced.** A `role="status"` line, always in the page and empty while nothing is selected, says "3 selected", "All 25 shown are selected", "All 886 that match are selected", "Selection cleared". `ListStatus` stays in the page for screen readers while the bar covers it, so the list's own count isn't lost.
- **The bar is a `role="toolbar"`** named "Actions for the selected app registrations", the next thing after the filters in Tab order and before the table. One Tab stop, with the arrow keys between its buttons.
- **Focus doesn't move when the bar appears.** The person is in the table, choosing. It moves only when they go to it.
- **No shortcut is bound.** Escape belongs to dialogs and menus, and Ctrl+A to the browser. `Clear` is a button.
- **The dialog** is the Dialogs rule: focus to its first field, which is the phrase where the action asks nothing else. The verb is `aria-disabled` until the phrase matches, and described by the phrase's label, so a screen reader hears why. Enter does nothing until then. Focus returns to the bar's button on Cancel, and to the table's heading once the action starts, as the bar has gone.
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
> - **All that match.** Once every shown row is ticked, the bar offers the rest by number: "All **25** shown are selected. Select all 886 that match". The selection is then the list's search and filters, less any row unticked after, and is worked out by the server when the action is chosen. There's no limit on how many: select all selects all.
> - **A change of search, filter, sort or page size clears the selection**, and so does leaving. Show more keeps it. It's not in the URL and never comes back with Back (Back and Forward): it's what you were doing.
> - **A bulk action always asks**, in a `Dialog`: its title is the verb and the number it will act on ("Claim 12 app registrations"), then one paragraph of consequence with the numbers, any fields, and the rows that are skipped, counted by reason. The verb repeats the count. Its last field is a phrase to type, the verb with the count and the noun, and the Team a Claim is for ("claim 12 app registrations for Payments", "delete 3 Teams"), at any size from two rows, and the verb can't be pressed until it's typed; capitals, spaces and the comma in a number don't matter. One that will take more than a minute says about how long ("About 40 minutes").
> - **Rows the person can't act on are skipped, with the reason**, in the dialog before and in the result after. They're never unselectable, the action is never refused for them, and they're never dropped silently.
> - **It's one request.** The server stores the rows and the worker does each one as the person, with its own check, outcome and audit entry. A row that fails doesn't stop the rest, and nothing is undone.
> - **Progress** is a `Callout` above the table, in a `role="status"` region, with the count, "See each result" and `Stop`. It becomes the result when the action ends, and stays until dismissed. Each row's outcome is on the action's result page.

**§3, Tables**, after the sentence about `ListStatus`: "On a table with selection the line is 40px tall, and the selection bar takes its place while rows are ticked (Selection and bulk actions)."

**§3, Dialogs**, in "Used for": add "and every bulk action". And after "asks for its name to be typed, inside the dialog": "A bulk action asks for a phrase with its count instead (Selection and bulk actions)."

**§3, Back and Forward**, in "What you were doing is never restored": add "a selection".

**§3, Detail page layout**, the app registration page's paragraph, after "Create a Rotation binding (primary, while its tab is open)": add "Clean up expired… (red ghost, while Client secrets is open and two or more can be cleaned up)". And in the Client secrets sentences: "An expired, unmanaged row has Clean up under its Pills, as a superseded one has."

**ADR-0004**, an amendment, added by slice 4. Draft:

> ## Amendment: bulk claims check the mirrored owners (#399)
>
> A single claim still reads the app registration's Entra owners live, as above. A bulk claim, many app registrations for one Team in one action, checks each against the owners Lookout has mirrored, and makes no call to Microsoft Graph. It does so only while the mirror is fresh: the Entra tenant's last sync succeeded and read its owners within the last 17 minutes, the rule a single claim already uses when it can't read Entra live. Otherwise the app registration isn't claimed, and the person is told to try again after the next sync.
>
> So for a bulk claim, ownership is as of the last sync, up to 17 minutes ago, and not as of the claim. Someone removed as an owner in Entra within that time can still claim in bulk, and someone just added can't yet. We accept that: a claim was never undone by losing ownership later, the window is short, the audit entry records that the mirror was used and when it was read, and reading Entra for each of thousands of rows would make a bulk claim wait on Graph's limits for something a sync already knows. An Organization admin's claims, single or bulk, check nobody's ownership, as before.

**GLOSSARY.md:**

> **Bulk action**:
> One action a person applies to several rows of a table at once, such as claiming 40 app registrations. Lookout does each row on its own, as that person: its own check, its own outcome and its own audit entry. A row the person can't act on is skipped, with the reason.
> _Avoid_: Batch, mass action, multi-edit

> **Cleanup**:
> Deleting from its app registration a client secret that's finished with: a superseded one, on schedule when it expires or on demand as a **Forced cleanup**, or an Expired client secret, when a Team owner or Organization admin asks.

And **Expired client secret** gains: "Once a Team has claimed its app registration, a Team owner of that Team, or an Organization admin, can clean it up from Lookout, where its Entra tenant's write mode allows."

## 13. Slices

One pull request each, in this order.

| # | Slice | Size | Closes |
|---|---|---|---|
| 1 | **Clean up expired, on one app registration.** The function of §10.4, its job and its endpoint. The row's `Clean up`, the tab's `Clean up expired…`, the dialog. Audit, GLOSSARY, `direction.md`'s two sentences. No selection, no bulk | M | #400's first half |
| 2 | **Bulk actions on the server.** The two tables, the six endpoints, the `bulk` queue and its one job an action, the per-tenant write budget, the daily purge, the audit entries. One action: `app_registrations.clean_up_expired`, calling slice 1's function. The master list's parameters parsed in one place for the list and for a selection. Proved at 10,000 rows. Nothing a person sees | L | |
| 3 | **Selection in the web app.** `Table`'s box column, `useSelection`, `SelectionBar`, the confirm dialog with its phrase and its estimate, the progress line, the result page with its foot, in the gallery. On the three app registration lists, with Clean up expired. `direction.md`'s new section | L | #400 |
| 4 | **Claim, in bulk.** The action and its dialog. A Team owner's rows checked against the mirrored owners while they're fresh, with ADR-0004's amendment (§12). "Request those 3…" for the rows skipped for ownership, and "Open the Team’s app registrations" in its result line, which completes the owner's workflow (§10.3) | M | |
| 5 | **Request, in bulk.** One justification, no row limit. The notifier sends one email for a bulk action's events. The budget counts it once | M | |
| 6 | **Requests: Approve, Deny and Cancel in bulk.** Selection on To decide and Yours. One email for each Team | M | |
| 7 | **Teams: Delete in bulk.** Selection on Teams, its phrase, the table of what goes | M | |
| 8 | **Members.** Remove from a Team, Remove from the Organization, Revoke and Resend Invitations | M | #399 |

- **Slice 1 needs nothing else**, and can ship first, alone. Nothing decided since changes it: one app registration's Clean up expired types nothing, and works only where a Team has claimed it.
- **The owner's workflow**, search, select all, claim to a Team, clean up, works once slices 1 to 4 are in.
- **Slice 3 needs `ListFoot` and `usePagedList`** from `lists-at-scale.md`'s slice 1, since "the rows shown" is theirs. Slices 6, 7 and 8 need that proposal's slices for Requests, Teams and Members, which is why they're last.
- Slices 4 to 8 each add an action to what 2 and 3 built, and don't depend on each other, except that 6 should follow 5.

## 14. Tests for the builder

**Go**

- **Clean up expired, against the fake Graph** (`azure/fakegraph.go`): it deletes an unmanaged expired one; and never a current, superseded, pending, orphaned or exempt one, one with an unresolved attempt's name, one on a connection's app registration, one with no expiry, one that expires in a minute, or one that expired after the person confirmed. A table-driven test with a row for each line of §10.2.
- The live read wins: a client secret the mirror says expired and Entra doesn't list is counted as gone; one the mirror doesn't have and Entra lists as expired is deleted.
- Who: a Team owner of the claiming Team may; a Team member, another Team's owner and a plain member may not; and on an unclaimed app registration nobody may, an Organization admin included: it's skipped with `not_claimed`, and the single endpoint refuses it with a message that says to claim it first. Add each to `rolematrix_test.go`.
- Write modes: Tenant-wide, Owned-only with and without ownership, Read-only, Insufficient. As `writescope_test.go` does for rotation.
- One audit entry for each client secret, with the person as actor. `audit_completeness_test.go` knows the new actions.
- A delete that fails partway leaves the rest, records why, and a second run deletes only what's left. A delete whose answer is lost is retried and counts "not there" as done.
- **Bulk actions:** prepare stores exactly the list's rows for a query, with `except` left out; a second Organization's rows can never be selected (`isolation_test.go`); a query's selection equals what the list endpoint returns for the same parameters, row for row.
- Start is idempotent: two concurrent starts queue one job. A prepared action older than 15 minutes answers 409.
- **At 10,000 rows**, seeded in the test database: prepare is one statement and stores 10,000 rows; walking the result's pages returns each row exactly once; the job, cancelled midway and started again, finishes with no row done twice; Stop halts with at most 4 rows still running. It asserts counts and plans, not the clock.
- The job works for 2 minutes, queues itself again, and a second bulk action gets a turn meanwhile.
- Each row is authorized as the person, now: revoke their Team owner role mid-run and the remaining rows fail with that reason.
- Stop leaves done rows done and marks the rest. A job run twice does each row's work once.
- The budget: a row whose tenant's budget is spent waits while rows of other tenants go on, and it doesn't fail; a 429 pauses the tenant's budget for `Retry-After`. Checked with the fake clock, not the wall clock.
- **A Team owner's bulk Claim** makes no Graph call (the fake Graph counts none) and takes nothing from the refresh budgets. With a fresh mirror: a row they own is claimed, with `ownerCheck: "mirrored"` and the time in its audit entry; a row they don't is skipped. With a failed last sync, or owners read more than 17 minutes ago: every row of that Entra tenant is skipped as out of date, and rows of a fresh tenant still go. A sync that fails between prepare and a row's turn stops that row. An Organization admin's rows are claimed whatever the mirror's age. A single claim still reads Entra live.
- The documented lag, as a test that states it: an owner removed in Entra after the last sync is still claimed in bulk, and isn't after the next sync.
- Rotations aren't delayed: with a 10,000-row bulk action running, a rotation job starts at once (`jobtimeouts_test.go`'s shape).
- A bulk Request records one email to the admins and takes one from the budget, at 2 rows and at 2,000. A bulk Approve records one for each Team.
- `start` refuses a missing or wrong phrase with 422 and starts nothing; the right phrase in other capitals, with extra spaces or without the comma is accepted; a bulk action of one row needs none.
- Only the starter and Organization admins can read a bulk action; anyone else gets 404.
- Nothing a row records can hold a client secret's value (`secret_leak_test.go`).

**Web, unit**

- `useSelection`: ticking, the heading's three states, Shift range, all-that-match with exceptions, cleared by a change of query and kept by Show more and by a reload.
- `SelectionBar`: each state of §4.1; an action that applies to none isn't there; the count on a button; no count when all that match.
- The confirm dialog: the counts from the server, the skipped block, no verb when nothing can be done, the phrase at 2 rows and at 9,112, the verb disabled until it matches, Enter pressing it once it does, and the estimate's wording at 30 seconds (none), 2 minutes, 40 minutes and 3 hours.
- The progress line: running, each ending of §9.2, Stop.
- The Client secrets tab: `Clean up` on expired unmanaged rows only; the tab's action at two or more; neither where Lookout can't write or where no Team claims the app registration, and the line that says why in each case.
- `tokens.test.ts` needs nothing: no token is added.

**e2e**

- A new `web/e2e/bulk.spec.ts`, seeded with 60 app registrations, 30 of them with expired client secrets, in a Tenant-wide and a Read-only Entra tenant:
  - Tick three, the bar says so, and the table hasn't moved (the first row's `y` is unchanged).
  - The heading's box, then "Select all 30 that match", then Clean up expired: the dialog's counts, the skipped Read-only rows, confirm, the line counts up, the result page lists every row, and the list's status line falls.
  - Changing the search clears the selection. Back never restores one (`history.spec.ts`).
  - Stop midway: the done rows stay done.
  - As a Team owner: the rows of another Team are skipped with the reason.
  - The owner's workflow, as an Organization admin: search, select all that match, claim for a Team, open the Team's app registrations from the result line, select all, clean up. The unclaimed rows were skipped before the claim and are cleaned up after it.
  - Every bulk dialog asks for its phrase before its verb can be pressed, at 3 rows as at 30. One app registration's own Clean up expired asks for nothing typed.
  - As a Team owner: a bulk Claim claims the rows the mirror has them owning, skips the rest with the reason, and "Request those 3…" opens Request for them.
  - At 390px and 320px the list, the bar and the dialog don't scroll sideways.
  - Keyboard only: Space ticks, Tab reaches the bar, and Enter in the dialog does nothing until the phrase is typed.
  - axe on the list with the bar, on each dialog, and on the result page, in both themes.
- `components.spec.ts`: `SelectionBar`, the box column and the progress line in the gallery, screenshotted in every scheme and both themes.

**At scale, by hand, before closing #400:** on the demo, run the owner's workflow on the 274 unclaimed app registrations with expired client secrets, then select all 886, clean up, and check that a rotation started meanwhile isn't delayed and that the Graph client's throttling count stays at zero.

## 15. Decisions for the owner

**D1 to D29 are decided by the owner**, D1 to D26 on 29 Nov 2026 and D27 to D29 after the first revision. Four changed from what was recommended: **D7**, **D18**, **D27** and **D29**. The table keeps what was recommended and says what was decided. **D30** is a recommendation the owner hasn't ruled on.

### 15.1 Decided

| # | Decision | Recommended | Other options | Decided |
|---|---|---|---|---|
| D1 | Where the ribbon is | **In the status line's place above the table**, sticking under the top bar while rows are selected (§3, B) | In the table's heading row (A). A bar at the bottom of the window (C). A command bar that's always there, disabled until something is ticked (D) | As recommended |
| D2 | What select all means | **Two steps: the heading's box selects the rows shown, then "Select all 886 that match" selects every row that matches the search and filters, loaded or not** (§4.1) | One step: the box selects all that match at once. Or only the rows shown, with no way to the rest | As recommended |
| D3 | A change of search, filter or sort | **Clears the selection** (§4.3) | Keeps it, so rows can be gathered across several searches, with "5 selected, 3 not shown" | As recommended |
| D4 | Rows the person can't act on | **Can be ticked, and are skipped with the reason**, in the dialog before and the result after (§6) | Their boxes are disabled. Or the action is refused until they're unticked | As recommended |
| D5 | How it's sent | **One request; the server stores the list and the worker does each row**, for every bulk action (§8.1, C) | A request for each row from the browser (A). One request that does everything before it answers (B) | As recommended |
| D6 | A row that fails | **The others go on, nothing is undone, and "Try the failed ones again" takes only those** (§8.5) | All or nothing, which can't hold for anything that calls Entra | As recommended |
| D7 | The most rows in one bulk action | **1,000** (§4.2) | 200, to keep a mistake small. No limit | **Changed: no limit.** "Select all N that match" always selects all N (§4.2) |
| D8 | Which tables get it | **The app registration lists, Requests, Teams, a Team's members, Members and Invitations** (§2) | Only the app registration lists and Requests, which are the owner's first examples and slices 1 to 6 | As recommended |
| D9 | Release in bulk | **Not now.** Releasing an app registration deletes every Rotation binding on it: `releaseBindings` (`claims/bindings.go:42`) removes them with the claim, and ends its exemptions. Nothing changes in Entra or Key Vault: the client secrets stay, unmanaged, and the Key Vault secrets keep their values. A bulk Release would do that to every selected row | Add it to a Team's App registrations tab, with a typed phrase as for Teams | As recommended |
| D10 | Confirming a bulk action whose single action asks for a typed name | **A table of what goes, and one phrase with the count: "delete 3 Teams"** (§7.3) | Type each name. Or no bulk for such actions at all | As recommended |
| D11 | A bulk Request, against the 10 Requests an hour | **Counts once, and emails the Organization admins once** (§8.7) | Each row counts, so a bulk Request stops at 10. Or a separate, larger budget | As recommended |
| D12 | Emails from a bulk action | **One for each recipient, for the whole action** (§8.7) | One for each row, as the single actions send today | As recommended |
| D13 | Where a result lives | **The line above the table, and a result page that the audit log links to. Rows kept 30 days. No list of bulk actions** (§9) | Only a dialog, lost on leaving. Or a "Bulk actions" page in the sidebar | As recommended |
| D14 | Stopping one | **`Stop`, at once, with no question. Done rows stay done** (§9.1) | No Stop: once confirmed it runs to the end | As recommended |
| D15 | Which client secrets Clean up expired deletes | **Expired client secrets only, as GLOSSARY defines them: unmanaged, expired, still in Entra** (§10.2) | Also an orphaned one that has expired, under Report only | As recommended |
| D16 | An expired client secret that's exempt | **Left alone, and the row says so.** Remove the exemption first | Cleaned up like any other: it's dead either way | As recommended |
| D17 | A grace period | **None.** It qualifies once it has expired; never before (§10.2) | Only 7, or 30, days after it expired, in case someone is still looking for it | As recommended. A client secret that expired yesterday is cleaned up when someone presses Clean up |
| D18 | Who may clean up | **Team owners of the claiming Team, and Organization admins. On an unclaimed app registration, Organization admins only** (§10.3) | Claimed app registrations only, so an admin claims first | **Changed: claimed app registrations only**, for Team owners of the claiming Team and Organization admins. An unclaimed one is skipped: "Not claimed by a Team. Claim it first." (§10.3) |
| D19 | Where Lookout can't write (Read-only, or Owned-only without ownership) | **Skipped in bulk with the reason; not offered on the app registration's page, which says why** (§10.3) | Offered and refused, with the reason in an error | As recommended |
| D20 | Deleting a client secret that still works | **Not in scope.** If wanted later: one at a time, with the name typed, as its own issue (§10.7) | Add it now as a row action | As recommended |
| D21 | Confirming Clean up expired | **A dialog that lists or counts them. Nothing typed** (§7.3) | The app registration's name typed, as forced Clean up asks | As recommended, for one app registration. In bulk, D27's phrase is typed |
| D22 | Email when expired client secrets are cleaned up | **None.** It's in Activity and counted in the next digest (§10.4) | A Deleted email to the Team, as for a superseded one | As recommended |
| D23 | The word | **"Clean up"**, with GLOSSARY's Cleanup widened (§10.6) | "Delete expired client secrets", keeping Cleanup for superseded ones | As recommended |
| D24 | On an app registration's Client secrets tab | **`Clean up` on each expired row, and `Clean up expired…` in the header for two or more** (§10.5) | Only the header's action, with a box for each in its dialog | As recommended |
| D25 | Bulk actions that never call Entra, such as an admin's claims | **Go through the worker too**, for one mechanism (§8.1) | Done in the request, so they're instant and have no progress line | As recommended |
| D26 | How far to go | **All eight slices** | Slices 1 to 3, which close #400 and prove the mechanism. Or 1 to 6, the owner's own examples less Teams | As recommended |

### 15.2 Decided after the first revision

| # | Decision | Recommended | Other options | Decided |
|---|---|---|---|---|
| D27 | A typed phrase before a bulk action starts | A phrase with the count, for any bulk action on more than 1,000 rows, as the guard the cap was | Nothing typed unless the action removes things. Or a higher line, such as 5,000 | **Changed: every bulk action asks for its phrase, at any size from two rows**, so the experience is the same every time (§7.3). Single actions stay as they are |
| D28 | How fast bulk writes to Entra | **300 writes a minute for each Entra tenant**, a quarter of the 1,200 Entra allows one connection, so rotations always have room (§8.6). 10,000 app registrations' expired client secrets take about 40 minutes | 600, half: about 20 minutes, with less room. 120, a tenth: about 1 hour 35 minutes | As recommended |
| D29 | How a Team owner's bulk Claim checks Entra ownership | A live read for each row, from a read budget of its own, 120 a minute for each Entra tenant | The Account's own 10 a minute, as a single claim uses | **Changed: against Lookout's mirrored owners, with no call to Entra**, while the mirror is fresh by the rule a single claim uses; otherwise the rows are skipped. The owner accepted the lag of up to 17 minutes. It amends ADR-0004 in slice 4 (§8.6, §12) |

### 15.3 Recommended, and the owner's to change

| # | Decision | Recommended | Other options |
|---|---|---|---|
| D30 | The most rows in one bulk Request | **No limit**, as for every bulk action. It counts once against the 10 Requests an hour (D11), emails the Organization admins once with the count (D12), and admins approve or deny in bulk (slice 6). A Request writes nothing to Entra, so a cap would guard only against a Team owner filling To decide, which one bulk Deny empties, with the audit log naming who filled it (§8.7) | A cap on bulk Requests alone, such as 200 rows. Or each row counted against the budget, which stops a bulk Request at 10 |

## 16. Unsure of

- **Entra's write limits in practice.** The numbers in §8.6 are Microsoft's documented ones, which its page says can change. I didn't call Entra. Slice 2 should run a few hundred deletes against a test tenant (`live_cleanup_test.go` has the shape), watch the throttling count, and check that 300 a minute is as quiet as it looks on paper.
- **The estimate's accuracy.** It assumes the budget is what limits the work. If Entra answers slowly, 4 rows at once may not reach 300 writes a minute, and the run takes longer than the dialog said. The progress line's "about 20 minutes left" is from the real pace, so it corrects itself; the dialog's first figure may need a margin.
- **4 rows at once** is a guess, to be set by that same test.
- **10,000 claims in "about a minute".** Each claim takes the Organization's lock, briefly. I didn't run 10,000 of them, and other changes in the Organization wait their turn between them.
- **The measurements of §4.2** are from made-up rows in an empty database on a laptop. They show there's no cliff, not what production will take. The tables there are my sketch of §8.3, not a migration.
- **Whether a client secret's expiry can change in Entra.** I believe a client secret's end date can't be edited once it's created, so an expired one stays expired. *(Inference, from memory of Graph's `addPassword` and `removePassword`; I didn't check the documentation.)* The design doesn't lean on it: the worker reads Entra live and goes by the date it finds.
- **"An expired client secret can't sign in."** The dialog says so. It's true of Entra's token endpoint as I understand it. If any Microsoft service honours an expired one, the wording is wrong, though deleting it would then be the right thing to do anyway.
- **Exempt and expired (D16).** I've read an exemption as "hands off". 25 of the 1,003 are exempt *(measured)*, so it's a small set either way.
- **What a superseded client secret reads as after #377.** `client_secrets.superseded` is a stored flag (`db/migrations/00021_superseded_client_secrets.sql`). §10.8 assumes that deleting a binding clears it, as `delete-binding.md` §5 says ("They stop reading Superseded"). If #377 leaves it set, those client secrets never count as Expired and this design wouldn't reach them.
- **The mirrored owners (D29).** I read the freshness rule in the code and didn't run a claim against a stale mirror. I also didn't check that a sync mirrors every owner of an app registration with a very long owner list. If it reads only a first page of them, a real owner could be skipped in bulk; they could still claim that one singly.
- **The phrase on a phone.** Typing "clean up 668 expired client secrets" on a phone keyboard is slower than at a desk. It's what was decided, and the forgiving match helps; if it grates, the phrase could shorten to the verb and the count.
- **The production example of §8.6** uses a count I was given. Its 15 to 20 minutes assumes Entra answers each call in a few tenths of a second.
- **The 16px taller status line** (D1). On a page with several tables with selection it adds up. If it reads as a gap, the bar can instead overlay the line and the table's first 16px, which moves nothing either but covers the top of the heading.
- **One email for a bulk action** (§8.7) is the largest unknown in size. The notifier sends an event an email today. I sized slice 5 as M on the strength of the digest already building one email from many events, without reading how much of that can be shared.
- **The result page's place.** A page with no list that leads to it is unusual here. I think the line and the audit log are enough, and D13 has the alternative.
- **Selection inside a form with unsaved changes.** No table that gets selection is in a form with a save bar today, so the bar at the top and the save bar at the bottom never meet. If one ever is, a bulk action is an action: it runs from its dialog and leaves the unsaved changes as they were (`settings-save.md` §5).
- **The mockup** stands a script in for the server. Its counts are made up to match the demo's, and its "Entra" is a timer.
