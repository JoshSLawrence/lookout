# One way to save settings

**Status: built.** The owner chose every decision in §12 (D1–D14) as recommended. All seven slices are built: see §14, As built. Spike for #388.

**Mockup:** [`settings-save/mock.html`](settings-save/mock.html). Open it in a browser. It follows the system theme, and has a Light and Dark control. Its first frame works: press the switches, then Save, Discard, or a link in its dashed row. The rest shows the save bar's states, a Team's Notifications tab after a save that partly failed, three views at 390px, the question on leaving, and the alternatives.

Code references are `path:line` under `web/src/`, at `0046d5dc` (`origin/main`). The audit is from reading the code, not from pressing each control in a browser. A sentence marked *(inference)* is my reasoning, not something I read in the code.

## 1. Summary

**The goal**, as the owner put it: a setting doesn't apply the moment it's toggled. A person changes several, then commits them all with one Save, or abandons them, and then nothing happened.

**What the audit found** (§2): 27 places change a setting, in five different ways.

- 10 save the moment they're pressed. No two of them report it the same way.
- 6 have a Save in their own card. Two cards on one page can each have one.
- 1 page, Defaults, has one Save for the page. It's the only one.
- 8 are a dialog or a form of their own, with Save and Cancel.
- 2 are kept in the browser only: Theme and Colour scheme.
- Nothing asks before unsaved changes are lost. No page has a Discard.

**The rule I propose**, in one line:

> **A setting on a page changes nothing until it's saved. A page, or a tab, has one save bar, which is there only while something isn't saved: it counts the changes, and has Discard and Save. Leaving with changes unsaved asks first.**

**Recommended** (§3, option A): a save bar that sticks to the bottom of the window, and isn't there at all while nothing has changed. So there's no greyed-out Save anywhere.

**What doesn't change:** a dialog is already "change several, then Save or Cancel". An action, such as Force rotation or Clean up, keeps its own dialog. Theme and Colour scheme still apply as they're chosen (§6).

**The API needs nothing new** (§8). One Save sends a request for each resource that changed, and says plainly if some didn't save.

**The plan:** seven slices, one pull request each (§10).

## 2. The audit

Every place a person changes a setting or preference. "Instant" means the request is sent on the press or the change.

### 2.1 Settings

| # | Where | Component | Controls | Saves today |
|---|---|---|---|---|
| 1 | Notifications › Organization digest (your own) | `OrganizationDigestForm`, `components/Digests.tsx:695` | How often, time, day, time zone | **Save in the card.** Secondary, at the end of the fields row, disabled until changed. "Not saved yet." beside its line. No Discard |
| 2 | Notifications › From your Teams | `TeamEmailRow`, `components/TeamEmail.tsx:313` | 3 switches for each Team | **Instant.** The card says "Changes save as you make them" (`:124`). A toast for each |
| 3 | Notifications › Your Subscriptions | `SubscriptionForm`, `components/Subscriptions.tsx:438` | Events, Entra tenants, Teams, app registrations | **A form of its own**, opened in the page: Cancel and Subscribe or Save. Delete asks first |
| 4 | Account › Appearance › Theme | `ThemeToggle`, `components/ThemeToggle.tsx:39` | System, Light, Dark | **Instant, in the browser only** |
| 5 | Account › Appearance › Colour scheme | `PalettePicker`, `components/PalettePicker.tsx:54` | A radio for each scheme | **Instant, in the browser only** |
| 6 | Account › Your Organizations, and the Organization switcher | `useMakeDefault`, `components/MakeDefault.ts:12` | "Make default" button | **Instant.** A button, with a toast |
| 7 | Team › Notifications › Team digest | `TeamDigestForm`, `components/Digests.tsx:517` | How often, time, day | **Save in the card**, as row 1 |
| 8 | Team › Notifications › Extra addresses | `ExtraAddressRow`, `components/TeamEmail.tsx:837` | 3 switches for each address | **Instant.** A toast for each. Add is a dialog; Remove asks first |
| 9 | Team › Defaults | `TeamDefaultsForm`, `components/TeamDefaults.tsx:246` | Key Vault, Lifetime, 3 day fields, a Lock for each | **Save in the card's footer.** Primary "Save Team defaults", disabled until changed and while invalid. No Discard |
| 10 | Team › Members › role | `MemberRow`, `pages/org/TeamPage.tsx:508` | "Make Team owner" / "Make member" | **Instant**, with no question and no toast. Demoting the last Team owner, and Remove, are dialogs |
| 11 | Defaults (the Organization's settings) | `DefaultsForm` and `SaveBar`, `pages/org/DefaultsPage.tsx:230`, `:666` | 4 cards: client secrets, notification timing, sync and schedule, orphaned client secrets | **One Save for the page.** A bar stuck to the bottom of the window, always there, its Save disabled until changed. No Discard |
| 12 | Email › Mail connection › Connection | `ConnectionCard`, `pages/org/MailConnectionPage.tsx:91` | Tenant ID, client ID, sender mailbox, client secret | **Save in the card's footer.** Always enabled |
| 13 | Email › Mail connection › self-rotation | `SelfRotationToggle`, `components/SelfRotation.tsx:69` | "Turn on self-rotation" button | **Instant**, with no question and no toast |
| 14 | Email › Extra addresses › schedule | `EditSchedule`, `pages/org/ExtraAddressesPage.tsx:142` | How often, time, day | **Dialog** |
| 15 | Email › Extra addresses › an address's version | `AddressRow`, `pages/org/ExtraAddressesPage.tsx:237` | A `Select`: Member or Admin | **Instant** to Member. To Admin it asks first |
| 16 | Email › Extra addresses › Allowed domains | `Domains`, `pages/org/ExtraAddressSettings.tsx:255` | Chips, "Add a domain", an "Any domain" switch | **Instant.** A change that would block addresses asks first, after a dry run |
| 17 | Email › Extra addresses › Notification contact | `NotificationContact`, `pages/org/ExtraAddressSettings.tsx:362` | One address | **Save in the card**, disabled until changed |
| 18 | Entra tenant › Edit | `EditEntraTenantDialog`, `components/EntraTenants.tsx:159` | Name, client ID, client secret, "Users may sign in" | **Dialog** |
| 19 | Entra tenant › self-rotation | `SelfRotationStatus`, `pages/org/EntraTenantPage.tsx:371` | Button | **Instant**, as row 13 |
| 20 | Key Vaults › New bindings to unregistered vaults | `SettingsDialog`, `pages/org/UnregisteredVaults.tsx:307` | 2 radios, a connection | **Dialog** |
| 21 | Registered vault › Edit | `EditDialog`, `pages/org/RegisteredVaultPage.tsx:412` | Name, connection, sharing | **Dialog** |
| 22 | Key Vault connection › Edit | `EditDialog`, `components/KeyVaultConnections.tsx:186` | Name, client secret | **Dialog** |
| 23 | Key Vault connection › self-rotation | `pages/org/KeyVaultConnectionPage.tsx:355` | Button | **Instant**, as row 13 |
| 24 | Rotation binding › Edit, and Create | `EditBindingDialog`, `components/Bindings.tsx:924`; `BindingForm`, `:1139` | Key Vault, secret name, Lifetime, 3 day fields, extra addresses | **Dialog** |
| 25 | A Note, on an app registration, a client secret or a binding | `NoteForm`, `components/NoteEditor.tsx:64` | Markdown | **Save in the card**: Save Note and Cancel, once Edit is pressed |
| 26 | An exemption | `ExemptDialog`, `components/Exemptions.tsx:58` | Reason, "Keep expiry warnings" | **Dialog** |
| 27 | Members › role | `MemberActions`, `pages/org/MembersPage.tsx:371` | "Make Organization admin" / "Make member" | **Instant**, with no question and no toast. Remove is a dialog |

The dialogs that add something (Register an Entra tenant, Register a vault, Add a Key Vault connection, Add a member, Add an address, Invite) are all a dialog with Cancel and its verb, and aren't listed.

### 2.2 By style

| Style | Count | Rows |
|---|---|---|
| Instant, to the server | 10 | 2, 6, 8, 10, 13, 15, 16, 19, 23, 27 |
| Instant, in the browser only | 2 | 4, 5 |
| A Save in its card | 6 | 1, 7, 9, 12, 17, 25 |
| One Save for the page | 1 | 11 |
| A dialog, or a form of its own | 8 | 3, 14, 18, 20, 21, 22, 24, 26 |

### 2.3 The outliers

- **Two pages mix styles on one screen.** Notifications has a card with a Save over a card that saves instantly (rows 1 and 2). So has a Team's Notifications tab (rows 7 and 8). This is the issue's example.
- **Email › Extra addresses mixes four**: a dialog, an instant `Select`, instant chips and a switch, and a card with a Save (rows 14 to 17).
- **Three of the ten instant ones grant or start something** and ask nothing: the two role changes and self-rotation (rows 10, 13, 19, 23, 27). They also say nothing when they've worked.
- **The Mail connection's Save is always enabled**; every other card's is disabled until something changes (row 12).
- **Defaults is the only page that says "You have unsaved changes."** (`DefaultsPage.tsx:697`).
- **No page has a Discard.** The only way to abandon changes is to leave, or reload.
- **Nothing asks before changes are lost.** There's no `useBlocker` and no `beforeunload` in `web/src`.
- **Nothing is shared.** Each form compares its draft with what's saved in its own way, and `SaveBar` (`DefaultsPage.tsx:666`) and `FormStatus` (`TeamDefaults.tsx:594`) are each local to one file.

### 2.4 What instant saves cost

Every instant control is its own request, so two can be out at once. #385 was that: a reload that arrived while another save was out brought back old values, and the next press saved them, undoing what the person had turned on. Its fix isn't on `main` yet (`a31f3251`, on `fix/extra-address-lost-update`). It adds a shared key, a count of saves still out, and a rule to build each change from the cache.

With one Save for a form there's one save at a time, and the settings can't be changed while it runs. That whole class of bug has nowhere to happen.

## 3. The options

All four have one Save for the page or tab and a Discard. They differ in where it is.

| Option | How it looks | For | Against |
|---|---|---|---|
| **A. A save bar at the bottom of the window** (recommended) | A bar that sticks to the bottom of the window while the form is on screen. It isn't there until something changes. It counts the changes, and has Discard and Save. Errors open in it | In reach from every setting, however long the form. It comes after the settings in reading and Tab order, where a form's Save is expected. Its arrival is the answer to "did that save?". Nothing is greyed out. Defaults already has most of it. Under the thumb on a phone | Something appears that wasn't there. It covers a strip of the page while it shows |
| B. A ribbon at the top | The same bar, stuck under the top bar | Near where the eye starts, and near the page's other actions. It's what the owner wondered about | Appearing, it either pushes the page down under the pointer, or covers the title and the tabs. The top bar is already stuck there, so a phone loses two strips. It's first in Tab order, before anything is changed. Its errors are a screen away from a long form's last settings |
| C. Save in the page header | "Save changes" and Discard in the header's action group | One place for actions, as the header rule says | The header isn't sticky, so on Defaults Save is four cards away. Save sits beside Delete Team. On a tabbed page it saves one tab but looks like the whole page's. With an action group's primary too, there are two |
| D. A Save in each card | What rows 1, 7, 9, 12 and 17 do | Each Save is beside what it saves. Smallest change | Not one Save: the owner asked for a singular one. Change two cards and press one Save, and the other card is neither saved nor discarded |

**Recommended: A.** The mockup's frame 6 draws B, C and D.

The owner's two complaints are both about the Save that's there before it's needed: it's at the bottom, and it's greyed out. A answers them by not showing a Save until there's something to save, and by then keeping it on screen wherever the person is in the form. B is the fallback if the owner still wants it at the top once they've tried the mockup: it's the same component with one line of difference, so D1 can change late.

## 4. The details

### 4.1 What one Save covers

**What's on screen.** A page, or the open tab of a tabbed page.

- **Notifications**: the Organization digest and From your Teams. Not the Subscriptions, which are objects (§5).
- **A Team's Notifications tab**: the Team digest and every extra address's switches.
- **A Team's Defaults tab**, **Defaults**, **Mail connection**, **Extra addresses**: everything on it that's a setting.

A tab has its own bar because a tab is what a person looks at and judges before pressing Save. Opening another tab with changes unsaved is leaving (§4.6).

### 4.2 The save bar

One component, `SaveBar`, in `components/ui/`. Mockup frames 1 and 2.

| State | What it shows |
|---|---|
| **Clean** | Nothing. The bar isn't on the page. No control is disabled because nothing changed |
| **Changed** | A dot, "3 unsaved changes", then Discard (secondary) and Save (primary) |
| **Saving** | "Saving 3 changes…". Save has its spinner and "Saving…", and stays focusable (`keepFocus`). Discard is disabled. The form's settings are disabled until it ends, so a second save can't start |
| **Saved** | A check and "Saved 3 changes.", in `--success-soft-fg`, with no buttons. It leaves after 4 seconds, or at the next change |
| **Can't save yet** | A danger `Callout` in the bar, over the count: "1 setting needs fixing before this can save." and a link to each (§4.7) |
| **Partly saved**, **nothing saved**, **changed by someone else** | A `Callout` in the bar, over what's left (§4.8) |

- **Where.** `position: sticky; bottom`, inside the form. It sticks to the bottom of the window while the form is on screen, and rests at the form's end once that's reached, so at the end of the page it covers nothing.
- **How it looks.** `--surface`, a 1px `--border-strong`, `--radius-lg`, `--shadow-md`: level 2, as a toast is.
- **Save is the view's primary while the bar shows.** A page whose header has a primary too, such as "Add a member", then has two. I've accepted that: they're a screen apart, and the bar is only there in the middle of an edit. It's said in the rule (§9).
- **Save is never greyed out.** If it's on the page it can be pressed. Pressed with a setting that can't be saved, it goes to that setting.
- **It arrives and leaves in 160ms**, a fade and 8px of movement, and with none under reduced motion.
- **The labels are "Save" and "Discard" everywhere.** Today's are "Save", "Save defaults", "Save Team defaults" and "Save changes". The count beside them says what, and describes Save (`aria-describedby`).

### 4.3 How "unsaved" shows

Three ways, which agree:

1. **The bar**, with its count.
2. **A dot on each setting that differs from what's saved**: 6px, `--fg`, before its label, or before a switch that has no visible label. A screen reader hears "not saved" after the label. It's the text colour, not the accent: the accent is for the primary and for links, and red and amber have meanings.
3. **"Not saved yet."**, where a form has a line that says what's saved, such as a digest's "Weekly on Monday at 08:00 GMT." That's today's wording, kept.

**A change is a setting that differs from what's saved**, so the count is of settings, not of presses. Put a setting back and it's no longer a change. Put them all back and the bar goes.

**The draft is the changes, not a copy of the form.** The form shows what's saved, with the person's changes laid over it. So if the page reloads its data while they edit, the settings they haven't touched take the new values, and the ones they have keep theirs. A copy would go stale, which is the shape of #385.

### 4.4 Save

- Sends a request for each resource that changed, and nothing for one that didn't (§8).
- **Enter in a text field saves**, as the form is a `<form>` and Save its submit button. A search box inside a form still only picks, as `MemberSearch` and `TeamSearch` do.
- A change whose consequence the person should read first says it in a warning `Callout` under the setting, before Save, as a Lock that clears overrides does today. So changing an extra address to the Admin version shows today's warning under the table, in place of today's dialog: the Save is the confirmation.
- A change whose consequence only the server knows still asks after Save is pressed: narrowing the Allowed domains does its dry run, and if it would block addresses, today's dialog asks ("Block 3 extra addresses"). Cancel there returns to the form with the changes still unsaved.
- **Afterwards**, focus goes back to the setting that last had it, or to the form's heading. The bar says "Saved 3 changes." in its `role="status"` line. There's no toast as well: the bar is the one place a form reports its save.

### 4.5 Discard

- Puts every setting back to what's saved. The bar goes.
- **It doesn't ask.** It's the abort the owner described, and a question on the way out of a mistake is one too many.
- It's secondary, not red. Nothing that exists is removed.
- A screen reader hears "Discarded 3 changes." Focus goes where it does after a save.

### 4.6 Leaving with unsaved changes

| Leaving by | What happens |
|---|---|
| A link in the app: the sidebar, a breadcrumb, a name in a table | The dialog below |
| Another tab of the same page | The dialog. A tab is its own form (§4.1) |
| Back or Forward | The dialog. "Keep editing" leaves the person on the entry they were on |
| Closing the browser tab, a reload, typing an address | The browser's own question. Lookout can turn it on, and can't word it |
| Signing out | The dialog |
| The session ending | Nothing. Lookout goes to sign-in as it does today, and the changes are lost: nothing could save them |

**The dialog** (mockup frame 5):

> **Leave without saving?**
> You have 3 unsaved changes on Notifications. If you leave, they're discarded.
>
> `Discard changes` (red ghost, at the left) · `Keep editing` (secondary) · `Save and leave` (primary)

- **Focus starts on "Keep editing"**, so Enter stays, and so does Escape.
- **"Save and leave"** saves, then goes where the person was going. If the save fails, or a setting can't be saved, it stays, the dialog closes, and the bar says why.
- **Three buttons is an exception to the Dialogs rule**, whose footer is Cancel and one verb. Whoever meets this dialog has usually just forgotten to save. With two buttons that's four steps: Keep editing, find Save, press it, go again. D5 has the two-button version.
- **A dialog that's open isn't guarded.** Closing Edit Rotation binding with Escape drops what's typed, as today. That's a wider question than this issue (§13).

**How this fits Back and Forward** (`back-forward.md` §4.3). That rule says unsaved input is never restored, and it stays so. This adds one thing in front of it: Lookout asks before a draft is abandoned. Whatever the answer, a draft never comes back with Back or Forward, and a page reached that way always shows what's saved. `history.spec.ts` has a test of exactly that on Defaults (`web/e2e/history.spec.ts:1500`), which will now meet the dialog and press "Discard changes" (§11).

**How it's built.** TanStack Router's `useBlocker`, which blocks links and history moves and can turn on the browser's own question. *(Inference: from its documentation. The packages aren't installed in my checkout, so I didn't read 1.170's types.)*

### 4.7 Validation

- **Where:** under the setting, as `Field`'s and `Setting`'s error is today. Never only in the bar.
- **When:** once a setting has been left, or once Save has been pressed. Not on each keystroke.
- **Pressing Save with a setting that can't be saved** sends nothing. Focus goes to the first such setting. The bar shows "2 settings need fixing before this can save." and a link to each by its label.
- **What the server refuses** (a 422's violations, or a code about one field) goes under its setting the same way, with the same line in the bar. What it refuses about no one setting goes in the bar's `Callout`, with the API's message.
- A setting that can't be saved is still a change, and still counted.

### 4.8 A save that partly fails

A page may write several resources: Notifications writes one for each Team changed, and one for the digest. Without a new endpoint they can't all succeed or all fail together (§8). So the page says exactly what happened (mockup frame 3).

- **What saved is saved.** It loses its dot and leaves the count.
- **What didn't keeps its dot**, and says why under itself, in `--danger`.
- **The bar says both**: "Saved 2 of 3 changes. Routine updates to payments-oncall@fabrikam.example wasn't saved: …", with the API's message, which says what to do. Then "1 unsaved change", Discard and Save. Save sends only what's left.
- **If nothing saved**: "Nothing was saved. Lookout couldn't be reached. Check your connection, then save again. Your changes are still here."
- **If someone else changed it first** (a resource with a `version`: a Team's defaults, the extra-address settings): a warning `Callout`, "Sam Rivera changed the Team defaults at 10:14, after you opened them. Your 2 changes weren't saved." The one button is "Discard mine and show theirs", the Note editor's wording. Lookout doesn't merge two people's settings.
- These `Callout`s are alerts (`role="alert"`): each is the result of what the person just did.

### 4.9 Keyboard and screen readers

- The form is a `<form>` named for the page or tab. The bar is its last child, a `role="region"` named "Unsaved changes", so Tab reaches it after the settings, and a screen reader can jump to it.
- A `role="status"` line is always in the page, empty while clean, as `ListStatus` is. It says "1 unsaved change" when the first is made, the new count as it changes, then "Saving…", "Saved 3 changes." or "Discarded 3 changes."
- **Focus doesn't move when the bar appears.** The person is in the middle of the form.
- Each changed setting's name ends "not saved". A `Switch` still states On or Off itself.
- While saving, Save keeps focus (`aria-disabled`, not `disabled`), and the settings are `disabled`.
- An error moves focus to the first setting that needs fixing. The bar's `Callout` is read as an alert.
- Escape does nothing in the form. It doesn't discard.
- No shortcut for Save. Ctrl+S and ⌘S belong to the browser, and Enter in a field already saves.
- The bar's buttons are 34px tall, and it never covers the setting that has focus: the form has `scroll-padding-bottom` of the bar's height.

### 4.10 Phone width

Mockup frame 4.

- **The bar is one row** at 390px: the count, Discard, Save. An error opens above the row.
- **It sticks to the bottom at every width.** Today Defaults' bar ends the form under 640px "so it never covers a setting". That was for a bar that's always there. This one is there only during an edit, rests at the form's end, and a phone is where a long form most needs Save in reach.
- It clears the home indicator (`env(safe-area-inset-bottom)`).
- From your Teams, and the extra addresses, are a block for each row as today, with the dot before each changed switch.
- The dialog's buttons stack, each the full width, "Save and leave" first.

## 5. What stays a dialog, or an action

The rule is for **a setting on a page**: a value that stays as it's set, shown in a control that's on the page at rest. Three other things look like settings and aren't.

| Kind | Examples | How it saves | Why |
|---|---|---|---|
| **An object's dialog** | Edit an Entra tenant, a Registered vault, a Key Vault connection, a Rotation binding; the setting for unregistered vaults; the extra addresses' schedule; an exemption | In its dialog: Cancel and Save | It's already the pattern: change several fields, then Save, or Cancel and nothing happened |
| **Adding or removing an object** | Add an address, Add a member, Register a vault; Remove, Delete, Revoke | In its dialog, at once | An object exists or doesn't. A draft of "this row is going to be removed" would be a new idea to teach |
| **An action** | Force rotation, Write now, Repair, Clean up, Send now, Test, Refresh from Entra, Resend, Accept, Decline, Make default | On the press, or after its own dialog where it can't be undone with one press or reaches outside Lookout | It does something once. There's nothing to hold unsaved |
| **A Subscription, a Note** | The Subscription form, the Note editor | Their own Save and Cancel | Each is one object's editor, opened on purpose. See D10 for the Subscription form |

**An object dialog saved inside a form that has unsaved changes** saves only itself. Adding an address while two switches are unsaved adds the address and leaves the two changes as they were, as the draft is the changes (§4.3). Removing an address takes its unsaved changes with it.

**Two things change here**, because today they happen at one press and tell nobody:

1. **Self-rotation** (rows 13, 19, 23) asks in a `Dialog`: "Turn on self-rotation?", a paragraph of what Lookout will then do, Cancel and "Turn on self-rotation" (primary). The same to turn it off. Mockup frame 7.
2. **A role change** (rows 10, 27) asks in a `ConfirmDialog`: "Make Sam Rivera a Team owner of Payments?", with what a Team owner can do. A success shows a toast.

Both are the owner's "we want the user to have a confirmation", for something that's an action and so has no Save.

**An email's stop link** still saves from its own dialog ("Turn off"). The dialog is the confirmation, and the page it opens has no changes yet.

## 6. Should any page keep instant saves?

**One: Appearance**, the Theme and Colour scheme on the Account page and in the Account menu.

- Seeing it is how a person chooses it. A Save would make them pick a colour scheme blind, or would need a preview that is the instant change by another name.
- It changes only what this browser shows. Nothing is sent, nobody else is affected, and there's no request to fail or to race.
- One press undoes it.

**Nothing else.** The best case otherwise is From your Teams: a switch is expected to act when it's pressed, and today's does. I don't think it holds:

- The same page has a card that needs a Save, which is the inconsistency the issue is about.
- Each press is its own request, which is how #385 happened.
- The owner's own example, "tweak 5 different settings and then decide I don't want to", is this grid.

So `Switch` changes its meaning (§9): it's an on-or-off setting, saved by its form's Save like any other. The bar appearing at the first press is what tells a person so. D6 has the alternative, which is to turn those switches into checkboxes.

## 7. What changes, page by page

| Where | Change |
|---|---|
| Notifications | The Organization digest's Save goes. From your Teams no longer saves at once; its footer line and toasts go. One bar for both |
| A Team's Notifications tab | The Team digest's Save goes. The extra addresses' switches no longer save at once. One bar for both |
| A Team's Defaults tab | Its footer's "Save Team defaults" becomes the bar. "Last changed by …" stays in the footer |
| Defaults | Its bar becomes the shared one: gone while clean, with a Discard |
| Email › Mail connection | The card footer's Save becomes the bar. The first-time setup is the same form |
| Email › Extra addresses | Allowed domains, Any domain, the Notification contact and each address's version become one form with one bar. The schedule's dialog stays |
| Self-rotation, on three pages | Asks first |
| Role changes, Team and Organization | Ask first, and show a toast |
| Every form above | Asks before leaving with unsaved changes |
| Dialogs, actions, Subscriptions, Notes, Appearance | Nothing |

## 8. API impact

**No new endpoint is needed.** One Save sends a request for each resource that changed.

| Save on | Requests | Today |
|---|---|---|
| Notifications | `PUT /orgs/{org}/organization-digest` if it changed, and `PUT /orgs/{org}/teams/{t}/email/me` for each Team changed | The same requests, one at each press |
| A Team's Notifications tab | `PUT /teams/{t}/digest` if it changed, and `PATCH /teams/{t}/email/addresses/{id}` for each address changed | The same |
| A Team's Defaults tab | `PUT /teams/{t}/rotation-defaults`, with its `version` | The same |
| Defaults | Up to three: `PUT /defaults`, `/time-zone`, `/orphan-handling` | The same, already in one Save (`DefaultsPage.tsx:362`) |
| Mail connection | `PUT /mail-connection` | The same |
| Extra addresses | `PUT /extra-address-settings` (a dry run first if it narrows the domains), and `PATCH /organization-digest/extra/addresses/{id}` for each version changed | The same |

- **Order.** The resources on one page don't depend on each other, so the requests go together, at most four at a time. The one sequence is the dry run before the settings it tests.
- **One reload, after the last request ends.** Not one after each. That, and the form being disabled while it saves, is what makes #385's race impossible here.
- **Each request's body is built from what's saved now, with the changes laid over it** (§4.3), as most of these replace a whole resource. So a Save never sends back an old value for a setting the person didn't touch.
- **Atomicity.** Each request is atomic. The Save as a whole isn't, which is why §4.8 exists. In practice a partial failure needs one resource to be refused while another is accepted: a domain that's no longer allowed, a `version` that moved, a Team the person just left. A network failure fails them all.
- **The audit log** is unchanged: an entry for each resource changed, as today. Fewer in practice, as a setting flipped and flipped back is no longer two entries.
- **A batch endpoint is the alternative** (D9): for example `PUT /orgs/{org}/notifications/me`, taking the digest and every Team's choices in one transaction, and the like for a Team's Notifications tab and for Defaults. It makes the Save all or nothing, and "partly saved" can't happen. It costs three new endpoints, their authorization for each part, and a decision on how one request becomes several audit entries. I'd build it only if partial failures turn out to happen.

## 9. The `direction.md` wording

**Page rules** (§3) names the new rule in its list: "… Dialogs, Tabs, **Saving settings**, Back and Forward, …".

**A new section, after Forms and fields:**

> ### Saving settings
>
> A setting on a page changes nothing until it's saved: **change several, then Save them all, or Discard them and nothing happened.**
>
> - **One Save for what's on screen**: a page, or the open tab of a tabbed page. Never a Save in each card, and never a control that saves as it's pressed. Its form is a `SettingsForm`.
> - **The save bar** (`SaveBar`) is the form's last child, and is on the page only while something isn't saved, so no Save is ever greyed out. It sticks to the bottom of the window while the form is on screen, at every width: `--surface`, a 1px `--border-strong`, `--radius-lg`, `--shadow-md`. It has a 6px `--fg` dot and the count ("3 unsaved changes"), then Discard (secondary) and Save (primary), with those two labels everywhere. Save is the view's primary while it shows, beside any primary in the page's header.
> - **A change is a setting that differs from what's saved**, so putting one back takes it out of the count. Each has a 6px `--fg` dot before its label, read as "not saved". A form with a line about what's saved adds "Not saved yet." (500, `--fg`) to it.
> - **Save** sends each resource that changed. While it runs the bar says "Saving 3 changes…", Save keeps focus (`keepFocus`) and the settings are disabled. Then the bar says "Saved 3 changes." (`--success-soft-fg`, `role="status"`) for 4 seconds, with no toast. Enter in a text field saves.
> - **Discard** puts every setting back, without asking.
> - **A setting that can't be saved** says why under itself. Save then sends nothing, moves focus to the first one, and the bar names each in a danger `Callout`.
> - **A save that partly fails** keeps what saved, leaves the rest marked with why under each, and says both in the bar ("Saved 2 of 3 changes. …"). A resource someone else changed first isn't merged: the bar says who and when, over "Discard mine and show theirs".
> - **Leaving with unsaved changes asks first**: a link, another tab of the page, Back, Forward and signing out open "Leave without saving?", with Discard changes (red ghost), Keep editing (secondary, focused first) and Save and leave (primary). Closing or reloading the browser tab gets the browser's own question. A draft is never restored (Back and Forward).
> - **What isn't a setting on a page keeps its own way.** A dialog's footer is its Save and Cancel. Adding or removing an object happens in its dialog. An action, such as Force rotation, Test or Make default, happens on the press, or after its dialog if one press can't undo it, as turning self-rotation on and changing a role do. A consequence the person should read before saving is a warning `Callout` under the setting, not a dialog.
> - **Appearance is the one exception**: Theme and Colour scheme apply as they're chosen, as they change only what this browser shows, and seeing them is how they're chosen.
>
> The test: does it stay as it's set, and is its control on the page? Then its form's Save saves it. ESLint fails on a `Switch`, `Select`, `Checkbox`, `Radio` or `Input` whose change handler sends a request, outside `SettingsForm`. `web/e2e/settings-save.spec.ts` checks each form.

**Forms and fields.** Replace "Settings forms group into cards with a single sticky-bottom save bar when the form is long (Defaults), which under 640px ends the form instead, so it never covers a setting; short forms save inline. While a form that saves with a button differs from what's saved, it says "Not saved yet." (500, `--fg`) beside its line about what's saved, such as a digest's "It's off.", and that line describes its Save (`aria-describedby`), as its Save may be secondary." with:

> Settings forms group into cards, with one save bar for the page or tab (Saving settings).

**Switches.** Replace the first sentence's "a setting that takes effect the moment it's pressed, with no Save, such as which groups of a Team's email you get" with:

> an on-or-off setting, saved with its form's Save like any other (Saving settings), such as which groups of a Team's email you get

and replace the bullet "A change saves at once and shows at once; if saving fails, the switch goes back and an `ErrorAlert` under its row says why. A success shows a toast (…)." with:

> A switch that differs from what's saved has the 6px dot before it. If its save fails it stays as the person set it, with why under its row.

**Also to change in the same pull requests**, as they describe today's behaviour: App shell's "each saving as it's pressed"; the Extra addresses paragraph's "Each change saves at once, as a `Switch` does, with a toast", "a `Select` (Member, Admin) that saves as it changes to Member, and asks first before it changes to Admin" and "one `Field` and a Save `Button`, disabled until it changes"; Back and Forward's "unsaved input", which gains "(Lookout asks before it's abandoned: Saving settings)"; Dialogs' list of uses, which gains the leave question, self-rotation and a role change; and `CLAUDE.md`'s "Most easily broken" list, which gains "a setting saves with its page's one Save, never as it's pressed".

## 10. Build order

One pull request each. Each leaves every page working, and each page moves in one piece.

| # | Slice | Size | Touches |
|---|---|---|---|
| 1 | **The rule and its parts, on Defaults.** `SettingsForm` (the draft as changes, the count, saving in parts, the leave guard), `SaveBar`, the changed dot on `Field`, `Setting` and `Switch`, the leave dialog, all in `/dev/components`. `direction.md` gets §9. Defaults moves onto them: its bar goes while clean, and gains Discard and the question on leaving | L | `components/ui/`, `pages/org/DefaultsPage.tsx`, `router.tsx`, `direction.md`, `CLAUDE.md` |
| 2 | **Notifications.** The Organization digest and From your Teams become one form. The email stop link's dialog still saves at once | M | `pages/org/NotificationsPage.tsx`, `components/Digests.tsx`, `components/TeamEmail.tsx` |
| 3 | **A Team's Notifications tab.** The Team digest and the extra addresses' switches become one form. Add and Remove keep their dialogs | M | `components/Digests.tsx`, `components/TeamEmail.tsx`, `pages/org/TeamPage.tsx` |
| 4 | **A Team's Defaults tab, and the Mail connection.** Two cards with a footer Save move to the bar | S | `components/TeamDefaults.tsx`, `pages/org/MailConnectionPage.tsx` |
| 5 | **Email › Extra addresses.** Allowed domains, Any domain, the Notification contact and each address's version become one form. The Admin version's warning moves under the table. The dry run happens at Save | M | `pages/org/ExtraAddressSettings.tsx`, `pages/org/ExtraAddressesPage.tsx` |
| 6 | **Actions that ask first.** Self-rotation on three pages; Team and Organization role changes, with a toast | S | `components/SelfRotation.tsx`, `pages/org/TeamPage.tsx`, `pages/org/MembersPage.tsx` |
| 7 | **The guard.** The ESLint rule of §9, with no exceptions left. `Switch`'s own text in `direction.md`. Remove what's left of the per-control saving: the shared mutation keys and counts that #385's fix added | S | `web/eslint.config.js`, `components/TeamEmail.tsx`, `direction.md` |

Order: 1, then 2 to 6 in any order, then 7. Slice 2 alone closes the issue's example. Slice 6 doesn't depend on slice 1.

**#385's fix should merge first**, as it's a fix for what's live. Slices 2 and 3 then delete most of it, and slice 7 the rest.

Two more, only if the owner chooses them: the Subscription form as a `Dialog` (D10), and batch endpoints (D9).

## 11. Tests

**Unit (Vitest), with slice 1:**

- `SettingsForm`: a setting put back to its saved value isn't a change. The count is of settings. A reload of the saved values while editing updates untouched settings and keeps touched ones. One that reloads to the value the person chose stops being a change.
- Saving in parts: only changed resources are sent. One failure of three leaves that one changed and the other two clean. Every part is built from the newest saved values. A second Save can't start while one runs. One reload follows the last request, not each.
- `SaveBar`: each state's text. Save is never `disabled`. The status line is in the page while clean, and empty.
- Validation: Save with an invalid setting sends nothing and focuses it. A 422's violations land under their settings.
- The leave guard: on while changed, off while clean, off after Discard and after a save.
- `tokens.test.ts` and `contrast.test.ts` pass with no new token. The dot is `--fg` on `--surface`.

**Component gallery (`web/e2e/components.spec.ts`):** `SaveBar` in every state, a changed `Field`, `Setting` and `Switch`, and the leave dialog, screenshotted and run through axe in every scheme and both themes.

**End to end, a new `web/e2e/settings-save.spec.ts`, each form as its slice lands:**

- Change three settings: nothing is sent, and a reload shows the old values. Save: the requests go, the bar says "Saved 3 changes.", and a reload shows the new values.
- Change three, Discard: nothing was sent, the settings are back, the bar is gone.
- Change one and change it back: the bar goes.
- Leave by a sidebar link, by another tab, and by Back: the dialog opens each time. "Keep editing" stays, with the changes. "Discard changes" goes, and coming back shows what's saved. "Save and leave" saves and goes.
- "Save and leave" with an invalid setting stays, with focus on the setting.
- Reload with changes: the browser's own question (`page.on("dialog")`, type `beforeunload`).
- A save that partly fails, with one request refused: the bar says "Saved 2 of 3", the failed setting keeps its dot and its reason, and Save sends only that one.
- A `version` conflict on a Team's defaults: the warning, and "Discard mine and show theirs" shows the other person's values.
- **#385's case, kept**: turn two groups on for one extra address, Save, and both are on after a reload.
- With the keyboard only: Tab from the last setting reaches Discard, then Save. Enter in a text field saves.
- At 390px: the bar is one row, and the last setting is visible above it at the end of the page.

**Existing tests that change meaning, not strength:**

- `history.spec.ts:1500`, "unsaved input is gone on Back": it now meets the dialog and presses "Discard changes", then checks what it checked before.
- The specs that press a From your Teams switch, or an extra address's, and expect a toast: they press Save and expect the bar's "Saved". Each pull request should say so.

## 12. Decisions for the owner

| # | Decision | Recommended | Other options |
|---|---|---|---|
| D1 | Where the one Save is | **A save bar stuck to the bottom of the window** (§3, A) | A ribbon at the top, under the top bar (B); in the page header (C) |
| D2 | The bar while nothing has changed | **Not there at all**, so nothing is greyed out (§4.2) | Always there, with Save disabled and "No unsaved changes.", as Defaults is today |
| D3 | What one Save covers on a tabbed page | **The open tab.** Opening another tab with changes unsaved asks (§4.1) | The whole page: changes are kept as tabs change, a dot marks each tab that has some, and the bar shows on every tab |
| D4 | Leaving with unsaved changes | **Ask**, for links, tabs, Back, Forward and signing out, and turn on the browser's own question for closing the tab (§4.6) | Don't ask: leaving discards silently, as today |
| D5 | The question's buttons | **Three**: Discard changes, Keep editing, Save and leave | Two: Keep editing, and Discard and leave |
| D6 | An on-or-off setting in a form | **Stays a `Switch`**, which no longer saves by itself (§6) | Becomes a `Checkbox`, as a switch usually means "acts now". From your Teams and the extra addresses would be grids of checkboxes |
| D7 | Discard | **Doesn't ask** (§4.5) | Asks when more than a few settings changed |
| D8 | What keeps applying at once | **Only Theme and Colour scheme** (§6) | Those, and From your Teams |
| D9 | A save that touches several resources | **A request for each, and say plainly what didn't save** (§4.8). No new endpoint | Batch endpoints, so a Save is all or nothing (§8) |
| D10 | The Subscription form, which opens in the page with its own Save | **Leave it for now.** Raise its move to a `Dialog` as its own issue: Principles 3 already says a form that needs input is a dialog | Move it in this work, as an eighth slice |
| D11 | Self-rotation, and role changes, which happen at one press today | **Each asks first in a dialog**, and a role change shows a toast (§5) | Leave both as they are: they're actions, not settings |
| D12 | Changing an extra address to the Admin version | **A warning `Callout` under the table, and the Save confirms it** (§4.4) | Keep today's dialog, opened when Save is pressed |
| D13 | The labels | **"Save" and "Discard" on every form** | Keep a name in each: "Save defaults", "Save Team defaults" |
| D14 | How far to go | **All seven slices**, so no page is the odd one | Slices 1 and 2, which fix the issue's example |

## 13. Unsure of

- **`useBlocker` and Back.** I recommend it from its documentation, and couldn't read 1.170's types here. Blocking a history move means the router puts the entry back after the browser has moved. Slice 1 should test that "Keep editing" after Back leaves Forward working, and that the scroll position `RouterRoot` keeps isn't disturbed. If it can't be made right, Back falls back to the browser's own question.
- **Whether the audit's "instant" rows all behave as the code reads.** I read the handlers and didn't press them. Slice 1's tests are on Defaults, so each later slice should start with a test of what its page does today.
- **Many requests in one Save.** A person on thirty Teams who changes every row sends thirty requests, four at a time. I didn't check whether the API limits a burst like that. If it does, that's the first reason to build D9's endpoint.
- **The dry run at Save.** Today narrowing the Allowed domains asks the server before each change. With several changes in one Save, the dry run is of them all together, and I didn't check that its count reads well for that ("This blocks 3 extra addresses").
- **A form whose data reloads under it.** §4.3's draft-as-changes handles a value that moves. It doesn't cover a row that disappears while it has an unsaved change, such as an extra address someone else removes. I'd drop the change and say so in the status line, and haven't drawn it.
- **Dialogs with typed input.** Escape still drops it without asking. The same guard could cover them, and it would change every dialog in the app, so I've left it out. It's worth its own issue.
- **The bar over a Lock's warning.** A Team's Defaults tab shows a `Callout` listing the overrides a Lock clears, before saving. On a short window the bar may sit over it. Slice 4 should check it at 390px by 667px.
- **The Mail connection's first setup.** With no connection yet, the page is an empty form and, under D2, no Save until something is typed. I think that reads fine, as the first keystroke brings the bar. It's the one place a person arrives meaning to press a button that isn't there yet.
- **Two primaries.** While the bar shows on a tab whose header has a primary, the view has two (§4.2). I've written it into the rule, not solved it.

## 14. As built

### Slice 1: the rule and its parts, on Defaults

Where slice 1 departs from the design, or settles one of §13's questions.

- **`useBlocker` and Back (§13) works, once the form, not the history, puts the browser back.** In `@tanstack/react-router` 1.170.46 a link, a change of the search (another tab), Back and Forward all wait for the question. But `@tanstack/history` 1.162.5 undoes a blocked Back or Forward with `history.go(-delta)`, relative to where it thinks the browser is. A second Back while the question is open made that wrong: Keep editing then landed one entry off (on Teams, with Defaults still showing), or, with no Forward entry, left the next Back swallowed. So the form never reports a Back or Forward as blocked. Every way out that comes while the question is open waits for its one answer. Leaving lets each through, so the page goes wherever the browser now is. Staying first takes the browser back to the form's own entry, by its `__TSR_index`, and then lets each through, onto that entry. Links are still blocked as before. "Keep editing" after Back, Forward, or Back twice, leaves the history length, the entry and the scroll as they were, and the next Back asks again (`web/e2e/settings-save.spec.ts`).
- **The bar stays in view for as long as the form is on screen.** It's `position: sticky` inside the form, as §4.2 says. The end-to-end test scrolls a form taller than the window from top to bottom, at 1280px and at 390px, and checks the bar is wholly in the window, under the top bar, at every stop where any of the form shows. On Defaults that can't leave someone mid-form with no bar: the form starts near the top of the page and is its last part. A form with something after it, or that starts low on a long page, would show only part of the bar while just its first few pixels are on screen, which is the one way sticky can fall short. None of the forms in §7 is built like that.
- **`scroll-padding-bottom` is on the page, not the form.** It only works on the element that scrolls, which is the page, so it's set on `html` while a bar is showing (`html:has([data-save-bar])`, 96px). A setting that takes focus scrolls clear of the bar.
- **A Lock is a setting of its own**: it has its own dot, before its checkbox, in the gap beside the Lock column, which has no room for it beside "Locked"; its name ends "not saved", and it counts as one change. So the count is always the number of dots.
- **"not saved" has no comma.** Chromium puts a space before visually hidden text that starts with one ("Lifetime , not saved"), so a changed setting is named "Lifetime not saved".
- **Validation on Defaults is still as you type.** §4.7 says once a setting has been left, or Save pressed. The rule (§9) doesn't say when, and Defaults' tests are written for as you type, so it stays until a slice that wants otherwise.
- **The status line is apart from the bar**, visually hidden, so it can say "Discarded 3 changes." after the bar has gone. The bar's own text isn't a live region, so nothing is said twice.
- **The failure wording is "The time zone didn’t save: …"**, not "… wasn’t saved", as some parts' names are plural ("the defaults").
- **The bar arrives in 180ms, not 160ms**, the system's duration for a disclosure (direction.md §4), and goes without an exit animation, as a route change does.
- **Sign out asks first, before it ends the session.** It can't be left to the router, as by the time Sign out navigates the session has gone. The shell keeps the forms' questions (`LeaveGuards`) and asks them.
- **Going to sign-in never asks**, whether the session ended or Sign out has already asked. Nor does a link within the view, to the same path and search, such as one of its cards.
- **One question at a time.** Another way out while "Leave without saving?" is open doesn't open a second: it waits for the same answer. A Back or Forward has already moved the browser by then, and staying brings it back to the form's entry (above).
- **A link, then Back or Forward, under one question: Back wins on leaving.** Letting both through raced: the link's push landed on top of the entry Back had reached, so the URL said Teams over the Overview's page. Of the two ways to let only one through, the form lets the history move through and blocks the link, rather than going back to the form's entry and following the link: Back is the later intent, and the browser is already there, so the history needn't move again. The same holds for Save and leave, with Back pressed while it saves, and for a save from the bar, below.
- **A way out during a save from the bar waits for it, in the same group as the question's.** Every way out that comes while the save is under way joins one group, without opening the question, and the save settles the group once: if everything saved, the group goes as on leaving, so Back wins over a link; if something didn't, the question opens over the same group. Before, each way out waited for the save on its own, so a link and a Back during one save both went through, leaving the URL on Teams over the Overview's page, or Back overridden by the link, with the history's numbering then one off for the next Back twice. Before that, Back during a save asked, and neither answer did what it said. Sign out waits the same way.
- **While a way out waits for a save, the URL and the page disagree**, as they do under the question: after Back, the address bar shows the entry Back reached while the page still shows the form, saying "Saving 1 change…", until the save settles it.
- **If the browser can't be brought back to the form's entry** (no `popstate` within 2 seconds of Keep editing), nothing moves, and the same ways out wait on the question again, which reopens over the form with the changes. Until it's answered, the URL shows where the browser is and the page the form, as under any question. Keep editing then tries again; Discard changes goes where the browser is, so the URL and the page agree once it's answered. Nothing is dropped where the unmount can't settle it. The end-to-end tests stub `history.go` to do nothing to check both answers.
- **Only the end-to-end tests guard Back twice.** jsdom doesn't reproduce the history's relative undo, so the unit test of it in `DefaultsPage.test.tsx` passes with that bug back.
- **"Save and leave" that can't save** closes the question and puts focus on the first setting that can't be saved; if it failed for another reason, focus goes back where it was, and the bar says why.
- **"Discard mine and show theirs"** is built into `SaveBar` and `SettingsForm` (a part's `conflict`), and drawn in the gallery. Defaults can't reach it, as its resources have no `version`; slice 4's Team defaults will.
- **The one reload after a save** reloads what any of Defaults' parts could change elsewhere (the overrides a Lock clears, and the Teams whose digests the time zone moves), whichever parts saved.
- **The question's buttons stack in reverse under 480px** (`flex-col-reverse`), so Save and leave is on top, as §4.10 says. Their Tab order is still Discard changes, Keep editing, Save and leave, so on a phone it runs bottom to top. It's kept, as focus starts on Keep editing, in the middle, either way.
- **Closing the question asked from the drawer** gives focus to the setting that last had it, as the link that opened it has gone with the drawer.
- **A save cancels its parts' reloads.** A part names its query (`queryKey`). Save cancels any fetch of it, that query exactly (`exact: true`, as the overrides' key begins with the defaults'), as it starts, and again before writing what the API answered there, as #385's fix for `TeamEmail.tsx` does: cancel, then write. Otherwise a reload on the window regaining focus, sent with the save and answered after it, put the old value back, with the dot gone and "Saved 1 change." showing.
- **"Discard mine and show theirs" reloads theirs**: the part's query is reloaded after the conflict, and again on the press, so it shows what they saved, not what the cache last had.
- **What the API refuses about a setting the page has no control for** is said in the bar, in the API's words: each of its messages that the page shows nowhere (`refusal`).
- **An edit that a reload makes the same as what's saved is dropped**, so it can't come back as a change if the setting moves again.
- **Numbers typed as text are compared as numbers** (`sameValue`): "030" days is no change from "30", and the field keeps what was typed.
- **A save that throws still ends, and says only what's true.** A part's own callback that throws (its `conflict` or the form's `refusal`) fails that part alone, with a plain "The Team defaults didn’t save: something went wrong. Try again.", and is logged with `console.error`; the parts that saved keep their count, and the reload still happens. Anything else that throws ends the save as a failed one, with the same plain words, what did save still counted, and a log. Either way the settings come back, the bar leaves "Saving…", and the ways out waiting on it are settled. Before, the bar could stay on "Saving…" with the settings disabled, or say "Nothing was saved." after a part had.
- **A failed save that leaves nothing unsaved doesn't ask.** After a conflict, the reload of theirs drops each change it matches, so a save can fail with nothing left to save. The ways out waiting on it then go, rather than asking about "0 unsaved changes"; Save and leave leaves, as a held Back does; and the bar stays with only its callout ("What they saved matches your changes, so nothing is left to save."), until the next change. Only a conflict keeps the bar up with nothing unsaved: any other failed save's bar goes once a reload shows what the person chose.
- **The form decides after what the save reloaded has rendered, unless it saved everything.** A save that saved everything decides at once: nothing is unsaved, whatever has rendered, so no way out can come between the save and its answer. For any other outcome, TanStack Query tells components about new data on a timer of its own, so a page whose saved values come from a query in a parent, as Defaults' do, still renders the old ones when the save's last `flushSync` commits; the count isn't current then. So the decision waits for a timer set after the query's, which runs once that render has committed, and reads the count the layout effect keeps. The save waits for every reload it starts, theirs included, even when `onSettled` fails or throws (`Promise.allSettled`). Meanwhile the guard stays on while any ways out wait, even with nothing unsaved, so a Back in that moment joins them rather than racing them. As a safety net, a question that's open with nothing unsaved answers "leave" by itself, as when a reload with no save brings theirs, matching every change, under the question.
- **Offline**, a reload that can't be sent is paused, and `refetchQueries` resolves at once, so a save after a conflict decides before theirs has come. The safety net then lets a held link go once it does; Save and leave stays, with the bar saying why.
- **Sign out pressed twice signs out once.** A second press while the first waits for the forms, such as during a save, is ignored.

### Slice 2: Notifications

- **One form, two cards.** The Organization digest card and From your Teams are one `SettingsForm`, named "Notifications" ("You have 2 unsaved changes on Notifications."). The Subscriptions come after it, outside it. The digest is one part, and each Team's choices another ("Your email from the Payments Team didn’t save: …", a part's `subject`, where "The" and its name don't read well), a PUT of all three groups for each Team that changed, at most four at once, then one reload: of the list of the Teams, and of the queries of each Team whose choices saved, for its counts and its Team digest's recipients. The keys and the parts are in `web/src/notificationSettings.ts`.
- **A Team's part writes its own answer** into the list of every Team, as the PUT answers with one Team and the form writes only a whole query's answer. It cancels any load of the list first, cancel then write, as the form does for a part's own query: a load from before the save, landing between two Teams' answers, would otherwise put back the first, and show it if the reload after failed.
- **A digest field its cadence hides goes back to what's saved as it hides**, and the time zone with it when it's Off, so every change is one that shows, and the count agrees with the dots. Before, a field shown again kept what had been picked in it; now it shows what's saved.
- **The digest's time is checked before saving.** Cleared, it says "Enter a time as hours and minutes, such as 08:00." under itself, the mockup's words, and Save sends nothing. Before, the browser's own check of the card's form stopped its Save; a `SettingsForm` doesn't use the browser's checks.
- **"Not saved yet." stays** beside the digest's line about what's saved ("It’s off. Not saved yet."), as §4.3 says. It no longer describes a Save: the bar's count does.
- **A Team's "2 turned off." counts the switches as they show**, changes included, as it did when they saved at once.
- **The stop link's Turn off saves through the form, and only its own change** (`saveOnly`). The digest can load, and be changed, before the Teams do and the link is read: that change stays unsaved, for the bar. A save already under way ends first, and then Turn off's own runs, so it isn't dropped. It can't race a Save, and if it fails, the switch stays off and marked, with why under its row and in the bar, whose Save tries again. Focus goes back to the switch once the save ends, as the form's settings are disabled while it runs.
- **`saveOnly` makes its changes and saves only them** (`saveOnly({ [key]: false })`), without clearing what the last Save said of other parts: a digest that failed to save still says why after Turn off has saved. If it fails, the bar says what it tried didn't save, "Your email from the Payments Team didn’t save: …", not "Nothing was saved. … Your changes are still here.", as nothing else was tried; with other changes left, it adds "Your other changes aren’t saved yet."
- **A way out during a save waits for any save chained onto it.** Turn off pressed during a Save saves alone once the Save has ended (`saveOnlyAfterSave`), and becomes the save under way at once, at the press. A link pressed during the Save, before or after Turn off, waits on the Save, and once it ends follows the save that has taken its place, deciding on what's left unsaved after the last: if Turn off saved, it goes without asking; if it failed, it asks. Before, whichever was pressed first decided, and a link pressed first left with Turn off's save still to come, its failure unsaid.
- **A `saveOnly` with nothing to send** leaves "Saved 3 changes." to its timer, and **a failing one** keeps what the API refused of the last Save's other parts, as a successful one does. It reads what the last Save said the moment it's said, not as last rendered, as a chained one starts before that has rendered; and the settings it lists to fix are those still marked once it has saved, not those of a part it has just saved.
- **Once a `saveOnly` has saved after a Save that saved nothing**, "Nothing was saved." is no longer true of the page: the bar's title is then the first thing that didn't save ("The Organization digest didn’t save: …"), over "Your changes are still here.", while the toast says what Turn off did.
- **The question waits for a save it didn't start.** A stop link's dialog can open over "Leave without saving?", as the Teams load after a Back or a link has asked: Turn off pressed there is a save under way. Until it ends, Discard changes and Save and leave are disabled, so they act on what it leaves; Keep editing, and Escape, still stay, as they lose nothing, and Keep editing keeps focus, so a save that never answers can't trap anyone. A status line in the question says "Saving your change…", then, if it failed, the bar's words for why ("Your email from the Payments Team didn’t save: …"), as the bar itself is behind the question; if it saved, nothing. The stop link's dialog still opens over the question, as it's what the person came for.
- **Focus stays in the question.** Closing the stop link's dialog over it gives focus back to the question, not to the switch behind it, and a save's end doesn't move focus out of a dialog that has it. Turning busy, the question gives focus to Keep editing if it was on a button it disables, or had gone, so Tab stays in it too.
- **Save and leave waits for a save chained onto it.** A stop link's Turn off pressed over the question while Save and leave saves is chained onto that save. Once Save and leave's own save ends, the question turns busy for Turn off's, as for any save it didn't start: it goes once nothing is left unsaved, or stays, with the failure in its line. Before, it went as soon as its own save had saved, and Turn off's failure, after the form had gone, was said nowhere. If Save and leave's own save failed, it decides on that once every chained save has ended, as without one: the question closes, and the bar says what didn't save, its own and Turn off's if it failed too.
- **"Your other changes aren’t saved yet." only for a change no line names.** When a `saveOnly` fails, such as Turn off chained onto a Save and leave whose own save failed too, and every unsaved change already has its own "didn’t save" line, the bar ends "Your changes are still here.", as the "Nothing was saved" bars do. It ends "Your other changes aren’t saved yet." while some unsaved change, such as one never tried, isn't named.
- **A Save and leave can't answer a later question.** Each has a token, which any answer makes stale, Keep editing and Discard changes among them. So once Keep editing has closed the question busy for Turn off, what that Save and leave still had to decide is dropped, and a link, Back or Sign out pressed while Turn off saves is decided by its own wait, as any way out during a save is: once Turn off ends, the question opens if anything is unsaved. Each decision that waits for a save's reload to render has its own timer, so one can't cancel another's.
- **Closing the question gives focus back to what had focus as it opened**, as it has no trigger for Radix to give focus back to. That's recorded as the question opens, not as the way out that opened it came: a save a link waited on may have given focus to a setting the API refused, which then gets it back. If what had it can't take it, as a setting disabled while a save runs, or there was none, as after a click on the page, it goes to the setting that last had it, or else the page's heading, never the page. Save and leave that didn't save, or a question opened from what has since gone, such as a link in the drawer, gives focus to the setting that last had it.
- **Nothing a form left waiting acts once it has gone.** If the form goes mid Save and leave, as when a session ends and the page goes to sign in, that Save and leave's token is stale, and the form neither schedules a decision nor moves the browser back to its entry.
- **A `saveOnly` after a Save that sent nothing**, as a setting couldn't be saved, keeps the bar's "1 setting needs fixing before this can save." and its link, whether it saves or not, as it keeps a failed Save's reasons.
- **Turn off's focus has no fallback.** If the button that had focus in the question as the stop link's dialog opened can't take it back, as the question has disabled it while Turn off saves, the question has already given focus to Keep editing as it turned busy.
- **Save and leave that didn't save gives focus back to the form**: to the first setting that can't be saved, or else to the setting that last had it, beside the bar that says why. Before, with what had opened the question still there, such as a sidebar link, focus was lost to the page, as the question has no trigger to return it to.
- **The question's line is only of the save it didn't start.** If that save saved, the line is empty, though the bar may still say what an earlier Save didn't save; if it failed, the line says only what it didn't save. Save and leave clears the line, as the bar says what it does.
- **A failing `saveOnly` lists only its own.** The settings it names to fix are those the last Save listed that are still marked, and any its own refusal has just marked, not every mark on the page, such as a cleared Time of day it didn't send; and focus goes only to one it has just marked.
- **Turn off's toast is the one exception to "the bar is the one place a form reports its save"**: once it saves, a toast says what stopped ("Team digest from the Payments Team turned off."), as the person arrived from an email and wants that said. The bar says what it says of any save. The toast comes only when what's saved has that group off, not merely when `saveOnly` resolved true, which it does when there was nothing to send, such as for a Team that has left the list.
- **The page's own clean-ups of its URL don't ask.** Taking a read stop link, or a Subscribe shortcut's draft, out of the URL is a change of the search, which the guard asks about. Neither is leaving, so `useReplaceSearch` takes `ignoreBlocker` for them. While a Back or Forward waits on the question, the browser is already on another entry, which a replace would rewrite as this page: so a clean-up then waits until the browser is back on the entry it was made on, by its key, as after Keep editing, and is dropped once the router shows any other entry, even one of the same page.
- **A change that no part holds isn't one.** This page's parts come and go with the Teams it loads: a change to a Team the Account has since left would be counted and never sent. `useSettingsForm` drops it, and counts only the settings a part holds.
- **A form's submit is only its own.** `SettingsForm` saves only on a submit of itself, as well as `Dialog` stopping its own, below.
- **A dialog's own form no longer submits a form it sits in.** React carries a submit up through a `Dialog`'s portal, so Send now's "Send to me", inside the digest's card, would also have saved the page's changes. `Dialog` stops its form's submit at itself.
- **No conflict here.** Neither the digest nor a Team's choices has a `version`, so "Discard mine and show theirs" can't happen on this page.
- **The bar's place with something after the form.** Slice 1 noted that a form with something after it shows only part of the bar as its last pixels scroll away. On Notifications the Subscriptions follow. The bar is wholly in the window, under the top bar, wherever enough of the form is on screen to hold it, and goes up with the form's end as that scrolls under the top bar, when the Subscriptions are what's on screen. The end-to-end test scrolls 30 Teams at 1280px and 390px.
- **What's left of #385's fix.** From your Teams' own mutation, its shared key, its overlay of pending saves, its rollback and its toast are gone. `usePendingReceives`, `pendingReceives`, `savesAhead`, `rollbackTo`, `whenNoneOut` and the scoped mutations stayed in `TeamEmail.tsx` for a Team's extra addresses, until slice 3 removed them.

### Slice 3: a Team's Notifications tab

Where slice 3 departs from the design, or fills in what it didn't say.

- **One form, two cards.** The Team digest card and "Who gets this Team’s email" are one `SettingsForm`, named "Team notifications of Payments", and the question on leaving says "on the Payments Team’s Notifications tab". The Team digest is one part ("The Team digest didn’t save: …"), and each extra address another, a PATCH of all three groups for each address that changed, at most four at once ("What it-team@contoso.example gets didn’t save: …", a part's `subject`). Then one reload, of the Team, and only if an address saved, for the Team digest's count of recipients and the Team's Activity, as the switches' own reload did; the Team digest's answer is what's saved of it, as its own Save had it. The keys and the parts are in `web/src/notificationSettings.ts`, beside the Notifications page's.
- **An address's part writes its own answer** into the Team's email, cancelling any load of it first, as a Team's part does on Notifications: the PATCH answers with one address.
- **The form is there for everyone who can open the tab, with a part only for what they can change**: the Team digest's for its Team owners and Organization admins, and the extra addresses', which only they are sent. Anyone else sees the Team digest as before, its fields disabled, and never a bar.
- **The Team digest's time is checked before saving**, as the Organization digest's is (slice 2), and a field its cadence hides goes back to what's saved as it hides. Its card no longer has a Save, and "Not saved yet." no longer describes one, so no form says it of a Save of its own now: `direction.md`'s Forms and fields drops that.
- **Add and Remove keep their dialogs**, and happen at once, with their toasts (§5). Adding saves only the new address: the other changes stay unsaved, as the form's changes are laid over what's saved. Removing an address takes its unsaved changes with it: it leaves the form as its removal is confirmed, not once its DELETE has answered, so a Save meanwhile neither counts it nor sends it, and nothing is refused for an address that's going. If the removal fails, it's back in the form as saved, with why under its row. While a save runs, Add an address and each Remove are disabled with the settings.
- **What the last Save said of a part that has gone goes with it, for good.** A part has gone once no part holds any of its settings, by their keys, not its name: an extra address being removed, or, on Notifications, a Team that has left the list. Its failure, and what the API refused of it, go from the bar and from under the setting, and its changes leave the bar's totals ("Saved 1 of 2 changes."). It's dropped from what the form keeps, as the change itself is, so it can't come back: not when an address whose removal failed is back in the form, which then says why the removal failed; not under an address added again with the same email. A Team renamed hasn't gone, as its settings are keyed by its ID: why it didn't save stays under its row, until a save of its settings, such as a stop link's Turn off, saves them. If a saveOnly's own parts have all gone, the bar doesn't say "Nothing was saved." of what's left, as an earlier Save may have saved some. A save that threw, which is of no one part, stays until the next change or save. If nothing is left to say, the bar says only what's still unsaved.
- **The switches' toasts are gone**: the bar is the one place a form reports its save. A row's "Gets 2 of 3." counts its switches as they show, changes included.
- **No conflict here, and no chained save.** Neither the Team digest nor an extra address has a `version`, so "Discard mine and show theirs" can't happen on this tab, and nothing on it saves alone (`saveOnly`), as a stop link does on Notifications.
- **The bar's place.** On a phone, the Team page's rail comes after the tabs, so the form has something after it, as Notifications has. The end-to-end test checks the bar is in view wherever enough of the form is on screen, at 1280px and 390px, and that the last address's switch, with focus, stays clear of it.
- **What's left of #385's fix is gone.** `usePendingReceives`, `pendingReceives`, `savesAhead`, `rollbackTo`, `whenNoneOut`, the extra addresses' scoped mutations, and the mutation keys only `whenNoneOut` read, have gone from `TeamEmail.tsx`. Nothing else in `web/src` counts mutations, so slice 7 has only the rule and its wording left.
- **#434, from slice 2's review.** A save's end gives focus back to the setting that last had it only if focus was lost: on the page, on what has gone, or on a disabled control of the form's. A live element outside the form keeps it, such as a sidebar link someone moved to while a save ran, so the question that then opens gives focus back to that link. And if the form goes while Keep editing waits for the browser to come back to its entry, every way out waiting on it goes, as on unmounting, rather than waiting on the gone form for good.

### Slice 4: a Team's Defaults tab, and the Mail connection

Where slice 4 departs from the design, or fills in what it didn't say.

- **Each page is one `SettingsForm`, with no Save in its card.** "Save Team defaults", "Save changes" and "Set up Mail connection" are the bar's Save. The question on leaving says "on the Payments Team’s Defaults tab" and "on the Mail connection".
- **On a Team's Defaults tab, each Lock is a setting of its own**, as on Defaults, and so is the default Key Vault: choosing "Another vault…" and typing its URI is one change. The URI typed stays while another vault is chosen, and counts only while "Another vault…" is; it's compared without case or the spaces around it. Days are compared as numbers.
- **Someone else's save first is the conflict §4.8 draws.** The API's 409 `version_conflict` doesn't say who, so the bar reads it from the reload of theirs: "Sam Rivera changed the Team defaults at 10:14, after you opened them.", the time of day as `Time` gives it. Until the reload comes, it says "Someone changed the Team defaults after you opened them." Every setting the person didn't touch shows theirs at once. **A save sends the `version` the person's changes started from**, kept from their first change until nothing is unsaved, not the one the reload brought. So after a conflict, Save and leave, or Save after another change, is refused again, and the only way on is "Discard mine and show theirs": Lookout doesn't merge two people's settings (§4.8). The same holds when a reload brings someone else's save while the person edits, before any Save: their changes still started from the version before, so their Save is a conflict, not an overwrite.
- **The card's footer keeps "Last changed by …"**, and "Not saved yet. Rotation bindings that follow a value change with it." while something is unsaved. Its "Saved. Rotation bindings that follow a value use the new one from their next rotation." has gone: the bar says it saved, and nothing else does.
- **What the API refuses about the default Key Vault** (`vault_not_available` and the other vault codes) goes under the Key Vault, or under the Vault URI, and the bar links to it. So the list of vaults has an ID, and takes focus (`tabindex="-1"`), when it's in a `Setting`: `VaultPicker` gained an `id`.
- **Another tab of a page whose tabs live in its URL waits for the question.** `useUrlTab` showed a tab as it was opened, before the URL followed. But a navigation the question keeps from happening never settles in `@tanstack/react-router` 1.170.46, `@tanstack/router-core` 1.171.39 and `@tanstack/history` 1.162.5 (its commit promise stays pending), so after Keep editing the Members tab stayed open, over a Defaults tab still holding the changes. Now, while a blocker is registered, which is while a settings form has something to ask about, a tab waits for the URL (`router.history._getBlockers()`, which the router itself reads). One thing that follows: the Team digest card's Edit, pressed with a Defaults tab unsaved, asks first, and focus then goes back to Edit, not to the Notifications tab.
- **On the Mail connection, the form is the Connection card alone.** Client secret rotation and Send a test email are actions, so they keep their own buttons: self-rotation its dialog (slice 6), the test its Send. So the bar sits between the Connection card and them, the one form in §7 with something after it. The end-to-end test checks the bar stays in view at 1280px and 390px wherever any of the form is on screen.
- **The client secret is a setting that's never read back.** What's saved of it is always empty, so typing one is a change, and it's empty again once it's saved. Entering a new one is how it's replaced, as the audit's row 12 has it: there's no separate action for it on this page.
- **The first setup has no bar until something is typed** (§13). Each setting it still needs then says so under itself, so pressing Save can go to the first and the bar can name each: "Enter the tenant ID of the mail app registration’s Entra tenant.", "Enter the application (client) ID of the mail app registration.", "Enter the shared mailbox’s address, such as lookout@contoso.example." and "Enter a client secret of the app registration: a new Mail connection needs one." An untouched empty form says nothing is wrong. **This departs from §4.7**, which shows an error once a setting has been left or Save pressed: one keystroke in the Tenant ID turns the three settings nobody has touched red. It's because `useSettingsForm` reads which controls are marked invalid as Save is pressed, before the page renders again, so a setting that only showed its error then wouldn't be named or focused. To fix after slice 2 merges, which is changing `useSettingsForm`: re-read the controls once the page has rendered, then show each error from the first Save.
- **What the API refuses about one setting goes under it** (§4.7's "a code about one field"): `invalid_sender_mailbox` under the Sender mailbox, `client_secret_required` and `invalid_client_secret` under the Client secret, `app_registration_claimed` and `client_id_in_use` under the Client ID. The Mail connection has no `version`, so two Organization admins setting it up at once (`mail_connection_conflict`) isn't a conflict here: the bar says the API's message.
- **The IDs, the mailbox and the client secret are compared without the spaces around them**, as the API trims them, so a client secret of only spaces is no change, and isn't sent.
- **Unticking a Lock puts back what it filled in over**, so ticking and unticking it on a blank value leaves nothing unsaved, and on a value the person had cleared leaves it cleared, still a change. A value typed over it stays. Once nothing is unsaved, or a reload brings a new version, it forgets what it filled.
- **A reload that fails keeps the form**, with its changes and the question on leaving, under the error, on both pages; the Mail connection keeps the cards after it too. It's replaced only when nothing has loaded, as Defaults does. So is a Team's page, and the frame around every Organization page, slice 1's Defaults included: a reload of the Team or the Organization that fails keeps the page, and only one that answers 404, or one with nothing loaded, takes its place. The Organization's error goes under each page's header, inside its `main`, as direction.md §3 has what's said of a whole page: `OrgLayout` hands it to `PageHeader` (`PageErrorContext`). On a Team's page it comes first, then the Team's. While a page is still loading, it has no header, so the Organization's error doesn't show until the page has loaded; that's accepted.
- **While the Connection card has unsaved changes, Send a test email says "Sends through the saved Mail connection, not your unsaved changes."**, in its muted 12px, as a test is sent through what's saved. It describes the Send test email button while it shows.
- **§13's Lock warning at 390px by 667px isn't checked end to end**: a new Team has no overrides for a Lock to clear. The bar rests after the card at the end of the page, so it covers nothing of the form there, which the test checks against the card's last line.

### Slice 5: Email › Extra addresses

Where slice 5 departs from the design, or fills in what it didn't say.

- **One form, three cards.** The Organization digest card, Allowed domains and the Notification contact are one `SettingsForm`, named "Extra addresses" ("You have 2 unsaved changes on Extra addresses."). The Allowed domains, Any domain and the Notification contact are one part, a PUT of all three with the `version` ("The Allowed domains and the Notification contact didn’t save: …"), as they're one resource; each address's version is another, a PATCH for each that changed ("The version for it-leadership@contoso.example didn’t save: …"), which writes its answer into the list, as slice 3's addresses do. Then one reload: of the Organization digest's queries if anything saved, and, if the settings saved, of the Teams and app registrations, whose extra addresses they may block. The keys and the helpers are in `web/src/extraAddressSettings.ts`.
- **The dry run happens at Save, before anything is sent** (§4.4), through a part's new `confirm`, which `useSettingsForm` asks once the settings are valid and before it sends any part. A Save narrows the domains if Any domain ends off and either was on, or a saved domain is gone. Then one dry run, of every change to the settings together (§13's question: "This blocks 3 extra addresses" reads as well for several), and if it would block any, the question, titled with what narrows: "Remove fabrikam.example?", "Turn off Any domain?", "Turn off Any domain and remove 4 domains?" (more than three domains are counted). **Block 3 extra addresses** saves every change, the versions too. **Cancel sends nothing at all**, not even a version that doesn't depend on it, so it's the abort it says: every change stays unsaved, the bar says what it said before Save, and focus goes back to Save. While it checks and asks, the bar and its status line say "Checking 2 changes…", and Save, which keeps focus, "Checking…", as nothing is being sent yet, and "Saving 2 changes…" once Block is pressed; the settings are disabled throughout, so nothing changes under the question, and a way out waits for it, as for any save, then asks if anything is still unsaved. Save and leave asks it too, over "Leave without saving?": Block saves and goes; Cancel closes both, and stays.
- **A dry run that fails fails the settings' part, and the other parts are still sent**, as a part's own failure would: a conflict (`settings_changed`) says so in the bar, and the API's refusal of the Notification contact goes under it. Nothing narrows without its question: a part whose `confirm` throws isn't sent.
- **The Admin version** has no dialog now. While any address is changed to it, a warning `Callout` under the table names each ("The Admin version names your Entra connections and their problems. Everyone who can read it-leadership@contoso.example or ops@contoso.example will see them."), and describes its `Select`; the Save confirms it (D12). Changing back to Member says nothing more, as before.
- **The Allowed domains are one setting**, compared as a set, so a domain removed and allowed again, or added and removed, is no change, and is put back in its saved place. Its dot is before the list of chips, whose name ends "not saved"; with every domain removed, the dot is before "No domains listed.". Removing a chip, or allowing a suggestion, gives focus to the next chip's button in that list, or the one before, or else "Add a domain", as the button that had it has gone.
- **"Add a domain" isn't a form of its own**, as forms can't nest. Enter in it adds what's typed, as Member search only picks, and doesn't save the page. What's typed and not added isn't a change, and Save doesn't send it. It's marked `notASetting` (`data-not-a-setting`), so what it says is wrong, such as "ops@tailspin.example" typed as a domain, isn't a setting to fix: Save neither names it in the bar nor moves focus to it, and Save and leave doesn't either.
- **The Notification contact is checked by the API, not before sending.** Its card checked it was one address as its Save was pressed; a `SettingsForm` reads which settings are marked invalid as Save is pressed (slice 4), so a check there would have to show as the person types, saying every half-typed address is wrong. Its `invalid_address` goes under the field, as a `refusal`, and the bar links to it, as the Mail connection's sender mailbox does. Spaces around it are no change, as the API trims them.
- **Someone else's save first** is §4.8's conflict, without who and when, as the settings have no `updatedBy`: "Someone changed the Allowed domains or the Notification contact after you opened them." A save sends the `version` the person's changes to the settings started from, from their first change until none is unsaved, as slice 4's Team defaults do, so a reload that brings someone else's doesn't make an overwrite of it.
- **Why the settings didn't save goes under the Allowed domains card**, or under the Notification contact when it's the only one of them that changed, or the one the API refused. A conflict is only in the bar.
- **The warnings under Any domain follow what the form shows**, not what's saved: "Team owners can send …" while it shows on, and "No domain is allowed …" while it shows none. They're the consequences to read before Save (§4.4).
- **Removing an address takes its unsaved change with it**, as on a Team's Notifications tab (slice 3): it leaves the form as its removal is confirmed, and its row stays, disabled, until the DELETE answers.
- **The toasts of each instant change are gone**: "Allowed fabrikam.example.", "Removed fabrikam.example.", "Extra addresses may be at any domain.", "Extra addresses must be at the allowed domains.", "The Notification contact is …", "Removed the Notification contact." and "… gets the Admin version.". The bar says it saved. What one of them said that only the save knows is kept there: a save that blocked extra addresses says so after its count, from the API's answer to the save, not the dry run ("Saved 2 changes. 3 extra addresses now get nothing until their domains are allowed again.", or after "Saved 1 of 2 changes." if a version didn't save), through a part's new `savedNote`. Adding and removing an address keep theirs, and so does the schedule's dialog, which stays a dialog (§5).

### Slice 6: actions that ask first

Where slice 6 departs from §5, or fills in what it didn't say.

- **The dialogs are `Dialog`s, not `ConfirmDialog`.** `ConfirmDialog` closes as its verb is pressed, before the request, so it couldn't show a failure. A role change reuses the Team page's own dialog for demoting and removing (`MemberChangeDialog`, which gains "promote"), and the Members page gets one like it (`RoleChangeDialog`). Each looks as §5 says: the question as the title, one paragraph, Cancel and the verb. A failure shows in the dialog, which stays open; Escape, the backdrop and Cancel do nothing while the request is out, so the dialog can say how it ends. That holds for removing a Team member too, which shares the dialog.
- **The verb keeps focus while its request is out** (`keepFocus`: `aria-disabled`, not `disabled`), and after a failure, as Save and leave does; a second press, or Enter in the Team dialog's form, sends nothing more.
- **A role change is a primary verb, unless it's your own demotion.** One press undoes it, as turning off from an email's stop link is primary for the same reason (direction.md §Switches). Making yourself a member is `danger-solid`, as you can't make yourself an Organization admin again; so is making yourself a Team member, unless you're an Organization admin, who still manages the Team (the server's `CanManage`) and can make themselves a Team owner again with one press. Removing a Team member stays red. Self-rotation's verb is primary both ways, as frame 7 draws it.
- **Your own role change speaks to you.** "Make yourself a member?" says you'll no longer see the Members page, and who can make you an Organization admin again. "Make yourself a Team member of Payments?" says you'll no longer be sent its Team owners' emails, such as requests to join (`ToTeamOwnersOf`); for an Organization admin, that you'll no longer be listed among its Team owners but can still manage the Team; for anyone else, what you can no longer do and who can make you a Team owner again. An Organization admin on a Team as a Team member is asked "Make yourself a Team owner of Payments?", which says what changes: the listing and the emails. Leaving a Team says an Organization admin can add themselves back. A Team role change also reloads whether you're an Organization admin once it's done. Once the page has changed around you, focus goes to the page's title (`main h1`); while your row's button is still there, it gets focus back.
- **Turning self-rotation off has "Keep self-rotation on" as its way out**, not Cancel, as direction.md §Dialogs says of a verb that turns something off. Turning it on has Cancel.
- **The "on" paragraph isn't frame 7's word for word.** "Delete the old one once the new one works" isn't what Lookout does: self-rotation switches to the new client secret once Entra issues tokens for it, and removes a superseded one once it expires (`server/internal/selfrotation`). A Mail or Key Vault connection rotates only through the Entra connection of its Entra tenant, and only if that tenant is registered to the Organization, so it says so. It names the connection the way its button does, which doesn't take a possessive. So: "Lookout itself will replace the client secret of the Mail connection before it expires, when the Entra connection of its Entra tenant can, and remove the old one once it expires. Turn it off here at any time." An Entra connection's leaves out "when … can". Off: "Lookout will stop replacing the client secret of the Mail connection, and email Organization admins Expiry warnings before it expires instead. Turn it back on here at any time." If the connection has a `problem` as the dialog opens, the dialog shows it too, in a warning `Callout`.
- **Self-rotation has no toast.** D11 gives one to a role change. The card shows the change at once: its status and its button both flip, and focus goes back to the button.
- **Demoting a Team owner who isn't the last one asks too.** Before, only the last Team owner's demotion asked, as it needs a replacement. Every role change now asks; the last Team owner's still asks who takes over, in the same dialog.
- **A Team role question names the Team as data**, as §5's does: "Make Sam Rivera a Team owner of Payments?", "Make Sam Rivera a Team member of Payments?", though direction.md §9 would say "the Payments Team" in a sentence. Their paragraphs and toasts use the sentence form.
- **The toasts.** "Made Sam Rivera a Team owner of the Payments Team." and "Made Sam Rivera a Team member of the Payments Team.", or "You’re now a Team owner of the Payments Team." and "You’re now a Team member of the Payments Team.", with "Avery Operator is a Team owner now." under it when a replacement took over. "Made Sam Rivera an Organization admin." and "Sam Rivera is no longer an Organization admin.", or "You’re no longer an Organization admin."
- **What a dialog sends is fixed as it opens.** If a reload flips the role, or self-rotation, under an open dialog, its verb still does what its title asked. A Team role dialog on your own row reloads whether you're an Organization admin as it opens, reusing a reload already out. Until it's sent, its words follow that, and whether they're the last Team owner; from then until it ends, its words, its verb's colour and its replacement are what it was sent with, so a reload that lands meanwhile can't redraw them, nor can picking someone else, as the search for who takes over is read-only meanwhile, and its toast names a replacement only if one was sent. After a failure they follow what's true again: a conflict (409) reloads the Team before the dialog says why. If they're now the last Team owner (`last_team_owner`), it asks who takes over, with focus on that search, as the verb that had it is disabled until someone is picked; the search is described by the alert, so a screen reader hears why. If their own Team role changed elsewhere, so they aren't a Team owner now (`replacement_not_needed`), it stops asking. Leaving or removing someone does the same. A 404, for someone who has left the Team or the Organization, reloads the Team once the dialog is closed, not while it's sent, as a reload without their row would take the dialog away; focus goes to the Members tab, as their row's button is about to go. A 404 for a Team that's been deleted (`team_not_found`) reloads the same way, and the page then says the Team wasn't found, with focus on its title. While it's sent, the search's results are marked disabled and don't look pressable.
- **The page-level error under the Team page's header, and the Members tab's for a role, are gone**: a role change's failure shows in its dialog.

### Slice 7: the guard

Where slice 7 departs from §9 and §10, or fills in what they didn't say.

- **The rule is `lookout/no-instant-save`**, a rule of the repo's own, in `web/eslint/noInstantSave.js`, on in `web/eslint.config.js` for every `.ts` and `.tsx` file, with no file exempt and no suppression anywhere. §9 says ESLint fails on "a `Switch`, `Select`, `Checkbox`, `Radio` or `Input` whose change handler sends a request, outside `SettingsForm`". It's wider than that in two ways. **Any element**, not only those five: a change handler is any `on…Change` prop, such as a `VaultPicker`'s `onUriChange`, or `onInput`, of any JSX element, native ones included; only a dialog's `onOpenChange` isn't checked, as opening a dialog isn't changing a setting. **Inside a `SettingsForm` too**: a control there sets the form (`form.set`), and the form's Save sends, so no control sends a request anywhere, and "outside `SettingsForm`" has nothing left to allow.
- **What counts as sending a request**: the handler, or a function of the same file that it calls or is (a declaration, an arrow, or `useCallback` of one), calls or passes on a mutation's `mutate` or `mutateAsync`, or a settings form's `save`, `saveOnly` or `saveOnlyAfterSave`, also once destructured, renamed or not (`const { mutate: send } = useMutation(…)`), submits a form (`requestSubmit`), calls `fetch`, or calls something from `src/api/` that returns a promise, by type information, such as `api.PUT(…)` or `setDefaultOrganization(…)`. A call into `src/api/` that sends nothing, such as `teamEmailQuery(…)`, passes, and so does reading from a `save`, as in `editing.save.reset()`. Only functions are followed, not every name: following `form` to `useSettingsForm({ parts })` would find the parts' own saves.
- **What it doesn't catch.** It reads the code as written, as the file's other rules do. It doesn't catch a function from another file that sends a request itself, or a handler that's an object's property; a change through a prop of another name, such as `onToggle` or `onRole`, or a `Switch`'s `onClick`; or a save on leaving a field (`onBlur`), in a `useEffect`, after a delay (`setTimeout`), or through `window.fetch`. And it can fail on a handler that doesn't save as it's changed: one that only hands on a callback that saves later, such as a dialog's, or a typeahead that searches through `src/api/` as it's typed.
- **One prop renamed, not exempted.** On `main` the rule failed once: `MembersPanel`'s `onChange` on a Team's page, which is the role change or removal that slice 6's dialogs run once confirmed, not a control's change. It's now `changeMember`, so its name says it's an action.
- **What's left of #385's fix: nothing.** Slice 3 removed the last of the shared mutation keys and counts (`usePendingReceives`, `pendingReceives`, `savesAhead`, `rollbackTo`, `whenNoneOut`, the scoped mutations), and no `mutationKey`, `useIsMutating` or `useMutationState` is left in `web/src`. What #385's fix also did that's still true stays: Add and Remove an address, which happen in their dialogs, cancel a load of the Team's email before writing their answer, and #385's case is still tested (`TeamExtraAddresses.test.tsx`, `Notifications.test.tsx`, and the two "#385's case, kept" tests in `settings-save.spec.ts`). No test was removed.
- **Its tests** are `web/eslint/noInstantSave.test.ts`, run with the unit tests: 17 handlers it fails on, 8 it passes, through the app's own config with type information, as `pnpm lint` runs it; a check that it's on for every file; and `TeamEmail.tsx` itself, which passes as it is and fails once an extra address's `Switch` calls a mutation as it's pressed. A fixture that doesn't parse fails the test, so none passes for nothing.
- **`direction.md`**: Saving settings names the rule; Switches says a switch never saves as it's pressed, as on a page it's always in a `SettingsForm`; and the colour scheme's "Like a `Switch`, a choice takes effect when made" says the opposite now.

### Simpler saving (#417)

Owner-approved on 2026-12-02. Most of the follow-ups to slices 1 to 7 (#420, #434, #453) came from two features: the stop link's Turn off saving through the form alone, and ways out held silently during a save. Both are gone, and a hang now ends.

- **The stop link's Turn off is an action**, as any confirmed dialog's verb is (§5), not a save of the form. It waits for a save from the bar already under way, so the two can't race, then sends one PUT of that Team's choices, built from what's saved then, with that group off. The dialog stays open while it's sent, "Turning off…", with Keep getting them disabled, and shows the API's message if it fails; nothing on the page changes then. Once saved, it closes, a toast says what stopped, and focus goes to the switch. The form's changes stay as they were. So `saveOnly` and `saveOnlyAfterSave` are gone, and with them what a save alone kept of an earlier Save's outcome, a save chained onto another, and Save and leave waiting on one. This replaces slice 2's notes on `saveOnly`, and the guard no longer lists them (slice 7).
- **A way out during a save opens the question at once**, if something is unsaved, in the saving state it already had for a save it didn't start: "Saving your change…", Discard changes and Save and leave disabled, Keep editing and Escape still stay. With nothing unsaved, as late in a save whose parts have all answered and only its reload is left, a way out, Sign out included, doesn't ask: it goes once the save ends, as a link then does. It's decided once the save ends, as before: if everything saved, it answers itself and the ways out go; if not, it stays, saying why, and Keep editing gives focus to the first setting to fix. Before, the press did nothing visible until the save ended (#417). While the question closes after a save that left nothing, it still says the count it asked about, not "0 unsaved changes" (#420).
- **A part's save fails after 30 seconds without an answer** (`SAVE_TIMEOUT_MS`), with "Lookout didn’t answer within 30 seconds, so it may not have saved. Check your connection, then save again." So a hang becomes a failure the bar, and an open question, already say. The request isn't cancelled, and the form doesn't write an answer that comes later; a Team's email part, which writes its own answer into the list of Teams, writes one only while it's still the latest request for that Team, so an earlier one can't overwrite a newer save. The reload after a save has the same 30 seconds, and counts as done once they pass, so a save always ends. A part's `confirm` has no limit of its own, as it may be waiting on a person, but a request it sends does: the Allowed domains' dry run fails after 30 seconds as a save does. The stop link's Turn off has the same limit, on its wait for a save and on its own request, so its dialog can always say why and be closed.
- **Not done:** the bar's list of settings to fix is still read from the rendered `aria-invalid` (#426). It didn't fall out of this change.
