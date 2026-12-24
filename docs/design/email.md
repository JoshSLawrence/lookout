> **Decided (2026-11-17):** body text at 15px; the `From` display name is `Lookout`; the footer ships first and the "why you got this" line follows in its own issue; expiry pill tone takes a clock and turns red under 7 days, as on the web.

# Lookout email design

The design system for Lookout's notification emails, and the review that led to it. **§3 is the design system**: the email counterpart of [`direction.md`](direction.md), which it derives its colours from. §1, §2, §4 and §6 record what the review found, the per-template work and the prototypes; §7 the decisions taken on it; §8 says how the emails are tested.

The code lives in `server/internal/notify`: the token table in `tokens.go`, the frame in `templates/layout.html.tmpl`, the components in `templates/components.html.tmpl` (§3.14), and the sample set in `samples_test.go`. Tests keep §3.1 in step with `tokens.go` and with the web app's `web/src/index.css`, so a colour can't change in one place only.

Reviewed against `docs/design/direction.md` (the approved web design system), `docs/design/mockup.html` and `GLOSSARY.md`, on 16 Nov 2026. The notify package was identical in the working tree and in the code then deployed, so the findings applied to the running app.

## 1. Scope and method

- Code read: `server/internal/notify/{render.go,digest.go,notify.go,invitations.go,deliver.go}`, all 19 kinds' templates in `server/internal/notify/templates/` (`<kind>.subject.tmpl`, `<kind>.txt.tmpl`, `<kind>.html.tmpl`, shared `layout.html.tmpl`), and the sending path `server/internal/mail/{mime.go,graph.go,mail.go}`.
- Rendered: every kind with placeholder data (Contoso, Fabrikam, Payments Team, Alex Morgan, Sam Rivera), 25 variants including approved/denied/automatic claim decisions, forced rotation, already-gone cleanup, expired connection, an empty digest and an Organization digest. A throwaway `_test.go` in the package called the unexported `render`; it was deleted afterwards and the tree is clean.
- Outputs: `samples/` (subject, text, HTML per variant), `shots/current/` (100 PNGs: each variant at 600 px and 375 px, light and dark), `proposed/` (two hand-built prototypes of the proposed system) and `shots/proposed/` (12 PNGs).
- Clients considered: Outlook for Windows classic (Word rendering engine), new Outlook / Outlook.com / Outlook mobile, Gmail web and mobile, Apple Mail and iOS Mail.

## 2. How the emails differ from the design language today

The copy is good: it uses Glossary terms, says what happens next, and the HTML escapes what Entra and people chose (tests cover it). The problems are visual, structural and client-compatibility ones.

### 2.1 Palette and type

| Aspect | Emails today | Direction |
|---|---|---|
| Page background | `#f5f5f4` (stone-100) | `--bg` `#f7f5f2` |
| Card border | `#e7e5e4` (stone-200), 8 px radius | `--border` `#e4e1dc`, `--radius-lg` 14 px |
| Secondary text | `#57534e` (stone-600) | `--fg-2` `#5c554e` |
| Footer text | `#78716c` on `#f5f5f4`, **4.40:1** | `--fg-3` `#6f685f` on `--bg`, 5.05:1 |
| Primary button | `#ea580c` (orange-600) with white text, **3.56:1, fails AA** | `--accent` `#c2410c`, white text, 5.18:1. The direction calls this out explicitly in §2.1. |
| Links | Browser default (`#0000ee`, underlined, purple when visited) | `--link` `#b43b0a` |
| Brand | The word "Lookout" in `#c2410c`, 600 | Mark (26 px tile) + wordmark Inter 600 15 px `-0.01em`, §7 |
| Title | `<h1>` 20 px, weight from browser default (bold 700) | Page title 22/28, 600, `-0.01em` |
| Section heading | `<h2>` 16 px bold | 15/22, 600 |
| Body | Browser default 16 px, line-height normal | 14/21 (web); see §3.2 for the email size |
| Labels | 14 px `#57534e` | 12/16, 500, `--fg-3` |
| Code and IDs | Bare `<code>`, browser default Courier at 13 px | 0.86 em, `ui-monospace, SF Mono, Menlo, Consolas` |
| Status | None. The subject prefix ("Rotated:", "Broken binding:") is the only status signal | Six pill tones; "meaning in colour, never colour alone" |
| Callouts (`Reason`, `Error`, `Justification`) | `border-left: 3px solid #e7e5e4` quote bar, no tone | Callout: tone, md radius, soft fill |
| Dates | `2 December 2026 at 09:30 UTC`; digests `Mon 9 November 2026, 09:46 GMT` | `16 Nov 2026, 09:46` |
| Dark mode | None. The 600-dark and 375-dark screenshots are pixel-identical to the light ones | Full dark token set |

The three stone greys are close to the warm tokens, so the emails look almost right, which is the trap: they will drift further every time the web app's tokens move. The emails need their own token table that is derived from, and tested against, the web app's.

### 2.2 Structure and client compatibility

- **`<div>` layout.** `layout.html.tmpl` centres a `max-width:560px` `<div>`. Outlook for Windows (Word engine) ignores `max-width` on block elements, so the card stretches to the reading pane's full width, and it ignores `border-radius`. The standard fix is a table frame with an `<!--[if mso]>` fixed-width wrapper.
- **The button is a padded `<a>`.** Outlook for Windows ignores padding on `<a>`, so the button collapses to orange text on an orange sliver. Padding and `bgcolor` belong on the `<td>`.
- **No `<style>` block, so no mobile or dark overrides.** All styles are inline (correct as the base), but there is nothing for clients that do honour `<style>` to improve on. At 375 px the card keeps 24 px padding inside 24 px gutters, leaving 279 px for text; the key-value table's label column wraps ("Client / secret").
- **`<meta name="color-scheme">` and `supported-color-schemes` are missing**, so Apple Mail and iOS Mail cannot switch the email to dark, and new Outlook / Outlook mobile apply their own partial inversion to the hard-coded light colours.
- **The `<code>` in body copy** (`https://contoso-payments.vault.azure.net/`) is unstyled Courier and breaks mid-URL at narrow widths.
- **No `<title>`**, so clients and screen readers that show the document title have nothing.
- **Two links to the same target** ("Open the app registration" plus "Or open this link: <URL>") in every event email. Keeping a copyable URL is right for forwarded or text-only contexts, but it should be styled as a fallback line, not a second underlined call to action.
- **No preheader.** The inbox preview shows "Lookout Heads-up: a client secret of…", repeating the subject.
- **The digest is a bulleted list** with run-on metadata (`Tue 10 November 2026, 09:46 GMT · Rotated · Payroll API (Payments)`) and a wrapped detail line; at 375 px it is hard to scan (see `shots/current/team_digest-375-light.png`). Counts are inline bold text, not pills. "See them in Lookout" is ambiguous link text repeated per section.
- **The footer** says only "Lookout sent this email through your Organization's Mail connection." It doesn't say to whom, why, or how to change it; only the digest links to its settings.

### 2.3 Plain-text part

Each kind hand-wraps its own text at roughly 76 columns, so substitutions overflow and the structure varies:

- `invitation`, `claim_request_submitted` and `claim_request_decided` have no title line; every other kind repeats the subject as its first line.
- `rotation_failed.txt` and `connection_rotation_failed.txt` end with a bare URL after "Lookout keeps trying." with no "Open the app registration:" label; the other kinds label it.
- `heads_up.txt` says "rotates soon" in its title even when `RotatesAt` is known; the subject gives the day.
- There is no text footer at all, while the HTML has one.
- Digest text has a `section` define of its own; nothing is shared with a text layout.

### 2.4 Sending path

`mail.Compose` builds `multipart/alternative` (text then HTML, quoted-printable), which Graph `sendMail` accepts as MIME, so both parts arrive. Three gaps:

- `From` has no display name, so the inbox shows the bare sender mailbox address unless Exchange supplies one.
- No `Auto-Submitted: auto-generated` or `X-Auto-Response-Suppress` headers, so out-of-office replies and auto-replies go back to the shared mailbox.
- No `multipart/related`, so an inline (CID) brand mark isn't possible yet.

### 2.5 Accessibility today

Good: `lang="en"`, `charset`, a single `<h1>`, descriptive button text, pre-wrapped multi-line reasons. Gaps: the button fails AA (3.56:1); the footer is 4.40:1; the key-value tables use `<td>` for labels with no `<th scope="row">`; the digest's `h2`s are fine but the list items pack four facts into one line; link text "See them in Lookout" and the raw URL links are non-descriptive; no `<title>`; no `role="article"` wrapper; no alt text question yet because there is no image.

## 3. Email design system

### 3.1 Tokens: the email-safe subset, as inline hex

Email can't use CSS variables (Gmail strips them; Outlook ignores them), so the templates inline hex values and a `<style>` block redefines them for dark mode with `!important` on classes. One Go map, `emailTokens` in `tokens.go`, holds both columns and is the single source for templates and the golden tests.

Each token has the name and both values of a web token in `web/src/index.css` (`mark-tile` is `--mark-sky-1`). `TestEmailTokensMatchWeb` checks both themes against the CSS and `TestEmailTokensMatchDoc` checks this table against `tokens.go`, so changing a colour means changing `index.css`, `direction.md`, `tokens.go` and this table together. `TestTemplateHexesAreTokens` fails a template that uses any other hex.

| Token | Light | Dark | Email use |
|---|---|---|---|
| `bg` | `#f3f5f4` | `#0c1211` | `<body>` and outer table `bgcolor` |
| `surface` | `#ffffff` | `#141c1a` | the card |
| `surface-2` | `#eef1f0` | `#1b2523` | definition table, digest count row |
| `border` | `#dde3e0` | `#26322f` | card border, table rules |
| `fg` | `#14201d` | `#e9efed` | headings, body |
| `fg-2` | `#4a5753` | `#a7b4b0` | detail lines |
| `fg-3` | `#62706b` | `#84928d` | labels, eyebrow, footer |
| `accent` / `accent-fg` | `#0e5f7d` / `#ffffff` | `#19779b` / `#ffffff` | primary button |
| `link` | `#0c5673` | `#8fd3f0` | links |
| `danger` | `#a61b26` | `#f47a72` | "Rotation failed" text in a digest row |
| `danger-soft` / `-fg` | `#fde5e2` / `#7d121b` | `#3d1512` / `#f99aa0` | danger pill and callout |
| `warning-soft` / `-fg` | `#fbeebb` / `#8a5700` | `#3a2c05` / `#f7d154` | warning pill and callout |
| `success-soft` / `-fg` | `#dff3e6` / `#136a45` | `#17301a` / `#9ade8f` | success pill |
| `info-soft` / `-fg` | `#ebe9fb` / `#4a3fa8` | `#231f4d` / `#bcb4fa` | info pill (scheduled things, connections) |
| `neutral-soft` / `-fg` | `#eaeeec` / `#3f4b47` | `#24302d` / `#cfd8d5` | neutral pill, Justification callout |
| `accent-soft` / `-fg` | `#dceef6` / `#0b4f69` | `#0f2c3a` / `#8fd3f0` | Invitation and claim-request pills |
| `mark-tile` | `#0e5f7d` | `#135a75` | the brand tile behind the image, the top of the mark's sky (decorative only) |

Not carried over: `surface-3`, `border-strong`, `accent-hover`, `danger-fg`, `ring`, shadows, `scrim` (no hover, focus or elevation in email). Of the mark's tokens, only `mark-sky-1` comes over, as `mark-tile`.

#### Text pairs

Every text colour on every background an email uses, with its WCAG 2.x contrast ratio. `TestEmailContrast` computes each ratio, fails any under 4.5:1 (AA for normal text) and checks the figures below; `TestTextContrast` walks every sample's HTML and fails text whose colour and background aren't a pair listed here. The lowest is `fg-3` on `surface-2`: 4.56:1 light, 4.85:1 dark.

| Text | Background | Light | Dark | Where |
|---|---|---|---|---|
| `fg` | `bg` | 15.29:1 | 16.24:1 | wordmark |
| `fg-3` | `bg` | 4.74:1 | 5.83:1 | header Organization, footer |
| `link` | `bg` | 7.39:1 | 11.48:1 | footer links |
| `fg` | `surface` | 16.75:1 | 14.89:1 | title, body |
| `fg-2` | `surface` | 7.56:1 | 8.09:1 | detail lines |
| `fg-3` | `surface` | 5.19:1 | 5.35:1 | eyebrow context, copyable link line |
| `link` | `surface` | 8.09:1 | 10.53:1 | links in the card |
| `danger` | `surface` | 7.48:1 | 6.50:1 | "Rotation failed" in a digest row |
| `accent-fg` | `accent` | 7.11:1 | 5.06:1 | button |
| `fg` | `surface-2` | 14.73:1 | 13.50:1 | definition table values |
| `fg-2` | `surface-2` | 6.65:1 | 7.34:1 | vault URIs in a definition table |
| `fg-3` | `surface-2` | 4.56:1 | 4.85:1 | definition table labels |
| `info-soft-fg` | `info-soft` | 6.85:1 | 8.04:1 | info pill and callout |
| `success-soft-fg` | `success-soft` | 5.70:1 | 8.97:1 | success pill and callout |
| `warning-soft-fg` | `warning-soft` | 5.24:1 | 9.21:1 | warning pill and callout |
| `danger-soft-fg` | `danger-soft` | 8.85:1 | 7.73:1 | danger pill and callout |
| `neutral-soft-fg` | `neutral-soft` | 7.77:1 | 9.40:1 | neutral pill, neutral callout title |
| `fg` | `neutral-soft` | 14.30:1 | 11.74:1 | neutral callout body: Justification and Reason |
| `accent-soft-fg` | `accent-soft` | 7.53:1 | 8.84:1 | accent pill and callout |

#### Classes

An element whose inline style (or `bgcolor`) uses a token carries the class that sets the same property to the same token, from `emailClasses` in `tokens.go`. The `<style>` blocks are generated from that list, so a class always has a dark rule. `TestDarkModeCoversEveryColour` fails an inline colour without one, and a link without a colour of its own.

| Class | Sets |
|---|---|
| `lo-bg` | background `bg` |
| `lo-card` | background `surface`, border `border` |
| `lo-fg`, `lo-fg2`, `lo-fg3` | text `fg`, `fg-2`, `fg-3` |
| `lo-link` | text `link` |
| `lo-btn` / `lo-btn-label` | background and border `accent` on the button's `<td>` / text `accent-fg` on its `<a>` |
| `lo-mark` | background `mark-tile` |
| `lo-surface2` | background `surface-2`, border `border` (the definition table) |
| `lo-rule` | border `border` (the item table's rules) |
| `lo-danger` | text `danger` (a failure's What in an item table) |
| `lo-pill-<tone>`, `lo-callout-<tone>` | background `<tone>-soft`, text `<tone>-soft-fg`, for each of the six tones in §3.6 |

The components' classes (the last two rows) are in `emailClasses` too; the tone classes are generated from `emailTones`. A component's partial inlines the light values from `emailTokens` through its func (§3.14), so templates hold no tone hex of their own.

### 3.2 Typography

No web fonts: Outlook and Gmail ignore `@font-face`, and the direction forbids CDNs anyway. Stack: `-apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, Helvetica, Arial, sans-serif` (SF and Segoe UI are close relatives of Inter). Mono: `"SF Mono", Menlo, Consolas, "Courier New", monospace`.

| Role | Size / line | Weight | Colour |
|---|---|---|---|
| Wordmark | 15 / 20 | 600, `-0.01em` | `fg` |
| Title (`h1`) | 22 / 28 | 600, `-0.01em` | `fg` |
| Section (`h2`) | 15 / 22 | 600 | `fg` |
| Body | **15 / 22** | 400 | `fg` |
| Detail | 13 / 18 | 400 | `fg-2` |
| Label, eyebrow, footer | 12 / 16 (footer 12 / 18) | 500 labels, 400 footer | `fg-3` |
| Pill | 11.5 / 16 | 500 | tone fg |
| Button | 14 / 20 | 600 | `accent-fg` |
| Code, IDs, vault URIs | 13 / 20 mono | 400 | `fg` (`fg-2` for URIs) |

Body is 15 px, one step above the web app's 14 px: email is read at a glance in a narrow pane, and 14 px with Segoe UI is small in Outlook. Everything else matches the direction's scale. Set `line-height` explicitly on every text element and `mso-line-height-rule: exactly` where a line must not grow.

### 3.3 Layout

```
bg (#f3f5f4), 24px gutter (16px on phones)
┌─ 600px max, centred ──────────────────────────────┐
│ [mark 28px] Lookout                      Contoso   │  header row, 14px below
│ ┌─ card: surface, 1px border, 14px radius, 24px ─┐ │
│ │ (pill: status)  Payments Team · Payroll API     │ │  eyebrow
│ │ Title 22/28                                     │ │
│ │ Lede 15/22                                      │ │
│ │ ┌ definition table on surface-2, 10px radius ┐  │ │
│ │ │ Client secret   payroll-prod                │  │ │
│ │ │ Key ID          5f0c…  (mono)               │  │ │
│ │ └─────────────────────────────────────────────┘  │ │
│ │ What happens next (h2 15/22)                    │ │
│ │ paragraph                                       │ │
│ │ [ Open the app registration ]  (accent button)  │ │
│ │ If the button doesn't open, copy this link: …   │ │  12px fg-3
│ └─────────────────────────────────────────────────┘ │
│ Footer 12/18 fg-3: to whom, why, manage · open     │
└────────────────────────────────────────────────────┘
```

Mechanics: a 100 % outer `<table role="presentation">` with `bgcolor`; an `<!--[if mso]><table width="600">` wrapper so Outlook for Windows gets a fixed 600 px; the inner table `style="width:100%;max-width:600px"` for everyone else. The card is one `<td>` with `bgcolor`, `border` and `border-radius` (Outlook squares the corners; acceptable); its table sets `border-collapse:separate`, because browsers square a bordered cell's corners in a collapsed table. A `<style>` block carries only progressive enhancement: `@media (max-width:480px)` for 16 px gutters, 20/16 px card padding and a full-width button, and the dark overrides in §3.10.

The frame wraps everything in `<div role="article" aria-roledescription="email" aria-label="<subject>" lang="en" dir="ltr">`, after a hidden preheader `<div>`. A kind's template defines `content`, the card's inside, built from the components in §3.14, and may define `preheader`, the inbox preview line; the layout supplies the header, card, footer, `<title>` and `<style>`. The hidden preheader `<div>` is only there when a kind defines one, and ends in invisible padding (`&#847;&zwnj;&nbsp;` repeated) so the inbox preview stops after it; without one, the preview is the email's first lines. html/template drops comments, so Outlook's conditional comments come from Go constants in `layout.go`, which also set 96 DPI and fall back to Segoe UI, not Times New Roman, when the font stack's first font is missing.

### 3.4 Header and the brand mark

Inline SVG doesn't render in Gmail, Outlook or Yahoo, and `data:` URIs are blocked by Gmail web and some Outlook builds. The choices left:

1. **Hosted PNG at `LOOKOUT_PUBLIC_BASE_URL/icon-192.png`.** Already served by nginx. But Lookout is self-hosted and often on a private network, reached over a VPN, so a phone off the VPN shows a broken image, and Outlook for Windows blocks external images from senders not in Safe Senders. Also a tracking-pixel-shaped request per open, which security teams dislike.
2. **CID inline attachment** (`multipart/related` wrapping the `multipart/alternative`, plus an `image/png` part with `Content-ID: <lookout-mark>` and `Content-Disposition: inline`). Renders in Gmail, Outlook (all), Apple Mail and iOS Mail without a download prompt, works offline and on private networks, and adds about 3 KB per message. Graph's MIME `sendMail` limit is 4 MB, so it's negligible. Gmail web doesn't list a CID image that the HTML references as an attachment.
3. **No image.** A typographic tile: a 28 px `<td>` with the mark's colour as its `bgcolor`, `border-radius: 7px`, and a white "L"? Reads as a placeholder rather than the watchtower.

Recommendation: **option 2, with option 3's tile as the fallback.** The `<img src="cid:lookout-mark" width="28" height="28" alt="">` sits inside a 28 px `<td>` whose `bgcolor` is `mark-tile`, with `border-radius:7px`. When the image shows, the tile is hidden under it; when it's blocked, the recipient sees a square in the mark's own colour, and the wordmark beside it carries the brand regardless. The alt is empty because that wordmark already says "Lookout": with `alt="Lookout"` a screen reader says it twice. The PNG is a 56 px (2×) export of `assets/icon.svg`, embedded in the Go binary beside the templates. In dark mode the image keeps its own colours (clients don't invert images) and the fallback tile switches to `mark-tile`'s dark value, the mark's dark `--mark-sky-1`.

As built: `mise run icons` renders `server/internal/notify/templates/mark-56.png` (2,502 bytes, about 2.4 KB) with the same resvg call as the web icons, and the PNG is committed. As an image can't follow the theme, the PNG has a faint pale edge inside the tile's outline, at 16%, so the tile keeps its rounded shape in a dark inbox, where its dark ground would merge with the background; in a light inbox it's barely there (direction.md §7). `render` attaches it to every email as the inline part `lookout-mark` (`image/png`, filename `lookout.png`), and the layout's header shows it with `<img src="cid:lookout-mark" width="28" height="28" alt="">`. `TestEveryEmailCarriesTheMark` checks each sample references it once, with its empty alt, and that it adds under 6 KB to the MIME message (3,899 bytes, about 3.8 KB, in practice: the PNG as base64 with its part headers). `TestMarkIsTheIcon` checks the PNG is 56 × 56.

The header row also shows the Organization name on the right in `fg-3` 12 px, so a person in several Organizations sees which one the email is about before the title.

### 3.5 Buttons

One primary button per email, never two: `{{template "button" (button "Open the app registration" .AppRegistrationURL)}}`, defined in `components.html.tmpl` (§3.14). Bulletproof form: `<table role="presentation"><tr><td bgcolor="#0e5f7d" style="background-color:#0e5f7d;border:1px solid #0e5f7d;border-radius:6px;mso-padding-alt:9px 16px"><a href="…" style="display:inline-block;padding:9px 16px;font-size:14px;line-height:20px;font-weight:600;color:#ffffff;text-decoration:none">Label</a></td></tr></table>`. The `<td>` carries colour and (through `mso-padding-alt`) padding for Outlook; the `<a>` carries padding for everyone else. No VML needed: a square-cornered 34 px button in Outlook is fine. Labels stay verbs from the web app: "Open the app registration", "Open the Rotation binding", "Open the Requests page", "Open your Account page", "Open the connection's settings". The button opens the thing the email is about: an email about one Rotation binding (`heads_up`, `rotated`, `deletion_warning`, `deleted`, `rotation_failed`, `broken_binding`) opens that binding's page, `/o/{org}/app-registrations/{id}/bindings/{bindingId}`, "Open the Rotation binding" (the event's `RotationBindingURL`; one recorded before events carried it opens the app registration's page, labelled so); an email about an app registration as a whole, such as `deleted_in_entra`, opens the app registration's page.

Under it, one 12 px `fg-3` line: "If the button doesn't open, copy this link:" followed by the URL as a link in `link` colour with `overflow-wrap: anywhere` (and `word-break: break-word` for older WebKit), so it moves to its own line before it breaks, and breaks anywhere only when it must. The `button` partial draws both, so a template never writes the line itself. This replaces "Or open this link:", which read as a second call to action.

No secondary or danger buttons in email: anything destructive happens in the app after sign-in.

### 3.6 Status pill equivalents

A pill is a `<td>` (or `<span>` inside running text) with `bgcolor`, tone colours, `border-radius:999px`, `padding:3px 9px`, 11.5/16, 500, `white-space:nowrap`. Outlook for Windows ignores `border-radius` and inline padding on a `<span>`, so pills in Outlook are small rectangles; inside a `<td>` (the eyebrow and the digest count row) they keep their padding. No dot: the text says what the colour says, which satisfies principle 4 without an image.

Tone map (the web app's rule: red for < 7 days, destructive and errors; amber for < 30 days, pending, superseded-awaiting-cleanup; green for Managed, Active, Sent; violet-blue for Lookout's connections; grey for Unmanaged and counts):

| Kind | Pill | Tone |
|---|---|---|
| `heads_up` | `Rotates on 2 Nov 2026` (or `Rotates soon`) | info |
| `rotated` | `Rotated` (`Forced rotation` when forced, the Glossary's term) | success |
| `deletion_warning` | `Deletes on 2 Dec 2026` | warning |
| `deleted` | `Deleted` (`Forced cleanup` when forced, `Already gone` when `AlreadyGone`) | neutral |
| `expiry_warning` | `Expires in N days` | warning, danger when < 7 days |
| `expired` | `Expired` | danger |
| `rotation_failed` | `Failing · 3 attempts` | danger |
| `broken_binding` | `Broken` | danger |
| `deleted_in_entra` | `Deleted in Entra · bindings paused` | danger, as the web's app registration pill |
| `connection_rotated` | `Rotated` | success |
| `connection_rotation_failed` | `Failing · 2 attempts`; `Failing` when it's stuck, since Lookout then makes no attempts | danger |
| `connection_expiry_warning` | `Expires in N days` / `Expired` | warning / danger |
| `connection_expiry_unknown` | `Expiry unknown` | warning |
| `check_failing` | `Failing` | danger |
| `check_recovered` | `Healthy` (the web's health pill) | success |
| `claim_request_submitted` | `Request pending`; `Requests pending` for a bulk Request's one email | accent |
| `claim_request_decided` | `Approved` / `Denied` | success / neutral |
| `membership_request_submitted` | `Request pending` | accent |
| `membership_request_decided` | `Approved` / `Denied` | success / neutral |
| `app_registration_transferred` | `Transferred` | accent |
| `transfer_request_submitted` | `Transfer pending` | accent |
| `transfer_request_decided` | `Declined` / `Cancelled` | neutral |
| `invitation` | `Invitation` | accent |
| `mail_connection_test` | `Test email` | info |
| `extra_address_added` | `Extra address` | info |
| digests | `Daily digest` / `Weekly digest` / `Monthly digest`; a count pill per count of a section, by its label: Rotations success; Cleanups and Orphaned client secrets deleted neutral; Rotation failures, Expired client secrets, Broken bindings and Deleted in Entra danger; Unmanaged client secrets expiring and Orphaned client secrets found warning; Scheduled rotations info; any other label neutral (`digestCountTones` in `digest.go`) | neutral |

"Expires in N days" needs a reference time, so `render(kind, raw, to, baseURL, now)` takes one: the Deliverer passes `time.Now()` when it sends, and tests a fixed clock. Templates read it through two funcs: `expiryPill .ExpiresAt` makes the pill, with the web app's wording and rounding ("Expires in 12 days", "Expires in 36 hours" under two days, "Expired") and its tone (danger once expired or under 7 days by the days it shows, so "Expires in 7 days" is never danger; warning otherwise), and `daysUntil .ExpiresAt` is the whole days to a time. A template run without render's clock fails rather than counting from year one.

### 3.7 Definition table, callouts and the digest list

- **Definition table** (client secret facts, binding facts): a real data table on `surface-2` with a 10 px radius and 1 px border, `<th scope="row">` labels in 12 px 500 `fg-3` on the values' 20 px line, so label and value share a baseline, values 14/20 `fg`, IDs in mono 13 px with `word-break: break-all`, vault URIs in mono 13 px with `overflow-wrap: anywhere` (and `word-break: break-word`), so they break at a hyphen or a dot where they can rather than mid-word, a hidden `<caption>`. Rows for the lifecycle emails: Client secret, Key ID, Hint, Expires, Writes to (Key Vault secret name over its vault URI). Rotated: New key ID, Expires, Superseded key ID, Superseded works until, Writes to. This replaces the bare `<code>` vault URIs in running copy.
- **Several app registrations**, in the one email a bulk action sends for its rows' events of one kind to the same people (`bulk-actions.md` §8.7; `notify.Recorder.SendHeld`): a definition row for each, labelled "App registration", the first 20 by name (`nameRows`), then, under the table, a `detail` line for the rest, "…and 14 more" (in the text part, a line under the list). Its title, subject and lede count them, "The Payments Team wants to claim 26 app registrations", with digits grouped ("2,000"), and it links to the Requests page rather than to one app registration. One event alone goes as the email for one.
- **Callouts** for what to do, `Justification` and `Reason`: a `<td>` with tone `bgcolor`, 10 px radius, 12/14 px padding, no border, an optional 13/18 600 title line and a 14/20 `white-space: pre-wrap` body, in the tone's `-soft-fg`. Each line break of the body is also a `<br>`, because Outlook for Windows ignores `white-space`. A command, such as the orphan's `az ad app credential delete …`, is a line of its own in the mono stack, 13/20, so it never wraps in proportional type. A Needs attention email has one, titled **What to do**, in its pill's tone, after its table: the action, or Lookout's error text when there is one, which already ends with the remedy, first; then at most one closing line ("Lookout keeps trying."). Neutral for a person's justification or an admin's reason (its body in `fg`, since it quotes a person).
- **Digest**: a summary, the same size however busy the period was: it never lists events one by one (#181). Its subject is its cadence (Daily, Weekly or Monthly) and title, then how many things need attention, the one count a reader acts on: "Weekly Team digest for Payments: 2 need attention" ("1 needs attention", "nothing needs attention"); the other counts are in the preheader ("Needs attention: 2. Since the last digest: Rotations 3 · …. Coming up: …."), and a digest recorded before digests had Needs attention keeps the counts it had ("…: 5 since the last digest, 2 coming up"; `digestSubject` in `digest.go`). It has no lede: the sections' headings say what's in it. Under its title, a `muted` line says when Lookout built it, in the digest's time zone, "As of Mon 16 Nov, 09:48 GMT" (`DigestData.BuiltAt`; in the text part, the line under the eyebrow's), since Needs attention is the state then and a digest sent now covers until then; a digest recorded before digests had `builtAt` has no such line. Three sections, each an `h2` left with an aside right in `fg-3` 12 px, which drops under the heading under 480 px. **Needs attention** comes first: what needs someone now, as the state is when the digest is built (failing, Broken and paused Rotation bindings, unmanaged client secrets that have expired or expire by the next digest, orphaned client secrets still in Entra (left there under Report only, or that Lookout couldn't delete under Delete), and, in an Organization admin's Organization digest, Entra, Mail and Key Vault connection problems), at most 5 lines (`MaxAttentionItems`), most severe first, then soonest, in an item table: `When` ("Since Sun 15 Nov", "Expired Fri 13 Nov", "Expires Fri 20 Nov"; 12/18 `fg-3`, nowrap, 112 px) and the line (`What` 14/20 600, in `danger` for all but an expiring or orphaned client secret, so Deleted in Entra is too, as its email's pill · the app registration or connection as a link (a row about a Rotation binding, Broken, failing or paused, opens the app registration's page on that binding, `?binding=<id>`, since a digest lists several things; a row about a connection or a Registered vault opens its own page: an Entra connection's Entra tenant's, a Key Vault connection's or the vault's, or the Email page for the Mail connection; and an Entra connection's "No Key Vault token", which its page doesn't show, the Key Vaults page) · its Team in `fg-2` in an Organization digest, then a few words of `Detail` 13/18 `fg-2`, such as the Key Vault secret), 1 px `border` rules between rows; then "And 3 more." and a link to the best filtered list, "Open the Payments Team's app registrations" or "Open the master list", or "Open the Entra tenants page" when only connection problems are left out, and ", and the Entra tenants page, for connection problems" too when both are. When those left out are only Key Vault connections', it's "Open the Key Vault connections" and ", and the Key Vault connections, for their problems" instead, and when only the Mail connection's, its tab. Connection problems rank on the same scale as the rest: a sync that fails, a connection that can't sync ("Can’t sync (Write mode Insufficient)"), a Registered vault or Key Vault connection whose checks fail ("Failing", with the cause in a word for a vault: "Failing (unreachable)"), a client secret Lookout can't read or that has expired, and a failing self-rotation alongside a Broken binding; an orphaned client secret still on a connection's app registration, under either Orphan handling, with the other orphaned client secrets ("Orphaned client secret", "Entra connection, Lookout: contoso-connection 2026-11-14, still in Entra", naming the client secret by its display name, or its key ID); and a connection client secret that only expires soon with the other expiring client secrets, last. When nothing needs attention it says "Nothing needs attention." in `fg-3`. An expired or expiring client secret an exemption is in force on reads "…, exempt" in place of "…, unmanaged"; one whose exemption turns expiry warnings off isn't listed, and a `detail` line under the list says how many were left out, as Needs attention counts them, "Not counted here: 1 exempt client secret, expired or expiring, with expiry warnings off.", then a link, "See all with expiry warnings off", to the master list of all of them, whenever they expire (`hasClientSecretsWithoutExpiryWarnings`), as in the text part (#339, D10). **Since the last digest** and **Coming up before the next digest** ("Due in the next 7 days" when the schedule is off) are count pills in a row, wrapping when they don't fit, each a link, underlined in the pill's own colour, to what it counts: in a Team digest the Team's Activity, and in an Organization admin's Organization digest the audit log, each filtered to the count's action and exactly the digest's period (`?tab=activity&action=rotation_binding.rotated&since=…&until=…`; `since` and `until` are UTC timestamps, so the period opens the same whatever the reader's time zone, where the date pickers' `from` and `to` are whole days in it), and otherwise, and for expiries, which aren't audited, the master list filtered as near as it can be (`claimed`, `hasExpiredUnmanagedClientSecrets`, `hasOrphanedClientSecrets` (which, unlike Needs attention, includes connections' app registrations, as the events it counts do), `bindingState` for Broken and paused bindings, and for what's coming up `expiringWithinDays` with `claimed`, or `unmanagedExpiringWithinDays`); then one link that names where it goes: "See the Payments Team's Activity", "See the audit log", "Open the master list" or "Open the Teams page" (`DigestSection.ListLabel`; "Open Lookout" without one). Each line's name, context and detail are cut with an ellipsis at 120, 80 and 400 characters in the HTML (500, 300 and 2,000 in the text part), and `render` lists only as many lines as keep the HTML within 90 KB, counting the rest as more, so even names of `"` and `&`, which HTML escapes to five times their length, can't make Gmail clip the footer (at 102 KB). A digest whose only news is events Lookout couldn't read has the subject "…: 1 event Lookout couldn't read". An empty count section says "Nothing to report." in `fg-3`, and the note about events Lookout couldn't read follows the section it applies to. That note links where its recipient can see what happened, and only if they can open it: "Check the Payments Team's Activity" in a Team digest, which goes to the Team's members, and "Check the audit log" in an Organization admin's Organization digest; anyone else's says only how many it left out. A digest whose only news is such events is still sent, so the count isn't lost, and so is a scheduled one with nothing to count but something under Needs attention, so what stays wrong keeps showing up; one with nothing to count and nothing needing attention isn't sent. In the text part each section's counts are one line ("Rotations 480 · Cleanups 21 · …"), then a labelled link only for a count that links elsewhere than the section's one "see everything" link ("Expired client secrets:" and its URL), then that link. As built, `newDigestView` in `digest.go` lays a digest out, and `digest.html.tmpl` draws it with the components `section-heading`, `item-table`, `pill-row`, `detail` and `muted` (§3.14). The table is a data table: hidden column headers When and Event (`<th scope="col">`) and a hidden caption, "What needs attention". A Team digest's footer starts with "Change this digest's settings", which opens the Team page's Notifications tab (`?tab=notifications`); an Organization digest's settings are on the Organization's Notifications page, which the footer's "Manage your notifications" opens already.

### 3.8 Footer

Outside the card, 12/18 `fg-3`, two lines:

1. "Lookout sent this to blake@contoso.example through Contoso’s Mail connection because you’re a member of the Payments Team." The address is `render`'s `to`, and the reason the recipient path that reached them: each Resolver tags its recipients with a `Reason`, `Dedupe` keeps the first path's for a person reached by several, and the delivery row records it (`reason`, `reason_team`), so a retry says the same and the Email page's Deliveries tab shows it as a neutral pill. The sentences, in `reason.go` (`Reason.view`, which takes a `footerContext`: the Organization, its Notification contact, the email's group (`GroupOf`) and its group of Organization admin email (`AdminGroupOf`), the Team its members' path reached and whether the recipient is one of its Team owners):
   - Team member: "because you’re a member of the Payments Team", and a stop link first in the links (below) for the email's group, "Stop Routine updates from the Payments Team" ("Stop the Team digest from…", "Stop Needs attention emails from…"). A Team owner reached as a member gets the link too. On Needs attention, theirs says they're a Team owner: "because you’re a Team owner of the Payments Team", with "Stop Needs attention emails from the Payments Team". The Deliverer asks the database whether they're a Team owner as it sends (`IsTeamOwnerAddress`).
   - Team owner (claim and Membership requests): "because you’re a Team owner of the Payments Team".
   - An extra address can't sign in, so its footer says which role can remove it, never a person, since anyone on a distribution list may read it, and links only to "Open Lookout": no "Manage your notifications", stop link or settings link, which would lead to a sign-in it doesn't have. When the Organization has a Notification contact, it ends "…, or write to lookout-admins@contoso.example." and the email has a `List-Unsubscribe` header (§3.13). Its first notice says the same, or, when an Organization admin added a Team's or a Rotation binding's, "because an Organization admin of Contoso added this address…", as its body does.
     - A Team's: "because a Team owner of the Payments Team added this address to the Team’s notifications. To stop these emails, ask a Team owner of the Payments Team to remove it, or write to lookout-admins@contoso.example." Without a contact: "…ask a Team owner of the Payments Team or an Organization admin of Contoso to remove it."
     - A Rotation binding's: "because a Team owner of the Payments Team added this address to this app registration’s Rotation binding", then the same advice. That includes an orphaned client secret reported to it.
     - The Organization digest's: "because an Organization admin of Contoso added this address to the Organization digest. To stop these emails, ask an Organization admin of Contoso to remove it, or write to lookout-admins@contoso.example." Without a contact it ends "…to remove it." Its digest says once, after its sections, "Links open Lookout and need a sign-in.", and has no settings link (`DigestData.ToExtraAddresses`).
     - Organization admin email's (`organization_admin_address`): "because an Organization admin of Contoso added this address to Contoso’s Organization admin email. To stop these emails, ask an Organization admin of Contoso to remove it, or write to lookout-admins@contoso.example." Without a contact it ends "…to remove it." Its bodies are an Organization admin's, with one exception: a claim request names its requester by role, "A member of the Payments Team asked…", with no Requested by row, and in place of the justification says "Who asked, and why, is on the Requests page, which only Organization admins can open." (`ClaimRequestSubmittedData.ToExtraAddress`), since an extra address's email names no person. A mailbox on this list and on a Team's, or a Rotation binding's, gets one email for an event, with that list's footer: Organization admin email's extra addresses resolve last (`OrganizationAdminExtraAddresses`).
   - Subscription: "because one of your Subscriptions matched it". It never says which Subscription or what it matches: a Subscription's rules are its Account's alone, and Teams have none. The Deliveries tab, for Organization admins, says only "Subscription".
   - Organization admin: "because you’re an Organization admin of Contoso", and a stop link first in the links (below) for the email's group of Organization admin email, "Stop Needs attention emails as an Organization admin" ("Stop Routine updates as an Organization admin", "Stop Claim requests as an Organization admin"). It doesn't name the Organization, which the sentence does. An admin who opted out of that group gets the email only by another path, such as a Team they're on, with that path's footer. Organization digest: "because you chose to receive the Organization digest". Invitation: "because this address was invited to join Contoso". Membership request decided: "because you asked to join the Payments Team". Test email: "because an Organization admin sent a test email to this address".
   - A digest someone sent on demand says so, and who (`DigestData.OnDemand`, in `digest.go`): sent to its recipients, the recipient's own reason gains ", and Alex Morgan sent this digest on demand" ("because you’re a member of the Payments Team, and Alex Morgan sent this digest on demand."); sent only to its sender, with no stop link, since no Opt-out stops it, "because you sent this digest to yourself on demand". To an extra address, a Team's or the Organization digest's, it names the sender's role, never their name ("…, and a Team owner sent this digest on demand", or "an Organization admin"; `DigestOnDemand.SentAs`): anyone on a distribution list may read it. A digest whose schedule is off, sent on demand, names no cadence (eyebrow pill "Schedule off", subject "Team digest for Payments: …"), says under its title, in a `muted` line, "This digest’s schedule is off, so no digest is due next.", and heads its second section "Due in the next 7 days" rather than "Coming up before the next digest".
   - A delivery recorded before reasons were, or that a Team's Subscription reached and that was still unsent when Teams stopped having them (migration 00035 cleared those reasons; on one already sent it cleared only the Team's name, so the Deliveries tab still says "Subscription"): "Lookout sent this to blake@contoso.example through Contoso’s Mail connection."
2. Links, in this order (`footerLinks` in `render.go`), each only where it applies:
   - A Team member's stop link, "Stop Routine updates from the Payments Team" (`LOOKOUT_PUBLIC_BASE_URL/o/{orgSlug}/notifications?team={teamId}&stop={digest|routine|attention}`, `StopPath`). It needs a sign-in, which returns to it (a live session goes straight through), and changes nothing by itself: the Notifications page marks the Team's row in From your Teams and asks in a dialog, "Turn off Routine updates from Payments?", with "Turn off" and "Keep getting them", then takes the link out of the URL, so a forwarded email, a mail scanner that follows links or a reload can't turn anything off. A link it can't act on (a group or Team it doesn't know, a Team the reader isn't on, a group already off) says why, on the page, and changes nothing. It's not a signed one-click link: whoever holds an email could use one.
   - An Organization admin's stop link, "Stop Needs attention emails as an Organization admin" (`LOOKOUT_PUBLIC_BASE_URL/o/{orgSlug}/notifications?as=organization-admin&stop={routine|attention|claim_requests}`, `AdminStopPath`). It needs a sign-in, which returns to it, and changes nothing by itself: the Notifications page marks the group's row in its As an Organization admin card and asks, "Turn off Needs attention emails as an Organization admin?", as for a Team member's, and only "Turn off" saves it. A link it can't act on says why and changes nothing: a group it doesn't know, a reader who isn't an Organization admin ("You aren’t an Organization admin of Contoso"), or a group already off (direction.md §3, Switches).
   - The kind's own, such as a Team digest's "Change this digest's settings". It goes here, not in the card.
   - "Manage your notifications" (`LOOKOUT_PUBLIC_BASE_URL/o/{orgSlug}/notifications`, the Notifications page of the email's Organization, with its digests and the recipient's Subscriptions, for a recipient reached as a member; one who may not be a member (an invitee, a test email's recipient) gets `/account#notifications` instead, the Account page's list of every Organization's Notifications page, which also answers to the `#subscriptions` that emails linked to before; an extra address gets none; `ManageNotificationsPath` in `render.go`).
   - "Open Lookout" (`LOOKOUT_PUBLIC_BASE_URL`).

   The worker may run without a base URL; then the footer has only the kind's own link, if any.

| Recipient | Sentence ends | Links |
|---|---|---|
| Team member | "…because you’re a member of the Payments Team." | Stop Routine updates from the Payments Team · Manage your notifications · Open Lookout |
| Team owner, Needs attention | "…because you’re a Team owner of the Payments Team." | Stop Needs attention emails from the Payments Team · Manage your notifications · Open Lookout |
| Organization admin, Needs attention | "…because you’re an Organization admin of Contoso." | Stop Needs attention emails as an Organization admin · Manage your notifications · Open Lookout |
| A Team's extra address | "…added this address to the Team’s notifications. To stop these emails, ask a Team owner of the Payments Team to remove it, or write to lookout-admins@contoso.example." | Open Lookout |
| A Rotation binding's extra address | "…added this address to this app registration’s Rotation binding. To stop these emails, …" | Open Lookout |
| The Organization digest's extra address | "…added this address to the Organization digest. To stop these emails, ask an Organization admin of Contoso to remove it, or write to lookout-admins@contoso.example." | Open Lookout |
| Organization admin email's extra address | "…added this address to Contoso’s Organization admin email. To stop these emails, ask an Organization admin of Contoso to remove it, or write to lookout-admins@contoso.example." | Open Lookout |

The samples show each: `heads_up` (a Team member), `rotation_failed_team_owner`, `check_failing_connection` (an Organization admin, as every Organization admin's sample is), `team_digest_extra_address` and `…_contact`, `rotated_forced` and `rotated_extra_address_contact`, `orphan_reported_extra_address`, `organization_digest_extra_address` and `…_contact`, `check_failing_admin_address`, `claim_request_submitted_admin_address`, and the first notices `extra_address_added`, `extra_address_added_contact` and `extra_address_added_organization_admins`.

### 3.9 Plain-text part

A shared `layout.txt.tmpl` with the same frame as the HTML, so both parts say the same thing in the same order (`testdata/golden/heads_up.txt`):

```
Lookout · Contoso

A client secret of Payroll API rotates on 23 Nov 2026
=====================================================

Rotates on 23 Nov 2026 · Payments Team · Payroll API

Lookout will replace the current client secret on 23 Nov 2026, 09:30 UTC
and write the new value to the Key Vault secret payroll-client-secret.
Anything reading it from there carries on; anything given this value
directly must read it from there before then.

  Client secret  payroll-prod
  Key ID         5f0c0000-0000-4000-8000-000000000001
  Hint           Ab1
  Expires        2 Dec 2026, 09:30 UTC
  Writes to      payroll-client-secret
                 https://contoso-payments.vault.azure.net/

What happens next
-----------------
After the rotation this client secret is superseded: it stays valid
until it expires, on 2 Dec 2026, and Lookout then deletes it. ...

Open the Rotation binding:
https://lookout.contoso.example/o/contoso/app-registrations/0b7c…/bindings/3c2d…

--
Lookout sent this to blake@contoso.example through Contoso’s Mail
connection because you’re a member of the Payments Team.
Stop Routine updates from the Payments Team:
https://lookout.contoso.example/o/contoso/notifications?team=00000000-0000-4000-8000-000000000001&stop=routine
Manage your notifications:
https://lookout.contoso.example/o/contoso/notifications
Open Lookout: https://lookout.contoso.example
```

Each `<kind>.txt.tmpl` defines `title`, the same words as the HTML's `<h1>`, and `body`, which follows the HTML's card: its lede, definition table, callouts, `h2`s and button. The layout frames them: a header, the title underlined with `=`, the HTML's eyebrow as a line, its pill's text then its context ("Failing · Registered vault · Payments prod"; `executeHTML` records the first eyebrow a kind's `content` makes, so both parts say the same status from one source), then any lines a kind's `under-eyebrow` adds (a digest's "As of"), the body, and a footer that says what the HTML's does, in the same order: the sentence, then each link of §3.8 as its label and URL. The body's paragraphs are written one per line, and the layout's `wrap` wraps them at 72 columns, never inside a word, so a URL, key ID or vault URI is never broken, only moved to a line of its own; a wrapped line keeps its indent. `deflist` takes the same `row`s as the HTML's `deftable` and aligns them two spaces in, wrapping values beside their labels, and the layout doesn't wrap its lines again, so a value wider than its column, such as a 60-character Key Vault secret name, stays beside its label; `h2` underlines a heading with `-`. Each button becomes a labelled link: its label and a colon, then the URL on its own line. The `-- ` signature separator, with its trailing space, is the convention clients recognise.

### 3.10 Dark-mode handling

Clients fall into three groups, and the templates need all three:

1. **Honour `prefers-color-scheme`** (Apple Mail, iOS Mail, some Outlook builds). Requires `<meta name="color-scheme" content="light dark">`, `<meta name="supported-color-schemes" content="light dark">` and `:root { color-scheme: light dark }` in `<style>`, then `@media (prefers-color-scheme: dark) { .lo-card { background-color:#141c1a !important } … }` using the dark column of §3.1 on the classes in §3.1's class table. The layout generates these rules from `emailClasses`; nobody writes a dark hex by hand. The prototype shows this working: `shots/proposed/heads_up-600-dark.png`.
2. **Outlook apps and Outlook.com** apply their own inversion unless the email targets their `[data-ogsc]` (text and borders) and `[data-ogsb]` (background) attribute selectors. The layout duplicates the dark rules under those selectors, in a second `<style>` block, so a client that rejects attribute selectors can't take the first block's rules down with them.
3. **Gmail (web, iOS, Android)** ignores both and, on mobile, inverts light colours itself. Design so inversion is tolerable: no pure white body text, no large pure-black areas, soft pills whose inverted result still has contrast, and the brand mark as an image, which inversion leaves alone. Gmail's own adjustment is partial and undocumented, so the figures here take the worst case for hue, a full RGB inversion (each channel 255 − c), with the WCAG 2.x contrast formula: the info pill, `#4a3fa8` on `#ebe9fb`, becomes `#b5c057` on `#141604`, 9.28:1; the accent button's white label on `#0e5f7d` becomes black on a pale peach `#f1a082`, 10.09:1. Gmail does this to everything; the button's colours change, but it stays legible.

Each inline light value sits on an element whose class has a dark rule for the same property and token, so `TestDarkModeCoversEveryColour` can check, element by element, that every inline light hex has its dark counterpart in the block.

### 3.11 Client matrix

| | Outlook Windows classic | New Outlook, Outlook.com, Outlook mobile | Gmail web | Gmail mobile | Apple Mail, iOS Mail |
|---|---|---|---|---|---|
| `<style>` | partial | yes | yes (head only, no `@font-face`) | yes | yes |
| Media queries | no | yes | yes | partial | yes |
| `prefers-color-scheme` | no | partial (`data-ogsc`) | no | no (own inversion) | yes |
| `max-width` on div | no | yes | yes | yes | yes |
| `border-radius` | no | yes | yes | yes | yes |
| Padding on `<a>` | no | yes | yes | yes | yes |
| Inline SVG | no | no | no | no | yes |
| `data:` images | yes | partial | no | no | yes |
| CID images | yes | yes | yes | yes | yes |
| External images | blocked unless safe sender | shown | shown (proxied) | shown | shown (can be blocked) |

Everything in §3.3–3.10 is chosen so the first column degrades to a readable, square-cornered, full-width-in-Outlook email rather than a broken one.

### 3.12 Dates

One format for one-off emails, close to the web app's `16 Nov 2026, 09:46`: `2 Dec 2026, 09:30 UTC` (`date`), `2 Dec 2026` (`day`). Digests keep their time zone, which the eyebrow names once ("times in Europe/London") rather than every line: an item is `Tue 10 Nov, 09:46`, a period `Mon 9 Nov – Mon 16 Nov, 09:46 GMT` (each end with its time when they differ, and with its own zone when the clocks changed in between), the next digest `Until Mon 23 Nov, 09:46 GMT`, and when it was built `As of Mon 16 Nov, 09:48 GMT`; a date outside the year the period ends in shows its year. Subjects use `day`. `date` and `day` are template funcs in `render.go`, shared by the subject, text and HTML templates; `digestClock` in `digest.go` writes a digest's times. Text a digest's items quote, such as a Restore by day, uses `day`'s format.

### 3.13 Headers and MIME

- `From: "Lookout" <mailbox>` (display name on the address; the mailbox stays the Mail connection's sender). Consider `"Lookout (Contoso)"` when a sender serves several Organizations; the Organization is also in the header row and the subject context.
- `Auto-Submitted: auto-generated` and `X-Auto-Response-Suppress: OOF, AutoReply` on every message, so out-of-office and auto-replies don't bounce into the shared mailbox.
- `List-Unsubscribe`, on an extra address's email only, and only while the Organization has a Notification contact: a `mailto:` of the contact whose subject asks to remove the address, `List-Unsubscribe: <mailto:lookout-admins@contoso.example?subject=Remove%20it-stakeholders%40contoso.example%20from%20the%20Payments%20Team%27s%20notifications>`. The subject names where it was added: "the Payments Team's notifications", "a Rotation binding of Payroll API", "Contoso's Organization digest" or "Contoso's Organization admin email". Outlook and Gmail then show an Unsubscribe control that drafts that message to a person, who removes it. There's no `List-Unsubscribe-Post` (RFC 8058, one-click): any reader of a distribution list, or a mail scanner, could use it, and it would need an unauthenticated endpoint. Members have the footer's stop link instead (§3.8). `Reason.listUnsubscribe` in `reason.go` writes it, percent-encoding every byte but an unreserved one, so no CR, LF, space, `<`, `>` or `,` from the address, Team or Organization can end it, and drops the subject if it would make the line longer than 900 characters; `Compose` refuses one that isn't a single `mailto:` of printable ASCII without those characters.
- `multipart/related` (HTML + the mark) inside `multipart/alternative`? No: the correct nesting is `multipart/related` on the outside with the `multipart/alternative` as its first part and the image second, so text-only clients still see the text part.
- Subjects stay as they are (they're good), except `heads_up` text's title should match the subject's day. A subject that names a Rotation binding names it vault first, as the app does (#502): "Rotated: Payroll API → contoso-prod / payroll-client-secret", by its Registered vault's name, or else its vault URI's host (`binding` in `render.go`); a recipient who may not know which vault it's on, such as a Subscriber outside its Team, gets the host (`mayKnowVault`, ADR-0013). Titles name the app registration, not the binding, and the body's Writes to row names the vault already.

As built, in `server/internal/mail`: `Compose` writes the display name from `Connection.DisplayName`, which defaults to `Lookout` (`DefaultDisplayName`); the Mail connection has no setting for it yet. Whitespace and line breaks in a name collapse to single spaces, so a name can't add headers, and a non-ASCII name is RFC 2047-encoded. `Message.Inline` holds the inline parts; without any, the body is the same `multipart/alternative` as before, byte for byte. With some, the body is `multipart/related; type="multipart/alternative"`, and each inline part follows with `Content-ID: <id>`, `Content-Disposition: inline; filename=…` and base64 in 76-character lines. `testdata/alternative.eml` and `testdata/related.eml` are its golden files; after changing `Compose`, run `go test ./internal/mail -update` and review the diff. The Fake mailer keeps each message's inline parts and composed MIME, so tests can assert both.

What Graph's `sendMail` allows. Lookout sends in MIME format: the request body is `Compose`'s message, base64-encoded, with `Content-Type: text/plain`, so the headers and parts above are the ones Exchange receives. The JSON format couldn't send them all: its `internetMessageHeaders` only takes custom headers named `x-…`, so `Auto-Submitted` is out of its reach, and an inline image there is a `fileAttachment` with `isInline` and `contentId`. A request is limited to 4 MB, far above the mark's 3.8 KB. Three things only a real send can show, and the PR's Outlook and Gmail screenshots record: whether Exchange keeps the `From` display name or replaces it with the sender mailbox's own, whether the mark shows inline in each client without being listed as an attachment, and whether Exchange keeps `List-Unsubscribe`, as it keeps `Auto-Submitted`. The last isn't verified yet: `TestGraphSendsTheMarkAndHeaders` checks it's in the MIME Lookout gives `sendMail`, and if Exchange dropped it, the footer would still say whom to write to.

### 3.14 Components

The partials in `templates/components.html.tmpl`, which every kind's HTML is parsed with. A kind's `content` is built from them, so it carries no styles of its own. Each takes one argument, made by a func that checks it: an unknown tone or row kind fails the render, rather than sending an unstyled email. Every value is printed as text, or through html/template's URL filter in an `href`, so names people or Entra chose are escaped. The markup below is what they render, in light; each colour sits on the class that switches it to dark (§3.10). `mail_connection_test` is the reference kind that uses them; `component_<name>.html` in `testdata/golden` shows every variant of each.

**Eyebrow**, the line above the title: `{{template "eyebrow" (eyebrow (pill "info" "Rotates on 2 Nov 2026") "Payments Team · Payroll API")}}`. The context may be `""`. The pill sits in a table of its own, so it keeps its height when a long context wraps beside it on a phone.

```html
<table role="presentation" cellpadding="0" cellspacing="0" border="0" style="margin:0 0 10px;border-collapse:separate;">
  <tr>
    <td valign="top">
      <table role="presentation" cellpadding="0" cellspacing="0" border="0" style="border-collapse:separate;">
        <tr>
          <td class="lo-pill-info" style="background-color:#ebe9fb;color:#4a3fa8;border-radius:999px;padding:3px 9px;mso-padding-alt:3px 9px;font-size:11.5px;line-height:16px;mso-line-height-rule:exactly;font-weight:500;white-space:nowrap;" bgcolor="#ebe9fb">Rotates on 2 Nov 2026</td>
        </tr>
      </table>
    </td>
    <td valign="top" class="lo-fg3" style="padding:3px 0 0 10px;font-size:12px;line-height:16px;font-weight:500;color:#62706b;">Payments Team · Payroll API</td>
  </tr>
</table>
```

**Pill**: `(pill "<tone>" "Text")`, or `(expiryPill .ExpiresAt)` (§3.6). As a cell, `{{template "pill-td" …}}` is the innermost `<td>` above, for the eyebrow and a digest's count row, and a pill with a `URL` links its text, underlined in the pill's own colour, as a digest's counts do; Outlook for Windows keeps its padding and squares its corners. Inline, `{{template "pill" …}}` is a `<span>`; Outlook for Windows ignores its padding and radius, so it shows as a tight rectangle of colour:

```html
<span class="lo-pill-warning" style="display:inline-block;background-color:#fbeebb;color:#8a5700;border-radius:999px;padding:3px 9px;font-size:11.5px;line-height:16px;font-weight:500;white-space:nowrap;">Expires in 12 days</span>
```

**Title, lede and section heading**: `{{template "title" "…"}}`, `{{template "lede" "…"}}`, `{{template "h2" "…"}}`. The title is one sentence with the subject's facts, its date included: "A client secret of Payroll API rotates on 23 Nov 2026", never "soon" when the date is known. The lede, at most two sentences, says what it means for the reader and whether and by when to act ("The superseded client secret works until **2 Dec 2026, 09:30 UTC**: before then, make sure everything reads the new value"), and doesn't name again what the eyebrow says, the Team and app registration or the connection, or a connection's app registration, which its table gives. A Routine update follows its table with `What happens next`, at most two sentences.

```html
<h1 class="lo-fg" style="margin:0 0 12px;font-size:22px;line-height:28px;font-weight:600;letter-spacing:-0.01em;color:#14201d;">A client secret of Payroll API rotates on 23 Nov 2026</h1>
<p class="lo-fg" style="margin:0 0 16px;font-size:15px;line-height:22px;color:#14201d;">Lookout will rotate …</p>
<h2 class="lo-fg" style="margin:24px 0 6px;font-size:15px;line-height:22px;font-weight:600;color:#14201d;">What happens next</h2>
```

**Note**: `{{template "note" "If you weren’t expecting it, …"}}`, a detail line (§3.2) with space above it, for an aside such as the Invitation's last line under the button.

```html
<p class="lo-fg2" style="margin:16px 0 0;font-size:13px;line-height:18px;color:#4a5753;">If you weren’t expecting it, …</p>
```

**Definition table**: `{{template "deftable" (deftable "Client secret" (row "Client secret" "text" .DisplayName) (row "Key ID" "mono" .KeyID) (row "Writes to" "strong-with-sub" .KeyVaultSecretName .VaultURI))}}`. The caption names the table for screen readers and is hidden by size, not `display:none`, which they skip too. The first and last rows get 10 px of padding outside them, the others 4 px. An optional row is `(and .Hint (row "Hint" "mono" .Hint))`: `and` returns the empty `.Hint` without making the row, and `deftable` leaves an empty argument out (anything else that isn't a row fails the render). An argument may also be a list of rows: `(bindingRows "Rotation binding" .Bindings)` makes a strong-with-sub row per Rotation binding, splitting each `<Key Vault secret name> in <vault URI>` as `deleted_in_entra` carries them.

```html
<table width="100%" cellpadding="0" cellspacing="0" border="0" class="lo-surface2" style="width:100%;margin:0 0 16px;background-color:#eef1f0;border:1px solid #dde3e0;border-radius:10px;border-collapse:separate;" bgcolor="#eef1f0">
  <caption style="font-size:0;line-height:0;max-height:0;overflow:hidden;mso-hide:all;">Client secret</caption>
  <tr>
    <th scope="row" align="left" valign="top" class="lo-fg3" style="width:120px;padding:10px 8px 4px 14px;font-size:12px;line-height:20px;font-weight:500;color:#62706b;text-align:left;word-break:break-word;overflow-wrap:anywhere;">Client secret</th>
    <td valign="top" class="lo-fg" style="padding:10px 14px 4px 0;font-size:14px;line-height:20px;color:#14201d;word-break:break-word;overflow-wrap:anywhere;">payroll-prod</td>
  </tr>
  <tr>
    <th scope="row" …>Key ID</th>
    <td valign="top" class="lo-fg" style="padding:4px 14px 4px 0;font-family:'SF Mono',Menlo,Consolas,'Courier New',monospace;font-size:13px;line-height:20px;color:#14201d;word-break:break-all;">5f0c…</td>
  </tr>
  <tr>
    <th scope="row" …>Writes to</th>
    <td valign="top" class="lo-fg" style="padding:4px 14px 10px 0;font-size:14px;line-height:20px;color:#14201d;word-break:break-word;overflow-wrap:anywhere;"><strong>payroll-client-secret</strong><br><span class="lo-fg2" style="font-family:'SF Mono',Menlo,Consolas,'Courier New',monospace;font-size:13px;line-height:18px;color:#4a5753;word-break:break-word;overflow-wrap:anywhere;">https://contoso-payments.vault.azure.net/</span></td>
  </tr>
</table>
```

**Callout**: `{{template "callout" (callout "danger" "What to do" .Error)}}`; the title may be `""`. The body is one or more parts, each text, which keeps its line breaks, or `(code …)`, a line in the mono stack with 8 px above and below it (none below when it's last): `(callout "warning" "What to do" "Delete it in Entra, for example with the Azure CLI:" (code .Command) "Or ask an Organization admin …")`. A callout without a body, or with an empty code line, fails the render.

```html
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" style="width:100%;margin:0 0 16px;border-collapse:separate;">
  <tr>
    <td class="lo-callout-danger" style="background-color:#fde5e2;color:#7d121b;border-radius:10px;padding:12px 14px;font-size:14px;line-height:20px;word-break:break-word;overflow-wrap:anywhere;" bgcolor="#fde5e2">
      <p style="margin:0 0 4px;font-size:13px;line-height:18px;font-weight:600;">What to do</p>
      <p style="margin:0;white-space:pre-wrap;">Key Vault answered HTTP 403 …<br>Grant it the Key Vault Secrets Officer role …</p>
    </td>
  </tr>
</table>
```

A code line is `<p style="margin:8px 0;font-family:'SF Mono',Menlo,Consolas,'Courier New',monospace;font-size:13px;line-height:20px;word-break:break-all;">az ad app credential delete …</p>` between the paragraphs. A neutral callout's body carries `class="lo-fg"` and `color:#14201d`.

**Section heading**: `{{template "section-heading" (sectionHeading "Since the last digest" "Mon 9 Nov – Mon 16 Nov, 09:46 GMT")}}`, an `h2` with an aside on its right in 12/16 `fg-3`, such as a digest section's period. The aside may be `""`. Under 480 px both cells stack (`lo-stack`, `lo-aside`), so the aside drops under the heading.

**Pill row**: `{{template "pill-row" (pills (pill "success" "Rotations 3") (pill "neutral" "Cleanups 1"))}}`, a digest section's counts. Each pill is a `pill-td` in a table of its own with `align="left"`, so the row wraps onto another line when it doesn't fit; Outlook for Windows ignores the 6 px gaps between them.

**Item table**: `{{template "item-table" (itemTable "What needs attention" (item "Since Sun 15 Nov" "Rotation failing" "Payroll API" .URL "Payments Team" "Key Vault secret payroll-client-secret") (danger (item …)))}}`, a digest's Needs attention (§3.7). `item` takes when, what, the app registration's name, its URL (a link where it's set), its context (`""` for none) and the detail; `danger` shows What in `danger`; an argument may also be a list of rows. A data table with hidden `<th scope="col">` headers When and Event and a hidden caption; `lo-rule` switches its rules. Under 480 px the When cell stacks above the event and drops its rule (`lo-when`, `lo-event`), so a row keeps one.

```html
<tr>
  <td valign="top" class="lo-when lo-fg3 lo-rule" style="width:112px;padding:11px 10px 10px 0;border-bottom:1px solid #dde3e0;font-size:12px;line-height:18px;color:#62706b;white-space:nowrap;">Sun 15 Nov, 07:46</td>
  <td valign="top" class="lo-event lo-fg lo-rule" style="padding:10px 0;border-bottom:1px solid #dde3e0;font-size:14px;line-height:20px;color:#14201d;…"><strong class="lo-danger" style="color:#a61b26;">Rotation failed</strong> · <a class="lo-link" href="…" style="color:#0c5673;text-decoration:underline;">Ledger Export</a><br><span class="lo-fg2" style="font-size:13px;line-height:18px;color:#4a5753;">Key Vault answered …</span></td>
</tr>
```

**Detail and muted lines**: `{{template "detail" (rich "26 more aren’t listed here. " (link "Open the master list" .ListURL) ".")}}` is a 13/18 line in `fg-2`, such as the link under a table; `{{template "muted" "Nothing to report."}}` the same in `fg-3`, for what isn't there or an aside about a section. Both, like `lede`, take text or `(rich …)`, whose `(link "text" .URL)` part is a link in `link` colour, or plain text when the URL is empty.

**Button**: `{{template "button" (button "Open the app registration" .AppRegistrationURL)}}` (§3.5). Under 480 px it fills the card's width.

```html
<table role="presentation" cellpadding="0" cellspacing="0" border="0" class="lo-btn-table" style="margin:24px 0 12px;border-collapse:separate;">
  <tr>
    <td align="center" class="lo-btn" style="background-color:#0e5f7d;border:1px solid #0e5f7d;border-radius:6px;mso-padding-alt:9px 16px;" bgcolor="#0e5f7d"><a class="lo-btn-label" href="…" style="display:inline-block;padding:9px 16px;font-size:14px;line-height:20px;font-weight:600;color:#ffffff;text-decoration:none;">Open the app registration</a></td>
  </tr>
</table>
<p class="lo-fg3" style="margin:0;font-size:12px;line-height:18px;color:#62706b;">If the button doesn’t open, copy this link: <a class="lo-link" href="…" style="color:#0c5673;text-decoration:underline;word-break:break-word;overflow-wrap:anywhere;">https://lookout.contoso.example/…</a></p>
```

**Preheader**: a kind defines it rather than calling it: `{{define "preheader"}}It arrived, so Lookout can send notification email through the Mail connection of {{.OrganizationName}}.{{end}}`. It's what an inbox shows after the subject, so it doesn't repeat it: a verdict first, in a few words that fit the 40 or so characters a desktop list shows and that are true for every reader ("Restart apps by 2 Dec 2026", "Fix before 18 Nov 2026", "Act before 21 Nov 2026", "Repair it now", "Old value no longer works"; "Nothing to do" only where nobody can be affected, as when Lookout rotates its own connection's client secret), then the Team ("Payments Team"), the connection as its eyebrow frames it ("Entra connection · Contoso"), or the app registration when no Team claims it, then a sentence of detail: "Rotates on 23 Nov 2026 · Payments Team. Anything given the value directly must read the Key Vault secret payroll-client-secret before then." A verdict with a deadline says its day, and the time too on the day itself (`deadline`). The layout puts it first in the body (§3.3):

```html
<div aria-hidden="true" style="display:none;max-height:0;max-width:0;overflow:hidden;mso-hide:all;font-size:1px;line-height:1px;">It arrived, …&#847;&zwnj;&nbsp;&#847;&zwnj;&nbsp;…</div>
```

## 4. Template-by-template fix list

All HTML templates: adopt the layout frame (§3.3), header (§3.4), footer (§3.8), button (§3.5), tokens (§3.1), type (§3.2), dark block (§3.10), `<title>` from the subject, a preheader from the lede, dates (§3.12). Then per kind:

| Kind | Fixes |
|---|---|
| `layout.html.tmpl` | Rewrite as the table frame; add `<title>`, `color-scheme` metas, `<style>` with mobile and dark rules, `role="article"` wrapper, preheader slot, header row with CID mark + wordmark + Organization, footer with recipient, reason, links. Content templates stop declaring their own `<h1>` styles and call `{{template "title" …}}`-style partials. |
| `heads_up` | Preheader "Rotates on 23 Nov 2026 · Payments Team. …" ("Rotates soon" without a date); pill `Rotates on …` (info); title "A client secret of Payroll API rotates on 23 Nov 2026" ("soon" only without a date); the lede says when Lookout replaces it, into which Key Vault secret, and that anything given the value directly must read it from there before then; definition table with Writes to; "What happens next" as `h2`: it stays valid, superseded, until it expires, and Lookout emails again once it has rotated. With a grace period, it says when Lookout then deletes it. |
| `deletion_warning` | Preheader "Old value deleted on 2 Dec 2026 · Payments Team. …"; pill `Deletes on …` (warning); title "… is deleted on 2 Dec 2026"; the lede says when, and that anything still using it must read the Key Vault secret before then; definition table; `h2` "What happens next": the cleanup deletes it, and emails. With a grace period, expiry and deletion are different days, so it says both: preheader "Old value expires on 2 Dec 2026", pill `Expires on …`, title and subject "… expires on 2 Dec 2026", a lede with when it expires, when Lookout deletes it and that it stops working when it expires, and a "Deleted" row. |
| `deleted` | Preheader "Old value no longer works · Payments Team. …"; pill `Deleted` / `Forced cleanup` / `Already gone` (neutral), and a forced one's lede starts "Someone forced a cleanup"; the lede says that anything still using it can't sign in and must read the Key Vault secret; definition table (Expiry optional); `h2` "What happens next": "Lookout changed nothing else: the Rotation binding and its other client secrets are as they were.", true of a forced cleanup of a Broken binding's too. Deleted after a grace period, the lede says when it expired and that the grace period has passed, or, forced during it, that Lookout didn't wait for it. |
| `rotated` | Preheader by what the superseded client secret's expiry means: "Restart apps by 2 Dec 2026", "Restart apps before the old value expires" without its date, "Restart apps now" once it has expired, "New value in Key Vault" with none, then " · Payments Team. " and where the new value is; pill `Rotated` / `Forced rotation` (success), and a forced one's lede starts "Someone forced a rotation"; the lede says where the new value is and until when the superseded one works, and to restart, before then, anything that reads it only when it starts; definition table: New key ID, Expires, Superseded key ID, Superseded works until, or Superseded expired, Writes to. What happens next says what cleanup does with the superseded client secret: deletes it once it expires, or, with a grace period, on a date after it, or, when Lookout doesn't know when it expires, leaves it until someone cleans it up from the Rotation binding, since cleanup deletes only what has expired or what someone forced; and that anything given its value directly must switch: before it expires, or, without a date, to the new value. It never promises a Deletion warning, which a superseded client secret that expires sooner than the offset never gets. |
| `expiry_warning` | Preheader "Act before 21 Nov 2026 · Payments Team. …" (the app registration's name when unclaimed); pill `Expires in N days` (warning / danger under 7); title "… expires on 21 Nov 2026"; the lede says that Lookout won't replace it and when anything using it stops signing in; definition table; "What to do" callout in the pill's tone: who can create a Rotation binding for it or replace it, claimed or unclaimed. For an exempt client secret, the title and lede say "exempt" in place of "unmanaged" ("An exempt client secret of … expires on …", "it’s exempt from management"), the preheader says to replace it in Entra, and What to do says to replace it in Entra before then, or, if Lookout should rotate it after all, that a Team owner can remove its exemption and create a Rotation binding; its table has one more row, Exempt: its exemption's reason in quotes and since when it was set ("“Rotated by hand.”, since 12 Nov 2026"), never who set it, as it may reach a Team's extra addresses. One whose exemption turns expiry warnings off gets no email at all (#339). |
| `expired` | Preheader "Remove it in Entra · Payments Team. …"; pill `Expired` (danger); the lede says when it expired, so anything using it can't sign in; definition table; danger "What to do" callout: remove it in Entra once nothing uses it, as Lookout never deletes unmanaged client secrets. For an exempt client secret, "exempt" in place of "unmanaged" in the title, preheader and What to do ("Lookout never deletes an exempt client secret"), the same Exempt row as `expiry_warning`'s, and no email at all with expiry warnings off. |
| `orphan_reported` | Preheader "Delete it in Entra · Payments Team. …" (the app registration's name when no Team claims it); pill `Orphaned · left in Entra` (warning); title "An orphaned client secret was left on Payroll API"; the lede says what it is and that Orphan handling Report only left it, without another email; definition table; warning "What to do" callout: delete it in Entra, with the Azure CLI command as a mono line, or ask an Organization admin to set Orphan handling to Delete. |
| `rotation_failed` | Preheader "Fix before 18 Nov 2026 · Payments Team. 3 attempts in a row have failed; …" ("Fix now" once the current client secret has expired, "Fix it; Lookout keeps trying" when its expiry isn't known); pill `Failing · 3 attempts` (danger); the lede says why the binding is failing, by how many attempts or because the current client secret expires within three days, and until when that keeps working: "Fix this before then"; definition table: Writes to, Current client secret expires; danger "What to do" callout for `.Error`; closing line "Lookout keeps trying. Once it’s fixed, force a rotation from the Rotation binding." Text part: label the URL. |
| `broken_binding` | Preheader "Repair it now · Payments Team. …"; pill `Broken` (danger); the lede says that its current client secret is gone from Entra, so the Key Vault secret's value no longer works, and that Lookout has stopped it until a Team owner repairs it; definition table: Writes to, Missing key ID; danger "What to do" callout: from the Rotation binding, force a rotation or adopt another client secret. |
| `deleted_in_entra` | Preheader "Restore by 16 Dec 2026 · Payments Team. …"; pill `Deleted in Entra · bindings paused` (danger); the lede says its bindings are paused and the restore deadline; the bindings list as a definition table (one row per binding, Key Vault secret over vault URI); "Restore by" row; danger "What to do" callout: restore it in Entra before then. |
| `connection_rotated` | Preheader "Nothing to do · Entra connection · Contoso · …", as Lookout uses the new client secret itself; pill `Rotated` (success); eyebrow the connection's kind and name, as every email about a connection frames it: "Entra connection · Contoso", "Key Vault connection · Vault writer", "Mail connection" (`ConnectionData.Context`); the lede says that Lookout uses it and when it expires, and leaves the app registration to the table; definition table: Connection, App registration, New key ID, Expires, Superseded key ID. Its button opens the connection's own page, labelled as the connection family's: "Open the Entra connection" (its Entra tenant's page, `/o/<slug>/entra-tenants/<tenant ID>`), "Open the Key Vault connection" (`/o/<slug>/key-vaults/connections/<id>`) or "Open the Mail connection" (the Email page, where it is) (`ConnectionData.Open` and `SettingsURL`, set by `selfrotation`), as every connection email's is. An event recorded before connections had pages keeps the URL it was recorded with (the Entra tenants list, the Email page, or the Connections tab's `#<id>`, which opens the Key Vault connection's page) and says "Open the connection’s settings" (`ConnectionData.OpenLabel`). |
| `connection_rotation_failed` | Subject `Self-rotation failed: <connection>`, so it can't be taken for a binding's `Rotation failed: …`; preheader leads with a short verdict, then the connection as its eyebrow frames it, then what the deadline means and what happened: "Fix before 2 Dec 2026 · Key Vault connection · Vault writer · Then the connection stops working: Lookout couldn’t rotate its client secret and still uses the one it has." ("Fix it; Lookout keeps trying · …" if the expiry isn't known, "Fix it; Lookout can’t rotate until you do · …" if it's stuck too; "Fix now · Mail connection · The connection stopped working on 16 Nov 2026: its client secret expired and Lookout couldn’t rotate it." once expired), so the verdict and the name fit a desktop list's preview; with the time too on the day it expires. Pill `Failing · N attempts` (danger), or `Failing` when it's stuck, since Lookout then makes no attempts; eyebrow as `connection_rotated`'s. The lede says what's true now: "Lookout couldn’t rotate its client secret: 2 attempts in a row have failed. The client secret it uses keeps working until **18 Nov 2026, 09:46 UTC**; fix this before then.", or, once it has expired, "Lookout couldn’t rotate its client secret, and the one it uses expired on **…**, so the connection has stopped working. Fix this now.", whose table row then says "Expired" rather than "Current client secret expires"; a stuck one opens "Lookout couldn’t finish rotating its client secret or remove the new one", without a count of attempts, and leaves what it waits for to the preheader and the closing line. The date is the stored client secret's only when Lookout knows it: when several client secrets share its hint, the email gives no date, as when the expiry isn't known, rather than the soonest of theirs (`knownExpiry` in `selfrotation`). Danger "What to do" callout for `.Error`; one closing line, "Lookout keeps trying.", or, stuck, "Once it can write there again, Lookout finishes the rotation on its own.", since a stuck rotation makes no attempts until Lookout may write to the app registration, and then its next run finishes it; the button as `connection_rotated`'s; label the URL in text. |
| `connection_expiry_warning` | Preheader "Act before 2 Dec 2026 · Entra connection · Contoso · …", or "Enter a new client secret · …" once it has expired, saying "Self-rotation is off" only when an Organization admin turned it off (`SelfRotationOff`); pill `Expires in N days` / `Expired`; eyebrow as `connection_rotated`'s; title "… expires on 2 Dec 2026" / "has expired"; the lede says when, that Lookout isn't rotating it, and that it can't use the connection after; "What to do" callout in the pill's tone, the action first ("Turn on self-rotation, or enter a new client secret before 2 Dec 2026." when it's off, "Enter a new client secret before 2 Dec 2026, or fix what stops Lookout rotating it." otherwise, "Enter a new client secret." once expired), then `.Reason`; the button as `connection_rotated`'s. |
| `connection_expiry_unknown` | Preheader "Fix it; Lookout can’t rotate it · Mail connection · …"; pill `Expiry unknown` (warning); eyebrow as `connection_rotated`'s; Connection and App registration rows when it has an app registration; warning "What to do" callout for `.Reason`; the button as `connection_rotated`'s. |
| `check_failing` | (#255, #263, after this review.) Needs attention's shape. Pill `Failing` (danger), eyebrow "Registered vault · Payments prod", or "Key Vault connection · …", or "Entra connection · Contoso"; the lede says what's wrong and what that stops (the cause's `Summary`, then `Stops`); definition table: Vault, Connection or Entra tenant, Vault URI and Connection (as its eyebrow frames it, "Key Vault connection · Vault writer"), or Client ID and Registered vaults, Rotation bindings, Failing since, and Last worked when the email waited out the quiet period after a Working again; danger callout "What to do"; the closing line "Lookout keeps checking, and emails you once the vault works again." The preheader is a verdict, the name and what's wrong, joined by " · ". Its button opens the page of what it's about, in the connection family's words (`CheckData.Open` and `URL`): "Open the Registered vault" (`/o/<slug>/key-vaults/<id>`), "Open the Key Vault connection" (`/o/<slug>/key-vaults/connections/<id>`) or "Open the Entra connection" (its Entra tenant's page), except an Entra connection's that's about its Key Vault token, which that page doesn't show: "Open the Key Vaults page" (`/o/<slug>/key-vaults`), which shows the vaults it leaves out of reach. |
| `check_recovered` | (#255, #263.) A Routine update's shape. Pill `Healthy` (success); the lede says when the check passed and after how long of failing, then how it was fixed if Lookout knows; definition table: Vault, Connection or Entra tenant, Vault URI and Connection, Was failing for (what the Failing email said was wrong, in the past), Failing from, Working since; `h2` "What happens next" says that a rotation that's retried writes a new value, when one could have failed. The button is its Failing email's, to the same page in the same words: for an Entra connection, by what it was failing for (the Key Vaults page for its Key Vault token, its "No vaults" email included). An Entra connection that was failing for want of a Key Vault token and reaches no vault any more gets a neutral `No vaults` pill and a one-sentence lede saying its token no longer counts, rather than that it works again. |
| `claim_request_submitted` | Preheader "Decide on the Requests page · Payments Team · Fabrikam Connector. Sam Rivera’s justification is inside."; pill `Request pending` (accent); neutral callout "Justification" quoting Sam Rivera; definition rows: Team, App registration, Requested by. Text: add a title line. To an Organization admin email extra address, it names no one: "A member of the Payments Team asked…", no Requested by row, and a line that who asked, and why, is on the Requests page, in place of the callout (§3.8). |
| `claim_request_decided` | Pill `Approved` (success) / `Denied` (neutral); neutral callout "Reason" when present; text title line. |
| `membership_request_submitted`, `membership_request_decided` | As the claim-request pair, the request's preheader "Decide on the Requests page · Payments Team · Sam Rivera’s message is inside." ("Sam Rivera asked to join." without a message); pill `Request pending` (accent) / `Approved` (success) / `Denied` (neutral); definition rows Team, Requested by; neutral callouts "Message" and "Reason". |
| `app_registration_transferred` | (#408.) One email to each Team's Team owners, outside the Opt-out groups. Subject "payments-api-prod now belongs to Payments"; preheader who transferred it and what went with it; pill `Transferred` (accent), eyebrow the receiving Team and the app registration; the lede says who moved it from which Team to which, with how many Rotation bindings and exemptions, that nothing changed in Entra or Key Vault, and what it means for the reader's Team; the receiving Team's adds a neutral "Settings" callout when bindings now use its defaults ("2 Rotation bindings now use the Payments Team’s defaults."); definition rows From, To, Transferred by; button "Open the app registration". |
| `transfer_request_submitted` | (#408.) To the receiving Team's Team owners, outside the Opt-out groups. Subject "Transfer request: Platform Engineering wants to transfer payments-api-prod to Payments"; preheader "Accept or decline on the Requests page · …"; pill `Transfer pending` (accent), eyebrow the receiving Team and the app registration; the lede says who asked, from which Team, what would go with it, who decides, and that nothing changes until then; definition rows From, To, Requested by; neutral callout "Note" when the sender wrote one; button "Open the Requests page". |
| `transfer_request_decided` | (#408.) To the giving Team's Team owners, when the receiving Team declines it or Lookout cancels it (an acceptance sends `app_registration_transferred`). Subject "Payments declined payments-api-prod", or "Transfer request cancelled: payments-api-prod"; pill `Declined` / `Cancelled` (neutral); the lede says who declined it, or that Lookout cancelled it, and that the giving Team keeps it; neutral callout "Reason" when there is one; button "Open the app registration". |
| `invitation` | Pill `Invitation` (accent); definition rows: Organization, Role ("Organization member" or "Organization admin"), Invited by, Expires; the UPN sentence as its own short paragraph; "If you weren't expecting it…" stays in the footer area of the card. |
| `extra_address_added` | The first notice to a new extra address, sent once (not again to the same address within 24 hours, whether a Team, the Organization digest, Organization admin email or a Rotation binding sent it). Pill `Extra address` (info), with the Team; title "This address was added to the Payments Team’s email"; a lede naming who added it by role (a Team owner of the Team, or an Organization admin), never by name; "It will get:" and a definition table of the groups switched on, the Team digest's row saying its schedule, or "It gets nothing for now"; a note that nobody needs to do anything and that links need a sign-in. For the Organization digest (`ExtraAddressAddedData.List`), the eyebrow says "Organization digest", the title "This address was added to Contoso’s Organization digest", the lede "An Organization admin of Contoso added …", and the table its shared schedule and its version, Member or Admin. For a Rotation binding (`rotation_binding`), the eyebrow says the claiming Team, the title "This address was added to a Rotation binding of payroll-api", the lede names the binding's Key Vault secret and app registration, and the table has its Routine updates and Needs attention rows, as the binding's emails are. For Organization admin email (`organization_admins`), the eyebrow says "Organization admin email", the subject "This address now gets Contoso's Organization admin email from Lookout" and the title "This address now gets Contoso’s Organization admin email", the lede "An Organization admin of Contoso added … to the email Lookout sends to every Organization admin of Contoso.", the table its three groups, Routine updates, Needs attention and Claim requests, each On or Off over what it is, and a line that these emails name connections, Registered vaults, app registrations and Lookout’s errors. Fixed text: the only typed text is the Team's and Organization's names, and, for a Rotation binding, its Key Vault secret name (letters, digits and hyphens) and its app registration's name from Entra, which the binding's own emails show it anyway. |
| `mail_connection_test` | Pill `Test email` (info); keep it short; this is the email admins judge the design by, so it should show the header, a pill, a button ("Open the Mail connection", to the Email page, where it is) and the footer. |
| `digest` (Team and Organization) | §3.7: the subject says how many need attention, the other counts are in the preheader; no lede; "As of" under the title, then Needs attention, then count pills that link to what they count; eyebrow `Weekly digest · Payments Team · times in Europe/London`; period and "Until" on the section header line; "And N more." and a link that names where it goes; "Nothing." becomes "Nothing to report." in `fg-3`; settings link moves to the footer; the Skipped note stays under the section it applies to. Text part gets the same section frame, each count with its link. |
| All `*.txt.tmpl` | Share `layout.txt.tmpl` (§3.9); `wrap`, `deflist` and `h2`; the HTML's title, labelled links, footer. |

## 5. Accessibility

- **Contrast**: every text pair, the button, links, footer, labels and pills among them, is at least 4.5:1 in both themes; §3.1's text pairs table has each ratio, which `TestEmailContrast` checks. Keep the direction's rule that pills carry their meaning in text.
- **`lang` and `dir`**: keep `lang="en"` on `<html>`; add `dir="ltr"`, and repeat `lang` on the `role="article"` wrapper, because some clients drop the `<html>` element. `<title>` = the subject.
- **Headings**: one `<h1>` (the title, now phrased as a sentence, with the status in the pill instead of a "Rotated:" prefix); `<h2>` for "What happens next" and the digest sections; a Needs attention email's "What to do" is its callout's title, not a heading. No heading inside the pill or eyebrow.
- **Tables**: layout tables get `role="presentation"`; the definition table and the digest lists are data tables with `<th scope="row">` or `<th scope="col">` and a visually hidden `<caption>`.
- **Alt text**: the mark's `alt=""`, because the "Lookout" wordmark beside it is text; it is the only image. The fallback tile is decorative (`aria-hidden` isn't needed on a `<td>` background).
- **Link text**: buttons keep their verbs; "Open the master list"; "Manage your notifications"; "Change this digest's settings"; the copyable URL line is introduced by "copy this link:" so the raw URL isn't the only text. Never "here" or "this link" alone.
- **Preheader**: `aria-hidden="true"` and `display:none`, so screen readers don't read it twice.
- **Reduced motion, focus**: not applicable in email; no animation, no GIFs.
- **Plain text** remains the accessible fallback and must carry everything the HTML does, including the footer.

## 6. Prototype notes

`proposed/heads_up.html` and `proposed/team_digest.html` implement §3 by hand with Contoso data; `heads_up_mark_loaded.html` swaps the CID reference for a data URI so the loaded state can be screenshotted. Screenshots in `shots/proposed/`. Observations from them:

- The blocked-mark fallback shows Chromium's broken-image glyph over the orange tile; mail clients show the tile, which is the intended degradation. Keep the tile. (The prototype's `alt="Lookout"` became `alt=""` in review: the wordmark beside it already says it.)
- At 375 px the digest's period line and the section heading compete for one row; the production template should stack them under 480 px (prototype note, not fixed there).
- The `When` cell's `border-bottom` doubles the rule when it stacks on phones; drop the border on `.lo-when` in the mobile block.
- In dark mode, "Rotation failed" in a digest row needs the dark `danger` (`#f87171`); the prototype left it at the light value.

## 7. Decisions

Decided on 17 Nov 2026:

1. Body text is 15 px, one step above the web app's 14 px.
2. The `From` display name is `Lookout`.
3. The footer ships without the "why you got this" line, which follows in its own issue (§3.8, as built since).
4. The expiry pill's tone takes a clock and turns red under 7 days, as on the web.

## 8. Testing

- **Golden files.** `server/internal/notify/samples_test.go` holds the sample set: one sample per kind, plus the variants a kind's templates branch on, rendered for `blake@contoso.example` relative to a fixed clock. `TestGolden` renders each and compares it byte for byte with `testdata/golden/<sample>.{subject.txt,txt,html}`. After changing a template, run `go test ./internal/notify -update` and review the diff. `TestSamplesCoverEveryKind` fails a kind without a sample.
- **Component galleries.** `testdata/components/<name>.html.tmpl` shows every variant of each component in §3.14, every tone included, in the frame, with names HTML must escape. `TestGolden` keeps each in `testdata/golden/component_<name>.html`, and `TestGalleriesCoverEveryComponent` fails a partial without one.
- **Digests.** `TestDigestTemplates` checks a Team and an Organization digest: Needs attention first, periods and times in the time zone, the count pills' tones and links, the link to see everything, the settings link in the footer, escaping and `javascript:` links. `TestDigestAttention` covers "And N more.", the all-clear line and a digest recorded before Needs attention; `TestDigestSeeAll`, `TestDigestSubject` and `TestDigestClock` cover the wording, the subject and the times, `TestDigestAsOf` the "As of" line, and that a digest recorded without `builtAt` renders without it, `TestHostileDigestFits` that values of `"` and `&` as long as anything allows stay within the 90 KB budget, `TestFullDigestFits` that the largest digest stays under 100 KB, so Gmail doesn't clip it, and is about a quiet one's size; in package `digest`, `TestCountsHaveTones` that every count has a tone and `TestSinceLinks` where counts link; and in package `httpapi`, `TestDigestSizeDoesNotGrowWithEvents` that a digest of 500 events is within 5% of one of 5.
- **Samples for review.** `mise run email:samples [dir]` renders the same set and the galleries, through the real `render` and frame, into `dir` (default `email-samples/`, which git ignores), with `index.html`, a gallery page that frames every sample at 600 px with links to its text part and subject. Open it in a browser, light or dark, or send the samples to real mail clients.
- **Visual regression and accessibility.** `mise run test:emails` renders the samples, then Playwright's `emails` project (`web/e2e/emails.spec.ts`) screenshots fifteen of them, which between them show every tone, component and edge case (long names, hostile names, the busiest digest and an all-clear one), at 600 and 375 px, in light and dark, with the mark swapped in for its CID reference, against `web/e2e/__screenshots__/emails.spec.ts/` (about 4 MB, which git keeps for good, so the rest rely on the golden files), and runs axe's `color-contrast`, `heading-order`, `link-name`, `image-alt`, `html-has-lang`, `document-title` and `td-has-header` on every sample, in both schemes; none is relaxed. The browser is the pinned Playwright container's (linux/amd64), locally, where `mise run test:e2e` runs it after the end-to-end tests, and in CI, where the `emails` job runs it, so the baselines match everywhere, and the comparison is strict: a per-pixel `threshold` of 0.1 and at most 50 differing pixels. After a deliberate change, `mise run test:emails --update-snapshots` re-renders them; review the images before committing.
- **Design checks over every sample and gallery.** `TestEmailFrame` (title, colour-scheme metas, style blocks, Outlook wrapper, article wrapper, footer), `TestDarkModeCoversEveryColour`, `TestTextContrast`; and over the sources, `TestLayoutTablesArePresentation`, `TestTemplateHexesAreTokens`, `TestEmailTokensMatchWeb`, `TestEmailTokensMatchDoc` and `TestEmailContrast`.
- **Plain text.** Over every sample: `TestTextSaysWhatTheHTMLSays` finds each URL and key ID of the HTML, links and text, in the text part; `TestTextLinesFit` fails a line over 78 columns that isn't only a URL; `TestTextFrame` checks the header, that the title is the HTML's `<h1>` underlined, that the HTML's eyebrow is the line under it, once, and the footer; `TestTextSurvivesMIME` composes the email and decodes the quoted-printable text part back to the bytes `render` produced. `TestWrapText`, `TestTextDefList` and `TestUnderline` cover the funcs.
- **Reasons.** `TestRecipientReasons` (in `resolvers_test.go`, against Postgres) records each reason through the real resolvers, the first path's for a person on several, and checks both footers say it and nothing a Subscription matches. `TestFootersSayWhy`, `TestFooterWithoutReason` and `TestSampleFootersMatch` check the HTML and text footers say the same sentence and links, escaped in HTML; `TestSamplesCoverEveryReason` that the sample set shows every reason (`sampleReason` in `samples_test.go`). `TestFooterChoice` checks what `Reason.view` says, and whether it links to stop the email, for every reason, for a Team member and a Team owner, for each group, with and without a Notification contact; `TestFooterLinks` the links and their order; `TestExtraAddressesGetNoPersonOrManageLink` that no email that can reach an extra address, the first notices included, names a person or links to "Manage your notifications", a stop link or settings; `TestListUnsubscribe` and `TestListUnsubscribeSurvivesCompose` the header and that no name can add a header through it; and `TestDeliveredFooters` (against Postgres) the footers and header the Deliverer sends, from the Organization's Notification contact and the Team's owners as they are when it sends. In `server/internal/mail`, `TestComposeListUnsubscribe` and `TestComposeRejectsBadListUnsubscribe`.
- **Components.** `TestComponentTones` renders each tone's pill (both forms) and callout and checks each one's text and fill against the text pairs table, in light and dark. `TestExpiryPill` and `TestTemplatesReadRendersClock` cover the clock, `TestComponentArguments` the funcs' checks, `TestComponentsEscape` the escaping and `TestPreheader` the preheader. `TestStatusWordsMatchTheApp` checks pills and terms against the web app's and the Glossary's, `TestSubjectsNameTheTeam` that a sentence subject says "the Payments Team", `TestConnectionFamilyFrame` that every email about a connection frames it as `Kind · Name`, `TestSelfRotationFailedPreheader` and `TestSelfRotationFailedLede` Self-rotation failed's inbox line and its lede by state, `TestPreheaderVerdicts` each sample's verdict and context, `TestNeedsAttentionSaysWhatToDo` that a Needs attention email has one What to do callout in its pill's tone and no other heading, `TestCalloutCodeLine` a callout's mono line, `TestHealthEmailsShape` that Failing has Needs attention's shape and Working again a Routine update's, and `TestCheckTemplates` what's optional in them, `TestRoutineEmailsSayWhatCleanupDoes` that Rotated and Deleted say only what cleanup does, `TestTitlesSayTheDate` that a title says the date its subject gives, and `TestLedesDontRepeatTheEyebrow` that a lede doesn't name again what the eyebrow and the table do.
- **Brand mark and MIME.** `TestEveryEmailCarriesTheMark` and `TestMarkIsTheIcon` (§3.4). In `server/internal/mail`, `TestComposeGolden` compares `Compose`'s output with `testdata/{alternative,related}.eml`, `TestComposeWithInlineParts` parses a message with the mark back with `net/mail` and `mime/multipart`, and `TestGraphSendsTheMarkAndHeaders` checks the base64 body sent to `sendMail` (§3.13). `TestDeliveredEmailCarriesTheMarkAndHeaders` checks what the Deliverer sends, and `web/e2e/mail.spec.ts` checks the same in Mailpit. The samples `mise run email:samples` writes don't carry the mark, so a browser shows the fallback tile.
