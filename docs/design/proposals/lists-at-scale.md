# Lists at scale: one way to page, one way to search

**Status: proposal, awaiting the owner's decisions (§12).** Design for #390, #391, #392, #393 and #394.

**Mockup:** [`lists-at-scale/mock.html`](lists-at-scale/mock.html). Open it in a browser. Every frame works: type in a search box, press Show 50 more, switch a tab. A script stands in for the server and answers after about 150 ms. It shows the Members page, a Team's Members tab with Leave Team in its header, the Teams list and Requests, each at desktop width and at 390px, in light and dark, then the search and the paging state by state, then the alternative.

Code references are `path:line` at `0046d5dc` (`origin/main`); web paths are under `web/src/`, server paths under `server/internal/`. Figures marked *measured* are from the local scale demo (9,999 members, 300 Teams, 5,000 app registrations) or from a throwaway Postgres loaded with its member names (§2). A sentence marked *(inference)* is my reasoning, not something I read or measured.

## 1. Summary

**The problem.** Lookout's lists were built for tens of rows. At 10,000 members, four of them break, and seven more are cut off or unbounded (§3).

- The Members page downloads every member, 2.8 MB, and draws 10,000 rows. It takes 5.2 s to appear, and each keystroke in its search freezes the page for 1 to 4 s *(measured)*.
- A Team's Members tab draws all 502 rows, with no search.
- The Teams list stops at 200 of 300. Requests stops at 100 of each kind and counts only what it loaded.
- The audit log and every Activity tab also download every member, to fill one filter.

**The server isn't the slow part.** It returns all 9,999 members in 50 ms *(measured)*. The time goes on drawing 190,000 DOM nodes, and on redrawing them at each keystroke. So the fix is to send and draw less, not to make a query faster.

**The rule I propose**, in one paragraph:

> **A list shows 50 rows. A line above it counts the whole list, a foot below it says how many are shown, and "Show 50 more" adds the next 50, which are already fetched. A list with more rows than it shows has one search box. The server searches and ranks; the browser marks the match, and narrows what's on screen while the server answers.**

**Recommended:**

- **Paging:** "Show more" with a keyset cursor, the next page fetched ahead (§4, option A). It's what the app registration list and the audit log already do. Two things are new: the foot says how many are shown, and the next page is there before it's asked for.
- **Search:** on the server, with one set of matching rules in one Go package, backed by a `pg_trgm` index (§5). The browser has the same rules in one small module, for marking matches and for lists it holds whole.
- **Leave Team** goes in the Team page's header (§6.2).
- **Requests** gets one endpoint for both kinds, and true counts (§6.4).

**The plan:** nine slices, one pull request each (§10). The first has no API change.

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

**The search SQL of §5**, on PostgreSQL 19 with 99,990 accounts, 9,999 of them in the Organization searched. Median of 7 runs, planning included.

| Query | No trigram index | With a GIN trigram index |
|---|---|---|
| Count the Organization's members | 1.0 ms | 1.1 ms |
| First page by name, 51 rows | 13.8 ms | 2.9 ms (with a name index) |
| Search "a", ranked, with its total | 31 ms | 47 ms |
| Search "an" | 20 ms | 27 ms |
| Search "and" | 16 ms | 14 ms |
| Search "anders" | 21 ms | 6.9 ms |
| Search "anders jan", two words | 19 ms | 3.1 ms |
| Search "contoso.example", which every member matches | 32 ms | 43 ms |
| Close matches for "andersn", a typo | **1,045 ms** | 23 ms |
| Close matches for "schmit" | **1,631 ms** | 17 ms |

What it says:

- An exact search of 10,000 members is fast with or without an index. One or two letters can't use the index, and still take under 50 ms.
- **Typo matching needs the index.** Without it, it takes over a second. With it, about 20 ms.
- The index was 8.5 MB for 100,000 accounts, beside a 22 MB table.

The demo runs PostgreSQL 17.12. I measured on 19 because it was the only one on the machine I could start without touching the demo. A builder should repeat the table on 17 (§13).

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

Three could grow with a large Organization, and are left for the last slice: **Invitations** (all, no limit, `db/queries/invitations.sql:21`), a Team's **Notifications choices** (a row a Team member, so 502), and Notifications' **From your Teams** (a row for each of your Teams).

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
| What you see | 50 rows, then "Showing 50 of 9,999" and **Show 50 more** | 50 rows, then "1–50 of 9,999" and ‹ 1 2 3 … 200 › | Rows keep arriving as you near the end |
| Reach any row | By searching, or by pressing | By searching, or by paging | By searching, or by scrolling |
| The page's end | Always reachable | Always reachable | Never, until the list ends |
| Back and Forward | The rows loaded come back while cached; §4.5 keeps how many | Exact: the page is in the URL | Poor: the position depends on what had loaded |
| A keyset cursor | Yes | No: a page number needs `OFFSET`, which slows as it grows, and skips or repeats a row when one is added | Yes |
| A ranked search | Fits: best first, more below | Awkward: "page 3 of best matches" | Fits |
| Keyboard and screen reader | One button; focus moves to the first new row | A row of links; each press redraws the table | Focus can't get past the list |
| Change to today | The two lists that page keep their button | Both change | Both change |

**I recommend A.**

- **Nobody pages to row 6,000.** In a list by name, page 137 of 200 means nothing. People search. So the pager's one real advantage, jumping, isn't used, and "Show more" is enough for the cases where someone reads on: a Team's 502 members, 300 Teams, 176 requests.
- **It's already here.** The master list and the audit log use it, and Back and Forward were built around it (`direction.md` §3, Back and Forward).
- **It feels instant when the next page is fetched ahead** (§4.4), which is what the owner asked for: "a way to fetch, maybe prefetch, users that aren't displayed in the active view yet".
- **Keyset paging stays correct while the list changes.** A member added between two presses never repeats or hides a row.

B is in the mockup's last frame. C has no frame: it's A without the button.

### 4.2 The parts

Three parts, the same on every list. Two exist.

| Part | What it is | Status |
|---|---|---|
| `ListStatus` | The `role="status"` line above the table. It counts **the list**: "**9,999** members", or "**213** of 9,999 members · “anders”" | Exists, unchanged |
| `Table` | 50 rows at first | Exists |
| `ListFoot` | Under the table. It says how much is **shown**, and loads more | New |

`ListFoot`, exactly:

- **More to show:** "Showing **50** of 9,999", then a secondary small button, **Show 50 more**. The button names how many it adds, so the last one reads "Show 8 more".
- **All shown, after loading more:** "Showing all **502**". No button.
- **The list fits one page** (50 or fewer): no foot at all.
- **Loading**, only when the next page wasn't ready: the button keeps its width, shows the spinner and "Loading…", and sets `aria-busy`, as `Button` does today.
- **Failed:** the rows stay, and an `ErrorAlert` under the foot says why, as `AuditTable` does today.
- Centred under the table, 13px `--fg-2`, the number in `--fg` 600. On a phone the line is over a full-width button.
- The audit log and Activity have no total (§4.3), so theirs says "Showing **50**, the newest" and **Load 50 older**.

The page size is **50** everywhere. The API takes `limit` up to 200.

### 4.3 Counts, and keeping them cheap

- **Every list returns `total`**: how many rows match the filters and the search, before the limit. `ListStatus` shows it. Teams and the master list already do.
- **It's one indexed count for the Organization.** Counting 9,999 members took 1 ms *(measured)*. With a search, the total comes from the same scan that ranks the rows (`count(*) OVER ()`), and is in the times of §2.
- **Tab counts and the sidebar's Requests count come from the server**, never from the length of what was loaded.
- **The audit log keeps no total.** It only grows, a count of 43,000 filtered entries on every page isn't cheap enough to be worth it, and "50 of 43,112 entries" tells nobody anything. Its line stays as it is.
- The master list counts on every page request (`entra/masterlist.go:695`). That's fine at 5,000. If it ever isn't, the first page's total can ride in the cursor. *(inference)*

### 4.4 Fetching ahead

The list always holds one page more than it shows.

1. The first 50 rows draw.
2. When the foot comes within one screen of the window, or takes focus, the next 50 are fetched. Nothing shows for it.
3. **Show 50 more** reveals them at once, moves on, and fetches the page after.

So a press costs a render of 50 rows and no wait. Someone who never scrolls costs the server nothing extra. A page of members is about 14 KB (2.8 MB for 9,999).

- If the press beats the fetch, the button shows "Loading…" until it lands.
- A change of search or filter drops the page fetched ahead.
- It doesn't fetch ahead when the browser asks to save data (`navigator.connection.saveData`).
- In code, one hook, `usePagedList`, wraps `useInfiniteQuery`: it holds the pages, how many are shown, and the fetch ahead. Both lists that page today move onto it.

### 4.5 The URL, Back and Forward

Nothing here changes the rule in `direction.md` §3; it applies it.

- **The search is in the URL**, `?q=`, and changes the entry it's on (`useUrlSearchBox`, `useReplaceSearch`). A filter or a toggle too.
- **How many rows are loaded is not in the URL.** It's "how you left it", like the scroll position, so it's kept with the history entry, in memory. A copied link opens the first page.
- **A new search starts at the first 50** and keeps the window where it is.
- **One gap closes.** Today, pages loaded with Show more come back on Back only while they're cached, about five minutes; after that only the first, and the scroll position stops short (`back-forward.md` §8). I propose the entry also keeps *how many* rows were shown. On a return after the cache has gone, the list asks for that many in one request, up to 200, so the window gets back to where it was (D10).

### 4.6 On a phone

- The search box is the full width. The toggles wrap under it.
- **No table scrolls sideways.** Under 640px of its own width, a table's lesser columns go under the row's name on a 12px line, as Entra tenants and Key Vault connections do today. It measures its own width, not the window's.
- The foot's line is over a full-width **Show 50 more**.
- Fifty rows of a name and one line are about 3,000px, which is a few flicks. *(inference)*

### 4.7 Accessibility

- **The count is announced.** `ListStatus` is `role="status"`, so a search's new count is read when it arrives. While a search is out it says "Searching 9,999 members…".
- **Loaded rows are announced, and focus goes to them.** After Show 50 more, focus moves to the name in the first new row, without scrolling: that row is where the button was. A hidden `role="status"` line in the foot says "50 more members shown. Showing 100 of 9,999." Without the move, focus would stay on the button, now 50 rows further down, and a keyboard user would have to go back through them.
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
2. **The browser narrows what's on screen while the server answers.** As a key is pressed, the 50 rows already drawn are filtered by the same rules, in the same frame. The status line says "Searching 9,999 members…". When the answer lands, about 200 ms later, it replaces them. Typing never waits on the network.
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
- The browser marks, with its copy of the folding. Where its folding and the server's disagree on a rare letter, a row can arrive unmarked. It's still the right row (§13).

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
| Typing stops to results drawn | 300 ms: 150 waiting, 100 for the request, 50 to draw 50 rows | 300 ms, then up to 2.4 s frozen |
| Show 50 more, fetched ahead | 100 ms | No such thing |
| Show 50 more, not ready | 400 ms | About 100 ms on the master list |
| A list's first page from the API | 100 ms and 30 KB | 50 ms and 2.8 MB |
| Rows in the page after the first load | 50 | 10,159 |

§2's figures sit inside the server's 50 ms, with room: the slowest was 47 ms.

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
- **Both extensions ship with PostgreSQL** and are "trusted", so the database's owner can create them without a superuser. Whether `lookout_owner` may is in §13.
- The index serves a search of 3 letters or more, and all typo matching. One or two letters scan the Organization's rows, which §2 shows is fine.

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

- The page opens with 50 members by name: one request, about 14 KB.
- `ListStatus`: "**9,999** members". The Members tab's count is the server's total.
- One search box, "Search members…", over name, email and username.
- Columns as today: Name over email, Role, Last sign-in, ⋯. Under 640px, Role and Last sign-in go under the name.
- "Nothing matches" is an `EmptyState`: "No member matches “qzx”", "The search looks at names and email addresses.", and Clear search.
- **Invitations** keeps loading whole for now, and moves onto the same parts in the last slice.

### 6.2 A Team's Members tab, and Leave Team (#391)

Mockup frame 5.

**The list**

- 50 members, a search box, and the foot. "**502** members".
- **Team owners come first, then everyone by name.** At 502 members, the 14 people who can act for the Team are otherwise scattered through ten pages (D7).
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
- On a phone the primary is stretched and the rest wrap under it, as the header does today. At 390px they fit one line.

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

- 50 Teams, the search box, Your Teams and All Teams, and the foot. Every Team can be reached, by Show 50 more or by searching. The line "Showing 200 of 300 Teams. Search by name to narrow the list." goes.
- The page's search uses the ranking Team search already has, so a Team whose name starts with what was typed comes first.
- **Team owners: two names, then "+12".** The count is a "more here" link (dotted underline) that opens the rest in a popover, named "12 more Team owners of Payments Platform". Every row is one line, whatever the names (D8).
- **Under 640px** the row is the Team's name over one 12px line, "14 Team owners · 502 members · Team owner": the owner's name when there's one, else the count, then the members, then your role when you have one. The table is as wide as the page, and each row is two lines.

### 6.4 Requests (#393)

Mockup frame 7.

- **One endpoint lists both kinds**, merged and ordered by the server (§9). Four capped requests merged in the browser can't page or count; one can.
- **Each tab has its true count**: "To decide **176**", "Yours **1**", "Decided **331**". Decided's tab has none today, and its status line says "200 requests" of about 330. The header Pill, the sidebar's Pill and the Overview's card read the same numbers, so "100+" goes.
- **Each tab pages**, 50 at a time: To decide oldest first, Decided newest first, as today.
- The Kind and Team filters stay as they are, in the URL, and become the server's. The status line counts what they leave: "**80** requests · Claim requests".
- **A search box is new** (D9): who asked, the Team, or the app registration.
- "Your Teams' pending requests", under Yours, pages the same way.
- The line on a Team's Members tab, "25 people are asking to join", gets its number from the server for that Team, not from the first 100 of the Organization.

### 6.5 The audit log and Activity

- **The Actor filter becomes a Member search**, the picker every form uses. It asks the server as you type and loads nobody up front. The filter in the URL, `?actor=`, doesn't change.
- This must ship before the Members endpoint is paged (slice 4 before slice 5), or the filter would list only the first 50 members.
- Their table and "Load older entries" move onto `ListFoot` and fetch ahead. On a phone they stack per #365 (`audit-table-phone.md`); nothing here changes that.

### 6.6 App registrations

- The name filter moves onto the shared rules: accents fold, words match in any order, the match is marked, and a typo gets close matches. It also finds an application (client) ID.
- Its foot gains "Showing 50 of 5,000", and the next page is fetched ahead.
- Its columns and phone card are #395's, not this proposal's.

## 7. The rule in `direction.md`

**§3, Page rules**, first paragraph: add "Lists and search" to the list of rules to read.

**§3, a new section "Lists and search", after Tables:**

> ### Lists and search
>
> A list shows 50 rows, however many there are. Three parts report it, the same way everywhere:
>
> - `ListStatus`, above, counts the whole list: what matches the filters and the search, from the server (**9,999** members; **213** of 9,999 members · “anders”). It's never the number of rows loaded. Only the audit log and each Activity, which have no total, count what's loaded.
> - The `Table` holds the rows.
> - `ListFoot`, below, says how many are shown and loads more: "Showing **50** of 9,999" and a secondary small button, **Show 50 more**, which names how many it adds. Once more have loaded and none are left, "Showing all **502**". A list that fits one page has no foot. Nothing loads on scroll, and there are no numbered pages.
>
> The next 50 are fetched once the foot is within a screen of the window, so the button shows them at once. Focus then moves to the name in the first new row, and a `role="status"` line says how many were added. How many rows are shown is kept with the history entry, not the URL (Back and Forward).
>
> No endpoint returns a whole collection that can grow with the Organization: it takes `limit` (50, at most 200) and `cursor`, and returns `total` and `nextCursor`. A count on a tab, a Pill or the sidebar is the server's count, never the length of what was loaded.
>
> A list with more rows than it shows has one `SearchBox`, before its toggles and filters: a `searchbox` named for what it searches ("Search members"), with a clear button. It's the same search everywhere (`internal/search` on the server, `web/src/search.ts` in the browser, held to the same rules by `testdata/search-cases.json`):
>
> - Case and accents are ignored. Every word typed must be in one of the row's searched fields, in any order.
> - The server searches and ranks: the name is what was typed, starts with it, has a word that starts with it, contains it, then rows that match only in another field. A sort the person chose wins over the ranking.
> - While the server answers, the rows on screen narrow at once by the same rules, and the status line says "Searching 9,999 members…". A list the browser holds whole is searched there, with no request.
> - Each word is marked where it matched: `mark`, `--surface-3`, the text's own colour at 600.
> - When nothing matches and 4 or more characters were typed, the 20 closest rows are shown, under an info `Callout` that says so ("Nothing matches “andersn” exactly. These are close."); the count stays 0, and they aren't marked or paged. A picker, which has no count, fills what's left of its few rows with close matches instead.
> - The server is asked 150ms after typing stops, at once on Enter or on leaving the box, and a newer search cancels the one before. The search is in the URL (`?q=`) and changes the entry it's on. A new search starts at the first 50.
>
> Under 640px of its own width a table doesn't scroll sideways: its lesser columns go under the row's name on a 12px line, and the foot's button is the full width.

**§3, Tables:** the sentence about `ListStatus` gains: "It counts the whole list, not the rows shown; `ListFoot` says those (Lists and search)."

**§3, Forms and fields:** Member search and Team search each gain: "It matches by the one search's rules (Lists and search)."

**§3, Buttons and action groups**, after the sentence on the action that removes the object: "An action that takes you out of the object, such as `Leave Team…`, is a red ghost in the header's group too, never on your own row of a table: before the utilities where the object's removing action follows them, and last where it doesn't."

**§3, Back and Forward:** "Pages loaded with Show more come back while they're cached, and after that only the first" becomes "The number of rows shown is kept with the entry, so Show more's rows come back, up to 200."

## 8. Components

| Component | Where | New? |
|---|---|---|
| `SearchBox` | `components/ui/` | New. The input, lens, spinner and clear, on `useUrlSearchBox`. Replaces three hand-built ones |
| `ListFoot` | `components/ui/` | New |
| `Highlight` | `components/ui/` | New. Text with its marks |
| `usePagedList` | `web/src/` | New. Pages, rows shown, the fetch ahead, focus after loading |
| `ListStatus`, `Table`, `EmptyState` | `components/ui/` | Unchanged |

Each new component goes in `/dev/components`, in every state, so `components.spec.ts` screenshots it and runs axe on it in each scheme and theme.

## 9. API changes

All are additions, or a default page size where there was none. `openapi.yaml` changes in both copies.

| Endpoint | Change |
|---|---|
| `GET /orgs/{slug}/members` | Adds `q`, `limit` (50; at most 200) and `cursor`. Returns `total` and `nextCursor`, and `closeMatches: true` when the rows are near misses. **It no longer returns everyone**, so slice 4 first moves its two other readers off it |
| `GET /orgs/{slug}/teams/{id}/members` | The same four. Ordered Team owners first, then by name |
| `GET /orgs/{slug}/teams` | Adds `cursor` and `nextCursor`; `limit` falls to 50, at most 200. Ranks whenever `q` is given; `match=fuzzy` is accepted and ignored |
| `GET /orgs/{slug}/requests` | **New.** `tab` (`decide`, `yours`, `teams`, `decided`), `kind`, `teamId`, `q`, `limit`, `cursor`. Returns both kinds in one list, each row saying its kind, with `total` and `nextCursor`. The lists by kind stay, for anything that uses them |
| `GET /orgs/{slug}/requests/counts` | **New.** `{toDecide, yours, teams, decided}`, and with `teamId`, the Team's pending join requests. For the tabs, the header, the sidebar, the Overview and a Team's join line |
| `GET /orgs/{slug}/app-registrations` | `name` matches by the shared rules and also finds an application ID. When `name` is set and no `sort` is, the rows are ranked |
| `GET /orgs/{slug}/member-search` | Matches by the shared rules. Limits unchanged |
| `GET /orgs/{slug}/invitations`, `/notification-deliveries`, a Registered vault's bindings, `/unregistered-vaults` | Last slice: `limit`, `cursor`, `total`, `nextCursor` |

A bad `cursor` or a `limit` out of range is a 400 that says what's allowed, as the master list's is.

## 10. Slices

One pull request each, in this order.

| # | Slice | Size | Closes |
|---|---|---|---|
| 1 | **The foot and the fetch ahead**, on the two lists that page today. `ListFoot`, `usePagedList`, the rows-shown count kept with the history entry. The master list and `AuditTable` move onto them. `direction.md` gets "Lists and search", less its search half. No API change | M | |
| 2 | **The search's foundation.** Migration `00066`. `internal/search`. `web/src/search.ts`. The shared cases file. `SearchBox` and `Highlight`, in the gallery. Nothing a person sees yet, except in the gallery | M | |
| 3 | **Teams.** Cursor paging, ranked search, two owners and "+N", the phone layout. The first list on all of it, and the smallest | M | #392 |
| 4 | **The Actor filter becomes a Member search**, on the audit log and every Activity. Member search moves onto the shared rules | S | |
| 5 | **Members.** The endpoint pages and searches; the page uses it | M | #390 |
| 6 | **A Team's Members tab, and Leave Team in the header.** Paging, search, Team owners first, "You", the dialog's wording | M | #391 |
| 7 | **Requests.** The two new endpoints. Tabs, header, sidebar, Overview and the Team's join line read true counts. Paging by tab. The search box | L | #393 |
| 8 | **App registrations and the last picker** move onto the shared rules: the name filter, the marks, close matches, the application ID. Team search's SQL moves into `internal/search` | M | #394 |
| 9 | **The rest, and the guard.** Invitations, Deliveries, a Registered vault's bindings and Unregistered vaults page. A test fails on a list endpoint with no limit | M | |

- Slices 3 to 7 need 1 and 2. After that 3, 5, 6 and 7 are independent, but **4 must merge before 5**.
- Slices 1 to 7 fix every issue but #394's last part. Slices 8 and 9 make it one rule with no exceptions.

## 11. Tests for the builder

**Go**

- `internal/search`: every row of `testdata/search-cases.json`: matches or not, and its tier. Folding of accents and case. `%`, `_` and `\` in what's typed match themselves. A search of spaces is no search. 200 characters is the limit.
- Each paged query, against a real database (`dbtest`): walking every page returns each row exactly once, in order; a row added between two pages neither repeats nor hides another; `total` is right with and without a search and a filter; close matches come back only when nothing matches and 4 or more characters were typed, 20 at most.
- One test seeds 10,000 members and asserts the plan of a 3-letter search and of a close-match search uses `accounts_search_trgm_idx`. It checks the plan, not the clock, so it can't flake.
- API tests: `limit` of 0, 201 and "x" are 400; a cursor that's been changed is 400; a cursor from another list is 400. Authorization is as before: `GET /members` with `q` is still admins only, and a Team's member search is refused to someone who can't see its Members tab.
- Requests: with 120 pending and 120 decided of each kind, the counts are 240 and 240, every row is reached, and a member who isn't an admin sees and counts only their own scope.
- Leaving: the only owner without a replacement is still 409 `last_team_owner`.

**Web, unit**

- `search.test.ts`: the same `search-cases.json`. `highlight` marks each word once, marks nothing for a close match, and returns plain text for text whose folding changes its length.
- `usePagedList`: shows 50; fetches ahead only once the foot is near; Show more reveals without a request when it's ready, and waits when it isn't; a new search drops the page fetched ahead and starts at 50.
- `ListFoot`: each state of §4.2, and no foot at 50 rows or fewer.
- `SearchBox`: 150 ms; Enter and blur ask at once; IME composition asks nothing until confirmed; Escape and ✕ clear; a newer search aborts the one in flight.
- Team page: Leave Team… is in the header for a Team member and an owner, and absent for an admin who isn't on the Team; no row has it; the only owner's dialog keeps its replacement picker.
- `tokens.test.ts` needs nothing: no token is added.

**e2e**

- A new `web/e2e/lists.spec.ts`, seeded with 120 members, 120 Teams and a Team of 120:
  - Each list opens with 50 rows. Show 50 more makes 100, focus is on the first new row's name, and the status line said so.
  - The second press makes no request that the test waits on: the page was fetched ahead.
  - A search puts `?q=` in the URL in place of the entry; Back leaves the page; coming back restores the search, the rows shown and the scroll.
  - "muller" finds Müller. A typo shows the close-matches `Callout` and a count of 0. Nonsense shows the `EmptyState`, and Clear search restores the list.
  - At 390px and at 320px, Members, a Team's Members, Teams and Requests don't scroll sideways, in the page or in the table.
  - axe on each, in both themes.
- `history.spec.ts`: rows loaded with Show more come back after the query cache is cleared.
- Leave Team from the header: a member leaves and gets the toast; an owner among several leaves; the only owner must choose a replacement; Stay on the Team changes nothing.
- Requests: with over 100 decided of each kind, the Decided tab's count is the true one and the last request can be reached.
- `components.spec.ts`: new screenshots for `SearchBox`, `ListFoot` and `Highlight`.

**At scale, by hand, before closing #390:** on the demo, the Members page draws 50 rows, its first response is under 30 KB, and a keystroke never freezes the page.

## 12. Decisions for the owner

| # | Decision | Recommended | Other options |
|---|---|---|---|
| D1 | How a list pages | **"Show 50 more", with the next page fetched ahead** (§4.1, A), on every list | Numbered pages (B, mockup frame 8). Loading on scroll (C) |
| D2 | Page size | **50, everywhere** | 25, for a shorter phone page. 100, for fewer presses |
| D3 | Where the two numbers go | **The line above counts the list, as now. The foot says how many are shown** ("Showing 50 of 9,999") | One line above for both: "Showing 50 of 9,999 members" |
| D4 | Where search runs | **On the server, which ranks. The browser narrows what's on screen meanwhile, marks matches, and searches alone only a list it holds whole** (§5.1) | Server only: simpler, and each keystroke waits about 200 ms to show anything |
| D5 | How fuzzy | **Words in any order, accents and case ignored. Typos only when nothing else matches: the 20 closest, said to be close.** Pickers fill their few rows with close matches | Always mix close matches in, ranked last: more forgiving, but the count stops meaning anything |
| D6 | Add `pg_trgm` and `unaccent` to the database | **Yes.** Both ship with PostgreSQL. Typo matching takes over a second without the index | No extensions: exact matching only, no accent folding, no typos |
| D7 | A Team's members: order | **Team owners first, then by name. Your row marked "You"** | By name only, as today |
| D8 | Teams: the owners column | **Two names, then "+12"**, which opens the rest | A count only ("14 Team owners"). All names, as today |
| D9 | A search box on Requests | **Yes**: who asked, the Team or the app registration | Not yet: the Kind and Team filters are enough |
| D10 | Back, after Show more | **Bring back as many rows as were shown**, up to 200, even after the cache has gone | As today: the first 50 once the cache has gone |
| D11 | Leave Team…: where and how | **In the header, a red ghost after the primary; off your own row** (§6.2). For a plain member it's the last action | A plain secondary button: it reads as less final, but leaving does take your access away |
| D12 | The only Team owner leaving | **As today: choose who takes over, in the dialog.** It also names Delete Team… | Disable Leave Team… for them, with the reason beside it |
| D13 | The audit log's Actor filter | **A Member search**, since the Members endpoint stops returning everyone | Keep a `select`, of the first 200 members |
| D14 | The audit log's total | **None, as today** | A count up to 10,000, then "10,000+" |
| D15 | The match's mark | **`--surface-3` and weight 600**, no new token | An accent tint (`--accent-soft`): stronger, but puts accent in every row |
| D16 | The wait before searching | **150 ms** for lists; Member search stays at 300 ms | 300 ms everywhere, as today |
| D17 | How far to go | **All nine slices** | Slices 1 to 7, which close #390 to #393 and most of #394 |

## 13. Unsure of

- **#390 says about 3 s to render; I measured 5.2 s.** Mine is from navigation to the last row drawn, in an automated Chromium with the query cache cold. Either way it's the drawing, not the server.
- **PostgreSQL 19, not 17.** §2's SQL figures are from 19. `pg_trgm` and `unaccent` behave the same on 17, but the times are a guide. Slice 2 should repeat them on 17.12.
- **Whether `lookout_owner` can create extensions.** A trusted extension needs `CREATE` on the database. I didn't find where the role gets it (`server/internal/db/roles.go`). A managed PostgreSQL may also need each extension allowed first. If it can't, slice 2 needs a setup step and a note in the upgrade docs.
- **The two foldings differ a little.** `unaccent` turns "ß" into "ss" and "æ" into "ae"; the browser's (Unicode decomposition) doesn't. So a row can come back right and unmarked. The cases file should list the letters that matter and the browser's fold should carry a small table for them.
- **`search_fold` is marked immutable on trust.** If a PostgreSQL upgrade changes `unaccent`'s rules, the indexes need a `REINDEX`. That belongs in the upgrade notes.
- **The close-match threshold.** I used `pg_trgm`'s default for word similarity, 0.6. "andersn" found the Anderssons. It may be too loose or too tight on real names, and should be tried on the demo.
- **Short searches by name order.** "a" returns the first 50 of nearly everyone, ranked, in about 40 ms. It's within budget, and it isn't useful. I left it, as asking for 2 characters makes a one-letter Team name unfindable.
- **The narrowing on screen can flicker.** The browser narrows 50 rows, then the server's answer replaces them, usually with other rows. In the mockup it reads as "filling in". If it reads as a jump in the real app, D4's other option is one line of code away.
- **Team owners first costs the keyset a column.** The cursor becomes (role, name, ID). It's cheap, but it's why D7 is a decision and not a detail.
- **The Requests union.** Claim and Membership requests have different scopes for someone who isn't an admin (`claims/claims.go:803`, `tenancy/membership_requests.go:533`). One query has to keep both rules exactly. It's the largest slice for that reason, and wants the most careful review.
- **Fetching ahead and rate limits.** Nothing limits list requests today that I found. If something does later, the fetch ahead doubles a reader's requests.
- **The mockup's Members columns** are today's. Its data, and its close matching, are a script's imitation of the rules, not the SQL.
- **The API isn't compressed.** 2.8 MB went over the wire whole. Paging makes it moot for these lists, but gzip in nginx would help every other response. It's not in this proposal.
