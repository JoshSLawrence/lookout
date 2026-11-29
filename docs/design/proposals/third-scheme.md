# The sundown scheme, with a dark theme of its own (#335)

**Status: decided by the owner (2026-11-28). The light theme is as approved, with the adjusted values (§1). The dark theme is A · Blue mountains (§3), with a pale primary and dark text (D2). The picker's line is "Warm stone and a low sun." The other three dark directions are kept below as the comparison the choice was made from, and aren't built.**

Sundown is the colour scheme Lookout had before #322, as a scheme to choose beside Tidewater, Evergreen and Dusk: warm stone neutrals and a low-sun orange. Tidewater stays the default.

Two things have moved out of this proposal since it was first written:

- **Dusk** is now a scheme of its own, with a light and a dark theme: [`dusk-scheme.md`](dusk-scheme.md).
- **The logo** is one drawing for every scheme: [`one-logo.md`](one-logo.md). Sundown gives it colours, and no longer has a drawing of its own.

**Mockup:** [`third-scheme/index.html`](third-scheme/index.html). Open it in a browser: no server, no network.

- **The four dark directions beside Tidewater, Evergreen and Dusk:** ![The four dark directions](third-scheme/compare.png)
- Each direction in full: [A · Blue mountains](third-scheme/mountains.png), [B · Plum sky](third-scheme/plum.png), [C · Thin ember](third-scheme/ember.png), [D · Gold hour](third-scheme/gold.png).
- **The scheme, light and dark:** ![Sundown, light and dark](third-scheme/scheme.png)
- [The picker](third-scheme/picker.png), with four schemes.

## Decisions for the owner

| # | Decision | Recommendation | Decided (the owner, 2026-11-28) |
|---|---|---|---|
| D1 | Which dark direction (§2, §3) | **A · Blue mountains** | **A · Blue mountains**: twilight-blue surfaces and an apricot primary with dark text |
| D2 | In A, B and D the dark primary is a pale fill with dark text. Tidewater, Evergreen and Dusk use a deep fill with white text (§2.2) | Accept it for this scheme: it's how the dark theme carries its soft warmth | **Accepted** for this scheme |
| D3 | The scheme's line in the picker | "Warm stone and a low sun." | **"Warm stone and a low sun."** |

The picker offers four schemes, in this order: Tidewater (the default), Evergreen, Dusk, Sundown. Sundown gets the one ridge mark in its own colours (§5) and its own favicon.

## 1. Light, as approved

The original light values pass all 49 pairs of `contrast.test.ts` as they are. Five change, to keep the orange apart from red and amber for colour-blind readers, which `direction.md` §2.5 asks of a new scheme. Every other light value is the original's, the orange included. No dark direction below changes the light theme.

| Token | Original | Adjusted | Why |
|---|---|---|---|
| `--danger` | `#b91c1c` | `#b01636` | A cooler red, further from the orange. White on it 7.0:1; on `surface` 7.0, `bg` 6.4, `surface-2` 6.2 |
| `--danger-soft` | `#fdecec` | `#fde5e2` | The fill for it. Tidewater's and Evergreen's value |
| `--danger-soft-fg` | `#991b1b` | `#7d121b` | Darker, so it's apart from the orange link. 8.9:1 on its fill. Tidewater's and Evergreen's value |
| `--warning-soft` | `#fdf3dc` | `#fbeebb` | Yellower. The original is nearly the accent's own pale fill, `#fdeee3`. Tidewater's and Evergreen's value |
| `--warning-soft-fg` | `#8a4b06` | `#6a4200` | Darker, so it's apart from the orange by lightness. 7.6:1 on its fill, 8.8 on `surface` |
| `--mark-edge` | none | `rgba(59,26,53,.12)` | The token didn't exist then. The logo's ink at 12% |

Colour-blind readers, by the check of `proposals/palette.md` §5: a colour-vision simulation (Machado, 2009, full strength), and the difference between two colours as ΔE (CIE76). About 2 is the least an eye can see; above 10 is plainly different. Each cell is protanopia / deuteranopia.

| Pair | Original | Adjusted |
|---|---|---|
| Accent and danger | 19 / 11 | 37 / 27 |
| Accent and amber text | 5 / 13 | 12 / 23 |
| Link and danger | 15 / 6 | 34 / 23 |
| Link and amber text | 1 / 8 | 8 / 18 |
| Danger and amber text | 15 / 4 | 28 / 14 |
| Danger and success | 9 / 30 | 19 / 13 |
| Danger pill text and success | 14 / 20 | 23 / 12 |

Every pair is 12 or more but one: a link and amber text in protanopia, 8, up from 1. A link is underlined and amber text never is, and a status has its dot or icon and its word.

## 2. Dark: a new direction

The dark theme keeps the scheme recognisable, a sunset, and gives it a character of its own: coloured twilight surfaces with a soft apricot.

### 2.1 What every direction keeps to

- **Every surface is a colour of the evening sky:** twilight blue, plum, or teal-blue.
- **The warmth is soft:** apricot, cream or gold, as a pale fill or as text. The strongest warm colour is the focus ring, and the horizon in the logo.
- **All 49 pairs of `contrast.test.ts` pass,** measured for each direction with the test's own pairs and formula.
- **Red stays apart from the primary,** for colour-blind readers too (§3).
- **Edges are clearer than the other schemes':** a card's border is 1.37 to 1.52:1 on the card (Tidewater 1.30), and an input's or a secondary button's is 1.93 to 2.19:1 (Tidewater 1.78). Coloured surfaces need it.
- **The logo is the one drawing,** in the direction's own dark colours: its sky runs from the surfaces' colour down to apricot at the horizon.

### 2.2 A pale primary (D2)

In A, B and D the primary button is a pale fill with dark text: apricot, cream or gold. `direction.md` §2.1 notes that the other schemes' dark primary is a deep fill with white text, so a column of Claim buttons sits quietly in a table. This direction's character is a soft warmth on coloured twilight surfaces, and a pale, soft fill carries it; a column of them is lighter than the other schemes' but not loud, as the mockup's table shows. C is the direction that keeps a deep fill.

Dark text on these fills is 9.9:1 (A), 13.4:1 (B) and 11.7:1 (D).

## 3. The four directions

ΔE is as in §1. "Primary and danger" is normal vision / protanopia / deuteranopia. "Closest pair" is the lowest of every pair among the primary, links, danger, danger pill text, amber text and success, in protanopia and deuteranopia.

| | A · Blue mountains | B · Plum sky | C · Thin ember | D · Gold hour |
|---|---|---|---|---|
| Surfaces | Twilight blue | Deep plum | Twilight blue, as A | Deep teal-blue |
| Primary | Apricot `#f0b790`, dark text | Cream `#f1e3c6`, dark text | Blue `#4876b4`, white text | Soft gold `#ecd391`, dark text |
| Links, active nav | Apricot `#f6c3a0` | Apricot `#f5c69a` | Apricot `#f6c3a0` | Gold `#f0d99a` |
| Focus ring | Orange `#f29a5c` | Orange `#f0a868` | Orange `#f28c4a` | Gold `#f0c060` |
| Primary and danger | 45 / 32 / 19 | 60 / 36 / 23 | 70 / 35 / 59 | 64 / 46 / 28 |
| Closest pair | Link and danger pill text, 19 | Primary and danger pill text, 19 | Link and danger pill text, 19 | Primary and amber text, 13 |
| Lowest text pair | `danger` on `surface-2`, 5.3:1 | `fg-3` on `surface-2`, 5.6:1 | `accent-fg` on `accent-hover`, 4.6:1 | `danger` on `surface-2`, 5.2:1 |
| Beside the other schemes | Plainly different from all three | Different, but it's a second purple beside Dusk | Its blue button is the nearest to Tidewater's and Dusk's | Plainly different from all three |

**A · Blue mountains.** A sunset over blue mountains. The surfaces are a deep twilight blue. The light theme's orange is lifted to apricot, for the primary button and for links, so the two themes share one colour at two strengths. The logo's sky runs from that blue to apricot.

**B · Plum sky.** The sky's other colour. Deep plum surfaces, which is the colour of the logo's tower in the light theme. A cream primary, with apricot kept for links and the active nav item.

**C · Thin ember.** Orange only as thin lines. A's surfaces, with a quiet blue primary in white text, and apricot only for links, their underlines and the active nav item, with an orange focus ring. It keeps the other schemes' deep fill. It's also the one that reads least as Sundown: with its buttons blue, only the links say so.

**D · Gold hour.** Deep teal-blue surfaces, a soft gold primary and gold links. Amber moves toward ember (`#f5a36a`) so it stays apart from the gold; they're its closest pair, 13.

In A, B and C, apricot links and amber text are close in tritanopia, which is rare: 8 or 9. A link is underlined and amber text isn't.

## 4. Recommendation, and the owner's choice: A · Blue mountains

- **It's still plainly Sundown.** Apricot is the light theme's orange at a lower strength, so the primary and the links carry over, and the picture is the one the scheme is named for: a low sun over blue ridges.
- **It has a character of its own:** coloured twilight surfaces with a soft apricot.
- **The four schemes' dark themes are four different places:** Tidewater's grey-green, Evergreen's green, Dusk's indigo, and this blue with a warm primary. B would put a second purple beside Dusk.
- **Red stays apart from the primary:** 45, and 19 or more for colour-blind readers. It's the lowest of the four, as apricot and a rose red are both warm and both pale, but it's well above the 10 that's plainly different, and the two never share a place: a dialog has one or the other.

What it costs: the pale primary (D2).

**B · Plum sky** was the next choice: its primary is cream, and red is further from it.

## 5. The logo's colours

The one drawing ([`one-logo.md`](one-logo.md)), in Sundown's `--mark-*` values:

- **Light:** the original's colours. Sky `#ea580c` to `#f59e0b`, sun `#fcd34d`, ink `#3b1a35`, edge `rgba(59,26,53,.12)`.
- **Dark:** A's (§7): sky `#2c3f7d` to `#f0a47c`, sun `#fde0a6`, ink `#0d1430`.

`web/public/favicon-sundown.svg` is the drawing with the light values, with the edge only under `prefers-color-scheme: dark`, as each scheme's favicon is.

## 6. What the build touches

The steps of `direction.md` §2.5, "To add a scheme". No component changes. It's built after [`one-logo.md`](one-logo.md), so Sundown needs no drawing, only colours.

1. `direction.md` §2.5: a **Sundown** heading with the table of §7, and a line under it: that its dark theme has coloured surfaces and a pale primary with dark text. §2.1's note on dark primaries gets "except Sundown's".
2. `web/src/palettes/sundown.css`, with the three blocks, imported at the top of `index.css`.
3. `web/src/palettes.ts`: `{ id: "sundown", name: "Sundown", description: "Warm stone and a low sun.", favicon: "/favicon-sundown.svg" }`.
4. `web/public/favicon-sundown.svg`, and `data-palette-sundown="/favicon-sundown.svg"` on `index.html`'s SVG favicon `<link>`. The pre-paint script and its hash don't change.
5. `tokens.test.ts`, `contrast.test.ts` and `marks.test.tsx` pick the scheme up from `palettes.ts`.
6. The picker and `PaletteToggle` get its row and segment with no code change: both read `palettes.ts`. With four schemes, check the picker at phone width, and that `PaletteToggle`'s four segments fit the gallery's header.
7. `mise run test:e2e:update-snapshots`: the component gallery's two new screenshots, light and dark. Look at the gallery in dark closely: it's the first scheme whose primary has dark text in dark.

Unchanged: emails, the app icons, the PNG favicon and the manifest's `theme_color` stay Tidewater's, as for every scheme. The shadows are shared.

## 7. The scheme's values

For `direction.md` §2.5 and `sundown.css`. Light is as approved; **bold** light values are the adjusted ones. Dark is direction A. The other directions' full sets are below it.

| Token | Light | Dark (A · Blue mountains) |
|---|---|---|
| `--bg` | `#f7f5f2` | `#0e1730` |
| `--surface` | `#ffffff` | `#151f3d` |
| `--surface-2` | `#f4f2ee` | `#1c284b` |
| `--surface-3` | `#ebe8e3` | `#26345c` |
| `--border` | `#e4e1dc` | `#2d3b66` |
| `--border-strong` | `#cfcac3` | `#43527f` |
| `--fg` | `#1c1917` | `#eef0f8` |
| `--fg-2` | `#5c554e` | `#b7bed6` |
| `--fg-3` | `#6f685f` | `#96a0bf` |
| `--accent` | `#c2410c` | `#f0b790` |
| `--accent-fg` | `#ffffff` | `#2a1408` |
| `--accent-hover` | `#9a3412` | `#f6c9a8` |
| `--accent-soft` | `#fdeee3` | `#3a2a36` |
| `--accent-soft-fg` | `#9a3412` | `#f6c3a0` |
| `--link` | `#b43b0a` | `#f6c3a0` |
| `--ring` | `#ea580c` | `#f29a5c` |
| `--danger` | **`#b01636`** | `#f7718f` |
| `--danger-fg` | `#ffffff` | `#22060b` |
| `--danger-soft` | **`#fde5e2`** | `#451430` |
| `--danger-soft-fg` | **`#7d121b`** | `#fb86a0` |
| `--warning-soft` | **`#fbeebb`** | `#3b300f` |
| `--warning-soft-fg` | **`#6a4200`** | `#f0d75e` |
| `--success-soft` | `#e6f6ea` | `#0d3336` |
| `--success-soft-fg` | `#166534` | `#86d5df` |
| `--info-soft` | `#e8f0fe` | `#2a2a66` |
| `--info-soft-fg` | `#1e40af` | `#c0b9fb` |
| `--neutral-soft` | `#efede9` | `#26345c` |
| `--neutral-soft-fg` | `#4a443e` | `#d6dbec` |
| `--mark-sky-1` | `#ea580c` | `#2c3f7d` |
| `--mark-sky-2` | `#f59e0b` | `#f0a47c` |
| `--mark-sun` | `#fcd34d` | `#fde0a6` |
| `--mark-ink` | `#3b1a35` | `#0d1430` |
| `--mark-edge` | **`rgba(59,26,53,.12)`** | `rgba(238,240,248,.2)` |
| `--scrim` | `rgba(28,25,23,.45)` | `rgba(0,0,0,.6)` |

### The other directions' dark values

Each set passes all 49 pairs. `--scrim` is `rgba(0,0,0,.6)` in all three.

| Token | B · Plum sky | C · Thin ember | D · Gold hour |
|---|---|---|---|
| `--bg` | `#1a0f1e` | `#0e1730` | `#0a1a26` |
| `--surface` | `#24162a` | `#151f3d` | `#102433` |
| `--surface-2` | `#2e1d35` | `#1c284b` | `#172e3f` |
| `--surface-3` | `#3a2743` | `#26345c` | `#213b4e` |
| `--border` | `#402c49` | `#2d3b66` | `#274257` |
| `--border-strong` | `#584164` | `#43527f` | `#3b5a72` |
| `--fg` | `#f6eef4` | `#eef0f8` | `#ecf2f6` |
| `--fg-2` | `#c9b8c9` | `#b7bed6` | `#b0c0cc` |
| `--fg-3` | `#a895ab` | `#96a0bf` | `#8fa3b2` |
| `--accent` | `#f1e3c6` | `#4876b4` | `#ecd391` |
| `--accent-fg` | `#2a1622` | `#ffffff` | `#241a05` |
| `--accent-hover` | `#f8eedb` | `#4977b6` | `#f4e0ad` |
| `--accent-soft` | `#472a35` | `#3a2a34` | `#33301f` |
| `--accent-soft-fg` | `#f5c69a` | `#f6c3a0` | `#f0d99a` |
| `--link` | `#f5c69a` | `#f6c3a0` | `#f0d99a` |
| `--ring` | `#f0a868` | `#f28c4a` | `#f0c060` |
| `--danger` | `#f7718f` | `#f7718f` | `#f7718f` |
| `--danger-fg` | `#22060b` | `#22060b` | `#22060b` |
| `--danger-soft` | `#4d1430` | `#451430` | `#451430` |
| `--danger-soft-fg` | `#fb86a0` | `#fb86a0` | `#fb8f9d` |
| `--warning-soft` | `#3f300f` | `#3b300f` | `#40240f` |
| `--warning-soft-fg` | `#f0d75e` | `#f0d75e` | `#f5a36a` |
| `--success-soft` | `#123834` | `#0d3336` | `#0d3a34` |
| `--success-soft-fg` | `#86d5df` | `#86d5df` | `#7fdcc4` |
| `--info-soft` | `#2c2a68` | `#12304a` | `#2a2a66` |
| `--info-soft-fg` | `#c0b9fb` | `#8ad0f2` | `#c0b9fb` |
| `--neutral-soft` | `#3a2743` | `#26345c` | `#213b4e` |
| `--neutral-soft-fg` | `#e2d6e2` | `#d6dbec` | `#d3dee6` |
| `--mark-sky-1` | `#4a2a66` | `#2c3f7d` | `#17506b` |
| `--mark-sky-2` | `#f09a78` | `#f0a47c` | `#f2b77a` |
| `--mark-sun` | `#fde0a6` | `#fde0a6` | `#fde6ac` |
| `--mark-ink` | `#1a0d1f` | `#0d1430` | `#081722` |
| `--mark-edge` | `rgba(246,238,244,.2)` | `rgba(238,240,248,.2)` | `rgba(236,242,246,.2)` |

## 8. Size

**S to M**, one pull request: a scheme file, a favicon, a few small edits and two screenshots.
