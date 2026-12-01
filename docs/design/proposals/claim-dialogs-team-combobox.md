# Claim dialog titles and the Team combobox (#333, #334)

**Status: accepted by the owner on 2026-11-28, with every recommendation: D1, the name on the line under the title; D2, ↓ and the chevron list the Teams with nothing typed; D3, contains plus the letters in order; D4, the Release toast names the Team. Built.** One pull request builds both. [`direction.md` §3](../direction.md#3-component-patterns) (Team search, Dialogs) is the guide to them as they are.

**Superseded in part:** slice 8 of [lists at scale](lists-at-scale.md#as-built-slice-8) replaced D3. Team search matches by the one search's rules, with close matches when nothing matches, and no longer by the letters in order.

**Mockup:** [`claim-dialogs-team-combobox/index.html`](claim-dialogs-team-combobox/index.html). Open it in a browser: no server, no network. Every panel is shown in light and in dark, with the default colour scheme's tokens. Section 3 has two pickers that work, over 104 sample Teams. Screenshots: [titles](claim-dialogs-team-combobox/titles.png), [other title forms](claim-dialogs-team-combobox/title-options.png), [combobox states](claim-dialogs-team-combobox/states.png), [where it's used](claim-dialogs-team-combobox/places.png).

Code references are as of `da6a7a07`.

## Decisions for the owner

| # | Decision | Recommendation |
|---|---|---|
| D1 | The title's form: the kind in the title and the name on the line under it, or one line with the name in quotes (§1.3) | The line under it |
| D2 | Whether the list may open with nothing typed, on ↓ or the chevron. #334 says "only while it has focus and text" (§2.3) | Yes, on request only. It never opens by itself |
| D3 | What "fuzzy" means: contains, plus the text's letters in order, best match first; no typo tolerance (§2.6) | As written. Drop the letters-in-order tier if its extra matches bother you: `sec` also lists Search |
| D4 | The Release toast gains "from the Payments Team" (§1.2) | Yes |

## 1. Dialog titles (#333)

### 1.1 The strings

The title says the action and the kind of object. The app registration's display name has the line under it.

| Dialog | Title, line 1 | Line 2 | Description |
|---|---|---|---|
| Claim | `Claim the app registration` | the display name | unchanged |
| Request | `Request the app registration` | the display name | unchanged |
| Release | `Release the app registration` | the display name | `Release it from the Payments Team? Nothing changes in Entra or Key Vault, and its Notes stay.` |

Release's description said the name again (`Release ${app.displayName} from the ${teamName} Team? …`). With the name right above it, "it" is enough. Nothing else in the three dialogs changes: fields, footers, button labels and the "Request it instead" callout stay.

Both lines are inside the dialog's one heading, so the dialog's accessible name is `Claim the app registration Contoso authentication`. That's the form the Overview already uses where a name alone is unclear: "Open the Key Vault connection Payments".

### 1.2 What else changes, and what doesn't

- **Toasts.** Claim and Request stay as they are (`Claimed Contoso authentication for the Payments Team directly.`, `Requested Contoso authentication for the Payments Team.`). Release becomes `Released Contoso authentication from the Payments Team.`, with its line "It's unclaimed now." So all three name the Team, and it matches the audit log's "Released … from …". (D4)
- **The buttons that open the dialogs** keep their accessible names, `Claim Contoso authentication`, `Request …`, `Release …`. In a row or a header the app registration is already named beside them, and `direction.md` §10 keeps these names for the tests.

### 1.3 Why a second line, not quotes (D1)

Three forms are in the mockup, each with a short name and with the longest name Entra allows, 120 characters.

- **Today:** `Claim Contoso authentication`. The problem #333 reports.
- **Option B:** `Claim the app registration “Contoso authentication”`. Clear with a short name. With a long one, the title is three lines of bold text, and the sentence and the name wrap into each other.
- **Recommended:** the title is always one line, and always the same words. The name wraps on its own line, however long it is, and needs no quotes.

### 1.4 The component

`Dialog` gets an optional `subject` prop: the name of the one object the dialog acts on. It's drawn inside `RadixDialog.Title`, as a block, under the title's text: 14px/20px, 600, `--fg`, `overflow-wrap: anywhere`, never cut short. The title's own text stays `text-heading` (15px/22px, 600). The description follows 6px below, as now.

Only Claim, Request and Release pass `subject` in this change. Other dialogs keep their titles.

## 2. The Team combobox (#334)

### 2.1 What's wrong today

`TeamSearch` is a search box over a list that stays on the page. In Claim and Request the list shows before anyone types, up to 20 Teams, 224px tall and scrolling inside a dialog. It searches by "name contains", listed by name, so the Team wanted may be far down.

### 2.2 The control

One input with a chevron at its right edge. A list of suggestions opens under it as a popover, over whatever is below, and closes again. Nothing else stays on the page.

- **Input:** the `Input` of `Field`, 34px, placeholder `Search Teams`, `maxLength` 100, with 34px of right padding for the chevron.
- **Chevron:** lucide `ChevronDown`, 15px, `--fg-3` (`--fg` on hover), in a 32px button named "Show Teams". It's not a tab stop (`tabIndex={-1}`): the arrow keys do the same from the input.
- **List:** a popover 4px under the input, as wide as the input and at least 220px (a filter bar's column can be 180px, so it may be wider than its input). `--surface`, 1px `--border`, `--radius-md`, `--shadow-md`, 4px padding: level 2 of `direction.md` §2.4. It opens with the disclosure motion (fade and 4px slide, 180ms; none under reduced motion). It goes above the input when there isn't room below.
- **Rows:** at most **8** Teams. Each is 13.5px/20px, 500, `--fg`, with 6px 8px padding and `--radius-sm`. A long name wraps; it isn't cut short, as names can differ only at their ends. Hover is `--surface-2`. The highlighted row is `--surface-2` with a 2px `--ring` inset. The chosen Team's row is `--accent-soft` / `--accent-soft-fg` with a check. These are today's styles.
- **Under the rows,** when more Teams match than are shown, a line that isn't an option, over a `--border` rule, 12px `--fg-3`: `Showing 8 of 21 Teams. Type more of a name to find the others.`
- The list never scrolls on a desktop. Where 8 rows don't fit, as on a phone with its keyboard up, its height is what's free and it scrolls.

### 2.3 When the list opens and closes

It opens when someone:

- types, once the results for that text arrive;
- presses ↓ or ↑ in the input;
- presses the chevron.

It doesn't open on focus. So the Claim dialog opens with its Team chosen and no list.

With nothing typed, or with the chosen Team's name untouched, ↓ and the chevron list the chosen Team first, then the first Teams by name, up to 8, with the "Showing 8 of 104" line. (D2. Without it, a Team owner with three Teams has no way to see them, and nothing shows that the field offers choices.)

It closes when a Team is chosen, on Escape, when focus leaves the input, and when the text is emptied.

### 2.4 Two modes

The six places use it in two ways. They're one component with one behaviour apart from what choosing does.

**Choose one** (`value` and `onChange`): Claim and Request.

- The input shows the chosen Team's name. On focus its text is selected, so typing replaces it.
- Choosing a Team puts its name in the input, closes the list and keeps focus in the input.
- **Changing the text clears the choice** at once: `onChange(undefined)`. The dialog's verb is disabled until a Team is chosen again. So the Team on screen is always the Team the verb acts on, and emptying the input clears the choice, as #334 asks.
- When focus leaves with text that isn't a choice: if it's exactly one listed Team's name, ignoring case and outer spaces, that Team is chosen. Otherwise the text is cleared, and the placeholder shows.

**Add to a list** (`clearOnPick`): the two filters, Key Vaults and Subscriptions.

- Choosing a Team calls `onChange(team)`, empties the input, closes the list and keeps focus in the input, ready for another.
- The page shows what was chosen, as it does now: a filter chip, a `Chip`, or a list item.
- Text left when focus leaves is cleared.

`onChange`'s type becomes `(team: TeamRef | undefined) => void` for choose-one. The `browse` prop goes: nothing lists before it's asked for.

### 2.5 Keys

| Key | List closed | List open |
|---|---|---|
| Typing | Searches after 250ms (as now). The list opens with the first result highlighted | The same. The highlight goes back to the first result |
| ↓ | Opens the list (§2.3). Highlights the chosen Team if it's listed, else the first row | Next row. Stops at the last |
| ↑ | Opens the list. Highlights the last row | Previous row. Stops at the first |
| Enter | Nothing. It never submits the form | Chooses the highlighted row. Nothing while the results for the current text are still loading |
| Escape | Clears text that isn't a chosen Team. With no such text, the dialog takes it and closes | Closes the list. The text stays |
| Tab | Moves on | Moves on and closes the list. It doesn't choose the highlighted row |
| Home, End, ←, → | Move the caret in the text | The same |

- A key that composes text, such as the Enter that confirms Japanese, does none of this (`isComposing`, as now).
- A click or tap on a row chooses it. Focus stays in the input (`preventDefault` on `mousedown`, as now).
- **`Dialog`'s Escape rule changes.** Today Escape belongs to a combobox whenever it has any text (`escapeIsForCombobox` in `ui/Dialog.tsx`). A choose-one input always has text once a Team is chosen, so the first Escape would clear the Team instead of closing the dialog. The input carries `data-picked` while its text is the chosen Team's name, and the rule becomes: the list is open, or the input has text and no `data-picked`. `MemberSearch` and the audit filters' app registration picker never set it, so they behave as now.

### 2.6 Matching and order (D3)

`GET /api/v1/orgs/{orgSlug}/teams` gets an optional query parameter, `match`: `contains` (the default, exactly today's behaviour, for the Teams page) or `fuzzy`. The combobox always sends `match=fuzzy`.

With `match=fuzzy`, after trimming and lower-casing `q`:

- A Team matches when its name contains `q` (as now), **or** when the letters of `q`, spaces left out, appear in its name in that order. So `pmts` finds Payments, and `plat eu` finds Platform EU.
- Matches are ordered by tier, then by name, then by ID:

| Tier | The name… | `pay` finds |
|---|---|---|
| 0 | is `q` | Pay |
| 1 | starts with `q` | Payments |
| 2 | has a word that starts with `q` (after a space, `-`, `_`, `.` or `/`) | Partner Payments |
| 3 | contains `q` elsewhere | Prepay |
| 4 | only has its letters in order | Platform Analytics |

- An empty `q` lists every Team by name, as now. `total` counts every match, as now.

It's cheap: no extension and no index. Today's query already reads each of the Organization's Teams (`strpos`); this adds one `LIKE` and a `CASE` to the same read. A sketch, for `server/internal/db/queries/teams.sql`:

```sql
AND (strpos(lower(teams.name), @q) > 0
     OR (@fuzzy AND lower(teams.name) LIKE @letters ESCAPE '\'))
ORDER BY CASE
    WHEN NOT @fuzzy THEN 0
    WHEN lower(teams.name) = @q THEN 0
    WHEN strpos(lower(teams.name), @q) = 1 THEN 1
    WHEN strpos(' ' || translate(lower(teams.name), '-_./', '    '),
                ' ' || translate(@q, '-_./', '    ')) > 0 THEN 2
    WHEN strpos(lower(teams.name), @q) > 0 THEN 3
    ELSE 4 END,
  lower(teams.name), teams.id
```

`@letters` is built in Go: `%`, then each character of `q` that isn't a space, with `\`, `%` and `_` escaped, joined by `%`, then `%`. `q` is at most 100 characters already.

**Not included:** typo tolerance (`paymnets`). It needs `pg_trgm` or a distance function, which a self-hosted database may not allow, and at 100 Teams the tiers above already put the Team wanted in the first 8 after two or three letters.

**One rule, on the server.** Today a Team owner who isn't an Organization admin gets their Teams filtered in the browser (`mine` in `TeamSearch.tsx`). To keep one matching rule, that path asks the API too: `mine=true&match=fuzzy&q=…` with `limit` 500, then keeps those with `canManage` and shows the first 8. Organization admins ask with `limit` 8, plus the number of excluded Teams where there's an `exclude`, so excluded Teams don't shorten the list.

### 2.7 Empty, no-match, loading and error states

| State | What shows |
|---|---|
| Nothing typed, nothing chosen | The placeholder, `Search Teams`. No list |
| A Team chosen | Its name. No list |
| No Team matches | The popover with one line, 12px `--fg-3`: `No Teams match “zebra”.` No options, so `aria-expanded` is `false` |
| No Teams at all (none to manage, or all excluded), on ↓ or the chevron | The popover with one line: `No Teams to choose from.` |
| Loading, with earlier results | The earlier rows stay, at 60% opacity, with `aria-busy`. Enter does nothing until the new ones arrive |
| Loading, with none | The popover with one line: `Searching…` |
| The search failed | No popover. `ErrorAlert` under the input, as now |

A polite live region, always in the page and visible only to screen readers, says the result once it's settled: `5 Teams match.`, `1 Team matches.`, `Showing 8 of 21 Teams. Type more of a name to find the others.`, `No Teams match “zebra”.` These are today's sentences. It no longer shows under the input: the popover says the same.

### 2.8 ARIA

- Input: `role="combobox"`, `aria-autocomplete="list"`, `aria-expanded`, `aria-controls` (the listbox), `aria-activedescendant` (the highlighted row), and the `Field`'s label.
- List: `role="listbox"`, named by the same label. Rows: `role="option"`, `aria-selected="true"` on the chosen Team only.
- Chevron: a `button`, `aria-label="Show Teams"`, `aria-expanded`, `aria-controls`, `tabIndex={-1}`.
- The "Showing 8 of 21" and "No Teams match" lines are outside the listbox, so it holds only options.
- axe runs on the component gallery with the list closed, open, and showing no match, in both themes.

### 2.9 Where it's used

| # | Place | Code | Label | Mode | Notes |
|---|---|---|---|---|---|
| 1 | Claim dialog | `Claims.tsx` `TeamPicker` | Team | Choose one | Only Teams the person can manage. Opens with the first one chosen, as now |
| 2 | Request dialog | the same `TeamPicker` | Team | Choose one | The same |
| 3 | App registrations, More filters | `AppRegistrationsPage.tsx:813` | Claimed by | Add | Sets the filter; the page's filter chip names the Team |
| 4 | Organization audit log, More filters | `AuditFilterBar.tsx:193` | Team | Add | Only `OrgAuditPage` asks for it |
| 5 | Key Vaults, "Shared with": Register a vault, and Edit on a Registered vault's page | `KeyVaults.tsx:174` `SharingFields` | Add a Team | Add | Leaves out Teams already added; `Chip`s under it |
| 6 | Notifications, a Subscription's "These Teams" | `Subscriptions.tsx:638` | Find a Team | Add | Leaves out Teams already chosen; the list above it |
| 7 | Component gallery | `dev/ComponentGallery.tsx` | | Both | New. It has none today |

#334 also names the Team page. It doesn't use this component: `web/src/teamSearch.ts`, which it imports, is the page's URL parameters and only shares the name. The Team page's Activity has no Team filter.

No call site changes its label, its mode or what it does with the Team chosen. Places 3 to 6 need no change beyond the `browse` and `onChange` types.

### 2.10 Building it

- **Two components.** `Combobox` in `web/src/components/ui/`: the input, chevron, popover, rows, keys and ARIA, given its text, options, the chosen option and a status line. It knows nothing of Teams or the API. `TeamSearch` keeps its place and its props, and feeds `Combobox` from the API. The gallery then shows `Combobox` with sample Teams in each state of §2.7, in both modes, with no API.
- **The popover inside a dialog.** `Dialog`'s content scrolls (`overflow-y-auto`), so a popover inside it would be cut off. Use Radix `Popover` (it's in `radix-ui` already) with the input as its `Anchor`, `onOpenAutoFocus` prevented so focus stays in the input, and its content portalled. Check two things in the Claim dialog, with a Playwright test for each: the list isn't cut off by the dialog's edge, and a click on a row neither closes the dialog nor moves focus out of the input. If the portal puts the list outside the dialog's scroll lock, portal it into an element of the dialog that doesn't scroll, rather than `body`.
- **`MemberSearch` and the audit filters' app registration picker** stay as they are in this change. Moving them onto `Combobox` is a follow-up issue.

### 2.11 `direction.md`

Replace §3's **Team search** paragraph with:

> **Team search** (`TeamSearch`) is how every form and filter picks a Team, never a select of every Team, since an Organization can have more Teams than one list holds: a `Combobox`, one `Input` with a chevron, whose suggestions open in a popover under it and close again, so no list stays on the page. It lists at most 8 Teams, best match first (the name is the text, starts with it, has a word that starts with it, contains it, or has its letters in order), searching 250ms after typing stops, and says when more match. The list opens on typing, the arrow keys or the chevron, never on focus. Claim and Request open with the first Team you can manage chosen, its name in the input; changing the text clears the choice until a Team is chosen again. Filters, Subscriptions and Key Vaults’ “Add a Team” empty the input on choosing, and show the Team as a chip or a list item by name. The highlighted row has a `--ring` inset, the chosen one `--accent-soft` with a check. As in Member search, Enter only ever picks, so it never submits the form with a name half typed, and the Enter that confirms IME composition doesn't pick. Escape closes the list, then clears text that isn't a chosen Team, and only then is the dialog's.

Add to §3 **Dialogs**, after its first sentence:

> A dialog about one object whose name a person chose says the kind in its title and the name on the line under it, inside the same heading (`subject`): "Claim the app registration", then the app registration's name.

### 2.12 Tests that change

- **Dialog names.** `getByRole("dialog", { name: "Claim …" })` and the Request and Release forms, in `e2e/claims.spec.ts`, `activity.spec.ts`, `master-list.spec.ts`, `a11y.spec.ts`, `components.spec.ts` and `pages/org/Claims.test.tsx`: the name is now `Claim the app registration Contoso HR Portal`. The buttons' names don't change.
- **Release's toast,** in `e2e/claims.spec.ts` and `activity.spec.ts`.
- **`e2e/a11y.spec.ts`, "a keyboard reaches a row's Claim button…":** it expects the list open as the dialog opens. Now: the list is closed, and one Escape closes the dialog. Add: ↓ opens the list, Escape closes it and leaves the dialog open, a second Escape closes the dialog.
- **New unit tests for `Combobox`:** each row of §2.5; changing a chosen Team's text clears the choice; focus leaving picks an exact name and clears anything else; Enter while loading does nothing.
- **New server tests:** the tiers of §2.6, with `%`, `_` and `\` in `q`; `match=contains` unchanged; `total` under `fuzzy`.
- **Gallery screenshots** (`e2e/components.spec.ts`), regenerated with `mise run test:e2e:update-snapshots`.

## 3. Size

**M**, as one pull request, in three commits:

1. **Titles (S).** `Dialog`'s `subject`; the three titles, Release's description and toast; the tests of §2.12's first two points.
2. **API (S).** `match=fuzzy` in `openapi.yaml`, the query, `tenancy.ListTeams` and their tests; the generated client.
3. **Combobox (M).** `ui/Combobox`, `TeamSearch` on it, `Dialog`'s Escape rule, the gallery, `direction.md`, and the rest of §2.12.
