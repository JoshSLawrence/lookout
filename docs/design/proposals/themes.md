# Selectable colour schemes

**Status: design spike, for the owner to decide. Nothing here is built.**

Lookout's web UI gets more than one colour scheme. Tidewater stays the default; Evergreen is the second; more can follow. Light and dark stay as they are: a scheme is a palette that has both.

**Scope: the web UI only.** Emails, the favicon, the app icons and the manifest keep Tidewater, and need no support for schemes.

**Mockup:** [`themes/index.html`](themes/index.html). Open it in a browser: no server, no scripts, no network. It shows the picker on the Account page for Tidewater and Evergreen, in light and dark.

**Words.** "Theme" already means System, Light or Dark, in the UI and in the code (`data-theme`, `useTheme`, `lookout-theme`). So the new thing is a **colour scheme** in the UI, and a **palette** in the code (`data-palette`, `usePalette`, `lookout-palette`).

## 1. Token architecture

A palette is one CSS file that gives new values to the colour tokens. No component changes: components already read only the tokens.

### What a palette sets

Every colour token of `direction.md` §2.1 except the mark's: 29 tokens, from `--bg` to `--scrim`. It does **not** set:

- `--mark-*`: the mark keeps Tidewater's colours in every scheme (decision 3).
- `--shadow-*`: shared. The light shadows are tinted with Tidewater's ink at 6 to 25%, which reads the same on any of these palettes.
- `color-scheme`: that's the theme's, not the palette's.

Each palette sets the **whole** set in each of its blocks, even where a value equals Tidewater's (Evergreen shares 9 of the 29). A partial palette would take its missing tokens from whichever Tidewater block happened to match, light or dark, and that's the bug this rule removes.

### The selectors

Tidewater's three blocks stay where they are, in `index.css`, and each also answers to `[data-palette="tidewater"]`, so that a part of the page can show Tidewater while another scheme is chosen (the picker's preview). Each other palette is a file of its own, `web/src/palettes/<name>.css`, imported by `index.css` after the default blocks.

| # | Block | Selector | Specificity |
|---|---|---|---|
| 1 | Tidewater, light | `:root, [data-palette="tidewater"]` | 0,1,0 |
| 2 | Tidewater, dark preferred | `@media (prefers-color-scheme: dark)` { `:root:not([data-theme="light"])`, `:root:not([data-theme="light"]) [data-palette="tidewater"]` } | 0,2,0 and 0,3,0 |
| 3 | Tidewater, dark chosen | `:root[data-theme="dark"]`, `:root[data-theme="dark"] [data-palette="tidewater"]` | 0,2,0 and 0,3,0 |
| 4 | Palette P, light | `[data-palette="P"]` | 0,1,0 |
| 5 | Palette P, dark preferred | `@media (prefers-color-scheme: dark)` { `:root:not([data-theme="light"])[data-palette="P"]`, `:root:not([data-theme="light"]) [data-palette="P"]` } | 0,3,0 |
| 6 | Palette P, dark chosen | `:root[data-theme="dark"][data-palette="P"]`, `:root[data-theme="dark"] [data-palette="P"]` | 0,3,0 |

`data-theme` stays on `<html>` only. `data-palette` goes on `<html>` for the page's choice, and may also go on an element inside it, to preview a palette.

### Which block wins

| `<html>` has | Blocks that match | Wins | Why |
|---|---|---|---|
| no palette, light | 1 | 1 | |
| no palette, dark | 1, and 2 or 3 | 2 or 3 | specificity, as today |
| P, light (also Light chosen on a dark device) | 1, 4 | 4 | same specificity, so **order**: palettes come after the default |
| P, dark preferred | 1, 2, 4, 5 | 5 | specificity 0,3,0 |
| P, dark chosen | 1, 3, 4, 6 | 6 | specificity 0,3,0 |
| an unknown palette | as with no palette | Tidewater | no selector matches it |

So one ordering rule: a palette's file is imported after the default blocks. Everything in dark is settled by specificity. The mark and the shadows, which a palette doesn't set, come from blocks 1 to 3 by the theme alone.

A preview element inside the page works the same way: `<span data-palette="evergreen">` on a dark page matches 4 and 6, and 6 wins.

### Tailwind v4

Nothing changes. `@theme inline` maps each utility to its variable once (`--color-accent: var(--accent)`), and the variable is resolved where it's used. So `bg-accent` follows the palette with no new utilities and no `dark:` or palette variants. The `dark` custom variant is untouched.

### Bundle size

All palettes ship in the one stylesheet. Loading one on demand would flash the default first. Evergreen in this form is about 2.1 kB minified and about 0.3 kB gzipped, measured on the source CSS, not on a production build. No JavaScript per palette beyond one entry in a list.

## 2. Where the choice lives

Today the theme is per browser: `localStorage["lookout-theme"]`, read by an inline script in `index.html` before first paint. The API and the database don't know it.

| Option | For | Against |
|---|---|---|
| **Per browser** (recommended) | The same as the theme. No API, no migration. Works before sign-in. Nothing to sync wrong | A second browser or device starts on Tidewater |
| Per user, synced | Follows the person | Needs a column, an API and a cache in the browser anyway, since the account isn't loaded at first paint. The theme would then be the odd one out |
| Organization default, user override | An Organization could set its look | A person in two Organizations would see the app change colour as they switch. More settings, more audit entries, and the sign-in page can't know the Organization |

**Recommendation: per browser, in `localStorage["lookout-palette"]`.** Syncing per user is slice 4, optional, and should take the theme with it so the two stay alike.

**Before first paint.** The inline script in `index.html` gains three lines: it reads `lookout-palette` and, if it looks like a palette's name (`/^[a-z][a-z-]{0,30}$/`), sets `data-palette` on `<html>`. It doesn't hold a list of names, so adding a palette doesn't change the script, or its hash in `nginx/security-headers.conf`. An unknown or stale name matches no CSS and shows Tidewater. The hash changes once, in the slice that adds the lines; `theme.test.ts` already fails if the two drift.

**The sign-in page.** It shows what this browser last chose, or Tidewater in a browser that has chosen nothing. Signing out keeps the choice, as it keeps the theme. The sign-in page has no picker.

## 3. The UI

**Where.** A new **Appearance** card on the Account page, first, with two parts:

- **Theme**: System, Light, Dark, as the segmented `ThemeToggle`.
- **Colour scheme**: a `radiogroup` of bordered `Radio` rows, the pattern the binding dialogs' `VaultPicker` already uses, with `--accent-soft` and an `--accent` border for the one chosen.

The Account menu keeps its Theme radios and gains nothing. The theme is changed often and belongs one press away; the scheme is set once, and a list in a menu grows with every palette.

**A row** has the palette's name, an outline `Pill` "Default" on Tidewater, one line about it, and a preview: five swatches (`bg`, `surface-2`, `accent`, `accent-soft`, `success-soft-fg`) over a small primary `Button` and a success `Pill`. The preview carries `data-palette`, so it's drawn from that palette's real tokens in the current theme, with no colour written in a component. It's `aria-hidden`: the name and the line say it.

**Behaviour.** Like a `Switch`, a choice takes effect when pressed, with no Save. The page changing colour is the confirmation, so there's no toast. Arrow keys move and choose, as radios do. If storage is blocked, the choice lasts until the page reloads, as the theme's does.

**Page rules (direction.md §3).** The Account page keeps its one header and its cards. A radio group of choices isn't a collection of objects, so it isn't a table. The card's intro is one line: "How Lookout looks in this browser."

The component gallery, `/dev/components`, gets a palette control beside its `ThemeToggle`, and shows the picker itself as a component.

## 4. Guardrails

### One list of palettes

`web/src/palettes.ts` exports the list: `id`, name, the one line. The picker, the hook and the tests all read it. A palette is real when it's in the list, has a CSS file and has a doc.

### Docs and `tokens.test.ts`

- `direction.md` §2.1 stays Tidewater's table and the default's source of truth.
- Each other palette has `docs/design/palettes/<id>.md` with the same table (Token, Light, Dark, Use), for its 29 tokens.
- `tokens.test.ts` runs for every palette in the list:
  - its three blocks (light, dark preferred, dark chosen) each define **exactly** the palette token set: every one of the 29, no `--mark-*`, no `--shadow-*`;
  - their values match its doc's table;
  - its file is imported by `index.css`, after the default blocks;
  - every palette file in `web/src/palettes/` is in the list, and the reverse.
- The default blocks' selectors gain `[data-palette="tidewater"]`, so three tests that find a block by `:root {` need their patterns changed: `tokens.test.ts`, `server/internal/notify/tokens_test.go` and `web/e2e/theme.spec.ts`. The email test keeps reading the default blocks only.

### Contrast

A new unit test, `web/src/contrast.test.ts`, computes WCAG 2.x ratios from the CSS for every palette in both themes, with no browser:

- **4.5:1** for each text pair the app uses: `fg`, `fg-2`, `fg-3` and `link` on `bg`, `surface` and `surface-2`; each `-soft-fg` on its `-soft`; `accent-fg` on `accent` and on `accent-hover`; `danger-fg` on `danger`; `danger` and the severity colours on `surface` and `surface-2`.
- **3:1** for non-text: `ring` and `accent` on `bg`, `surface` and `surface-2`; the severity bars on `surface-3`.

The pair list is the one the Tidewater proposal was checked with (`proposals/palette.md` §5). Tidewater passes it today; Evergreen passed it when it was proposed.

### End-to-end tests

| Suite | Today | With N palettes |
|---|---|---|
| `visual.spec.ts` (key pages, 2 widths, 2 themes) | default | **default only**. A palette changes token values, not layout |
| `components.spec.ts` (`/dev/components`: screenshot and axe, 2 themes) | default | **every palette**: 2 screenshots and 2 axe runs each |
| `theme.spec.ts` | theme before first paint | plus: a stored palette is on `<html>` and `--bg` is that palette's before first paint; an unknown name shows Tidewater; the choice survives a reload; no CSP error |
| a11y on real pages | default | default, plus the Account page once in each palette |

So a new palette costs 2 screenshots, not a copy of the suite. Every component in every variant is on the gallery, and axe checks contrast there in the real components.

### Adding a palette

1. Write `docs/design/palettes/<id>.md`: the 29 tokens, light and dark.
2. Write `web/src/palettes/<id>.css`: the three blocks of §1, and import it in `index.css` after the default blocks.
3. Add it to `web/src/palettes.ts`.
4. Run the unit tests: `tokens.test.ts` and `contrast.test.ts` must pass. A failing pair is fixed in the palette, never by loosening the test.
5. Check it for colour-blind readers, as `proposals/palette.md` §5 does: red, amber, success and the accent must stay apart.
6. Run `mise run test:e2e:update-snapshots` for the gallery, and look at both new screenshots.

No component, API, email or icon changes.

## 5. Work breakdown

Emails are out of scope in every slice: `tokens.go`, `email.md`, the templates and their goldens don't change, and stay Tidewater.

| # | Slice | Size | Touches | Tests |
|---|---|---|---|---|
| 1 | **Palettes in CSS, with guardrails.** No visible change | M | `index.css` (default selectors, the import), `web/src/palettes/evergreen.css`, `web/src/palettes.ts`, `docs/design/palettes/evergreen.md`, `direction.md` §2 and §5 | `tokens.test.ts` for N palettes; new `contrast.test.ts`; block patterns in `tokens_test.go` and `theme.spec.ts` |
| 2 | **The gallery in every palette** | S | `ComponentGallery.tsx` (a palette control), `components.spec.ts` | 2 new gallery screenshots and axe runs for Evergreen |
| 3 | **The choice and the picker** | M | new `web/src/palette.ts` (`usePalette`, like `theme.ts`), the inline script in `index.html` and its hash in `nginx/security-headers.conf`, the Appearance card on `AccountPage.tsx`, a `PalettePicker` component, the gallery, `direction.md` §3 and §5 | unit tests for the hook, the script and the picker; `theme.spec.ts`; the Account page's 4 visual baselines; axe on the Account page per palette |
| 4 | **Sync per user** (optional) | M | a migration adding nullable `palette` and `theme` to `accounts`; the account's API (read with the account, a `PATCH` for the two); `palette.ts` and `theme.ts` reconcile on load, with the browser's copy as the cache for first paint | Go tests for the API and for refusing unknown values; web tests for the reconcile |

Order: 1, 2, 3. Slice 1 is safe to merge by itself. Slice 3 is where people first see anything. Slice 4 only if decision 2 goes that way.

## 6. Decisions for the owner

| # | Decision | Recommendation | The other choice |
|---|---|---|---|
| 1 | What it's called in the UI | "Colour scheme", with "Theme" kept for System, Light, Dark | "Theme" for the palette and "Appearance" or "Mode" for light and dark, which renames what's there |
| 2 | Where the choice is stored | Per browser, as the theme is | Per user and synced (slice 4), or an Organization default with a user override |
| 3 | The mark in the UI | Keeps Tidewater's colours in every scheme, as the favicon and emails do | The sidebar's mark takes the scheme's colours: the palette then also sets `--mark-*` (the mockup shows both) |
| 4 | Where the picker is | An Appearance card on the Account page; the Account menu keeps only the theme | Also a radio group in the Account menu |
| 5 | A palette file | The whole token set in every block | Only the tokens that differ, which is smaller but can pick up the wrong theme's value |
| 6 | Visual tests | The full suite on the default; the gallery on every palette | The full suite on every palette: about 150 more screenshots each |
| 7 | Evergreen's values | As shipped in #322 | Revisit them first |

## 7. Unsure of

- **The alias on the default blocks.** Giving Tidewater's blocks a second selector is what lets the picker preview Tidewater while another scheme is on. It means changing three tests' patterns. The other way is to repeat Tidewater's values in a palette file of its own, which costs 0.3 kB and a second source of truth for the default.
- **Bundle size** is measured on the source, minified by hand. A production build may differ a little.
- **The light shadows** are shared and tinted with Tidewater's ink. At 6 to 25% I can't see it on Evergreen, but a much warmer palette might want its own; the shadows would then join the palette's set.
- **The mark beside another scheme.** A sea-blue mark in a fir-green sidebar is a deliberate contrast, not a match. If that reads as a mistake once it's real, decision 3 flips cheaply: four more tokens per palette.
- **Slice 4's shape.** I read that `accounts` exists and that the theme isn't stored on the server. I didn't read the account API closely enough to size the `PATCH` beyond M.
- **Contrast of Evergreen** was checked when it was proposed, with my own script. `contrast.test.ts` in slice 1 is what makes it a standing check.
