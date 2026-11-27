# Lookout UI direction

A design system proposal for the Lookout web app (React 19, Tailwind v4, TanStack Router and Query). [`mockup.html`](mockup.html) shows it on the master list, an app registration, a Team and the shell. Everything here is self-hostable: no CDN at runtime, fonts bundled from npm.

## 1. Principles

1. **A control room, not a brochure.** Users are platform and security engineers looking for "what expires next and who owns it." Density where data is dense (tables), air where decisions are made (headers, dialogs).
2. **Tables for lists, cards for objects.** The master list, client secrets, Rotation bindings, members, audit log and deliveries are tables. A card is for one thing with internal structure and its own actions: an Entra tenant, a Key Vault connection, a Note, a summary rail.
3. **One place for actions.** Everything you can do to the object on screen sits in one action group in its header, primary first. Rows get one nowrap action group. Forms that need input open a dialog; they never expand the page in place.
4. **Meaning in colour, never colour alone.** Six pill tones carry status; the text says the same thing the colour does.
5. **Warm and quiet.** Keep the watchtower's warm neutrals and the orange, but orange only for the primary action, the active nav item, links in a sentence, and a data link or a stat card's arrow on hover (§3). Status colours are soft fills with dark text in light mode, and dark fills with light text in dark mode.
6. **Motion you only notice when it's missing.** 120–260ms, one easing curve, and nothing moves when `prefers-reduced-motion` is set.

## 2. Tokens

Tokens are plain CSS custom properties on `:root`, redefined for dark mode, and exposed to Tailwind through `@theme inline` so utilities like `bg-surface` and `text-fg-2` resolve to the variable at use time (and therefore switch with the theme without `dark:` variants).

### 2.1 Colour

All pairs below were checked with the WCAG 2.x formula; every text-on-background pair is at least 4.5:1 (AA for normal text), most are above 7:1.

| Token | Light | Dark | Use |
|---|---|---|---|
| `--bg` | `#f7f5f2` | `#0f0e0d` | page background (`body`) |
| `--surface` | `#ffffff` | `#1a1816` | cards, tables, sidebar, inputs |
| `--surface-2` | `#f4f2ee` | `#23201d` | table headers, hover rows, card footers, nav hover |
| `--surface-3` | `#ebe8e3` | `#2c2824` | pressed/selected, progress track |
| `--border` | `#e4e1dc` | `#2e2a26` | hairlines |
| `--border-strong` | `#cfcac3` | `#3f3a34` | inputs, secondary buttons |
| `--fg` | `#1c1917` | `#f2efe9` | body text (15.4:1 dark) |
| `--fg-2` | `#5c554e` | `#b3aca3` | secondary text (7.3 / 7.9) |
| `--fg-3` | `#6f685f` | `#908780` | labels, captions (5.5 / 5.0; 4.9 / 4.6 on `surface-2`) |
| `--accent` | `#c2410c` | `#fb923c` | primary button fill, active nav, focus |
| `--accent-fg` | `#ffffff` | `#1c0a00` | text on accent (5.2 / 8.5) |
| `--accent-hover` | `#9a3412` | `#fdba74` | |
| `--accent-soft` / `-fg` | `#fdeee3` / `#9a3412` | `#3a1f0f` / `#fdba74` | active nav item, accent pill, filter chips (6.4 / 9.0) |
| `--link` | `#b43b0a` | `#fdba74` | links in a sentence, and data links on hover (5.9 / 10.5) |
| `--ring` | `#ea580c` | `#fb923c` | focus ring (never used for text) |
| `--danger` / `-fg` | `#b91c1c` / `#fff` | `#f87171` / `#1f0505` | danger text, solid danger button (6.5 / 6.4) |
| `--danger-soft` / `-fg` | `#fdecec` / `#991b1b` | `#3b1414` / `#fca5a5` | critical pill, danger callout (7.3 / 8.5) |
| `--warning-soft` / `-fg` | `#fdf3dc` / `#8a4b06` | `#3a2a08` / `#fcd34d` | warning pill, callout (6.2 / 9.6) |
| `--success-soft` / `-fg` | `#e6f6ea` / `#166534` | `#0f2e1a` / `#86efac` | Managed, Active, Sent (6.4 / 10.5) |
| `--info-soft` / `-fg` | `#e8f0fe` / `#1e40af` | `#12233f` / `#93c5fd` | connections, informational (7.6 / 8.7) |
| `--neutral-soft` / `-fg` | `#efede9` / `#4a443e` | `#2c2824` / `#d6d0c8` | Unmanaged, counts |
| `--scrim` | `rgba(28,25,23,.45)` | `rgba(0,0,0,.6)` | dialog backdrop, drawer |
| `--mark-sky-1` / `--mark-sky-2` | `#ea580c` / `#f59e0b` | `#df5b17` / `#e99b17` | the brand mark's sky gradient, top to bottom (§7) |
| `--mark-sun` | `#fcd34d` | `#f3ce56` | the brand mark's sun and window band |
| `--mark-ink` | `#3b1a35` | `#391c34` | the brand mark's tower and ridge |

Notes:

- `--accent` light is orange-700, not the current orange-600: white text on orange-600 is 3.56:1 and fails AA. Dark mode flips to orange-400 with near-black text, which is both higher contrast (8.5:1) and reads as modern.
- The brand mark keeps its own four colours (`--mark-sky-1`, `--mark-sky-2`, `--mark-sun`, `--mark-ink`), only for the mark. In dark mode they're 10% less saturated (HSL), so the tile doesn't glow.
- Red is reserved for "expires in < 7 days", a Many severity, destructive actions and errors. Amber for "< 30 days", a Some severity, pending, superseded-awaiting-cleanup. Green for Managed/Active/Sent and a None severity. Blue for Lookout's own connections. Grey for Unmanaged and counts.
- A severity figure (a stat card's number, icon and bar, §3) uses `--success-soft-fg`, `--warning-soft-fg` or `--danger-soft-fg` straight on `--surface`, with no soft fill. On `--surface` / `--surface-2` (hover) they are 7.1 / 6.4 (success), 6.8 / 6.1 (warning) and 8.3 / 7.4 (danger) in light, and 12.6 / 11.5, 12.3 / 11.2 and 9.3 / 8.5 in dark; the bar against its `--surface-3` track is 5.6:1 or better.

### 2.2 Typography

Font: **Inter Variable** via `@fontsource-variable/inter` (bundled, no CDN), with `font-feature-settings: "cv11", "ss01"` for the single-storey a and open digits. Mono: `ui-monospace, "SF Mono", Menlo, Consolas` system stack; add `@fontsource-variable/jetbrains-mono` only if the system stack proves inconsistent (it's fine on macOS and Windows 11).

| Role | Size / line | Weight | Tailwind |
|---|---|---|---|
| Page title | 22 / 28 | 600, `-0.01em` | `text-[22px]/7 font-semibold tracking-tight` → `text-title` |
| Section heading | 15 / 22 | 600 | `text-heading` |
| Card heading | 14 / 20 | 600 | `text-subheading` |
| Body | 14 / 21 | 400 | `text-body` (base) |
| Secondary / help | 13 / 19 | 400, `--fg-2` | `text-sm` |
| Caption, labels, table header | 12 / 16 | 500, `--fg-3` | `text-xs` |
| Nav group label | 11 / 16 | 600, uppercase, `0.06em` | |
| Code / IDs | 0.86em mono | 400 | `font-mono` |

Numbers in tables use `font-variant-numeric: tabular-nums`. Dates render as `16 Nov 2026, 09:46` (`Intl.DateTimeFormat` with `dateStyle: "medium", timeStyle: "short"`) with the ISO value in `datetime` and a tooltip for the full timestamp. `Time` takes an optional IANA `timeZone` for a moment that sits beside a schedule set in that zone, such as a digest's next send: it then shows the moment in that zone and names it (`23 Nov 2026, 08:00 GMT`, the zone's short name from `timeZoneName: "short"`), and the tooltip stays in the browser's; relative text (`40 s ago`) only in addition, never instead.

### 2.3 Spacing and radius

- Spacing: Tailwind's 4px scale. Page gutter 32px (desktop), 24px (tablet), 16px (phone). Section gap 28px. Card padding 16px/18px. Table cell 9px 10px. Control gap 8px.
- Radius: `--radius-sm` 6px (buttons, inputs, pills' container), `--radius-md` 10px (callouts, small panels), `--radius-lg` 14px (cards, tables, dialogs), `--radius-pill` 999px.
- Control heights: 34px default, 28px small (table rows), 24px extra-small (inline in cards).

### 2.4 Elevation and surfaces

Three levels, expressed with background and a hairline rather than heavy shadows:

| Level | What | Treatment |
|---|---|---|
| 0 | page | `--bg` |
| 1 | card, table container, sidebar | `--surface`, 1px `--border`, `--shadow-sm` (1px, 6% alpha) |
| 2 | popover, dropdown, toast | `--surface`, border, `--shadow-md` |
| 3 | dialog | `--surface`, `--shadow-lg`, scrim |

The shadows are tokens too, darker in dark mode so they still read against `--bg`:

| Token | Light | Dark |
|---|---|---|
| `--shadow-sm` | `0 1px 2px rgba(28,25,23,.06)` | `0 1px 2px rgba(0,0,0,.4)` |
| `--shadow-md` | `0 4px 12px -2px rgba(28,25,23,.1), 0 1px 3px rgba(28,25,23,.06)` | `0 4px 12px -2px rgba(0,0,0,.5), 0 1px 3px rgba(0,0,0,.4)` |
| `--shadow-lg` | `0 20px 40px -12px rgba(28,25,23,.25)` | `0 20px 40px -12px rgba(0,0,0,.7)` |

**When a card, when a table.** A collection is a table, even of three: the rows are the same shape and you compare across them (master list, client secrets, Rotation bindings, members, requests, audit, deliveries). A row shows a name, one state pill, one date or count, and one line of detail, never a paragraph. A card is for one object with internal structure or its own actions, where there are few (Entra tenant, Key Vault connection, Subscription, Note, summary rail). Never a card per table row. The master list's expanded row is a nested mini-table on `--surface-2`.

## 3. Component patterns

### Page rules

How a page is laid out is in: When a card, when a table (§2), Buttons and action groups, Page header, Pills, Tables, Dialogs, Empty states, Detail page layout, and Naming (§9). Read them before adding or changing a page or section.

They're defaults. If a feature truly needs something different, its pull request says why, for a reviewer or the owner to judge. If the same exception comes up twice, that pull request changes the rule here rather than working around it.

### Buttons and action groups

- Variants: `primary` (accent fill), `secondary` (surface + strong border; the default), `ghost` (no border, `--fg-2`), `danger` (ghost in red; confirm in a dialog), `danger-solid` (the dialog's confirm button only).
- Sizes: `md` 34px, `sm` 28px, `xs` 24px. Optional leading icon (15px).
- An **action group** is `inline-flex gap-1.5 whitespace-nowrap`, primary first, then secondary, then red ghost, then a divider, then ghost utilities (Subscribe, Refresh). Where those would take a second line, they go behind one ghost ⋯ with no divider, as on the app registration page. The action that removes the object is always last, so after the utilities too, with a divider between them (`Subscribe`, divider, `Delete Team…`). Rows use `sm`; cards `sm`/`xs`; headers `md`.
- A **stacked** action group (`ActionGroup stacked`) is one column, primary on top, each button as wide as the widest, so the pair reads as one group. Only a table row on a phone uses it, where side by side the actions would cover the row's name, as they stay put while the table scrolls: the app registration lists' `Claim` over `Request` (§Detail page layout).
- One primary per view. In the master list the row's `Claim` is primary because it is the row's main verb; the page header then has no primary (`Subscribe to this filter` is secondary).
- Destructive actions are never primary and never on the same visual weight as the primary: they're red ghosts. The one that removes the object, such as `Delete Team…`, is last in its header's action group and is confirmed in a dialog (§Dialogs); it never gets a card of its own.
- Loading: the button keeps its width, swaps its icon for a 14px spinner and sets `aria-busy`; label becomes present-progressive (`Claiming…`). A button focus returns to as its action starts, such as a menu's trigger, stays focusable while loading (`keepFocus`: `aria-disabled` rather than `disabled`), so focus doesn't drop to the page.

### Links

Anything in the page that opens another page shows it before it's hovered, as a phone has no hover. For text, the sign is the underline, not the colour (WCAG 1.4.1): a **solid** underline opens a page, a **dotted** one shows more here, and text with neither isn't a link. Text that isn't clickable is never underlined.

- **Text link** (`linkStyles`): a link in a sentence, or an action written as text, such as "Clear filters". `--link`, with a 1px underline offset 2px, 2px on hover.
- **Data link** (`dataLinkStyles`): a link that is itself data, in a table, a list row or a definition list: an object's name, a Team in a column, a count. It keeps the data's colour, `--fg`, at the weight its place gives it (500 for a row's own name), with a 1px `--fg-3` underline offset 3px (5.5:1 on `--surface` in light, 5.0:1 in dark; 4.9 and 4.6 on `--surface-2`). On hover the text and the underline turn `--link`, and the underline 2px. So a row's only orange at rest is its primary button and its accent Pill, and a name is never the colour of the severity Pill beside it.
- **Pill link** (`pillLinkStyles`): a Pill that opens the list behind it, such as a Team's expired count. The Pill's text is underlined in its own colour, 2px on hover. A Pill with no underline does nothing.
- **More here** (`moreStyles`): a short answer that shows the rest in a popover, such as Write access "Yes" or "+2". A dotted underline.
- Focus is the `--ring` outline, as everywhere. Links have no visited colour: they open views, not documents.
- Buttons, tabs, sidebar items, menu items and breadcrumbs keep their own shapes and aren't underlined. A stat card has an arrow (below).
- ESLint fails on an underline that only shows on hover (`hover:underline`), and on `text-link` outside these styles.

### Page header

`[breadcrumb in top bar]` then `title + pills` on the left, `description` beneath (max 70ch), action group on the right, wrapping under the title on phones with the primary stretched. The header is not sticky; the top bar is.

- Every page has one header and one action group. Everything you can do to the object is in it, and so is a tab's own action (Register a vault, or Deliveries' ghost Refresh), which shows only while its tab is open. A page whose tabs are routes, or whose tabs have actions of their own, is a `TabbedPage` (`web/src/components/TabbedPage.tsx`): the tabs put theirs there with `PageAction`, before the page's own, and what's said of the page whichever tab is open, such as Deleted in Entra, goes between the header and the tabs. An action on what a filter bar shows, such as the audit log's Export, stays with the filters.
- The description, like a section's intro, is one line about the object, or nothing. What Lookout does belongs in the empty state, the field help or the docs.
- A page that can't show its content still has a header. An unknown address is "Page not found", and a page that fails to render, or can't read the session, is "Something went wrong": each is over a danger `Callout` saying what to do next, in the shell when the session is known, and neither shows an error's own text. A routed tab that fails to render shows that `Callout` in its panel, under the page's header and tabs; a local tab that does takes the whole page with it. A query that fails isn't a failed page: the page keeps its title, or says what it couldn't load ("Couldn’t load the Team"), over an `ErrorAlert` with the error's message: when the API answered, its own, which says what to do.
- A page for Organization admins shows anyone else only `AdminsOnly`: an info `Callout` saying "Only Organization admins can see …" and "Ask an Organization admin …", and then where they can find what's theirs. It asks the API for nothing.

### Pills (badges, status)

22px, 11.5px/500, pill radius, soft fill + strong text, with a 6px dot for *status* (Expires in 1 day, Deleted in Entra, Active, Request pending, Self-rotation on) and no dot for *classification* (Managed, Unmanaged, Entra connection, Team owner). `pill--outline` for values that aren't a status (`Yes`, `No expiry`). Tone comes from a `tone` prop, never free colour classes. Deleted in Entra is danger, as it needs attention.

### Tables

Container with border, lg radius, `--surface`; header row on `--surface-2`, sticky inside the scroll container; 12px/500 `--fg-3` header text; `tabular-nums` right-aligned numeric columns; row hover on `--surface-2` at 60% (a reading aid across wide rows: a row itself is never clickable, its name is a data link); the actions column right-aligned and `nowrap`, its heading visually hidden by `Table` itself; the expander a 24px icon button that rotates 90° when open; an optional `foot` (a `tfoot` on `--surface-2`, 12px `--fg-2`) for totals, such as how many Team members get each group of a Team's email; wide tables scroll inside the container, never the page. A `role="status"` line above the table, `ListStatus`, reports the list, the same way everywhere: the count in bold, the noun, then each qualifier, such as an active filter, after ` · `, with no full stop (**1** Team · Your Teams; **1** of 2 members · “fabrikam”; **6** app registrations · matching these filters). While the list loads the line is there but empty, so its place is kept and a screen reader hears the count arrive.

### Forms and fields

`Field` = label (12px/500) + control + optional help (12px `--fg-3`) + error (12px danger). Controls are 34px, `--surface`, `--border-strong`, focus = `--ring` border + 3px 25% ring. Selects are styled (custom chevron, `appearance: none`), with `color-scheme` set so native popups match the theme. Settings forms group into cards with a single sticky-bottom save bar when the form is long (Defaults), which under 640px ends the form instead, so it never covers a setting; short forms save inline. While a form that saves with a button differs from what's saved, it says "Not saved yet." (500, `--fg`) beside its line about what's saved, such as a digest's "It’s off.", and that line describes its Save (`aria-describedby`), as its Save may be secondary. `Locked` checkboxes align in a fixed column beside the control.

**Member search** (`MemberSearch`) is how every form picks an Organization member, never a select of everyone: a combobox `Input` with its results in a listbox under it (avatar, name, email; `--accent-soft` with a check for the one picked, a `--ring` inset for the one the arrow keys highlight). It searches 300ms after typing stops, from 2 characters, and shows at most 20 results. Enter only ever picks, so it never submits the form with a name half typed, and the Enter that confirms IME composition, as for Japanese, doesn't pick.

**Team search** (`TeamSearch`) is how every form and filter picks a Team, never a select of every Team, since an Organization can have more Teams than one list holds: a combobox `Input` with its results in a listbox under it (`--accent-soft` with a check for the one picked, a `--ring` inset for the one the arrow keys highlight). It searches 250ms after typing stops and shows at most 20 Teams, saying when more match. Claim and Request list the Teams you can manage before you type, with the first picked; filters, Subscriptions and Key Vaults’ “Add a Team” search once you type, and show the Team picked as a chip or a list item by name. As in Member search, Enter only ever picks, so it never submits the form with a name half typed, and the Enter that confirms IME composition doesn't pick.

The audit filters' app registration search (`AppRegistrationPicker` in `components/AuditFilterBar.tsx`) ignores IME composition keys too, so the Enter that confirms Japanese chooses nothing.

### Switches

`Switch`: a setting that takes effect the moment it's pressed, with no Save, such as which groups of a Team's email you get. A `button` with `role="switch"` and `aria-checked`, so Space and Enter press it: a 36×20px pill track, `--surface-3` with a 1px `--border-strong` inset when off and `--accent` when on, and a 16px thumb, `--fg-3` off and `--accent-fg` on, sliding 16px at 120ms (none under reduced motion). Its state is written beside it, On (`--fg-2`) or Off (`--fg-3`), 12.5px/500, so colour isn't the only signal; the text is `aria-hidden`, as the switch states itself. Focus: a 2px `--ring` outline offset 2px. Its label sits before it, or, in a grid whose columns name each switch, is hidden and kept as its accessible name ("Team digest from Payments").

- **Disabled**: the track at 50% opacity, the state text left at full contrast; not focusable.
- **Locked**: can't change, for a rule rather than a permission (a Team owner always gets Needs attention). 50% opacity with `aria-disabled`, so it stays focusable, and a lock icon and the reason ("Always on for Team owners", 12px/500 `--fg-3`) in place of the state, as its description. The reason says the state too.
- A change saves at once and shows at once; if saving fails, the switch goes back and an `ErrorAlert` under its row says why. A success shows a toast ("Routine updates from the Payments Team turned off.").
- A grid of switches, such as From your Teams, has a column for each with a heading and a line of what it covers; under 600px of container width each row becomes a block, and each switch shows its own label and line, with a locked one's reason in that line, so the switches stay in one column.
- **From an email's stop link** (`?team=…&stop=routine`, email.md §3.8), From your Teams marks that Team’s row, `--surface-2` with a 3px `--accent` inset bar on its left (not `--accent-soft`, on which an Off switch’s `--fg-3` state fails contrast in dark), scrolls it into view, and asks in a `Dialog` before it turns anything off: "Turn off Routine updates from the Payments Team?", one paragraph of what stops, what the member keeps from the Team and that they can turn it back on here, and a footer of "Keep getting them" (secondary, a `DialogClose`) and "Turn off" (primary: it's undone with one press, so not danger-solid). "Turn off" saves as the switch does, with its toast; either button closes the dialog and sends focus to that switch, and the row stays marked. Opening the link changes nothing, and once read it leaves the URL, so a reload doesn't ask again. A link the page can't act on shows a `Callout` at the top of the card instead, and nothing else changes: warning "Lookout can’t read that link" for a group or Team it doesn't know; info for a Team the member isn't on ("That Team isn’t one of yours"), a group already off ("You’ve already turned off Routine updates from the Payments Team") and a Team owner's Needs attention ("Team owners always get these").

### Chips

`Chip`: one value in a short list someone builds, such as an allowed domain. A pill at least 24px tall (12px radius), `--accent-soft` with `--accent-soft-fg` 12px/500 text, the value wrapping anywhere when it's longer than the line, so its end stays visible, an optional note after it at 400 ("· sender"), and, if it can be removed, an 18px round × button (its own text colour, `currentColor`, at 15% on hover, the `--ring` focus) whose accessible name says what it removes ("Remove fabrikam.example"). Chips sit in a `ul` named for what they list, 6px apart, wrapping. `SuggestionChip`: a value Lookout suggests adding, one press to add: a pill button, at least 24px tall and wrapping as a `Chip` does, with a dashed `--border-strong` border on `--surface`, `--fg-2` text with a + icon (hover `--surface-2` and `--fg`), and an optional note in `--fg-3` ("· 3 members"). Its accessible name is its text after a verb only screen readers read ("Allow fabrikam.example · 3 members"), so it contains what it shows, as voice control needs. Both are disabled at 50% opacity.

### Dialogs

Native `<dialog>` semantics via Radix Dialog: title, one paragraph of consequence, fields, footer with `Cancel` (secondary) and the verb (primary or danger-solid). Where the verb is itself to cancel or turn off, the way out says what stays instead ("Keep request", "Keep getting them"). Focus goes to the first field, returns to the trigger on close, Escape closes, the backdrop is `--scrim`. Used for: Claim, Request, Release, Create/Edit Rotation binding, Create a Team, Add a member, Register an Entra tenant, every delete, and confirming an email's stop link (§Switches). Removing something that takes other things with it (a Team, an Entra tenant, a Registered vault) asks for its name to be typed, inside the dialog.

### Toasts

Bottom-right, 360px, `--surface` + border + `--shadow-md`, icon by tone, title (a sentence, with its full stop) + one line, dismiss button, 6s auto-dismiss (paused on hover), `aria-live="polite"`. Used for successes that don't change the page (`Refreshed from Entra.`, `Claimed billing-api for the Payments Team directly.`, `Saved the extra addresses’ schedule.`). Errors that need reading stay as inline callouts near the cause.

### Tabs

One component for both routed (TanStack `Link`) and local (`role="tab"`) tabs: 13.5px/500, 2px accent bar under the active tab inset 8px, optional count pill, arrow-key navigation for the local variant, overflow scroll, with the row fading out (a 32px `mask-image` gradient, so it works on any background) at each end that has tabs hidden past it, so a row wider than a phone shows that it scrolls; a tab that takes focus, such as by the arrow keys, scrolls fully into view, clear of the fade (`scroll-padding-inline` the fade's width) (the sidebar removes the twelve-tab case; the Team page has four).

### Callouts

Inline notice with tone (`info`, `warning`, `danger`, `success`), 16px icon, md radius, soft fill. Replaces `Notice` and `ErrorAlert`.

### Empty states

Dashed border, lg radius, centred: 28px icon, 14px/600 title, one sentence, optional primary-small action. Variants for "nothing yet" (with action) and "nothing matches" (with Clear filters). Every empty collection shows one, naming what it is and what to do; only a definition list's row says "None", in `--fg-3`, and a list inside a card with its own Add button says so in a line ("No extra addresses.").

### Stat cards

`StatCard`: one count, or one share, that links to the list behind it, as on the Overview. A card is `--surface`, border, lg radius, 16px padding, `--surface-2` and `--border-strong` on hover: a 12px/500 `--fg-3` label, the count at 28/32 600 `tabular-nums`, and a 12px `--fg-2` detail line at the bottom. A 14px right arrow ends the label row, `--fg-3` and `--link` on hover, so the whole card reads as something that opens before it's hovered; it's an arrow because a chevron means expand here, and the label isn't underlined because the whole card is the link. Four across from 1180px, two below.

- **Plain** cards (coverage and workload: App registrations, Unmanaged app registrations, Unmanaged client secrets, Requests) are uncoloured. The two unmanaged cards show the share itself, "94%", with the counts and the managed side in the detail ("655 of 700 active client secrets. 45 have a Rotation binding"; "148 of 412. 264 managed by a Team or Lookout"), as the managed count moves long before a high share does. Unmanaged client secrets is of the active ones only, as expired ones have a card of their own. With nothing to measure they show 0, not 0%, which would read as full coverage.
- **Severity** cards (Needs attention) colour the count by the proportion rule in `web/src/severity.ts`: **None** at 0 (success, circle-check), **Many** at 10% or more of the total and at least 3 (danger, octagon), and **Some** otherwise (warning, triangle). With no total, nothing is coloured. Some cards set their own: any Broken or failing Rotation binding is Many, with a Pill for each state ("1 Broken", "3 paused"), and orphaned client secrets are never more than Some, and have no share or bar, only the word: they may be active or expired, so neither total fits. Their bar's place is left empty, so the row lines up. The expired and expiring cards say "unmanaged" in their labels ("Expired, unmanaged", "Expiring in 30 days, unmanaged"), here and for a Team: Lookout rotates the others itself. Expiring is a share of the active client secrets, expired of all of them. Pills wrap onto more lines in a narrow card, and one still too wide is cut short, so none runs past the card. Under the count, a 4px bar of the share (`aria-hidden`, on a `--surface-3` track, at least 3% wide when above 0), then a dotted `Pill` with the word and the share ("Many · 31%", "<1%" under 1%, never "100%" unless it's all of them), then the total in the detail ("of 1,012 client secrets, on 97 app registrations"). Colour is never the only signal: the icon's shape, the word, the share and the total say it too, and the link's accessible name says it in one sentence, label first.
- The count counts the unit its label names; where that differs from the list it opens, which has one row per app registration, the detail says how many app registrations that is.
- Loading shows skeleton blocks; a count that failed shows a dash with "Couldn't count them" for screen readers, and the page says why once in an `ErrorAlert`, not on each card.
- In a table or a definition list, `SeverityCount` shows the same severity as a `Pill` with the icon in place of the dot ("14 · 19%"), and 0 as a plain 0. A Team's unmanaged client secrets, coverage, are a plain count with their share in `--fg-2` ("9 · 15%"). What Lookout rotates itself, Rotating in 30 days and Superseded, still working, is below a rule on the Team page, as plain counts that link to their lists: neither needs anyone, and Lookout can't see whether anything still uses a superseded client secret. "Works until" says when it stops; never "in use".

### Loading

Skeleton rows (3) with the table header visible; skeleton blocks for cards; never a lone `Loading…`. Mutations show spinners in their buttons.

### App shell

- **Sidebar** 248px, `--surface`, brand at the top, Organization switcher (card-style button opening a Radix DropdownMenu), three nav groups (Organization: Overview, App registrations, Teams, Requests and Notifications; Administration, admins only: Members, whose tabs are Members and Invitations, as the member directory is for admins alone (ADR-0012), Entra tenants, Key Vaults, whose routed tabs are Vaults and Connections, Defaults, Email, whose routed tabs are Mail connection, Deliveries and Extra addresses, and Audit log; Platform, operators only, with the operator console's Organizations, Platform operators and Audit log), each item icon + label, active = `--accent-soft`. Notifications, for every member, is everything Lookout emails them about the Organization: their Organization digest, "From your Teams" (a row for each of their Teams, linking to its Notifications tab, with a `Switch` for each group of its email: Team digest, Routine updates and Needs attention, each saving as it's pressed) and their Subscriptions; settings live with whoever owns them, so Organization admins are pointed from there to Defaults' Notification timing and to Email. Requests, in the Organization group for every member, shows a count pill of the pending requests you can decide, and none when there's nothing to decide (`aria-label="Requests, 3 to decide"`). Footer: avatar, name, email, menu (Account, theme, Sign out). Outside an Organization's pages, the sidebar is for the Default Organization.
- **Top bar** 52px, translucent `--bg` with blur, hamburger (phone), breadcrumb built from the route tree (each route's `staticData.crumb`), right-side status (`Synced 40 s ago`: the stalest of the Organization's Entra tenants; "Can't sync" after a `--danger` triangle while one can't, by the Entra tenants table's rule, and "Last sync failed" after a `--warning-soft-fg` one while one's last sync failed but its syncs aren't failing yet; hidden on a phone), then the Help menu, on a phone too: a ghost icon button opening a DropdownMenu of external links (Documentation, Source code on GitHub, Report a bug, Report a security issue), each opening a new tab with `rel="noreferrer noopener"` and a trailing external-link icon, and last the running version (`DropdownMenuText`): an item that does nothing, so the arrow keys reach it and a screen reader reads "Lookout version 0.4.1". Its bug link carries the version only, never anything about the deployment or the open page. `LOOKOUT_PROJECT_LINKS=false` leaves only the version in the menu. The sign-in page shows the same Source code and Report a bug links, with no version: only signed-in people see it.
- **Content** max 1280px, gutters per §2.3.
- Below 860px the sidebar is a drawer with scrim; Escape and scrim-click close it.

### Detail page layout

Two columns above 1024px: main `minmax(0,1fr)`, rail 300px sticky. Rail holds Details (definition list), Note, digest/summary. Below 1024px the rail follows the main column. What waits on a decision, such as pending Claim requests, comes before both, at every width. A page whose main content is a wide table has no rail: Details is a tab, its definition list in a grid.

Tabs when the page has two or more collections or long content; stacked sections only when every section fits one screen (a member's page). A tab is routed or in the URL (`?tab=`), so a link can open it. Activity is the last tab; at Organization and Platform level, the audit log is a page of its own.

A Team's Notifications tab holds its Team digest settings, then "Who gets this Team's email", for its Team members and Organization admins only. Team owners and Organization admins see a read-only table of each Team member's choices (On in `--success-soft-fg`, Off in `--fg-3`, a lock and "Always on" for a Team owner's Needs attention), with a foot of how many get each group; under 600px of container width, a block for each member with all three groups, and the counts in a line under them, so nothing hides past a scroll edge a phone doesn't show. Other Team members see only those counts, in a definition list. Nobody changes another member's choice: each changes their own on the Notifications page, which the card links to.

Under the members, Team owners and Organization admins, and nobody else, see the Team's **Extra addresses**: a heading with its count ("3 of 20") and a line on what they're for, and "Add an address" (a `Button`, disabled at the limit or while no domain is allowed, with a `title` saying so). Each address is a row like From your Teams': the address (600, taking the width the switches leave, and breaking before its `@` with a `<wbr>`, and inside a part only when that part alone doesn't fit: `overflow-wrap: break-word`) over a 12.5px `--fg-2` line ("Gets 1 of 3. Last sent 16 Nov.", "Paused. Gets nothing.", "Last email failed." in `--danger`), a `Switch` for each group named "Team digest to it-stakeholders@contoso.example", and a ghost `ConfirmDialog` Remove. An address that gets nothing whatever its switches say shows why in a `Pill`: "Blocked: domain not allowed" (danger), its switches disabled, or "Now a Team member" (neutral), whose own choices apply. Under 600px of container width each row becomes a block, each switch with its own label and line, as the From your Teams rows do. The add dialog has one `Field` for the address, with the allowed domains as its help ("Must be at contoso.example or fabrikam.example."), a fieldset of three `Checkbox`es, the Team digest alone ticked to start, and an info `Callout` saying Lookout emails the address once now. It refuses what it can before sending, and shows the server's refusals about the address under the field.

Email's Extra addresses tab, for Organization admins only, is three `Card`s. The first, "Organization digest", has its cadence `Pill` and a ghost "Change schedule" button opening a `Dialog` of the schedule's fields; its description says what they're for, and their shared schedule and next send in the Organization's time zone. A `Table` lists each address (600, breaking before its `@`), its version as a `Select` (Member, Admin) that saves as it changes to Member, and asks first before it changes to Admin, in a `Dialog` ("Send it-leadership@contoso.example the Admin version?") with the add dialog's warning `Callout` and "Use the Admin version", when Lookout last emailed it ("Not emailed yet", "Last email failed" in `--danger`, or a danger `Pill` "Blocked: domain not allowed" and why, its `Select` then disabled), and a ghost `ConfirmDialog` Remove. The footer has "Add an address" (a `Button`, disabled at the limit or while no domain is allowed) and the count ("3 of 20") with what the Admin version adds. The add dialog has a `Field` for the address, with the allowed domains as its help, two `Radio`s for the version, Member to start, and a warning `Callout` once Admin is chosen: "The Admin version names your Entra connections and their problems. Everyone who can read this mailbox will see it." The second `Card`, "Allowed domains", lists them as removable `Chip`s in a list named "Allowed domains", the sender mailbox's marked "sender"; under them a `Field` "Add a domain" with an Add `Button`, which refuses an address, a wildcard or anything else that isn't a domain before sending; then "Your members also use:" and a `SuggestionChip` for each domain members use that isn't allowed yet, with its count ("fabrikam.example · 3 members"), one press to allow it; then, under a `--border` rule, an "Any domain" `Switch`, with a warning `Callout` while it's on ("Team owners can send Contoso's email … to any address"), and a warning `Callout` while no domain is allowed. Each change saves at once, as a `Switch` does, with a toast ("Allowed fabrikam.example."). One that narrows them, removing a domain or turning Any domain off, asks the server first how many extra addresses it would block (a dry run) and, if any, asks in a `Dialog` ("Remove fabrikam.example?") with a warning `Callout` ("This blocks 3 extra addresses, on Teams, the Organization digest or Rotation bindings.") and a danger-solid "Block 3 extra addresses". The third `Card`, "Notification contact", with a neutral "Optional" `Pill`, is one `Field` and a Save `Button`, disabled until it changes; empty clears it. Members never see the tab, the addresses or the settings: the Email page tells them it's for Organization admins.

A row of the **app registration lists**, the master list and a Team's App registrations tab, hints at its Rotation bindings on a 12px line under the name: "6 Rotation bindings · 1 rotating", the count a data link to them, named "6 Rotation bindings of Payroll API, 3 need attention", or "No Rotation bindings" in `--fg-3` where a Team claims it. An unclaimed one with none has no line. When some need attention it also has the page's danger dot Pill, "3 need attention", not a link: beside the name's own Pill where the list is at least 1100px wide, else after that line, and on a phone among the Pills under the name. The line wraps rather than being cut short, and the Pill never shortens. There's no column for them. On a phone (a list under 640px wide) a row's actions are a stacked action group, `Claim` over `Request`, and "Can’t be claimed" wraps to two lines, so at 320px the name, and the tenant and Pills under it, have room beside them and the table doesn't scroll.

The **app registration page** is a `TabbedPage` with its open tab in the URL (`?tab=`): Rotation bindings (the one it opens on), Client secrets and Certificates, each counted, then Details (its properties with its Entra owners, then its Note) and, for those who may see it, Activity, which loads once it's opened. Its header has its `Pill`s, with a danger dot "3 need attention", a line of its Entra tenant, write mode and Team, Create a Rotation binding (primary, while its tab is open), Claim and Request or Release, and ⋯ (Subscribe, Refresh from Entra). What waits on a decision, a failed reload, and Deleted in Entra come between the header and the tabs. What the page says there, a tab doesn't say again. A connection's app registration has Client secret rotation as its first tab instead: one line, over a `Card` of its self-rotation whose footer says where it's managed. Every panel stays mounted, so a half-written Note or an Activity's filters are there on coming back.

**Entra tenants**, for Organization admins only (anyone else gets `AdminsOnly`), is a `Table` of the Organization's Entra tenants, a row of about 62px each, under the header's one line ("The Entra directories Lookout reads, each through its Entra connection.") and its primary, Register an Entra tenant. Each row has the name as a data link to the Entra tenant's page, over its tenant ID in 12px mono; its write mode `Pill` (outline "Not checked yet" before the first check); its app registrations, right-aligned in `tabular-nums`, or "—" before its first sync; its sync, a `Pill` over a 12px line (success dot "Synced" over "19 s ago · full sync 25 Nov 2026"; danger dot "Failing" over "Since 24 Nov 2026, 21:40", in `--danger`; danger dot "Stopped" over "Write mode Insufficient", or "Write mode Insufficient · last synced 3 h ago" once it has synced, in `--danger`, whatever its last sync's error or `failingSince` say, as that write mode stops each sync; info dot "Syncing" over "First sync running"; neutral "Never synced" over "Registered 2 min ago"; and, after a sync that failed though its syncs aren't failing yet, its own `Pill` over "Last sync failed 3 min ago" in `--warning-soft-fg`, as a Rotation binding's last failed rotation is); its sign-in, an outline "Allowed" over "Approved", "Not yet approved" or "Approval unknown", or "—"; and a ghost ⋯, "Actions for Contoso" (Open, Test the connection, Edit…, then after a divider Remove…), whose dialogs are the page's. Those that can't sync come first: their syncs are failing as the Overview counts them (`failingSince`: not after one that failed, nor for less than 10 minutes of what may pass, nor just after a new client secret is saved), or their write mode is Insufficient, which stops each sync: a sync it stops keeps its error and counts no failure, and `failingSince` stays as it was, often set, as a sync that lost consent fails before the next permission check finds Insufficient (`cantSync` in `web/src/entraTenants.ts`, the one rule for the table, its line, its status line and the page's Pill). Then come those never synced, then the rest, each by name; there's no column sort. While any can't sync, a one-line danger `Callout` with 7px padding says "2 Entra tenants can't sync." with a text button "Show only those", and "Show all" once filtered, as the Rotation bindings tab does; it isn't an alert. The status line counts them: **10** Entra tenants · 2 can't sync · 2 never synced. What Test found is said above, naming the tenant. Under 640px of container width the write mode and sync `Pill`s go under the ID, over one 12px line ("Last synced 2 h ago · 41 app registrations · sign-in allowed"), with only the ⋯ beside the name, so the table doesn't scroll. One, three and ten tenants are the same rows.

An **Entra tenant's page** (`/o/<slug>/entra-tenants/<tenant ID>`), for Organization admins only, is its Entra connection's page too: the connection has none of its own. It's a `TabbedPage` with no rail, its open tab in the URL (`?tab=`): Connection (the one it opens on), App registrations (counted: the app registration list filtered to the tenant, with its own Claim and Request, loaded once opened), Details and Activity (the audit log's entries related to the tenant, loaded once opened). Its header has the name, then its `Pill`s (write mode, or an outline "Write mode not checked yet"; "Users may sign in"; a danger dot "Can't sync" by the table's rule, or else, while its last sync failed but its syncs aren't failing yet, a warning dot "Last sync failed"; the dotted self-rotation `Pill`), a line of its tenant ID in mono, how many app registrations (none before its first sync, which isn't known to be 0) and its sync in words ("synced 19 s ago", "never synced", "failing since 24 Nov 2026", "stopped: write mode Insufficient · last synced 3 h ago", "synced 2 min ago · last sync failed"), and its actions: Test the connection (secondary: the page has no primary), Edit…, ⋯ (Copy the admin-consent link), a divider, and Remove… (red ghost, last), whose dialog asks for its name and then goes back to Entra tenants. Between the header and the tabs, as they hold whichever tab is open: a client secret Lookout can't decrypt, the last sync's failure (a `Callout` with the API's message: danger while it can't sync, warning while its syncs aren't failing yet, as a Rotation binding's last failed rotation is) and the result of Test (`role="status"`). The Connection tab starts with an Insufficient write mode's danger `Callout` ("The connection can't read every app registration. Grant it …, then Test the connection."); Read-only is a warning `Pill` and its sentence, with no `Callout`, as Lookout still syncs. Then two `Card`s side by side from 1024px: **Client secret** (when it was set, its expiry `Pill`, and `SelfRotationStatus` with its toggle and superseded client secrets) and **Access** (the write mode's `Pill` and what it lets Lookout do, the granted permissions in mono, the client secret lifetime limit, the last sync and full sync, and when the permissions were checked, with a footer saying when Lookout checks them). Details is a **Details** `Card` (tenant ID, connection client ID, registered, Users may sign in, which Edit changes) beside a **Sign-in** `Card` (the approval `Pill`, what it means, the admin-consent link wrapping anywhere, the sign-in client ID, last checked, and Copy the admin-consent link). Neither problem `Callout` is an alert: each was so when the page loaded. A tenant that has never synced says so in its line, with no `Callout`, and its App registrations tab, with no count, says "Nothing synced yet. Lookout syncs within a minute of registering."; while Insufficient stops it, the tab says what to do instead ("Lookout can't sync it yet. Grant its Entra connection …, then Test the connection.") An ID the Organization doesn't have is "Entra tenant not found" over the API's message. Its crumb is Entra tenants › its name.

Its **Rotation bindings** are a `Table`, a row of about 62px each: the Key Vault secret's name in mono as a data link to the binding's page, on one line, cut with an ellipsis and whole in its `title`, over its Registered vault's name, or "Unregistered vault" where the Team uses Registered ones, or else its host; its state `Pill`s over `BindingStateLine`; its current client secret's expiry `Pill` over its date, or an outline "None"; then Write now (`sm`, only while a rotation waits; over the ⋯ under 860px of container width) and a ghost ⋯ (Open, then Repair… while it's Broken, Force rotation… and Edit…). The State column is at least 248px, so its line fits at 1024px too. Under 860px of container width the name has what the other columns leave and wraps, to three lines at most, as names may differ only at their ends; down to 680px it's in 12px mono. Under 680px of container width the State and Expires columns go under the name, which wraps. Everything else of a binding is on its own page. One line above the table, a danger `Callout` with 7px padding, says "3 Rotation bindings need attention." with a text button "Show only those", and "Show all" once filtered; it isn't an alert, as it was so when the page loaded. **Needs attention** is GLOSSARY's, Broken, failing or paused (`needsAttention` in `web/src/bindings.ts`), and the header, the `Callout` and the status line all use that one count, as the app registration lists do, from the API (`rotationBindings.needingAttention`). An Active binding on a Registered vault that's failing Lookout's checks isn't in it: for Organization admins alone, its row has a warning dot "Vault failing", and a second line, a warning `Callout`, counts them. What an action did is said above those, naming the binding. The table reloads itself while one rotates, and a reload never moves focus, closes a menu or a dialog, or takes away a row or button that has either. A link to one, `?binding=<id>`, opens the tab, scrolls its row into view and marks it, as an email's stop link does a Team's (`--surface-2` with a 3px `--accent` inset bar, and `aria-current`); the filter never hides it; once read it leaves the URL, and an ID that isn't there marks nothing. It scrolls there once, however the window or the tabs change after. Creating a binding clears the filter, and if one that's removed had focus, its menu or its dialog, focus goes to the tab's panel. The app registration default is a row under the table.

A Rotation binding's page names its **Registered vault** above its vault URI, as a data link for Organization admins only, or, once its Team has a Registered vault to bind to or needs one, an outline `Pill` "Unregistered vault". The binding dialogs' `VaultPicker` (`components/KeyVaults.tsx`) is a `radiogroup` "Key Vault" of bordered `Radio` rows, `--accent-soft` for the one chosen: each vault shared with the Team (its name, an info `Pill` "All Teams", its host in mono), then "Another vault…", which shows the Vault URI `Field` under it. A pointer moves focus to that field; the arrow keys, which choose as they move, don't, and Enter on a radio saves nothing. A vault the binding is on but that's no longer shared with the Team comes first, "no longer shared with Payments". With no vault to choose it's only the Vault URI `Field`. Where the Organization allows only Registered vaults, there's no "Another vault…" and no Vault URI `Field`: with none shared, an `EmptyState` ("No Key Vault is shared with Payments") says who can help, over a disabled Key Vault secret name, with Create and rotate disabled; a binding on an unregistered vault has it as its first row, its host in mono with an outline `Pill` "Unregistered vault", and giving it another Key Vault secret name says under that field why it can't move. Refusals of the vault show under it, with focus moved back to it, as Save is further down.

A Registered vault's or Key Vault connection's **health** is a `Pill` (`HealthPill`, `components/VaultHealth.tsx`): success dot "Healthy", danger dot "Failing", warning dot "Check failed, retrying", neutral "Not checked yet", or outline "Unknown" once the last check is too long ago to go by. The Vaults table's Health column has it over a 12px `--fg-3` line ("Checked 2 h ago", "Since 24 Nov 2026, 21:40"), and its status line counts those failing. A vault's page has it after the name, and a Key Vault connection's page after its kind, and again on its Access card; the Connections table's Health column has it as the Vaults table does. On both pages, "Last tested" says how often Lookout checks, and a `Callout` says what the last check found while it's failing (danger, "Failing since …") or being tried again (warning, "A check failed at …"), first on a connection's Connection tab. Neither is an alert, as it was so when the page loaded. The result of pressing Test stands in for it: a `Callout` (success, warning while a new client secret propagates, or danger "The test failed." or "Connection failed."), inside a `role="status"` region that's always there, empty until then, so a screen reader announces what's put in it: under a vault's details, between a Key Vault connection's page header and tabs, or above the Connections table, after the connection's name, as is why a test couldn't run. People test; Lookout checks.

A **Rotation binding's page** is a detail page: the Key Vault secret's name with its state `Pill`s (and, for Organization admins, a warning dot "Vault failing"), a line linking to its app registration, and every action in the header: Write now (primary, only while a rotation waits), Repair (only while it's broken, and primary unless Write now is), Force rotation, then a ghost Edit. Its main column has the problem `Callout`s first, then a Rotation `Card` (Status while it rotates, next and last rotation, who hears of it) and a `Table` "Client secrets of this binding" (Current or Superseded as a `Pill`, its expiry, Clean up; under 520px of container width both `Pill`s go under the name); the rail has Details and the Note. The table on the app registration page, and the one on the Registered vault page, link its name to it. Wherever bindings are listed in a table, the State cell has their `Pill`s over one 12px line (`BindingStateLine`): what a rotation in progress is at, after a pulsing 6px `--info-soft-fg` dot (still under reduced motion), "5 in a row since 22 Nov 2026" in `--danger`, why it's broken or paused, or when it next rotates; none under "Rotation queued", which says it. It gives dates (`Time` with `dateOnly`), and a time of day only for a write about to happen; the binding's page has the rest. Between the first failed rotation and failing, "Last rotation failed, 2 in a row: …" in `--warning-soft-fg`, its error cut to two lines and whole in its `title`, takes the place of when it's next tried, or follows what a rotation in progress is at or why it can't be tried again, and the binding's page has a warning dot "Last rotation failed" in its header; it isn't counted as needing attention. Until a rotation has proved that Lookout may write to its vault, "Not yet verified", in `--warning-soft-fg`, follows on the line, with why in its `title`.

The Key Vaults page's **Connections** tab has, under "Key Vault connections", a `ListStatus` (**2** Key Vault connections · 1 failing) and a `Table` of them, a row each, in the API's order, by name: the name as a data link to the connection's page (500) over its client ID in 12px mono, and, while Lookout can't decrypt its client secret, a danger dot `Pill` "Can’t read its client secret", whatever its last check found; its health (`HealthSummary`); its client secret's expiry `Pill` (`ExpiryPill`, or outline "Expiry unknown" or "Not checked yet") over a 12px line of its self-rotation ("Self-rotation on · rotated 21 Nov 2026", "Self-rotation off", "Can’t rotate" in `--warning-soft-fg`, "Self-rotation failing" in `--danger`); how many Registered vaults it reaches, right-aligned, a data link to its page's Vaults tab named "2 vaults use Vault writer", with "and unregistered vaults" under it when it reaches those too, or "Unregistered vaults only"; and a ghost ⋯ named "Actions for Vault writer" (Open, Test the connection, Edit…, a separator, Remove…), whose dialogs give focus back to the ⋯, or, once it's removed, to the list's heading. Under 640px of table width, the Health and Client secret `Pill`s, the self-rotation line and "2 vaults" go under the name, so the table doesn't scroll. The dialog that adds one says, in an info `Callout`, whether Lookout can rotate the client secret, for the Entra tenant entered so far. Then, under "Entra connections", a read-only `Table` of those with their write mode and what they're used by. The page header's primary button is the tab's own: Register a vault, or Add a Key Vault connection. Wherever a connection is chosen, its `Select` groups them, Key Vault connections then Entra connections; wherever one is shown, it's a data link, to the Key Vault connection's page or to Entra tenants, with its kind in words. A link to one on the Connections tab, `#<id>`, as emails have, opens its page.

A **Key Vault connection's page** (`/key-vaults/connections/<id>`, crumbs Key Vaults › Connections › its name) is a `TabbedPage` with its open tab in the URL (`?tab=`): Connection (the one it opens on), Vaults (counted), Details and Activity, which loads once it's opened. Its header has its name, an info `Pill` "Key Vault connection", its health and its dotted self-rotation `Pill` ("Self-rotation: On"), one line of its Entra tenant (a data link where it's registered, else its tenant ID and "(not registered)") and client ID, and one action group: Test connection, Edit…, a divider, Remove… (red ghost, last). Between the header and the tabs, because they hold whichever tab is open: an unreadable client secret's `Callout`, and what pressing Test found. The Connection tab is the problem `Callout`s first, then two `Card`s, side by side from 1024px: **Client secret**, with its expiry `Pill` (when it was set and, while it's rotated, through whose Entra connection; then `SelfRotationStatus` with its toggle and what's wrong with it), and **Access**, with its health `Pill` (last tested, and since when it's failing; a footer saying a Key Vault connection needs no Microsoft Graph permission). The Vaults tab is a `Table` of the Registered vaults reached with it (name and host, Shared with, Health, Bindings; under 640px of table width, only the name, with its health and binding count under it), then a line each for the setting for unregistered vaults and the bindings to unregistered vaults it reaches; with none, an `EmptyState` ("No Registered vault uses this connection yet"). Details is a `DefinitionList` of its Entra tenant, client ID, connection ID and when it was added. Activity is the audit log of the entries about it. Edit stays a `Dialog`; removing it, once its name is typed, goes back to the Connections tab with focus on the list's heading. An ID that isn't one of the Organization's is "Key Vault connection not found".

The Key Vaults page's **Unregistered vaults** section, under the Registered vaults, is a `Card` "New bindings to unregistered vaults" with the setting as a `Pill` (warning dot "Allowed", or success dot "Registered vaults only"), the connection in words and a small Change, whose `Dialog` has two `Radio`s, the connection as a `Select`, and, while any vault URI is allowed, a warning `Callout` naming what Team owners can then write to; an info `Callout` says the bindings there are stay as they are. Below it a `Table` of the vault URIs in use, mono, each over "Reached with" and, if it's since been registered, "Registered as", as data links, with its Teams, its count and a small Register, which opens the Register dialog with its URI, or Review, which goes to the Registered vault's page.

A Rotation binding's page lists its **Extra addresses** one a line, each outside the Allowed domains with a danger `Pill` "Blocked: domain not allowed" after it and a line saying why under the list. The binding and app registration default forms call the field "Extra addresses" ("Default extra addresses"), and show the server's refusals of an address under it until it changes. On the Notifications page, an Organization admin's Organization digest card adds "The Organization digest also goes to 3 extra addresses. Manage", and its Send now counts recipients: "The 12 members who turned it on, and 3 extra addresses."

**Send now** (`SendDigestNow` in `components/Digests.tsx`), on the Organization digest card and the Team digest's rail card, opens a `Dialog` that sends the digest, compiled now. Someone who can only send it to themselves (any Organization member, for the Organization digest; a Team member, for the Team digest) gets no radio group: the title is "Send yourself the Organization digest" or "Send yourself the Team digest", the description names the address it goes to, in 600 `--fg`, and an info `Callout` says "Only you get it. Organization admins can also send it to everyone who receives it." ("Team owners and Organization admins" for a Team digest). Those who can send it to everyone (Organization admins; for a Team digest, its Team owners too) get "Send the Organization digest now" or "Send the Team digest now" and a "Send to" radio group: "Just me" first and the default, with their address as its help, so Enter never emails everyone; then "Everyone who receives it", whose help says who, from the digest's own counts ("The 12 members who turned it on. Each member gets their own, for their own period.", "3 of the 4 Team members and 2 extra addresses. 1 member turned the Team digest off."), disabled while nobody receives it. Choosing it shows a warning `Callout`, "This emails 12 people. 2 more sends to everyone are allowed this hour." (`sendsToRecipientsLeft`, from the audit log the rate limit counts), and the verb names the count, "Send to 12 people"; with none left the Callout says "No more sends to everyone are allowed this hour." and the verb is disabled. The success toast says when it was compiled, with the browser's zone, so it reads against the email's "As of": "Compiled at 14:05 GMT. It can take a minute or two to arrive."

## 4. Motion

- One easing: `cubic-bezier(0.2, 0, 0, 1)`. Durations 120ms (hover colour), 180ms (disclosure, screen fade, tab bar), 260ms (dialog, drawer, toast).
- Hover/focus: colour and background only; a link's underline may also thicken from 1px to 2px. Pressed: `translateY(0.5px)`.
- Disclosure (More filters, expanded row): fade + 4px slide down.
- Dialog: fade + 8px rise + 0.98 scale; backdrop fade.
- Toast: 10px rise in, 6px fall out.
- Drawer: transform slide.
- Route change: content fades in 180ms; no exit animation.
- `@media (prefers-reduced-motion: reduce)` sets every animation and transition to 0.01ms. No parallax, no auto-playing anything, no spinners longer than needed.

## 5. Theme switch

Three states: `system` (default), `light`, `dark`, persisted per browser in `localStorage["lookout-theme"]`, reads wrapped in `try/catch`.

- `index.html` gets a 6-line inline script before any stylesheet that reads the key and sets `data-theme` on `<html>`; CSS defines dark tokens under both `@media (prefers-color-scheme: dark) { :root:not([data-theme="light"]) }` and `:root[data-theme="dark"]`. No flash: the attribute is set before first paint, and `system` needs no JS at all.
- `color-scheme: light|dark` is set in the same blocks so native form controls, scrollbars and `<dialog>` backdrops follow.
- A `useTheme()` hook exposes `{ choice, setChoice, resolved }`; the control is a System / Light / Dark radio group in the Account menu. It's menu items, not a segmented button: a menu takes Tab away, so only its items can be reached from the keyboard. `ThemeToggle`, the segmented button, is for pages outside the shell, such as the component gallery. It listens to `matchMedia` for `system` so a change mid-session applies.
- Tests: Vitest asserts the inline script sets the attribute for each stored value; Playwright asserts no `prefers-color-scheme` mismatch on first paint (screenshot `html` background colour before hydration).

### Tailwind v4 wiring

```css
/* index.css */
@import "tailwindcss";

:root { --bg: #f7f5f2; --surface: #fff; /* … */ }
@media (prefers-color-scheme: dark) { :root:not([data-theme="light"]) { --bg: #0f0e0d; /* … */ } }
:root[data-theme="dark"] { --bg: #0f0e0d; /* … */ }

@theme inline {
  --color-bg: var(--bg);
  --color-surface: var(--surface);
  --color-surface-2: var(--surface-2);
  --color-fg: var(--fg);
  --color-fg-2: var(--fg-2);
  --color-accent: var(--accent);
  --color-accent-fg: var(--accent-fg);
  /* … one line per token */
  --radius-sm: 6px; --radius-md: 10px; --radius-lg: 14px;
  --font-sans: "Inter Variable", ui-sans-serif, system-ui, sans-serif;
  --ease-out: cubic-bezier(0.2, 0, 0, 1);
}
```

Then components use `bg-surface text-fg border-border rounded-lg` and never a raw palette class. An ESLint rule (`no-restricted-syntax` in `web/eslint.config.js`, matching any Tailwind colour utility with a palette colour, such as `bg-stone-100`, `text-orange-600` or `text-white`, in string literals) keeps raw palette classes out of every file, as an error.

## 6. Libraries

Lean by design. Add only what removes a class of bugs.

| Add | Why | Size |
|---|---|---|
| `radix-ui` (the single umbrella package; import `Dialog`, `DropdownMenu`, `Tabs`, `Tooltip`, `Toast`, `Select`, `Checkbox`) | Accessible primitives for the five things that are hard to get right by hand: focus trapping and return, Escape/outside-click, roving tab index in menus and tabs, `aria-*` wiring, portal layering. Unstyled, so our tokens apply. Tree-shakes to only the parts used (~25–35 kB gz for this set). | small |
| `lucide-react` | One consistent 24-grid stroke icon set; tree-shaken per icon; MIT. ~20 icons needed. | ~0.3 kB per icon |
| `@fontsource-variable/inter` | Bundled font, no Google Fonts at runtime. | ~100 kB woff2, cached |

Not adding:

- **React Aria** instead of Radix: more complete but heavier and hook-based; Radix's component shape matches the existing JSX style better. Either is fine; choose one and don't mix.
- **shadcn/ui**: a code generator over Radix + Tailwind. Its conventions (`cva`, `tailwind-merge`, `cn()`) are good; copy the pattern for `Button`/`Pill` by hand rather than installing the CLI and 30 files. If `cva` earns its keep for variants, add `class-variance-authority` (1 kB) then.
- **Motion library** (Framer Motion / Motion One): everything in §4 is CSS transitions and keyframes. Radix emits `data-state` attributes for enter/exit, which CSS can animate.
- **Headless table** (TanStack Table): the API already sorts and filters server-side; the table is a plain `<table>`.
- **Theme library** (next-themes): it is 30 lines of code here; see §5.
- Google Fonts: used in `mockup.html` only because the artifact rules allow it; the app bundles the font.

## 7. Brand mark

Keep `assets/icon.svg` and `favicon.svg`. The sidebar inlines the 32-grid variant (`BrandMark` in `web/src/components/`) at 26px with a 7px radius and `--shadow-sm`, coloured by the `--mark-*` tokens (§2.1) so dark mode softens it. Wordmark is Inter 600 15px, `-0.01em`, in `--fg`, 10px right of the mark; no tagline. Favicons and the sign-in page keep the full-colour mark.

## 8. Email

Notification emails follow their own design system, [`email.md`](email.md): an email-safe subset of the §2.1 colour tokens as inline hex with a dark-mode `<style>` block, the type scale with a 15px body, a table frame that survives Outlook for Windows, and one button per email. Its token table is tested against `index.css`, so a colour change here must also change `email.md` and `server/internal/notify/tokens.go`.

## 9. Naming

In a sentence, a Team is "the Payments Team". As data (a column, a card title, a pill), it's "Payments".

## 10. What stays the same

Glossary terms and all copy; TanStack routing and query structure; the `aria-label` conventions in `Claims.tsx` and the master list (the e2e tests depend on them); the API contract. The migration is in `web/src/components` and `web/src/pages` only.
