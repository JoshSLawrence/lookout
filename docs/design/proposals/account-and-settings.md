# The account menu, the Account page, and the profile photo

**Status: D1 to D5 approved as recommended, and slices 1 and 2 (#337) built.** The profile photo (#341: slices 3 to 5, D6 to D10) is dropped: the owner closed #341 on 1 Dec 2026. Spike for #337 and #341.

**Mockup:** [`account-and-settings/mock.html`](account-and-settings/mock.html). Open it in a browser. It follows the system theme, and has a Light and Dark control. It shows the account block and its menu, the Organization switcher, the Account page, the avatar with and without a photo, the photo's path, and an Entra tenant's Sign-in card.

Code references are `path:line` in this worktree, at `da6a7a07`. A sentence marked *(inference)* is my reasoning, not something I read in the code. What I took from Microsoft's documentation is listed in §8, with what I couldn't confirm.

## 1. Summary

**Recommended, for where settings live (#337):**

1. **The account block becomes two targets**, as the owner suggested: the avatar and name are one link to the Account page, and the three dots stay a button for the menu.
2. **One page, called Account.** Not an Account page and a Settings page. It's relaid as a detail page: a header with the photo and name, what waits on a decision first, then Appearance, then one table of your Organizations, with Profile in the rail.
3. **The Default Organization is set where Organizations are**: "Make default" on that table, and "Make Fabrikam your default" in the Organization switcher. The select goes.
4. **The account menu gains one link**, "Colour scheme", which names the scheme in use and opens the Appearance card. It doesn't gain an Organization list: the switcher at the top of the sidebar stays the one place to switch.
5. **No first-run prompts.** The link, the menu item and the switcher's marker do the finding.

**Recommended, for the profile photo (#341):**

6. **Delegated `User.Read`, used once at sign-in**, as the owner decided. **The sign-in request doesn't change.** `User.Read` is added to the admin-consent link instead, so a tenant's admin approves it once and nobody is ever prompted or blocked. Until then people see their initials.
7. **The photo is held in the API's memory for the session**, served from `/api/v1/me/photo` on the same origin, and cached privately by the browser. Nothing goes in the database.
8. **One size, 120×120.** JPEG or PNG only, 64 KB at most. Anything else, or nothing, is the initials.
9. **The Entra connections get no new permission.** Only the sign-in app registration does.

## 2. Today

| What | Today | Where |
|---|---|---|
| Account block | A circle of initials, the name and an address. None of it is a link. A ghost button beside it opens the menu | `AccountFooter`, `web/src/components/Sidebar.tsx:309` |
| Account menu | Account (a link), Theme (System, Light, Dark), Sign out | `Sidebar.tsx:330` |
| Organization switcher | A button at the top of the sidebar; its menu lists your Organizations and ticks the open one. It doesn't say which is the default | `OrganizationSwitcher`, `Sidebar.tsx:242` |
| Account page | Three cards: Appearance (Theme, Colour scheme); Profile; Organizations (Pending Invitations, the Default Organization as a select, and a Notifications link for each Organization) | `web/src/pages/AccountPage.tsx:41` |
| Sign-in scopes | `openid profile email`, and nothing else | `Scopes`, `server/internal/auth/auth.go:23` |
| The sign-in's access token | Thrown away: only the ID token is read | `Exchange`, `server/internal/auth/entra.go:180` |
| Sessions | A row in Postgres, behind an HttpOnly cookie. 12 hours at most, 2 hours idle | `server/internal/session/session.go:38` |
| CSP | `img-src 'self' data:` for the app. The API answers `default-src 'none'` and `Cache-Control: no-store` | `web/nginx/security-headers.conf`, `server/internal/httpapi/httpapi.go:149` |

Three things make the settings hard to find:

- The largest thing in the corner, the name, does nothing.
- The menu has a theme control, so it looks complete. Nothing in it says there's a colour scheme.
- The Default Organization is a select on the third card of a page people have no reason to open, far from where they switch Organizations.

One thing matters for the photo. **A session is a database row.** So "keep it in the session" means "keep it in the database", which the owner would rather not.

## 3. Where a person's own settings live

### One page or two

| Option | For | Against |
|---|---|---|
| **A. One page, Account, relaid** (recommended) | One place to look, and one link from the corner. Every setting fits on one screen | The page has to order its parts well |
| B. Account and Settings | "Settings" is a word people look for | Account keeps only the Profile card, as the issue says. Two places to guess between |
| C. One page with tabs | Room to grow | There's one standing collection, not two, so the page rules ask for sections, not tabs (`direction.md` §3, Detail page layout) |

**Recommended: A.** The page keeps its name. "Settings" isn't used: an Organization's settings are under Administration, and a second thing called Settings would blur that.

### The Account page (mockup 3)

It's the person's detail page, so it follows the detail page rules.

- **Header.** The avatar at 64px, the name, a `Pill` for Platform operator, and one line: the email. One action group: Sign out, secondary.
- **What waits on a decision comes first.** While there are pending Invitations, an info `Callout` counts them, over a `Table` of them with Accept (primary) and Decline. With none, nothing shows here; today's empty "Pending Invitations" part goes.
- **Appearance**, a `Card`: Theme, then Colour scheme, as now. It's the first card, so the colour scheme is on screen when the page opens. Its anchor is `#appearance`.
- **Your Organizations**, a `Table`, as a collection is a table even of two. A row has the Organization's name as a data link to its Overview, with a neutral `Pill` "Default" on the default one; your role, with your Team owner roles on the line under it; a data link "Notifications" to that Organization's Notifications page; and, on the others, a small "Make default". It replaces three parts of today's page: the Default Organization select, the roles list and the list of Notifications links.
- **Profile**, in the rail: the definition list, as now, with one new line saying where the photo comes from.

The header's description goes. The page rules allow one line about the object, or nothing, and the name and email say it.

### The account block and its menu (mockup 1)

- **The link.** The avatar, name and address are one `Link` to `/account`, shaped like a sidebar item: a fill on hover and focus, `--accent-soft` and `aria-current="page"` while the Account page is open. It isn't underlined, as sidebar items aren't. Its accessible name starts with what it shows, then says what it does, as the Organization switcher's does: "Alex Kim, alex.kim@contoso.example. Open your Account".
- **The button.** The three dots, named "Account menu", as now. It's a separate element beside the link, not inside it, so each takes focus on its own.
- **The menu.** Account; Theme's three radios; a new link, **Colour scheme**, with the scheme's name at its end ("Tidewater"), which opens `/account#appearance`; Sign out. It's a link, not a control, so the rule in `direction.md` §5 holds: the menu doesn't grow with every scheme.
- "Account" stays the first item, though the block now links there too. A menu is where a keyboard or screen reader user looks, and it costs one row.

### The Organization switcher (mockup 2)

- The Default Organization's row ends with "Default", in `--fg-3`.
- While the open Organization isn't the default, a last item under a rule reads "Make Fabrikam your default". One press saves it, with a toast: "Fabrikam is now your Default Organization."
- Someone with one Organization sees neither.

**Why not switch Organizations from the account menu too.** The owner's comment lists it. I recommend against: there'd be two lists to keep in step, the account menu would grow with every Organization, and the switcher is already one press away at the top of the same sidebar (D3).

### How a new person finds them

| Setting | Found by |
|---|---|
| Colour scheme | The menu's "Colour scheme" item beside the theme; the Appearance card, first on the Account page; the block, which now opens that page |
| Default Organization | "Default" in the switcher, and "Make … your default" at the moment someone is in another Organization; the Your Organizations table |
| Emails | The Notifications link on each row of that table; Notifications in the sidebar, as now |

No toast, tour or banner on first sign-in. Lookout is a control room (`direction.md` §1), and each of these settings now sits beside the thing it changes.

## 4. The profile photo

### How Lookout gets a token that can read it

The owner decided: delegated `User.Read`, used at sign-in. What's left is how `User.Read` comes to be granted, because that decides whether sign-in can break.

| Option | What happens | For | Against |
|---|---|---|---|
| **A. Approved by an admin, not asked at sign-in** (recommended) | The sign-in request stays `openid profile email`. The admin-consent link Lookout already offers asks for `User.Read` as well. Where a tenant has approved it, the access token that comes back with the sign-in carries it (§8), and Lookout reads the photo. Where it hasn't, the token doesn't, and Lookout shows initials | Sign-in can't break. Nobody sees a new consent screen. Photos arrive tenant by tenant, with one press by that tenant's admin | A tenant gets no photos until its admin opens the link again. It rests on one behaviour of Entra's that needs checking first (§8) |
| B. Asked at sign-in | `User.Read` is added to the sign-in request | Where people may consent for themselves, they do, once, and need no admin | **Where a tenant doesn't let people consent, sign-in fails** with "Need admin approval" until its admin acts. Everyone else gets a consent screen at their next sign-in. It would have to be a deployment setting, off by default |
| C. A second, silent request after sign-in | Sign in as now, then ask for `User.Read` with `prompt=none` | Can't break sign-in | A second round trip on every sign-in, and it's never granted unless an admin approves anyway |

**Recommended: A.** B is the fallback if the check in slice 3 shows A doesn't work, as an opt-in setting.

ADR-0009 says the sign-in app registration holds only `openid profile email` and has "no data permissions". That needs an amendment: it also holds delegated `User.Read`, which reads the signed-in person's own profile with their own token, and Lookout uses it once, for the photo. Lookout still never asks for `offline_access`, so it gets no refresh token and can't read anything later. An app-only token gets nothing from a delegated permission.

### The fetch

At the callback, after the ID token is checked and the Account is admitted (`signin.finish`, `server/internal/signin/signin.go:268`):

1. If the token response's `scope` doesn't include `User.Read`, stop. Initials.
2. `GET https://graph.microsoft.com/v1.0/me/photos/120x120/$value` with the access token, 2 seconds at most.
3. The access token is dropped as soon as the request returns. It's never stored and never logged.
4. Keep the bytes only if they start as a JPEG or a PNG does, and are 64 KB or less. The response's own `Content-Type` isn't trusted. Graph can describe a missing photo as a 1×1 GIF; that fails the check, which is right.
5. Anything else is "no photo": 404, 403, a timeout, a network error, a type that isn't allowed, too large. **Sign-in never fails or shows an error because of the photo.** One log line records the outcome and the size, never the bytes or Graph's answer.

The fetch runs while the callback does its own work and is given up on at 2 seconds, so a slow Graph adds 2 seconds to a sign-in at worst.

**Size.** One size, 120×120. The sidebar draws it at 30px and the Account header at 64px, so 120 covers both on a dense screen. Graph gives a smaller one when the person uploaded less. At that size a JPEG is a few kilobytes.

### Where it's held

| Option | Survives an API restart | Works with several `api` replicas | In the database | Notes |
|---|---|---|---|---|
| **A. The API's memory, keyed by the session, with the browser's cache in front** (recommended) | No | Only on the replica that handled the sign-in | **No** | Bounded: 64 KB each, and a cap on the whole |
| B. A column on the session's row | Yes | Yes | **Yes**, until the session ends | The simplest to make reliable |
| C. The browser only | Yes | Yes | No | The server would have to hand the bytes to the page inside the sign-in redirect, which has no body the app reads. Not practical without a script on the callback |

**Recommended: A.** It keeps the owner's constraint to the letter. What it costs:

- **A restart** drops every photo held. A browser that already has it keeps showing it from its own cache. One that doesn't shows initials until the next sign-in, at most 12 hours away.
- **Several replicas.** The default is one (`charts/lookout/values.yaml:135`). With more, and no session affinity, the request for the photo can reach a replica that doesn't hold it, and that person sees initials. `docs/self-hosting.md` would say so, as it already says each replica keeps its own rate-limit budgets. Option B is the answer if that matters more than keeping photos out of the database (D7).

How it's kept and served:

- A map from the session's token hash to the bytes, their type and a short key made from their hash. An entry goes at sign-out, when its session would have expired, and when a cap on the total (say 64 MB) pushes out the oldest.
- `GET /api/v1/me` gains `account.photoUrl`: `/api/v1/me/photo?v=<key>`, or null. The key changes with the photo, so a new sign-in with a new photo never shows the old one.
- `GET /api/v1/me/photo` needs the session cookie and returns only that session's own photo: 200 with the detected `Content-Type`, `Cache-Control: private, max-age=43200`, `X-Content-Type-Options: nosniff`, `Cross-Origin-Resource-Policy: same-origin` and the API's `default-src 'none'`. Without one it's 404 with `no-store`.
- **CSP doesn't change.** The image is same-origin, and `img-src 'self'` already allows it.
- **Sign-out** also sends `Clear-Site-Data: "cache"`, so the photo doesn't stay in a shared computer's browser cache (D9).

**Refresh.** Once per sign-in. A session lasts 12 hours at most, so a new photo shows by the next day. There's no refresh button.

### Who gets one

- **Only the person themself.** The photo is shown in their own account block and on their own Account page. Member lists, Team pages and searches keep initials: showing other people's photos would need an app-only permission on the Entra connections, or storing photos, and both are ruled out.
- **Guests.** Lookout refuses a guest's token at sign-in (`ErrGuestAccount`, `server/internal/auth/auth.go:78`). Everyone signs in at their home tenant, so the photo is their home account's.
- **Personal Microsoft accounts** are refused at sign-in too.
- **B2C.** Graph doesn't serve photos in an Azure AD B2C tenant. People don't sign in to Lookout with a B2C tenant's local accounts, so it doesn't arise; if it did, the answer is initials.
- **A tenant that hasn't approved `User.Read`:** initials, and nothing else changes.

### In the UI

- `Avatar` gains an optional `src`. With one it draws an `<img alt="">` in the same circle, and falls back to the initials if the image fails to load. It stays decoration, as the name is always beside it (mockup 4).
- The sidebar's block and the Account header use it.
- An Entra tenant's Sign-in card (mockup 6) says what opening the admin-consent link again does. Lookout can't see which scopes a tenant has approved, only that the sign-in app is there, so the card doesn't claim a state.
- The development sign-in (`server/internal/auth/fake.go`) returns a small fixed image for one test person and none for the others, so both paths are tested.

## 5. API

| Change | Detail |
|---|---|
| `Account.photoUrl` | Nullable. A same-origin path, with the key in its query |
| `GET /api/v1/me/photo` | The session's own photo, or 404. Never JSON |
| `PUT /api/v1/me/default-organization` | Unchanged. The table's "Make default" and the switcher's item both call it |
| The admin-consent link | Its `scope` gains `User.Read`. The sign-in request's doesn't |

No migration, and no new permission on any Entra connection, Key Vault connection or the Mail connection.

## 6. Privacy and security

| Risk | Answer |
|---|---|
| The photo is personal data | Read only for the person signing in, held only for their session, served only to it. Not in the database, backups or the audit log |
| It reaches logs | The bytes, the access token and Graph's answer are never logged. One line says found, none, refused, too large or timed out |
| A file that isn't an image | Type checked by its first bytes, JPEG and PNG only, `nosniff`, and the API's `default-src 'none'` |
| Another site embeds it | It needs the session cookie, which is `SameSite=Lax`, and `Cross-Origin-Resource-Policy: same-origin` |
| The access token | Used for one request inside the callback, then dropped. No refresh token is ever asked for |
| Memory | 64 KB an entry, and a cap on the total |
| The sign-in app registration is taken over | It gains nothing an attacker can use alone: `User.Read` is delegated, so it needs a person's own sign-in |

## 7. Slices

| # | Slice | Size | Touches |
|---|---|---|---|
| 1 | **The block and the menus.** The block as a link, the menu's Colour scheme item, the switcher's "Default" and "Make … your default" | S | `Sidebar.tsx`, `AppShell.test.tsx`, `direction.md` §3 and §5 |
| 2 | **The Account page, relaid.** The header, Invitations first, Appearance, the Your Organizations table, Profile in the rail | M | `AccountPage.tsx`, its tests, `direction.md` |
| 3 | **Check Entra's behaviour.** With the development sign-in app: grant `User.Read`, sign in asking only for `openid profile email`, and confirm the token response's `scope` includes it and the photo request succeeds. Decides between options A and B of §4 | S | Nothing merged; a note on #341 |
| 4 | **The photo, server.** The fetch at the callback, the in-memory store, `photoUrl` and `/api/v1/me/photo`, the admin-consent link's scope, sign-out's header, the development sign-in's image, ADR-0009, `docs/self-hosting.md` | M | `auth`, `signin`, `session`, a new `internal/profilephoto`, `httpapi`, `openapi.yaml` |
| 5 | **The photo, web.** `Avatar` with `src` and its fallback, the sidebar and the Account header, the Sign-in card's line, the component gallery | S | `ui/Avatar.tsx`, `Sidebar.tsx`, `AccountPage.tsx`, `EntraTenantPage.tsx`, `ComponentGallery.tsx` |

Order: 1 and 2 first, and they can be built side by side. 3 before 4. 5 after 4. Slices 1 and 2 don't depend on the photo; they draw initials until slice 5.

## 8. What I took from Microsoft's documentation

- **Reading the signed-in person's photo** works with delegated `User.Read`. Sizes are 48, 64, 96, 120, 240, 360, 432, 504 and 648 pixels square; the path is `/me/photos/120x120/$value`; a smaller one comes back if that size isn't there; no photo is 404. It isn't supported in Azure AD B2C tenants. ([Get profilePhoto](https://learn.microsoft.com/en-us/graph/api/profilephoto-get?view=graph-rest-1.0))
- **The ID token has no photo.** The UserInfo endpoint's `picture` is only the Graph URL of the photo, which still needs a Graph token. ([UserInfo endpoint](https://learn.microsoft.com/en-us/entra/identity-platform/userinfo))
- **The OIDC scopes are hosted on Microsoft Graph**, so a sign-in for `openid profile email` already returns a Graph access token. ([Scopes and permissions](https://learn.microsoft.com/en-us/entra/identity-platform/scopes-oidc))
- **An access token carries every scope already consented for its resource**, whatever the request asked for. ([Resources and scopes, MSAL.js](https://learn.microsoft.com/en-us/entra/msal/javascript/browser/resources-and-scopes))
- **By default people may consent to permissions that don't need an admin**, and a tenant can turn that off. ([Configure user consent](https://learn.microsoft.com/en-us/entra/identity/enterprise-apps/configure-user-consent))

**Not confirmed.** Option A of §4 puts the third and fourth points together: that a sign-in asking only for the OIDC scopes returns a token that carries a previously approved `User.Read`. Each half is documented; I found no page that states the two together. Slice 3 is that check, and it takes minutes. The page for getting a photo also doesn't state the `Content-Type` of the bytes, which is why the design checks the bytes themselves.

## 9. Decisions for the owner

| # | Decision | Recommended | Other options |
|---|---|---|---|
| D1 | One page or two | **One, called Account**, relaid (§3) | Account and Settings; tabs |
| D2 | The account block | **A link to Account, with the dots a separate button**: the owner's idea | Leave it as it is |
| D3 | Switching Organization from the account menu | **No.** Keep the one switcher, and mark the default there | Also list Organizations in the account menu |
| D4 | The Default Organization control | **"Make default" on the Your Organizations table and in the switcher.** The select goes | Keep the select |
| D5 | Finding the colour scheme | **A "Colour scheme" link in the menu, and Appearance first on the page.** No first-run prompt | A one-time hint after first sign-in |
| D6 | How `User.Read` is granted | **By each tenant's admin, through the admin-consent link. The sign-in request doesn't change** | Ask at sign-in, as a setting that's off by default |
| D7 | Where the photo is held | **The API's memory, for the session.** Initials after a restart, or on another replica | A column on the session's row: reliable, but it's the database |
| D8 | Size and types | **120×120, JPEG or PNG, 64 KB at most** | 48×48 only, for the sidebar |
| D9 | Sign-out clears the browser's cache | **Yes**, with `Clear-Site-Data: "cache"` | Leave the cache alone |
| D10 | Who sees a photo | **Only the person themself** | Nobody else is possible without a new permission or storing photos |

## 10. Unsure of

- **Option A's one unconfirmed step** (§8). If it fails, the photo needs option B's setting, and the consent screen that comes with it.
- **`Clear-Site-Data: "cache"`** clears the whole origin's cache, so the next page load fetches the app again. That's a sign-out, so I think it's fine, but it's worth watching the sign-in page's first paint after it.
- **The cap on the store.** 64 MB is a guess at a thousand people signed in at once. It should be a constant with a comment, not a setting.
- **Sign out in the Account header.** It's the page's one action, and it's also in the menu. I kept it because an account page without it reads as unfinished; it could go.
- **"Colour scheme · Tidewater" in the menu** reads the scheme from this browser. In a browser that has chosen nothing it says Tidewater, which is right, since that's what's showing.
