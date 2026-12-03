# UI review at scale

**Status: D1 to D11 decided by the owner on 29 Nov 2026, as recommended, except D7, which the owner changed (§5.8). D12 to D15 decided by the owner as recommended (§9). Slices 1 to 9 are built (§7, As built).** For #395, #396, #397 and #398.

**Mockup:** [`ui-review-at-scale/mock.html`](ui-review-at-scale/mock.html). Open it in a browser. It follows the system theme and has a Light and Dark control. It shows each fix before and after, at 1280px and at 390px where the phone layout changes.

## 1. Summary

I went through the web app on a demo Organization with about 10,000 members, 300 Teams, 5,000 app registrations, 477 Rotation bindings and 30 Registered vaults, with names up to about 180 characters. I found 31 layout problems (§3). Almost all of them have one of four causes:

1. **A name shares its line with a Pill or sits in a fixed-width box**, so the name is cut to a few characters while other columns have room to spare.
2. **A long name is handled differently on every page**: cut at one line here, wrapped over nine lines there, cut with no way to read it somewhere else.
3. **A sentence lists every item**, so it's readable at 3 and a wall at 64.
4. **A table that's too wide scrolls sideways**, or, on the Overview on a phone, makes the whole page scroll sideways.

**Recommended:**

1. **One rule for names** (§5.4): whole in the page title; everywhere else at most two lines, then an ellipsis, with the whole name in the tooltip and on the page the name links to. The name's column is the one that takes the spare width. One small component, `Name`, does it.
2. **A Pill never shares a line with a name** (§5.1). On the App registrations list the Pill and the Entra tenant go under the name, which gives the name about 45 characters a line instead of 6 (#395). The phone card gets the Team.
3. **A number is the last thing in its cell** (§5.2). The Key Vaults table's "8 failing" Pill goes before the count, as the owner suggested (#396).
4. **A sentence names at most three; more is a count that opens the list** (§5.3). "64 Teams set their own, 6 of them Locked", and the count opens a dialog with a table and a search (#397).
5. **The breadcrumb keeps the crumbs you can click** and cuts the open page's crumb first, since the title under it has the whole name (#398).
6. **No table makes the page scroll sideways**, and a test checks it on every page with long names (§8).
7. **A Rotation binding is named vault first** (§5.8, the owner's change to D7). A Key Vault secret's name is unique only within its vault, so four bindings can all be `test-secret`. The binding's page reads Key Vault, then the secret's name, then the rest; wherever else a binding is named without its vault in view, it's "contoso-prod / test-secret".

Nine small slices, one pull request each (§7). Eleven decisions made, four new ones for the owner (§9).

## 2. How I reviewed

- **Where:** the scale demo, in a browser, at 1280×800 and 390×844.
- **How:** on each page a script measured the page's sideways overflow, each table's column widths, sideways scroll and row heights, every cut-off text with how much of it shows and whether it has a tooltip, and every paragraph over 300 characters. I read screenshots of the worst pages.
- **Personas:** Avery Operator (Organization admin), Blake Member (Team owner) and Dana Invitee (plain member).

**What I didn't cover.** Read §3 with these in mind:

- **Light theme in the app.** The browser followed the system's dark theme. The layout doesn't depend on the theme, and the mock is checked in both.
- **Some admin pages at 1280px:** an Entra tenant's page, a Key Vault connection's page, the Email tabs and the three Platform pages. The browser's session was changed to another persona partway through, by another session sharing the browser profile, and I didn't go back. The Email tabs were measured at 390px and had no problems.
- **Dana** at 1280px only, on four pages. **Blake** mostly at 390px.
- **Dialogs, loading states and error states.** I was asked to browse only, so I opened no dialog, ticked no box and broke nothing. §3 has no finding about them because I didn't see them, not because they're fine.

Dates in the demo read "Nov 29, 2026, 4:50 AM" because the browser's locale was US English. That's the browser, not a finding.

## 3. Findings

Kinds: **cut** (truncation hides what matters), **huge row**, **scroll** (a table or the page scrolls sideways), **wall** (of text), **align**, **actions**. Widths are the viewport's. "All" means every persona that can see the page.

| # | Page | Width | Persona | What happens | Kind | Where it goes |
|---|---|---|---|---|---|---|
| F1 | Overview, Your Teams | 390 | All | The **page** scrolls sideways by 589px: the table is 1,053px wide and its container doesn't hold it | scroll | §5.5, slice 6 |
| F2 | Overview, Your Teams | 1280 | Avery, Blake | The table is 1,053px in a 951px page, so it scrolls and **To decide is off the edge**. The headings can't wrap ("Expiring in 30 days, unmanaged" is 208px) | scroll | §5.5, slice 6 |
| F3 | Overview, Your Teams | Both | All | The Team is cut at 192px of a 622px name, with **no tooltip** | cut | §5.4, slice 6 |
| F4 | App registrations | 1280 | Avery, Blake | Name column 219px; the name gets 64 to 109px of it beside the Pill: "Adventu…". Three rows in a row read the same (#395) | cut | §5.1, slice 3 |
| F5 | App registrations | 1280 | All | Entra tenant cut at 128px of 495px; Team cut at 96px ("Payments Pl…") (#395) | cut | §5.1, slice 3 |
| F6 | App registrations | 1280 | Dana | With no Claim button the Name column is 340px, and the name is still cut (197 of 273px) because the Pill is beside it | cut | §5.1, slice 3 |
| F7 | App registrations | 390 | All | The card has no Team (#395). The name is one line, so "Adventure Works API Gateway…" three times | cut | §5.1, slice 3 |
| F8 | Key Vaults, Vaults | 1280 | Avery | "48 ● 8 failing": the count sits left of the plain rows' counts (#396) | align | §5.2, slice 4 |
| F9 | Key Vaults, Vaults | 390 | Avery | The table is 849px wide and scrolls sideways by 508px. The Connections table collapses on a phone; this one doesn't | scroll | §5.2, slice 4 |
| F10 | Key Vaults, Vaults | 1280 | Avery | A long connection name wraps to 3 lines, and Shared with to 3 lines before its "+9"; rows up to 98px | huge row | §5.4, slice 4 |
| F11 | Defaults | 1280 | Avery | "64 Teams set their own: …" is 2,140 characters, 336px tall, under three settings (#397) | wall | §5.3, slice 5 |
| F12 | Defaults | 390 | Avery | The same paragraph is 1,040px tall, three times: the page is 5,944px | wall | §5.3, slice 5 |
| F13 | Defaults | Both | Avery | One 343-character policy warning for each Entra tenant under Lifetime: two in the demo, one more for every tenant with a policy | wall | §5.3, slice 5 |
| F14 | Binding page | 1280 | Avery | Breadcrumb "C. / A… / Litware S… / litware-sharepoint-…": the three crumbs you can click are crushed (#398) | cut | §5.4, slice 2 |
| F15 | Binding page, Team page | 390 | All | The breadcrumb shows only the open page's name, cut, which the title repeats. There's no way up | actions | §5.4, slice 2 |
| F16 | Binding page | 1280 | Avery | Details rail: the Key Vault secret's name is 5 lines of mono (105px), and repeats the title above it (#398) | huge row | §5.4, slice 7 |
| F17 | Binding page | Both | Avery | "Client secrets of this binding": rows of 116 to 166px at 1280 and 177 to 226px at 390 | huge row | §5.4, slice 7 |
| F18 | App registration, Client secrets | 1280 | Avery | Rows up to 169px: "Current of" then the binding's whole 123-character name, and a cleanup error in full | huge row | §5.4, slice 7 |
| F19 | App registration, Client secrets | 390 | Avery | One row is 460px tall; the table scrolls sideways by 12px | huge row | §5.4, slice 7 |
| F20 | Registered vault page | 1280 | Avery | Bindings table: the Key Vault secret wraps to 4 or 5 lines, rows up to 145px. The app registration page cuts the same name to one line | huge row | §5.4, slice 7 |
| F21 | Registered vault page | 390 | Avery | The same table scrolls sideways by 354px, rows up to 224px | scroll | §5.4, slice 7 |
| F22 | Registered vault page | Both | Avery | The line under the table lists every Team's count: 842 characters ("Showing 48 of 48 · Payments Platform 12 · …") | wall | §5.3, slice 7 |
| F23 | Requests, To decide | 1280 | Avery, Blake | The Request column is 176px and Requested by is 679px. A long name wraps over 9 lines (252px row), and the table still scrolls sideways by 312px | huge row | §5.6, slice 8 |
| F24 | Audit log | 1280 | Avery | A 100-character member name in Who (260px) makes a 119px row | huge row | §5.4, slice 8 |
| F25 | Notifications, From your Teams | Both | All | A 100-character Team name is 3 lines of bold link at 390px, and one very wide line at 1280 (#398) | huge row | §5.4, slice 8 |
| F26 | Team page, binding page | 390 | All | The title wraps to 4 or 5 lines (112 to 140px). It's whole, which is right; the mono title is large for a phone | huge row | §5.4, slice 2 |
| F27 | Key Vaults, Connections | 390 | Avery | The Entra connections table scrolls sideways by 116px | scroll | §5.5, slice 4 |
| F28 | App registrations, Key Vaults | Both | All | The page description is 2 to 3 lines; §3 says one line about the object, or nothing | wall | §5.7, small |
| F29 | Teams list | 390 | Avery | Scrolls sideways by 105px; Team owners with long names make a 250px row | scroll | Out of scope (§10) |
| F30 | Team page, Members | Both | Avery, Blake | Scrolls sideways by 102px at 1280 for an admin, and by 167 to 265px at 390, hiding Make Team owner and Remove | scroll | Out of scope (§10) |
| F31 | Members | 1280 | Avery | 1,273 rows on one page, 72,000px tall; moving on from it took seconds | huge row | Out of scope (§10) |

**By kind:** cut 6, huge row 11, scroll 7, wall 5, align 1, actions 1.

**The worst:** F1 (the page itself scrolls sideways on a phone, on the first page everyone sees), F2 (a column nobody can see at 1280), F4 (#395), F11 (#397), F23 (a nine-line name beside 679 empty pixels) and F14 (#398).

## 4. What already works

Worth keeping, and the rules in §5 follow them:

- Shared with's **"two names, then +9"** opens the rest in a popover. That's the right shape for a list of names; §5.3 makes it the rule.
- The app registration page's Rotation bindings table cuts a Key Vault secret's name to one line with the whole name in its tooltip, and the name links to the page that shows it whole.
- The Connections table, the Entra tenants table and the Email tabs collapse on a phone and don't scroll.
- The Team and app registration titles wrap rather than being cut.

## 5. The fixes

### 5.1 App registrations list (#395)

**Problem.** The row's name and its management Pill are on one line in a 219px column (F4 to F6). The Pill never shrinks, so the name does. Entra tenant and Team have fixed maximum widths of 128px and 96px. On a phone the card leaves the Team out, and names are one line (F7).

**Options.**

- **A. The Pill goes under the name, and so does the Entra tenant (recommended).** The name has its own line and wraps to two. Under it, one line: the management Pill, the "3 need attention" Pill when there is one, then in 12px the Entra tenant and the Rotation bindings hint ("Contoso · No Rotation bindings · 7 unmanaged"). The Entra tenant column goes; its filter stays. The Name column takes all the spare width, about 330px at 1280, so about 45 characters a line. The Team column is 170px and wraps to two lines. Every row is then two or three lines, about 56 to 76px, where today they're 43 to 75px.
- **B. A Management column.** The Pill gets a column of its own, which lines the Pills up. But a column costs 132px, so the name ends up narrower than in A, unless Entra tenant and Write access both go.
- **C. Only move the Pill under the name.** Keep every column. The name gets 219px, about 30 characters a line. Entra tenant and Team stay cut.

**Recommendation: A.** The name is what people scan for, so it should get the most room. The Entra tenant matters less on each row, and the filter above the table already narrows by it.

**On a phone (recommended with any of the above).** The name wraps to two lines. The line under it becomes "Entra tenant · Team", the Team a data link, or "Unclaimed" in words. Nothing else changes.

This applies to all three app registration lists: the master list, a Team's App registrations tab (which has no Team column) and an Entra tenant's (which has no tenant to show).

### 5.2 Key Vaults table (#396)

**Problem.** The Bindings cell is the count, then a Pill. The cell is right-aligned, so the Pill takes the right edge and pushes the count left (F8).

**Options.**

- **A. The Pill goes before the count (recommended; the owner's suggestion).** The count is the last thing in the cell, so every count ends at the same edge.
- **B. A column for failing.** "8" in a Failing column of its own. It lines up too, but it spends a column on what is empty in most rows.
- **C. The Pill under the count.** It lines up, and makes those rows taller.

**Recommendation: A**, and make it a rule for every numeric column (§6.2).

**With it, on a phone (F9).** Under 640px of table width the row becomes a block, as the Connections table's does: the name over its host, then the health and "8 failing" Pills, then one 12px line, "Fabrikam · All Teams · 48 Rotation bindings", the count a data link. The Entra connections table on the Connections tab does the same (F27).

**Shared with (F10).** One name on one line, cut if it's long, then "and 10 more Teams", which opens the popover it opens today. Two long names took three lines.

### 5.3 "N Teams set their own" (#397)

**Problem.** Under each unlocked default, the help names every Team that sets its own value. With 64 Teams that's 2,140 characters, three times on the page (F11, F12).

**Options.**

- **A. A count that opens a dialog (recommended).** The help says "64 Teams set their own, 6 of them Locked." The count, "64 Teams", has the dotted underline of "more here" and opens a `Dialog`: "Teams that set their own Lifetime", with "The Organization default is 180 days." under it; a search field, "Team name contains…"; a `ListStatus` ("**64** Teams · 6 Locked", or "**3** of 64 Teams · “commerce”"); and a `Table` that scrolls inside the dialog under a sticky heading: Team (a data link to that Team's Defaults tab), the value, and a lock with "Locked". One button, Close. On a phone the lock goes under the Team's name. With three Teams or fewer the sentence still names them, as links, and there's no dialog: "2 Teams set their own: Payments Platform (14 days) and Analytics (21 days, Locked)."
- **B. A link to the Teams list, filtered.** "64 Teams set their own" opens Teams filtered to them. It needs a new filter and a new column on a list that #390 to #394 are redesigning, and it takes the admin away from the form they're filling in.
- **C. Open in place.** A disclosure under the setting with a scrolling list. It keeps the admin on the page, but a 64-row list inside a settings row pushes the next settings away, and three of them can be open at once.

**Recommendation: A.** The admin is deciding whether to change or Lock a default. They need to see who it affects, without leaving the form and without the form moving.

The Teams come with the page's data already (the defaults' overrides), so the search filters them in the browser. If an Organization can have more Teams than that answer holds, the dialog needs a paged request instead; the builder should check the limit (§11).

**The same rule elsewhere.**

- **Locking.** Ticking a Lock lists what it clears in a warning `Callout`, one a line. With 64 Teams that's 64 lines. I didn't tick it, so this is from `direction.md`, not seen. Under the rule it lists five, then "and 59 more", which opens the same dialog.
- **Policy warnings (F13).** One warning per Entra tenant becomes one warning that names up to three: "The app management policies of 2 Entra tenants, Contoso and Northwind Traders, limit client secrets to 365 days, so they would refuse the allowed Lifetimes of 545 and 730 days. Allow only Lifetimes of 365 days or less, or ask an Entra admin to relax the policies." Tenants with different limits get a warning for each limit.
- **A Registered vault's bindings (F22).** The line under the table becomes "**48** Rotation bindings · 8 failing · 19 Teams", and "19 Teams" opens a popover of the Teams with their counts.

### 5.4 Long names (#398)

**Problem.** Each page handles a long name its own way (F3, F10, F14 to F21, F24 to F26): cut at a fixed width, wrapped without limit, or cut with nothing to show the rest.

**Options.**

- **A. Two lines, then cut (recommended).** A name wraps to two lines, then ends in an ellipsis. Two lines show about 90 characters in a 330px column, which covers nearly every real name whole, and a row is never more than one line taller than its neighbours.
- **B. One line, cut.** The densest. But names in this product differ at their ends ("… Importer EU", "… Importer (test)"), and one line cuts exactly that.
- **C. Wrap without limit.** Nothing is ever hidden. One 180-character name makes a nine-line row (F23), and the table can't be scanned.

**Recommendation: A**, with these parts:

- **The title is whole.** A page title wraps and is never cut, so there's always one place with the whole name. On a phone a Rotation binding's title, a Key Vault secret's name, is 18px rather than 22px (F26).
- **A `Name` component** (`web/src/components/ui/Name.tsx`) does the two lines, breaks an unbroken string to fit a box that has a width (in a table it widens the column unless the `Name` has a `min-w-*` and `anywhere`; as built, §7), and sets the tooltip only when it's cut. Pages stop setting widths on names.
- **A cut name is always one click from whole.** A name is cut only where it links to its page, or where the page it's on shows it whole. So the tooltip is a convenience, and a phone or a keyboard doesn't need it.
- **The name's column takes the spare width.** Other columns are as wide as what's in them.
- **Key Vault secret names** keep today's rule in the app registration page's table, and the Registered vault page's table follows it (F20, F21): one line with the whole name in its tooltip where the table is wide, three lines at most where it's narrow.

**Breadcrumb (F14, F15).** Today every crumb shrinks, and the open page's shrinks last, so the crumbs you can click are crushed to "C. / A…". Reverse it:

- A crumb you can click keeps its text, up to 26 characters, then is cut.
- The open page's crumb takes what's left and is cut first. The title under it has the whole name.
- On a phone the two last crumbs show, as now, and the parent keeps up to 60% of the bar, so there's always a way up.

**Binding page (F16 to F19).**

- **Header and Details rail.** Revised by the owner; see §5.8. The Key Vault secret row still goes from the rail, and the vault's name moves from the rail to the line above the title. The app registration is at most two lines, and its Team gets a row of its own, as a data link.
- **Client secrets tables**, here and on the app registration page. "Current of" then the binding's name: the name is a link on one line, cut. A cleanup error is two lines at most with the whole text in its tooltip, as a failed rotation's error already is.

**Overview, Notifications, audit log (F3, F24, F25).** Team and member names use `Name`: two lines, then cut.

### 5.5 Tables that scroll sideways (F1, F2, F27)

**Problem.** The Overview's Your Teams table is wider than the page at 1280px because its headings can't wrap, and on a phone it's wider than its container, which then doesn't stop the page scrolling.

**Options.**

- **A. Let headings wrap, and give the phone a block for each Team (recommended).** A numeric column's heading wraps to two lines, so "Expiring in 30 days, unmanaged" is 124px, not 208px, and the table fits at 1280 with room for the name. Under 640px of table width each Team is a block: the name, then "Team owner · 420 app registrations", then the counts as a two-column list with their labels.
- **B. Shorter headings.** "Expiring", "Unmanaged". Shorter than the cards above the table, which say it in full, so the two would disagree.
- **C. Leave it scrolling, and fix only the page.** One line of CSS stops the page scrolling. The table still hides To decide.

**Recommendation: A.** Also fix the container, so no table can widen the page whatever is in it.

**Your role.** In the mock the role moves under the Team's name as words, which gives the name about 380px. Keeping it as a Pill in its own column also fits once the headings wrap, with about 300px for the name, and matches the Teams list. Either works; decision 8. (Decided: under the name.)

### 5.6 Requests, To decide (F23)

**Problem.** The Request column, which holds the app registration's name, a Pill and the Team, is 176px. Requested by, which holds a person's name, is 679px.

**One option, recommended.** Give the spare width to Request. Requested by is 170px and Submitted 150px. The name is a `Name`, and the Pill and the Team go on one line under it. The nine-line row becomes three lines, and the table stops scrolling.

This is column sizing only. Pagination and search for Requests are #390 to #394; decision 9 asks whether this goes with them instead.

### 5.7 Small ones

- **Page descriptions (F28).** App registrations and Key Vaults each have two or three lines of what Lookout does. §3 says one line about the object, or nothing. Cut each to one line; the rest is already in the empty states. The owner settles the wording in the pull request.

### 5.8 Naming a Rotation binding: vault first (D7, revised)

**The owner's change.** "A team may manage 4 applications representing 4 different environments and write those values to 4 different key vaults, and the secret name may be the exact same in each of those 4 key vaults… The way people usually think about these objects is: what key vault is it in, and then what's the secret name? I prefer that order."

**The facts.** A Registered vault's name is unique in its Organization, and so is its URI, so "contoso-prod / test-secret" names one binding. A Key Vault secret's name is unique only within one vault: the index is on the Organization, the vault URI and the name, and a test says "The same name in another vault is fine." So four bindings named `test-secret` are allowed today. What's wrong is how they read: a title, a toast or an audit sentence that says only `test-secret` doesn't say which one.

**The binding's page.**

- **A. The vault on a line above the title (recommended).** Above the title, one line: "Key Vault" in `--fg-3`, then the vault's name, 500, a data link to its page for Organization admins and plain text for everyone else. A vault that isn't registered shows its host in mono and the outline Pill "Unregistered vault". Then the title, the Key Vault secret's name, with its state Pills. Then the line under it, "Rotation binding on Payroll API (prod)", which no longer ends "writing to …". So the page reads Key Vault, secret, then the rest.
- **B. A "vault / secret" title.** One heading, "contoso-prod / test-secret". It reads vault first too. But the two names can be 100 and 120 characters, so the title is often four lines; the vault can't be a link inside a heading without the heading becoming one; and the slash is what the breadcrumb, right above it, uses between crumbs.

**Recommendation: A.** The title stays the object's own name, and the vault sits where the eye starts. Both are in the page's one heading for a screen reader: the vault's line is inside the `h1`, as a dialog's `subject` is inside its heading, so it's heard as "Key Vault contoso-prod, test-secret".

**The rail.** D7's removal of the Key Vault secret row holds: the title has it. The Vault row changes rather than goes. Its name moves to the header, so the row becomes **Vault URI**, the URI in mono with the health Pill beside it for those who see health. The rail then repeats nothing the header says.

**Both names are whole on this page.** The vault's line and the title wrap and are never cut, at any width. That's the Names rule's "whole in the title", for both parts. On a phone the vault's line is 13px and the title 18px.

**Everywhere else a binding is named.** One form in a line of text, "contoso-prod / test-secret": the vault's name (or an unregistered vault's host), a slash with a space each side, the secret's name. One form in a table cell or a card: the vault on a 12px line above the secret's name.

| Where | Today | Can two `test-secret`s be told apart? | Recommended |
|---|---|---|---|
| Binding page, header | The secret's name; the vault in the sentence under it and in the rail | Only by reading down | Vault above the title (A) |
| Breadcrumb, binding page | "… / Payroll API / test-secret" | Yes: the header under it says the vault | No change. The crumb stays the secret's name: a slash inside a crumb would read as two crumbs, the crumb is cut first (D9), and the header is right under it |
| App registration, Rotation bindings tab | The secret's name over its vault's name | Yes, but secret first | Flip the cell: the vault on the 12px line above, the secret's name as the link under it. Two bindings of one app registration may share a name |
| App registration, Client secrets tab | "Current of test-secret" | No | "Current of contoso-prod / test-secret", a link, one line, cut |
| Registered vault page, bindings | The secret's name, beside its app registration | Yes: the page is the vault, and a name is unique in it | No change. The vault is the page |
| Key Vault connection page; Key Vaults' unregistered vaults | Vaults and counts, no binding named | Not needed | No change |
| Overview | Counts only ("114", "27 Broken"); no binding is named | Not needed | No change |
| Requests | Names app registrations and Teams, never a binding | Not needed | No change |
| App registration lists | "6 Rotation bindings · 1 rotating"; no binding is named | Not needed | No change |
| Audit log, a Team's and an app registration's Activity | "the Rotation binding test-secret of Payroll API (prod)"; the vault only where the binding is created or moved | By the app registration, when the four are on four app registrations. **Not** when one app registration has two | "the Rotation binding contoso-prod / test-secret of Payroll API (prod)", the pair the link's text. Creating and moving keep their own wording, which already names the vault |
| A binding's own Activity | The same sentences | Yes: it's the binding's page | No vault: the page says it |
| Toasts and the line above the table | "Repaired test-secret." | No | "Repaired contoso-prod / test-secret." |
| Dialogs | "Force a rotation of test-secret?", "Edit test-secret", "Repair test-secret" | No | The kind in the title and the pair as its `subject`, as §Dialogs already says: "Force a rotation" over "contoso-prod / test-secret". The paragraph under it uses the pair too: "writes its value to contoso-prod / test-secret" |
| Buttons' accessible names in a table | "Edit test-secret", "Write now to test-secret" | No: two rows of one table can have the same name | "Edit contoso-prod / test-secret" |
| Rotation news for screen readers | "test-secret: rotated" | No | "contoso-prod / test-secret: rotated" |
| Emails | Not looked at | Unknown | Decision 15 |

**Phone, and the Names rule.**

- On the binding's page both names wrap and neither is cut.
- In a table cell or a block, the vault is one line, cut, and the secret's name keeps its own rule: one line where the table is wide, three lines at most where it's narrow. A cell is at most four lines.
- In a line of text the pair wraps as text. Where it's one cut line, as in "Current of …", the vault is cut first and keeps at least 12 characters, as the secret's name is what the cell is about.
- A cut pair is always a link to the binding's page, which shows both whole.

**A component.** `BindingName` (`web/src/components/BindingName.tsx`) takes a binding and a form, `inline` or `stacked`, and is the only thing that writes the pair, so the order and the slash can't drift. `bindingLabel(b)` gives the same text for an `aria-label` or a toast.

## 6. Rule wording for `direction.md`

Exact text. Each is added to §3 in the slice that first uses it.

### 6.1 Names (a new section, after Links)

> ### Names
>
> A name a person chose can be 120 characters or more: an app registration, a Team, a member, a Key Vault secret, a connection. Every page has to stay readable when it is.
>
> - **Whole in the title.** A page's title wraps and is never cut, so there's always one place that shows the whole name. A mono title is 18px under 640px.
> - **Two lines everywhere else.** In a table, a list row, a card or a definition list, a name wraps to at most two lines and then ends in an ellipsis, with the whole name in its `title`. `Name` (`web/src/components/ui/Name.tsx`) does both, breaks a string with no spaces to fit a box that has a width, and sets the `title` only when the name is cut, by a pixel or more: one cut by less can show an ellipsis and no tooltip, which is why a cut name must be one click from whole. In a table a string with no spaces widens its column instead: for a name column in a table that can run short of room, put `min-w-*` on the `Name` and set `anywhere`. A Key Vault secret's name in a bindings table keeps its own rule (§Detail page layout).
> - **A cut name is one click from whole.** A name is cut only where it's a link to its page, or where the page it's on shows it whole. So nobody needs the tooltip, which a phone and a keyboard don't have.
> - **The name's column takes the spare width.** Other columns are as wide as their content. A name never gets a fixed or maximum width: ESLint fails on `w-*` or `max-w-*` with `truncate`, `text-ellipsis` or `line-clamp-*` outside `Name`, except on a `select` and its options.
> - **A Pill never shares a line with a name.** It goes on the line under it, or in a column of its own, so the Pill can't take the name's room.

### 6.2 Tables (added to the Tables paragraph)

> In a numeric column the number is the last thing in its cell, so every row's number ends at the same edge; a Pill about the number, such as "8 failing", goes before it, never after. A numeric column's heading wraps to two lines rather than widening the table. No table makes the page scroll sideways: a table wider than its container scrolls inside it, and a table that would scroll under 640px of its own width shows each row as a block instead, the name first, then its Pills, then one 12px line of the rest, or a list of its counts with their labels.

### 6.3 Counts that stand for a list (a new section, after Pills)

> ### Counts that stand for a list
>
> A sentence or a cell names at most three things. More than that is a count, and the count opens the list.
>
> - **In a sentence**, such as a setting's help: up to three are named, as links ("2 Teams set their own: Payments Platform (14 days) and Analytics (21 days, Locked)."). With more, the sentence gives the count and what matters about them ("64 Teams set their own, 6 of them Locked."), and the count is a **More here** link (§Links).
> - **In a cell**: one name on one line, then "and 10 more Teams" as a More here link.
> - **What it opens.** Up to 10, a popover listing them. More than 10, or anything with a second value to compare, a `Dialog` titled for the list ("Teams that set their own Lifetime") with a search field, a `ListStatus` and a `Table` that scrolls inside the dialog, and one button, Close.
> - **A list in a `Callout`**, one a line, shows five, then "and 59 more" as the same link.

### 6.4 Top bar (replaces "breadcrumb built from the route tree (each route's `staticData.crumb`)")

> breadcrumb built from the route tree (each route's `staticData.crumb`): a crumb that's a link keeps its text, up to 26 characters, and the open page's crumb takes what's left and is cut first, as the title under it has the whole name; under 860px only the last two show, the parent with up to 60% of the bar

### 6.5 App registration lists (replaces three sentences of that paragraph)

Replace "hints at its Rotation bindings on a 12px line under the name", "beside the name's own Pill where the list is at least 1100px wide, else after that line, and on a phone among the Pills under the name" and "There's no column for them." with:

> has its name on a line of its own (§Names), and under it one line: its management Pill, the danger dot Pill "3 need attention" when some do, then in 12px its Entra tenant and its Rotation bindings ("Contoso · 6 Rotation bindings · 1 rotating"). There's no column for the Entra tenant or the bindings. On a phone the Pills go on a line of their own, under "Entra tenant · Team", the Team a data link, or "Unclaimed".

And remove, from Names, the exception for the App registration lists' Entra tenant and Team (slice 1, as built), as the Entra tenant goes under the name and the Team column is 170px and wraps to two lines (§5.1 A).

### 6.6 Naming a Rotation binding (a new paragraph in §Detail page layout, before "A **Rotation binding's page**")

> A Key Vault secret's name is unique only within its vault, so a **Rotation binding is named by both, vault first**, wherever its vault isn't already in view. In a line of text, a toast, a dialog's `subject`, an audit sentence or an accessible name it's "contoso-prod / test-secret": the Registered vault's name, or an unregistered vault's host, then the Key Vault secret's name (`BindingName`, and `bindingLabel` for plain text). In a table cell or a block, the vault is a 12px `--fg-2` line, one line, above the secret's name, which is the link. On a Registered vault's own page, and in a binding's own Activity, the name alone is enough. The breadcrumb's crumb is the secret's name alone, as the header under it names the vault.

And in "A **Rotation binding's page** is a detail page", replace "the Key Vault secret's name with its state `Pill`s (and, for Organization admins, a warning dot "Vault failing"), a line linking to its app registration" with:

> above its title, inside the same heading, "Key Vault" (`--fg-3`) and the vault's name (500; a data link for Organization admins; an unregistered vault's host in mono with the outline `Pill` "Unregistered vault"); then the title, the Key Vault secret's name, with its state `Pill`s (and, for Organization admins, a warning dot "Vault failing"); then a line linking to its app registration. Neither name is cut on this page. The rail's Details have no row for either name: they start with Vault URI, in mono, with the vault's health

## 7. Build order

One pull request each, in this order. Slice 1 is needed by the rest; after it, 2 to 8 don't depend on each other, and 9 follows 7.

| # | Slice | Issue | What changes |
|---|---|---|---|
| 1 | `Name`, and the scale test | #398 | `ui/Name.tsx`, its place in `/dev/components`, §6.1 in `direction.md`, the ESLint rule, and the no-sideways-scroll test of §8 with its known failures listed |
| 2 | Breadcrumb and titles | #398 | `Breadcrumbs.tsx` (§6.4); the mono title's size on a phone |
| 3 | App registration lists | #395 | The three lists' rows at 1280 and on a phone (§6.5), and removes direction.md's Names exception for Entra tenant and Team |
| 4 | Key Vaults tables | #396 | The number last (§6.2); the Vaults and Entra connections tables as blocks on a phone; Shared with |
| 5 | Defaults | #397 | The count and its dialog (§6.3); one policy warning; the Lock's list of five |
| 6 | Overview, Your Teams | #398 | Wrapping headings, the Team's `Name`, blocks on a phone, the container fix: `relative` on `Table`'s scroll box always (`web/src/components/ui/Table.tsx`; today only a stacked table's), so absolutely placed text in a cell, such as a share's `sr-only` words, is clipped by it and can't widen the page (F1). With it, the Overview's sideways scroll at 390px is 0 |
| 7 | Binding and vault pages | #398 | The binding page's header, Key Vault above the title, and its rail (§5.8, §6.6); both Client secrets tables; the Registered vault's bindings table and the line under it |
| 8 | Requests, audit log, Notifications | #398 | Requests' column widths; `Name` in Who and in From your Teams; the two page descriptions |
| 9 | Bindings named vault first, everywhere else | #398 | `BindingName` and `bindingLabel`; the Rotation bindings table's cell; "Current of"; toasts, dialogs and accessible names; the audit sentences (§5.8). After slice 7 |

Each slice removes its pages from the scale test's list of known failures, so the list is empty after slice 8, unless #391 and #414 are fixed too: a Team's Members, Team members' choices and Email deliveries are in no slice. Slice 9 may need the API to give each audit entry its vault (§11); if so, that's a server change in the same pull request.

### As built: slice 1

**What `Name` does** (`web/src/components/ui/Name.tsx`):

1. It wraps a name to two lines, or the `lines` given (1, 2 or 3), and ends it in an ellipsis. One line is `truncate`, cut where it runs out of room; a one-line clamp would cut at the last whole word, so "Payments Platform" would read "Payments…". `whole`, for a page's title, never cuts.
2. It breaks with `overflow-wrap: break-word`, so a table can't squeeze a name narrower than its longest word, and a string with no spaces still breaks to fit a box that has a width. A table cell with a `min-w-*` of its own passes `anywhere`, so a string with no spaces breaks inside the cell instead of widening the table: the Overview's Team and the Teams list's name do.
3. When what it renders is one element and nothing else, such as a link, it cuts that element, not the box around it. A box that cuts is `overflow: hidden`, which clipped the link's focus ring and scrolled by 2px when the link took focus. The element is as wide as its text, up to the box, so the focus ring and what can be clicked end where the name does. It's decided from what's rendered, again after each render with new children and before it's painted.
4. It sets the browser's tooltip, `title`, to the name as it's seen, without words only a screen reader hears or an icon's, while the name is cut: while what's cut has `scrollWidth > clientWidth`, or `scrollHeight > clientHeight + 1`. It checks again when its box resizes, when its text changes, and once the fonts have loaded.
5. The tooltip is a convenience, sure from a pixel over. Those widths are whole pixels, so a name cut by less than a pixel can show an ellipsis and no tooltip. A finer check was built first and dropped: it measured text to 1/128 of a pixel, and still failed in CI, as Chromium on Linux and on macOS draw the same text a fraction of a pixel apart. A cut name is always one click from where it's whole (§5.4), so nothing is lost.

**Where it's used:**

- **Three cells met the rule already**, so slice 1 makes them `Name`s: the Team on the Overview's Your Teams, and Entra tenant and Team on the App registration lists. The Overview's Team has `min-w-48`, as wide as the maximum it had, as that table is wider than the page (F2), and breaks `anywhere`, so a Team's name with no spaces breaks inside it. **On the App registration lists, an exception to the Names rule until slice 3 (#395) changes their rows:** Entra tenant and Team keep their widths from before, one line at `w-max max-w-32` (128px) and `w-max max-w-24` (96px). The list's Name column is `w-full max-w-0` and squeezes every other column to its narrowest, so with two lines and no maximum, "Payments Platform" read "Payments…" and "Contoso Production" "Contoso…". Measured at 1280px: before, Entra tenant 73px and cut, Team 68px and cut, the Team with no spaces 68px; after, "Contoso Production" whole at 127px, "Payments Pl…" and the Team with no spaces cut at 96px, as before this branch. "Unclaimed" isn't a name: it's outside the `Name`, `whitespace-nowrap`, and never cut. The Teams list's name, a name column that ran short of room, is a `Name` with `min-w-48` and `anywhere`.
- **Not built yet:** the phone's line under an app registration's name still cuts its Entra tenant with `block truncate` and always sets its `title` (slice 3). Of the Names rules in direction.md, the 18px mono title under 640px is slice 2's, and "A Pill never shares a line with a name" slice 3's.
- **The ESLint rule** fails on one class string with a width or maximum width, `w-*` or `max-w-*`, and `truncate`, `text-ellipsis` or `line-clamp-*` (`line-clamp-[N]` too), in either order, and either with `!` for important. It leaves out `full`, `none`, `0`, `auto`, `fit`, `min`, `max`, `screen`, `px`, `dvw`, `svw` and `lvw`, which aren't a width of a name's own, and a `<select>` and its options, which show one line and aren't a name's place: the filter chips on App registrations and the audit log. A `Name`'s own `w-max max-w-24` has no cut in its class string, so it passes: the rule can't see what `Name` cuts, and the exception below is stated in direction.md rather than in the rule. Whether the rule should catch a `max-w-*` on a `Name` too is #418, for the owner.

**Its tests:** unit tests in `Name.test.tsx`, that a name that fits has no title, a cut one has, resizing adds and removes it, and the clamps and breaks; and in `components.spec.ts`, against the gallery, that two lines and then a cut hold in a narrow and a wide box, that a one-line name 2px short has its title and loses it when it fits again, with words only a screen reader hears too, and that a link's focus ring isn't clipped.

**The scale test:**

- **The scale test** (`web/e2e/scale.spec.ts`) seeds a 100-character Team, another of 100 characters with no spaces (words joined by underscores, which aren't a place to break a line), a 123-character Key Vault secret name in a Registered vault, 64 Teams with their own Lifetime (6 Locked), a claim request and an Invitation through the API. The fake Graph's app registrations and the fake sign-in's people have fixed names, so the test swaps them in the API's answers on their way to the page: app registrations for 180 characters, one with no spaces, and the member for 100. It loads 32 routes and tabs as Avery, at 1280px and 390px. Not the Account page nor the three Platform pages: they list every Organization, operator and audit entry the other end-to-end specs make in the same database, so they differ from run to run, and none has a search to show only this run's.
- **It runs in the pinned Playwright container's browser**, in a `scale` project, as the screenshot tests do. A row's height depends on the fonts, and the mono font is the system's: on macOS the Client secrets table had a 125px row, and 109px on Linux. `mise run test:e2e` starts the container for it, in CI's shards too.
- **Its list of known failures** is keyed by page, problem and table, so a second table breaking on a listed page isn't hidden. Measured in the container, it has 15 entries on 11 pages: 13 at 1280px, and two at 390px. At 390px, Notifications: a Team's name with no spaces in From your Teams makes the page scroll sideways (F25). And the Overview (F1): a Team with unmanaged client secrets shows its share with `sr-only` text, which is absolutely placed, and the table's box, which isn't positioned, doesn't clip it, so it widens the page; the test sees it once the Team with no spaces claims an app registration. Three entries aren't findings in §3, and are #414's: Team members' choices on a Team's Notifications tab (a table that scrolls sideways and a row over 120px), and a delivery's subject on Email, Deliveries (a row over 120px), hold a whole long name. A Team's Members (F30) is #391's. So the list isn't empty after slice 8 unless #391 and #414 are fixed too. Three rows are 124px and one table scrolls by 9px, close to the limits; in the container they measure the same each run.
- **On the Account page**, seen once and not in the test, the row of an Organization names every Team the member owns, so a Team owner of 65 Teams has a 1,118px row (§6.3's rule fits).

**CI:**

1. The Playwright tests run in four e2e shards, not three, as the owner decided. `mise run ci:shard-seconds RUN...` times each file from a few recent CI runs' results and writes `web/e2e/shard-seconds.json`:
   1. In each run, add up every attempt of every test of the file, over the shards.
   2. Take the most any run took.
   3. Multiply by 1.25, and round. Runners differ, by up to 1.8 times on the same tests, and a file's tests change between runs: the quarter more and the shards' 20 minutes cover that.
2. A file runs whole, so `components.spec.ts`, the gallery's, has a shard of its own: it took 12.9 minutes in PR #441's run, and the other three 9.6, 7.8 and 9.6. It grows with every component, so a shard has 20 minutes, not 15. Splitting it is #433.
3. That shard runs only the gallery's projects, which run against a Vite dev server of their own, so it starts no Compose stack.
4. CI runs each night at 07:17 UTC on `main`, every job, but only on a night a commit landed on `main` in the last 25 hours (`mise run ci:main-changed`, in the `changes` job). On a quiet night only `changes` and `test-go` run, for seconds each, and the run passes; `secret-scan` is skipped too, as `main` is the tree its pull requests scanned. A re-run of a night's run, and a run started by hand, run everything.
5. `mise run test:shell` runs the CI helpers' tests again in bash 3.2, macOS's `/bin/bash`, where `/bin/bash` is that, and `mise run lint` fails on `mapfile` or `readarray`, which bash 3.2 doesn't have.

**direction.md** gets §6.1, with its words on a string with no spaces, the tooltip from a pixel over, and the ESLint rule changed to match what's built, and an instruction for a name column that can run short of room: `min-w-*` on the `Name`, and `anywhere`. The Page rules list Names among the rules to read.

### As built: slice 2

- **`Breadcrumb`** (`web/src/components/ui/Breadcrumb.tsx`) lays out the top bar's trail; `Breadcrumbs.tsx` builds it from the route tree, as before. Each crumb is a one-line `Name`, so a cut crumb has its whole name in its tooltip. A crumb you can click is at most `26ch` wide, the CSS for 26 characters; the open page's crumb is `flex-1` from nothing, so it takes what's left and no more, and is cut first. Where even the crumbs you can click don't fit, as between 860px and about 1000px with long names, the open page keeps `6ch`, so the trail doesn't end in a slash, and the links are cut after it. The breadcrumb's `nav` fills the bar, so under 860px the parent's 60% is of the bar.
- **The title.** No page had a mono title: the Rotation binding's title, the Key Vault secret's name, was the sans title font, as in the mock. So the rule is for a title that's an identifier: `PageHeader`'s `identifier` breaks it anywhere and makes it 18px on 24px under 640px. Only the binding's page sets it. direction.md says so in Names and in the type scale, in place of "a mono title".
- **The scale test** had no known failures of this slice's: F14, F15 and F26 are about a crumb's width and a title's size, which it doesn't measure. A second test in it opens the Rotation binding's page with the long names: at 1280px the two short crumbs are whole, the 180-character app registration's is cut after at least its first 26 characters, with its tooltip, and the open page is cut and wider than it; at 390px only the parent, a link, and the open page show, the parent with 50% to 60% of the bar, and the title is 18px (22px at 1280px). The gallery's Breadcrumbs, in three bars, are checked in `components.spec.ts`.

### As built: slice 3

**The row** (`web/src/pages/org/AppRegistrationsPage.tsx`), on the three App registration lists, is §5.1 A and §6.5:

- **The name** is a `Name` of two lines around its link, with `anywhere`, so a name with no spaces breaks inside the column; the cell keeps its own `min-w-52` (`min-w-34` on a phone), as its padding differs there. The link no longer always has a `title`: the `Name` gives one while the name is cut.
- **The line under it**, at 1280px: the management Pill (and its +N), "3 need attention" when some do, then in 12px the Entra tenant and the Rotation bindings hint. Each is an item of one wrapping flex line, and the hint's own box is `display: contents`, so its parts are items too and pack after the tenant as words would; the spaces between them are still in the text a screen reader reads. The "·" after the tenant is CSS generated content (`data-after`), so the tenant's tooltip doesn't have it. The 1100px rule for "3 need attention" is gone: it's always after the management Pill.
- **The Entra tenant is one line, cut**, a `Name` with `lines={1}`, here and on a phone, not two: the app registration's header has it whole, so §Names allows the cut, and a long tenant costs the row one line at most. As two lines, the mock's 72-character tenant made the longest row 137px at 1280px.
- **The Entra tenant column** is gone; its filter stays. **The Team column** is 170px: its `Name` has `min-w-37.5` (150px, with the cell's 10px padding each side) and `anywhere`, two lines, then cut. "Unclaimed" is outside the `Name`, as before.
- **On a phone**, under the name, "Entra tenant · Team" is two `Name`s on a wrapping line: the tenant, one line, then the Team's data link, or "Unclaimed", two lines at most, beside it when it fits and else on the next line. First built as one `Name` over both, a tenant of 37 characters or more at 320px (72 at 390px) cut the Team off entirely, and its link, still in the tab order, took focus unseen, with its ring clipped. Then the Rotation bindings hint on its own line, then the next expiry and the Pills, as in the mock. `block truncate` and the tenant's own `title` are gone. The Team isn't in the expanded row on a phone, as it's under the name.
- **A Team's list doesn't name the Team, and an Entra tenant's doesn't name the Entra tenant** (`AppRegistrationList`'s `within`). §5.1 says those lists have no Team column and no tenant to show; as built, both had them, so this slice takes them out: no Team column, nor the Team under the name or in the expanded row, on the Team's tab; no tenant on the line under the name on the Entra tenant's.
- **Unchanged:** the box column and the selection bar; the Team column from 940px of list width, and under that, down to 640px, the Team in the expanded row (§5.1 is silent there); the accessible names of the row's box, expander, links and buttons; the Client secrets column, a number alone in its cell, so D5 changes nothing here.

**Row heights**, measured in the pinned container's browser, on rows that differ only in name, Pills and claim, for an Entra tenant of 20 characters ("Contoso Customer IAM") and of 72 (the mock's "Fabrikam Loyalty Rewards Customer Identity (B2C, North America and EMEA)"); before, the tenant had a column of its own, so its length didn't change a row. The claimed rows' Team is the scale test's 100-character name. "Pill" has the management Pill alone; "claimed" adds "No Rotation bindings"; "attention" is Managed, "3 need attention" and "6 Rotation bindings · 1 rotating"; "Partially managed" adds "1 unmanaged" to that. The long name is 180 characters.

| Master list | 1280 before | after, 20 / 72 | 390 before | after, 20 / 72 | 320 before | after, 20 / 72 |
|---|---|---|---|---|---|---|
| Short name, Pill | 47 | 64 / 82 | 86 | 86 / 102 | 114 | 130 / 130 |
| Short name, claimed | 59 | 82 / 100 | 104 | 141 / 141 | 132 | 169 / 169 |
| Short name, attention | 85 | 100 / 100 | 132 | 169 / 169 | 176 | 218 / 218 |
| Long name, Pill | 47 | 85 / 103 | 86 | 107 / 123 | 114 | 151 / 151 |
| Long name, claimed | 59 | 103 / 121 | 104 | 162 / 162 | 132 | 190 / 190 |
| Long name, attention | 85 | **121 / 121** | 132 | 190 / 190 | 176 | 239 / 239 |
| Long name, Partially managed, attention | — | **121 / 121** | — | 239 / 239 | — | 239 / 239 |

| A Team's tab, 1280px (a 216px Name column) | before | after, 20 / 72 |
|---|---|---|
| Short name: Pill, claimed, attention | 59, 77, 103 | 82, 100, 100 |
| Long name: Pill, claimed, attention | 59, 77, 103 | 103, **121**, **121** |
| Long name, Partially managed, attention | — | **163** |

- **At 1280px** the Name column is 318px, from 279px; the Team column 170px, from 116px. The plainest row is 64px, not the 56px §5.1 estimated: a 20px name line, a 2px gap, a 22px Pill and the cell's 18px of padding. The before rows were one line because the name was cut to one, at about 30 characters.
- **The tallest at 1280px** is a 180-character name, two lines, then the Pills, then the tenant and bindings, which take two lines more when they don't fit beside the Pills: 121px, within these lists' 130px (D1, below). **Over it:** on a Team's tab, whose Name column is 216px, a 180-character name that's Partially managed with "3 need attention" is 163px, as its two Pills and its bindings each take two lines. The scale test's fixture has no such row, so it doesn't see this.
- **On a phone** the Team takes a line or two of its own when the tenant leaves it no room, as the 100-character Team does here; with a short tenant and Team, "Contoso · Payments" is one line.
- **Sideways:** no list scrolls sideways, nor its page, at 1280, 390 or 320px, before or after.

**D1, decided by the owner on 2 Dec 2026, after seeing it built:** keep this layout, and let the three App registration lists' rows reach 130px, as the name, its Pills and the line under it take up to five lines; most rows are 64 to 100px. direction.md says so in the lists' paragraph. §5.1 B, a column, isn't built.

**Decided after slice 8, by the owner on 2 Dec 2026 (#496):** names in an audit sentence stay whole, and the audit tables, the audit log, an app registration's Activity and a Team's Activity, get a row limit of their own, 150px, as these lists have 130px. direction.md says so in Lists and search. At 1280px the audit log's tallest row is 145px and an app registration's Activity's 124px, so the scale test's entries for them came out of `knownFailures`. A Team's Activity is a stacked table there, 580px wide beside the Team page's rail, and its tallest row is 231px, so it stays a known failure of #496.

**The scale test** had no known failures on these lists, so none is removed. Its fixture is more realistic now: the Entra tenant's name is "Contoso Customer Identity" and the run's suffix, 38 characters, and HR Portal, claimed by the Team with the long name, is answered as having 6 Rotation bindings, 3 needing attention (its one real binding can't fail on cue). Two rows are 121px at 1280px, on App registrations (the 180-character name with no spaces, Partially managed) and on a Team's App registrations (HR Portal, with "3 need attention"): over the 120px of other tables, and within these lists' 130px. The test reads each page's limit from `tallestRowOn`: 130px for App registrations, a Team's App registrations and an Entra tenant's App registrations, a tab the test now loads too, and 120px everywhere else. It isn't a `knownFailures` entry.

**Tests:**

- **Unit** (`AppRegistrations.test.tsx`): the columns at each width, with no Entra tenant column; on a phone, the tenant, one line, with its drawn "·", then "Unclaimed", each a `Name`; the Pills never inside the name's `Name`; "3 need attention" after the management Pill at every width; the line under the name is the Pills, the tenant, one line, with its "·", then the bindings, last; no "·" where nothing follows the tenant; a Team's list has no Team column and no Team in the row or in its expanded row, wide, at 700px (the Team's tab at 1280px) and on a phone. `EntraTenantPage.test.tsx`: an Entra tenant's list has the Team column and no tenant in its rows.
- **e2e** (`scale.spec.ts`), with the long names, Payroll API's 60 characters and a 49-character tenant: at 1280px no Entra tenant column; the 180-character name is two lines and cut, with its whole name in its tooltip and none on its link; the 60-character name is whole with no tooltip; the Pills and the tenant, one line, under the name; the Team column 170px, the 100-character Team two lines at most, with its tooltip; the accessible names as they were. At 390 and 320px the tenant, one line, then the Team's link, focused from the keyboard with its ring unclipped, or "Unclaimed", whole, over the Pills. A Team's list and an Entra tenant's at 1280 and 390px leave themselves out, a Team's expanded row too. Nothing scrolls sideways. `master-list.spec.ts`'s 1280px test checks a name over one line of Pills and tenant, rather than one line, and `bindings.spec.ts` the "need attention" Pill under the name at every width.

### As built: slice 4

- **The number last.** The Key Vaults table's Bindings cell is the "8 failing" Pill, then the count, so every count ends at the cell's right edge; "3 more as an unregistered vault" stays on its own 12px line under them, and now wraps, so it doesn't widen the column: Shared with's 192px (below) made the table 32px too wide at 1280px in the pinned container's browser, with that line and "Checked Nov 17, 2026, 9:41 AM" in the Health column, and the screenshot test now checks the table doesn't scroll sideways there. Measured with a 100-character vault, connection and Team, at 1280px: before, the counts' right edges were 79px apart (1158px and 1237px) and the rows 124px and 119px; after, both end at 1237px and the rows are 77px. No other table had a Pill after its number. *Since #491, failing counts the bindings that reach the vault unregistered too, so while there are any the Pill says of how many in all, "8 of 51 failing", as the count beside it is of those on the vault alone.*
- **Blocks on a phone.** The Vaults table and the Entra connections table do what the Connections table does: under 640px of the table's own width (`useWidth`, not `Table`'s `stack`), each row is one cell. A vault's block is its name over its host, then its health Pill and the "8 failing" Pill, then two 12px `--fg-3` lines where the mock has one: the connection, a data link, as a one-line `Name`, then "11 Teams · 48 Rotation bindings", the count a data link named as at 1280px ("48 Rotation bindings on Payments production"), and "No Rotation bindings" in words when there are none. On one line, a 100-character connection wrapped to three at 320px, so the line was four. "3 more as an unregistered vault" is a third 12px line, when there are some. The connection's kind ("Key Vault connection") isn't shown on the phone, as in the mock: it's `sr-only` text after the connection's `Name`, so a screen reader hears it as it does under the name at 1280px. It's outside the cut line, as text that's absolutely placed at the end of a cut line would sit where the uncut line ends and widen the page (F1). direction.md's Connections paragraph says so, as an exception to "with its kind in words". An Entra connection's block is its name over its client ID, then its write mode Pill, then a 12px line of what uses it. At 390px, before: the Vaults table 782px wide in a 356px box, scrolling by 426px (161px rows), and the Entra connections table 457px, scrolling by 101px (177px row); after: both 356px, scrolling by 0, the page by 0 (rows 161px and 140px, and 161px). At 320px neither scrolls either.
- **Shared with (F10).** One Team, a `Name` of one line, cut, then "and 10 more Teams" on the line under it, a More here button that opens the popover the "+9" did, now listing the other ten. Its accessible name is "and 10 more Teams: …" with their names, as "+9 more: …" was. The Team's `Name` has `contain-inline-size`, so the column is as wide as its own `min-w-48` (192px, the mock's 188px) and the name is cut to fit it, rather than the cut name widening the column to its whole length, which `truncate` alone does in a table. On a phone's 12px line it's "All Teams" in words (a Pill at 1280px), "No Team", or a count, "1 Team" or "11 Teams", a More here button whose popover lists them: a lone Team's long name in the line wrapped it like the connection's. Its cell needs a `min-w-*`, as `contain-inline-size` gives the name no width of its own; `SharedWith`'s comment says so. `SharedWith` is the Key Vault connection page's Vaults tab's too, so that table changed the same way, its column `min-w-48` as here; the Registered vault's page, which names every Team, didn't. The form is §6.3's "In a cell", which slice 5 added to direction.md with the rest of §6.3.
- **Names.** The vault's name, its connection's name and the Entra connection's name are `Name`s, two lines and then cut, as F10 asked. Before, with 100-character names, a connection's name took three lines.
- **direction.md** gets §6.2 whole, in Tables, and a sentence on the Entra connections table on a phone. Of §6.2, the headings that wrap and the scroll box that holds what's absolutely placed are slice 6's: neither table here has a numeric heading of more than one word.
- **The scale test** had no entries of this slice's in `knownFailures`, so none came out. It checks a table's sideways scroll only at 1280px, where the Key Vaults tables didn't scroll, and at 390px only the page's, which the table's own box kept from scrolling: F9 and F27 are a table scrolling inside its box. `key-vaults.spec.ts` checks those instead, at 1280px, 390px and 320px, with axe in both themes, with the API's answers changed to long names, 11 Teams and failing bindings.
- **Left alone:** the Unregistered vaults table, under the Vaults table, still scrolls sideways at 390px; the Entra connections table's Used by still names two vaults and "+N" (§6.3's "In a cell" would make it one); neither was in this slice.

### As built: slice 5

**The count and its dialog** (§5.3 A, §6.3).

- Under each unlocked default, `TeamsSetTheirOwn` (`web/src/components/DefaultsLists.tsx`) names up to three Teams, each a data link to its Defaults tab: "2 Teams set their own: Payments Platform (14 days) and Analytics (21 days, Locked)." Four or more are "64 Teams set their own, 6 of them Locked.", or "… set their own." with none Locked, and "64 Teams" opens the dialog.
- **`ListDialog`** (`web/src/components/ListDialog.tsx`) is §6.3's dialog, and **`CountButton`** the More here count that opens it, the colour and size of the words around it with the dotted underline. A count's accessible name starts with what it shows and says which list, as two settings can each have "64 Teams": "64 Teams that set their own Lifetime", "12 Entra tenants whose policies limit client secrets to 365 days". The dialog is `Dialog` with `fill`, its fields a column that takes the height left between the title and Close, with a `SearchBox`, a `ListStatus` and a `Table` of up to 24rem that gives way to the window's height, down to a row or so (`min-h-24`). So the table scrolls inside the dialog under its sticky heading while the search, the count and Close stay in view, even on a phone on its side (844×390). In a window too short even for that, as a small phone on its side (568×320), the fields between the title and Close scroll, so nothing runs under Close. And one button, Close. Its search narrows the rows as it's typed, by the one search's rules (`matches` in `web/src/search.ts`); the `ListStatus` counts the search the box settles on, 150ms after the last key, so a screen reader doesn't hear it at every key. It's in the component gallery's Overlays.
- **"Teams that set their own Lifetime"**: "The Organization default is 180 days." under the title; "Team name contains…"; "**64** Teams · 6 Locked", or "**3** of 64 Teams · “commerce”"; Team, the setting's name ("Lifetime", "Rotation threshold") right-aligned, and Lock, a 12px lock and "Locked". Under 640px of window the Lock column is hidden and "Locked" goes under the Team's name. The Team is a `Name` with `min-w-32` and `anywhere`, as a name column that can run short of room.
- **Escape** first empties the search, then closes, and focus goes back to the count. `Dialog` leaves an Escape in a search box with text to the box, as it already did for a combobox; direction.md's Dialogs say so.
- **It only reads.** The Defaults page's one Save and the question on leaving are as they were: a Team's link in the dialog, with a change unsaved, asks "Leave without saving?", and Keep editing comes back to the dialog.

**The Lock's list of five.** The warning `Callout` a Lock opens (`LockClears`) lists five, one a line, then "and 59 more", which opens a `ListDialog` of everything the Lock clears.

**One policy warning.** `policyCaps` (`web/src/rotationPolicy.ts`) says each passwordLifetime limit the defaults break once, for every Entra tenant whose policy sets it, strictest first, so tenants with different limits get one each. With one tenant it's `validateDefaults`'s message, word for word, which a test holds it to. With two or three it names them: "The app management policies of 2 Entra tenants, Contoso and Northwind Traders, limit client secrets to 365 days, so they would refuse the allowed Lifetimes of 545 and 730 days. Allow only Lifetimes of 365 days or less or ask an Entra admin to relax the policies." Its fixes are joined as the single message's are, with no comma, where §5.3's example has one. With more, "4 Entra tenants" is a count: a popover of their names up to 10, a `ListDialog` past that. `validateDefaults`, which the API's rules and the shared vectors hold, still gives one violation for each tenant; only the page groups them, and of a refused Save's violations, those that are exactly what `validateDefaults` says of a tenant the page knows are left out, so a limit isn't said twice; one for a tenant only the API knows yet stays. The page adds "Until then, Rotation bindings in those Entra tenants can’t use the longer Lifetimes." to a warning, "that Entra tenant" for one.

**Where the design was silent, or I departed from it:**

1. **Four to ten Teams open the dialog too**, not a popover: each Team has a second value to compare, its days, which §6.3 gives to the dialog.
2. **"The Organization default is 180 days."** is the default as saved. A changed, unsaved Lifetime in the select doesn't change it.
3. **The search box is at most 320px wide** inside the 480px dialog, as `SearchBox` is everywhere at 640px and up; the mock's is the dialog's width. The dialog is `Dialog`'s 480px, not the mock's 520px.
4. **With a search, the `ListStatus` says only the search**, "**3** of 64 Teams · “commerce”", without "· 1 Locked", as in the mock. Nothing matching is one row: "No Team matches “qzx”."
5. **The Lock's dialog**, which §5.3 calls "the same dialog", is titled for its list, as the Callout's list is named: "Team defaults and overrides the Lock clears", or "Overrides the Lock clears". Its search is "Name contains…", over a Team's name, a Key Vault secret's name and its app registration's, and it's labelled for what it looks in: "Search Teams, Key Vault secrets and app registrations", naming only those there are, as the other list dialogs' "Search Teams" and "Search Entra tenants". Its first column is "Team", "Rotation binding" or "Team or Rotation binding": a Team's name links to its Defaults tab, with "Team default" under it when there are both kinds; a binding's Key Vault secret's name links to the binding's page, with "Rotation binding of Payroll API" under it, as the Callout's lines name a binding today (slice 9 adds its vault); a binding without a Key Vault secret's name is the link "Rotation binding of Payroll API", once. Then the setting's name heads the days, or, when one press Locks two settings, a Setting column and "Value". The Lock column is there when a Team Locks its value. The count is "**64** Team defaults · 6 Locked", "**12** overrides" or "**76** Team defaults and overrides".
6. **Five or fewer are all listed**; six are five and "and 1 more", as the rule says five.
7. **Grouping applies to the errors too.** When the Lifetime changes, the policy checks are errors that block Save, not warnings, and they're grouped the same way, "so they would refuse a Lifetime of 545 days. Choose a Lifetime of 365 days or less or ask an Entra admin to relax the policies."
8. **The Entra tenants in a warning are plain names**, as in §5.3's example, not links: the page knows them by their policies, without their IDs.
9. **`Setting`'s errors and warnings** may be more than text, so one can hold a count that opens a list.
10. `teamsThatSetTheirOwn` in `labels.ts`, a string, gave way to the component; `overrideFieldName` gives a setting's name.

**How many Teams the overrides' answer holds (§11).** `GET /defaults/overrides` isn't capped: its queries have no `LIMIT`, and `maxItems: 100000` in `openapi.yaml` is only a schema bound. So it holds every Team's values, and filtering in the browser is right for this slice. It's one of the lists accepted unpaged on 2 Dec 2026, as it grows with the Teams, which are few (`listlimits_test.go`); paging the dialog waits until that hurts.

**The scale test.** No entry in `knownFailures` was this slice's: it measures sideways scroll and row heights, and the Defaults page had neither problem; its wall of text (F11, F12) isn't measured. A third test in `scale.spec.ts` uses its 64 Teams: at 1280px, 390px and 320px the sentence, the dialog's status, its 64 rows, that the dialog fits the window, its table scrolls down and not sideways under a heading that sticks, where "Locked" goes, the search and a Team's link, and Escape's focus; axe on the open dialog in both themes; then the Lock's five and "and 59 more", and the question on leaving from a link inside that dialog.

**Measured** in the pinned container, on the scale test's Organization (64 Teams with their own Lifetime, 6 Locked):

| Width | The Lifetime's sentence, before | After | The page, before | After |
|---|---|---|---|---|
| 1280px | 2,826 characters, 432px tall | 41 characters, 16px | 2,369px | 1,953px |
| 390px | 1,344px tall | 32px | 3,997px | 2,685px |

The Organization has one Entra tenant with no policy, so no policy warning; the unit tests hold those.

**Screenshots.** `visual.spec.ts` has the dialog open over 64 Teams, one with a 100-character name, at 1280px and 390px in both themes (`defaults-teams-dialog-*.png`). The Defaults page's own screenshots didn't change: no Team in that sample sets its own. The gallery's eight changed for the count in Overlays, and `components.spec.ts` runs axe with its dialog open, searched and not.

### As built: slice 6

**The container** (F1). `Table`'s scroll box is `relative` always, not only a stacked table's. So text placed absolutely inside a cell, such as a share's `sr-only` words ("of 60 active"), is clipped by the box and can't widen the page. `@container` stays a stacked table's alone.

**Wrapping headings** (F2, §6.2). `Table` splits a numeric column's text heading in two at the space that makes the longer half shortest, and neither half breaks: "Expiring in 30" over "days, unmanaged". So the column is never narrower than that half, and the heading is two lines at most. Whether it's one line or two is the browser's table layout:

- **Beside a column that takes the spare width** (`w-full`), every other column is as narrow as it can be, so the heading is always two lines, at any width. That's visible today on the Overview's Your Teams, on Entra tenants ("App registrations"), and on the App registration lists' Client secrets, which wrapped already by a class of its own.
- **Otherwise** it's one line where the table has room, and two where it doesn't, as beside a long name. In the Teams that set their own default dialog, "Rotation threshold" and "Deletion-warning offset" are two lines beside a 100-character Team, and in the Delete Teams dialog "Rotation bindings" is one line beside short names and two beside a 100-character one. I looked at each at 1280px and 390px, the dialog at 480px and the Delete Teams table at its 430px: the halves are right-aligned over their values, and nothing looks wrong.

A heading of 10 characters or fewer stays one line ("To decide", "Bindings"), as two lines would save a few pixels only; so does one word, or a heading that isn't text. Its accessible name is the whole heading. §6.2's wording is already in direction.md's Tables paragraph, from slice 4.

**Your Teams** (`OrgHomePage.tsx`, §5.5 A, D8).

- **At 1280px**: Team, App registrations, Expired, unmanaged, Expiring in 30 days, unmanaged, Unmanaged client secrets, and To decide where the Account decides for any of its Teams. The Your role column goes: the role is a 12px `--fg-3` line under the Team's name, "Team owner" or "Team member", as in the mock. The Team's column is `w-full` and takes the spare width, so every other column is as narrow as its two-line heading or its count.
- **Under 800px of the table's width** (`useWidth`, as the Entra tenants table and slice 4's Key Vaults tables, which switch at 640px): one column, Team, and each Team a block. Not 640px: with To decide the full table needs about 725px with three-digit counts (the Team's 192px, each numeric column's two-line heading, their padding), and 752px, its border included, with five-digit counts ("99,999 · 100%") in every column. At 640px the table scrolled sideways between the two and hid To decide, as in a 960px window beside the sidebar, where it has 646px. As first built the switch was at 760px, which left about 8px; 800px leaves room for a few pixels more of a Pill or a column, or six-digit counts (#492). Beside the sidebar, the table has 800px from a 1,114px window. Its name; a 12px `--fg-3` line, "Team owner · 420 app registrations"; then a `dl` of the counts, each label (`--fg-2`) beside its count, right-aligned: Expired, unmanaged; Expiring in 30 days, unmanaged; Unmanaged client secrets; and To decide, only on a Team the Account decides for, as the mock has it.
- The Team's name is the `Name` it was (two lines, `min-w-48`, `anywhere`), in both layouts.

**Measured**, in the pinned container, on the scale test's Organization (ten Teams shown, a 100-character name and one of 100 characters with no spaces):

| Width | Your Teams, before | After | The page's sideways scroll, before | After |
|---|---|---|---|---|
| 1280px | 1,034px in a 966px box, scrolls 68px; To decide off the edge | 966px, doesn't scroll; Team 477px; headings 95, 91, 124, 100 and 79px | 0 | 0 |
| 390px | 1,034px in a 356px box, scrolls 678px | 356px, one column | 572px | 0 |
| 320px | 1,034px in a 286px box, scrolls 748px | 286px, one column | 642px | 0 |

At 1280px the tallest row is 77px (61px before): the name's two lines and the role under them. A block on a phone is up to 181px, so the page is about 1,030px taller at 390px (2,849px, from 1,817px), for ten Teams.

**Every other table.** I measured every table on the scale test's 32 routes at 1280px, 390px and 320px, before and after. The container changed none of them. The headings changed one: Entra tenants, at 1280px, whose name column is `w-full` too, so its "App registrations" is two lines (95px, from 121px), and the heading row 53px, from 37px. Members and a Team's Members moved a column by a pixel, which isn't a heading's doing: they have no numeric column. Elsewhere a numeric heading is one word, 10 characters or fewer, or already wrapped (App registrations' Client secrets, whose `whitespace-normal!` now changes nothing).

**Screenshots.** `visual.spec.ts` has Your Teams at 1280px and 390px in both themes (`overview-your-teams-*.png`), with a 100-character Team Avery owns and one she's a member of. The Organization answers that she's a plain member, so To decide is a count only on the Team she owns: a dash on the other at 1280px, and no To decide in its block at 390px. A positioned scroll box is a layer of its own in Chromium, so text inside it is drawn with slightly different antialiasing. Nothing moved, but the Key Vaults, Registered vault and Rotation binding pages' baselines changed past the tolerance. The 390px Registered vault page's changed throughout, as its table scrolls there.

**The scale test.** Both Overview entries are out of `knownFailures`: "Your Teams scrolls sideways" at 1280px (F2), and "the page scrolls sideways" at 390px (F1). A fifth test (slice 3's is the fourth), at 1280px, 1120px, 1110px, 960px, 390px and 320px, checks the Overview's Your Teams:

- neither the page nor the table scrolls sideways;
- the long names are two lines at most;
- that it's blocks exactly where the table has under 800px: the full table at 1120px (806px), blocks at 1110px (796px) and 960px;
- for the full table, each heading's lines, the role under the name, and that the Team's column is the widest, more than twice any other at 1280px;
- under 800px, one column, the role and app registrations line, the counts' labels, and that each count ends at the block's edge;
- axe in both themes, at each width.

**Where the design was silent, or I departed from it:**

1. **The two-line rule is in `Table`**, for every numeric column, not set on the Overview's: the rule is for every table, and widths in pixels, as the mock has, would depend on the font.
2. **A heading of 10 characters or fewer doesn't wrap.** The mock keeps "To decide" on one line.
3. **"1 app registration"**, singular, in the block's line. While the count loads, a placeholder then "app registrations", heard as "Counting app registrations"; if it failed, "– app registrations", heard as "Couldn’t count its app registrations". So a screen reader hears "Team owner · Counting app registrations", not "Loading… app registrations".
4. **Headings stay vertically centred**, as the mock's: a one-line heading beside a two-line one is in the middle of the row.
5. **Blocks under 800px of the table's width, not 640px**, which §5.5 and §6.2 say: under about 752px the full table would scroll, and 800px leaves room (above). §6.2 asks for blocks where a table would scroll under 640px; this table would scroll above that too, so it's blocks there as well.

### As built: slice 7

The owner decided D12 to D15 as recommended (§9): the vault on a line above the binding's title (§5.8 A), in a table the vault on a small line above the secret's name, in a sentence "contoso-prod / test-secret", and emails in an issue of their own.

**The binding's page** (`web/src/pages/org/BindingPage.tsx`, §5.8 A, §6.6).

- **`PageHeader`'s `above`** (`web/src/components/ui/Layout.tsx`) is a 13px line over the title, inside the `h1`: "Key Vault" in `--fg-3`, then the vault, `BindingVault` (`web/src/components/Bindings.tsx`): a Registered vault's name, 500, a data link for Organization admins and plain text for everyone else; or an unregistered vault's host in mono, with the outline Pill "Unregistered vault" once its Team has a Registered vault to bind to or needs one, as the rail said it before. It wraps, at `overflow-wrap: anywhere`, and is never cut. The title stays the Key Vault secret's name, `identifier`, so it's 18px under 640px, as slice 2 built it. It's in the component gallery's Layouts, with a 68-character vault name.
- **The heading's name** is "Key Vault contoso-prod test-secret", with no comma. A comma only a screen reader hears would have to be an element of its own, and browsers put the space around such an element differently, so the name would read "contoso-prod , test-secret" in one and "contoso-prod,test-secret" in another. The line is a block, so a screen reader still hears it as a line of its own. A space follows the line in the markup, which a browser drops at the start of the title's line, so the name doesn't run the two together where the line isn't a block, as in jsdom.
- **The title's Pills** follow the title's last line, as in the mock: with `above`, the `h1` is inline, its `above` line a block inside it, and the Pills an `inline-flex` span after it, about 10px after the title, a space with `word-spacing: 4px`, or at the start of the next line where the last line has no room, at the title's left edge, as that space collapses there. Laid out beside the `h1`'s box instead, they sat after the longer of the two lines, 86px after a short title, and under it with a long vault.
- **The line under it** is "Rotation binding on Payroll API (prod)", without "writing to …" and, as in the mock, without a full stop.
- **The rail's Details** start with Vault URI, the URI in mono, then the health Pill for Organization admins. No Key Vault secret row and no Vault row. App registration is a `Name`, two lines at most, and the Team has a row of its own, a `Name` with a data link to its page. The rest is as it was.
- **The Client secrets table**: a cleanup's error is two lines at most (`line-clamp-2`), with the whole of it in its `title`, as a failed rotation's error already is.

**The app registration's Client secrets tab** (`web/src/pages/org/AppRegistrationPage.tsx`). "Current of" and "Superseded of" the binding's Key Vault secret: the name is a one-line `Name` around its link, so it's cut, with its `title`, and the link goes to the binding's page, where it's whole. Its line is `w-0 min-w-full`, so a long name doesn't widen the column. A cleanup's error, a binding's or an Expired client secret's, and the warning that Lookout can't tell yet, are two lines at most with the whole text in its `title`.

**The Registered vault's bindings** (`web/src/pages/org/RegisteredVaultPage.tsx`).

- **The line above the table** is "**48** Rotation bindings · 8 failing · 19 Teams · 3 unregistered". "8 failing" is the vault's `failingBindingCount`, those on it that are failing, and only when there are some. Up to three Teams are named, each a data link to its page, with its count: "Payments 38 · Platform 3". With four or more, "19 Teams" is a `CountButton` that opens a `ListDialog`, "Teams with Rotation bindings on this vault": "Team name contains…", Team (a `Name` with `min-w-32` and `anywhere`, a data link) and Rotation bindings, right-aligned. Its accessible name is "19 Teams with Rotation bindings on this vault". "3 unregistered" stays last, as before, so the parts still add up to the count. With no Team on the vault, as when every binding reaches it unregistered, there's no Teams part.
- **The table, 860px wide or more** (`useWidth` on the table's box), keeps its four columns. The Key Vault secret is a one-line `Name`, cut with its `title`, in a column of 36% (`w-[36%] max-w-0`), as the app registration page's table gives its name 42%. The app registration is a `Name` with `min-w-44` and `anywhere`, and the Team a `Name` with `min-w-28` and `anywhere`.
- **Narrower, each binding is a block** in one column, "Rotation binding": the Key Vault secret, a three-line `Name`; its state Pills and `BindingStateLine`; its app registration, a `Name` in 12px; then "Entra tenant · Team" in 12px `--fg-3`, the Team a data link, on one line, a one-line `Name`, cut, as slice 4's blocks cut theirs: the Team links to its page, and the Entra tenant is on the app registration's. So the table doesn't scroll sideways on a phone (F21), and with the scale test's names a block is 169px at 390px and 320px, where a wrapping last line made it 217px at 320px.

**direction.md.** Page header gets a line on `above`. Detail page layout gets §6.6's second part, word for word, in place of the binding page's old header. It's joined to the rest of that paragraph with "Every action is in the header:", where it read ", and every action in the header:", as §6.6's text ends in a sentence. It also gets a sentence on the Registered vault page's count and table and on the Client secrets tables, and the vault paragraph's "above its vault URI" becomes "above its title". **§6.6's first part waits for slice 9.** That part is the rule for naming a binding vault first everywhere else ("contoso-prod / test-secret" in toasts, dialogs, accessible names and audit sentences), and it names `BindingName` and `bindingLabel`, which slice 9 builds. Added now, it would describe code that isn't there.

**Where the design was silent, or I departed from it:**

1. **Narrow is under 860px**, not under 640px of the table, for the vault's bindings: with four columns, the State column's 248px and the app registration's and Team's minimums leave the Key Vault secret about 80px at 1024px. So the "three lines at most where it's narrow" of §5.4 is the block's.
2. **The block's order** is the binding's name, then its state, then where it belongs, as §6.2's block is: the name first, then its Pills, then the rest. The table's columns put the app registration first.
3. **The Teams in the line above the table are links**, as §6.3's three named Teams are. Before, they were plain text.
4. **The count opens a dialog, not §5.3's popover**: each Team has a second value to compare, its count, which §6.3 gives to a dialog, as slice 5 decided.
5. **"Unregistered vault" in the header** keeps the rail's condition: only once the Team has a Registered vault to bind to or needs one. Otherwise the host stands alone, as on the Rotation bindings tab.
6. **The client secret's own name isn't cut**, on either table. It has no page, so a cut name wouldn't be one click from whole (§Names), and Lookout's names end in the date and the attempt ("Lookout: <secret> 2026-11-16 · 6a1b2c3d"), which a cut would hide. So a 123-character Key Vault secret's client secret still takes four lines or so of the column, and F17's rows are shorter only where a cleanup error made them tall.

**Left for slice 9:** `BindingName` and `bindingLabel`; the Rotation bindings table's cell, with the vault above the secret's name (D13); "Current of contoso-prod / test-secret", where this slice only cuts the name to one line; toasts, dialogs' `subject`s, accessible names (Edit, Write now, Repair, Clean up, the rail's "About test-secret", the Note's label, "Client secrets of test-secret") and audit sentences; §6.6's first part in direction.md; the Lock's Callout and its dialog, which name a binding "Rotation binding of Payroll API" (slice 5); §8's checks that no two rows' buttons share an accessible name, of the toast after Repair and of a Team's Activity. D15, emails, is an issue of its own after slice 9.

**The scale test.** Its one entry of this slice's, "Registered vault at 1280px: Rotation bindings has a row taller than 120px" (F20), is gone from `knownFailures`. F21, the same table scrolling sideways at 390px, isn't one of its entries, as it measures a table's scroll only at 1280px. A fourth test checks this slice at 1280px, 390px and 320px, with a 100-character vault name given to these pages alone, as the Key Vaults pages aren't this slice's. On the binding's page: the heading's name, the vault's line whole in 13px and wrapping, the title 22px or 18px and not cut, its Pill 6px to 14px after the title's last line where that line has room (always at 1280px) or else at the start of the next, at the title's edge, the rail starting with Vault URI, and axe in both themes. On the vault's page: four columns or one block, no sideways scroll, the Key Vault secret one line or three, its title there exactly when it's cut, the Team named in the line above the table, a row of 120px or less at 1280px and a block of 175px or less at 390px and 320px, and axe in both themes. On the Client secrets tab: "of" the binding's name one line with its title, a row of 120px or less at 1280px, and no sideways scroll. The breadcrumb's test now expects the vault's line in the heading. In `key-vaults.spec.ts`, four bindings named `test-secret` in contoso-dev, contoso-test, contoso-staging and contoso-prod, two on one app registration: each page's heading is "Key Vault contoso-… test-secret", the vault's line first, a link, the breadcrumb's crumb "test-secret" alone, axe in both themes; contoso-prod's page names its binding alone. Its vault test checks the State column, 248px or more, at 1280px and at 1176px, where the table is 860px to 865px wide, the narrowest with four columns; and one block column at 1024px. In `components.spec.ts`, the gallery's header with a line above its title has its Pills 6px to 14px after the title where there's room, and at the title's left edge where there isn't.

**Measured** in the pinned container, on the scale test's Organization with the vault's name 100 characters long, before (`origin/main` at 529d847a) and after:

| Page | Width | Before | After |
|---|---|---|---|
| Rotation binding: heading | 1280px | 84px | 124px, with the vault's two lines |
| Rotation binding: Details card | 1280px | 892px | 642px |
| Rotation binding: page | 1280px | 1,377px | 1,131px |
| Rotation binding: heading | 390px | 96px | 136px |
| Rotation binding: Details card | 390px | 834px | 642px |
| Rotation binding: page | 390px | 2,195px | 2,003px |
| Registered vault: tallest binding row | 1280px | 140px | 77px |
| Registered vault: tallest binding row | 390px | 261px | 201px, a block |
| Registered vault: table's sideways scroll | 390px | 338px | 0 |
| App registration, Client secrets: tallest row | 1280px | 109px | 61px |
| App registration, Client secrets: tallest row | 390px | 219px | 171px |

The line above the vault's table is the same, 123 characters, as the test's vault has one Team, which is named. The binding's Client secrets table didn't change in this test (60px and 135px), as its client secret was adopted with a short name and has no cleanup error.

### As built: slice 8

**Requests** (`web/src/pages/org/RequestsPage.tsx`, §5.6), on To decide, Yours and a Team's pending requests beside Yours:

- **The Request column takes the spare width** (`w-full`). Requested by is 170px: its name is a `Name` of two lines with `min-w-37.5` and `anywhere`, as the App registration lists' Team column. Submitted, Status and the actions are as wide as what's in them.
- **The name** (the app registration's, or the person's for a Membership request) is a `Name` of two lines, `anywhere`, in a cell that keeps its `min-w-44`. Under it, one wrapping line: the kind's Pill, then "→" and the Team, a one-line `Name`, beside the Pill when it fits whole and on the next line, cut, when it doesn't, as slice 3's Entra tenant. A screen reader still hears "for" or "to join" before the Team. That line is `w-0 min-w-full`, so it's as wide as the cell and adds nothing to the column's width: built first without it, the one-line Team's whole width (about 600px) widened the column, and the table scrolled sideways by 249px at 1280px.
- **Decided** keeps its columns: its Reason holds prose, and giving Request the spare width would squeeze it to 192px. Its Request cell is the same cell, so its name and Team changed too. Who decided it is a `Name` of two lines, `anywhere`, with `min-w-37.5`, as Requested by, and only its time stays on one line: the whole cell didn't wrap, so a 100-character decider made the column 882px, and the table scrolled 385px at 1280px and 641px at 1024px.
- **The expanded row names who asked, whole**, as "Requested by" over the name, above the justification or message, in a `dl`. Requested by is cut at two lines now, and a Claim request names its requester nowhere else: the dialog that decides it names the Team and the app registration. The expanded row is where a request's details already are, one click away, so the cut name is one click from whole (§Names). A Membership request's name in the Request cell is the requester's too, cut, so it's whole there as well.
- **On a phone** the cell is the same, over "Requester · Submitted" and the actions, as before. That line, and Decided's time and "by …", break anywhere: with a requester's name of 100 characters and no spaces, To decide's table scrolled 583px at 390px, and Decided's 637px. Under 640px the Request cell is at least 136px (`min-w-34`, as slice 3's phone), not 176px, so Decided's Request and Reason (128px) fit a 320px phone, where they scrolled 18px.

**The audit log and each Activity** (`web/src/components/AuditTable.tsx`, F24). Who's name is a `Name` of two lines, `anywhere`, at least 150px (`@min-[40rem]:min-w-37.5`), so Who is 170px; What, the sentence, takes the spare width (`w-full`), as the column that holds what matters. Stacked, the `Name` is an inline box as wide as the name, up to the row's width, so the role still follows a short name on its line; a long name is two lines, cut, and the role takes the line under it. What it holds, a link or plain text, is a block of 24px lines, so a link's box is its lines, each the 24px tap area (audit-table-phone.md), with no padding: an inline link needs 4px above and below its 16px of text to fill its line, but a block's padding made it 32px tall and reach 7px into What's first link, which `audit-places.spec.ts` caught. Built first with margins that took the padding back, a name that isn't a link, such as Lookout, sat 4px above its role, which the 390px audit log's screenshot caught. The gallery's stacked table has a long name now, and its What takes the spare width, as the audit log's.

**Notifications, From your Teams** (`web/src/components/TeamEmail.tsx`, F25). A Team's name is a `Name` of two lines, around its link, which no longer breaks anywhere by a class of its own. Its role's Pill, "Team owner" or "Team member", was beside the name; it's now the first thing on the 12.5px line under it, before "Team digest: …", as a Pill never shares a line with a name (§Names). The page scrolled sideways on a phone because of the "Always sent:" sentence, which names every Team you own, the one with no spaces too: it now breaks anywhere.

**The two descriptions** (F28, §5.7), one line each at 1280px, the rest left to the empty states and the rows:

- App registrations: "Every app registration in this Organization’s Entra tenants, as Lookout last synced them." It dropped "Expand one to see its client secrets and certificates, or open it for its Entra owners and Notes."
- Key Vaults: "The Key Vaults that Rotation bindings write to." It dropped "Register a vault once, choose the connection Lookout reaches it with, and share it with the Teams that may bind to it." The Vaults tab's empty state says to register one and choose its Teams; the Register dialog has the connection.

The owner settles the wording in the pull request (§5.7).

**Measured**, in the pinned container, on the scale test's Organization (a 180-character app registration, a 100-character Team and member, and a Team with no spaces):

| Page | Width | Before | After |
|---|---|---|---|
| Requests, To decide | 1280 | Request 176px, Requested by 677px; the table scrolls 332px; a 300px row | Request 351px, Requested by 170px; doesn't scroll; 103px |
| Requests, Yours | 1280 | 142px row | 103px |
| Requests, To decide / Yours | 390 | 309px / 338px rows | 191px / 220px |
| Requests, To decide / Yours | 320 | 399px / 428px rows | 223px / 252px |
| Requests, Decided, a 100-character decider | 1280 | the table scrolls 385px | 0 |
| Requests, To decide / Decided, a requester's name with no spaces | 390 | the table scrolls 583px / 637px | 0 / 0 |
| Requests, Decided | 320 | the table scrolls 18px | 0 |
| Audit log | 1280 | Who 249px, What 541px; rows 119px (Who) and 145px (What) | Who 170px, What 620px; those rows 77px and 145px |
| An app registration's Activity | 1280 | 145px, 124px | 124px, 103px |
| A Team's Activity, stacked beside the rail (580px) | 1280 | 135px to 207px | 159px to 231px |
| Audit log, stacked | 390, 320 | Who 72px with the long name | 72px |
| Notifications, From your Teams | 1280 | long names' rows 161px, others 120px | 111px, 91px |
| Notifications | 390 | the page scrolls 321px; rows 318px, 248px | 0; 268px, 248px |
| Notifications | 320 | the page scrolls 391px | 0 |
| App registrations' description | 1280 / 390 / 320 | 2 / 4 / 5 lines | 1 / 2 / 2 |
| Key Vaults' description | 1280 / 390 / 320 | 2 / 4 / 4 lines | 1 / 1 / 2 |

No page here scrolls sideways at 1280px, 390px or 320px, and no table at 1280px.

- **A Team's Activity is 24px taller** for a long name: at 580px the 100-character name used to fit two lines with the role after it; now the role takes the line under the two lines. On a phone a long name took three lines before, so the row's the same.
- **Notifications on a phone**: a long name's row is 268px, not 318px; the Pill took a line of its own beside the wrapped name before.

**Where the design was silent, or I departed from it:**

1. **What takes the spare width.** §5.4 says only that Who is a `Name`. With Who's column as wide as before, the rows over 120px stayed as tall, as their height is What's; so Who is 170px, as Requested by, and the sentence gets the rest.
2. **A cut name that isn't a link.** Who is plain text for Lookout, an operator and anyone not a member now, so a cut one is whole only in its tooltip, against §Names' "one click from whole"; accepted for this slice. Requested by is whole in the expanded row (above), except on Yours, where it's always you and left out. Who decided a request is whole only in its tooltip too, as Decided's rows don't expand, and so, on a phone, is a Membership request's requester on Decided, whose name is its Request cell's, cut.
3. **On a phone, "Requester · Submitted" stays text that wraps**, breaking anywhere, as the design doesn't show Requests on a phone: cutting the name would mean taking the time out of its line. A 100-character requester is three lines there.
4. **The role's Pill in From your Teams** goes under the name rather than becoming words, as on the Overview (D8): the line under it already holds the Team digest, and the accent "Team owner" says why Needs attention is locked.
5. **A deleted Team** in a request's line is a `Name` of plain text, cut, with its tooltip: it has no page to link to.

**The scale test.** Four entries came out of `knownFailures`: Requests, To decide's sideways scroll and tall row, and Yours' tall row (F23), and Notifications' sideways scroll at 390px (F25). Three stay, with a new reason, as Who isn't what makes them tall any more: the audit log, an app registration's Activity and a Team's Activity, each with a row over 120px at 1280px. Each sentence in What names its objects whole, such as "Bound <180-character app registration> to the Key Vault secret <123-character name> in Payments production, adopting its current client secret" (124px), and a Team's Activity is a stacked table at 1280px, as the Team page's rail leaves it 580px; a stacked row is When, Who and then What, each on lines of its own. No slice of this design cuts a name inside a sentence: that's #496. The rest are #391's (a Team's Members) and #414's (Team members' choices, twice, and Email deliveries).

**Screenshots.** New, in `visual.spec.ts`, with long names served for the purpose: Requests, To decide (`requests-to-decide-*.png`), and From your Teams (`from-your-teams-*.png`), at 1280px and 390px in both themes. Changed:

- the App registrations list (`master-list-*`, `master-list-bindings-*`) and Key Vaults (`key-vaults-*`, and `key-vault-connections-*`, which has the same header): the one-line descriptions;
- the audit log at 1280px (`audit-log-1280-*`) and a Team's Activity at 1440px (`team-activity-1440-*`), not stacked there: Who 170px and What the rest. At 390px, and the Team's at 1280px, stacked, nothing moved;
- the component gallery (`gallery-*`, all eight): the stacked tables' row with a long name, and What taking the spare width.

A seventh test in `scale.spec.ts`, at 1280px, 390px and 320px, checks: on Requests, the long name two lines, cut, with its tooltip, the Pill and the Team, one line, cut, under it, what a screen reader hears of the Team, no sideways scroll, and at 1280px Requested by 170px and two lines, Request the widest column and the row within 120px; in the audit log, Who two lines, cut, with its tooltip, 170px and What wider than When and Who together at 1280px, and stacked, a link of two 24px lines and the role under the cut name; on Notifications, a Team's name two lines, cut, its Pill under it, the name with no spaces two lines at most, and no sideways scroll; axe in both themes on each page at each width; and at 1280px the two descriptions one line each. On Decided, at each width, who decided is two lines, cut, with its tooltip, and nothing scrolls sideways; the fixture has a claim request Avery denied. An eighth test serves Avery's name as one word of 100 characters, and checks that To decide, Yours and Decided don't scroll sideways, the table or the page, at 1280px, 390px and 320px. Unit tests hold the markup: `Requests.test.tsx`, `AuditTable.test.tsx` and `Notifications.test.tsx`.

### As built: slice 9

**`BindingName` and `bindingLabel`** (`web/src/components/BindingName.tsx`, `web/src/bindingNames.ts`). `bindingLabel(b)` is "contoso-prod / test-secret": the Registered vault's name, or an unregistered vault's host, a slash with a space each side, then the Key Vault secret's name, or the name alone where no vault is known, as in an audit entry from before this slice. `BindingName` draws the same, and is the only thing that does:

- **inline**, in a line of text, a dialog's `subject` or a link: the vault (a host in mono), the slash in `--fg-3`, the secret's name in mono. The spaces are text of their own, outside the slash's element, as an accessible name drops those at an element's ends.
- **inline, one line** (`oneLine`), for "Current of": cut, the vault first. A vault of 12 characters or fewer is never cut, however wide its letters. A longer one goes down to 12 characters and its ellipsis, or to its whole text where that's narrower, as 13 narrow letters can be: its minimum width is `min(13ch, its text's width)`, measured once it's laid out, so its box never runs past its text and no gap opens before the slash. It shrinks a thousand times faster than the secret's name, which then gives way. The whole pair is in its `title` only while either part is cut. Its parts are flex items, so the link around it has `bindingLabel` as its `aria-label`.
- **stacked**, in a table cell: the vault on a 12px `--fg-2` line, one line, a one-line `Name` with `contain-inline-size`, so it's cut to the width the secret's name gives the column rather than widening it, above its children, the secret's name, which is the link and keeps its own rule.

It's in the component gallery under Names, with a 67-character vault, an unregistered one, `kv-ui-lit-dev`, 13 narrow letters, and `WMWMWMWMWMWM`, 12 wide ones: in a sentence, on one cut line in a 240px box, and in a table.

**Where a binding is now named vault first:**

- **The Rotation bindings table** (`RotationBindings.tsx`): the vault above the secret's name, in one cell (D13). Every button in the row names the pair: "More actions for contoso-prod / test-secret", "Write now to …", and the dialogs' Repair, Edit and Force rotation. So no two rows' buttons share a name. The secret's name, the link, is named by what's seen and then its vault, "test-secret, contoso-dev", so a list of links doesn't show two alike; so is the Lock dialog's. What an action did, above the table, starts with the pair ("contoso-prod / test-secret: Rotation queued."), and so does the rotation news for a screen reader.
- **Both Client secrets tables**: "Current of contoso-prod / test-secret" and "Superseded of …", one line, cut, the vault first; Clean up is "Clean up payroll-prod of contoso-prod / test-secret".
- **Dialogs**: the kind in the title and the pair as the `subject` (§Dialogs): "Force a rotation", "Repair the Rotation binding", "Edit the Rotation binding" and "Delete the Rotation binding". Force rotation's paragraph says "writes its value to contoso-prod / test-secret", Repair's "writes it to …" and its help "Only if … already holds its value".
- **Toasts and lines**: "Repaired …", "Created …", "Saved …", "Deleted the Rotation binding …".
- **The binding's page**, for screen readers only: the rail ("About …"), the Note ("Note on the Rotation binding …", so "Add a Note on the Rotation binding …"), "Client secrets of …", "Extra addresses of …", and the header's buttons. The header itself names the vault, so what's seen is as slice 7 built it.
- **The Lock** (slice 5): its Callout's lines ("rotation threshold 21 days on the Rotation binding contoso-prod / payroll of Payroll API") and its dialog's cells, the vault above the secret's name, with "Rotation binding of Payroll API" under it as before, and its link named "payroll, contoso-prod". Its search looks in the vault's name too, as the cell shows it; its label, slice 5's, is as it was.
- **Release**'s list of the bindings it deletes, `BindingName` inline, which said "payroll in https://kv-prod.vault.azure.net/".
- **Audit sentences** (below).

Unchanged, as §5.8 says: the breadcrumb, the binding page's header, the Registered vault's page, and emails (D15).

**What the audit needs (§11).** Before this slice an entry that named a binding held its vault URI, every one but an extra address's and a Lock's, and its Registered vault only where the binding was created, moved or deleted. I chose to **record it in each entry's details, going forward**, rather than resolve it with each page of entries:

1. It's the vault as it was then, as an entry holds the app registration's and the Key Vault secret's names as they were. Resolving it later would name a binding that has since moved by the vault it moved to, and couldn't name a deleted one's at all.
2. A vault URI can be both a Registered vault's and an unregistered binding's, as registering a vault never attaches a binding to it (ADR-0013). Resolving by URI would name such a binding by a Registered vault it isn't on.
3. Which Registered vault a binding is on is told only to its Team and to Organization admins (`audit.TeamDetails`). In the details, the rule that already leaves it out for others applies to the new entries with no more work; a resolved vault would need the same rule in the page's objects.

So every entry that names a binding records `registeredVaultId` and `registeredVault`, both null on an unregistered vault: a rotation, a failed or refused one, Broken, recovered, paused, resumed, repaired, a forced rotation, Write now, an extra address (which now records its `vaultUri` too) and a Note. `audit.TeamDetails` leaves both out for those outside the binding's Team, as it does where a binding is created or moved, so they read the vault URI's host instead. A cleanup's entries name a client secret, not the binding, so they didn't change. A Lock's entry on an app registration records each override's `vaultUri` and Registered vault, both null on an unregistered vault as other entries record them, and `withoutKeys` now reaches into each object of a list, `cleared.registeredVault`, to leave it out for a later Team. No migration: an entry written before this slice reads with its vault URI's host, "kv-prod.vault.azure.net / test-secret", which tells four bindings apart as well; an extra address's, or a Lock's, from before has no vault URI and names the binding alone. The overrides lists, `GET /defaults/overrides` and a Team's, give each override's `vaultUri` and `registeredVault` (`BindingRegisteredVault`), as only Organization admins and the Team's owners list them.

**Audit sentences** (`labels.ts`) name the binding by the pair, the link's text: "Rotated Payroll API’s client secret into contoso-prod / test-secret". `BindingName` draws it, so the secret's name is mono, as in the mock. Creating, moving and deleting keep their own words where they name the Registered vault:

- **Created**: "Bound Payroll API to the Key Vault secret test-secret in contoso-prod", the name alone, as before; on an unregistered vault, or for a reader outside its Team, "… the Key Vault secret kv-prod.vault.azure.net / test-secret".
- **Changed**: named as it was before a move, "Changed the Rotation binding contoso-dev / test-secret of Payroll API, moving it to contoso-prod", and as it is otherwise.
- **Deleted**: the name alone where ", which wrote to contoso-prod" or " in contoso-prod" follows; else the pair with its host. It's plain text either way, as the binding is gone.

**Where the design was silent, or I departed from it:**

1. **"Unregistered vault" in the Rotation bindings table.** Before, a binding on an unregistered vault had "Unregistered vault" where the vault's name goes, wherever the Team uses Registered vaults, and its host only where it doesn't. §5.8 puts the host on that line, so two unregistered bindings with one name can be told apart. **The owner chose option C (2 Dec 2026):** the outline Pill "Unregistered vault", among the row's state Pills, only where the Organization allows only Registered vaults, as a binding there can't move within its vault. Elsewhere the host, in mono on the vault's line, says it's unregistered, as only those are named by a host. The binding's own page is as it was. A Pill wherever the Team has a Registered vault, as first built, cost a line on rows with two state Pills, 25px at 1280px; with C those rows are as short as on `main` (below).
2. **Dialog titles.** §5.8 fixes "Force a rotation". Repair and Edit, which were "Repair test-secret" and "Edit test-secret", are "Repair the Rotation binding" and "Edit the Rotation binding", as Delete already was.
3. **A new or saved binding's toast** names it as the API saved it, from its answer, not by the vault chosen in the form: a URI typed that's a Registered vault's shared with the Team goes onto that vault.
4. **The binding's page's own accessible names** say the pair, though its header shows the vault: they're heard out of the page's order, and the brief lists them.
5. **The vault keeps 12 characters**, not "at least 12": 12 and the ellipsis, 13ch, which in a proportional font is about 13 characters' width, or its whole text where that's narrower.
6. **Not changed:** the binding page's Broken `Callout` ("the value in test-secret no longer works"), as its vault is in view; the Edit dialog's own error text ("keep test-secret"), as its `subject` names the pair.

**The scale test.** No entry in `knownFailures` was this slice's. Its fourth test's step for the Client secrets tab now checks "of" the pair: one line, its parts the vault, the slash and the secret's name, the vault more than 40px, and the whole pair in its `title`. The rail's name is the pair.

**Tests.** Unit: `bindingLabel`; `BindingName` in each form, and cut; the Rotation bindings table with four bindings named `test-secret`, three on Registered vaults and one not, whose buttons' names all differ; every audit action that names a binding, with a Registered vault, with only a vault URI and with neither; created, changed, deleted and a Lock's entry. Go: every such entry records the Registered vault, or null for both, and a later Team reads none of it (`TestBindingEntriesRecordTheirVault`); the overrides lists and a Lock's entry say each binding's vault, and leave the Registered vault out for a later Team (`TestLockedOverridesNameTheirVault`); `withoutKeys` in a list; and, as every test of package httpapi ends, that wherever an entry an app registration's Activity shows records a binding's Registered vault, `audit.TeamDetails` leaves it out (`checkRegisteredVaultsAreTeamDetails`), so an action that records it later can't be missed. The gallery's one-line names have the slash a space after the vault's text, cut or not (`components.spec.ts`). e2e, in `key-vaults.spec.ts`'s four `test-secret` bindings, at 1280px, 390px and 320px with axe in both themes: HR Portal's two rows have their vault above the name, their links are "test-secret, contoso-dev" and "test-secret, contoso-test", and no two buttons share a name; "Current of contoso-dev / test-secret"; Repair says "Repaired contoso-dev / test-secret.", with its answer and the Broken state routed, as a binding can't break there; and the Team's Activity names all four, each a different link.

**Measured** in the pinned container, before (`origin/main` at 74c15251) and after:

| Page | Width | Before | After |
|---|---|---|---|
| Rotation bindings, seven bindings (`visual.spec.ts`, unregistered vaults allowed) | 1280px | every row 62px; 434px | every row 62px; 434px |
| Rotation bindings, seven bindings | 390px | 139px to 160px; 1,015px | 135px to 156px, 4px less without the line's margin; 987px |
| Rotation bindings, 100-character vault (`scale.spec.ts`) | 1280px | 62px | 62px |
| Rotation bindings, 100-character vault | 390px | 234px, the vault in three lines | 198px, the vault in one cut line |
| Client secrets, seven bindings | 1280px / 390px | 71, 89, 100px / 181, 199, 255px | the same |
| Client secrets, 100-character vault | 1280px / 390px | 61px / 171px | the same |
| A Team's Activity, the tallest row | 1280px / 390px | 231px / 399px | the same |
| The audit log, the tallest row | 1280px / 390px | 166px / 351px | the same |

No page scrolls sideways at either width, before or after.

### As built: one row limit, and the Team page without its rail

The scale test's three limits, 120px for most tables, 130px for the App registration lists (D1) and 150px for the audit tables (#496), became one: **no table row is taller than 150px**, and a table shown as blocks, a stacked `Table` under 640px of its own width, is exempt from the height while it's blocks, as a block is as tall as its lines and each line keeps its own rule. It's still checked for sideways scroll. `tallestRowOn` is gone. The owner decided it on 2 Dec 2026 with the Team page's rail coming off (`team-page-without-rail.md`): the separate limits existed for tables squeezed or busy in ways the one ceiling now covers, and the tallest of them, a Team's Activity at 231px, was a stacked table beside the rail. direction.md says it once, in Tables.

The fixture's busy row, HR Portal, is now Partially managed too, with 2 unmanaged client secrets, so the row #488 found, a 180-character name, "Partially managed", "3 need attention" and its Rotation bindings, is pinned.

**Measured** at 1280px in the pinned container, after (before, from the issues):

| Table | Before | After |
|---|---|---|
| A Team's App registrations, HR Portal (#488) | 163px | 103px |
| A Team's Notifications, Team members' choices (#414) | 124px, scrolling 9px sideways | 61px, no scroll |
| Email › Deliveries (#414) | 124px | 124px, under 150px |
| A Team's Activity (#496) | 231px, stacked | 124px, a table |
| A Team's Members (F30, #391) | over 120px | 78px |

`knownFailures` is empty. The scale test's step for a Team's App registrations no longer expects Client secrets in the expanded row at 1280px: with the tab 968px wide, it has its column.

## 8. Tests

- **No sideways scroll, at scale (new, slice 1).** `web/e2e/scale.spec.ts` loads every route with fixtures that have a 180-character app registration name, a 100-character Team name, a 123-character Key Vault secret name, a 100-character member name and 64 Teams' defaults. At 1280px and 390px it checks that the page doesn't scroll sideways, that no table scrolls sideways at 1280px, and that no table row is taller than 120px at 1280px. It would have caught F1, F2, F9, F21 and F23. Pages not fixed yet are in a list in the spec, which only shrinks.
- **`Name` (unit).** Two lines by default; the `title` is there only when the name is cut, by a pixel or more; a string with no spaces breaks.
- **Component gallery.** `Name` at one, two and three lines, cut and not, in a narrow and a wide box. `components.spec.ts` screenshots it and runs axe, in both themes and every scheme.
- **Breadcrumbs (unit and e2e).** With a long open page, each link crumb's text is whole or cut at 26 characters, never shorter; at 390px the parent crumb is visible and is a link.
- **Key Vaults (e2e).** The counts of a row with failing bindings and a row without end at the same x position. At 390px the table doesn't scroll.
- **Defaults (unit and e2e).** Three Teams are named; four are a count. The dialog opens from the count, filters as you type, its `ListStatus` follows the filter, each name links to the Team's Defaults tab, and Escape returns focus to the count. axe on the open dialog.
- **App registration lists (e2e).** The phone card has the Team, or "Unclaimed". At 1280px a 60-character name shows whole. The existing `aria-label`s don't change (`direction.md` §10).
- **Same name, four vaults (slices 7 and 9).** Fixtures with four bindings named `test-secret`, on `contoso-dev`, `contoso-test`, `contoso-staging` and `contoso-prod`, two of them on one app registration. Unit: `bindingLabel` gives "contoso-prod / test-secret", and an unregistered vault's host. e2e: each binding's page has its vault inside its `h1`, before the name; in the Rotation bindings table no two rows' buttons share an accessible name; the toast after Repair names the vault; a Team's Activity shows four different link texts. On a Registered vault's page the name is alone.
- **Screenshots.** One of each changed page at 1280px and 390px, in light and dark, with the long-name fixtures.

## 9. Decisions for the owner

### Decided, 29 Nov 2026

1. **App registrations: the management Pill goes under the name** (§5.1 A). **Decided: as recommended, to try.** The owner worries about "jamming a ton into that name column" and "really chunky rows", and wondered about a separate column for the Pills and the 12px line, but said "Let's try it." **Look at it again once it's built**, on the scale demo; §5.1 B, a column, is the fallback.
2. **App registrations: the Entra tenant column goes at desktop**, and the tenant is on the line under the name. **Decided: as recommended.**
3. **Long names: two lines then cut, everywhere** (§5.4 A). **Decided: as recommended.**
4. **A cut name's whole text is the browser's own tooltip** (`title`). **Decided: as recommended.**
5. **Numbers last in their cell, a Pill before them**, in every table. **Decided: as recommended.**
6. **Defaults: a dialog** (§5.3 A), and **up to three Teams named in the sentence**. **Decided: as recommended.** The owner liked this one.
7. **Binding page.** I recommended removing the Key Vault secret row from the Details rail. **Decided, changed by the owner: the page reads vault first, then the secret's name, then the rest**, and a binding is named vault first wherever it needs to be. §5.8 is the design; the row's removal holds, and D12 to D15 follow from it.
8. **Overview: Your role as words under the Team's name.** **Decided: as recommended.** The owner liked this one.
9. **Breadcrumb: the open page's crumb is cut first**, and a phone shows the parent. **Decided: as recommended.**
10. **Requests' column widths are fixed here** (slice 8). **Decided: as recommended.** The owner liked this one.
11. **The scale test** (§8), with a list of known failures that only shrinks. **Decided: as recommended.**

### New, from D7

12. **The binding's page: the vault on a line above the title** (§5.8 A), rather than one "vault / secret" title (B)? With it: the rail drops both names and starts with Vault URI, and the breadcrumb's crumb stays the secret's name alone. **Recommended: the line above the title.** The title stays the binding's own name, the vault can be a link, and neither name is cut. **Decided: as recommended.**
13. **In a table: the vault on a small line above the secret's name, in one cell**, rather than a Vault column before it? **Recommended: one cell.** It's the same shape as the page's header and the phone's block, and it costs no width. A column would let the vaults line up and could be sorted later; it costs about 150px, which the Rotation bindings table has at 1280px and not at 1024px. **Decided: as recommended.**
14. **In a sentence: "contoso-prod / test-secret"**, rather than "test-secret in contoso-prod"? **Recommended: the slash form.** It's vault first, as you asked, it's one unit a link can cover, and it's the order of the secret's own address in Azure. "In" reads more like a sentence but puts the secret first. **Decided: as recommended.**
15. **Emails name a binding the same way**, as a separate issue? Heads-up, Rotated, Rotation failed and the digests name bindings, and I didn't look at them here. **Recommended: yes, a new issue**, designed against `email.md`, after slice 9. **Decided: as recommended.**

## 10. Out of scope, for the other designers

- **Members (#390 to #394).** 1,273 rows on one page, 72,000px tall, and slow to leave (F31). Long member names make rows of up to 114px; `Name` (slice 1) would fix that part.
- **A Team's members (#390 to #394).** The table scrolls sideways at 1280px for an Organization admin, by 102px, because of the Last sign-in column; and at 390px by 167 to 265px, which hides Make Team owner and Remove (F30). It needs a phone layout, not only paging.
- **Teams list (#390 to #394).** Scrolls sideways at 390px. Team owners lists every owner's whole name: a 250px row (F29). §6.3's rule fits: one name, then "and 2 more". For Dana, the Request to join button's column is 262px wide and its row 103px.
- **Requests (#390 to #394).** 176 rows on one page, 17,800px at 1280 and 22,500px at 390. The column widths are §5.6.
- **Audit log on a phone (#365).** Not reviewed at 390px. At 1280px, F24.
- **How settings save (#388).** Nothing found that bears on it. §5.3's dialog only reads.

## 11. What I'm unsure of

- **The issues' text is shifted by one.** #395's body is about the Bindings column, #396's about Defaults, and #397's and #398's are both about long names. I worked from each title, and from the brief for #395, whose own description isn't in any body. The owner may want to fix the bodies.
- **How many Teams the defaults' overrides answer can hold.** §5.3 filters in the browser. If that answer is capped, the dialog needs paging.
- **The pages I didn't measure at 1280px** (§2). The Entra tenant's and Key Vault connection's pages have tables and headers of the same shapes, so I expect F10's kind of wrapping and nothing new, but I haven't seen them.
- **The Lock's list at 64** (§5.3) is read from `direction.md`, not seen.
- **Whether each audit entry knows its vault.** §5.8 puts the vault in every audit sentence that names a binding. Today the sentence gets the vault only where the binding is created or moved. If the other entries' details don't carry it, the API has to add it, or give it with each page of entries as it gives the objects that still exist. The builder of slice 9 should check first.
- **Row height.** §5.1 A makes the plainest app registration row 56px where it's 43px today: 50 rows are about 650px taller. I think readable names are worth it. If it feels too loose, option C keeps the rows short at the cost of narrower names.
