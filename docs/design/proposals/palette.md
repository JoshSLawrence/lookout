# A refreshed colour scheme and logo

**Status: accepted, then changed on 2026-11-28 to A · Tidewater, with its "tower in the firs" logo drawn the same at every size, superseding the Evergreen choice below. Tidewater takes every token in Appendix A and the recommendations for A: the dark primary button is a deep fill with white text (2), the info tone is violet-blue (4), red, amber and green are the shared set (5), `--border-strong` keeps its weight (6), and the email's fallback tile follows `--mark-sky-1` (7). Previously: accepted, with D · Evergreen and D's own recolour logo, "Morning in the firs", rather than the ridge-behind-ridge logo §2 recommends. Every other decision in §3 took the recommendation: the dark primary button is a deep fill with white text (2), success is lake teal (3g), the info tone is violet-blue (4), red, amber and green are the shared set (5), `--border-strong` keeps its weight (6), and the email's fallback tile follows `--mark-sky-1` (7). It ships as one pull request, with §6's three slices as separate commits (8). Appendix D's `--mark-*` rows are the ridge logo's; the built mark takes the recolour's values from §4.** The logo decision is superseded on 2026-11-28 by [`one-logo.md`](one-logo.md): one ridge mark in every scheme.

An intentional refresh of Lookout's colours and logo, in light and dark. The name and the lookout-tower identity stay. Only token *values* change: every token keeps its name, so no component changes apart from the mark's shapes, if a redrawn logo is chosen.

**Mockup:** [`palette/index.html`](palette/index.html). Open it in a browser and pick a colour option and a logo. It shows the same screen in light and dark, with no scripts and no network. Its Logo card shows both logos for the option at 72, 32, 26 (the header) and 16 px.

## 1. The six options

| Option | Accent (light / dark) | Surface | Page background | Text |
|---|---|---|---|---|
| A · Tidewater | `#0e5f7d` / `#19779b` | `#ffffff` / `#141c1a` | `#f3f5f4` / `#0c1211` | `#14201d` / `#e9efed` |
| B · Blue hour | `#4340b5` / `#645dd9` | `#ffffff` / `#151821` | `#f4f5f8` / `#0d0f15` | `#171a24` / `#eceef4` |
| C · Fog and basalt | `#22272e` / `#d9dde1` | `#ffffff` / `#17191a` | `#f4f5f5` / `#0e0f10` | `#16181a` / `#edeeef` |
| D · Evergreen | `#186a4f` / `#267a66` | `#ffffff` / `#131b16` | `#f2f5f3` / `#0b120e` | `#13201a` / `#e8efea` |
| E · Moss and cedar | `#3d5212` / `#597535` | `#ffffff` / `#191b15` | `#f5f4f0` / `#10110d` | `#1c1f17` / `#eeeee6` |
| F · Fern on wet rock | `#163d2b` / `#347956` | `#ffffff` / `#161918` | `#f3f4f3` / `#0d0f0e` | `#151a17` / `#ecefed` |

- **A · Tidewater.** Pacific Northwest forest and sea. Fog-grey neutrals with a faint spruce tint, near-black evergreen in dark, and a cold-sea blue-teal accent. Green stays free for "all good", and the info tone moves to a violet-blue so it's apart from the accent.
- **B · Blue hour.** The sky from the tower just after sunset. Slate-blue neutrals and an indigo accent. The info tone moves to a sea teal, so it's apart from the accent.
- **C · Fog and basalt.** Weather round the tower. Neutral greys and an ink-coloured primary button, near-white in dark. Colour is kept for status, links and the mark.

Three more lean into the forest's green, with fog and wet rock as the neutrals. Each solves the same problem a different way: when the brand is green, "Active" and "Synced" must not look like the brand (§4b).

- **D · Evergreen.** Fir and fog. Green-tinted fog neutrals and a fir-green accent, leaning a little blue. Success moves to lake teal, so green is the brand's alone.
- **E · Moss and cedar.** Moss on wet rock. Warm rock-grey neutrals and a moss-green accent, leaning yellow. Success becomes a blue-leaning spruce green: two greens, kept apart by hue.
- **F · Fern on wet rock.** Cool rock greys and a forest-ink primary button, almost black. Success stays a true green, told apart by lightness, the dot and the label.

All six share one red and amber, and A, B, C and F one green, tuned to stay apart from each other for colour-blind readers (§5).

In every option but C, the dark theme's primary button is a deep fill with white text, not a bright fill with dark text: a deep forest green in D, E and F. A row of `Claim` buttons then sits quietly in the table. C can't do that: an ink button on a dark page has to be light.

## 2. Recommendation: D · Evergreen, with the ridge-behind-ridge logo

**Yes, a green option beats A, if green is to carry the identity.** D is the one.

- It's the forest. Fir green is in the buttons, the active page and the links, and the fog is in every surface. A says sea first; D says trees first.
- It solves status-green cleanly. Success is lake teal, so nothing green on the page is a status, and nothing teal is an action. "Active" still has its dot and its word.
- Its dark theme is the calmest of the green three: a deep fir fill with white text, and a column of `Claim` buttons that doesn't glow.
- The logo: "ridge behind ridge", in Evergreen's colours (§4). Fir ridges fade into fog, with the tower on the nearest one.

Where A is still ahead: colour-blind readers. Any dark green sits nearer to dark red than a blue does. In D the brand and the danger red are 12 apart at the closest (protanopia), where A has 27 (§4b). 12 is plainly different, and a button is never mistaken for a status, but A has more room.

The others:

- **F** is the runner-up: pick it if success must stay a true green. Its light primary button is nearly black, so green carries less of the identity, and that ink sits 6 from the dark red in protanopia.
- **E** I'd rule out. Moss green and the dark red are 3 apart in deuteranopia, the most common kind, and moss buttons read as olive, which is drab on a long page.
- **A** is the pick if the sea matters as much as the forest, or if colour-blind separation outweighs the green.
- **B** is safe but looks like many admin tools. **C** is the quietest, but its dark primary button is the brightest thing on the page.

## 3. Decisions for the owner

| # | Decision | Recommendation | The other choice |
|---|---|---|---|
| 1 | Which palette | D · Evergreen | A · Tidewater if the sea matters as much as the forest; F · Fern on wet rock if success must stay green; or B, C, E |
| 2 | The dark theme's primary button (all but C) | A deep fill with white text, as in the mockup | A bright fill with dark text: `--accent` `#5fc3a3` with `--accent-fg` `#04130d` in D |
| 3a | The logo, if palette A | New direction: tower in the firs | Recolour: dusk over the water |
| 3b | The logo, if palette B | New direction: night watch | Recolour: the last light |
| 3c | The logo, if palette C | New direction: above the fog | Recolour: the tower in fog |
| 3d | The logo, if palette D | Ridge behind ridge, in Evergreen's colours | Tower in fog, in Evergreen's colours; or D's own two: above the canopy, or morning in the firs |
| 3e | The logo, if palette E | New direction: the cab | Recolour: cedar tower on moss |
| 3f | The logo, if palette F | Recolour: forest ink in fog | New direction: ridge behind ridge |
| 3g | Success, if palette D | Lake teal, so green is the brand's alone | A true green, told apart by the dot and the label, as F does |
| 4 | The info tone in A and D | Violet-blue, apart from the accent and from D's teal success | A plain blue, closer to them |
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
| D | Recolour: morning in the firs | Today's tower, a pale sun, fir green fading to fog | Low: the shapes are today's. A green square tile is common, so the tower has to carry it |
| D | New direction: above the canopy | The cab stands clear of a line of fir tops: the watch is over the forest | At 16 px the fir tops become a rough edge. It still reads as a tower on trees, but it wants a simpler 16 px drawing |
| D | **Ridge behind ridge** (F's new direction, in Evergreen's colours) | The view from the tower: fir ridges fading into fog, the tower on the nearest one. A watch over the land | Layered ridges are a common outdoor-brand look. The tower is the smaller part of the mark, so the ridges do much of the work |
| D | Tower in fog (F's recolour, in Evergreen's colours) | Today's tower in fir ink, in a soft green fog with a pale sun | Quiet. It's close to D's own recolour, only softer, and a muted tile is easy to miss in a row of tabs |
| E | Recolour: cedar tower on moss | Today's tower in cedar brown, against moss green and a warm, low light | Brown on green is earthy: it can read as a park sign more than software |
| E | **New direction: the cab** | Close on the cab: the wide roof, windows all round, the catwalk | With its legs out of view it can read as a house, a kiosk or a pagoda. It's the boldest at 16 px |
| F | **Recolour: forest ink in fog** | Today's tower in forest ink, in a grey-green fog | Quiet: a muted tile is easy to miss in a row of browser tabs |
| F | New direction: ridge behind ridge | The view from the tower: ridges fading into fog, the tower small on the nearest | The tower is about 5 px wide at 16 px, so the ridges carry the mark there. Layered ridges are a common outdoor-brand look, and the pale tile has little edge on a white page |

In bold: the one I'd pick for that option. For A and B the redrawn logo says what the palette says. For D, see below. For C the recolour is too faint to find, and the glyph isn't. For E the cab is the bolder of two that both carry a risk. For F the recolour wins: the ridges are handsome at 72 px, but the tower all but goes at 16.

**Evergreen with F's logos.** Both of F's logos are shown on D, in D's colours: fir green, fog and fir ink, with none of F's rock greys.

- **Ridge behind ridge** is my pick for D. It's the only one of D's four that shows what a lookout is for: the land it watches. Fir ridges in fog are also the palette itself, drawn. It's the most different from today's mark, so the refresh shows.
- **Tower in fog** is the safe one: today's shapes, which hold at every size. But beside D's own recolour it's the same mark with less colour, so it adds little.

Ridge behind ridge was redrawn for small sizes:

- The tower is larger: 14 of the tile's 32 units wide, where F's first drawing had 11. That's 11 px in the header.
- The sky is a deeper fir mist at the top, and the tile has a thin edge in the mark's ink at 22%, so it holds on a white page.
- At 16 px it has a drawing of its own, on whole pixels: two ridges, not three, and the tower 10 px wide, with a one-pixel window.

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
| D | Recolour | `#186a4f` / `#1b5f49` | `#a8d8c0` / `#93c2ab` | `#f6ecc0` / `#ebe1b6` | `#0c2219` / `#0b1f17` |
| D | New direction | `#237a5e` / `#216c54` | `#cfe8dc` / `#b4cdc1` | `#f6ecc0` / `#ebe1b6` | `#0c2219` / `#0b1f17` |
| D | Ridge behind ridge | `#6fa58f` / `#5f917d` | `#d6e8df` / `#b9cfc4` | `#f6ecc0` / `#ebe1b6` | `#0f3d2c` / `#0d3426` |
| D | Tower in fog | `#5d8a78` / `#557d6d` | `#dbe6e0` / `#c3cec8` | `#f8faf8` / `#e8efea` | `#13201a` / `#0f1a15` |
| E | Recolour | `#54761f` / `#4e6c1e` | `#c9d98f` / `#b5c481` | `#f6dcb8` / `#e9d0ae` | `#2a1a10` / `#27180f` |
| E | New direction | `#5d7f22` / `#557320` | `#d3e0a0` / `#bdc98f` | `#f8e3c2` / `#ecd7b7` | `#3a2114` / `#351e12` |
| F | Recolour | `#2e5a47` / `#2c5443` | `#b9c9c0` / `#a6b6ad` | `#eef0e4` / `#e2e4d8` | `#121a16` / `#101814` |
| F | New direction | `#c3d2ca` / `#a9b8b0` | `#eef1ec` / `#d0d7d1` | `#fbf6dc` / `#efead2` | `#173d2b` / `#143524` |

Two things hold for every logo:

- Favicons, app icons and the email image are files, not tokens, so they take the light values. Today's do the same.
- The email's fallback tile takes its colour from `--ring` today. Decision 7 points it at `--mark-sky-1`, so it stays the mark's colour.

Today's logo could also stay as it is on any of the six: it's in the mockup's picker, for reference.

## 4b. Green as the brand, green as "all good"

With a green accent, a green "Active" pill beside a green `Claim` button would say two things with one colour. Each green option answers it differently:

| Option | How | What it costs |
|---|---|---|
| D · Evergreen | **Moves success to lake teal.** The brand is fir green; "Active", "Synced" and "Managed" are teal | Teal for "all good" is a little less familiar than green. The dot and the word still say it |
| E · Moss and cedar | **Splits green in two by hue.** The brand leans yellow (moss); success leans blue (spruce) | Both are still greens, so it leans on hue alone, and moss is close to red and amber for colour-blind readers |
| F · Fern on wet rock | **Keeps success green, and makes the brand nearly ink.** They differ by lightness, and by the dot and the label | In the dark theme the button and the pill are the same hue. They're told apart by shape: a filled button, and a pale pill with a dot |

In all three, as everywhere in Lookout, a status has a dot or an icon and says itself in words, and a button never does.

How far apart they are, as ΔE through a colour-vision simulation (§5), the closest of both themes. The brand is the button's fill and the brand's text colour; success is its text colour. About 2 is the least an eye can see; above 10 is plainly different. A is here to compare.

| Option | Vision | Brand and success | Brand and red or amber | Success and red or amber |
|---|---|---|---|---|
| A | Typical | 43 | 61 | 49 |
| A | Protanopia | 38 | 27 | 13 |
| A | Deuteranopia | 35 | 39 | 13 |
| A | Tritanopia | 7 | 58 | 47 |
| D | Typical | 18 | 60 | 63 |
| D | Protanopia | 17 | 12 | 20 |
| D | Deuteranopia | 19 | 15 | 31 |
| D | Tritanopia | 4 | 48 | 60 |
| E | Typical | 30 | 31 | 64 |
| E | Protanopia | 27 | 10 | 15 |
| E | Deuteranopia | 26 | 3 | 14 |
| E | Tritanopia | 21 | 23 | 61 |
| F | Typical | 24 | 56 | 49 |
| F | Protanopia | 19 | 6 | 13 |
| F | Deuteranopia | 15 | 17 | 13 |
| F | Tritanopia | 7 | 43 | 47 |

What it shows:

- **Brand and success** are well apart in D, E and F for typical vision and for both common kinds of colour blindness (15 or more). In tritanopia, which is rare, D is 4 and A and F are 7: blue-greens and greens merge there.
- **Brand and red or amber** is the price of a green brand. A blue-teal is 27 or more from them; D's fir green is 12; F's ink is 6; E's moss is 3, which is too close.
- **Success and red or amber** is as good as A or better in all three, and best in D, as teal is furthest from red.

## 5. Accessibility

Each of the six options was checked with the WCAG 2.x contrast formula, in both themes, on every pair the app and the emails use: 4.5:1 for text and 3:1 for focus rings, the active tab's bar, the switch and the severity bars. All pass. The tables are in the appendix.

- The lowest text pair: A `fg-3` on `surface-2`, 4.56:1; B `accent-fg` on `accent-hover`, 4.60:1; C `fg-3` on `surface-2`, 4.78:1; D `accent-fg` on `accent-hover`, 4.61:1; E `accent-fg` on `accent-hover`, 4.57:1; F `accent-fg` on `accent-hover`, 4.59:1.
- `--border-strong` on `--surface` is about 1.6:1 to 1.8:1 in all six (A 1.64:1 light, 1.78:1 dark). It's kept at today's weight on purpose: an input also has a label and a filled surface. Decision 6 is whether to make it 3:1.
- Dark's solid danger button (a delete dialog's confirm) stays a light red with dark text. `--danger` is also the danger text colour, which has to be light on a dark page.

**Colour-blind readers.** The accent, the brand's text colour, the danger red, and the red, amber and green text colours were run through a colour-vision simulation (Machado, 2009, full strength), and the difference between each pair measured as ΔE (CIE76). About 2 is the least an eye can see; above 10 is plainly different.

- **Red, amber and success** are 13 or more apart in every option and theme, in protanopia and deuteranopia, the two common kinds.
- **The brand colour** is 13 or more from all of them in A, B and C, and 12 in D. In F it's 6 from the dark red, and in E it's 3 (§4b).
- **Tritanopia** is rare. There the closest are the brand and success: 4 in D's light theme, 7 in A and F. One is a button or a link and the other a status with a dot, so they never stand in for each other.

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
| `--mark-sky-1` | `#0e5f7d` | `#135a75` | brand mark: sky, top (§4, the logo in bold for this option) |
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
| Protanopia (no red cones) | danger and success text | 13 | brand text and danger text | 27 |
| Deuteranopia (no green cones) | danger and warning text | 13 | danger and success text | 13 |
| Tritanopia (no blue cones) | accent and success text | 7 | brand text and success text | 13 |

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
| `--mark-sky-1` | `#322f96` | `#34318f` | brand mark: sky, top (§4, the logo in bold for this option) |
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
| Tritanopia (no blue cones) | accent and success text | 22 | brand text and success text | 22 |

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
| `--mark-sky-1` | `#22272e` | `#353c44` | brand mark: sky, top (§4, the logo in bold for this option) |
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
| Tritanopia (no blue cones) | danger text and warning text | 27 | brand text and success text | 21 |

## Appendix D · Evergreen

| Token | Light | Dark | Use |
|---|---|---|---|
| `--bg` | `#f2f5f3` | `#0b120e` | page background |
| `--surface` | `#ffffff` | `#131b16` | cards, tables, sidebar, inputs |
| `--surface-2` | `#edf1ee` | `#1a241e` | table headers, hover rows |
| `--surface-3` | `#e1e7e3` | `#232f28` | pressed, progress track |
| `--border` | `#dbe2dd` | `#25312a` | hairlines |
| `--border-strong` | `#c1cbc5` | `#37463d` | inputs, secondary buttons |
| `--fg` | `#13201a` | `#e8efea` | body text |
| `--fg-2` | `#48564e` | `#a6b4ab` | secondary text |
| `--fg-3` | `#5f6e66` | `#83928a` | labels, captions |
| `--accent` | `#186a4f` | `#267a66` | primary button, active tab, switch on |
| `--accent-fg` | `#ffffff` | `#ffffff` | text on accent |
| `--accent-hover` | `#11523c` | `#28836d` | primary button on hover |
| `--accent-soft` | `#dff0e6` | `#10301f` | active nav item, accent pill, chips |
| `--accent-soft-fg` | `#125f47` | `#a6dfc9` | text on accent-soft |
| `--link` | `#125f47` | `#a6dfc9` | links in a sentence, data links on hover |
| `--ring` | `#2a9672` | `#5fc3a3` | focus ring |
| `--danger` | `#a61b26` | `#f47a72` | danger text, solid danger button |
| `--danger-fg` | `#ffffff` | `#1f0605` | text on danger |
| `--danger-soft` | `#fde5e2` | `#3d1512` | danger pill and callout |
| `--danger-soft-fg` | `#7d121b` | `#f99aa0` | text on danger-soft, Many figure |
| `--warning-soft` | `#fbeebb` | `#3a2c05` | warning pill and callout |
| `--warning-soft-fg` | `#8a5700` | `#f7d154` | text on warning-soft, Some figure |
| `--success-soft` | `#dcf1f3` | `#0e2f35` | success pill and callout |
| `--success-soft-fg` | `#0c5f6b` | `#86d5df` | text on success-soft, None figure |
| `--info-soft` | `#ebe9fb` | `#231f4d` | info pill and callout |
| `--info-soft-fg` | `#4a3fa8` | `#bcb4fa` | text on info-soft |
| `--neutral-soft` | `#e8edea` | `#232f28` | neutral pill, counts |
| `--neutral-soft-fg` | `#3e4a43` | `#ced8d2` | text on neutral-soft |
| `--scrim` | `rgba(19, 32, 26, 0.45)` | `rgba(0, 0, 0, 0.6)` | dialog backdrop, drawer |
| `--mark-sky-1` | `#6fa58f` | `#5f917d` | brand mark: sky, top (§4, the logo in bold for this option) |
| `--mark-sky-2` | `#d6e8df` | `#b9cfc4` | brand mark: sky, bottom |
| `--mark-sun` | `#f6ecc0` | `#ebe1b6` | brand mark: light and window |
| `--mark-ink` | `#0f3d2c` | `#0d3426` | brand mark: tower and land |
| `--shadow-sm` | `0 1px 2px rgba(19, 32, 26, 0.06)` | `0 1px 2px rgba(0, 0, 0, 0.4)` | cards |
| `--shadow-md` | `0 4px 12px -2px rgba(19, 32, 26, 0.1), 0 1px 3px rgba(19, 32, 26, 0.06)` | `0 4px 12px -2px rgba(0, 0, 0, 0.5), 0 1px 3px rgba(0, 0, 0, 0.4)` | popovers, toasts |
| `--shadow-lg` | `0 20px 40px -12px rgba(19, 32, 26, 0.25)` | `0 20px 40px -12px rgba(0, 0, 0, 0.7)` | dialogs |

### Contrast

| Foreground | Background | Light | Dark | Needs |
|---|---|---|---|---|
| `fg` | `bg` | 15.31 | 16.23 | 4.5:1 |
| `fg` | `surface` | 16.81 | 15.02 | 4.5:1 |
| `fg` | `surface-2` | 14.74 | 13.66 | 4.5:1 |
| `fg` | `surface-3` | 13.40 | 11.91 | 4.5:1 |
| `fg-2` | `bg` | 7.04 | 8.80 | 4.5:1 |
| `fg-2` | `surface` | 7.73 | 8.14 | 4.5:1 |
| `fg-2` | `surface-2` | 6.78 | 7.41 | 4.5:1 |
| `fg-2` | `surface-3` | 6.16 | 6.45 | 4.5:1 |
| `fg-3` | `bg` | 4.89 | 5.82 | 4.5:1 |
| `fg-3` | `surface` | 5.37 | 5.39 | 4.5:1 |
| `fg-3` | `surface-2` | 4.71 | 4.90 | 4.5:1 |
| `accent-fg` | `accent` | 6.54 | 5.17 | 4.5:1 |
| `accent-fg` | `accent-hover` | 9.15 | 4.61 | 4.5:1 |
| `accent-soft-fg` | `accent-soft` | 6.44 | 9.57 | 4.5:1 |
| `fg` | `accent-soft` | 14.20 | 12.27 | 4.5:1 |
| `link` | `bg` | 6.95 | 12.66 | 4.5:1 |
| `link` | `surface` | 7.63 | 11.72 | 4.5:1 |
| `link` | `surface-2` | 6.69 | 10.66 | 4.5:1 |
| `danger` | `bg` | 6.82 | 7.11 | 4.5:1 |
| `danger` | `surface` | 7.48 | 6.58 | 4.5:1 |
| `danger` | `surface-2` | 6.56 | 5.99 | 4.5:1 |
| `danger-fg` | `danger` | 7.48 | 7.25 | 4.5:1 |
| `danger-soft-fg` | `danger-soft` | 8.85 | 7.73 | 4.5:1 |
| `warning-soft-fg` | `warning-soft` | 5.24 | 9.21 | 4.5:1 |
| `success-soft-fg` | `success-soft` | 6.25 | 8.53 | 4.5:1 |
| `info-soft-fg` | `info-soft` | 6.85 | 8.04 | 4.5:1 |
| `neutral-soft-fg` | `neutral-soft` | 7.83 | 9.53 | 4.5:1 |
| `fg` | `neutral-soft` | 14.20 | 11.91 | 4.5:1 |
| `danger-soft-fg` | `surface` | 10.64 | 8.49 | 4.5:1 |
| `danger-soft-fg` | `surface-2` | 9.33 | 7.72 | 4.5:1 |
| `warning-soft-fg` | `surface` | 6.10 | 11.87 | 4.5:1 |
| `warning-soft-fg` | `surface-2` | 5.35 | 10.80 | 4.5:1 |
| `success-soft-fg` | `surface` | 7.33 | 10.53 | 4.5:1 |
| `success-soft-fg` | `surface-2` | 6.43 | 9.58 | 4.5:1 |
| `link` | `info-soft` | 6.38 | 10.20 | 4.5:1 |
| `link` | `warning-soft` | 6.55 | 9.09 | 4.5:1 |
| `link` | `danger-soft` | 6.35 | 10.67 | 4.5:1 |
| `link` | `success-soft` | 6.51 | 9.49 | 4.5:1 |
| `ring` | `bg` | 3.35 | 8.87 | 3:1 |
| `ring` | `surface` | 3.68 | 8.21 | 3:1 |
| `ring` | `surface-2` | 3.23 | 7.47 | 3:1 |
| `accent` | `bg` | 5.95 | 3.67 | 3:1 |
| `accent` | `surface` | 6.54 | 3.39 | 3:1 |
| `accent` | `surface-2` | 5.73 | 3.09 | 3:1 |
| `fg-3` | `surface-3` | 4.28 | 4.27 | 3:1 |
| `danger-soft-fg` | `surface-3` | 8.48 | 6.73 | 3:1 |
| `warning-soft-fg` | `surface-3` | 4.86 | 9.41 | 3:1 |
| `success-soft-fg` | `surface-3` | 5.84 | 8.35 | 3:1 |
| `info-soft-fg` | `surface` | 8.18 | 9.24 | 3:1 |

### Colour vision

| Vision | Light: closest pair | ΔE | Dark: closest pair | ΔE |
|---|---|---|---|---|
| Typical | brand text and success text | 23 | brand text and success text | 18 |
| Protanopia (no red cones) | brand text and danger | 12 | accent and danger | 15 |
| Deuteranopia (no green cones) | danger and warning text | 13 | brand text and danger text | 15 |
| Tritanopia (no blue cones) | brand text and success text | 4 | brand text and success text | 13 |

## Appendix E · Moss and cedar

| Token | Light | Dark | Use |
|---|---|---|---|
| `--bg` | `#f5f4f0` | `#10110d` | page background |
| `--surface` | `#ffffff` | `#191b15` | cards, tables, sidebar, inputs |
| `--surface-2` | `#f0efea` | `#21231c` | table headers, hover rows |
| `--surface-3` | `#e6e4dd` | `#2b2d25` | pressed, progress track |
| `--border` | `#e0ded6` | `#2d2f27` | hairlines |
| `--border-strong` | `#c9c6bb` | `#404337` | inputs, secondary buttons |
| `--fg` | `#1c1f17` | `#eeeee6` | body text |
| `--fg-2` | `#53564a` | `#b1b3a5` | secondary text |
| `--fg-3` | `#696c5f` | `#8d8f81` | labels, captions |
| `--accent` | `#3d5212` | `#597535` | primary button, active tab, switch on |
| `--accent-fg` | `#ffffff` | `#ffffff` | text on accent |
| `--accent-hover` | `#2d3d0d` | `#607f39` | primary button on hover |
| `--accent-soft` | `#ecf2d8` | `#262f10` | active nav item, accent pill, chips |
| `--accent-soft-fg` | `#2f3f0e` | `#d4e28d` | text on accent-soft |
| `--link` | `#2f3f0e` | `#d4e28d` | links in a sentence, data links on hover |
| `--ring` | `#6f8f24` | `#9cb850` | focus ring |
| `--danger` | `#a61b26` | `#f47a72` | danger text, solid danger button |
| `--danger-fg` | `#ffffff` | `#1f0605` | text on danger |
| `--danger-soft` | `#fde5e2` | `#3d1512` | danger pill and callout |
| `--danger-soft-fg` | `#7d121b` | `#f99aa0` | text on danger-soft, Many figure |
| `--warning-soft` | `#fbeebb` | `#3a2c05` | warning pill and callout |
| `--warning-soft-fg` | `#8a5700` | `#f7d154` | text on warning-soft, Some figure |
| `--success-soft` | `#daf2ea` | `#0d3028` | success pill and callout |
| `--success-soft-fg` | `#0c6450` | `#7fdcc0` | text on success-soft, None figure |
| `--info-soft` | `#e4eef8` | `#12263a` | info pill and callout |
| `--info-soft-fg` | `#1d4f80` | `#9ccbf0` | text on info-soft |
| `--neutral-soft` | `#edece6` | `#2b2d25` | neutral pill, counts |
| `--neutral-soft-fg` | `#474a3f` | `#d5d6ca` | text on neutral-soft |
| `--scrim` | `rgba(28, 31, 23, 0.45)` | `rgba(0, 0, 0, 0.6)` | dialog backdrop, drawer |
| `--mark-sky-1` | `#5d7f22` | `#557320` | brand mark: sky, top (§4, the logo in bold for this option) |
| `--mark-sky-2` | `#d3e0a0` | `#bdc98f` | brand mark: sky, bottom |
| `--mark-sun` | `#f8e3c2` | `#ecd7b7` | brand mark: light and window |
| `--mark-ink` | `#3a2114` | `#351e12` | brand mark: tower and land |
| `--shadow-sm` | `0 1px 2px rgba(28, 31, 23, 0.06)` | `0 1px 2px rgba(0, 0, 0, 0.4)` | cards |
| `--shadow-md` | `0 4px 12px -2px rgba(28, 31, 23, 0.1), 0 1px 3px rgba(28, 31, 23, 0.06)` | `0 4px 12px -2px rgba(0, 0, 0, 0.5), 0 1px 3px rgba(0, 0, 0, 0.4)` | popovers, toasts |
| `--shadow-lg` | `0 20px 40px -12px rgba(28, 31, 23, 0.25)` | `0 20px 40px -12px rgba(0, 0, 0, 0.7)` | dialogs |

### Contrast

| Foreground | Background | Light | Dark | Needs |
|---|---|---|---|---|
| `fg` | `bg` | 15.17 | 16.25 | 4.5:1 |
| `fg` | `surface` | 16.70 | 14.90 | 4.5:1 |
| `fg` | `surface-2` | 14.50 | 13.62 | 4.5:1 |
| `fg` | `surface-3` | 13.12 | 11.97 | 4.5:1 |
| `fg-2` | `bg` | 6.82 | 8.90 | 4.5:1 |
| `fg-2` | `surface` | 7.51 | 8.16 | 4.5:1 |
| `fg-2` | `surface-2` | 6.52 | 7.46 | 4.5:1 |
| `fg-2` | `surface-3` | 5.90 | 6.55 | 4.5:1 |
| `fg-3` | `bg` | 4.88 | 5.76 | 4.5:1 |
| `fg-3` | `surface` | 5.37 | 5.28 | 4.5:1 |
| `fg-3` | `surface-2` | 4.66 | 4.83 | 4.5:1 |
| `accent-fg` | `accent` | 8.70 | 5.22 | 4.5:1 |
| `accent-fg` | `accent-hover` | 11.77 | 4.57 | 4.5:1 |
| `accent-soft-fg` | `accent-soft` | 9.93 | 10.07 | 4.5:1 |
| `fg` | `accent-soft` | 14.52 | 12.03 | 4.5:1 |
| `link` | `bg` | 10.38 | 13.59 | 4.5:1 |
| `link` | `surface` | 11.42 | 12.46 | 4.5:1 |
| `link` | `surface-2` | 9.92 | 11.40 | 4.5:1 |
| `danger` | `bg` | 6.80 | 7.11 | 4.5:1 |
| `danger` | `surface` | 7.48 | 6.51 | 4.5:1 |
| `danger` | `surface-2` | 6.50 | 5.96 | 4.5:1 |
| `danger-fg` | `danger` | 7.48 | 7.25 | 4.5:1 |
| `danger-soft-fg` | `danger-soft` | 8.85 | 7.73 | 4.5:1 |
| `warning-soft-fg` | `warning-soft` | 5.24 | 9.21 | 4.5:1 |
| `success-soft-fg` | `success-soft` | 6.05 | 8.77 | 4.5:1 |
| `info-soft-fg` | `info-soft` | 7.20 | 8.95 | 4.5:1 |
| `neutral-soft-fg` | `neutral-soft` | 7.65 | 9.50 | 4.5:1 |
| `fg` | `neutral-soft` | 14.11 | 11.97 | 4.5:1 |
| `danger-soft-fg` | `surface` | 10.64 | 8.40 | 4.5:1 |
| `danger-soft-fg` | `surface-2` | 9.24 | 7.68 | 4.5:1 |
| `warning-soft-fg` | `surface` | 6.10 | 11.75 | 4.5:1 |
| `warning-soft-fg` | `surface-2` | 5.30 | 10.74 | 4.5:1 |
| `success-soft-fg` | `surface` | 7.11 | 10.67 | 4.5:1 |
| `success-soft-fg` | `surface-2` | 6.17 | 9.76 | 4.5:1 |
| `link` | `info-soft` | 9.73 | 11.04 | 4.5:1 |
| `link` | `warning-soft` | 9.82 | 9.77 | 4.5:1 |
| `link` | `danger-soft` | 9.51 | 11.46 | 4.5:1 |
| `link` | `success-soft` | 9.72 | 10.24 | 4.5:1 |
| `ring` | `bg` | 3.39 | 8.47 | 3:1 |
| `ring` | `surface` | 3.73 | 7.76 | 3:1 |
| `ring` | `surface-2` | 3.24 | 7.10 | 3:1 |
| `accent` | `bg` | 7.90 | 3.63 | 3:1 |
| `accent` | `surface` | 8.70 | 3.33 | 3:1 |
| `accent` | `surface-2` | 7.56 | 3.04 | 3:1 |
| `fg-3` | `surface-3` | 4.22 | 4.24 | 3:1 |
| `danger-soft-fg` | `surface-3` | 8.36 | 6.75 | 3:1 |
| `warning-soft-fg` | `surface-3` | 4.79 | 9.44 | 3:1 |
| `success-soft-fg` | `surface-3` | 5.59 | 8.57 | 3:1 |
| `info-soft-fg` | `surface` | 8.46 | 10.10 | 3:1 |

### Colour vision

| Vision | Light: closest pair | ΔE | Dark: closest pair | ΔE |
|---|---|---|---|---|
| Typical | brand text and success text | 30 | brand text and warning text | 31 |
| Protanopia (no red cones) | accent and warning text | 10 | danger text and success text | 15 |
| Deuteranopia (no green cones) | accent and danger text | 3 | danger text and success text | 14 |
| Tritanopia (no blue cones) | accent and success text | 21 | brand text and warning text | 23 |

## Appendix F · Fern on wet rock

| Token | Light | Dark | Use |
|---|---|---|---|
| `--bg` | `#f3f4f3` | `#0d0f0e` | page background |
| `--surface` | `#ffffff` | `#161918` | cards, tables, sidebar, inputs |
| `--surface-2` | `#eeefee` | `#1e2120` | table headers, hover rows |
| `--surface-3` | `#e3e5e3` | `#272b29` | pressed, progress track |
| `--border` | `#dee0de` | `#292d2b` | hairlines |
| `--border-strong` | `#c4c8c4` | `#3b403d` | inputs, secondary buttons |
| `--fg` | `#151a17` | `#ecefed` | body text |
| `--fg-2` | `#4b524d` | `#abb2ae` | secondary text |
| `--fg-3` | `#636b65` | `#878f8a` | labels, captions |
| `--accent` | `#163d2b` | `#347956` | primary button, active tab, switch on |
| `--accent-fg` | `#ffffff` | `#ffffff` | text on accent |
| `--accent-hover` | `#23563e` | `#38835d` | primary button on hover |
| `--accent-soft` | `#e3ece6` | `#15291f` | active nav item, accent pill, chips |
| `--accent-soft-fg` | `#24473c` | `#b0ddce` | text on accent-soft |
| `--link` | `#24473c` | `#b0ddce` | links in a sentence, data links on hover |
| `--ring` | `#2f9467` | `#5fc091` | focus ring |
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
| `--neutral-soft` | `#ebedeb` | `#272b29` | neutral pill, counts |
| `--neutral-soft-fg` | `#424944` | `#d2d7d4` | text on neutral-soft |
| `--scrim` | `rgba(21, 26, 23, 0.45)` | `rgba(0, 0, 0, 0.6)` | dialog backdrop, drawer |
| `--mark-sky-1` | `#c3d2ca` | `#a9b8b0` | brand mark: sky, top (§4, the logo in bold for this option) |
| `--mark-sky-2` | `#eef1ec` | `#d0d7d1` | brand mark: sky, bottom |
| `--mark-sun` | `#fbf6dc` | `#efead2` | brand mark: light and window |
| `--mark-ink` | `#173d2b` | `#143524` | brand mark: tower and land |
| `--shadow-sm` | `0 1px 2px rgba(21, 26, 23, 0.06)` | `0 1px 2px rgba(0, 0, 0, 0.4)` | cards |
| `--shadow-md` | `0 4px 12px -2px rgba(21, 26, 23, 0.1), 0 1px 3px rgba(21, 26, 23, 0.06)` | `0 4px 12px -2px rgba(0, 0, 0, 0.5), 0 1px 3px rgba(0, 0, 0, 0.4)` | popovers, toasts |
| `--shadow-lg` | `0 20px 40px -12px rgba(21, 26, 23, 0.25)` | `0 20px 40px -12px rgba(0, 0, 0, 0.7)` | dialogs |

### Contrast

| Foreground | Background | Light | Dark | Needs |
|---|---|---|---|---|
| `fg` | `bg` | 15.98 | 16.61 | 4.5:1 |
| `fg` | `surface` | 17.62 | 15.29 | 4.5:1 |
| `fg` | `surface-2` | 15.28 | 14.02 | 4.5:1 |
| `fg` | `surface-3` | 13.91 | 12.39 | 4.5:1 |
| `fg-2` | `bg` | 7.29 | 8.89 | 4.5:1 |
| `fg-2` | `surface` | 8.04 | 8.19 | 4.5:1 |
| `fg-2` | `surface-2` | 6.97 | 7.51 | 4.5:1 |
| `fg-2` | `surface-3` | 6.35 | 6.63 | 4.5:1 |
| `fg-3` | `bg` | 4.98 | 5.79 | 4.5:1 |
| `fg-3` | `surface` | 5.50 | 5.33 | 4.5:1 |
| `fg-3` | `surface-2` | 4.77 | 4.89 | 4.5:1 |
| `accent-fg` | `accent` | 12.09 | 5.23 | 4.5:1 |
| `accent-fg` | `accent-hover` | 8.49 | 4.59 | 4.5:1 |
| `accent-soft-fg` | `accent-soft` | 8.53 | 10.29 | 4.5:1 |
| `fg` | `accent-soft` | 14.60 | 13.25 | 4.5:1 |
| `link` | `bg` | 9.33 | 12.90 | 4.5:1 |
| `link` | `surface` | 10.29 | 11.87 | 4.5:1 |
| `link` | `surface-2` | 8.92 | 10.88 | 4.5:1 |
| `danger` | `bg` | 6.79 | 7.21 | 4.5:1 |
| `danger` | `surface` | 7.48 | 6.64 | 4.5:1 |
| `danger` | `surface-2` | 6.49 | 6.09 | 4.5:1 |
| `danger-fg` | `danger` | 7.48 | 7.25 | 4.5:1 |
| `danger-soft-fg` | `danger-soft` | 8.85 | 7.73 | 4.5:1 |
| `warning-soft-fg` | `warning-soft` | 5.24 | 9.21 | 4.5:1 |
| `success-soft-fg` | `success-soft` | 5.70 | 8.97 | 4.5:1 |
| `info-soft-fg` | `info-soft` | 7.20 | 8.95 | 4.5:1 |
| `neutral-soft-fg` | `neutral-soft` | 7.87 | 9.84 | 4.5:1 |
| `fg` | `neutral-soft` | 14.97 | 12.39 | 4.5:1 |
| `danger-soft-fg` | `surface` | 10.64 | 8.56 | 4.5:1 |
| `danger-soft-fg` | `surface-2` | 9.23 | 7.85 | 4.5:1 |
| `warning-soft-fg` | `surface` | 6.10 | 11.97 | 4.5:1 |
| `warning-soft-fg` | `surface-2` | 5.29 | 10.98 | 4.5:1 |
| `success-soft-fg` | `surface` | 6.61 | 11.14 | 4.5:1 |
| `success-soft-fg` | `surface-2` | 5.74 | 10.22 | 4.5:1 |
| `link` | `info-soft` | 8.76 | 10.32 | 4.5:1 |
| `link` | `warning-soft` | 8.84 | 9.13 | 4.5:1 |
| `link` | `danger-soft` | 8.56 | 10.71 | 4.5:1 |
| `link` | `success-soft` | 8.87 | 9.55 | 4.5:1 |
| `ring` | `bg` | 3.43 | 8.64 | 3:1 |
| `ring` | `surface` | 3.78 | 7.95 | 3:1 |
| `ring` | `surface-2` | 3.28 | 7.29 | 3:1 |
| `accent` | `bg` | 10.97 | 3.68 | 3:1 |
| `accent` | `surface` | 12.09 | 3.38 | 3:1 |
| `accent` | `surface-2` | 10.49 | 3.10 | 3:1 |
| `fg-3` | `surface-3` | 4.34 | 4.32 | 3:1 |
| `danger-soft-fg` | `surface-3` | 8.40 | 6.94 | 3:1 |
| `warning-soft-fg` | `surface-3` | 4.82 | 9.70 | 3:1 |
| `success-soft-fg` | `surface-3` | 5.22 | 9.03 | 3:1 |
| `info-soft-fg` | `surface` | 8.46 | 10.30 | 3:1 |

### Colour vision

| Vision | Light: closest pair | ΔE | Dark: closest pair | ΔE |
|---|---|---|---|---|
| Typical | accent and success text | 24 | brand text and success text | 35 |
| Protanopia (no red cones) | accent and danger text | 6 | accent and danger | 12 |
| Deuteranopia (no green cones) | danger and warning text | 13 | danger and success text | 13 |
| Tritanopia (no blue cones) | brand text and success text | 17 | brand text and success text | 7 |
