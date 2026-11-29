# Selectable colour schemes

**Status: accepted by the owner on 2026-11-28, with the decisions in §6, and built.** The logo decision is superseded on 2026-11-28 by [`one-logo.md`](one-logo.md): one ridge mark in every scheme. [`direction.md` §2.5](../direction.md#25-colour-schemes) is the guide to the schemes as they are, and how to add one.

**As built.** Where the build differs from this proposal, the lines below say so, and `direction.md` is right:

- Each scheme's values are in `direction.md` §2.5, under a heading of its name, not in `docs/design/palettes/<id>.md`.
- The SVG favicon's `<link>` in `index.html` names each other scheme's favicon in a `data-palette-<id>` attribute. The pre-paint script applies a stored scheme only if that attribute names it, rather than building `/favicon-<name>.svg` from any name that looks right, so an unknown name never asks for a missing favicon.
- The shadows are shared, as §1 says: a scheme sets the 34 colour tokens and nothing else.
- The Account page has no screenshot baselines, as there were none to change; axe and `theme.spec.ts` cover it in each scheme.
- The default blocks' selectors keep the plain one on a line of its own, so no test's pattern changed, and `server/internal/notify` is untouched.

Lookout's web UI gets more than one colour scheme. Tidewater stays the default; Evergreen is the second; more can follow. Light and dark stay as they are: a scheme is a palette that has both.

**Scope: the web UI only.** Everything in the UI follows the chosen scheme: its colours, its logo in the header and on the sign-in page, and the favicon in the browser tab.

These stay on the default scheme, Tidewater, whatever is chosen:

- emails, and the logo in them;
- the installed-app icons: `apple-touch-icon.png`, `icon-192.png` and the manifest's `theme_color`;
- the PNG favicon, `favicon-32.png`, which a browser uses when it can't show an SVG one.

**Mockup:** [`themes/index.html`](themes/index.html). Open it in a browser: no server, no scripts, no network. It shows the picker on the Account page for Tidewater and Evergreen, in light and dark, and a Logo card with both logos at 72, 32, 26 and 16 px. ![Both logos in both themes](themes/logo-card.png)

**Words.** "Theme" already means System, Light or Dark, in the UI and in the code (`data-theme`, `useTheme`, `lookout-theme`). So the new thing is a **colour scheme** in the UI, and a **palette** in the code (`data-palette`, `usePalette`, `lookout-palette`).

## 1. Token architecture

A palette is one CSS file that gives new values to the colour tokens. No component changes: components already read only the tokens.

### What a palette sets

Every colour token of `direction.md` §2.1, the mark's among them: 34 tokens, from `--bg` to `--mark-edge`. Each scheme has its own logo, so it has its own `--mark-*` values (§1b). It does **not** set:

- `--shadow-*`: shared. The light shadows are tinted with Tidewater's ink at 6 to 25%, which reads the same on any of these palettes.
- `color-scheme`: that's the theme's, not the palette's.

Each palette sets the **whole** set in each of its blocks, even where a value equals Tidewater's (Evergreen shares 9 of its 29 UI colours). A partial palette would take its missing tokens from whichever Tidewater block happened to match, light or dark, and that's the bug this rule removes.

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

So one ordering rule: a palette's file is imported after the default blocks. Everything in dark is settled by specificity. The shadows, which a palette doesn't set, come from blocks 1 to 3 by the theme alone.

A preview element inside the page works the same way: `<span data-palette="evergreen">` on a dark page matches 4 and 6, and 6 wins.

### Tailwind v4

Nothing changes. `@theme inline` maps each utility to its variable once (`--color-accent: var(--accent)`), and the variable is resolved where it's used. So `bg-accent` follows the palette with no new utilities and no `dark:` or palette variants. The `dark` custom variant is untouched.

### Bundle size

All palettes ship in the one stylesheet. Loading one on demand would flash the default first. Evergreen in this form is about 2.4 kB minified and about 0.4 kB gzipped, measured on the source CSS, not on a production build. Its logo adds a drawing of under 1 kB to the JavaScript, and a favicon file of about 1 kB that's fetched only when it's the one chosen.

## 1b. A logo for each scheme

Each scheme carries its own logo, and a scheme added later brings one too. Each logo is **one drawing, used at every size**: there's no separate small version. Each is on the 32-unit tile, with shapes on even units, which are whole pixels at 16 px, and each is drawn from the five mark tokens.

| Scheme | Logo | |
|---|---|---|
| Tidewater | Tower in the firs | As shipped: `BrandMark.tsx`, `web/public/favicon.svg`, `assets/icon.svg` |
| Evergreen | Ridge behind ridge | New, below |

Superseded on 2026-11-28 by [`one-logo.md`](one-logo.md): Lookout now has one mark, ridge behind ridge, in every scheme, and each scheme gives it its own colours.

### Ridge behind ridge

The same tower as Tidewater's, four units to the left, against a pale low sun, standing on the nearer of two ridges. The far ridge is the mark's ink at 35%.

The shapes, as `BrandMark` draws them, inside the tile's clip path and over the sky gradient (`--mark-sky-1` to `--mark-sky-2`, top to bottom):

```tsx
<circle cx="12" cy="15" r="8" className="fill-mark-sun" />
<path
  d="M0 21 C6 19 12 21 18 20 C24 19 28 16 32 15 V32 H0 Z"
  className="fill-mark-ink"
  opacity="0.35"
/>
<g className="fill-mark-ink">
  <path d="M12 4 L20 10 H4 Z" />
  <rect x="6" y="10" width="12" height="6" />
  <rect x="4" y="16" width="16" height="2" />
  <path d="M6 18 H8 L7 27 H5 Z M16 18 H18 L19 27 H17 Z" />
  <path d="M0 27 C8 25 14 26 20 27 C26 28 30 27 32 26 V32 H0 Z" />
</g>
<rect x="8" y="12" width="8" height="2" className="fill-mark-sun" />
```

The tile, its clip path and its edge (`stroke-mark-edge`) are as they are for Tidewater.

The favicon, `web/public/favicon-evergreen.svg`, is the same drawing with Evergreen's light values written in, and the edge showing only in a dark browser, as `favicon.svg` has it:

```svg
<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32">
  <!-- The Lookout mark for the Evergreen colour scheme, "ridge behind
       ridge": the tower against a pale low sun, on the nearer of two
       ridges. One simple drawing, the same at every size, on a 32-unit
       grid whose even lines are whole pixels at 16 px. BrandMark.tsx
       draws the same shapes: change both together.
       The edge shows only in a dark theme, where the tile's dark ground
       would merge with a dark tab bar: the mark-edge token's dark value. -->
  <style>
    @media (prefers-color-scheme: dark) { .edge { stroke-opacity: 0.2; } }
  </style>
  <defs>
    <linearGradient id="sky" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0" stop-color="#186a4f"/>
      <stop offset="1" stop-color="#a8d8c0"/>
    </linearGradient>
    <clipPath id="tile">
      <rect width="32" height="32" rx="7"/>
    </clipPath>
  </defs>
  <g clip-path="url(#tile)">
    <rect width="32" height="32" fill="url(#sky)"/>
    <circle cx="12" cy="15" r="8" fill="#f6ecc0"/>
    <path d="M0 21 C6 19 12 21 18 20 C24 19 28 16 32 15 V32 H0 Z" fill="#0c2219" opacity="0.35"/>
    <g fill="#0c2219">
      <path d="M12 4 L20 10 H4 Z"/>
      <rect x="6" y="10" width="12" height="6"/>
      <rect x="4" y="16" width="16" height="2"/>
      <path d="M6 18 H8 L7 27 H5 Z M16 18 H18 L19 27 H17 Z"/>
      <path d="M0 27 C8 25 14 26 20 27 C26 28 30 27 32 26 V32 H0 Z"/>
    </g>
    <rect x="8" y="12" width="8" height="2" fill="#f6ecc0"/>
  </g>
  <rect class="edge" x="0.5" y="0.5" width="31" height="31" rx="6.5" fill="none" stroke="#e8efea" stroke-opacity="0" stroke-width="1"/>
</svg>
```

### Evergreen's mark tokens

Exactly as Evergreen shipped them in #322.

| Token | Light | Dark | Use in the mark |
|---|---|---|---|
| `--mark-sky-1` | `#186a4f` | `#1b5f49` | sky, top |
| `--mark-sky-2` | `#a8d8c0` | `#93c2ab` | sky, bottom |
| `--mark-sun` | `#f6ecc0` | `#ebe1b6` | the sun and the window |
| `--mark-ink` | `#0c2219` | `#0b1f17` | the tower and the near ridge; the far ridge at 35% |
| `--mark-edge` | `rgba(12, 34, 25, 0.12)` | `rgba(232, 239, 234, 0.2)` | the tile's edge |

Contrast inside the mark, by the WCAG 2.x formula. A logo's parts aren't held to 3:1, but these are the ones that have to read:

| Pair | Light | Dark |
|---|---|---|
| The cab on the sun | 14.05 | 13.07 |
| The window on the cab | 14.05 | 13.07 |
| The roof's edge on the sky, at its tip and at its eaves | 3.13 to 4.2 | 2.73 to 3.6 |
| The legs on the far ridge | 3.59 to 4.05 | 3.10 to 3.49 |
| The far ridge on the sky | 1.5 to 1.9 | 1.5 to 1.8 |
| The top of the tile on `surface` | 6.54 | 2.32 |
| The near ridge on `surface`, and with the edge in dark | 16.69 | 1.02, and 1.83 with the edge |

The far ridge is a tone, not a shape that has to be read. In dark, the near ridge is the page's own colour, which is what `--mark-edge` is for.

### How the logo follows the scheme

- **In the page.** `BrandMark` draws the chosen palette's shapes, from a drawing per palette, and takes a `palette` prop so the picker can show each row's own. The mark tokens come from the palette's CSS. So the header and the sign-in page follow with no flash: the attribute is set before first paint, and the drawing is chosen on the first render from the same stored value.
- **In the browser tab.** `index.html` keeps `<link rel="icon" href="/favicon.svg" type="image/svg+xml">` for Tidewater. Another palette's favicon is `/favicon-<id>.svg`, named on that link in a `data-palette-<id>` attribute (as built). The pre-paint script points the link at it, and `usePalette` does the same when the choice changes.
- **A browser that doesn't use SVG favicons**, as Safari doesn't, shows `favicon-32.png`, which stays Tidewater. That's a limit of this design, not a bug.

## 2. Where the choice lives

Today the theme is per browser: `localStorage["lookout-theme"]`, read by an inline script in `index.html` before first paint. The API and the database don't know it.

| Option | For | Against |
|---|---|---|
| **Per browser** (decided) | The same as the theme. No API, no migration. Works before sign-in. Nothing to sync wrong | A second browser or device starts on Tidewater |
| Per user, synced | Follows the person | Needs a column, an API and a cache in the browser anyway, since the account isn't loaded at first paint. The theme would then be the odd one out |
| Organization default, user override | An Organization could set its look | A person in two Organizations would see the app change colour as they switch. More settings, more audit entries, and the sign-in page can't know the Organization |

**Decided: per browser, in `localStorage["lookout-palette"]`.** Syncing per user is not planned.

**Before first paint.** The inline script in `index.html` gains a few lines. It reads `lookout-palette` and, if the SVG favicon's link names that palette's favicon in a `data-palette-<name>` attribute (as built; proposed: if it looks like a palette's name), it sets `data-palette` on `<html>` and points the link at that favicon. It doesn't hold a list of names, so adding a palette doesn't change the script, or its hash in `nginx/security-headers.conf`. The hash changes once, in the slice that adds the lines; `theme.test.ts` already fails if the two drift.

**A name that isn't a palette**, such as one left by a scheme that was later removed, isn't named on the favicon link, so the script leaves the page, and its favicon, on Tidewater. As the app starts, it removes the name from storage.

**The sign-in page.** It shows what this browser last chose, its logo included, or Tidewater in a browser that has chosen nothing. Signing out keeps the choice, as it keeps the theme. The sign-in page has no picker.

## 3. The UI

**Where.** A new **Appearance** card on the Account page, first, with two parts:

- **Theme**: System, Light, Dark, as the segmented `ThemeToggle`.
- **Colour scheme**: a `radiogroup` of bordered `Radio` rows, the pattern the binding dialogs' `VaultPicker` already uses, with `--accent-soft` and an `--accent` border for the one chosen.

The Account menu keeps its Theme radios and gains nothing. The theme is changed often and belongs one press away; the scheme is set once, and a list in a menu grows with every palette.

**A row** has the palette's name, an outline `Pill` "Default" on Tidewater, one line about it, and a preview: the scheme's logo (`BrandMark` with its `palette`), five swatches (`bg`, `surface-2`, `accent`, `accent-soft`, `success-soft-fg`) over a small primary `Button` and a success `Pill`. The preview carries `data-palette`, so it's drawn from that palette's real tokens in the current theme, with no colour written in a component. It's `aria-hidden`: the name and the line say it.

**Behaviour.** Like a `Switch`, a choice takes effect when pressed, with no Save. The page changing colour is the confirmation, so there's no toast. Arrow keys move and choose, as radios do. If storage is blocked, the choice lasts until the page reloads, as the theme's does.

**Page rules (direction.md §3).** The Account page keeps its one header and its cards. A radio group of choices isn't a collection of objects, so it isn't a table. The card's intro is one line: "How Lookout looks in this browser."

The component gallery, `/dev/components`, gets a palette control beside its `ThemeToggle`, and shows the picker itself as a component.

## 4. Guardrails

### One list of palettes

`web/src/palettes.ts` exports the list: `id`, name, the one line, and its favicon's path. The mark's drawings are keyed by the same `id`. The picker, the hook and the tests all read it. A palette is real when it's in the list, has a CSS file and has its table in `direction.md` §2.5.

### Docs and `tokens.test.ts`

- `direction.md` §2.1 stays Tidewater's table and the default's source of truth.
- Each other palette has its table (Token, Light, Dark) for its 34 tokens in `direction.md` §2.5, under a heading of its name (as built; proposed: `docs/design/palettes/<id>.md`).
- `tokens.test.ts` runs for every palette in the list:
  - its three blocks (light, dark preferred, dark chosen) each define **exactly** the palette token set: every one of the 34, and no `--shadow-*`;
  - their values match its doc's table;
  - its file is imported by `index.css`, after the default blocks;
  - every palette file in `web/src/palettes/` is in the list, and the reverse.
- A logo test, for every palette in the list:
  - `BrandMark` has a drawing for it;
  - its favicon file exists, has the same shapes as that drawing, and has the palette's light mark values written in, with the edge at the dark `--mark-edge` opacity under `prefers-color-scheme: dark`.
- The default blocks' selectors gain `[data-palette="tidewater"]`, before the plain one, which keeps a line of its own. So the three tests that find a block by `:root {` (`tokens.test.ts`, `server/internal/notify/tokens_test.go` and `web/e2e/theme.spec.ts`) read them unchanged (as built; proposed: their patterns change). The email test keeps reading the default blocks only.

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
| `theme.spec.ts` | theme before first paint | plus: a stored palette is on `<html>`, `--bg` is that palette's and the favicon link is its own, before first paint; the header's mark is that palette's drawing; an unknown name shows Tidewater and its favicon; the choice survives a reload; no CSP error |
| a11y on real pages | default | default, plus the Account page once in each palette |

So a new palette costs 2 screenshots, not a copy of the suite. Every component in every variant is on the gallery, and axe checks contrast there in the real components.

### Adding a palette

Superseded by `direction.md` §2.5, which is the guide as built. As proposed:

1. Write `docs/design/palettes/<id>.md`: the 34 tokens, light and dark, and its logo.
2. Write `web/src/palettes/<id>.css`: the three blocks of §1, and import it in `index.css` after the default blocks.
3. Draw its logo: one drawing on the 32-unit tile, the same at every size, from the five mark tokens. Add it to `BrandMark`'s drawings, and write `web/public/favicon-<id>.svg` from it with the light values.
4. Add it to `web/src/palettes.ts`.
5. Run the unit tests: `tokens.test.ts`, `contrast.test.ts` and the logo test must pass. A failing pair is fixed in the palette, never by loosening the test.
6. Check it for colour-blind readers, as `proposals/palette.md` §5 does: red, amber, success and the accent must stay apart. Look at the logo at 16 px.
7. Run `mise run test:e2e:update-snapshots` for the gallery, and look at both new screenshots.

No component other than `BrandMark`'s drawings changes, and no API, email, PNG icon or manifest.

## 5. Work breakdown

Emails are out of scope in every slice: `tokens.go`, `email.md`, the templates, their logo and their goldens don't change, and stay Tidewater. So do `apple-touch-icon.png`, `icon-192.png`, `favicon-32.png` and `manifest.json`.

| # | Slice | Size | Touches | Tests |
|---|---|---|---|---|
| 1 | **Palettes in CSS, with guardrails.** No visible change | M | `index.css` (default selectors, the import), `web/src/palettes/evergreen.css` with Evergreen's 34 tokens as shipped in #322, `web/src/palettes.ts`, Evergreen's table in `direction.md` §2.5 (as built; proposed: `docs/design/palettes/evergreen.md`), `direction.md` §2 and §5 | `tokens.test.ts` for N palettes; new `contrast.test.ts`; (as built, the block patterns in `tokens_test.go` and `theme.spec.ts` didn't need to change) |
| 2 | **A logo for each scheme.** No visible change | M | `BrandMark.tsx`: a drawing per palette and a `palette` prop; `web/public/favicon-evergreen.svg`; `direction.md` §7 | the logo test of §4; `AppShell.test.tsx` for the default drawing |
| 3 | **The gallery in every palette** | S | `ComponentGallery.tsx` (a palette control, and every palette's `BrandMark`), `components.spec.ts` | 2 new gallery screenshots and axe runs for Evergreen; the default gallery's 2 baselines change once |
| 4 | **The choice and the picker** | M | new `web/src/palette.ts` (`usePalette`, like `theme.ts`: stores, sets `data-palette`, swaps the favicon link, repairs an unknown name); the inline script in `index.html` and its hash in `nginx/security-headers.conf`; `BrandMark` reads the choice where no `palette` is passed (the sidebar, the sign-in page); the Appearance card on `AccountPage.tsx`; a `PalettePicker` component; the gallery; `direction.md` §3 and §5 | unit tests for the hook, the script and the picker; `theme.spec.ts`; axe on the Account page per palette (as built: there were no Account page baselines to change) |
| — | Sync per user | — | **Not planned** (decision 2) | |

Order: 1, 2, 3, 4. Slices 1 and 2 can be built side by side, and each is safe to merge by itself. Slice 4 is where people first see anything.

## 6. Decisions

Decided by the owner on 2026-11-28.

| # | Decision | Decided | Was recommended |
|---|---|---|---|
| 1 | What it's called in the UI | "Colour scheme"; "Theme" stays System, Light, Dark | The same |
| 2 | Where the choice is stored | Per browser only, in `localStorage`. No sync per user | The same, with sync as an option |
| 3 | The logo | **Each scheme has its own logo, and the UI follows the chosen scheme everywhere: the header, the sign-in page and the favicon in the tab.** Tidewater keeps "tower in the firs"; Evergreen gets "ridge behind ridge". Emails, the installed-app icons, the manifest's `theme_color` and the PNG favicon stay Tidewater | The mark staying Tidewater in every scheme |
| 4 | Where the picker is | An Appearance card on the Account page; the Account menu keeps only the theme | The same |
| 5 | Visual tests | The full suite on Tidewater; the component gallery in every scheme | The same |
| 6 | Evergreen's colours | Exactly as shipped in #322 (`git show 9768d0e6:web/src/index.css`), its mark tokens too | The same |
| 7 | A palette file | The whole token set in every block | Not put to the owner: it stands as proposed |

## 7. Unsure of

- **The alias on the default blocks.** Giving Tidewater's blocks a second selector is what lets the picker preview Tidewater while another scheme is on. It means changing three tests' patterns. The other way is to repeat Tidewater's values in a palette file of its own, which costs 0.3 kB and a second source of truth for the default.
- **Bundle size** is measured on the source, minified by hand. A production build may differ a little.
- **The light shadows** are shared and tinted with Tidewater's ink. At 6 to 25% I can't see it on Evergreen, but a much warmer palette might want its own; the shadows would then join the palette's set.
- **The favicon in Safari.** Safari shows the PNG favicon, so its tab stays Tidewater in every scheme. Following the scheme there would need a PNG per palette, which the decision leaves out.
- **A removed palette's favicon.** Between first paint and the app starting, a stale name asks for a favicon that isn't there. The app repairs it, but for that moment the tab may show the PNG one.
- **The roof's tip in dark.** It's 2.73:1 on the sky there, under the 3:1 I'd like. The cab, which carries the mark, is on the sun at 13:1. A lighter top to the dark sky would lift it, but the colours are fixed as shipped.
- **Contrast of Evergreen**: its shipped UI values pass the pair list of §4 in both themes, by my own script. `contrast.test.ts` in slice 1 is what makes it a standing check.
