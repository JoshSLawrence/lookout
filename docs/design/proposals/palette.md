# A refreshed colour scheme and logo

**Status: proposal, awaiting the owner's sign-off. Nothing here is built.**

An intentional refresh of Lookout's colours and logo, in light and dark. The name and the lookout-tower identity stay. Only token *values* change: every token keeps its name, so no component changes apart from the mark's shapes, if a redrawn logo is chosen.

**Mockup:** [`palette/index.html`](palette/index.html). Open it in a browser and pick a colour option and a logo. It shows the same screen in light and dark, with no scripts and no network. Its Logo card shows both logos for the option at 72, 32, 26 (the header) and 16 px.

## 1. The three options

| Option | Accent (light / dark) | Surface | Page background | Text |
|---|---|---|---|---|
| A · Tidewater | `#0e5f7d` / `#19779b` | `#ffffff` / `#141c1a` | `#f3f5f4` / `#0c1211` | `#14201d` / `#e9efed` |
| B · Blue hour | `#4340b5` / `#645dd9` | `#ffffff` / `#151821` | `#f4f5f8` / `#0d0f15` | `#171a24` / `#eceef4` |
| C · Fog and basalt | `#22272e` / `#d9dde1` | `#ffffff` / `#17191a` | `#f4f5f5` / `#0e0f10` | `#16181a` / `#edeeef` |

- **A · Tidewater.** Pacific Northwest forest and sea. Fog-grey neutrals with a faint spruce tint, near-black evergreen in dark, and a cold-sea blue-teal accent. Green stays free for "all good", and the info tone moves to a violet-blue so it's apart from the accent.
- **B · Blue hour.** The sky from the tower just after sunset. Slate-blue neutrals and an indigo accent. The info tone moves to a sea teal, so it's apart from the accent.
- **C · Fog and basalt.** Weather round the tower. Neutral greys and an ink-coloured primary button, near-white in dark. Colour is kept for status, links and the mark.

All three share one set of red, amber and green, tuned to stay apart from each other for colour-blind readers (§5).

In A and B, the dark theme's primary button is a deep fill with white text, not a bright fill with dark text. A row of `Claim` buttons then sits quietly in the table. C can't do that: an ink button on a dark page has to be light.

## 2. Recommendation: A · Tidewater, with its new-direction logo

- It's the forest-and-sea direction, and it fits the tower: evergreen in the surfaces, cold water in the actions.
- Blue-teal reads as calm and trustworthy, and it's far from red, amber and green, so an action never looks like a status.
- The logo: "tower in the firs" (§4). It's the same tower, now between two firs above the water, so the mark says forest and sea as the colours do. It needs a simpler drawing at 16 px, as today's mark already has.
- B is the safest look for an admin tool, but it's the look many of them have. C is the quietest, but its dark primary button is the brightest thing on the page, and the brand is carried by the mark alone.

## 3. Decisions for the owner

| # | Decision | Recommendation | The other choice |
|---|---|---|---|
| 1 | Which palette | A · Tidewater | B · Blue hour, or C · Fog and basalt |
| 2 | The dark theme's primary button (A and B) | A deep fill with white text, as in the mockup | A bright fill with dark text: `--accent` `#5bbbe3` with `--accent-fg` `#04181c` in A |
| 3a | The logo, if palette A | New direction: tower in the firs | Recolour: dusk over the water |
| 3b | The logo, if palette B | New direction: night watch | Recolour: the last light |
| 3c | The logo, if palette C | New direction: above the fog | Recolour: the tower in fog |
| 4 | The info tone in A | Violet-blue, apart from the accent | A plain blue, closer to the accent |
| 5 | Red, amber and green | The shared set here, tuned for colour-blind readers | Keep today's values, re-checked on the new surfaces |
| 6 | The borders of inputs and secondary buttons (`--border-strong`) | Keep their weight: they're quiet edges on labelled controls (§5) | Darken them to 3:1 against the surface, which makes every input and secondary button heavier |
| 7 | The email's fallback tile behind the mark (`mark-tile`) | Point it at `--mark-sky-1`, so it stays the mark's colour | Let it follow `--ring`, and become the accent colour |
| 8 | How it ships | Three pull requests: a preparation with no visible change, the colours, then the logo (§6) | One pull request |

## 4. The logo

Each option has two logos. Both keep the fire lookout.

- **Recolour:** today's drawing, in the option's colours.
- **New direction:** redrawn to suit the option.

Every logo is drawn from the mark's four tokens (`--mark-sky-1`, `--mark-sky-2`, `--mark-sun`, `--mark-ink`), which are used only for the mark, with a softer set for dark. The mockup shows each one in both themes at 72, 32, 26 and 16 px, and the picker puts either in the header.

| Option | Logo | What it suggests | Risk |
|---|---|---|---|
| A | Recolour: dusk over the water | The same tower, with a pale low sun in a sea-blue sky | Low: today's shapes already read at 16 px. A blue square tile is a common look, so the tower has to carry it |
| A | **New direction: tower in the firs** | The tower between two firs above the water, with the sun's reflection below: forest and sea at once | The firs crowd the tower at 16 px, and the reflection is under a pixel there. It needs a simpler 16 px drawing |
| B | Recolour: the last light | Indigo above, the sunset's glow at the horizon, the same tower | Low at small sizes. An indigo-to-orange gradient is a familiar app-icon look |
| B | **New direction: night watch** | No sun: a lit window on the ridge under the first star. Someone is on watch | The star is two pixels at 16 px and may read as a speck. With no sun disc, the tower has less behind it |
| C | Recolour: the tower in fog | A pale disc of sun through grey | The quietest of all: a grey tile is easy to miss in a row of browser tabs |
| C | **New direction: above the fog** | The tower as a pale glyph on basalt, its legs going down into two bands of fog | Light-on-dark turns the mark's look around. It's plain, so it relies on the roof's shape to not read as a house |

In bold: the one I'd pick for that option. For A and B the redrawn logo says what the palette says. For C the recolour is too faint to find, and the glyph isn't.

None is close to a well-known mark that I know of. That's my own judgement, not a trademark search.

The mark's token values, light / dark:

| Option | Logo | `--mark-sky-1` | `--mark-sky-2` | `--mark-sun` | `--mark-ink` |
|---|---|---|---|---|---|
| A | Recolour | `#0e5f7d` / `#135a75` | `#7cc3cf` / `#6fb2bd` | `#fbe7ae` / `#f0dca6` | `#0d2327` / `#0c2024` |
| A | New direction | `#0e5f7d` / `#135a75` | `#8fcdd3` / `#7dbac0` | `#fbe7ae` / `#f0dca6` | `#0b2226` / `#0a1f23` |
| B | Recolour | `#4340b5` / `#403da6` | `#f0a05a` / `#e2975a` | `#fcd34d` / `#f3ce56` | `#1b173d` / `#1a1638` |
| B | New direction | `#322f96` / `#34318f` | `#e9925a` / `#d98a58` | `#fde08a` / `#f3d684` | `#14112e` / `#13102b` |
| C | Recolour | `#5d6b78` / `#566370` | `#c4ccd3` / `#b3bbc2` | `#f4f1e6` / `#e6e3d8` | `#16181a` / `#141618` |
| C | New direction | `#22272e` / `#353c44` | `#4b5560` / `#5c6772` | `#f4f1e6` / `#ecebe4` | `#16181a` / `#1b1e21` |

Two things hold for every logo:

- Favicons, app icons and the email image are files, not tokens, so they take the light values. Today's do the same.
- The email's fallback tile takes its colour from `--ring` today. Decision 7 points it at `--mark-sky-1`, so it stays the mark's colour.

Today's logo could also stay as it is on any of the three: it's in the mockup's picker, for reference.

## 5. Accessibility

Each option was checked with the WCAG 2.x contrast formula, in both themes, on every pair the app and the emails use: 4.5:1 for text and 3:1 for focus rings, the active tab's bar, the switch and the severity bars. All pass. The tables are in the appendix.

- The lowest text pair: A `fg-3` on `surface-2`, 4.56:1; B `accent-fg` on `accent-hover`, 4.60:1; C `fg-3` on `surface-2`, 4.78:1.
- `--border-strong` on `--surface` is about 1.6:1 to 1.8:1 in all three (A 1.64:1 light, 1.78:1 dark). It's kept at today's weight on purpose: an input also has a label and a filled surface. Decision 6 is whether to make it 3:1.
- Dark's solid danger button (a delete dialog's confirm) stays a light red with dark text. `--danger` is also the danger text colour, which has to be light on a dark page.

**Colour-blind readers.** The accent, the danger red, and the red, amber and green text colours were run through a colour-vision simulation (Machado, 2009, full strength), and the difference between each pair measured as ΔE (CIE76). About 2 is the least an eye can see; above 10 is plainly different. In protanopia and deuteranopia, the two common kinds, the closest pair in any option and theme is 13. Tritanopia is rare, and there the closest is the accent and the green in A's light theme, at 7: one is a button's fill and the other is status text, so they never stand in for each other.

The pale fills behind pills and callouts are close to each other by design, for everyone. So the rule in `direction.md` still carries the meaning: a dot or an icon, and words that say what the colour says.

## 6. Build plan

Changing a colour today means changing `web/src/index.css`, `direction.md` §2.1, `server/internal/notify/tokens.go` and `email.md` §3.1 together: `tokens.test.ts`, `TestEmailTokensMatchWeb` and `TestEmailTokensMatchDoc` fail otherwise. So the web app and the emails change in the same pull request.

**Slice 1: preparation, no visible change.**

- `tokens.go`: map `mark-tile` to `mark-sky-1` instead of `ring` (decision 7), with the `mark-sky-1` values. Update `email.md` §3.1 and §3.5 to say so.
- `digest_test.go`, `layout_test.go` and `tokens_test.go` name colours as hex. Have them look the hex up by token name, so they don't change with the palette.
- Check `web/e2e` and the unit tests for a colour written as a value, and do the same.

**Slice 2: the colours.** The mark keeps today's values here.

- `docs/design/direction.md`: the §2.1 table and the §2.4 light shadows, from the chosen option's table below. Reword principle 5 and the two notes under the table that name the old hue, the Links paragraph that names it, and §7 if the mark changes.
- `web/src/index.css`: the same values in `:root` and both dark blocks. `web/src/tokens.test.ts` needs no change: it reads the table.
- `server/internal/notify/tokens.go` and `docs/design/email.md` §3.1 and §3.2 (the contrast figures, which `TestEmailContrast` checks), and the literal hexes in `templates/layout.html.tmpl` and `templates/components.html.tmpl`.
- Regenerate, don't hand-edit: the email goldens (`go test ./internal/notify -update`) and the e2e screenshots (`mise run test:e2e:update-snapshots`, 146 images, the `/dev/components` gallery among them). Look through both diffs.
- `/dev/components` needs no code change: it's built from the tokens. `components.spec.ts` runs axe on it in both themes, which checks the contrast again in the real components.

**Slice 3: the logo.**

- The `--mark-*` values in `direction.md` §2.1 and `index.css`, and §7's description of the mark.
- `assets/icon.svg` and `web/public/favicon.svg`, from the mockup's drawing. A recolour changes only their colours. A new direction also changes the shapes in `web/src/components/BrandMark.tsx`, and wants a simpler 16 px drawing in `favicon.svg`.
- Export again: `web/public/favicon-32.png`, `apple-touch-icon.png`, `icon-192.png`, and the email's `server/internal/notify/templates/mark-56.png`.
- `web/public/manifest.json`: `theme_color` becomes the light `--mark-sky-1`.
- `mark-tile` in `tokens.go` and `email.md` follows `--mark-sky-1` (slice 1), so the email goldens are regenerated again.
- The e2e screenshots again: the mark is in every one with the sidebar. `AppShell.test.tsx` checks the mark's tokens and needs no change for a recolour.

Slices 2 and 3 can be one pull request, which regenerates the screenshots once.

The older mockups in `docs/design` keep their colours: they record what was proposed then.

## Appendix A · Tidewater

| Token | Light | Dark | Use |
|---|---|---|---|
| `--bg` | `#f3f5f4` | `#0c1211` | page background |
| `--surface` | `#ffffff` | `#141c1a` | cards, tables, sidebar, inputs |
| `--surface-2` | `#eef1f0` | `#1b2523` | table headers, hover rows |
| `--surface-3` | `#e3e8e6` | `#24302d` | pressed, progress track |
| `--border` | `#dde3e0` | `#26322f` | hairlines |
| `--border-strong` | `#c3ccc8` | `#384743` | inputs, secondary buttons |
| `--fg` | `#14201d` | `#e9efed` | body text |
| `--fg-2` | `#4a5753` | `#a7b4b0` | secondary text |
| `--fg-3` | `#62706b` | `#84928d` | labels, captions |
| `--accent` | `#0e5f7d` | `#19779b` | primary button, active tab, switch on |
| `--accent-fg` | `#ffffff` | `#ffffff` | text on accent |
| `--accent-hover` | `#0a4a63` | `#1b7da5` | primary button on hover |
| `--accent-soft` | `#dceef6` | `#0f2c3a` | active nav item, accent pill, chips |
| `--accent-soft-fg` | `#0b4f69` | `#8fd3f0` | text on accent-soft |
| `--link` | `#0c5673` | `#8fd3f0` | links in a sentence, data links on hover |
| `--ring` | `#1d8fb8` | `#5bbbe3` | focus ring |
| `--danger` | `#a61b26` | `#f47a72` | danger text, solid danger button |
| `--danger-fg` | `#ffffff` | `#1f0605` | text on danger |
| `--danger-soft` | `#fde5e2` | `#3d1512` | danger pill and callout |
| `--danger-soft-fg` | `#7d121b` | `#f99aa0` | text on danger-soft, Many figure |
| `--warning-soft` | `#fbeebb` | `#3a2c05` | warning pill and callout |
| `--warning-soft-fg` | `#8a5700` | `#f7d154` | text on warning-soft, Some figure |
| `--success-soft` | `#dff3e6` | `#17301a` | success pill and callout |
| `--success-soft-fg` | `#136a45` | `#9ade8f` | text on success-soft, None figure |
| `--info-soft` | `#ebe9fb` | `#231f4d` | info pill and callout |
| `--info-soft-fg` | `#4a3fa8` | `#bcb4fa` | text on info-soft |
| `--neutral-soft` | `#eaeeec` | `#24302d` | neutral pill, counts |
| `--neutral-soft-fg` | `#3f4b47` | `#cfd8d5` | text on neutral-soft |
| `--scrim` | `rgba(20, 32, 29, 0.45)` | `rgba(0, 0, 0, 0.6)` | dialog backdrop, drawer |
| `--mark-sky-1` | `#0e5f7d` | `#135a75` | brand mark: sky, top (§4, the new-direction logo) |
| `--mark-sky-2` | `#8fcdd3` | `#7dbac0` | brand mark: sky, bottom |
| `--mark-sun` | `#fbe7ae` | `#f0dca6` | brand mark: light and window |
| `--mark-ink` | `#0b2226` | `#0a1f23` | brand mark: tower and land |
| `--shadow-sm` | `0 1px 2px rgba(20, 32, 29, 0.06)` | `0 1px 2px rgba(0, 0, 0, 0.4)` | cards |
| `--shadow-md` | `0 4px 12px -2px rgba(20, 32, 29, 0.1), 0 1px 3px rgba(20, 32, 29, 0.06)` | `0 4px 12px -2px rgba(0, 0, 0, 0.5), 0 1px 3px rgba(0, 0, 0, 0.4)` | popovers, toasts |
| `--shadow-lg` | `0 20px 40px -12px rgba(20, 32, 29, 0.25)` | `0 20px 40px -12px rgba(0, 0, 0, 0.7)` | dialogs |

### Contrast

| Foreground | Background | Light | Dark | Needs |
|---|---|---|---|---|
| `fg` | `bg` | 15.29 | 16.24 | 4.5:1 |
| `fg` | `surface` | 16.75 | 14.89 | 4.5:1 |
| `fg` | `surface-2` | 14.73 | 13.50 | 4.5:1 |
| `fg` | `surface-3` | 13.52 | 11.74 | 4.5:1 |
| `fg-2` | `bg` | 6.90 | 8.83 | 4.5:1 |
| `fg-2` | `surface` | 7.56 | 8.09 | 4.5:1 |
| `fg-2` | `surface-2` | 6.65 | 7.34 | 4.5:1 |
| `fg-2` | `surface-3` | 6.10 | 6.38 | 4.5:1 |
| `fg-3` | `bg` | 4.74 | 5.83 | 4.5:1 |
| `fg-3` | `surface` | 5.19 | 5.35 | 4.5:1 |
| `fg-3` | `surface-2` | 4.56 | 4.85 | 4.5:1 |
| `accent-fg` | `accent` | 7.11 | 5.06 | 4.5:1 |
| `accent-fg` | `accent-hover` | 9.67 | 4.64 | 4.5:1 |
| `accent-soft-fg` | `accent-soft` | 7.53 | 8.84 | 4.5:1 |
| `fg` | `accent-soft` | 14.04 | 12.51 | 4.5:1 |
| `link` | `bg` | 7.39 | 11.48 | 4.5:1 |
| `link` | `surface` | 8.09 | 10.53 | 4.5:1 |
| `link` | `surface-2` | 7.12 | 9.54 | 4.5:1 |
| `danger` | `bg` | 6.83 | 7.09 | 4.5:1 |
| `danger` | `surface` | 7.48 | 6.50 | 4.5:1 |
| `danger` | `surface-2` | 6.58 | 5.90 | 4.5:1 |
| `danger-fg` | `danger` | 7.48 | 7.25 | 4.5:1 |
| `danger-soft-fg` | `danger-soft` | 8.85 | 7.73 | 4.5:1 |
| `warning-soft-fg` | `warning-soft` | 5.24 | 9.21 | 4.5:1 |
| `success-soft-fg` | `success-soft` | 5.70 | 8.97 | 4.5:1 |
| `info-soft-fg` | `info-soft` | 6.85 | 8.04 | 4.5:1 |
| `neutral-soft-fg` | `neutral-soft` | 7.77 | 9.40 | 4.5:1 |
| `fg` | `neutral-soft` | 14.30 | 11.74 | 4.5:1 |
| `danger-soft-fg` | `surface` | 10.64 | 8.39 | 4.5:1 |
| `danger-soft-fg` | `surface-2` | 9.36 | 7.61 | 4.5:1 |
| `warning-soft-fg` | `surface` | 6.10 | 11.73 | 4.5:1 |
| `warning-soft-fg` | `surface-2` | 5.36 | 10.64 | 4.5:1 |
| `success-soft-fg` | `surface` | 6.61 | 10.92 | 4.5:1 |
| `success-soft-fg` | `surface-2` | 5.82 | 9.90 | 4.5:1 |
| `link` | `info-soft` | 6.78 | 9.27 | 4.5:1 |
| `link` | `warning-soft` | 6.96 | 8.26 | 4.5:1 |
| `link` | `danger-soft` | 6.74 | 9.70 | 4.5:1 |
| `link` | `success-soft` | 6.98 | 8.65 | 4.5:1 |
| `ring` | `bg` | 3.38 | 8.70 | 3:1 |
| `ring` | `surface` | 3.70 | 7.98 | 3:1 |
| `ring` | `surface-2` | 3.26 | 7.23 | 3:1 |
| `accent` | `bg` | 6.50 | 3.74 | 3:1 |
| `accent` | `surface` | 7.11 | 3.43 | 3:1 |
| `accent` | `surface-2` | 6.26 | 3.11 | 3:1 |
| `fg-3` | `surface-3` | 4.19 | 4.22 | 3:1 |
| `danger-soft-fg` | `surface-3` | 8.59 | 6.61 | 3:1 |
| `warning-soft-fg` | `surface-3` | 4.92 | 9.25 | 3:1 |
| `success-soft-fg` | `surface-3` | 5.34 | 8.61 | 3:1 |
| `info-soft-fg` | `surface` | 8.18 | 9.12 | 3:1 |

### Colour vision

| Vision | Light: closest pair | ΔE | Dark: closest pair | ΔE |
|---|---|---|---|---|
| Typical | danger text and warning text | 41 | warning text and success text | 49 |
| Protanopia (no red cones) | danger and success text | 13 | warning text and success text | 30 |
| Deuteranopia (no green cones) | danger and warning text | 13 | danger and success text | 13 |
| Tritanopia (no blue cones) | accent and success text | 7 | danger text and warning text | 25 |

## Appendix B · Blue hour

| Token | Light | Dark | Use |
|---|---|---|---|
| `--bg` | `#f4f5f8` | `#0d0f15` | page background |
| `--surface` | `#ffffff` | `#151821` | cards, tables, sidebar, inputs |
| `--surface-2` | `#eff1f5` | `#1c202b` | table headers, hover rows |
| `--surface-3` | `#e4e7ee` | `#252a37` | pressed, progress track |
| `--border` | `#dfe2ea` | `#272c3a` | hairlines |
| `--border-strong` | `#c5cad6` | `#394052` | inputs, secondary buttons |
| `--fg` | `#171a24` | `#eceef4` | body text |
| `--fg-2` | `#4c5263` | `#aab0c0` | secondary text |
| `--fg-3` | `#646b7d` | `#878ea1` | labels, captions |
| `--accent` | `#4340b5` | `#645dd9` | primary button, active tab, switch on |
| `--accent-fg` | `#ffffff` | `#ffffff` | text on accent |
| `--accent-hover` | `#33308f` | `#6c66db` | primary button on hover |
| `--accent-soft` | `#eaeafb` | `#1f1e4a` | active nav item, accent pill, chips |
| `--accent-soft-fg` | `#37348f` | `#b9b7fa` | text on accent-soft |
| `--link` | `#3d3aa8` | `#b3b1f8` | links in a sentence, data links on hover |
| `--ring` | `#6a67e0` | `#8a87f0` | focus ring |
| `--danger` | `#a61b26` | `#f47a72` | danger text, solid danger button |
| `--danger-fg` | `#ffffff` | `#1f0605` | text on danger |
| `--danger-soft` | `#fde5e2` | `#3d1512` | danger pill and callout |
| `--danger-soft-fg` | `#7d121b` | `#f99aa0` | text on danger-soft, Many figure |
| `--warning-soft` | `#fbeebb` | `#3a2c05` | warning pill and callout |
| `--warning-soft-fg` | `#8a5700` | `#f7d154` | text on warning-soft, Some figure |
| `--success-soft` | `#dff3e6` | `#17301a` | success pill and callout |
| `--success-soft-fg` | `#136a45` | `#9ade8f` | text on success-soft, None figure |
| `--info-soft` | `#d9eef7` | `#0f2c3a` | info pill and callout |
| `--info-soft-fg` | `#0a5c7a` | `#8fd3f0` | text on info-soft |
| `--neutral-soft` | `#eceef3` | `#252a37` | neutral pill, counts |
| `--neutral-soft-fg` | `#414757` | `#d1d5e0` | text on neutral-soft |
| `--scrim` | `rgba(23, 26, 36, 0.45)` | `rgba(0, 0, 0, 0.6)` | dialog backdrop, drawer |
| `--mark-sky-1` | `#322f96` | `#34318f` | brand mark: sky, top (§4, the new-direction logo) |
| `--mark-sky-2` | `#e9925a` | `#d98a58` | brand mark: sky, bottom |
| `--mark-sun` | `#fde08a` | `#f3d684` | brand mark: light and window |
| `--mark-ink` | `#14112e` | `#13102b` | brand mark: tower and land |
| `--shadow-sm` | `0 1px 2px rgba(23, 26, 36, 0.06)` | `0 1px 2px rgba(0, 0, 0, 0.4)` | cards |
| `--shadow-md` | `0 4px 12px -2px rgba(23, 26, 36, 0.1), 0 1px 3px rgba(23, 26, 36, 0.06)` | `0 4px 12px -2px rgba(0, 0, 0, 0.5), 0 1px 3px rgba(0, 0, 0, 0.4)` | popovers, toasts |
| `--shadow-lg` | `0 20px 40px -12px rgba(23, 26, 36, 0.25)` | `0 20px 40px -12px rgba(0, 0, 0, 0.7)` | dialogs |

### Contrast

| Foreground | Background | Light | Dark | Needs |
|---|---|---|---|---|
| `fg` | `bg` | 15.92 | 16.51 | 4.5:1 |
| `fg` | `surface` | 17.36 | 15.28 | 4.5:1 |
| `fg` | `surface-2` | 15.35 | 14.02 | 4.5:1 |
| `fg` | `surface-3` | 14.02 | 12.36 | 4.5:1 |
| `fg-2` | `bg` | 7.15 | 8.83 | 4.5:1 |
| `fg-2` | `surface` | 7.79 | 8.17 | 4.5:1 |
| `fg-2` | `surface-2` | 6.89 | 7.50 | 4.5:1 |
| `fg-2` | `surface-3` | 6.30 | 6.61 | 4.5:1 |
| `fg-3` | `bg` | 4.89 | 5.85 | 4.5:1 |
| `fg-3` | `surface` | 5.33 | 5.41 | 4.5:1 |
| `fg-3` | `surface-2` | 4.71 | 4.97 | 4.5:1 |
| `accent-fg` | `accent` | 7.96 | 5.11 | 4.5:1 |
| `accent-fg` | `accent-hover` | 10.71 | 4.60 | 4.5:1 |
| `accent-soft-fg` | `accent-soft` | 8.61 | 8.35 | 4.5:1 |
| `fg` | `accent-soft` | 14.60 | 13.48 | 4.5:1 |
| `link` | `bg` | 8.13 | 9.63 | 4.5:1 |
| `link` | `surface` | 8.86 | 8.92 | 4.5:1 |
| `link` | `surface-2` | 7.84 | 8.18 | 4.5:1 |
| `danger` | `bg` | 6.86 | 7.18 | 4.5:1 |
| `danger` | `surface` | 7.48 | 6.65 | 4.5:1 |
| `danger` | `surface-2` | 6.62 | 6.10 | 4.5:1 |
| `danger-fg` | `danger` | 7.48 | 7.25 | 4.5:1 |
| `danger-soft-fg` | `danger-soft` | 8.85 | 7.73 | 4.5:1 |
| `warning-soft-fg` | `warning-soft` | 5.24 | 9.21 | 4.5:1 |
| `success-soft-fg` | `success-soft` | 5.70 | 8.97 | 4.5:1 |
| `info-soft-fg` | `info-soft` | 6.20 | 8.84 | 4.5:1 |
| `neutral-soft-fg` | `neutral-soft` | 7.99 | 9.76 | 4.5:1 |
| `fg` | `neutral-soft` | 14.96 | 12.36 | 4.5:1 |
| `danger-soft-fg` | `surface` | 10.64 | 8.58 | 4.5:1 |
| `danger-soft-fg` | `surface-2` | 9.41 | 7.87 | 4.5:1 |
| `warning-soft-fg` | `surface` | 6.10 | 11.99 | 4.5:1 |
| `warning-soft-fg` | `surface-2` | 5.39 | 11.00 | 4.5:1 |
| `success-soft-fg` | `surface` | 6.61 | 11.16 | 4.5:1 |
| `success-soft-fg` | `surface-2` | 5.85 | 10.24 | 4.5:1 |
| `link` | `info-soft` | 7.40 | 7.33 | 4.5:1 |
| `link` | `warning-soft` | 7.62 | 6.85 | 4.5:1 |
| `link` | `danger-soft` | 7.38 | 8.03 | 4.5:1 |
| `link` | `success-soft` | 7.64 | 7.16 | 4.5:1 |
| `ring` | `bg` | 4.16 | 6.21 | 3:1 |
| `ring` | `surface` | 4.54 | 5.74 | 3:1 |
| `ring` | `surface-2` | 4.01 | 5.27 | 3:1 |
| `accent` | `bg` | 7.30 | 3.75 | 3:1 |
| `accent` | `surface` | 7.96 | 3.47 | 3:1 |
| `accent` | `surface-2` | 7.04 | 3.18 | 3:1 |
| `fg-3` | `surface-3` | 4.30 | 4.38 | 3:1 |
| `danger-soft-fg` | `surface-3` | 8.59 | 6.93 | 3:1 |
| `warning-soft-fg` | `surface-3` | 4.93 | 9.69 | 3:1 |
| `success-soft-fg` | `surface-3` | 5.34 | 9.02 | 3:1 |
| `info-soft-fg` | `surface` | 7.43 | 10.76 | 3:1 |

### Colour vision

| Vision | Light: closest pair | ΔE | Dark: closest pair | ΔE |
|---|---|---|---|---|
| Typical | danger text and warning text | 41 | warning text and success text | 49 |
| Protanopia (no red cones) | danger and success text | 13 | warning text and success text | 30 |
| Deuteranopia (no green cones) | danger and warning text | 13 | danger and success text | 13 |
| Tritanopia (no blue cones) | accent and success text | 22 | danger text and warning text | 25 |

## Appendix C · Fog and basalt

| Token | Light | Dark | Use |
|---|---|---|---|
| `--bg` | `#f4f5f5` | `#0e0f10` | page background |
| `--surface` | `#ffffff` | `#17191a` | cards, tables, sidebar, inputs |
| `--surface-2` | `#eff0f1` | `#1f2123` | table headers, hover rows |
| `--surface-3` | `#e4e6e7` | `#282b2e` | pressed, progress track |
| `--border` | `#dfe1e3` | `#2a2d30` | hairlines |
| `--border-strong` | `#c6c9cc` | `#3c4044` | inputs, secondary buttons |
| `--fg` | `#16181a` | `#edeeef` | body text |
| `--fg-2` | `#4d5257` | `#adb2b6` | secondary text |
| `--fg-3` | `#656a70` | `#898f94` | labels, captions |
| `--accent` | `#22272e` | `#d9dde1` | primary button, active tab, switch on |
| `--accent-fg` | `#ffffff` | `#16181a` | text on accent |
| `--accent-hover` | `#3a414b` | `#f2f4f5` | primary button on hover |
| `--accent-soft` | `#e4e9ee` | `#252c34` | active nav item, accent pill, chips |
| `--accent-soft-fg` | `#2a3440` | `#d5dde5` | text on accent-soft |
| `--link` | `#1f5f8b` | `#8cc4ea` | links in a sentence, data links on hover |
| `--ring` | `#2f7fb5` | `#6fb3e0` | focus ring |
| `--danger` | `#a61b26` | `#f47a72` | danger text, solid danger button |
| `--danger-fg` | `#ffffff` | `#1f0605` | text on danger |
| `--danger-soft` | `#fde5e2` | `#3d1512` | danger pill and callout |
| `--danger-soft-fg` | `#7d121b` | `#f99aa0` | text on danger-soft, Many figure |
| `--warning-soft` | `#fbeebb` | `#3a2c05` | warning pill and callout |
| `--warning-soft-fg` | `#8a5700` | `#f7d154` | text on warning-soft, Some figure |
| `--success-soft` | `#dff3e6` | `#17301a` | success pill and callout |
| `--success-soft-fg` | `#136a45` | `#9ade8f` | text on success-soft, None figure |
| `--info-soft` | `#e4eef8` | `#12263a` | info pill and callout |
| `--info-soft-fg` | `#1d4f80` | `#9ccbf0` | text on info-soft |
| `--neutral-soft` | `#ecedee` | `#282b2e` | neutral pill, counts |
| `--neutral-soft-fg` | `#43484d` | `#d3d6d9` | text on neutral-soft |
| `--scrim` | `rgba(22, 24, 26, 0.45)` | `rgba(0, 0, 0, 0.6)` | dialog backdrop, drawer |
| `--mark-sky-1` | `#22272e` | `#353c44` | brand mark: sky, top (§4, the new-direction logo) |
| `--mark-sky-2` | `#4b5560` | `#5c6772` | brand mark: sky, bottom |
| `--mark-sun` | `#f4f1e6` | `#ecebe4` | brand mark: light and window |
| `--mark-ink` | `#16181a` | `#1b1e21` | brand mark: tower and land |
| `--shadow-sm` | `0 1px 2px rgba(22, 24, 26, 0.06)` | `0 1px 2px rgba(0, 0, 0, 0.4)` | cards |
| `--shadow-md` | `0 4px 12px -2px rgba(22, 24, 26, 0.1), 0 1px 3px rgba(22, 24, 26, 0.06)` | `0 4px 12px -2px rgba(0, 0, 0, 0.5), 0 1px 3px rgba(0, 0, 0, 0.4)` | popovers, toasts |
| `--shadow-lg` | `0 20px 40px -12px rgba(22, 24, 26, 0.25)` | `0 20px 40px -12px rgba(0, 0, 0, 0.7)` | dialogs |

### Contrast

| Foreground | Background | Light | Dark | Needs |
|---|---|---|---|---|
| `fg` | `bg` | 16.30 | 16.52 | 4.5:1 |
| `fg` | `surface` | 17.80 | 15.19 | 4.5:1 |
| `fg` | `surface-2` | 15.60 | 13.90 | 4.5:1 |
| `fg` | `surface-3` | 14.22 | 12.25 | 4.5:1 |
| `fg-2` | `bg` | 7.23 | 8.97 | 4.5:1 |
| `fg-2` | `surface` | 7.89 | 8.25 | 4.5:1 |
| `fg-2` | `surface-2` | 6.92 | 7.55 | 4.5:1 |
| `fg-2` | `surface-3` | 6.30 | 6.66 | 4.5:1 |
| `fg-3` | `bg` | 5.00 | 5.87 | 4.5:1 |
| `fg-3` | `surface` | 5.46 | 5.39 | 4.5:1 |
| `fg-3` | `surface-2` | 4.78 | 4.94 | 4.5:1 |
| `accent-fg` | `accent` | 15.02 | 13.04 | 4.5:1 |
| `accent-fg` | `accent-hover` | 10.31 | 16.14 | 4.5:1 |
| `accent-soft-fg` | `accent-soft` | 10.33 | 10.28 | 4.5:1 |
| `fg` | `accent-soft` | 14.57 | 12.14 | 4.5:1 |
| `link` | `bg` | 6.27 | 10.23 | 4.5:1 |
| `link` | `surface` | 6.84 | 9.41 | 4.5:1 |
| `link` | `surface-2` | 6.00 | 8.61 | 4.5:1 |
| `danger` | `bg` | 6.85 | 7.19 | 4.5:1 |
| `danger` | `surface` | 7.48 | 6.61 | 4.5:1 |
| `danger` | `surface-2` | 6.56 | 6.06 | 4.5:1 |
| `danger-fg` | `danger` | 7.48 | 7.25 | 4.5:1 |
| `danger-soft-fg` | `danger-soft` | 8.85 | 7.73 | 4.5:1 |
| `warning-soft-fg` | `warning-soft` | 5.24 | 9.21 | 4.5:1 |
| `success-soft-fg` | `success-soft` | 5.70 | 8.97 | 4.5:1 |
| `info-soft-fg` | `info-soft` | 7.20 | 8.95 | 4.5:1 |
| `neutral-soft-fg` | `neutral-soft` | 7.88 | 9.75 | 4.5:1 |
| `fg` | `neutral-soft` | 15.19 | 12.25 | 4.5:1 |
| `danger-soft-fg` | `surface` | 10.64 | 8.53 | 4.5:1 |
| `danger-soft-fg` | `surface-2` | 9.32 | 7.81 | 4.5:1 |
| `warning-soft-fg` | `surface` | 6.10 | 11.93 | 4.5:1 |
| `warning-soft-fg` | `surface-2` | 5.34 | 10.92 | 4.5:1 |
| `success-soft-fg` | `surface` | 6.61 | 11.10 | 4.5:1 |
| `success-soft-fg` | `surface-2` | 5.80 | 10.17 | 4.5:1 |
| `link` | `info-soft` | 5.83 | 8.21 | 4.5:1 |
| `link` | `warning-soft` | 5.88 | 7.26 | 4.5:1 |
| `link` | `danger-soft` | 5.70 | 8.52 | 4.5:1 |
| `link` | `success-soft` | 5.90 | 7.60 | 4.5:1 |
| `ring` | `bg` | 3.99 | 8.41 | 3:1 |
| `ring` | `surface` | 4.35 | 7.73 | 3:1 |
| `ring` | `surface-2` | 3.82 | 7.08 | 3:1 |
| `accent` | `bg` | 13.76 | 14.05 | 3:1 |
| `accent` | `surface` | 15.02 | 12.92 | 3:1 |
| `accent` | `surface-2` | 13.17 | 11.83 | 3:1 |
| `fg-3` | `surface-3` | 4.36 | 4.35 | 3:1 |
| `danger-soft-fg` | `surface-3` | 8.49 | 6.89 | 3:1 |
| `warning-soft-fg` | `surface-3` | 4.87 | 9.63 | 3:1 |
| `success-soft-fg` | `surface-3` | 5.28 | 8.96 | 3:1 |
| `info-soft-fg` | `surface` | 8.46 | 10.26 | 3:1 |

### Colour vision

| Vision | Light: closest pair | ΔE | Dark: closest pair | ΔE |
|---|---|---|---|---|
| Typical | danger text and warning text | 41 | accent and danger text | 42 |
| Protanopia (no red cones) | danger and success text | 13 | accent and danger text | 20 |
| Deuteranopia (no green cones) | danger and warning text | 13 | danger and success text | 13 |
| Tritanopia (no blue cones) | danger text and warning text | 27 | accent and success text | 23 |
