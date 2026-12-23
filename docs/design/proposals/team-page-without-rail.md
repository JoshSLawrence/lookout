# The Team page without its rail

A proposal for `web/src/pages/org/TeamPage.tsx`, read against `origin/main` at `a85e3acc`. Its decisions are in §8.

Decided by the owner, 2 Dec 2026:

- Take the 300px rail off the Team page. The digest card moves to the Notifications tab, and At a glance becomes a strip above the tabs.
- One row-height ceiling of 150px, with tables that become blocks on a phone exempt.

**As built, then replaced in part:** this is built, but At a glance (§3) has since gone. On 23 Dec 2026 the owner chose to have nothing between the header and the tabs, and the two counts that need someone now on a line in the header: see [`team-page-top.md`](team-page-top.md).

## 1. Why

The Team page is the one page that keeps a rail beside wide tables. At 1280px the page has 968px for its content (1280, less the 248px sidebar and 32px of padding each side). The rail and its gap take 324px, so every tab gets 644px. At 1024px the tabs get 388px, which is under the 640px where a table turns to blocks, so a laptop shows a phone's layout beside a rail.

direction.md already says it (§3, Detail page layout): "A page whose main content is a wide table has no rail." All five of the Team page's tabs are a wide table or a settings form. This brings the page under that rule.

## 2. The page

Top to bottom, at every width:

1. **Header**, unchanged: the Team's name, your Team role `Pill`, "Team owners: … · created 14 Mar 2026", and the one action group (Add a member, Leave Team…, Subscribe, Delete Team…).
2. **A failed reload's `ErrorAlert`**, unchanged.
3. **At a glance**, a strip (§3).
4. **Tabs**: Members, App registrations, Notifications, Defaults, Activity. They take the page's full width: 968px at 1280px, 712px at 1024px, 358px at 390px.

The `aside` named "About <Team>" goes, with its `grid-cols-[minmax(0,1fr)_300px]`. Nothing on the page is sticky but the top bar.

The strip is "what's said of the page whichever tab is open", which the Page header rule already puts between the header and the tabs.

## 3. At a glance, as a strip

### What's in it

The rail's card has ten rows. Three of them say what the page says elsewhere, and go:

| Row | Where it already is |
|---|---|
| Members | The Members tab's count |
| Claimed app registrations | The App registrations tab's count |
| Created | The header's description |

Seven stay, in the rail's order, in two groups:

- **Needs someone:** Partially managed · Expired, unmanaged · Expiring in 30 days, unmanaged · Unmanaged client secrets · Exempt client secrets.
- **Lookout rotates these itself**, after a rule, as now: Rotating in 30 days · Superseded, still working.

Each value is what the rail shows today, from the same components in `TeamCounts.tsx`: `SeverityCount`'s `Pill` for expired and expiring ("14 · 19%"), a plain count with its share in `--fg-2` for unmanaged ("9 · 15%"), and plain counts that are data links to their lists for the rest. 0 is a plain 0. Loading is a `Skeleton` in each value's place; a count that failed is a dash, "Couldn't count them" for a screen reader.

### How it looks

Two options.

**Option A, a definition strip (recommended).** One `--surface` box with a border and lg radius, 12px by 16px padding, holding a `dl`. It's a `region` named "<Team> at a glance", with no visible heading: the labels say what it is, and a heading would add a line to every tab. Each count is a cell: its label above (12px/500 `--fg-3`, two lines at most, the labels' last lines level), its value below (14px/600 `tabular-nums`). About 84px tall at 1280px.

**Option B, stat cards.** The Overview's `StatCard`s in a `StatCardGrid`, four across. Seven cards make two rows, about 280px, before the tabs on every tab. They'd also be the page's loudest thing, on a page whose job is its tabs. Not recommended: the Overview is where a count is the content; here the lists are.

### At each width (Option A)

The strip measures its own width, as a stacked `Table` does (`@container`), not the window.

- **900px or more of its own width** (1280px window, 968px): one row. Five cells, a 1px `--border` rule, two cells. Every cell is the same width, about 120px.
- **560 to 899px** (1024px window, 712px): two rows. The five, then a horizontal rule, then the two under it, in the same columns. About 160px tall.
- **Under 560px** (390px window, 358px): the rail's list as it is today, a label on the left and its value on the right, one line each, the rule above Rotating in 30 days. Seven lines, about 230px. It stays above the tabs.

On a phone today the rail follows the tab's panel, so the counts are under the whole table. Above the tabs they cost about 230px before the tabs, which is the trade. The other choice is to keep them under the panel on a phone only; see the decisions (§8).

## 4. The Team digest, on the Notifications tab

The Notifications tab already has a "Team digest" `Card` with the digest's settings. The rail's card said the same digest in brief. They become one card, laid out as the Notifications page's Organization digest card is (`OrganizationDigestCard`):

- **Title** "Team digest", with the cadence `Pill` beside it (`CadencePill`), from the rail's card.
- **Description**, as now: "A summary of this Team's app registrations, emailed to every Team member who hasn't turned it off." Where the Team has extra addresses that get it, a line under the fields says so, as the rail's card did: "It also goes to 2 extra addresses."
- **The settings**, as now, saved with the tab's one Save. "Next: Mon 7 Dec 2026, 09:00" stays under them.
- **Footer:** Send now, for anyone on the Team (`canSendToSelf`), opening the dialog it opens today.

**Edit goes.** It only opened this tab and gave it focus; the fields are now under the summary it sat in. With it go `TeamDigestCard`, its `onEdit`, and the page's `notificationsPanel` ref and `flushSync`. Someone who can't change the digest sees the disabled fields and "Only Team owners and Organization admins can change it.", as now.

A link to the digest from an audit entry, or from an email, already opens `?tab=notifications`. Nothing else pointed at the rail.

What's lost: the cadence and Send now are no longer on every tab. They're one tab away, and the digest isn't what someone on Members or Activity came for.

Where Send now goes is a real choice:

- **In the card's footer (recommended).** It's the digest card's own action, and the Organization digest's is there already. direction.md (§3, around line 500) names both cards together.
- **In the page header, while Notifications is open**, as a tab's own action is on a `TabbedPage`. It would make the Team page a `TabbedPage` for one button, and put Send now in a different place from the Organization digest's.

## 5. Removed

- The Team page's rail: its `aside`, the two-column grid, the sticky offset.
- At a glance's Members, Claimed app registrations and Created rows (§3).
- `TeamDigestCard` and its Edit button (§4).
- In `web/e2e/scale.spec.ts`: `tallestRowOn`, and the 120px and 130px limits (§7).

Nothing else on the tabs changes. Each table is the table it is now, with 324px more.

## 6. What it does for each issue

Heights here are estimates from the column widths, not measurements. The scale test measures them in its pinned container, and that's what decides.

- **#488, a Team's App registrations tab has a 163px row.** The table goes from 644px to 968px. It's then the master list at the same width without the master list's 170px Team column, so its Name column is at least as wide as the master list's, whose rows the scale test already holds to 130px. A 180-character name is cut at two lines, and the Pills and the Rotation bindings line each fit on one. Expect about 90 to 110px, under the 150px ceiling. The row #488 describes isn't in the scale fixture, so nothing would catch it coming back: make the fixture's busy row (`busy`, Contoso HR Portal) Partially managed too, "2 unmanaged", so the row with a 180-character name, Partially managed, "3 need attention" and Rotation bindings is pinned.
- **#414, a Team's Notifications tab.** Team members' choices goes from 644px to 968px. The 9px of sideways scroll goes, as the Member column has 324px more than it was short by. The 124px row is under the 150px ceiling by the rule alone, and with a 100-character name on two lines in a column twice as wide it should be about 62px.
- **#414, Email › Deliveries.** Not on the Team page. Its 124px row, the subject, is under the 150px ceiling. Resolved by the rule; nothing to build.
- **#496, a Team's Activity is 231px.** It was a stacked table at 1280px because it was 580px wide beside the rail. At 968px it's the audit log's table at the audit log's width, which the test already holds to 150px. And where an Activity is stacked, on a phone, its rows are blocks and exempt (§7).
- **#398, long names.** Its parent finding for this page, wide Team names, is the header's, which wraps and is never cut, as now. The strip has no names in it.

## 7. The scale test's rule

**One ceiling: at 1280px no table row is taller than 150px.** A table shown as blocks is exempt while it's blocks: a block is as tall as its lines, and each line is held to its own rule (a name two lines at most).

In `web/e2e/scale.spec.ts`:

- `const tallestRow = 150;`. `tallestRowOn` goes, and with it `problems`' third argument and the `tallestRowOn.get(name)` at its call.
- `problems` skips the height of a table whose body rows aren't laid out as table rows (`getComputedStyle(row).display !== "table-row"`), which is a stacked `Table` under 640px of its own width. Sideways scroll is still checked for it. Blocks that are lists, such as Team members' choices under 600px and Your Teams under 760px, aren't tables, and were never measured.
- Rows are still measured only at 1280px. At 390px the test checks that the page doesn't scroll sideways, as now.
- The file's opening comment says the one rule.

`knownFailures`, which only shrinks, should go from five entries to none:

| Entry | Goes because |
|---|---|
| Team, Members: a row taller than 120px (F30, #391) | Expected: 324px more, and a 150px ceiling. Not measured here |
| Team, Notifications: Team members' choices scrolls sideways (#414) | The table is 324px wider |
| Team, Notifications: Team members' choices has a row taller than 120px (#414) | 124px is under 150px |
| Team, Activity: a row taller than 150px (#496) | No longer stacked at 1280px |
| Email, Deliveries: a row taller than 120px (#414) | 124px is under 150px |

The test fails on an entry that has gone, and on a problem that isn't listed, so it says which of these is wrong. If Members still has a row over 150px, it stays, keyed "taller than 150px", with #391.

The same change, in the same pull request:

- **direction.md.** Detail page layout (line 462) gains the Team page: "A Team's page has no rail. At a glance is a strip between its header and its tabs…", with §3's widths. Stat cards' last bullet ("below a rule on the Team page") says "after a rule in the Team page's strip". Lists and search (line 337) and the app registration lists' paragraph (line 472) lose "130px", "120px" and "its own limit", for one sentence in Tables: "No row is taller than 150px; a table shown as blocks is exempt." The Send now sentence (line 500) says "the Team digest's card on a Team's Notifications tab". Detail page layout's Notifications paragraph says the card has the cadence `Pill` and Send now.
- **`docs/design/proposals/ui-review-at-scale.md`**, an "As built" note: the three limits became one, and why.
- **Unit tests** that name the rail or load for it: `Teams.test.tsx`, `MembersBulk.test.tsx`, `Subscriptions.test.tsx`, `RequestToJoin.test.tsx`, `Activity.test.tsx`, `Digests.test.tsx`, and `AppRegistrations.test.tsx` near line 1330, which sizes the Team's tab "beside the page's rail".
- **`/dev/components`**, if the strip becomes a component of its own in `components/ui/`.

## 8. Decisions for the owner

1. **The strip's form.** A: a definition strip, about 84px. B: stat cards, about 280px. Recommended: A.
2. **The strip's contents.** Drop Members, Claimed app registrations and Created, which the tabs' counts and the header already say, leaving seven. Or keep all ten. Recommended: drop them.
3. **The strip on a phone.** Above the tabs, as a seven-line list, about 230px. Or under the open tab's panel, where the rail is today. Recommended: above the tabs, the same order at every width.
4. **Send now.** In the Team digest card's footer, as the Organization digest's is. Or in the page header while Notifications is open. Recommended: the footer.
5. **What "exempt" means.** A table is exempt only while it's shown as blocks; as a table, at any width, it's held to 150px. Or the tables that can become blocks are never measured. Recommended: only while blocks.

### Decided, 2 Dec 2026

The owner took every recommendation:

1. **The strip's form:** A, a definition strip, not stat cards.
2. **The strip's contents:** Members, Claimed app registrations and Created go, as the tabs' counts and the header say them; the seven counts stay.
3. **The strip on a phone:** above the tabs at every width, phones included.
4. **Send now:** in the Team digest card's footer, as the Organization digest's is.
5. **What "exempt" means:** a table is exempt from the row-height check only while it's shown as blocks; as a table, at any width, it's held to 150px.
