# One logo, in every colour scheme

**Status: decided by the owner (2026-11-28): A, plain (§1). The rest is what to build.** It can be built on its own, before any new colour scheme.

The ridge drawing becomes Lookout's only logo, at every size: the tower against a pale low sun, on the nearer of two ridges. Today it's Evergreen's. Each colour scheme gives it its own colours, the five `--mark-*` tokens, and nothing else. Tidewater's own drawing, the tower in the firs, goes.

**Mockup:** [`one-logo/index.html`](one-logo/index.html). Open it in a browser: no server, no network. It shows both versions in four colour schemes, light and dark, at 16, 32, 64, 180 and 192 px and in an email's header.

- The small sizes, side by side: ![Plain and braced at 16, 32 and 64 px](one-logo/verdict.png)
- Each scheme: [Tidewater](one-logo/tidewater.png), [Evergreen](one-logo/evergreen.png), [Dusk](one-logo/dusk.png), [the sundown scheme](one-logo/sundown.png).
- [Braces only from 48 px up](one-logo/threshold.png), and [where the mark shows](one-logo/places.png).

Code references are as of `da6a7a07`.

## 1. Plain or braced

**Decided (the owner, 2026-11-28): A, plain, with no braces.** B and the third way, braces from 48 px up, aren't built. What follows is the comparison the choice was made from.

Two versions of the same drawing.

- **A, plain.** Evergreen's ridge mark exactly as it is, recoloured only.
- **B, braced.** The same, with one pair of cross-braces between the tower's legs: two lines, each from the top of one leg to the foot of the other. Nothing else changes. It's one more path, drawn after the legs and before the near ridge, in `--mark-ink`:

```
path    M8 18 L17 26 M16 18 L7 26, stroke only, 1.25 units wide        braces: --mark-ink
```

The earlier large drawing (`assets/icon.svg` before `9768d0e6`, and the palette proposal's mockup) had a horizontal beam and two pairs of braces, drawn thinner. That was tried here on the 32-unit grid and reads as scribble below 64 px, so B has one pair, thicker.

**How B holds up, by size:**

| Size | Where | B |
|---|---|---|
| 16 px | The browser's tab | **It fails.** The space between the legs is four pixels wide and four tall. The braces fill it in, and the tower's open legs, with the sun between them, become a dark block |
| 26 to 32 px | The sidebar, the email's header, `favicon-32.png` | The braces read as an X, but soft: each line is about a pixel wide, on a diagonal |
| 56 to 64 px | The sign-in card, the README | Crisp |
| 180, 192 px | The app icons | Crisp, and the tower is the better for them |

It's the same in all four schemes, light and dark: it's a matter of pixels, not of colour.

**Recommendation, and the owner's choice: A, plain.**

- The mark is seen most at its smallest: the browser's tab at 16 px, the sidebar at 26 px, the email at 28 px. B is at its worst there and A is clean.
- A keeps the rule that the mark is one drawing at every size, with no detail that only a large rendering shows (`direction.md` §7).
- B's gain is at 56 px and up, where the mark is seen least often.

**A third way, if the braces matter more than the rule:** B from 48 px up and A below. That's the sign-in card, the app icons and the README braced, and the tab, the sidebar and the email plain. **It departs from "one drawing at every size"**, which the owner asked for earlier, and it means two drawings to keep in step: `assets/icon.svg` would no longer be the favicon's drawing at 2x, and `marks.test.tsx` would have to allow the difference. Not recommended, but it's the only way to have the braces without the 16 px problem. Not chosen.

Everything below is written for A, which is what's built.

## 2. What changes, and what doesn't

- **The drawing** is `EvergreenMark.tsx`'s and `favicon-evergreen.svg`'s, shape for shape. It isn't redrawn.
- **Tidewater's colours don't change.** Its `--mark-*` tokens keep today's values, light and dark. The ridge drawing uses the same five tokens the tower in the firs did.
- **Tidewater stays the default scheme.**
- **Emails keep their colours and layout.** Only the image in the header changes. Its fallback tile, `mark-tile`, is `--mark-sky-1`, which doesn't change.
- **The mark changes everywhere:** the page in every scheme, every favicon, the app icons, the manifest's icon, the email's header and the README.

## 3. The drawings

In [`one-logo/`](one-logo/), ready to copy:

| File | Becomes | What it is |
|---|---|---|
| [`favicon.svg`](one-logo/favicon.svg) | `web/public/favicon.svg` | The ridge drawing on the 32-unit grid, in Tidewater's light colours, with the edge only in a dark browser, as `favicon-evergreen.svg` has it |
| [`icon.svg`](one-logo/icon.svg) | `assets/icon.svg` | The same drawing at 2x, for the app icons, the email and the README |
| [`mark-tidewater-light.svg`](one-logo/mark-tidewater-light.svg) | nothing: for looking at | The mark as the page draws it in Tidewater, light |
| [`mark-tidewater-dark.svg`](one-logo/mark-tidewater-dark.svg) | nothing: for looking at | The same, dark |

The shapes, on the 32-unit grid, in drawing order:

```
rect    0 0 32 32                              sky: --mark-sky-1 to --mark-sky-2, top to bottom
circle  cx=12 cy=15 r=8                        sun: --mark-sun
path    M0 21 C6 19 12 21 18 20 C24 19 28 16 32 15 V32 H0 Z            far ridge: --mark-ink at 35%
path    M12 4 L20 10 H4 Z                      roof: --mark-ink
rect    x=6 y=10 w=12 h=6                      cab
rect    x=4 y=16 w=16 h=2                      deck
path    M6 18 H8 L7 27 H5 Z M16 18 H18 L19 27 H17 Z                    legs
path    M0 27 C8 25 14 26 20 27 C26 28 30 27 32 26 V32 H0 Z            near ridge
rect    x=8 y=12 w=8 h=2                       window band: --mark-sun
rect    x=0.5 y=0.5 w=31 h=31 rx=6.5, stroke only                      edge: --mark-edge
```

Tidewater's values, unchanged: sky `#0e5f7d` to `#8fcdd3` (dark `#135a75` to `#7dbac0`), sun `#fbe7ae` (`#f0dca6`), ink `#0b2226` (`#0a1f23`), edge `rgba(11,34,38,.12)` (`rgba(233,239,237,.2)`).

## 4. Checked at each size

Each PNG was rendered from the two SVGs above with the commands of `mise run icons` (resvg, the same version and flags), and is in [`one-logo/`](one-logo/).

| Size | Where | File rendered | Result |
|---|---|---|---|
| 16 px | The browser's tab | [`check-16.png`](one-logo/check-16.png), and [dark](one-logo/check-16-dark.png) | The tower, its window band and the sun read. The far ridge is a faint tone at this size: Tidewater's sky is darker at the top than Evergreen's, so the ridge stands off it less |
| 32 px | `favicon-32.png` | [`check-favicon-32.png`](one-logo/check-favicon-32.png) | Clear. Both ridges show |
| 56 px | The email's header, in its 28 px slot | [`check-email-mark-56.png`](one-logo/check-email-mark-56.png) | Clear on a light and a dark inbox. The faint pale edge is as today |
| 180 px | `apple-touch-icon.png` | [`check-apple-touch-180.png`](one-logo/check-apple-touch-180.png) | Full-bleed, as iOS rounds it itself. Nothing is cut off by the rounding |
| 192 px | `icon-192.png`, the manifest's | [`check-icon-192.png`](one-logo/check-icon-192.png) | Clear |

`mise run icons` needs no change. Its two `sed` edits still apply to the new `icon.svg`: it has one `rx="14"`, on the tile's outline, and ends with `</svg>`.

## 5. The email's PNG

| | Today | With the ridge mark |
|---|---|---|
| `mark-56.png` | 3,093 bytes, about 3.0 KB | **2,502 bytes, about 2.4 KB** |
| What it adds to each message | 4,709 bytes, about 4.6 KB | **3,899 bytes, about 3.8 KB** |

Either way it's smaller than today's: the drawing has fewer shapes. The first figure is the rendered file's size. The second is worked out from it: the PNG as base64, its line breaks, and 475 bytes of part headers. The same sum gives today's 4,709 exactly, and `TestEveryEmailCarriesTheMark` will measure it for real. Its budget is 6 KB (`markBudget`), so it passes with room. `TestMarkIsTheIcon` still holds: the PNG is 56 × 56.

`docs/design/email.md` quotes these in two places:

- §3.4, "As built": "3,093 bytes, about 3.0 KB" becomes "2,502 bytes, about 2.4 KB", and "4,709 bytes, about 4.6 KB" becomes the figure the test reports, about 3.8 KB.
- The paragraph on what Graph's `sendMail` allows says "far above the mark's 4.3 KB". That's already out of step with §3.4. It becomes the same figure.

## 6. Every file that changes

| File | Change |
|---|---|
| `assets/icon.svg` | Replaced by `one-logo/icon.svg` |
| `web/public/favicon.svg` | Replaced by `one-logo/favicon.svg` |
| `web/public/favicon-32.png` | Rendered again by `mise run icons` |
| `web/public/icon-192.png` | Rendered again |
| `web/public/apple-touch-icon.png` | Rendered again |
| `server/internal/notify/templates/mark-56.png` | Rendered again |
| `web/public/favicon-evergreen.svg` | Its shapes stay. Its comment stops calling the drawing Evergreen's |
| `web/src/components/marks/EvergreenMark.tsx` | Becomes the one drawing, renamed for what it is, such as `RidgeMark.tsx` |
| `web/src/components/marks/TidewaterMark.tsx` | Deleted |
| `web/src/components/marks/index.ts` | The map from scheme to drawing goes: there's one drawing |
| `web/src/components/BrandMark.tsx` | Draws the one drawing. Its `palette` prop, `data-palette` and `data-palette-mark` stay, as they choose the colours |
| `web/src/components/marks/marks.test.tsx` | Each scheme's favicon is the one drawing in that scheme's light colours. Add: `assets/icon.svg` has the same shapes at 2x |
| `web/src/palettes.ts` | Its comments: a scheme has its mark's colours and its favicon, not a drawing |
| `docs/design/direction.md` | §2.5 and §7 (below) |
| `docs/design/email.md` | The two figures of §5 |
| `web/e2e/__screenshots__/` | Every baseline with the sidebar, the sign-in card or an email's header in it. There are 152 baselines: 88 of the app, 60 of emails, 4 of the component gallery. `mise run test:e2e:update-snapshots`, then look through the changes: only the mark should differ |

No change:

- `web/public/manifest.json`: it names `icon-192.png`, and its `theme_color` is Tidewater's still.
- `web/index.html`: the same favicon files, by the same names. The pre-paint script and its hash don't change.
- `README.md`: its first line shows `assets/icon.svg`.
- `mise-tasks/icons` (§4).
- The email templates and their golden files: the HTML names the image by its Content-ID, not its bytes. `server/internal/mail/testdata/related.eml` uses a stand-in image.
- The tests that read `data-palette-mark` (`AppShell.test.tsx`, `PalettePicker.test.tsx`, `AccountPage.test.tsx`, `SignInPage.test.tsx`, `e2e/theme.spec.ts`).
- Every colour token.

### `direction.md`

§2.5, first paragraph: "Each scheme has its own mark (§7), which the page's mark and the browser tab's favicon follow" becomes "Each scheme gives the mark its own colours (§7), which the page's mark and the browser tab's favicon follow".

§2.5, "To add a scheme", step 4 becomes:

> 4. Give the mark its colours (§7): the five `--mark-*` tokens, light and dark. Write `web/public/favicon-<id>.svg`, the mark's one drawing with the scheme's light values written in, and name it in `index.html`'s SVG favicon `<link>` as `data-palette-<id>`. Look at it at 16px.

§7 becomes:

> Lookout has one mark, "ridge behind ridge": the fire-lookout tower against a pale low sun, standing on the nearer of two ridges; the far ridge is `--mark-ink` at 35%. It's one simple drawing on a 32-unit grid, the same at every size, with no detail that only a large rendering shows, and its straight edges on even units so they fall on whole pixels at 16px. `BrandMark` draws it, beside the wordmark in the sidebar and on the sign-in card, in the `--mark-*` colours of the scheme on the page; given a `palette`, in that scheme's colours instead, as each row of the colour scheme picker does. `assets/icon.svg` is the same drawing at 2x in Tidewater's light colours, for the app icons, the email and the README, and each scheme has a favicon in `web/public` with its own light colours, which the page swaps the browser tab's favicon to.
>
> A colour scheme (§2.5) changes the mark's colours and nothing else. The sidebar inlines it at 26px with a 7px radius, and the sign-in card at 56px with a 12px one, with `--shadow-sm`. The tile has a faint 1-unit edge inside its outline, `--mark-edge`: the mark's ink at 12% in light, where it's barely there, and a pale line at 20% in dark, where the tile's dark ground would otherwise merge with the surface. A favicon draws it only under `prefers-color-scheme: dark`, and the email's PNG has it baked in, faint enough for a light inbox (`mise run icons`, email.md §3.4). Wordmark is Inter 600 15px, `-0.01em`, in `--fg`, 10px right of the mark; no tagline. The app icons, the PNG favicon and the email keep Tidewater's colours in every scheme.
>
> `marks.test.tsx` checks that each scheme's favicon has the mark's shapes, its light `--mark-*` values, and the edge at the dark `--mark-edge` only under `prefers-color-scheme: dark`, and that `assets/icon.svg` has the same shapes at 2x. A browser that shows only the PNG favicon, as Safari does, shows Tidewater's colours in every scheme.

## 7. Size

**S**, one pull request. The code is a rename, a deletion and two files copied; most of the diff is images.

1. The two SVGs, then `mise run icons` for the four PNGs.
2. One drawing in `marks/`, `BrandMark`, and `marks.test.tsx`.
3. `direction.md` and `email.md`.
4. The screenshot baselines.

## 8. For the owner

Decided: A, plain (§1). One thing to know: at 16 px in Tidewater's colours the far ridge is faint (§4). It's plain from 26 px, the sidebar's size, upward. Lightening the top of Tidewater's sky would bring it out at 16 px, but that changes a colour token and the email's fallback tile with it, so it isn't proposed here.
