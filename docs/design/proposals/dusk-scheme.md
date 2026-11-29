# Dusk, a colour scheme of its own

**Status: decided by the owner (2026-11-28): light and dark as drawn, with the ember focus ring, and the picker's line "Violet and indigo, after the sun has gone."**

Dusk becomes a third colour scheme, beside Tidewater and Evergreen, with a light and a dark theme: the sky after the sun has gone. Violet and indigo, with one warm note, an ember focus ring. Tidewater stays the default.

Its dark theme is the one the owner chose from the dark directions first drawn for the sundown scheme, unchanged. Its light theme is new here.

**Mockup:** [`dusk-scheme/index.html`](dusk-scheme/index.html). Open it in a browser: no server, no network.

- **Light and dark:** ![Dusk, light and dark](dusk-scheme/both.png)
- **Beside Tidewater and Evergreen, light above and dark below:** ![Dusk beside Tidewater and Evergreen](dusk-scheme/compare.png)
- [The picker and the logo](dusk-scheme/picker.png).

## Decisions for the owner

| # | Decision | Recommendation | Decided (the owner, 2026-11-28) |
|---|---|---|---|
| D1 | The light theme, as shown | Take it | **Taken**, and the dark theme as drawn |
| D2 | The focus ring is ember in both themes, not a lighter violet (§2) | Ember. It's the scheme's one warm note, and it's what ties the two themes to a sunset | **Ember** |
| D3 | The scheme's line in the picker | "Violet and indigo, after the sun has gone." | **"Violet and indigo, after the sun has gone."** |

The picker offers four schemes, in this order: Tidewater (the default), Evergreen, Dusk, Sundown. Dusk gets the one ridge mark in its own colours (§4) and its own favicon.

## 1. Where the light theme comes from

The starting point is option B, "Blue hour", of the earlier palette proposal ([`palette.md`](palette.md), Appendix B): slate-blue neutrals and an indigo accent, `#4340b5`. Dusk light keeps its structure and moves it to match Dusk dark:

| | Blue hour, light | Dusk, light | Why |
|---|---|---|---|
| Accent | Indigo `#4340b5` | Violet `#5948b2` | Dusk dark's primary is violet, `#7162bf`. The light one is the same hue, deeper, so white text is 7.0:1 |
| Neutrals | Slate blue | Lavender-tinted: `#f5f4fa` page, `#efedf7` and `#e4e1f0` above it | Dusk dark's surfaces are indigo. The light ones carry the same tint, faintly |
| Focus ring | A lighter indigo | Ember `#c8652e` | As in Dusk dark, `#f0a680` |
| Red | `#a61b26` | Rose red `#b01636` | Dusk dark's red is a rose red, `#f7758a` |
| Info | Sea teal | The same sea teal, `#0a5c7a` | Dusk dark's info is a sky blue, so it's apart from the violet in both themes |
| Amber, green | Shared | The same | Unchanged |

## 2. What makes the two themes one scheme

- **One accent hue.** Violet in both: a deep fill with white text for the primary button, the active tab's bar and the switch. Links and the active nav item are the same violet in light (`#4a3aa0`) and its pale form in dark (`#cfc2ff`).
- **One tint in the neutrals.** Lavender in light, indigo in dark.
- **One warm note: the focus ring.** Ember in both themes. Nothing else in the interface is warm. On light it's 3.9:1 on a card, 3.6:1 on the page and 3.4:1 on a table's header; it needs 3:1.
- **The same status colours:** a rose red, amber, green, and blue for info.
- **The logo.** The one drawing, with a violet sky that turns rose at the horizon, under a pale sun: lighter in light, deeper in dark.

## 3. Checks

**Contrast.** All 49 pairs of `contrast.test.ts` pass in both themes, measured with the test's own pairs and formula.

- Light: the lowest text pair is `fg-3` on `surface-2`, 5.0:1. White on the primary is 7.0:1, and 9.6:1 hovered.
- Dark: the lowest is `accent-fg` on `accent-hover`, 4.6:1. White on the primary is 5.0:1.
- Edges: a card's border is 1.35:1 on the card in light and 1.42:1 in dark (Tidewater 1.30 and 1.30). An input's or a secondary button's is 1.73:1 and 1.94:1 (Tidewater 1.64 and 1.78).

**Colour-blind readers.** By the check of `palette.md` §5: a colour-vision simulation (Machado, 2009, full strength), and the difference between two colours as ΔE (CIE76). About 2 is the least an eye can see; above 10 is plainly different. Each cell is normal vision / protanopia / deuteranopia.

| Pair | Light | Dark |
|---|---|---|
| Primary and danger | 82 / 66 / 86 | 67 / 52 / 70 |
| Link and danger | 81 / 64 / 85 | 56 / 38 / 48 |
| Primary and amber text | 106 / 101 / 105 | 115 / 114 / 113 |
| Danger and amber text | 51 / 37 / 19 | 71 / 63 / 43 |
| Danger and success | 94 / 15 / 20 | 92 / 43 / 17 |
| Closest pair of all | Danger pill text and success, 14 | Danger and success, 17 |

Violet is far from red, amber and green in every kind of colour vision, so the primary and danger can't be confused.

**Apart from Tidewater and Evergreen.** The primary's difference from theirs, normal vision / protanopia / deuteranopia:

| | Light | Dark |
|---|---|---|
| Dusk and Tidewater | 56 / 35 / 30 | 46 / 25 / 18 |
| Dusk and Evergreen | 91 / 68 / 62 | 78 / 56 / 49 |

Its neutrals are lavender and indigo where Tidewater's and Evergreen's are grey-green, its links are violet, and its focus ring is ember. The comparison screenshot shows the three side by side.

## 4. The logo's colours

The one drawing ([`one-logo.md`](one-logo.md)), in Dusk's `--mark-*` values:

| | Light | Dark |
|---|---|---|
| Sky, top to bottom | `#5546a6` to `#f0a7b4` | `#2d2670` to `#c7667f` |
| Sun and window band | `#fde3b6` | `#f7cf95` |
| Tower and ridges | `#1a1436` | `#100d24` |
| Edge | `rgba(26,20,54,.12)` | `rgba(238,236,247,.2)` |

`web/public/favicon-dusk.svg` is the drawing with the light values, with the edge only under `prefers-color-scheme: dark`, as each scheme's favicon is.

## 5. The scheme's values

For `direction.md` §2.5, under a **Dusk** heading, and `web/src/palettes/dusk.css`.

| Token | Light | Dark |
|---|---|---|
| `--bg` | `#f5f4fa` | `#0d0c17` |
| `--surface` | `#ffffff` | `#161526` |
| `--surface-2` | `#efedf7` | `#1e1c33` |
| `--surface-3` | `#e4e1f0` | `#292644` |
| `--border` | `#dfdcec` | `#322f52` |
| `--border-strong` | `#c6c2d9` | `#474368` |
| `--fg` | `#1a1630` | `#eeecf7` |
| `--fg-2` | `#4e4969` | `#b5b1ca` |
| `--fg-3` | `#676184` | `#928dac` |
| `--accent` | `#5948b2` | `#7162bf` |
| `--accent-fg` | `#ffffff` | `#ffffff` |
| `--accent-hover` | `#46388a` | `#7868c4` |
| `--accent-soft` | `#ebe8fa` | `#2a2156` |
| `--accent-soft-fg` | `#4a3aa0` | `#cfc2ff` |
| `--link` | `#4a3aa0` | `#cfc2ff` |
| `--ring` | `#c8652e` | `#f0a680` |
| `--danger` | `#b01636` | `#f7758a` |
| `--danger-fg` | `#ffffff` | `#22060b` |
| `--danger-soft` | `#fde5e8` | `#40131f` |
| `--danger-soft-fg` | `#7d1226` | `#fda5b2` |
| `--warning-soft` | `#fbeebb` | `#3a2c0a` |
| `--warning-soft-fg` | `#8a5700` | `#f5d062` |
| `--success-soft` | `#dff3e6` | `#17301a` |
| `--success-soft-fg` | `#136a45` | `#9ade8f` |
| `--info-soft` | `#d9eef7` | `#0d2c3d` |
| `--info-soft-fg` | `#0a5c7a` | `#8ad0f2` |
| `--neutral-soft` | `#eae8f3` | `#292644` |
| `--neutral-soft-fg` | `#433e5c` | `#d6d2e6` |
| `--mark-sky-1` | `#5546a6` | `#2d2670` |
| `--mark-sky-2` | `#f0a7b4` | `#c7667f` |
| `--mark-sun` | `#fde3b6` | `#f7cf95` |
| `--mark-ink` | `#1a1436` | `#100d24` |
| `--mark-edge` | `rgba(26,20,54,.12)` | `rgba(238,236,247,.2)` |
| `--scrim` | `rgba(26,22,48,.45)` | `rgba(0,0,0,.6)` |

For `direction.md`, under the heading: "The sky after the sun has gone: lavender-tinted neutrals in light and indigo in dark, a violet accent, and an ember focus ring, its one warm colour. Info is a sea teal in light and a sky blue in dark, so it's apart from the violet. Its lowest text pair is `accent-fg` on `accent-hover` in dark, 4.59:1."

## 6. What the build touches

The steps of `direction.md` §2.5, "To add a scheme". No component changes. It's built after [`one-logo.md`](one-logo.md), so Dusk needs no drawing, only colours.

1. `direction.md` §2.5: the **Dusk** heading, its line and the table of §5; "Tidewater is the default; Evergreen is the other" becomes "Evergreen, Dusk and Sundown are the others".
2. `web/src/palettes/dusk.css`, with the three blocks, imported at the top of `index.css`.
3. `web/src/palettes.ts`: `{ id: "dusk", name: "Dusk", description: "Violet and indigo, after the sun has gone.", favicon: "/favicon-dusk.svg" }`, third.
4. `web/public/favicon-dusk.svg`, and `data-palette-dusk="/favicon-dusk.svg"` on `index.html`'s SVG favicon `<link>`. The pre-paint script and its hash don't change.
5. `tokens.test.ts`, `contrast.test.ts` and `marks.test.tsx` pick the scheme up from `palettes.ts`.
6. The picker gets a third row and `PaletteToggle` a third segment with no code change: both read `palettes.ts`. Check the picker's rows at phone width.
7. `mise run test:e2e:update-snapshots`: the component gallery's two new screenshots, light and dark.

Unchanged: emails, the app icons, the PNG favicon and the manifest's `theme_color` stay Tidewater's, as for every scheme. The shadows are shared.

## 7. Size

**S**, one pull request: a scheme file, a favicon, three small edits and two screenshots.
