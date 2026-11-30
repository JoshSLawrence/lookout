# The audit table on a phone

**Status: approved and built (#365).** The owner took every recommendation in §10. Where the build departs from this design or settles one of its doubts, an *As built* note says so, and §12 lists them all.

**Mockup:** [`audit-table-phone/mock.html`](audit-table-phone/mock.html). Open it in a browser. It shows the recommended layout at 390px in light and dark, on the audit log and on an Activity tab, then the desktop table for comparison, then today's table and the two alternatives.

Code references are `path:line` on `main` at `e6a3c0a3`. A sentence marked *(inference)* is my reasoning, not something I read in the code or measured.

## 1. Summary

**Recommended:** where the audit table is narrower than 640px, each row's cells stack in column order: When, then Who with the role after the name, then What at the full width. Nothing scrolls sideways. At 640px or wider, nothing changes.

It's still one `table`, with the same three column headings. They're hidden from sight on a phone, not removed, so a screen reader announces them with each cell as it does today.

The table measures its own width, not the window's. So it also stacks in a narrow column on a wide screen, and at 400% zoom on a desktop.

One component changes, `Table`, which gets a `stack` option. `AuditTable` turns it on. Every audit log and Activity uses `AuditTable`, so all of them get it at once.

## 2. The problem

`AuditTable` (`web/src/components/AuditTable.tsx:145`) has three columns. When doesn't wrap, Who is at least 144px and What at least 256px. With cell padding, the table can't be narrower than about 590px.

A 390px phone leaves the table 358px, and a 375px one 343px. When and Who fill it, so What, the sentence that says what happened, starts at the card's right edge. Every row needs a sideways scroll to read. The mockup's frame 4 shows it.

Since #294, a sentence has up to three links, and Who is a fourth for Organization admins. Most of them are off the screen on a phone.

The two e2e steps that say a row "fits a phone" (`web/e2e/audit.spec.ts:182`, `web/e2e/audit-places.spec.ts:198`) only check that the page doesn't scroll. They pass today because the table scrolls inside its card instead.

## 3. Options

### A. Stacked cells (recommended)

Each row becomes three lines in one block:

```
29 Nov 2026, 09:46
Avery Operator · Organization admin
Moved the Registered vault Payments production from the
Key Vault connection Spare writer to the Key Vault
connection Vault writer
```

- The sentence gets the full width, 334px at 390px, so most take one or two lines.
- The order on screen, in the markup and for a screen reader is the column order: When, Who, What. Nothing is reordered or written twice.
- It's the owner's idea in #365, and it keeps the rule: the collection is still a table.
- **Cost:** rows are taller, about 84px for a one-line sentence and 108px for two lines, against 58px on a desktop. A phone shows five or six entries at once.
- **Cost:** the column headings aren't visible. A date, a name with a role, and a sentence say what they are without them.
- **Cost:** the cells are no longer laid out as a table by CSS, so the table's roles must be stated in the markup (§6).

### B. Two columns

The time moves under the name and role, in a Who column about 118px wide. What keeps the rest, about 215px.

- The headings stay visible, and the browser still lays it out as a table.
- **Cost:** 215px is too narrow for these sentences. The three-link one takes five lines, and a long Key Vault secret name breaks three times. The Who column wraps "Organization admin" too.
- **Cost:** When would have to be written twice, once in its own hidden column for a screen reader and once under the name, or the When column removed on a phone, which changes what a screen reader hears by window width.

### C. Only What, the rest on a tap

A phone shows the sentence alone. An expander on each row shows who and when.

- The densest of the three.
- **Cost:** an audit log is who did what, when. Hiding two of the three is the wrong thing to save. Scanning for a person or a time means opening every row.
- **Cost:** it adds a button to every row, beside up to four links.

### Not considered further

- **A list or cards instead of the table.** `direction.md` §2.4 rules it out: a collection is a table.
- **Narrower columns in the same layout.** Three columns in 358px leaves What under 120px.

## 4. The recommended layout, exactly

**Breakpoint.** The table stacks when its container, the bordered card, is narrower than 640px (`40rem`). It's a CSS container query on the card, `@container (width < 40rem)`, not a media query. At 640px, What still has about 320px beside the other two columns, so the three-column table never scrolls sideways at any width. *(inference, from the minimum widths above)*

In practice: a phone, a tablet's narrow split view, and a desktop at 400% zoom stack. A tablet in portrait and anything wider don't. *As built: it stacks wherever its card is narrower than 640px, whatever the window's width. That includes a Team's Activity beside the page's 300px rail at common laptop widths: its card is about 606px wide in a 1280px window, and it stacks from a 1024px window, where the rail moves beside the main column, up to about 1314px. Kept, as decision 2 chose: a table in a narrow column stacks rather than scrolls.*

**Below 640px:**

| Part | Layout |
|---|---|
| Card | As today: border, 14px radius, `--surface`. It no longer scrolls. |
| Headings | Visually hidden, the same clip `sr-only` uses. Not `display: none`. |
| Row | A block, padding 10px 12px, a 1px `--border` line between rows. The hover tint, if kept, is on the row, not on each cell. |
| When | 12px/16px, `--fg-2`, tabular numbers. The same text as today, `29 Nov 2026, 09:46`. |
| Who | 2px under When, on a 24px line. The name at 13.5px/500, a data link where it is one today. Then ` · ` and the role at 12px `--fg-3`, on the same line, wrapping as text if the name is long. *As built: the ` · ` is a span shown only when stacked, its spaces read and its dot `aria-hidden`, so the cell reads "Avery Operator Organization admin", not the two run together.* |
| What | 14px/24px, `--fg`. The outcome Pill first, as today. `overflow-wrap: anywhere` stays, so a long name breaks. |
| Links | Each link has 3px of padding above and below, so its tap area is the whole 24px line. *As built: 3px made a box 22px tall in Who and 23px in What, as Chromium rounds Inter's text box to 16px at 13.5px and 17px at 14px. Who's links have 4px above and below; What's 3px above and 4px below, as the 7px of a 24px line around 14px text falls 3px above and 4px below. Each box is then exactly its 24px line.* |

**At 640px and above:** today's table, unchanged, to the pixel.

**Why When and Who don't share a line.** They'd fit for "Lookout · System", and not for "Avery Operator · Organization admin" at 375px, or for anyone in a locale with a longer date, such as `Nov 29, 2026, 9:46 AM`. So some rows would have two lines above the sentence and some one. Two lines every time is easier to scan (decision 4).

**Loading.** `SkeletonRows` (`web/src/components/ui/Skeleton.tsx:33`) draws three bars a row, and they stack like the cells. No change is needed.

**Nothing else moves.** `ListStatus`, the empty states, "Load older entries", the filter bar and Export are as today.

## 5. Tap targets

- A link's tap area is 24px tall and as wide as its text. That meets WCAG 2.5.8 (24px), which a link in a sentence is exempt from anyway.
- The sentence's line is 24px, so two links on wrapped lines, one above the other, never share a tap area.
- Who's link is on its own line, with 2px between it and When, which has no link.
- 44px (WCAG 2.5.5, AAA) isn't possible for links in running text without spreading the lines until the sentence is hard to read. No link in a sentence in the app meets it today.

## 6. Accessibility

- **It stays a table.** One `table` with its name ("Audit log", "Activity of Payments"), a `thead` with three `th scope="col"`, and a `td` per cell.
- **The roles are stated.** Once a `table`, `tr` or `td` has `display: block`, a browser may stop treating it as a table. So a `Table` with `stack` sets them in the markup, at every width: `role="table"`, `rowgroup` on `thead` and `tbody`, `row`, `columnheader` and `cell`. They're the roles the elements have anyway, so nothing changes above 640px.
- **The headings are clipped, not removed.** `display: none` would take them from a screen reader too.
- **Reading and focus order** are the markup's order, which is the order on screen: When, Who, What, with Who's link before the sentence's.
- **One fewer tab stop.** `Table` makes its card a focusable region only when it scrolls (`web/src/components/ui/Table.tsx:109`). Stacked, it doesn't scroll, so it isn't one.
- **Reflow.** The audit tables now meet WCAG 1.4.10 at 320px without leaning on the exemption for data tables.
- **Colour.** No new token. Everything is `--fg`, `--fg-2`, `--fg-3`, `--border`, `--surface` and the Pill tones, on the same backgrounds as today, so every contrast figure in `direction.md` §2.1 still holds in each colour scheme.

## 7. Where it applies

`AuditTable` is the only audit table, used in three places:

| Place | File |
|---|---|
| The Organization's audit log | `web/src/pages/org/OrgAuditPage.tsx:119` |
| The platform audit log | `web/src/pages/platform/PlatformAuditPage.tsx:16` |
| Every Activity tab: app registration, Team, Rotation binding, Entra tenant, Key Vault connection | `web/src/components/Activity.tsx:93` |

`AuditTable` passes `stack` to `Table`, so all of them change together, and a new Activity tab gets it without asking.

No other table changes. The master list, client secrets, members and the rest keep scrolling inside their cards. Their rows are names, Pills and dates, which read fine in narrow columns, and their first column is the row's name.

## 8. The rule in `direction.md`

§3, Tables, gets one paragraph, after the one it has:

> A table whose rows are a sentence, the audit log and each Activity, is a **stacked table** (`Table stack`). Where the table is narrower than 640px, as on a phone, each row's cells stack in column order: When; then Who, with the role after the name; then What at the full width. So nothing scrolls sideways. It is still a table: the headings are visually hidden, never removed, and the table's roles are in the markup, so a screen reader hears each heading with its cell. The table measures its own width, not the window's. A link in a stacked row has a tap area 24px tall. Every other table scrolls inside its container at any width.

And in §3, Detail page layout, the sentence about the audit log and each Activity gains: "On a phone it's a stacked table (§Tables)."

The Page rules don't change. "A collection is a table, even of three" (§2.4) stands, and this is how one kind of table fits a phone.

`docs/design/proposals/audit-links.md` §4 says "On a phone. Nothing changes." The builder adds "*Superseded by `audit-table-phone.md` (#365).*" after it.

## 9. Tests for the builder

**Unit**

- `web/src/components/ui/Table.test.tsx`: with `stack`, the table and its parts have the explicit roles, and the three column headings are still found by role and name. Without `stack`, the markup is as today.
- A new `web/src/components/AuditTable.test.tsx`: it renders a `Table` with `stack`, and a row's cells are in the order When, Who, What.
- jsdom doesn't apply container queries, so the layout itself is tested in e2e.

**e2e**

- `web/e2e/audit.spec.ts:182` and `web/e2e/audit-places.spec.ts:198`, the two "fits a phone" steps, at 320px and at 390px. Add:
  - the card doesn't scroll: its `scrollWidth` equals its `clientWidth`;
  - the What cell starts within 40px of the card's left edge and is at least 240px wide;
  - `getByRole("columnheader")` still finds When, Who and What, and `getByRole("row", { name: … })` still finds the row;
  - no `region` named "Audit log", as nothing scrolls;
  - each link in the row has a box at least 24px tall, and no two boxes overlap.
- `web/e2e/activity.spec.ts`: the same checks once, on one Activity tab at 390px.
- One step at 1280px with the page zoomed, or the card forced to 500px wide, to show the table stacks by its own width.

**Screenshots**

- `web/e2e/visual.spec.ts` has no audit page today. Add the Organization's audit log and one Activity tab to its key pages. It already takes each page at 1280px and 390px in both themes.
- `/dev/components` (`web/src/dev/ComponentGallery.tsx`): add a `Table stack` in a 360px-wide box, beside the same table at full width. `web/e2e/components.spec.ts` then screenshots it in every colour scheme.

**axe**

- `axeInBothThemes` on the audit log at 390px, in `audit.spec.ts`. The gallery's axe run covers the component.

## 10. Decisions for the owner

1. **Which layout on a phone?** Recommended: **A, stacked cells**. Others: B, two columns; C, only What with the rest on a tap.
2. **What decides when it stacks?** Recommended: **the table's own width, under 640px**, by a container query. Other: the window's width, under 640px, which is simpler to explain but leaves a table in a narrow column scrolling.
3. **Are the column headings visible on a phone?** Recommended: **no, hidden from sight and kept for screen readers**. Other: a small "When", "Who", "What" label before each line, which adds three words to every row.
4. **Do When and Who share a line when they fit?** Recommended: **no, always a line each**, so every row has the same shape. Other: share when they fit, which saves 16px on some rows and makes rows differ.
5. **The order of the lines?** Recommended: **When, Who, What**, the column order. Other: Who, What, When, like a chat, which needs the markup's order and the screen's to differ.
6. **Does the rule cover only the audit tables?** Recommended: **yes**, the wording in §8. Other: let any table opt in now. I'd wait for a second table that needs it.
7. **Add the audit log and one Activity tab to the screenshot tests?** Recommended: **yes**, at both widths in both themes: eight new baselines.

*Decided: the owner took every recommendation, 1 to 7.*

## 11. Unsure of

- **Safari and VoiceOver.** The explicit roles are the known fix for a table whose cells are blocks, and current Chromium keeps the semantics even without them. *(inference)* The e2e suite runs Chromium only, so nothing in CI proves it on an iPhone. Someone should read three rows with VoiceOver on a real phone before the pull request merges.
- **640px.** It comes from adding the minimum widths, not from measuring every locale's date. A locale with a much longer date could still scroll a little just above 640px. If it does, the fix is a larger number, not a different design.
- **The sidebar's own breakpoint.** I didn't check where the sidebar becomes a drawer. The container query makes it not matter: the table stacks whenever its card is narrow.
- **Row height.** Five or six entries a screen is fewer than I'd like. Decision 4's other option buys a little back. I think the even rows are worth more.
- **The mockup's sentences** are written by hand to look like the catalogue's. Two may not match `auditSentence` word for word.

## 12. As built

- **`Table stack` and `Row`.** `Table` takes `stack`. Its card is then the container (`@container`), and its parts change under `@max-[40rem]`, Tailwind's `@container (width < 40rem)`. A stacked `Table` gives its rows and cells their roles through a context: its rows are `Row`, a new export of `Table.tsx`, and its cells `Cell`. `SkeletonRows` is unchanged: its rows are `aria-hidden`. A stacked `Table`'s `foot` gets `rowgroup` but isn't laid out for a phone, as no stacked table has one.
- **The audit table's cells** are `WhenCell`, `WhoCell` and `WhatCell` in `AuditTable.tsx`, with the stacked type sizes and the links' padding. The gallery's `Table stack` uses them too, so it shows what the audit log shows.
- **Link padding** differs from §4, as its note says, so that each link's box is exactly its 24px line, and the e2e checks hold it to that.
- **The hover tint** is kept, on the row when stacked.
- **A one-line row is 86px**, not 84px: 10 + 16 + 2 + 24 + 24 + 10.
- **The screenshot tests** serve fixed audit entries, through `page.route`, rather than the stack's: which entries the visual Organization has depends on which tests ran before. They're five, written by `auditSentence`, so §11's last doubt doesn't apply to them: a sentence with three links and Who as a fourth, a long Key Vault secret name with a Failed Pill, Lookout, and a Team owner whose name is plain.
- **The e2e checks** also read Chromium's own accessibility tree, through the DevTools protocol, to show the table, its headings and each row's three cells survive the stacking, not only the attributes.
- **A Team's Activity stacks on a laptop**, beside the page's rail, as §4's note says. Its screenshots are at 1440px too, where it's three columns, as well as at 1280px and 390px, where it stacks.
- **The rule's last sentence** in `direction.md` §3, Tables, names the one other exception: "Every other table scrolls inside its container at any width, except the Team members' choices (§Detail page layout)", which becomes a block for each member under 600px. And the sentence §8 adds to Detail page layout reads "The audit log and each Activity are a stacked table where their card is narrower than 640px (§Tables)", rather than "On a phone it's a stacked table", which read as the audit log alone and as a phone only.
- **Still unsure: Safari and VoiceOver.** Nothing here tests them. Someone should read three rows with VoiceOver on a real iPhone before this merges, as §11 says.

