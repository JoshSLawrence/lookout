# Lists at scale: one way to page, one way to search

**Status: approved by the owner on 29 Nov 2026, with two decisions changed (§12): the page size is 25 and each table's can be set (D2), and Back restores a list exactly or not at all (D10).** Design for #390, #391, #392, #393 and #394. Every slice of §10 is built: where each departs from the text, its "As built" section, after §10, says so. Nine lists that grow with more than one object's parts still load whole, accepted unpaged on 2 Dec 2026 in the backlog review, as none hurts at today's scale: `TestListEndpointsTakeALimit` names each with what it grows with, and one is paged when it does hurt ("As built: slice 9").

**Mockup:** [`lists-at-scale/mock.html`](lists-at-scale/mock.html). Open it in a browser. Every frame works: type in a search box, press Show 25 more, change Rows at a time, switch a tab. A script stands in for the server and answers after about 150 ms. It shows the Members page, a Team's Members tab with Leave Team in its header, the Teams list and Requests, each at desktop width and at 390px, in light and dark, then the search and the paging state by state, the alternative, and what Back returns to.

Code references are `path:line` at `0046d5dc` (`origin/main`); web paths are under `web/src/`, server paths under `server/internal/`. Figures marked *measured* are from the local scale demo (9,999 members, 300 Teams, 5,000 app registrations) or from a throwaway PostgreSQL 17.12 loaded with its member names (§2). A sentence marked *(inference)* is my reasoning, not something I read or measured.

## 1. Summary

**The problem.** Lookout's lists were built for tens of rows. At 10,000 members, four of them break, and seven more are cut off or unbounded (§3).

- The Members page downloads every member, 2.8 MB, and draws 10,000 rows. It takes 5.2 s to appear, and each keystroke in its search freezes the page for 1 to 4 s *(measured)*.
- A Team's Members tab draws all 502 rows, with no search.
- The Teams list stops at 200 of 300. Requests stops at 100 of each kind and counts only what it loaded.
- The audit log and every Activity tab also download every member, to fill one filter.

**The server isn't the slow part.** It returns all 9,999 members in 50 ms *(measured)*. The time goes on drawing 190,000 DOM nodes, and on redrawing them at each keystroke. So the fix is to send and draw less, not to make a query faster.

**The rule I propose**, in one paragraph:

> **A list shows 25 rows. A line above it counts the whole list, a foot below it says how many are shown, and "Show 25 more" adds the next 25, which are already fetched. Each table's rows at a time can be set to 25, 50 or 100. A list with more rows than it shows has one search box. The server searches and ranks; the browser marks the match, and narrows what's on screen while the server answers.**

**Recommended:**

- **Paging:** "Show more" with a keyset cursor, the next page fetched ahead (§4, option A). It's what the app registration list and the audit log already do. Two things are new: the foot says how many are shown, and the next page is there before it's asked for.
- **Search:** on the server, with one set of matching rules in one Go package, backed by a `pg_trgm` index (§5). The browser has the same rules in one small module, for marking matches and for lists it holds whole.
- **Leave Team** goes in the Team page's header (§6.2).
- **Requests** gets one endpoint for both kinds, and true counts (§6.4).

- **Back** returns a list exactly as it was left, for 30 minutes; after that it opens at its first page (§4.5).

**The plan:** ten pull requests (§10). The first two change no endpoint's shape, only the default `limit`.

## 2. What was measured

All on one laptop, so read them as sizes, not as promises.

**The demo today** (Chromium, 1280px, signed in as an Organization admin):

| What | Result |
|---|---|
| `GET /members` | 9,999 members, 2,810,931 bytes, 50 ms from the server. The API isn't compressed |
| Members page, from navigation to drawn | 5.2 s. 10,159 table rows, 191,685 DOM nodes, a page 563,440px tall |
| Typing "a" in its search | The page is frozen 1,057 ms |
| Typing "an" | 1,811 ms to the next frame, 2,445 ms until it settles |
| Typing "and", "ande", "anders" | 326 ms, 136 ms, 74 ms, as fewer rows match |
| Clearing the search | 3,910 ms frozen, 8.4 s until it settles |
| A Team's Members tab, 502 members | 118 KB, 502 rows, a page 28,696px tall |
| `GET /teams` | 200 of 300, 69 KB |
| Requests, as an admin | 80 + 96 pending, and exactly 100 + 100 decided: both decided lists are cut off |

The search's cost is the redraw, not the matching: the filter itself is three `includes` a member (`pages/org/MembersPage.tsx:173`). *(inference, from the times falling as the matches do)*

**The search SQL of §5**, on PostgreSQL 17.12, the version Lookout ships, with 99,990 accounts, 9,999 of them in the Organization searched. Median of 7 runs, planning included. It ran in a container on a Mac, which is slower than a server's own disk and CPU.

| Query | No trigram index | With a GIN trigram index |
|---|---|---|
| Count the Organization's members | 1.6 ms | 1.3 ms |
| First page by name, 51 rows | 26 ms | 1.9 ms (with a name index) |
| Search "a", ranked, with its total | 67 ms | 39 ms |
| Search "an" | 40 ms | 23 ms |
| Search "and" | 29 ms | 11 ms |
| Search "anders" | 32 ms | 6.0 ms |
| Search "anders jan", two words | 32 ms | 1.8 ms |
| Search "contoso.example", which every member matches | 70 ms | 40 ms |
| Close matches for "andersn", a typo | **831 ms** | 21 ms |
| Close matches for "schmit" | **630 ms** | 15 ms |

What it says:

- With the indexes of §5.8, every search is under 50 ms. One or two letters can't use the trigram index, and are the slowest, at about 40 ms.
- **Typo matching needs the index.** Without it, it takes most of a second. With it, about 20 ms.
- On PostgreSQL 19, outside a container, the same queries took 2 to 47 ms, and the index was 8.5 MB for 100,000 accounts, beside a 22 MB table.

**Memory**, for §4.5: 1,000 member rows, held as 40 pages of 25, are 275 KB of JSON and 0.42 MB of heap once parsed (Node 22's V8); 5,000 rows are 1.7 MB.

## 3. The audit

Every list or table in the web app. "Scale" is its size in the demo, or what bounds it.

**Loads:** *all* = every row in one response, no limit. *cap N* = the first N, and no way to the rest. *keyset* = a page at a time, by cursor.

### 3.1 Lists that break or are cut off

| # | List | Loads | Search | Scale | Verdict |
|---|---|---|---|---|---|
| 1 | **Members** (`pages/org/MembersPage.tsx:300`) | All: `GET /members`, no limit (`ListMembers`, `db/queries/organizations.sql:59`) | Browser: `includes` on name, email and username, 300 ms after typing stops; `?q=` in the URL | 9,999 | **Breaks.** #390 |
| 2 | **A Team's Members tab** (`pages/org/TeamPage.tsx:263`) | All: `GET /teams/{id}/members` (`ListTeamMembers`, `db/queries/teams.sql:65`) | None | 502 | **Breaks.** #391 |
| 3 | **Teams** (`pages/org/TeamsPage.tsx:306`) | Cap 200 (`tenancy/teams.go:118`), with a true `total` and a line saying "Showing 200 of 300" | Server: `strpos` on the name; `?q=` and `?mine=` in the URL | 300 | **Cut off.** #392. At 390px its table is wider than the page |
| 4 | **Requests**, all tabs (`pages/org/RequestsPage.tsx:507`) | Cap 100 a kind and a status: four requests (`api/queries.ts:1495`, `:1564`). No total | Browser filters by kind and Team | 176 pending, about 330 decided | **Wrong counts.** #393. Tab counts, the header Pill and the sidebar count what was loaded (`requests.ts:83`) |
| 5 | **The audit log's Actor filter** (`pages/org/OrgAuditPage.tsx:78`, `components/AuditFilterBar.tsx:129`) | All members, into a `select` with an option each | The `select`'s own | 9,999 | **Breaks**, quietly: 2.8 MB to open the audit log |
| 6 | **Each Activity tab's Actor filter**, for admins (`components/Activity.tsx:69`) | The same | The same | 9,999 | **Breaks**, the same way |
| 7 | **The join requests line** on a Team (`components/MembershipRequestsCallout.tsx:21`) | The Organization's pending Membership requests, cap 100, then filtered to the Team in the browser | None | 96 | **Wrong** once there are over 100 |
| 8 | **Overview's Requests card and To decide** (`pages/org/OrgHomePage.tsx:636`, `:868`) | The same capped lists; shows "100+" | None | 176 | Honest, but not a count |
| 9 | **Deliveries** (`pages/org/DeliveriesPage.tsx:71`) | Cap 100, newest (`notify/notify.go:372`). No total | None | 100 | **Cut off**, and doesn't say so |
| 10 | **A Registered vault's bindings** (`pages/org/RegisteredVaultPage.tsx:331`) | Cap 200, with a total and "Showing N of total" | None | 477 across vaults | **Cut off**, but says so |
| 11 | **Unregistered vaults** (`components/UnregisteredVaults.tsx:211`) | Cap 200, with a total and "the N most used shown" | None | Small | **Cut off**, but says so |

### 3.2 Lists that page well today

| List | Loads | Search | Scale | Verdict |
|---|---|---|---|---|
| **App registrations**, the master list, and the same list on a Team's and an Entra tenant's page (`pages/org/AppRegistrationsPage.tsx:290`) | Keyset, 50 at a time: `GET /app-registrations?limit=50&cursor=`. Hand-built SQL, `(sort_name, id) > (…)`, with a `total` counted on every page (`entra/masterlist.go:665`, `:695`). "Show more", a ghost button | Server: `strpos` on the name, 300 ms; every filter in the URL | 5,000 | **Works.** Nothing says how many are shown. The next page waits for the press |
| **Audit log, platform audit log, every Activity** (`components/AuditTable.tsx:145`) | Keyset on the entry's ID, 50 at a time, newest first (`audit/audit.go:368`). No total. "Load older entries" | Server filters, in the URL. No free text | 43,000 | **Works.** Its status line counts what's loaded: "50 entries · the newest, with older ones below" |

### 3.3 Pickers, which are already bounded

| Picker | Loads | Search |
|---|---|---|
| **Team search** (`components/TeamSearch.tsx`) | `GET /teams?q&match=fuzzy`, shows 8 | Server, ranked in five tiers, the last "its letters in order" (`db/queries/teams.sql:17`); 250 ms |
| **Member search** (`components/MemberSearch.tsx`) | `GET /member-search?q`, 20 at most, from 2 characters | Server: `strpos` on name, email and username, names that start with it first; 300 ms. Rate-limited for non-admins |
| **App registration search**, in the audit filters and Subscriptions | `GET /app-registrations?name&limit=10` | Server: `strpos`; 300 ms |

Three pickers, three sets of matching rules. Only Teams has ranking, and only in the picker: the Teams page's own search doesn't use it.

### 3.4 Lists that are small by nature

All load whole, with no search, and that's right: Entra tenants, Key Vault connections, Registered vaults, an app registration's client secrets, certificates and Rotation bindings, a binding's client secrets, a member's Teams, Your Organizations, Subscriptions (50 at most), extra addresses (20 at most), Platform organizations and operators, Overview's Your Teams (10).

Three could grow with a large Organization, and are left for the last slice: **Invitations** (all, no limit, `db/queries/invitations.sql:21`), a Team's **Notifications choices** (a row a Team member, so 502), and Notifications' **From your Teams** (a row for each of your Teams). *As built: slice 9 paged the Invitations only. The other two still load whole, accepted unpaged on 2 Dec 2026: the choices grow with one Team's members, and From your Teams with one person's Teams. Seven more lists are accepted so too ("As built: slice 9").*

### 3.5 What the database has

- No `pg_trgm`, `unaccent` or `citext`. No migration creates an extension.
- `accounts` has no index on `display_name`, `email` or `username`.
- `teams` has a unique index on `(organization_id, lower(name))`; `app_registrations` has `(organization_id, lower(display_name), id)`, which the master list's keyset uses.
- Every search is `strpos(lower(…))` or `LIKE`. Nothing folds accents, so "muller" doesn't find "Müller".
- PostgreSQL 17.12 (`compose.yaml:61`). Migrations are goose files in `server/internal/db/migrations/`; the latest is `00065`.

## 4. One pagination pattern

### 4.1 Options

| | A. Show more, fetched ahead (recommended) | B. Numbered pages | C. Loads as you scroll |
|---|---|---|---|
| What you see | 25 rows, then "Showing 25 of 9,999" and **Show 25 more** | 25 rows, then "1–25 of 9,999" and ‹ 1 2 3 … 400 › | Rows keep arriving as you near the end |
| Reach any row | By searching, or by pressing | By searching, or by paging | By searching, or by scrolling |
| The page's end | Always reachable | Always reachable | Never, until the list ends |
| Back and Forward | Exact while the list is cached, 30 minutes; then the first page (§4.5) | Exact: the page is in the URL | Poor: the position depends on what had loaded |
| A keyset cursor | Yes | No: a page number needs `OFFSET`, which slows as it grows, and skips or repeats a row when one is added | Yes |
| A ranked search | Fits: best first, more below | Awkward: "page 3 of best matches" | Fits |
| Keyboard and screen reader | One button; focus moves to the first new row | A row of links; each press redraws the table | Focus can't get past the list |
| Change to today | The two lists that page keep their button | Both change | Both change |

**I recommend A.**

- **Nobody pages to row 6,000.** In a list by name, page 137 of 400 means nothing. People search. So the pager's one real advantage, jumping, isn't used, and "Show more" is enough for the cases where someone reads on: a Team's 502 members, 300 Teams, 176 requests.
- **It's already here.** The master list and the audit log use it, and Back and Forward were built around it (`direction.md` §3, Back and Forward).
- **It feels instant when the next page is fetched ahead** (§4.4), which is what the owner asked for: "a way to fetch, maybe prefetch, users that aren't displayed in the active view yet".
- **Keyset paging stays correct while the list changes.** A member added between two presses never repeats or hides a row.

B is in the mockup's frame 8. C has no frame: it's A without the button.

**The owner's note.** Reaching a Team that starts with "T" in a long list takes many presses. The owner accepts that: people should search, and a tight list leans them towards it.

### 4.2 The parts

Three parts, the same on every list. Two exist.

| Part | What it is | Status |
|---|---|---|
| `ListStatus` | The `role="status"` line above the table. It counts **the list**: "**9,999** members", or "**213** of 9,999 members · “anders”" | Exists, unchanged |
| `Table` | 25 rows at first, or the table's rows at a time | Exists |
| `ListFoot` | Under the table. It says how much is **shown**, and loads more | New |

`ListFoot`, exactly, in three places across the table's width: what's shown at its start, the button in the middle, Rows at a time at its end.

- **More to show:** "Showing **25** of 9,999", then a secondary small button, **Show 25 more**. The button names how many it adds, so the last one reads "Show 8 more".
- **All shown:** "Showing all **502**". No button.
- **A list of 25 or fewer:** no foot at all.
- **Loading**, only when the next page wasn't ready: the button keeps its width, shows the spinner and "Loading…", and sets `aria-busy`, as `Button` does today.
- **Failed:** the rows stay, and an `ErrorAlert` under the foot says why, as `AuditTable` does today.
- 13px `--fg-2`, the number in `--fg` 600. On a phone it's three lines: the count, a full-width button, then Rows at a time, each centred.
- The audit log and Activity have no total (§4.3), so theirs says "Showing **25**, the newest" and **Load 25 older**.

**Rows at a time** (D2)

The default is **25**, on every table. The owner: "I'd like the tighter list because, realistically, I want people leaning into the fuzzy finding in a tighter view." Each table's can be set to 25, 50 or 100.

- **The control** is the last thing in the foot: the label "Rows at a time", 12px `--fg-3`, and a native `select` of 25, 50 and 100, 26px tall, `--surface` with a `--border-strong` border and `--fg-2` text. It's a `select` so it's small, needs no new component, and opens the phone's own picker. Mockup frames 1, 2 and 4.
- **It's there whenever the list has more than 25 rows**, also when all are shown. A list of 40 set to 50 has no button, and still has the way back to 25.
- **Changing it starts the list again, at its top, with that many rows**: one request, with the search and the filters kept. Focus stays on the control, and the foot's status line says "Showing 50 of 9,999". It doesn't try to keep the rows already loaded: 75 loaded rows aren't a whole number of 50s.
- **It's remembered in this browser, for each table**: `localStorage["lookout-rows:<table>"]`, as the theme and the colour scheme are. The table is the kind, not the object: `members`, `team-members`, `teams`, `requests`, `app-registrations`, `audit`, and so on. So every Team's Members tab shares one choice.
- **The default is never stored**: choosing 25 removes the key, as choosing Tidewater does. So a browser that never changes it keeps its storage empty, and the tests that check for that hold (`web/e2e/sign-in.spec.ts:42`, `history.spec.ts:1431`).
- **Reads and writes are in `try`/`catch`.** With storage blocked, the control still works for as long as the page is open, and the next visit is 25.
- **It isn't in the URL, and isn't synced.** It's how one person likes to read, not what they're reading: a link sent to someone else shouldn't change their rows, and Back shouldn't undo it. The rule is `direction.md` §5's, for the theme.
- **Pickers don't have it.** Team search and Member search keep their 8 and 20.
- In code, one hook, `useRowsAtATime(table)`, shaped like `usePalette`.

**What follows the size**

| | 25 | 50 | 100 |
|---|---|---|---|
| The API's `limit` | 25 | 50 | 100 |
| The first page of members | about 7 KB | 14 KB | 28 KB |
| Fetched ahead | the next 25 | the next 50 | the next 100 |
| The button | Show 25 more | Show 50 more | Show 100 more |
| `total` and every count | the same | the same | the same |

- The API takes `limit` from 1 to 100, and 25 when none is given. The web always sends the table's.
- The size is part of the list's cache key, so a list loaded at 25 and the same list at 100 never mix.
- Counts don't depend on it: `total` is of the whole list.
- The budgets of §5.6 are set at 100 rows, the most a press can add.

### 4.3 Counts, and keeping them cheap

- **Every list returns `total`**: how many rows match the filters and the search, before the limit. `ListStatus` shows it. Teams and the master list already do.
- **It's one indexed count for the Organization.** Counting 9,999 members took 1 ms *(measured)*. With a search, the total comes from the same scan that ranks the rows (`count(*) OVER ()`), and is in the times of §2.
- **Tab counts and the sidebar's Requests count come from the server**, never from the length of what was loaded.
- **The audit log keeps no total.** It only grows, a count of 43,000 filtered entries on every page isn't cheap enough to be worth it, and "25 of 43,112 entries" tells nobody anything. Its line stays as it is.
- The master list counts on every page request (`entra/masterlist.go:695`). That's fine at 5,000. If it ever isn't, the first page's total can ride in the cursor. *(inference)*

### 4.4 Fetching ahead

The list always holds one page more than it shows. A page is the table's rows at a time.

1. The first 25 rows draw.
2. When the foot comes within one screen of the window, or takes focus, the next 25 are fetched. Nothing shows for it.
3. **Show 25 more** reveals them at once, moves on, and fetches the page after.

So a press costs a render of 25 rows and no wait. Someone who never scrolls costs the server nothing extra. A page of members is about 7 KB (2.8 MB for 9,999); at 100 rows at a time it's 28 KB.

- If the press beats the fetch, the button shows "Loading…" until it lands.
- A change of search, filter or rows at a time drops the page fetched ahead.
- It doesn't fetch ahead when the browser asks to save data (`navigator.connection.saveData`).
- In code, one hook, `usePagedList`, wraps `useInfiniteQuery`: it holds the pages, how many are shown, and the fetch ahead. Both lists that page today move onto it.

### 4.5 The URL, Back and Forward (D10)

The owner: "I either want to return them exactly to where they were, or just show the initial view." So there are two outcomes and nothing between them.

**What's where**

- **The search is in the URL**, `?q=`, and changes the entry it's on (`useUrlSearchBox`, `useReplaceSearch`). A filter or a toggle too. A copied link opens the first page of that search.
- **A new search starts at the first page** and keeps the window where it is.
- **The rows loaded, the number shown and the scroll position are "how you left it"**: kept in memory with the history entry, never in the URL or in browser storage.

**Exactly as left, for 30 minutes**

Back, or Forward, to a list within 30 minutes of leaving it shows every row that was loaded, and the window where it was. Mockup frame 9.

- **The rows come from the query cache**, so they draw at once, with no request and no skeleton.
- **A paged list stays cached for 30 minutes after its page is left** (`gcTime`), where everything else keeps TanStack Query's 5. Thirty covers opening an app registration, working on it and coming back; an hour or more would hold rows too old to act on.
- **The cost is small.** 1,000 member rows are 0.42 MB of heap, and 5,000 are 1.7 MB *(measured, §2)*. Only the data is kept: the 1,000 table rows aren't, once the page is left. A list is as large as the person made it by pressing, and five lists of 1,000 are about 2 MB.
- **The number of rows shown is kept with the entry** too, by its key, as an expanded row is (`useEntryOpen`). The cache holds one page more than was shown, so without it a return would show one page too many.
- **The scroll position is exact**, on two conditions, both the builder's to keep:
  1. Every cached row is drawn in the first render, before the window is moved. `RouterRoot` already moves it once the page has grown back.
  2. Nothing above the rows changes height afterwards. So what the return adds (below) goes in the status line, which keeps its place, and in a notice that floats, never in a `Callout` pushed in above the table.

**The first page, after that**

Once the cache has let the list go, after a reload, or in a new tab, the list opens at its first page, **at the top of the page**. Today the window stops wherever the short page happens to end (`back-forward.md` §8); that's neither outcome, so it goes. Expanded rows are closed, as they belong to rows that aren't there.

There's no middle: no "the first 200", and no request for N rows at once.

**When the cached rows are old**

An infinite query that goes stale refetches every page it holds, one after another. For 1,000 rows at 25 that's 40 requests on pressing Back. So a paged list never refetches itself. Instead:

1. **Under a minute old:** the rows are shown, and nothing is asked.
2. **Older:** the rows are shown at once, and **one request** checks them: the list's first page, which carries the true `total`. A second fetches the page ahead again, as nobody has seen it. Never more than two.
3. **The count is always the server's.** The status line shows the cached count with how old it is for the moment the check takes, then the fresh one. The foot's "of 9,999" follows it.
4. **The rows' age is always said**, while they're over a minute old: "**9,999** members · loaded 12 min ago", and a text button, **Refresh**. That's the way to notice a change the check can't see.
5. **If the check finds a change**, the total differs or the first page's rows do, a notice says so and stays until it's dismissed: "This list has changed since it loaded." with what's known ("5 members were added."), and **Refresh list**. It's a `Toast` with the info tone, an action and no timer, so it's on screen wherever the window is, 600 rows down included, and it moves nothing. The rows are kept: the person chose their place, and decides when to give it up.
6. **Refresh starts the list again** at its first page, at the top, with focus on the status line.
7. **Show more still works on old rows.** A keyset cursor asks for what follows the last row, which is right whatever changed above it.

What the check can't see: a change that leaves the total and the first page alone, such as a member far down who was renamed, or one added as another was removed. Point 4 is for that. And a row can't mislead for long: its link opens the object's own page, which says if it's gone, and an action on it gets the API's refusal, shown beside it, after which the row is taken out.

The same check runs when a window that's been in the background for over a minute comes back to the front. A paged list doesn't refetch on focus, on reconnecting or on mounting.

**After a change made from the list**

Today a change invalidates the list, which refetches it all. For a paged list:

- **One page loaded:** it's refetched, as today. One request.
- **More than one:** the row is changed, added or taken out in the cache, from the API's answer, and the check of point 2 runs for the count. A new row that belongs further down than what's loaded appears when its place is reached.

### 4.6 On a phone

- The search box is the full width. The toggles wrap under it.
- **No table scrolls sideways.** Under 640px of its own width, a table's lesser columns go under the row's name on a 12px line, as Entra tenants and Key Vault connections do today. It measures its own width, not the window's.
- The foot's line is over a full-width **Show 25 more**, with Rows at a time under it.
- Twenty-five rows of a name and one line are about 1,500px. *(inference)*

### 4.7 Accessibility

- **The count is announced.** `ListStatus` is `role="status"`, so a search's new count is read when it arrives. While a search is out it says "Searching 9,999 members…".
- **Loaded rows are announced, and focus goes to them.** After Show 25 more, focus moves to the name in the first new row, without scrolling: that row is where the button was. A hidden `role="status"` line in the foot says "25 more members shown. Showing 50 of 9,999." Without the move, focus would stay on the button, now 25 rows further down, and a keyboard user would have to go back through them.
- **Rows at a time is a labelled `select`**, so it's named, and works from the keyboard and a phone's picker. Changing it keeps focus on it and announces the new count shown.
- **The notice that a list has changed** is announced once, politely, and its action can be reached with Tab.
- **The button is a `button`**, with `aria-busy` while it loads. Nothing loads on scroll, so the page's end can always be reached.
- **The search box is a `searchbox` in a `search` landmark**, named for what it searches ("Search members"). Its clear button is named "Clear search". The spinner in it is named "Searching".
- **A match is marked with weight as well as fill** (§5.4), so colour isn't the only sign.
- **Reflow:** with no sideways scroll at 320px, these lists meet WCAG 1.4.10 without leaning on the exemption for data tables.

## 5. One search

### 5.1 Where it runs

| | Server | Browser | Both (recommended) |
|---|---|---|---|
| Finds rows that aren't loaded | Yes | No, unless everything is loaded, which is the bug | Yes |
| Feels instant | After a round trip | Yes | Yes: the browser answers first |
| One set of rules | Yes | Yes | Two copies, held together by a shared test |
| Cost at 10,000 | 3 to 47 ms a search *(measured)* | 2.8 MB to load first | The server's |

**I recommend both, with the server in charge.**

1. **The server searches and ranks**, always, for a list that isn't wholly loaded. Its answer is the list.
2. **The browser narrows what's on screen while the server answers.** As a key is pressed, the rows already drawn are filtered by the same rules, in the same frame. The status line says "Searching 9,999 members…". When the answer lands, about 200 ms later, it replaces them. Typing never waits on the network.
3. **A list the browser holds whole is searched in the browser**, with no request: when the first page's `total` is no more than its rows. A Team of 12 never asks the server.
4. **The browser marks the match** in each row (§5.4).

So "does fuzzy search happen on the backend?" Yes. The browser's part is to make it feel as if it didn't.

### 5.2 The matching rules

One set, for every search box, picker and filter.

1. **Fold both sides.** Lower case, accents removed, spaces trimmed and collapsed. "muller" finds "Müller"; "JOSE" finds "José".
2. **Split what's typed into words.** A row matches when **every word is found in one of its searched fields**, anywhere in it. So "ana sch" finds Ana Schmidt, "schmidt ana" does too, and "ana fabrikam" finds the Anas whose address is at fabrikam.example.
3. **Close matches, only when nothing matches.** If no row matches and at least 4 characters were typed, the server returns the 20 rows nearest to it: a typo ("andersn" for Andersson), or letters swapped. The page says so: "Nothing matches “andersn” exactly. These are close." They aren't paged, and the count stays 0.
4. At most 200 characters, as today. A search of only spaces is no search.

**Why close matches aren't mixed in.** A table has a count. If every near miss counted, "an" would match most of the Organization and the count would mean nothing. So the count is of real matches, and near misses appear only when there'd otherwise be an empty table.

**Pickers pad instead.** Team search and Member search show a fixed few, with no count. They list real matches first, and fill what's left of their 8 or 20 with close ones, as Team search does today with "its letters in order". Same matcher, a different amount shown (D5).

### 5.3 Ranking

Real matches are ordered by tier, then by the list's own order (name, then ID). These are Team search's tiers today (`db/queries/teams.sql:17`), with one added.

| Tier | The row's name | "pay" finds |
|---|---|---|
| 0 | is what was typed | Pay |
| 1 | starts with it | **Pay**ments Platform |
| 2 | has a word that starts with it (after a space, `-`, `_`, `.` or `/`) | Mobile **Pay** |
| 3 | contains it elsewhere | Pre**pay**ment |
| 4 | doesn't, but the row matched in another field, or word by word | the member whose address is **pay**roll@… |

Close matches are ordered by how near they are.

A list with a sort the person chose, as the master list has, keeps that sort while searching: the search narrows it and the ranking doesn't apply.

### 5.4 Marking the match

- Each word typed is marked where it was found, once in each field shown: `<mark>`, `--surface-3` fill, the text's own colour at 600, 3px radius.
- No new token. `--fg` on `--surface-3` is above 12:1 in both themes, and the weight carries it where the fill is faint.
- It's not the accent: a row's only accent at rest stays its primary button and its accent Pill (`direction.md` §3, Links).
- Close matches aren't marked, as nothing in them is what was typed.
- The browser marks, with its copy of the folding. Where its folding and the server's disagree on a rare letter, a row can arrive unmarked. It's still the right row (§14).

### 5.5 Typing

- **150 ms** after typing stops, the server is asked. Today it's 300 ms on pages and 250 ms in Team search. Enter, or leaving the box, asks at once.
- **A newer search cancels the one in flight**, so answers can't arrive out of order.
- **From the first character** in a list. Member search stays at 2 characters and 300 ms: non-admins are rate-limited there (`httpapi/membersearchlimit.go:20`), on purpose.
- **IME composition** is left alone until it's confirmed, as `useUrlSearchBox` does today.
- The box keeps what's typed, spaces and all, while the URL follows it.
- Escape clears the box. The ✕ does too, and gives focus back to it.

### 5.6 Budgets

At 10,000 members and 5,000 app registrations, at the 95th percentile.

| Step | Budget | Today |
|---|---|---|
| A key shows in the box, and the rows on screen narrow | The same frame, under 16 ms | 1,057 to 3,910 ms |
| The server's search query | 50 ms | Not a query: 2.8 MB up front |
| Typing stops to results drawn | 300 ms: 150 waiting, 100 for the request, 50 to draw the rows | 300 ms, then up to 2.4 s frozen |
| Show more, fetched ahead, at 100 rows | 100 ms | No such thing |
| Show more, not ready | 400 ms | About 100 ms on the master list |
| A list's first page from the API, at 100 rows | 100 ms and 30 KB | 50 ms and 2.8 MB |
| Rows in the page after the first load | 25 | 10,159 |
| Back to a list of 1,000 rows, within 30 minutes | Drawn in 300 ms, 2 requests at most | Up to 20 requests of 50, or the first page only |

§2's figures sit inside the server's 50 ms with the indexes: the slowest was 40 ms, in a container.

### 5.7 What each list searches

| List | Fields | Placeholder |
|---|---|---|
| Members | Name, email, username | Search members… |
| A Team's Members | Name, email, username | Search this Team's members… |
| Teams | Name | Search Teams… |
| Requests | Who asked, the Team, the app registration | Search requests… |
| App registrations | Name, application (client) ID | Search app registrations… |
| Invitations | Email | Search invitations… |
| Member search (picker) | Name, email, username | as today |
| Team search (picker) | Name | as today |
| App registration search (picker) | Name, application (client) ID | as today |

The audit log has no free-text search, and gets none: its filters name objects, and each already has a picker.

Privacy doesn't move. The Members list and its search stay for Organization admins (ADR-0012). A Team's member search is for those who can see its Members tab today.

### 5.8 What the server needs

**One migration**, `00066_search.sql`:

```sql
CREATE EXTENSION IF NOT EXISTS pg_trgm;
CREATE EXTENSION IF NOT EXISTS unaccent;

-- unaccent() isn't immutable, so it can't be indexed directly. This wrapper names
-- its dictionary, which makes it safe to mark immutable. It's the documented way.
CREATE FUNCTION search_fold(text) RETURNS text
  LANGUAGE sql IMMUTABLE PARALLEL SAFE STRICT
  AS $$ SELECT lower(public.unaccent('public.unaccent', $1)) $$;

ALTER TABLE accounts ADD COLUMN search_text text GENERATED ALWAYS AS
  (search_fold(display_name || ' ' || coalesce(email, '') || ' ' || coalesce(username, ''))) STORED;
CREATE INDEX accounts_search_trgm_idx ON accounts USING gin (search_text gin_trgm_ops);
CREATE INDEX accounts_sort_name_idx ON accounts (search_fold(display_name), id);
```

and the same pair, a `search_text` column and its GIN index, on `teams` (the name) and `app_registrations` (the name and the application ID).

- **A generated column**, so no write path has to remember it, and no backfill script: the migration fills it.
- The migration's two `CREATE EXTENSION IF NOT EXISTS` lines do nothing where the setup's bootstrap has already created them, which is how every setup gets them (below).
- The index serves a search of 3 letters or more, and all typo matching. One or two letters scan the Organization's rows, which §2 shows is fine.

**The extensions, in every setup** (D6, decided)

**The short version: a fresh install needs no extra step. Each setup's bootstrap creates both extensions itself. A person acts only on an install whose bootstrap has already run, and then it's one command.**

**Why the migration can't do it alone.** Both extensions ship with PostgreSQL, in the image Lookout uses, and both are *trusted* on 17.12 (`trusted = true` in `pg_available_extension_versions`, `pg_trgm` 1.6 and `unaccent` 1.1). Trusted means no superuser is needed to create them, but `CREATE` on the database is. `lookout_owner`, the role `lookout migrate` connects as, doesn't have that: every setup grants it `USAGE, CREATE ON SCHEMA public` and nothing on the database (`compose/postgres/init-roles.sh:27`, `charts/lookout/templates/role-setup-job.yaml:61`, `docs/self-hosting.md:332`). On 17.12 with exactly those grants *(measured)*:

```
ERROR:  permission denied to create extension "pg_trgm"
HINT:  Must have CREATE privilege on current database to create this extension.
```

**The owner's choice: the bootstrap creates them, as the database superuser.** `lookout_owner` keeps the grants it has today and gets nothing new. There's no `GRANT CREATE ON DATABASE`, which would also have let it create schemas, for good.

**Who does what**

- **"The database superuser" is a role, not a person.** It's the role each setup's bootstrap already runs as to create `lookout_owner` and `lookout_app`: `POSTGRES_USER` in Compose (`compose.yaml:65`), the administrator of the Helm chart's role-setup Job, the test stack's `lookout`. The bootstrap is a script the repo ships, and it runs by itself.
- **Slice 2 adds two lines to each of those bootstraps**, beside the `CREATE ROLE` lines:

  ```sql
  CREATE EXTENSION IF NOT EXISTS pg_trgm;
  CREATE EXTENSION IF NOT EXISTS unaccent;
  ```

- **Migration `00066` has the same two lines.** Where the bootstrap has run, they find the extensions and do nothing, and the owner role then builds `search_fold`, the columns and the indexes on them *(measured on 17.12)*.
- **So a fresh install of anything this repo ships needs no extra step**, and nobody types a command.

| Setup | What ships in the repo (slice 2) | What a person must do |
|---|---|---|
| Docker Compose, a new volume: a new production install, the local demo, the scale demo, the e2e stacks | `compose/postgres/init-roles.sh` creates both, as `POSTGRES_USER`, when the volume is first made | Nothing |
| **Docker Compose, a volume that exists** | The init script doesn't run again on a volume that exists. `migrate` stops and prints the command | **One command, once, before upgrading** (below) |
| Helm, with `database.roleSetup.enabled` | `role-setup-job.yaml` creates both. It runs before `migrate` on every install and upgrade, so an existing release gets them on its next upgrade | Nothing |
| **Helm, with role setup off**, its default, where the roles were made by hand | `migrate` stops and prints the command | **One command, once**, or turn role setup on for one upgrade |
| **Your own PostgreSQL, set up by hand** from `docs/self-hosting.md` | A new install: the guide's SQL block, "With your own Postgres", gains the two lines, so they're run with the roles | New: nothing more than the guide already asks. **Existing: one command, once** |
| **A managed PostgreSQL**, such as Azure Database for PostgreSQL | The same guide, with a note | **Allow both extensions first** where the service asks for it (on Azure, add `PG_TRGM` and `UNACCENT` to the `azure.extensions` server parameter), **then the one command**, as the service's administrator role |
| Go tests, locally and in CI | `dbtest` creates both wherever it makes a database. `compose.go-test.yaml`'s Postgres is the same image, and the tests connect as its superuser (`mise-tasks/test/go:64`) | Nothing |
| A contributor's own test server, through `LOOKOUT_TEST_DATABASE_URL` | `CONTRIBUTING.md` says the server needs both extensions installed. The official image has them | Nothing with the official image |

**The one command**, for an install whose bootstrap has already run. It's safe to run twice.

With Docker Compose, from the directory with `compose.yaml`:

```sh
docker compose exec -T postgres psql -v ON_ERROR_STOP=1 -U lookout -d lookout \
  -c 'CREATE EXTENSION IF NOT EXISTS pg_trgm; CREATE EXTENSION IF NOT EXISTS unaccent;'
```

With any other PostgreSQL, connected to Lookout's database as a superuser, or as the role that owns the database:

```sql
CREATE EXTENSION IF NOT EXISTS pg_trgm;
CREATE EXTENSION IF NOT EXISTS unaccent;
```

`-U lookout` is Compose's `POSTGRES_USER`; a deployment that changed it uses its own.

**Where that's written**, all in slice 2:

- **`docs/self-hosting.md`**, a new part of "Upgrading": "Upgrading to the search extensions", with who needs it, the command for each case, and the managed-PostgreSQL note. Its "Database roles" SQL gains the two lines for new installs.
- **The release notes** of the release that carries migration `00066`, at the top: existing installs run one command before upgrading, with the command.
- **`lookout migrate`'s own error.** Before migration `00066`, it checks for both extensions. If one is missing and it can't create it, it changes nothing and stops with:

  ```
  The database needs the pg_trgm and unaccent extensions, and lookout_owner may not create them.
  Run this once, as a database superuser, then run migrate again:

    CREATE EXTENSION IF NOT EXISTS pg_trgm; CREATE EXTENSION IF NOT EXISTS unaccent;

  With Docker Compose:
    docker compose exec -T postgres psql -U lookout -d lookout -c 'CREATE EXTENSION IF NOT EXISTS pg_trgm; CREATE EXTENSION IF NOT EXISTS unaccent;'

  On a managed PostgreSQL, allow both extensions first. See docs/self-hosting.md, "Upgrading to the search extensions".
  ```

  Never PostgreSQL's bare "permission denied". `api` and `worker` don't start on a database `migrate` hasn't finished, as today, so nothing runs half-upgraded.

**A test for each bootstrap:** the role-setup SQL of Compose, of Helm and of the guide, run on an empty 17.12, leaves both extensions there, and `migrate` as the owner role then succeeds. On a database set up the old way, `migrate` stops with the message above and changes nothing.

**One Go package**, `internal/search`, that every list uses:

- `Terms(q)`: folds and splits what was typed.
- SQL fragments for the match (`search_text LIKE '%' || term || '%'` a word, escaped), the tier (§5.3), and close matches (`term <% search_text`, ordered by `word_similarity`).
- Every list's query adds the same three things: the match in `WHERE`, the tier first in `ORDER BY`, and `count(*) OVER ()`.

**The cursor** is opaque, as the master list's is. For a plain list it holds (name, ID); for a search, (tier, name, ID). Search results are few enough that the tier is computed for each match.

**One TypeScript module**, `web/src/search.ts`: `fold`, `matches`, `tier` and `highlight`. It's for the rows on screen, a list held whole, and the marks.

**One file holds both copies to the same rules**: `testdata/search-cases.json`, a table of what was typed, a candidate, whether it matches and its tier. A Go test and a Vitest test both run it.

## 6. Page by page

### 6.1 Members (#390)

Mockup frames 1 to 3.

- The page opens with 25 members by name: one request, about 7 KB.
- `ListStatus`: "**9,999** members". The Members tab's count is the server's total.
- One search box, "Search members…", over name, email and username.
- Columns as today: Name over email, Role, Last sign-in, ⋯. Under 640px, Role and Last sign-in go under the name.
- "Nothing matches" is an `EmptyState`: "No member matches “qzx”", "The search looks at names and email addresses.", and Clear search.
- **Invitations** keeps loading whole for now, and moves onto the same parts in the last slice.

### 6.2 A Team's Members tab, and Leave Team (#391)

Mockup frame 5.

**The list**

- 25 members, a search box, and the foot. "**502** members".
- **Team owners come first, then everyone by name.** At 502 members, the 14 people who can act for the Team are otherwise scattered through twenty pages (D7).
- Your own row has an outline Pill, "You", after your name. Searching your name finds it.
- Under 640px the Team role goes under the name, and the row keeps only its ⋯.

**Leave Team, in the header**

The header's one action group, for a Team owner:

`Add a member` · `Leave Team…` · | · `Subscribe` · | · `Delete Team…`

| Action | Variant | Who sees it |
|---|---|---|
| Add a member | Primary | Team owners, Organization admins |
| Leave Team… | Red ghost | Anyone on the Team |
| Subscribe | Ghost, after a divider | Everyone |
| Delete Team… | Red ghost, last, after a divider | Team owners, Organization admins |

- It's the order `direction.md` §3 sets: primary, then the red ghost, a divider, the utilities, and the action that removes the object last, after its own divider.
- **A Team member who isn't an owner** sees `Subscribe` · | · `Leave Team…`. Leaving is then the last action, as the one that removes something of theirs.
- **An Organization admin who isn't on the Team** has no Leave Team….
- **"Leave Team" leaves your own row**, both the red button a member has and the item in an owner's ⋯ menu (`pages/org/TeamPage.tsx:542`). One place for an action. Your row's ⋯ keeps what it has for anyone else: changing the role.
- On a phone the primary is stretched and the rest wrap under it, as the header does today. *As built (#466): the primary is a line of its own. At 390px the rest don't fit one line: Leave Team… and Subscribe share the second, and Delete Team… wraps to the right end of the third, as the action that removes the object, last of several, sits at the right end of its line in every header (direction.md §3, Page header), so it isn't under Leave Team….*

**The dialog**, a `ConfirmDialog` as today, with the subject under the title:

- **Title:** "Leave the Team", then the Team's name.
- **A member:** "You'll stop getting the Payments Platform Team's email, and can't manage its app registrations. To come back, send a Membership request."
- **An owner, with others:** "You'll stop being a Team owner of the Payments Platform Team, and stop getting its email. 13 Team owners remain. To come back, send a Membership request."
- **The only owner:** as today, the dialog asks who takes over, with a Member search over the Team, and Leave Team stays disabled until someone is chosen (`TeamPage.tsx:746`). It adds one sentence: "Or delete the Team instead, with Delete Team…."
- **Buttons:** "Stay on the Team" (the way out says what stays) and "Leave Team", danger-solid.

**Leave Team and Delete Team**

- They're two red ghosts in one group, so they're never neighbours: Subscribe and two dividers are between them, and Delete Team… is always the last.
- They can't be confused in the confirming: Delete asks for the Team's name to be typed, and Leave doesn't.
- The only owner can't simply leave, so the Team is never left ownerless. Their two ways out are both in the header, and the dialog names the other.
- After leaving, the page stays open, as any Organization member may read a Team's page. A toast says "You left the Payments Platform Team." The header becomes a non-member's (Request to join, Subscribe), and focus goes to the page's title, since the button it came from is gone.
- An Organization admin who leaves keeps Add a member and Delete Team…, as an admin.

### 6.3 Teams (#392)

Mockup frame 6.

- 25 Teams, the search box, Your Teams and All Teams, and the foot. Every Team can be reached, by Show 25 more or by searching. The line "Showing 200 of 300 Teams. Search by name to narrow the list." goes.
- The page's search uses the ranking Team search already has, so a Team whose name starts with what was typed comes first.
- **Team owners: two names, then "+12".** The count is a "more here" link (dotted underline) that opens the rest in a popover, named "12 more Team owners of Payments Platform". Every row is one line, whatever the names (D8).
- **Under 640px** the row is the Team's name over one 12px line, "14 Team owners · 502 members · Team owner": the owner's name when there's one, else the count, then the members, then your role when you have one. The table is as wide as the page, and each row is two lines.

### 6.4 Requests (#393)

Mockup frame 7.

- **One endpoint lists both kinds**, merged and ordered by the server (§9). Four capped requests merged in the browser can't page or count; one can.
- **Each tab has its true count**: "To decide **176**", "Yours **1**", "Decided **331**". Decided's tab has none today, and its status line says "200 requests" of about 330. The header Pill, the sidebar's Pill and the Overview's card read the same numbers, so "100+" goes.
- **Each tab pages**, 25 at a time: To decide oldest first, Decided newest first, as today.
- The Kind and Team filters stay as they are, in the URL, and become the server's. The status line counts what they leave: "**80** requests · Claim requests".
- **A search box is new** (D9): who asked, the Team, or the app registration.
- "Your Teams' pending requests", under Yours, pages the same way.
- The line on a Team's Members tab, "25 people are asking to join", gets its number from the server for that Team, not from the first 100 of the Organization.

### 6.5 The audit log and Activity

- **The Actor filter becomes a Member search**, the picker every form uses. It asks the server as you type and loads nobody up front. The filter in the URL, `?actor=`, doesn't change.
- This must ship before the Members endpoint is paged (slice 4 before slice 5), or the filter would list only the first 25 members.
- Their table and "Load older entries" move onto `ListFoot` and fetch ahead. On a phone they stack per #365 (`audit-table-phone.md`); nothing here changes that.

### 6.6 App registrations

- The name filter moves onto the shared rules: accents fold, words match in any order, the match is marked, and a typo gets close matches. It also finds an application (client) ID.
- Its foot gains "Showing 25 of 5,000" and Rows at a time, and the next page is fetched ahead. It opens with 25 rows where it has 50 today; someone who wants 50 sets it once.
- Its columns and phone card are #395's, not this proposal's.

## 7. The rule in `direction.md`

**§3, Page rules**, first paragraph: add "Lists and search" to the list of rules to read.

**§3, a new section "Lists and search", after Tables:**

> ### Lists and search
>
> A list shows 25 rows, however many there are, unless the person has set that table's rows at a time. Three parts report it, the same way everywhere:
>
> - `ListStatus`, above, counts the whole list: what matches the filters and the search, from the server (**9,999** members; **213** of 9,999 members · “anders”). It's never the number of rows loaded. Only the audit log and each Activity, which have no total, count what's loaded.
> - The `Table` holds the rows.
> - `ListFoot`, below, says how many are shown and loads more: "Showing **25** of 9,999" and a secondary small button, **Show 25 more**, which names how many it adds. With none left, "Showing all **502**". A list of 25 or fewer has no foot. Nothing loads on scroll, and there are no numbered pages.
>
> The foot ends with **Rows at a time**, a labelled `select` of 25, 50 and 100, 26px tall, its label 12px `--fg-3`. It sets how many rows the table opens with, how many Show more adds, and the API's `limit`. Changing it starts the list again at its top, with focus kept on it. `useRowsAtATime` keeps the choice for each kind of table in this browser, in `localStorage["lookout-rows:<table>"]`, reads wrapped in `try/catch`; the default, 25, is never stored, and the choice is never in the URL. On a phone the foot is three centred lines: the count, a full-width button, the `select`.
>
> The next page is fetched once the foot is within a screen of the window, so the button shows it at once. Focus then moves to the name in the first new row, and a `role="status"` line says how many were added.
>
> Coming back to a list is all or nothing (Back and Forward). Within 30 minutes of leaving it, every row that was loaded is drawn at once from the cache, and the window is exactly where it was; after that, or after a reload, the list opens at its first page, at the top. A paged list never refetches every page it holds. Rows over a minute old are checked with one request, the first page: the count shown is then the server's, the status line says the rows' age and has Refresh (**9,999** members · loaded 12 min ago), and if the total or the first page has changed, an info `Toast` that stays until dismissed says "This list has changed since it loaded." with **Refresh list**. Nothing is added above the rows after they're drawn, so they don't move. Refresh starts the list again at its top.
>
> No endpoint returns a whole collection that can grow with the Organization: it takes `limit` (25, at most 100) and `cursor`, and returns `total` and `nextCursor`. A count on a tab, a Pill or the sidebar is the server's count, never the length of what was loaded.
>
> A list with more rows than it shows has one `SearchBox`, before its toggles and filters: a `searchbox` named for what it searches ("Search members"), with a clear button. It's the same search everywhere (`internal/search` on the server, `web/src/search.ts` in the browser, held to the same rules by `testdata/search-cases.json`):
>
> - Case and accents are ignored. Every word typed must be in one of the row's searched fields, in any order.
> - The server searches and ranks: the name is what was typed, starts with it, has a word that starts with it, contains it, then rows that match only in another field. A sort the person chose wins over the ranking.
> - While the server answers, the rows on screen narrow at once by the same rules, and the status line says "Searching 9,999 members…". A list the browser holds whole is searched there, with no request.
> - Each word is marked where it matched: `mark`, `--surface-3`, the text's own colour at 600.
> - When nothing matches and 4 or more characters were typed, the 20 closest rows are shown, under an info `Callout` that says so ("Nothing matches “andersn” exactly. These are close."); the count stays 0, and they aren't marked or paged. A picker, which has no count, fills what's left of its few rows with close matches instead.
> - The server is asked 150ms after typing stops, at once on Enter or on leaving the box, and a newer search cancels the one before. The search is in the URL (`?q=`) and changes the entry it's on. A new search starts at the first page.
>
> Under 640px of its own width a table doesn't scroll sideways: its lesser columns go under the row's name on a 12px line, and the foot's button is the full width.

**§5, Theme switch:** its list of what's kept in `localStorage` gains `lookout-rows:<table>`, with the same `try/catch`.

**§3, Tables:** the sentence about `ListStatus` gains: "It counts the whole list, not the rows shown; `ListFoot` says those (Lists and search)."

**§3, Forms and fields:** Member search and Team search each gain: "It matches by the one search's rules (Lists and search)."

**§3, Buttons and action groups**, after the sentence on the action that removes the object: "An action that takes you out of the object, such as `Leave Team…`, is a red ghost in the header's group too, never on your own row of a table: before the utilities where the object's removing action follows them, and last where it doesn't."

**§3, Toasts:** "Used for successes that don't change the page" gains: "and, with the info tone, an action and no timer, to say a list has changed since it loaded (Lists and search)."

**§3, Back and Forward:** "Pages loaded with Show more come back while they're cached, and after that only the first." becomes:

> A list's rows loaded with Show more come back exactly, with the window where it was, for 30 minutes after the list is left: they're drawn from the cache in one render, and the number shown is kept with the entry (`usePagedList`). After that, or after a reload, the list opens at its first page, at the top of the page, with every row closed. There's nothing between the two (Lists and search).

**`docs/design/proposals/back-forward.md`**, so it doesn't contradict this:

- §2.2, the row "Pages loaded with "Load more"", gains: "*Superseded by `lists-at-scale.md` §4.5: kept 30 minutes, with the number of rows shown, and then the first page at the top.*"
- §8, the note that ends "A list's "Show more" pages aren't loaded again, so the window gets only as far as the first page reaches", gains: "*Superseded by `lists-at-scale.md` §4.5: once the cache has gone, the list opens at the top, and `RouterRoot` no longer follows a list that comes back shorter.*"

## 8. Components

| Component | Where | New? |
|---|---|---|
| `SearchBox` | `components/ui/` | New. The input, lens, spinner and clear, on `useUrlSearchBox`. Replaces three hand-built ones |
| `ListFoot` | `components/ui/` | New. The count shown, Show more, Rows at a time |
| `Highlight` | `components/ui/` | New. Text with its marks |
| `usePagedList` | `web/src/` | New. Pages, rows shown, the fetch ahead, focus after loading, the 30-minute cache and the one-request check |
| `useRowsAtATime` | `web/src/` | New. A table's rows at a time, kept in this browser |
| `Toast` | `components/ui/` | Gains an action, and a kind that stays until dismissed |
| `ListStatus`, `Table`, `EmptyState` | `components/ui/` | Unchanged |

Each new component goes in `/dev/components`, in every state, so `components.spec.ts` screenshots it and runs axe on it in each scheme and theme.

## 9. API changes

All are additions, or a default page size where there was none. `openapi.yaml` changes in both copies.

| Endpoint | Change |
|---|---|
| `GET /orgs/{slug}/members` | Adds `q`, `limit` (25; at most 100) and `cursor`. Returns `total` and `nextCursor`, and `closeMatches: true` when the rows are near misses. **It no longer returns everyone**, so slice 4 first moves its two other readers off it |
| `GET /orgs/{slug}/teams/{id}/members` | The same four. Ordered Team owners first, then by name |
| `GET /orgs/{slug}/teams` | Adds `cursor` and `nextCursor`; `limit` falls to 25, at most 100. Ranks whenever `q` is given; `match=fuzzy` is accepted and ignored |
| `GET /orgs/{slug}/requests` | **New.** `tab` (`decide`, `yours`, `teams`, `decided`), `kind`, `teamId`, `q`, `limit`, `cursor`. Returns both kinds in one list, each row saying its kind, with `total` and `nextCursor`. The lists by kind stay, for anything that uses them |
| `GET /orgs/{slug}/requests/counts` | **New.** `{toDecide, yours, teams, decided}`, and with `teamId`, the Team's pending join requests. For the tabs, the header, the sidebar, the Overview and a Team's join line |
| `GET /orgs/{slug}/app-registrations` | `name` matches by the shared rules and also finds an application ID. When `name` is set and no `sort` is, the rows are ranked |
| `GET /orgs/{slug}/member-search` | Matches by the shared rules. Limits unchanged |
| `GET /orgs/{slug}/invitations`, `/notification-deliveries`, a Registered vault's bindings, `/unregistered-vaults` | Last slice: `limit`, `cursor`, `total`, `nextCursor` |

Every paged endpoint takes the same `limit`: 25 when it's left out, 1 to 100. The master list's and the audit log's defaults and maximums change to match.

A bad `cursor` or a `limit` out of range is a 400 that says what's allowed, as the master list's is.

## 10. Slices

One pull request each, in this order.

| # | Slice | Size | Closes |
|---|---|---|---|
| 1 | **The foot, the fetch ahead and Rows at a time**, on the two lists that page today. `ListFoot`, `usePagedList`, `useRowsAtATime`. The master list and `AuditTable` move onto them, and open with 25. `direction.md` gets "Lists and search", less its search half. The API's `limit` becomes 25 by default and 100 at most | M | |
| 1b | **Coming back to a list.** Its own pull request, after 1. The 30-minute cache for paged lists, the rows shown kept with the entry, the exact scroll, the first page at the top once the cache has gone, the one-request check, the age in the status line, the notice that stays, and a change made from a list no longer refetching every page. `direction.md` and `back-forward.md` get §7's wording | M | |
| 2 | **The search's foundation.** Migration `00066`. **Both extensions in every setup** (§5.8): each bootstrap creates them as the database superuser (the Compose init script, the Helm job, the self-hosting SQL, `dbtest`), with the one command for an install that exists in the guide's "Upgrading", the release notes and `migrate`'s error, and the test of each bootstrap. `internal/search`. `web/src/search.ts`. The shared cases file. `SearchBox` and `Highlight`, in the gallery. Nothing a person sees yet, except in the gallery | L | |
| 3 | **Teams.** Cursor paging, ranked search, two owners and "+N", the phone layout. The first list on all of it, and the smallest | M | #392 |
| 4 | **The Actor filter becomes a Member search**, on the audit log and every Activity. Member search moves onto the shared rules | S | |
| 5 | **Members.** The endpoint pages and searches; the page uses it | M | #390 |
| 6 | **A Team's Members tab, and Leave Team in the header.** Paging, search, Team owners first, "You", the dialog's wording | M | #391 |
| 7 | **Requests.** The two new endpoints. Tabs, header, sidebar, Overview and the Team's join line read true counts. Paging by tab. The search box | L | #393 |
| 8 | **App registrations and the last picker** move onto the shared rules: the name filter, the marks, close matches, the application ID. Team search's SQL moves into `internal/search` | M | #394 |
| 9 | **The rest, and the guard.** Invitations, Deliveries, a Registered vault's bindings and Unregistered vaults page. A test fails on a list endpoint with no limit | M | |

- Slices 3 to 7 need 1 and 2. After that 3, 5, 6 and 7 are independent, but **4 must merge before 5**, and **1b before 5 and 6**, whose lists are the ones long enough to need it.
- Slice 2 changes how a deployment is upgraded, so its pull request says so at the top, and it goes to the local demo and through a real upgrade of an existing volume before production.
- Slices 1 to 7 fix every issue but #394's last part. Slices 8 and 9 make it one rule with no exceptions. *As built: one rule with the exceptions the guard names. Slice 9 added the guard and paged four lists; nine still load whole, accepted unpaged on 2 Dec 2026, each for its own reason ("As built: slice 9").*

### As built: slice 1

Slice 1 built §4.2 and §4.4 on the master list (and its Team and Entra tenant views) and on `AuditTable` (the audit log, the platform audit log and every Activity). Where it departs from the text above, or settles what it left open:

- **Two kinds of table so far.** `app-registrations` is the master list and its two views; `audit` is every audit log and Activity, so they share one rows at a time.
- **How many pages were shown is kept with the history entry already**, as `useEntryOpen` keeps open rows. It's part of §4.5, but without it Back would show the page fetched ahead too, or only the first, where today it shows what was shown. Each entry keeps only the last list each table showed there, by its query's key, so a filter turned off again starts at the first page, as does a list whose rows at a time changed meanwhile. The entry is settled only once the router is idle, as mid-navigation the location and the search change a render apart. Meanwhile a list keeps what it shows, until its key changes, while the router leaves it, and a press made meanwhile is recorded for the entry it was settled in, while the key is still the one it showed there. The rest of §4.5 (the 30-minute cache, the check, the scroll to the top) is slice 1b's.
- **The fetch ahead waits out a refetch**, such as on coming back to the window, which would otherwise answer it and fetch nothing; a press made meanwhile asks again once it's done. After Show more, the page after is fetched ahead whether or not the foot is still near, unless the browser asks to save data.
- **"Within one screen"** is an `IntersectionObserver` with a root margin of 100% above and below the window. Focus entering the foot fetches ahead too.
- **Focus after Show more** goes to the first link in the first new row, which on the master list is the name. A row with no link, as on the platform audit log, takes focus itself.
- **While a new rows at a time loads**, the rows already shown, and the foot, stay until the new ones land, so the `select` keeps focus. The button shows "Loading…" meanwhile.
- **The audit log's foot**, with every row shown, says "Showing all **40**", as any other list's.
- **`direction.md`** has the paging half of §7's "Lists and search", but not its paragraph on coming back to a list (slice 1b), nor the one on tables under 640px (each list's own slice). The paragraph on endpoints says the lists that still load whole move on in turn, rather than that none does.
- **The `limit` of the claim and Membership request lists** (100, at most 500) is unchanged: they're Requests' (slice 7).

### As built: slice 1b

Slice 1b built the rest of §4.5 into `usePagedList`, on the same two lists. Where it departs from the text above, or settles what it left open:

- **The 40 requests were real.** A test first showed 40 cached pages, stale, refetched one by one on mounting: 40 requests. They're now two.
- **The structure.** `usePagedList` draws the rows, Show more and the fetch ahead, and is its query's host while it's mounted with that key. The checks are `pagedListChecks.ts`'s, outside React: what's known of each list's rows (`RowsState`), one runner per query (the check in flight, the reason queued behind it, the marks of someone else's change and how many a check has answered, the 30-second deadline, and a count of the person's own changes), and `onCheck`, a pure table of what a check's answer means: stale (the rows were loaded again since), matched (as the rows on screen had them), a new visit's quiet replace, or checked against the last check. `requestCheck` asks for a check, now or behind the one in flight; `stopChecks`, for Refresh and a refetch, and detaching the host, on unmounting or a new key, stop the one in flight and drop the one queued. The watcher of each client's lists answers an invalidation through the list's host.
- **How a paged list stops refetching itself.** Its query has `staleTime: "static"` and a `gcTime` of 30 minutes. TanStack Query then never refetches it on mounting, focus, reconnecting or being invalidated, and still loads one that isn't cached. The hook handles an invalidation itself: showing one page, it refetches, as before; showing more, it checks. So the dozen places that invalidate the app registrations after a change needed no change.
- **The check** asks for the first page and the page fetched ahead each in a query of its own, beside the list's, numbered across every list and removed, by its exact key, once it ends, so a check never takes up another's page, nor ends or gives up another list's check whose key overlaps its own, through the list's `queryFn`, and isn't tried again if it fails: a failed check changes nothing, and the age still shows. The page ahead is put back in the list's cache only while nobody has seen it and nothing follows it, so Show more pressed meanwhile never shows a row twice or skips one. The first page only says whether anything changed. A check never writes over rows loaded since it was asked, and a refetch aborts any check still out.
- **When it checks:** on Back or Forward to rows the list showed in that entry, a minute old or more, or marked out of date; when the window comes back after a minute or more away; after an invalidation, with more than one page shown or held. "Under a minute old, nothing is asked" is true of coming back only.
- **Each check answers the last.** What a check finds, the server's first page and total, is what the next compares with, and it answers the person's own changes and the mark that the rows were out of date (owner's decision, round 2), so one claim doesn't keep the list checking and saying its age on every Back. A list found changed stays so until a check finds it as the rows on screen had it when that check started, or its rows are loaded again. A row an app registration's page loads goes into what the last check found too, as it's the server's row now, and a new visit's check that finds nothing answers the same marks. A check that's triggered while one is out waits behind it, rather than aborting it, so neither's reason is lost and it compares with what that one found. At most one waits; it starts once, when the one before has ended, and Refresh, a new key or a refetch drops it. A check clears the query's mark that it's out of date as it starts, and so does a failed fetch, which TanStack Query marks so and would then tell of no invalidation until a fetch succeeded; each clears only the mark, not the rows or a failed Show more's error, so an invalidation while it's out still queues one behind it, and the person's own changes made meanwhile are kept for that one. A check whose requests haven't answered in 30 seconds is given up, as if they'd failed, so what waits behind it runs.
- **A new visit checks its first page, whatever the rows' age** (owner's decision, round 1 of review). A list that's mounted, or whose key changes, as with a filter, with rows already cached asks for the first page: one request, as a list that isn't paged refetches on mounting. The same first page and total keep every cached page, for the entries that showed more of it. Another replaces them with it, quietly, while only the first page is shown, nothing is being fetched, as a fetch under way would write the old first page back with its own, and the person has made no change of their own since the check was asked, counted change by change, as its first page may not have it yet; once Show more has shown more meanwhile, or while a page is being fetched, the notice says the list has changed instead, as on coming back. A list that stays mounted in a hidden tab while another tab opens an entry isn't visited anew.
- **The notice** says what the totals show, as a net change: "It has 5 more app registrations now." ("5 were added" could be wrong, as 7 added and 2 removed also makes 5.) A list with no total, such as the audit log, says only that it has changed. Leaving the list takes the notice away, as it's about that list. It's worded by the check that found a change. A later check that only answers the person's own changes, as after a claim, neither rewords it nor brings it back once dismissed; one that finds another change since words it afresh and shows it again, so the count it gives is never older than the list's. A check that the person's own action on the page started, such as a toggle that marks an Activity out of date, never brings back a notice they dismissed, whatever it finds: it updates the count quietly. Every invalidation counts as the person's own, unless whatever made it calls `markChangedElsewhere` first, as rotation news does when a rotation ends, which may have been scheduled: the next check that answers uses up that mark, whatever started it, while a check that fails, is given up or doesn't run leaves it for the next, and may bring the notice back, also on coming back to a list that was left when the mark was made. And a check that finds the first page and the total as the rows on screen have them takes the notice away, as there's nothing left to say.
- **A change made from a list** is the master list's Claim and Release, whose answers carry the app registration, and they're the person's own changes. An app registration's own page puts the app registration in place too, once it has loaded it afresh, so a change made there, such as an exemption, is in the list Back returns to; that row is the server's, not the person's change. `patchPagedLists` finds the row by ID, compares only it, and writes only the lists whose row differs, keeping when they loaded. A check counts the person's own changes quietly, as far as they could have moved the list: a total moved by no more than how many there were, and a first page whose other rows are as they were, longer or shorter by no more than those rows it has. After an invalidation, a list showing one page and holding at most one more is refetched; any other is checked, so one page shown over 40 cached never asks 40 times.
- **The age** is when the first page loaded, kept apart from the query's `dataUpdatedAt`, which Show more and the fetch ahead move. It's said once the rows are a minute old, or whenever they're marked out of date, at any age. It's outside the status line's live region, so a screen reader hears the count change, not a new age each minute, and its clock is `ListStatus`'s, so only the line is drawn again as it moves. Between one and two minutes it says seconds ("loaded 75 s ago"), as the app's other ages do.
- **At the top once the cache has gone:** `RouterRoot`'s scroll memory moved to `scrollMemory.ts`, which has `openAtTop`. A list that comes back on Back or Forward and can't draw every row it showed asks for the top as it mounts, so the window isn't put where it was even for a frame, and closes its page's open rows in that entry. A filter, which changes the entry it's on, never does. Pages that aren't paged lists still follow the page as it grows: `history.spec.ts` checks that on the Teams list now, until slice 3 pages it.
- **The axe check** of toasts now presses only their Dismiss, not an action such as Refresh list.
- **Known, and accepted:** a new visit's quiet replace can still lose to a fetch ahead that starts after its check was asked and lands after it, which then says the list has changed instead.
- **Known, and accepted:** a check that finds the first page and the total as the rows on screen have them takes the notice away, though a page past the first may still differ; the age line says how old those rows are.
- **Known, and accepted:** a rotation the person started with Rotate now counts as someone else's change too, as rotation news can't tell it from a scheduled one, so its check may bring a dismissed notice back.
- **Known, and accepted:** a runner has one host; two lists on screen with the same query would share it, which no page does today.
- **Known, and accepted:** a check's queries are under the list's own key, so an invalidation of the list reaches them too; it does nothing to them, as they're never active.

### As built: slice 2

Slice 2 built §5.8's migration and extensions, `internal/search`, `web/src/search.ts`, the shared cases, and `SearchBox` and `Highlight`, which no list uses yet. Where it departs from the text above, or settles what it left open:

- **The migration is `00069_search.sql`**, as `00066` to `00068` were taken.
- **`search_fold` trims and collapses spaces too**, as §5.2's first rule asks and the SQL in §5.8 didn't. Its spaces are JavaScript's `\s`, named one by one, the no-break spaces and U+FEFF among them, as PostgreSQL's `\s` follows the locale and leaves those out; Go's `search.Parse` splits words on the same. Every name in it is qualified, and its body is SQL-standard (`BEGIN ATOMIC`), so PostgreSQL records that it uses `unaccent`, and refuses to drop the extension from under it.
- **The stored columns keep the folding they were written with.** If a PostgreSQL upgrade ever changes `unaccent`'s rules, a `REINDEX` doesn't change them: each row folds anew only when it's written again, as with `UPDATE accounts SET display_name = display_name`. None has needed it. The generated columns are a member's name, email and username; a Team's name; an app registration's name and application (client) ID. Going down leaves the extensions, which the owner role didn't create and may not drop.
- **The extensions are in schema `public`**, where `search_fold` names `unaccent`: every bootstrap, and the one command, say `SCHEMA public`. An extension a database administrator put in another schema stops `migrate` too, with `ALTER EXTENSION … SET SCHEMA public` to run, where it would otherwise apply the migrations before `00069` and then fail with "function public.unaccent does not exist".
- **`migrate` checks on every run**, before it applies anything, not only before `00069`, so a database that has lost an extension stops too. It tries to create what's missing in a transaction it always rolls back: a role that may, such as a superuser, goes on, and `00069` creates them. The message is §5.8's, naming the role `migrate` connects as rather than `lookout_owner`, with a last line of what's missing and what PostgreSQL said, as a managed server's refusal differs from "permission denied". `lookout migrate` prints it as plain lines on standard error as well as in its JSON log, which writes line breaks as `\n`.
- **One Compose command everywhere**, the message's and the guide's alike, without `-v ON_ERROR_STOP=1`, which changes nothing with `-c`, and with `SCHEMA public`.
- **With Compose, Lookout is down while `migrate` is stopped**: `up -d` recreates `api` and `worker`, which wait for `migrate` to succeed. With Helm the old release keeps running, as the hook fails before anything rolls out. The guide says so, and to run the command first. Turning Helm's role setup on for one upgrade sets both roles' passwords again, so the guide says its Secrets must hold the current ones.
- **Release notes.** The repository keeps none in files: releases are tags. The upgrade note is at the top of the guide's "Upgrading", pointing to its new "Upgrading to the search extensions", and the pull request's description carries it for the release.
- **`dbtest`** creates both extensions as the test server's administrator wherever it makes a database; copies of the template have them already. `NewBare` makes a database with no roles or extensions, for the bootstrap tests.
- **The bootstrap tests** take each bootstrap's SQL from its file, Compose's script, the Helm Job and the guide, and run it on an empty database with a little of psql (its variables, `\gexec` and `\password`). The e2e stacks' new volumes run Compose's script for real.
- **`Terms` splits; it doesn't fold.** What was typed is folded by `search_fold` in the same query as the rows, so both sides are folded by one function, and only then escaped for `LIKE`, by `search_like_escape`, as `unaccent` turns some letters into `LIKE`'s wildcards and escape: the fullwidth ％ and ＿ into % and _, ＼ into \\. The fragments take `pgx.NamedArgs`, as the master list's query does: `Match`, a `LIKE` for each word, which the trigram index serves; `Tier`, which compares the whole of what was typed with the name; `CloseMatch`, `<%` and `word_similarity`.
- **The close-match threshold is 0.6 for now, pinned** (§14, owner's decision). It's one constant, `search.CloseMatchThreshold`, and `search.PinCloseMatchThreshold` sets `pg_trgm.word_similarity_threshold` to it for the close-match query's transaction, as `SET LOCAL` does, so a server's, database's or role's own setting can't change which rows are close; `<%` still uses the trigram index. **It will be chosen on the demo, with real names, between 0.5 and 0.6.** At 0.6 a missing letter is found ("andersn"), and so are two letters swapped near a word's end ("williasm"), but not two swapped mid-way through a short word: "schmdit" is 0.5 from "Ana Schmidt", "schimdt" 0.375. So §5.2's "or letters swapped" holds only if 0.5 wins.
- **The cases file is `server/internal/search/testdata/search-cases.json`**, beside the Go tests, as the rotation policy's shared vectors are. It has a list of folds too, which `search_fold` and the browser's `fold` must agree on.
- **The browser's fold** goes a character at a time: lower case; the marks kept on the few Cyrillic letters that `unaccent` keeps, such as й; otherwise the marks removed after decomposing it; then a table of the letters and punctuation that `unaccent` folds and decomposition doesn't (ß, æ, ø, ł, đ, þ, the digraphs ǆ, ǉ and ǌ, ’, –, ﬁ, the fullwidth ％, ＿ and ＼, and so on). Of 1,431 characters tried against PostgreSQL 17.12 (Latin, Greek, Cyrillic, punctuation, ligatures), 165 still fold differently: phonetic letters, rare ones of Latin Extended-B, and symbols such as © and ½.
- **200 characters are code points** on both sides: the server counts runes, and `SearchBox` cuts what it searches for to 200 code points, never inside a surrogate pair. The input's own `maxLength` counts UTF-16 units, so it holds fewer emoji than that, never more.
- **`highlight`** leaves text unmarked when folding changes any of its characters' length, such as ß, Æ, or an accent typed as a separate mark.
- **IME composition** follows #374, not §11's "asks nothing until confirmed": what's typed while an input method composes is searched for, as keyboards that suggest words, such as Android's, compose every word. The URL never rewrites the box mid-composition, and the Enter and Escape that confirm or cancel it are the input method's.
- **`SearchBox`'s spinner takes the ✕'s place** while a search is out, as in the mockup.
- **Known, for the first slice that puts a `SearchBox` in a `Dialog`:** `Dialog` leaves Escape to a combobox that has text, but doesn't know `SearchBox`, so Escape in one with text would close the dialog rather than empty the box. That slice extends `escapeIsForCombobox` to a `searchbox` with text. No slice so far does.

### As built: slice 3

Slice 3 built §6.3 on the Teams list, the first list on all of it, and did #432, the review's follow-ups to slice 2. Where it departs from the text above, or settles what it left open:

- **The query is hand-built** (`tenancy/teamlist.go`), as the master list's is, since the search's fragments are SQL; the sqlc query is gone. A Team's `search_text` is its name folded, so it's `Tier`'s folded name too, and nothing is folded per row. By name, the keyset is (lower(name), ID), which the unique index on (Organization, lower(name)) serves; with a search, (tier, lower(name), ID). The total, the page, its owners and your requests are read in one read-only `REPEATABLE READ` transaction, so they agree. Each page counts its members for its own rows only.
- **The cursor names its list**: a hash of the search, `match` and `mine`, with the last row's tier, folded name and ID, so a cursor from another search or toggle is a 400 `invalid_cursor`. It's base64 JSON, as the master list's is, not signed: one edited so it still parses is only another place in the same list. Its name must be UTF-8 with no NUL, of 1,000 bytes at most, or it's a 400 too, where a NUL was a 500 from PostgreSQL; the master list's cursor checks the same.
- **`q` takes 200 characters**, the one search's limit, where it took 100.
- **`match=fuzzy` isn't ignored yet** (§9): Team search keeps its letters in order, now after the shared tiers as a sixth, and never gets close matches, until slice 8 moves it onto them. Its words match by the shared rules, accents folded; the letters in order are lower-cased only, as before.
- **The pickers read pages.** `limit` is at most 100, so the two that read a Team owner's own Teams at once, Claim and Request's first Team and Team search for a Team owner, read pages of 100, up to the 500 they read before. Team search for an Organization admin asks for 8 more than the Teams it leaves out, such as those already chosen, and so reads past 100 the same way, up to 500.
- **Close matches at the pinned 0.6:** "paymens" (a letter missing) is close to "Payments Platform", "paymnts" (two) isn't, at 0.55. They keep the toggle: Your Teams' close matches are of your Teams.
- **Teams always asks the server, also when it holds the whole list**, where §5.1 has a list the browser holds whole searched in the browser. The browser has no close matches, which are `pg_trgm`'s, so a list of 25 Teams or fewer would answer a typo with nothing where one of 26 shows the closest; and the narrowing below already answers at once. It's one request of a few rows. The rule can come back with a list long enough by nature to want it, such as a Team's members.
- **Narrowing while the server answers** uses the rows last drawn, while what's typed differs from the URL's search or its answer is out. Switching the toggle, or clearing the search, doesn't narrow: they're not a search, and the list they load is usually cached. The foot waits for the answer. `ListStatus` gained `searching`, which says "Searching 300 Teams…", or "Searching Teams…" until the whole list is counted, and leaves out the qualifiers and the age; it's in the gallery under the search box.
- **Counts alone: `countOnly`.** The whole list's count, for "of 300" and "Searching 300 Teams…", made only while there's a search, and each toggle's count, with the search, ask `GET /teams?countOnly=true`, which returns `total` with no Teams, no owners, no close matches and no next page. It still checks `limit` and `cursor`, then ignores them.
- **The master list's cursor** is refused, as a 400, with a client secret count outside an `integer`'s range, which PostgreSQL failed on with a 500. The Teams cursor's only number sent to PostgreSQL, its tier, is bounded to 0–5.
- **Under 640px**, measured by `useWidth`, the table is the Team and its actions; Request to join keeps its column. The owners aren't links, as before. "+N" is `PopoverButton`, as Write access's is; its name and its popover's are both "12 more Team owners of Payments Platform".
- **A change made from the list:** Request to join and Cancel request put the row in place from the API's answer (`patchListedTeam`) before the list's invalidation, which is §4.5's, and which the end-to-end test found: a paged list's invalidation doesn't wait for a refetch, so the dialog closed before the row had Cancel request, and focus was lost. When either is refused, as for a request made or decided in another tab, the Team is loaded again and put in place, as with more than one page shown the invalidation checks only the first. A Team's own page puts the Team in place as it loads it afresh, as an app registration's does, so Back shows its member count as it is.
- **The empty states' words:** "No Team matches “qzx”", then "The search looks at Team names.", or on Your Teams, "The search looks at the names of your Teams.", and **Clear search**, which gives focus back to the box, as the ✕ does, and is named the same; the Members page's does too now. On Your Teams, **Search all Teams** (secondary) beside it keeps the search and switches to All Teams, with focus on that toggle (owner's decision, round 1); only when All Teams has a match for the search, or might have close matches, which its count doesn't count (4 characters or more), or couldn't be counted, as otherwise it leads to another empty list (rounds 2 and 3). The actions show once that's known, so Clear search doesn't move.
- **`history.spec.ts`'s three tests of a page that follows its height** on Back moved from the Teams list to Members, which loads whole until slice 5, when they move again.
- **Bulk actions** (slice 7 of `bulk-actions.md`, §8.14) add selection to the Teams list: a selection of all that match is the list's own query (`tenancy.TeamsMatchingSQL`, from `buildTeamList`), and close matches are never selected.
- **The plans, at 10,000 Teams** in an Organization and as many in another: the first and a later page by name use `teams_organization_lower_name_key`; the count by name uses an index of the Organization's; a search of 3 letters or more, its count, a later page of it and close matches use `teams_search_trgm_idx`. Your Teams, for someone on 50, reads their memberships by `team_members_organization_account_idx`, its count by that or the primary key. The test checks that each plan names the index it expects and has no sequential scan of `teams` or `team_members`; it doesn't check what else a plan reads beside the index.
- **#432:** the folded term is a scalar subquery, computed once a query; a query that folds to nothing is tier 4 on the server too, with shared cases; `CloseMatch` takes the transaction and pins the threshold itself; the pin test reads the threshold back on the same connection; the self-hosting guide says Compose sets `POSTGRES_USER` and `POSTGRES_DB` in `compose.yaml`, and what `00069` locks.

### As built: slice 4

Slice 4 made the Actor filter of the audit log and each Activity a Member search, and moved Member search onto the one search. Where it departs from the text above, or settles what it left open:

- **Member search stays a picker's endpoint.** `GET /member-search` takes `limit`, 1 to 20 and 20 by default, as before, and has no cursor or total (§9: "Limits unchanged"). The rate limit for members who aren't admins is unchanged.
- **Its answer gains `closeMatches`**, an array beside `accounts`, rather than the Teams list's boolean, as a picker lists both at once: the matches first, then the members nearest to what was typed, nearest first, filling what's left of the limit, once 4 characters or more were typed (§5.2, "Pickers pad instead"). A match is never also a close match. Both are read in one read-only `REPEATABLE READ` transaction.
- **`q` takes 200 characters**, the one search's limit, where it took 100. Its 2 at the least count the words with one space between them, as `search.Query.Text` has them.
- **The ranking** is §5.3's on the display name, then the folded display name, then the ID. An Account's `search_text` is its name, email and username together, so **migration `00070`** adds `search_name`, the display name alone, folded by `search_fold`, a generated column the tier reads. Folding each match's name in the query took half the time of a search for one or two letters, which can match every member: "e a" in 10,000 members, 38 ms, is 17 ms with the column.
- **Short words read the Organization's members first.** The trigram index can't narrow a word of one or two letters, so for such a search it returned every Account in the deployment: "e a" in an Organization of 20 read 40,000 rows. When no word has 3 characters (`search.Query.Narrows`), the query reads the Organization's memberships, then each one's Account by its key, through a lateral subquery whose `OFFSET 0` keeps the planner from joining it any other way. A search with a word of 3 or more still uses the index, which may read other Organizations' matching Accounts, as the Teams list does.
- **The filter is under More filters**, as the Team and app registration searches are, since a Member search is a labelled field and not a chip. Picking empties the box and puts a chip, "By Dana Invitee". More filters opens by itself when a link sets the actor.
- **The chip names the actor by ID** (`GET /members/{accountId}`), so a link or a reload names the right person whatever a search would find. That's for Organization admins, as the Actor filter is. Someone just picked is named from the pick, with no request. Only a 404 says "an Account no longer here"; any other failure, and a reader who may not read members, as on a member's Activity link, say "a member", as whether that Account is still here can't be told.
- **Lookout itself**, the filter's `system`, is found by its name, "Lookout (system)", by the browser's copy of the rules, and listed first while it matches. A link to it asks for no member.
- **The marks and the narrowing.** Each result marks the words typed in its name and its email or username; close matches aren't marked. While the server answers newer text, the results listed narrow to it by `matches`, so one that no longer matches never stays to be picked by Enter.
- **The marks' colour.** `--fg-3` on `--surface-3` is checked only as non-text (3:1), and axe found the email line's marks under 4.5:1, so a mark there has `--fg-2`'s text, and a mark in a name has `--fg`'s, as a picked row's `--accent-soft-fg` isn't checked on `--surface-3`. `Highlight` is unchanged: its parent sets the colour. `direction.md` says so.
- **The status line** counts close matches apart: "2 members match, and 3 more are close."; with only close matches, "Nothing matches “andersn” exactly. These are close.", as a list's `Callout` says. Lookout isn't a member, so it's listed but not counted: "sys" says "No members match “sys”."
- **Unchanged:** the Activity's Actor filter is offered to Organization admins only, as before, though anyone may search members; the search waits 300 ms and asks from 2 characters (§5.5).
- **The plans, at 10,000 members** in each of two Organizations, and 20 in a third: a search of 3 letters, one of two words, and close matches read accounts by `accounts_search_trgm_idx`, and none reads every Account; "an" and "e a" read no more Accounts than the Organization has members, counted with `EXPLAIN ANALYZE`, in the large Organization and in the one of 20. Close matches read the Organization's memberships by a sequential scan of `organization_members`, half of whose rows are the Organization's there; the test doesn't forbid that.
- **Timings**, best of 7 in a container on a Mac, 20,000 members in two Organizations: "an" 14 ms, "e a" 17 ms, "ana" 3.5 ms, "anders" 2.3 ms, close matches for "andersn" 7.4 ms; in an Organization of 20, "an" 1.7 ms and "e a" 1.8 ms.

### As built: slice 5

Slice 5 built §6.1 on the Members page: `GET /members` pages and searches, and the page uses it. Where it departs from the text above, or settles what it left open:

- **The query is hand-built** (`tenancy/memberlist.go`), as the Teams list's is. By name, the keyset is (`search_name`, ID): an Account's display name folded, the column migration `00070` added for the ranking, so a page and its cursor fold nothing per row. With a search, (tier, `search_name`, ID), the tier read from `search_name` as Member search reads it. No migration: `accounts_sort_name_idx`, on `search_fold(display_name)`, isn't used, as the list reads the Organization's members first (below).
- **The list reads the Organization's members first**, also with no search: its memberships, then each one's Account by its key, through the lateral subquery slice 4 made for short words. An index on the name would walk every Account in name order, which in an Organization of 20 among 20,000 Accounts reads them all. So a page of 10,000 members sorts its 10,000, never another Organization's, and the count of the whole list reads the memberships alone. A search with a word of 3 letters or more uses the trigram index, as Member search does, and the index narrows by the term, not by the Organization: such a search may read other Organizations' matching Accounts, as slice 4's notes accepted. The planner can't see the folded term, which is in a subquery, and expects about 100 matches, so a broad search such as "contoso", in every address, reads every Account in the deployment that has it: 20,020 in the plan test, of which it lists and counts only the Organization's.
- **The plans, at 10,000 members** in each of two Organizations and 20 in a third, counted with `EXPLAIN ANALYZE`: by name, or with a search whose words are all under 3 letters, no page or count reads more Accounts than the Organization has members, and the count by name reads none; in the Organization of 20, no more than 20 memberships either. Where the Organization is half the memberships, as in the test, the planner scans them all, which the test allows, as slice 4's does. A search of 3 letters or more, its count, a later page and close matches use `accounts_search_trgm_idx`, and may read other Organizations' matching Accounts (above); for the broad "contoso" the test checks only that it uses the index and lists and counts the Organization's own.
- **The cursor is the Teams list's**, renamed `listCursor`: a hash of the list and the search, then the last row's tier, folded name and ID. One from the Teams list, from another search, or edited, is a 400 `invalid_cursor`. A member's name may hold 4,096 bytes, where a Team's holds 1,000, as Entra's display names reach 256 characters and folding can lengthen them; the API takes a cursor of 8,192 characters for it.
- **Who may see it is unchanged**: Organization admins only (ADR-0012). A member who isn't one gets the 403 before anything else is looked at, so a bad cursor or search tells them nothing.
- **`countOnly`**, as on the Teams list, counts the whole directory for "of 9,999", "Searching 9,999 members…" and the Members tab's count, only while there's a search. Without one, the tab's count is the list's own total, so the page opens with one request.
- **The empty state says what the search looks at**: "The search looks at names, email addresses and usernames.", where §6.1 has "names and email addresses", as a username is searched too and may differ from the address.
- **Under 640px**, the role and last sign-in go under the email, on one line: "Member · Last sign-in 14 Nov 2026", the date alone, as the member's page has the time. The row then keeps only its ⋯, as the mockup has it, which gains **Make Organization admin…** or **Make member…** before Remove: beside the name, the text button left the name no room at 390px. Above 640px the button is as it was.
- **A change made from the list:** a role change puts the row in place from the API's answer (`patchListedMember`) before the list's invalidation, as Request to join does on Teams, so the button that had focus already says the opposite. **Remove** takes the row out at once (`removeFromPagedLists`, new beside `patchPagedLists`), however many pages are shown. A check then counts it as the person's own: what the last check found keeps the row, or, before any check, the first page as it was, so the server's first page without it, and the total one less, are quiet. A member's own page puts the member in place as it loads them afresh, as a Team's page does.
- **`history.spec.ts`'s three tests of a page that follows its height** on Back moved again, to a Team's Members tab, which loads whole until slice 6.
- **Bulk actions** (slice 8 of `bulk-actions.md`, §8.13) add selection to the directory, Remove from the Organization, and a selection of all that match is the directory's own query (`tenancy.MembersMatchingSQL`).
- **e2e can't make 60 members**: the fake sign-in has a few people, and nothing seeds Accounts. So `lists.spec.ts` searches the real members, by the server, and pages, fetches ahead and comes back on Back over a list its route pads to 60. Paging on the server is `TestListMembersPages`'.

### As built: slice 6

Slice 6 built §6.2: a Team's Members tab is a paged list, and Leave Team… is in the header. Where it departs from the text above, or settles what it left open:

- **The query is hand-built** (`tenancy/teammemberlist.go`), as the member directory's is. Team owners first, then by name (D7): the keyset is (role rank, `search_name`, ID), the role rank 0 for a Team owner and 1 for a Team member. With a search, (tier, role rank, `search_name`, ID), so within each tier Team owners come first, as §5.3 has a search keep the list's own order. Close matches are nearest first, as elsewhere. No migration.
- **It always reads the Team's memberships first**, by the primary key on (Team, Account), then each one's Account by its key, through the lateral subquery slice 4 made, with a search or without, and for close matches. It never uses the trigram index: a Team is at most its Organization, and the index narrows by the term, not by the Team, so it would read every Organization's matching Accounts. A search, and close matches, compare the Team's rows one by one. The plan test, a Team of 5,000 and one of 20 in Organizations of 10,000, counts with `EXPLAIN ANALYZE` that no page, count, search or close match reads more Accounts than the Team has members, or any of the Organization's memberships, and, in the Team of 20, no more than 20 Team memberships; the count by name reads no Account.
- **The cursor is `listCursor`**, which gains `r`, the role rank, left out when it's 0. Its list is a hash of the Team's ID and the search, so another Team's cursor, or one from another search, is a 400 `invalid_cursor`, as is a role rank other than 0 or 1. The member directory and the Teams list, which have no role rank, refuse one.
- **Who may see it is unchanged**: the Team's own members and Organization admins. A Team that isn't the Organization's is a 404 `team_not_found`, and anyone else in the Organization gets the 403 `team_member_required`, before the search, limit or cursor is looked at, so a bad one tells them nothing. Last sign-ins are still for Organization admins only.
- **`countOnly`**, as on the member directory, counts the whole Team for "of 502", "Searching 502 members…" and the tab's count, only while there's a search. Without one, the tab's count is the list's own total, so the tab opens with one request. A non-member's tab still counts the Team's `memberCount`.
- **The search is in the URL with the Members tab only**, as `?q=`, which `validateTeamSearch` keeps with no tab or `tab=members`, trimmed and cut to 200 characters. Its box is "Search this Team’s members", with "Search this Team’s members…" as its placeholder (§5.7). Rows at a time is `team-members`, one choice for every Team.
- **Names stay text, not links**, as before: a member's page is for Organization admins. So Show 25 more focuses the first new row itself, as the platform audit log's does. Your row has the outline Pill "You" after your name.
- **Under 640px**, the Team role goes under the email, with an Organization admin's last sign-in, the date alone, as on the member directory: "Team member · Last sign-in 14 Nov 2026". The row keeps only its ⋯, which gains **Make Team owner…** or **Make Team member…** before Remove. Someone who can't manage the Team has no actions on any row now that Leave Team is off theirs, so their table has no actions column. Beside the rail the table is narrow: at a 1280px window it's 644px, just over the line, so it has its columns, where it used to scroll sideways; with a scrollbar that takes room, as on Windows, it's under, and with the rail beside it at 1024px, well under.
- **The header**, by role: a Team owner, or an Organization admin on the Team, has `Add a member` · `Leave Team…` · | · `Subscribe` · | · `Delete Team…`; a Team member who isn't one, `Subscribe` · | · `Leave Team…`; an Organization admin who isn't on it, no Leave Team…. Your own row's ⋯ keeps only the role change; without it, your row has no ⋯.
- **The dialog is the Team page's own**, the one Remove and the role changes use, not a `ConfirmDialog`: like today's Leave, it stays open while its request is out, shows a failure inside, and asks again for who takes over if the server says you've become the only Team owner meanwhile. It has §6.2's title, subject, words and buttons. Two cases §6.2 doesn't word: an Organization admin, who still manages the Team, is told "As an Organization admin, you can still manage it, and add yourself back." in place of "To come back, send a Membership request.", and as a Team member isn't told they can't manage its app registrations; the only Team owner isn't told how many remain. The only owner's warning is today's, with "Or delete the Team instead, with Delete Team…." after it.
- **After leaving**, the toast says "You left the Payments Platform Team.", and who took over, when someone did. Focus goes to the page's title once Leave Team… has gone; an Organization admin who leaves keeps the page's other actions, and as the Team still lists them until it's loaded again, focus goes back to Leave Team… while it's there.
- **A change made from the list**: a role change puts the row in place from the API's answer (`patchListedTeamMember`), and Remove and leaving take it out at once (`removeListedTeamMember`), however many pages are shown, as on the member directory. A Team owner made is put in place where their row is; the list's own check, or loading it again, moves them up among the Team owners.
- **Add a member** offers nobody among the rows loaded. Someone on the Team whose row isn't loaded can still be picked, and the API refuses them, saying they're already on it (`already_team_member`).
- **`history.spec.ts`'s three tests of a page that follows its height** on Back moved again, to the Members page's Invitations tab, which loads whole until slice 9.
- **Known, and accepted:** a demotion of the only Team owner that names who takes over changes that person's row too, which isn't put in place; with more than one page shown, the check that follows may count it as someone else's change, and say the list has changed.

### As built: slice 7

Slice 7 built §6.4: Requests lists both kinds in one paged list a tab at a time, with true counts everywhere they show, and a search box. Where it departs from the text above, or settles what it left open:

- **The query is hand-built** (`tenancy/requestlist.go`): one `UNION ALL` of the claim requests and the Membership requests, each branch reading its Organization's own pending or decided requests by the partial indexes on (Organization, time) that migrations `00013` and `00027` made for the Requests view, then each one's requester, decider and app registration by key. No migration. The total, the page and the reader's Teams are read in one read-only `REPEATABLE READ` transaction, so they agree.
- **Who sees which is the lists by kind's, exactly.** The tabs are the partition the view made in the browser before it paged: To decide, the pending requests the reader may decide; Yours, the pending ones they submitted; their Teams' others, the pending ones they see and may neither decide nor cancel; Decided, the rest they see. An Organization admin sees and decides every request. Anyone else sees the claim requests of the Teams they're on, and decides none; sees and decides the Membership requests to join the Teams they're a Team owner of; and sees their own. Each row is answered as the list of its kind answers it, `canDecide` and `canCancel` included, by the same code. `TestRequestsAreTheListsByKind` holds every tab, for an Organization admin, two Team owners, a Team member and a member on no Team, unfiltered and filtered by kind and by Team, to what the lists by kind give them, row for row, with each count, and to a table of who sees what in numbers, so the two can't agree and both be wrong. A member of another Organization gets the 404 `organization_not_found`, whatever is asked; `TestOrganizationIsolation` gains both endpoints.
- **`tab=teams`** is the fourth tab of §9: Your Teams' pending requests, under Yours, is a list of its own, with its own foot. It's never a Membership request, as those a reader sees on a Team they own are theirs to decide.
- **The order.** To decide, Yours and Your Teams' are oldest submitted first; Decided is newest decision first. A tie is broken by kind, claim requests first (last on Decided), then by ID, so on Decided by ID descending, where the list by kind ascended.
- **A search narrows the tab's order rather than ranking it** (§5.3). A request has three names, who asked, the Team and the app registration, and no one of them is its name; and a queue's order is what it's for, as a sort the person chose is. It looks at the requester's display name (an Account's `search_name`), the Team's name as the request has it (`team_name`, folded row by row, as it keeps the name it was submitted with, which is the one the row shows), and the app registration's name and application (client) ID (its `search_text`), as one text, so every word must be in one of them. The trigram indexes aren't used: the query reads the Organization's requests of the tab's status, and compares them. Close matches are of the same text, nearest first, among the tab's requests.
- **The cursor is its own**, `requestCursor`, not `listCursor`, which has no time: a hash of the tab, kind, Team and search, then the last row's time, kind and ID. One from another tab, filter, search or list is a 400 `invalid_cursor`.
- **`GET requests/counts` takes `kind`, `teamId` and `q`**, and counts each tab as `total` would, rather than adding a field for a Team's join requests (§9): with `kind=membership&teamId=`, its `toDecide` is how many people the reader may let join that Team. The tabs' counts follow the filters and the search, as the tabs' counts followed the filters before; while there's a search, the counts without it are asked too, for "of 176" and "Searching 176 requests…". The header's Pill, the sidebar and the Overview's Requests card ask with none, which is the same request as the tabs' when no filter is set. A Team's join line, and each row of the Overview's To decide column, ask for their Team: up to ten requests on the Overview, one a row, beside each row's own summary. "100+" and "40+" are gone.
- **The lists by kind** take `limit` 25 by default and 100 at most, as every list does; nothing in the web reads them now. An app registration's page still reads its own pending claim requests, through package claims, up to 500.
- **The plans, at 2,000 pending and 2,000 decided requests of each kind** in one Organization and 20 in another, among 10,000 of each in a third, counted with `EXPLAIN ANALYZE`: no page, count, search, later page or close match of any tab, for an Organization admin, a Team owner or a Team member, reads more claim requests or Membership requests than its Organization has of the tab's status. Where one Organization is half of a table, the planner scans it all for an admin's Decided, as slices 4 to 6 found of memberships, so the test's Organizations are the smaller ones.
- **The page.** One search box, "Search requests" and "Search requests…" (§5.7), above the Kind filter and the tabs, as the search is the page's: `?q=` stays as each tab opens, with the kind and the Team (`useUrlTab`'s `keep`). Each tab is a paged list, and so is Your Teams' section; all share one rows at a time, `requests`. `usePagedList` gains `part`, so each list of one kind on a page keeps how many rows it showed apart. A tab's list loads once it's first opened, then stays, as on a Team's page.
- **The status line** is the one search's: "**80** requests · Claim requests · Payments", "**3** of 80 requests · Claim requests · “anders”", "Searching 80 requests…", and with close matches "0 of 80 requests · “andersn” · showing the 3 closest", under the info `Callout`. Nothing matching a search is an `EmptyState`: "No request matches “qzx”", "The search looks at who asked, the Team and the app registration.", and **Clear search**; the filters' own empty state is unchanged. A match is marked in the app registration's name, who asked and the Team.
- **The Team filter's chip** names the Team by `GET teams/{id}`, as the open tab's rows may not have it; "A Team" while it can't, as before.
- **A change made from the list:** approving, denying or cancelling takes the request out of every request list at once (`removeListedRequest`, over `removeFromPagedLists`), however many pages are shown, before Requests, Teams and app registrations are reloaded. Asking to join a Team, cancelling that, and a change on a Team's page reload Requests' counts too, so the sidebar and the join line follow.
- **Bulk actions** (slice 6 of `bulk-actions.md`, §8.12) add selection to To decide and Yours: each row is keyed by its kind and ID (`requestKey`), as the list's own changes are, and a selection of all that match is the tab's own query (`tenancy.RequestsMatchingSQL`).
- **e2e can't make 130 requests**: each member may submit 10 an hour, and the fake sign-in has few people. So `lists.spec.ts` makes one pending and one decided request, and pads the Decided tab and its count to 130 by a route, to page to the last; a search goes to the API itself. Counting and paging past 100 of each kind on the server are `TestRequestsCountTrueAtScale`'s: 120 pending and 120 decided of each kind, every row reached once, in order, for an Organization admin, a Team owner and a requester.
- **Known, and accepted:** once a request is decided, Decided, if it shows more than one page, is checked rather than loaded again, and the request is a new first row there, which the check may say is a change.

### As built: slice 8

Slice 8 moved the master list's name filter, and the last pickers, onto the one search, and Team search's letters in order out. Where it departs from the text above, or settles what it left open:

- **The name filter is the one search**, of an app registration's `search_text`, its display name and application (client) ID folded (migration `00069`): every word, in any order, ignoring case and accents. It's still `name`, in the API and the URL (`?name=`), not `q`: the bulk selection's query, Subscriptions' drafts and links in email already name it.
- **Ranked with no sort** (§9): with a search, and neither `sort` nor `order`, it's best match first, §5.3's tiers on the display name, then the name and ID. `order=desc` with no sort is by name, Z to A, as before. **Migration `00074`** adds `app_registrations.search_name`, the display name folded, which the tier reads, as `00070` did for members: folding each match's name in the query took 60 of the 90 ms of a search for "a" among 5,000. It was built as `00073`, and renumbered when bulk slice 5 (#475) merged first with `00073_bulk_request.sql`.
- **The query** joins each row of `app_registration_view`, which has no search columns, to its own `app_registrations` row: a plain join, with the Organization, for a search with a word of 3 letters or more, so the planner can start from the trigram index; and, for one whose words are all shorter, the lateral read by key with `OFFSET 0` that slice 4 made, so it reads the Organization's own rows first. A ranked page ranks the matches from the app registrations alone, and only then reads the page's client secret counts and next expiries: a search for "a", which matches nearly every one, took 136 ms, and takes 38.
- **The cursor** gains `r`, the last row's tier, 0 to 4. A ranked list's cursor in another order, or with no search, is a 400 `invalid_cursor`, as any cursor in another order was.
- **Close matches** come when nothing matches 4 characters or more, on the first page: the app registrations nearest the search that the other filters keep, nearest first, up to 20 or `limit`, whichever is less, so a picker's 10 gets 10. `AppRegistrationPage` gains `closeMatches`, optional in the schema, as an addition, and always sent.
- **A bulk action's selection** ranks as the list does (`entra.MatchingSQL`), and never has close matches: with them the total is 0, so the list offers no "Select all that match", and rows ticked by hand go by ID. `TestBulkSelectionIsTheList` gains ranked searches, short words, two words and `order=desc`; its query helper now decodes what it's given, as the list does.
- **The plans, at 10,000 app registrations** in each of two Organizations and 20 in a third, the perf test's seed: a search of 3 letters or more, ranked or by a sort chosen, its count, a later page, a bulk selection of it and close matches use `app_registrations_search_trgm_idx`, and never scan every app registration. A search of shorter words reads, in the Organization of 20, no more than 20 app registrations in any scan; where the Organization is half of them, the planner scans them all, which the test allows, as slices 4 to 7's do. Timings at 5,000 among 20,000, best of 3 in a container on a Mac, each a whole request: "payroll" 18 ms, "a" 38 ms, part of an application ID 6 ms, close matches 28 ms.
- **The page.** A `SearchBox`, "Search app registrations" and "Search app registrations…" (§5.7), takes the hand-built box's place, 150 ms after typing. The search isn't a chip any more, as the box has its own ✕; a bulk action's result page still says it, as “api”. The status line is the one search's: "**1** of 6 app registrations · “payroll”", "· matching these filters · “pay”" with filters, "Searching 6 app registrations…", and "**0** of 6 app registrations · “payrolk” · showing the closest" under the info `Callout`; "of 6" is the list's count without the search (`limit=1`), asked only while there's one. Each word is marked in the names; a row found by its application ID, which the row doesn't show, is unmarked. While a new search is out, the rows on screen narrow by the name and the application ID, when the other filters are the same, and the foot waits. The sort says **Best match first** while there's a search and no sort chosen, and choosing it clears the sort; `sort=name` stays in the URL with a search, where it used to be dropped as the default. On a phone the box is the full width, with the filters under it; it shared a row with them, which cut its placeholder short.
- **Nothing matching a search** is an `EmptyState`: "No app registration matches “qzx”", "The search looks at names and application (client) IDs.", or with filters set "… of the app registrations that match the filters.", and **Clear search**, which gives focus back to the box, with **Clear filters** beside it when filters are set.
- **Team search's letters in order are gone**: `match=fuzzy` is accepted and ignored (§9), and the web no longer sends it. Team search is then the Teams list's search: when nothing matches 4 characters or more, it offers the closest Teams, unmarked, and says "Nothing matches “paymnts” exactly. These are close." under them and to a screen reader. Each word is marked where it matched: `ComboboxOption` gains `content`, what's listed in place of the label's text, which the gallery's sample picker shows. A Teams list cursor no longer names `match`, so one reads on with or without it.
- **The app registration pickers**, the audit filters' and Subscriptions' "Find an app registration", ask the list as before, so they match the name and the application ID by the same rules, best match first, mark the match, and say when they list the closest. The audit filters' narrows what it lists at once while the server answers. Its placeholder is "Name or application ID", where it was "Name contains…".
- **Pickers don't pad with close matches here** (D5): Team search and the app registration pickers read the lists, whose close matches come only when nothing matches, so they list the closest only then. Member search, with an endpoint of its own, still pads. Padding these would take a picker's parameter on two list endpoints.
- **Subscribe to this filter** still turns the search into a pattern, `*payroll api*`, which isn't the search's words in any order, nor its accents folded. The note for a search with `*` says "The master list’s search matches * as itself…", where it named "Name contains".
- **The close-match threshold**, still the pinned 0.6: a wrong last letter, "payrolk", is 0.75 near "Contoso Payroll API"; a letter missing mid-word, "payrll", is 0.57, and isn't found.
- **`direction.md`**: Team search matches by the one search's rules; the app registration search does too; and Lists and search says a list that sorts offers Best match first, and that the master list's search is `?name=`.

### As built: slice 9

Slice 9 paged the last lists that loaded whole, or were cut off, and added the guard. Where it departs from the text above, or settles what it left open:

- **Four lists, each on `usePagedList` and `ListFoot`, with rows at a time of its own** (`invitations`, `deliveries`, `vault-bindings`, `unregistered-vaults`). Each endpoint takes `limit`, 25 by default and at most 100, and `cursor`, and returns `total` and `nextCursor`; a bad one is a 400, `bad_request` or `invalid_cursor`. Who may see each is unchanged: Organization admins, and a member gets the 403 before anything else is looked at.
- **Invitations** (`tenancy/invitationlist.go`) page newest first, by keyset on (sent first, ID), both descending, where the list was oldest ID first among those sent at once. **Migration `00075`** indexes an Organization's Invitations that way, as no index had them by Organization: without it, the plan test shows each page and count read every Organization's. It's `00075`, after slice 8's `00074`.
- **The Invitations tab searches** the email address (§5.7), ranked by §5.3's tiers on the address, then newest first, with close matches when nothing matches; `countOnly` counts for "of 1,204" and "Searching…". There's no trigram index on Invitations: a search compares the Organization's one by one, folding each address once, in a lateral subquery, so it never reads another Organization's. The search is in the URL with the tab, `?tab=invitations&q=`, and each tab's box searches only its own list. Its box is "Search Invitations" and "Search Invitations…", capitalised as the glossary has Invitation, where §5.7 has "Search invitations…"; its empty state, "No Invitation matches “qzx”" and "The search looks at email addresses.", with **Clear search**.
- **The tab's count of those pending is the API's**: the list answers `pending`, the Organization's pending Invitations that haven't expired, whatever the search, so the page still opens with one request. Resend and Revoke put the Invitation in its row at once (`patchListedInvitation`). Under 640px, its status, who sent it and when it expires go under the address; Resend and Revoke stay buttons.
- **Deliveries** (`notify.ListDeliveries`) page newest first, by keyset on (time, ID), with `total`, rather than the newest 100. Two queries, the first page and a later one, so a generic plan still starts the index at the cursor. Its intro says "The notification emails of the last 90 days, newest first.", as Lookout keeps them that long; Refresh starts the list again at its top.
- **A Registered vault's Rotation bindings are a list of their own**, `GET key-vaults/{vaultId}/bindings`, in the order the page had them: unregistered first, then failing and Broken, then by app registration, Key Vault secret name and ID. The vault's detail no longer carries `bindings` or `bindingsTotal`. The count is the status line above the table, with its parts, which add up to it: each Team's on the vault, and those that reach its URI unregistered ("**43** Rotation bindings · Payments 38 · Operations 3 · 2 unregistered"), where the table's own foot said it, without the unregistered, with "Showing 6 of 43". The warning that some bindings reach the vault unregistered names the Teams on the first page, "Teams including" when there are more.
- **The unregistered vaults in use** page the most used first, then by vault URI, rather than the 200 most used; "the 200 most used shown" goes, as the foot says how many are shown. Each page groups the Organization's unregistered bindings again, as a group can't be keyset-read: the plan test checks it reads no other Organization's.
- **The plans.** Invitations: 2,000 in one Organization and 20 in another, among 20,000 in a third; the first page and one 1,500 down read a page, by the new index; counts, searches, a later page of a search and close matches read no more than the Organization's. Deliveries: the same sizes; a page reads a page and up to two more, as the index orders by time alone. A vault's bindings: 2,000 at one vault URI among 4,000 in the Organization and 20,000 in another; every page and the count read only those at the URI, by `rotation_bindings_vault_secret_key`. Unregistered vaults: in an Organization of 40 bindings, no more than its own; in one that's a sixth of the table the planner rightly scans it, as slices 4 to 7 found. A helper, `dbtest.Explaining`, explains each query a sqlc method runs, so these tests read the generated queries' own plans.
- **The guard**, `TestListEndpointsTakeALimit`, walks every GET in `openapi.yaml` for lists of objects in its answer, outside another list (a row's own lists are part of the row), and fails on one whose endpoint takes no `limit` of 1 to at most 100. So a new endpoint is caught, and one that loses its `limit`. Each list that takes none is in `unpagedLists`, saying why, as one of three kinds:
  - **Capped**: the server never returns more, and the schema's `maxItems` must be the same number, the Go constant where there is one, so the contract tests hold every answer to it. The audit log's download (10,000), email domains (50), extra addresses (20), Subscriptions (50), bulk actions (100) and an app registration's pending claim requests (500). The last three gained `maxItems`.
  - **Small by nature** (§3.4): what's configured one at a time, such as Entra tenants, connections and Registered vaults, or one object's own parts, such as an app registration's client secrets.
  - **Accepted unpaged**, decided 2 Dec 2026 in the backlog review: no list here hurts at today's scale, and one is paged when it does. Each says what it grows with: a Team's Notifications choices with that Team's members, as a Team stays small enough to load whole; Notifications' From your Teams with one person's Teams; a Registered vault's per-Team counts and the Teams whose default it is, the Teams with an unregistered default, and the Teams' values on the Defaults page, with the Organization's Teams, which are few; the overrides the Defaults pages list before a Lock with the Rotation bindings, the Organization's or one Team's, that set a value for themselves, which are few; and the vaults a Team's Lock would move with the vaults that Team's bindings write to.
  An entry that's no longer needed, or names no list, fails too.
- **`history.spec.ts`'s three tests of a page that follows its height** on Back moved to the Key Vault connections, padded to 21, as every list that can grow now pages, and they're small by nature.
- **e2e:** `lists.spec.ts` pages and searches 30 real Invitations, folding "muller" to Müller, at 390 and 320px too, and pages their 30 emails in Deliveries. An Organization the tests make has no Rotation bindings, so the unregistered vaults are a route's, padded to 30, and a vault's bindings are the unit tests' and the screenshot's.
- **A row comes once, however its place moves.** A keyset page starts after the last row shown, by the row's place in the order then. A row whose sort value moves past the cursor between two pages comes again on the next, as a binding that stops failing does, or an unregistered vault that loses a binding: `usePagedList` shows each row once, by its `key` (its `id` by default), where it came first, and Show more says how many it adds. A unit test adds a row before the cursor between two pages, so the next page starts with a row already shown.
- **Known, and left:** a row whose sort value moves before the cursor between two pages is missed until the list is refreshed: on a Registered vault's Rotation bindings, one that starts failing, or is Broken, or whose app registration is renamed; on the unregistered vaults in use, one that gains a binding; on a Team's Members tab, a member made a Team owner, or renamed; on Members, Teams and the master list, one renamed, and on the master list, one whose chosen sort value changes. Refresh, or the notice that the list has changed, brings it back. Invitations, Deliveries, Requests and the audit log order by times that don't change, so a row in them never moves.
- **Known, and left:** a Registered vault's bindings table and the unregistered vaults' still scroll sideways under 640px, as before; neither has a phone layout yet.
- **Bulk actions** (slice 8 of `bulk-actions.md`, §8.13) add selection to the Invitations, Resend and Revoke, and to a Team's Members tab, for those who manage the Team, Remove from the Team: a selection of all that match is each list's own query (`tenancy.InvitationsMatchingSQL`, `TeamMembersMatchingSQL`).

## 11. Tests for the builder

**Go**

- `internal/search`: every row of `testdata/search-cases.json`: matches or not, and its tier. Folding of accents and case. `%`, `_` and `\` in what's typed match themselves. A search of spaces is no search. 200 characters is the limit.
- Each paged query, against a real database (`dbtest`): walking every page returns each row exactly once, in order; a row added between two pages neither repeats nor hides another; `total` is right with and without a search and a filter; close matches come back only when nothing matches and 4 or more characters were typed, 20 at most.
- One test seeds 10,000 members and asserts the plan of a 3-letter search and of a close-match search uses `accounts_search_trgm_idx`. It checks the plan, not the clock, so it can't flake.
- API tests: `limit` of 0, 101 and "x" are 400; with none it's 25; a cursor that's been changed is 400; a cursor from another list is 400. Authorization is as before: `GET /members` with `q` is still admins only, and a Team's member search is refused to someone who can't see its Members tab.
- Requests: with 120 pending and 120 decided of each kind, the counts are 240 and 240, every row is reached, and a member who isn't an admin sees and counts only their own scope.
- Leaving: the only owner without a replacement is still 409 `last_team_owner`.
- Extensions: on an empty 17.12 set up by each script (Compose's, Helm's, the docs'), both extensions exist and `migrate` succeeds as the owner role. On one set up the old way, `migrate` stops with the message of §5.8, and changes nothing.

**Web, unit**

- `search.test.ts`: the same `search-cases.json`. `highlight` marks each word once, marks nothing for a close match, and returns plain text for text whose folding changes its length.
- `usePagedList`: shows 25; fetches ahead only once the foot is near; Show more reveals without a request when it's ready, and waits when it isn't; a new search drops the page fetched ahead and starts at the first page.
- `usePagedList`, coming back: with 40 cached pages over a minute old, mounting makes two requests, not 40; the count becomes the check's; a different total, or a different first page, raises the notice and keeps the rows; rows under a minute old make no request; Refresh leaves one page. A change made from a list with several pages loaded patches the row and doesn't refetch them.
- `useRowsAtATime`: 25 with nothing stored; a stored 50 or 100 is used; anything else stored is ignored; choosing 25 removes the key; a `localStorage` that throws on read or on write still gives a working control.
- `ListFoot`: each state of §4.2; no foot at 25 rows or fewer; the `select` is there with all rows shown; changing it asks with the new `limit`, shows that many, and keeps focus.
- `SearchBox`: 150 ms; Enter and blur ask at once; IME composition asks nothing until confirmed; Escape and ✕ clear; a newer search aborts the one in flight.
- Team page: Leave Team… is in the header for a Team member and an owner, and absent for an admin who isn't on the Team; no row has it; the only owner's dialog keeps its replacement picker.
- `tokens.test.ts` needs nothing: no token is added.

**e2e**

- A new `web/e2e/lists.spec.ts`, seeded with 120 members, 120 Teams and a Team of 120:
  - Each list opens with 25 rows. Show 25 more makes 50, focus is on the first new row's name, and the status line said so.
  - Rows at a time set to 50 shows 50, survives a reload, and is still 25 on another table. Set back to 25, `localStorage` is empty again.
  - The second press makes no request that the test waits on: the page was fetched ahead.
  - A search puts `?q=` in the URL in place of the entry; Back leaves the page; coming back restores the search, the rows shown and the scroll.
  - "muller" finds Müller. A typo shows the close-matches `Callout` and a count of 0. Nonsense shows the `EmptyState`, and Clear search restores the list.
  - At 390px and at 320px, Members, a Team's Members, Teams and Requests don't scroll sideways, in the page or in the table.
  - axe on each, in both themes.
- `history.spec.ts`: load 100 rows, scroll to the 90th, open it, press Back: the same row is at the same place in the window, to the pixel, and no list request was made within the minute. With the clock moved on 12 minutes, Back makes two list requests, shows the age, and, when a member was added meanwhile, the new count and the notice. With the cache cleared, Back opens the first 25 at the top of the page.
- Leave Team from the header: a member leaves and gets the toast; an owner among several leaves; the only owner must choose a replacement; Stay on the Team changes nothing.
- Requests: with over 100 decided of each kind, the Decided tab's count is the true one and the last request can be reached.
- `components.spec.ts`: new screenshots for `SearchBox`, `ListFoot` and `Highlight`.

**At scale, by hand, before closing #390:** on the demo, the Members page draws 25 rows, its first response is under 10 KB, and a keystroke never freezes the page.

## 12. Decisions

Decided by the owner on 29 Nov 2026. Fifteen as recommended; D2 and D10 changed.

| # | Decision | Decided | Note |
|---|---|---|---|
| D1 | How a list pages | **"Show more", with the next page fetched ahead** (§4.1, A), on every list | As recommended. The owner's worry: a Team that starts with "T" is many presses away. Accepted, because people should search |
| D2 | Page size | **25 by default. Each table's can be set to 25, 50 or 100, remembered in this browser** (§4.2) | **Changed** from 50 everywhere. "I'd like the tighter list because, realistically, I want people leaning into the fuzzy finding in a tighter view." |
| D3 | Where the two numbers go | **The line above counts the list, as now. The foot says how many are shown** ("Showing 25 of 9,999") | As recommended |
| D4 | Where search runs | **On the server, which ranks. The browser narrows what's on screen meanwhile, marks matches, and searches alone only a list it holds whole** (§5.1) | As recommended |
| D5 | How fuzzy | **Words in any order, accents and case ignored. Typos only when nothing else matches: the 20 closest, said to be close.** Pickers fill their few rows with close matches | As recommended. *As built: only Member search fills its rows with close matches. Team search and the app registration pickers show only what matches, and the closest only when nothing does (As built: slice 8)* |
| D6 | Add `pg_trgm` and `unaccent` to the database | **Yes, and in every setup**: the production install, the demo, the test stacks and CI. **Each setup's bootstrap creates them as the database superuser; `lookout_owner` keeps only the grants it has, with no `GRANT CREATE ON DATABASE`** (§5.8) | As recommended. The owner asked that no setup be left without them, and chose the bootstrap over a wider grant |
| D7 | A Team's members: order | **Team owners first, then by name. Your row marked "You"** | Approved for now. Sorting and filtering by column is #404 (§13) |
| D8 | Teams: the owners column | **Two names, then "+12"**, which opens the rest | Approved for now. Filtering by Team owner is in #404 too (§13) |
| D9 | A search box on Requests | **Yes**: who asked, the Team or the app registration | As recommended |
| D10 | Back, after Show more | **Exactly as left, rows and window, while the list is cached: 30 minutes. After that, the first page, at the top** (§4.5) | **Changed** from "as many rows as were shown, up to 200". "I either want to return them exactly to where they were, or just show the initial view." |
| D11 | Leave Team…: where and how | **In the header, a red ghost after the primary; off your own row** (§6.2). For a plain member it's the last action | As recommended |
| D12 | The only Team owner leaving | **As today: choose who takes over, in the dialog.** It also names Delete Team… | As recommended |
| D13 | The audit log's Actor filter | **A Member search**, since the Members endpoint stops returning everyone | As recommended |
| D14 | The audit log's total | **None, as today** | As recommended |
| D15 | The match's mark | **`--surface-3` and weight 600**, no new token | As recommended |
| D16 | The wait before searching | **150 ms** for lists; Member search stays at 300 ms | As recommended |
| D17 | How far to go | **All the slices** | As recommended |

Two choices inside D2 and D10 were mine, made to carry them out, and the owner approved the revision that has them. Each can be changed without touching the rest:

- **30 minutes** of cache for a paged list (§4.5).
- **One request checks old rows, and a notice that stays says when they've changed** (§4.5), in place of refetching every page.

## 13. Out of scope

- **Sortable column headings and filters on every table.** The owner wants each table's columns to sort, ascending and descending, and each table to have filters, among them Teams by Team owner. That's #404, not part of this design. Until then the orders are §6's: Team owners first on a Team's members (D7), by name elsewhere, and a search's ranking.
  - What this design leaves ready for it: every list takes its order from the server, by a keyset cursor that already carries the sort, as the master list's does. A chosen sort wins over a search's ranking (§5.3).
- **The app registration list's columns and phone card**: #395.
- **The App registrations "More filters" panel not lining up**: #405.
- **Compressing the API's responses.** Paging makes it moot for these lists.
- **A free-text search of the audit log.**

## 14. Unsure of

- **Whether the check on return is enough.** It sees a change in the total or in the first page. It can't see a member far down who was renamed, or one added as another was removed. The age in the status line is the answer to that, and I think it's an honest one, but it asks the reader to notice. A stronger check would have the API return a cheap version of the whole list, such as the newest change to it; that needs a "changed at" on rows that don't have one, so I left it out.
- **How TanStack Query behaves here.** That a stale infinite query refetches every page it holds, in turn, is from its documentation for version 5, not from a test in this app. Slice 1b's first test should show the 40 requests before it removes them. *(inference)*
- **Exact scroll and fonts.** The window is exact if the rows are the same height as when they were left. A web font that arrives after the first render, or a row whose text wraps differently, would move it. The font is bundled and cached, so I expect it to hold; slice 1b's e2e test checks it to the pixel.
- **30 minutes** is a judgement, not a measurement. The memory isn't what bounds it (0.42 MB for 1,000 rows); how old a row may be before someone acts on it is.
- **The notice is a `Toast` that doesn't go away.** `direction.md` keeps toasts for successes that don't change the page, and things that need reading inline. I used one because nothing inline is on screen 600 rows down, and anything put in above the rows moves them. It's the one exception, and §7 writes it into the rule.
- **Rows at a time and the storage tests.** I read that the default isn't stored, so `sign-in.spec.ts` and `history.spec.ts` still find storage empty. A test that changes the size and then checks for empty storage would fail, rightly.
- **`dbtest` and the extensions.** I didn't read how it makes each test's database. If it copies a template, the template needs the extensions; if it runs the migrations as a superuser, they create them. Slice 2 finds out.
- **A managed PostgreSQL.** I tested the official image only. I haven't checked how any service other than Azure allows extensions.
- **An install that exists needs a person, once.** A Compose volume that exists, a database set up by hand, a Helm release with role setup off, or a managed server: the bootstrap won't run again, and `migrate` can't create the extensions. §5.8's check makes it fail safely and prints the command. Production is one of these.
- **The Azure setting's name and values** (`azure.extensions`, `PG_TRGM`, `UNACCENT`) are from memory of its documentation, not checked against it. Slice 2 should confirm them before they go in the guide.
- **#390 says about 3 s to render; I measured 5.2 s.** Mine is from navigation to the last row drawn, in an automated Chromium with the query cache cold. Either way it's the drawing, not the server.
- **The timings ran in a container on a Mac.** They're slower than the PostgreSQL 19 figures taken outside one, and a server may be faster or slower than both. They're sizes, not promises.
- **The two foldings differ a little.** `unaccent` turns "ß" into "ss" and "æ" into "ae" *(measured on 17.12)*; the browser's (Unicode decomposition) doesn't. So a row can come back right and unmarked. The cases file should list the letters that matter and the browser's fold should carry a small table for them.
- **`search_fold` is marked immutable on trust.** If a PostgreSQL upgrade changes `unaccent`'s rules, the indexes need a `REINDEX`. That belongs in the upgrade notes.
- **The close-match threshold.** I used `pg_trgm`'s default for word similarity, 0.6. "andersn" found the Anderssons. It may be too loose or too tight on real names, and should be tried on the demo.
- **Short searches by name order.** "a" returns the first 25 of nearly everyone, ranked, in about 40 ms. It's within budget, and it isn't useful. I left it, as asking for 2 characters makes a one-letter Team name unfindable.
- **The narrowing on screen can flicker.** The browser narrows the rows on screen, then the server's answer replaces them, usually with other rows. In the mockup it reads as "filling in". If it reads as a jump in the real app, searching on the server only is one line of code away.
- **Team owners first costs the keyset a column.** The cursor becomes (role, name, ID). It's cheap, and #404, on sorting (§13), may replace it.
- **The Requests union.** Claim and Membership requests have different scopes for someone who isn't an admin (`claims/claims.go:803`, `tenancy/membership_requests.go:533`). One query has to keep both rules exactly. It's the largest slice for that reason, and wants the most careful review.
- **Fetching ahead and rate limits.** Nothing limits list requests today that I found. If something does later, the fetch ahead doubles a reader's requests.
- **The mockup** imitates the rules in a script: its data, its close matching and its "12 min ago" aren't the SQL or the cache.
