# Back and Forward return you to where you were

**Status: proposal, awaiting the owner's decisions (§7).** Spike for #300.

No mockup: nothing here changes how a page looks.

Code references are `path:line` under `web/src/`, at `6f3fe5d2`. The audit is from reading the code, not from pressing Back in a browser: slice 1's tests confirm each row before anything is changed (§6). A sentence marked *(inference)* is my reasoning, not something I read in the code.

## 1. Summary

**The goal**, as the owner put it: Back and Forward return a person to exactly where they were. That's the page, the tab and the sub-view, and where feasible the filters, sort, search and open row. It holds across the whole app, and when someone leaves a page for another and comes back, not only inside one page. It's for reading. Nothing that acts is ever restored.

**What the audit found** (§2):

- **Tabs behave in three different ways.** Some push a history entry, some replace it, and the Team page's keep the tab outside the URL altogether. That last one is the bug in the issue.
- **Filters are mostly right already.** The master list, Teams, Requests and the audit log keep theirs in the URL. Six views don't: the Activity on three pages, the Members search, and the two "needs attention" filters.
- **Nothing restores how a page was left.** Every return lands at the top of the page, with every expanded row closed.
- **No test presses Back.** `web/e2e` has no `goBack` or `goForward` at all, which is how three behaviours grew side by side.

**The rule I propose**, in one line:

> **What you're reading is in the URL: a tab opens a new history entry, and a filter, search or sort changes the one you're on. How you left it is kept with that entry. What you were doing is never restored.**

**The plan**: five slices (§6). The first fixes the issue's example and sets the rule down; the last makes the rule hard to break.

## 2. The audit

Every page, with what it keeps and where. Two questions for each:

- **In the page**: change the view, then press Back. What happens?
- **Across pages**: change the view, open another page, then press Back. What comes back?

"Leaves" means Back skips the change and goes to the page before. "Steps" means Back undoes the last change and stays on the page. Scroll and expanded rows are the same everywhere, so they're in §2.2, not in every row.

### 2.1 Pages

| Page | View state | Where it lives | In the page | Across pages |
|---|---|---|---|---|
| **Overview** `/o/…` | None | | | Returns |
| **App registrations** (the master list) | Name, Entra tenant, Team, management and the other filters; sort and order | URL, replaced on each change (`pages/org/AppRegistrationsPage.tsx:73`) | Leaves | **Restored** |
| | "More filters" open | Component state, opened from the URL when a filter in it is set (`:689`) | | Restored if one of its filters is set; else closed |
| **App registration** | Tab (Rotation bindings, Client secrets, Certificates, Details, Activity) | URL `?tab=`, replaced (`pages/org/AppRegistrationPage.tsx:358`) | Leaves | **Restored** |
| | Rotation bindings: "needs attention" only | Component state (`components/RotationBindings.tsx:298`) | Leaves | **Lost** |
| | Activity: its filters | Component state (`components/Activity.tsx:56`) | Leaves | **Lost** |
| | `?binding=`, the binding a link marks | URL, read once and then removed (`AppRegistrationPage.tsx:371`) | | Not replayed, by design |
| **Rotation binding** | None | | | Returns |
| **Teams** | Search; Your Teams or All Teams | URL `?q=&mine=`, replaced, the search after a pause in typing (`pages/org/TeamsPage.tsx:57`, `:149`) | Leaves | **Restored** |
| **Team** | Tab (Members, App registrations, Notifications, Defaults, Activity) | **Component state**, set once from `?tab=` when the page opens. Clicking a tab doesn't touch the URL (`pages/org/TeamPage.tsx:135`, `:181`) | Leaves | **Lost.** Returns to Members, or to the tab the link that opened the page named. This is the issue's example |
| | Activity: its filters | URL, replaced, kept only with `tab=activity` (`TeamPage.tsx:126`) | Leaves | Restored, with the tab, once a filter is set |
| **Members** | Tab (Members, Invitations) | URL `?tab=`, replaced (`pages/org/MembersPage.tsx:80`) | Leaves | **Restored** |
| | Search | Component state (`MembersPage.tsx:187`) | Leaves | **Lost** |
| **Member** | None | | | Returns |
| **Requests** | Tab (To decide, Yours, Decided) | URL `?tab=`, **pushed** (`pages/org/RequestsPage.tsx:263`) | **Steps** | **Restored** |
| | Kind; Team | URL, replaced (`RequestsPage.tsx:138`) | Leaves | **Restored** |
| **Entra tenants** | "Can't sync" only | Component state (`pages/org/EntraTenantsPage.tsx:142`) | Leaves | **Lost** |
| **Entra tenant** | Tab (Connection, App registrations, Details, Activity) | URL `?tab=`, replaced (`pages/org/EntraTenantPage.tsx:293`) | Leaves | **Restored** |
| | Activity: its filters | Component state (`Activity.tsx:56`) | Leaves | **Lost** |
| **Key Vaults** | Tab (Vaults, Connections) | Each tab is a route, so a link **pushes** (`router.tsx:288`) | **Steps** | **Restored** |
| **Registered vault** | `#bindings`, from a link | URL hash (`pages/org/RegisteredVaultPage.tsx:118`) | | Returns |
| **Key Vault connection** | Tab (Connection, Vaults, Details, Activity) | URL `?tab=`, replaced (`pages/org/KeyVaultConnectionPage.tsx:259`) | Leaves | **Restored** |
| | Activity: its filters | Component state (`Activity.tsx:56`) | Leaves | **Lost** |
| **Defaults** | None: a form | | | Returns; unsaved input is gone, as today |
| **Email** | Tab (Mail connection, Deliveries, Extra addresses) | Each tab is a route, **pushed** (`router.tsx:363`) | **Steps** | **Restored** |
| **Notifications** | `?team=&stop=` from an email, and a Subscribe shortcut's draft | URL, read once and then removed (`pages/org/NotificationsPage.tsx:71`, `:86`) | | Not replayed, by design |
| **Audit log** | Its filters | URL, replaced (`pages/org/OrgAuditPage.tsx:70`) | Leaves | **Restored** |
| **Account** | `#appearance` and other anchors, from a link | URL hash (`pages/AccountPage.tsx:62`) | | Returns |
| **Platform** | Tab (Organizations, Platform operators, Audit log) | Each tab is a route, **pushed** (`router.tsx:478`) | **Steps** | **Restored** |

### 2.2 The same on every page

| What | Where it lives | Across pages |
|---|---|---|
| **Scroll position** | Nowhere. The router isn't told to restore it (`createAppRouter`, `router.tsx:576`), and it sets the browser's own restoring to manual | **Lost.** Every return is at the top of the page *(inference, from the router's source at 1.171; to confirm in slice 1)*. **Corrected in slice 4**, in a browser: the router leaves the browser's own restoring on unless told to restore, and the browser restores the window while the page's data is cached, across pages and between one page's tabs. It's lost when the page renders short at first, as a list does once it has gone from the query cache, after five minutes: the window stops where the short page ends (371 left, 218 back) |
| **Expanded rows** in any app registration list (the master list, a Team's, an Entra tenant's) | Component state, one per row (`AppRegistrationsPage.tsx:1034`) | **Lost.** All closed |
| **Pages loaded with "Load more"** (app registration lists, audit log, Activity) | The query cache | Kept while the cache has them, a few minutes *(inference; confirmed in slice 4 for the master list's Show more)*; then the first page only. *Superseded by `lists-at-scale.md` §4.5: kept 30 minutes, with the number of rows shown, and then the first page at the top.* |

### 2.3 What is never restored today, and shouldn't be

| What | Where it lives |
|---|---|
| Open dialogs and menus, and what's typed in them | Component state |
| Unsaved input in a settings form (Defaults, Team defaults, Mail connection) | Component state |
| A toast, or a line such as "Saved" or a Test result | Component state |
| A link's one-time instruction (`?binding=`, `?team=&stop=`, a Subscribe draft, `#<connection id>`) | URL, then removed with a replace |
| Sign-in: a page without a session goes to `/sign-in` and on to Entra | Redirects (`router.tsx:124`, `App.tsx:27`) |

## 3. The causes

The issue names four likely ones. All four are here, and a fifth.

| Cause | Where | What it breaks |
|---|---|---|
| **State kept outside the URL** | The Team page's tab; the Activity's filters on three pages; the Members search; the two "needs attention" filters; expanded rows | Leaving and coming back loses it. This is the issue's bug |
| **Tab changes that replace the entry** | App registration, Entra tenant, Key Vault connection, Members | Coming back works. But Back never returns to the tab you were on before, and these pages disagree with Requests, Key Vaults, Email and Platform, whose tabs push |
| **Links that drop the search** | None found that matter. A breadcrumb or the sidebar opens a list without its filters, but that's a link, which opens a view afresh; Back still returns to the filtered one | Nothing |
| **Redirects that add or swallow entries** | The old addresses (`/invitations`, `/mail`, `/deliveries`, `/subscriptions`) and `/` all redirect with a replace, so they leave no trap. After a delete, the page goes to its list with a push, so Back shows the deleted object's "not found" page (`TeamPage.tsx:877` and four like it) | A dead end after a delete. It's a flow, not a view, so it's left alone (D6) |
| **Nothing restores scroll** | The router's options | Every return is at the top |

Under them all is one cause: **there's no rule, and no test.** Each page chose for itself.

## 4. The rule

Three kinds of state, and one answer for each.

### 4.1 What you're reading: the URL

**The tab, the sub-view, the filters, the search and the sort are in the URL**, as search parameters the route checks. If a change shows different records or a different panel, it's this kind.

- **A tab pushes.** Opening another tab adds a history entry. Back returns to the tab you were on.
- **Everything else replaces.** A filter, a toggle such as Your Teams or "needs attention" only, a search, a sort: each changes the entry you're on. Back leaves the list as a whole.
- **The first tab has no parameter**, as today: `/teams/<id>` is Members.
- **A tab's own filters are in the URL only while that tab is open**, as the Team page's Activity does today.

The test is simple enough to apply without thought: **is it a tab? Push. Otherwise replace.**

### 4.2 How you left it: the history entry

**Scroll position and expanded rows are kept with the history entry**, not in the URL. Back and Forward restore them, and so does a reload *(not in the end: slice 4 keeps them in memory, as browser storage stays empty, so a reload starts afresh; §8)*. A copied link doesn't carry them: someone else's scroll position isn't part of what you're showing them.

- Scroll: the router's own scroll restoration, which is one option. *(Built instead in memory, by the entry's key, as the router's keeps its positions in session storage; §8.)*
- Expanded rows: the entry's state (`history.state`), which the router already uses for one thing (`HistoryState`, `router.tsx:593`). *(Built in memory by the entry's key too: the router's history takes a change to `history.state` for a navigation.)*

### 4.3 What you were doing: never

**Anything that acts, or that claims something happened, is never restored.** Back abandons it.

| Never restored | Why |
|---|---|
| A dialog or a menu, open or not | Reopening Delete, Claim or Rotate now on Back would put a destructive action one keypress away |
| What was typed into a form and not saved | Restoring it would look saved |
| A request that was sent | Back must never send it again |
| A toast, "Saved", a Test result | It was about a moment that has passed |
| A link's one-time instruction, such as an email's stop link | It's removed once read, so Back doesn't ask again |
| Sign-in and its redirects | They belong to the session, not to a view |

**The line**: if restoring it could change data, or could make a person think data changed, it isn't restored. A view only ever reads.

### 4.4 Push or replace for tabs

This is the one real choice (D1).

| Option | Back, inside a page | For | Against |
|---|---|---|---|
| **A. A tab pushes** (recommended) | Returns to the tab you were on | A tab is a different thing to read, and Back undoing "I opened Activity" is what people expect. Key Vaults, Email, Platform and Requests already work this way, and three of them must: their tabs are routes. One rule for every tab | Looking through five tabs takes five Backs to leave the page |
| B. A tab replaces | Leaves the page | History is a list of pages. Wandering through tabs costs nothing | Back can never return to the tab you came from. To be one rule, the routed tabs and Requests would have to be changed to replace too |

Either one fixes the issue's example, because the fix there is the tab being in the URL at all. I recommend A because the owner's words are "the tab you were on", and under B that's true across pages and false inside one.

Filters replace under both. A search that pushed would add an entry at each pause in typing.

### 4.5 The owner's example, under the rule

A person opens the Payments Team, opens its Activity tab, filters it to rotations, then opens App registrations from the sidebar.

| Step | History | The URL of the newest entry |
|---|---|---|
| Opens the Team | 1 | `/teams/<id>` |
| Opens Activity | 2 | `/teams/<id>?tab=activity` |
| Filters to rotations | 2 | `/teams/<id>?tab=activity&action=…` |
| Opens App registrations | 3 | `/app-registrations` |
| **Back** | 2 | The Team, on Activity, filtered, scrolled to where they were |
| **Back** | 1 | The Team, on Members |
| **Forward**, twice | 3 | App registrations |

Today the first Back lands on the Team's Members tab, at the top, unless a filter happened to be set.

## 5. What changes, page by page

| Page | Change | Kind |
|---|---|---|
| Team | The tab goes in the URL, and pushes | Tab |
| App registration, Entra tenant, Key Vault connection, Members | The tab pushes instead of replacing | Tab |
| Requests, Key Vaults, Email, Platform | Nothing: they push already | |
| App registration, Entra tenant, Key Vault connection | The Activity's filters go in the URL, as the Team's are | Filter |
| Members | The search goes in the URL, after a pause in typing, as Teams' does | Filter |
| App registration (Rotation bindings), Entra tenants | "Needs attention" only, and "can't sync" only, go in the URL | Filter |
| Master list, Teams, audit log | Nothing: they're right already | |
| Every page | Scroll is restored | Entry |
| Every app registration list | Expanded rows are restored | Entry |
| Dialogs, forms, toasts, one-time links, sign-in, the page after a delete | Nothing, on purpose | |

`direction.md` §3 gains the rule, under Page rules and Tabs, so the next page follows it.

## 6. Slices

Each slice adds to one new spec, `web/e2e/history.spec.ts`, which drives the browser's own Back and Forward (`page.goBack()`, `page.goForward()`). Each test has the same shape: set a view, leave by a real link, go Back, check the view; go Forward, check the other page; go Back again.

| # | Slice | Size | e2e, with Back and Forward |
|---|---|---|---|
| 1 | **The rule, the Team page, and tests for what already works.** `direction.md` gets §4. The Team page's tab goes in the URL and pushes. Tests are written first for every "Restored" row of §2.1, so the audit is confirmed and can't regress | M | The issue's example: Team, App registrations tab, open an app registration, Back. The owner's example: Team on a tab, sidebar to App registrations, Back. Then: master list filters and sort; Teams search and toggle; Requests tab and filters; audit log filters; Key Vaults, Email and Platform tabs |
| 2 | **Every tab pushes.** App registration, Entra tenant, Key Vault connection and Members change from replace to push, through one shared hook for a tab in the URL, which the Team page moves onto too | M | On each: tab, tab, Back returns to the first tab, Forward to the second; tab, another page, Back returns to the tab |
| 3 | **Filters that live in a component go in the URL.** The Activity's on three pages, the Members search, and the two "needs attention" filters. All replace. Requests moves onto `useUrlTab`: its first tab, To decide, loses `?tab=decide`, and a tab change keeps its Kind and Team filters, which are the page's, not one tab's | M | On each: set it, open another page, Back restores it; set it, Back leaves the page. Requests: To decide has no parameter, and a tab keeps the filters |
| 4 | **How you left it.** Scroll restoration on. Expanded rows in the entry's state. A check that "Load more" pages are still there on return | M | Master list: scroll down, expand a row, open an app registration, Back: the row is open and the page is where it was. A tab change doesn't jump to the top |
| 5 | **The guard.** A lint rule or unit test that fails on a `replace` for a tab, and on a `navigate` with `replace` outside the shared hooks. A test that Back with a dialog open closes nothing but the page, and never reopens it | S | Open Delete Team, press Back, press Forward: no dialog. Follow an email's stop link, confirm, leave, Back: it doesn't ask again |

Order: 1, 2, 3, 4, 5. Slice 1 alone closes the issue as reported. Slices 2 to 4 are what makes it hold everywhere, and can go in any order after 1. Slice 2 is the only one that changes something a person may have got used to: Back inside those four pages now steps through tabs.

## 7. Decisions for the owner

| # | Decision | Recommended | Other options |
|---|---|---|---|
| D1 | A tab change | **Pushes** (§4.4, A) | Replaces, everywhere, with the routed tabs and Requests changed to match |
| D2 | A filter, toggle, search or sort change | **Replaces**, as now | Pushes, so Back undoes one filter at a time |
| D3 | Expanded rows and scroll | **Restored on Back and Forward, kept with the history entry, not in the URL** (§4.2) | In the URL too, so a link opens the row; or not restored |
| D4 | The sub-view filters ("needs attention" only, "can't sync" only, the Members search) | **In the URL**, so they're restored and a link can carry them | Kept with the history entry only |
| D5 | Where the line is | **Nothing that could change data, or look as if it had, is restored** (§4.3): dialogs, unsaved input, requests, toasts, one-time links, sign-in | Restore unsaved form input too |
| D6 | Back after deleting something shows its "not found" page | **Leave it.** It's a flow, which the issue says not to change. Raise it as its own issue if it grates | Replace the entry on delete, so Back skips the dead page |
| D7 | How far to go | **All five slices**, so the whole app follows one rule | Slice 1 only, which fixes the reported bug |

## 8. Unsure of

- **Scroll, until it's measured.** I read that every return lands at the top from the router's source, not from a browser. Slice 1's first test settles it. If the browser already restores some of it, slice 4 shrinks. *Measured in slice 4: the browser restored it whenever the page's data was cached (§2.2).*
- **Scroll restoration and lists that load.** The router restores scroll when the page has rendered. A list that isn't in the cache any more renders short at first, so the position may be lost on a return after a few minutes. Slice 4 should test a return after the cache has gone, and may need the list's loaded height held. *Slice 4 found it lost. `RouterRoot` keeps each entry's place in memory, and follows the page as it grows until the window gets there, the person moves it, or 15 s pass. A list's "Show more" pages aren't loaded again, so the window gets only as far as the first page reaches. *Superseded by `lists-at-scale.md` §4.5: once the cache has gone, the list opens at the top, and `RouterRoot` no longer follows a list that comes back shorter.* The router's own scroll restoration isn't used: it keeps its positions in session storage, and nothing of ours goes in browser storage (`sign-in.spec.ts` checks it stays empty), so a reload, or a new tab, starts at the top with every row closed, unlike §4.2's first plan.*
- **Unsaved input in a settings form.** Back leaves the Defaults page and drops what was typed, without asking. That's today's behaviour and I've left it: asking "leave without saving?" changes a flow. It's worth its own issue.
- **Sign-in after a session ends.** The page goes to `/sign-in`, then to Entra, then back. I didn't trace what Back does from there. It's outside this rule (§4.3) but worth one manual check.
- **Unit tests that expect a replace.** Some tests of the four pages in slice 2 may assert the history's length. They'd change with the rule, which is a change to the test's meaning, not a weakening: the pull request should say so.
- **`Tabs` keeps every panel mounted.** With the tab in the URL and Back stepping through tabs on one page, the page stays mounted and panels keep their state, which is what's wanted. I didn't check each panel for something that assumes the tab only ever changes by a click.
