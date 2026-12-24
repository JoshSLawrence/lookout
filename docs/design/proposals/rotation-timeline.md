# The rotation schedule as one line

**Status: approved by the owner on 2026-12-23, with every recommendation, the last three among them (§11). Built: slice 1, the Organization defaults (§13), slice 2, Teams and Rotation bindings (§14), slice 3, dragging and keys (§15), slice 4, the Lifetime as a number (§16), slice 5, the grace period (§17), and slice 6, the binding's page with dates (§18).** That's every slice (§10). [`direction.md` §3](../direction.md#3-component-patterns) (Rotation schedule) is the guide to it as it is.

**Mockup:** [`rotation-timeline/mock.html`](rotation-timeline/mock.html). Open it in a browser: no server, no network. It starts dark and has a Light control. Everything in it works: drag a point, focus one and use the arrow keys, or type a number. It shows the Organization defaults, a Team's defaults, a Rotation binding's dialog and page, three values a day apart, deletion on the day of expiry and 7 days after, Lifetimes of 27 and 86 days and one over the longest allowed, 390px, and the Unmanaged client secrets card.

Code references are `path:line` at `b872de47`. A sentence marked _(inference)_ is my reasoning, not something I read in the code.

## 1. Summary

Creation, Heads-up, rotation, Deletion warning and deletion are five points in the life of **one** client secret. Today the Lifetime is a select, three more are numbers in two cards, out of time order, named "offset" and "threshold" (`web/src/pages/org/DefaultsPage.tsx:445`, `:550`), and the last isn't a setting.

The design: **one card, "Rotation schedule", read in time order.** One line with five points, a name and a number of days under each; then a number box for each point, in the same order, the Lifetime first. A point and its box are the same setting: move one and the other follows. Points can't cross: the server already refuses that (`server/internal/rotationpolicy/rotationpolicy.go:513`, `:518`, `:528`).

New with this design is a **grace period**: Lookout deletes a superseded client secret 0 to 7 days after it expires, 0 unless set, so that someone who looks in Entra when an application stops working sees that it expired rather than nothing. The last point slides right for it. And the **Lifetime becomes any whole number of days**, up to 730, in place of five fixed choices. Both need the server (§6, §8). The rest needs only the words of seven error messages changed.

The slider alone and the numbers alone were considered: the first has nowhere for exact values, Locks or errors, and the second can't be touched. This is both.

## 2. Decided by the owner, 2026-12-23

| | Decision |
|---|---|
| Design | Points you drag, with number boxes under them, on the Organization, a Team and a Rotation binding |
| Look | One line, five dots, a name and the days under each; a lock symbol in place of a Locked dot; no flags or boxes |
| The first point | The Lifetime: the day the client secret is created, always at the left end |
| Names | "Heads-up email", "Rotation", "Deletion warning email", each "days before expiry"; error messages reworded to match |
| The word | "Rotation schedule". The glossary avoids "timeline", for Activity |
| Deleting | A "Grace period" of 0 to 7 days after expiry, 0 by default, set by the Organization, a Team and a binding, with Locks. Expiry itself never moves. The dotted tail stays |
| Lifetime | Any whole number of days, up to 730, in a number box with quick picks. One "longest Lifetime" replaces the checkboxes of allowed ones |
| Neighbours | A point stops a day short of the next; it never pushes it |
| The axis | The last 60, 90, 180, 365 or 730 days, whichever fits, growing as needed |
| Unmanaged client secrets | A card of their own, with no line: three number boxes for their warning emails, and a box for each where more were saved |
| Going back to a default | A link: "Follow the Organization default", "Use the Payments Team default" |
| The binding's dialog and page | The same control in the dialog; the page gets the line with real dates and today |
| The control | Hand-built. Radix's slider sorts its thumbs, can't lock one, and jumps to a press |
| Cut | The "Expiry and deletion" row. The last point has a number box like the others |

## 3. The line

- **The line** runs left to right in time. It's `--border-strong` until the rotation, `--accent` from the rotation to expiry (both client secrets work), and dotted after expiry.
- **The points:** Created and Expires `--fg`, the two ends; Heads-up and Deletion warning `--fg-3`; Rotates `--accent`. 14px, with a 44px target on those that move.
- **Under each:** its name, then its days: "Rotates", "30 days". The first says "Created", "lasts 180 days"; the last "Expires", "deleted that day".
- **The first point is the Lifetime.** It's always the left end of the line, and has the states of the others: hollow when it follows the level above, a lock when Locked, red with an error. **It isn't dragged.** It can't move, being the end; and a drag that changed its number while it stayed put, or that rescaled the whole line under the pointer, would be harder to follow than its box, which is the first row under the line. It has no hover ring, grab cursor or slider role.
- **A break in the line**, two short slanted strokes just after the first point, when the scale can't hold the Lifetime (180 days against the last 60). It says the days between are left out. When the whole life fits (27 days, 60), there's no break and every distance is true.
- **A value that follows the level above is a hollow dot**; one set at this level is filled.
- **A Locked value is a lock symbol** in place of the dot. Locked by the level above, it's grey and doesn't move. Locked at this level, by ticking this page's own Locked box, it keeps its colour and still moves, since whoever Locks it may change it.
- **One sentence** stays under the line, with the number: "Applications have **30 days** to pick up the new client secret: from the rotation until the superseded one expires, both work."
- **Cut** from the first round: the flags, the tick numbers, the words inside the bar, the caption, and the mark of where a saved value was. Nothing says the scale but the break, as each point says its days. The fade at the left end went with the first point.
- **Names that would collide** (16, 15, 14, or five names at 390px): a name moves down a row only when it would cover its neighbour, and may sit up to 12px off its point if that saves a row. At rest, at full width, with the defaults, the five are one row. At 390px "Heads-up email" shortens to "Heads-up", the first loses "lasts", and the five take two rows.
- **The scale:** the smallest of 60, 90, 180, 365 and 730 days that holds the largest value with a fifth to spare, never more than the Lifetime. It's chosen when the page loads, when a typed value is finished and when a drag ends; it grows, and never changes under a moving point.

## 4. The last point

- At 0, one point: "Expires, deleted that day". Slid right, a small fixed dot stays at expiry ("Expires, stops working") and the point becomes "Deleted, 3 days later", with a dotted line between.
- **The line keeps room to the right of expiry while it can be edited**, as a faint dotted tail, so the point has somewhere to go and nothing shifts when it first moves. A line that can't be moved keeps only the room it uses.
- **Those days are drawn at their own scale**, 14px a day (9px at 390px). To the scale of the rest, 7 days would be 25px beside 180.
- Its box: "Grace period", `0` days after expiry. "How long Lookout leaves the superseded client secret in Entra after it expires: 0 to 7 days. It no longer works, but anyone looking for it can see that it expired."

## 5. The rows, Teams and bindings

| Row | Box | Help |
|---|---|---|
| Lifetime, the first row under the line | `180` days, with quick picks (§8) | How long a new client secret stays valid, from the day it's created: 7 to 730 days. |
| Heads-up email | `40` days before expiry | Tells the Team that a rotation is coming. |
| Rotation | `30` days before expiry | Lookout creates a new client secret and writes it to Key Vault. The one it replaces is now superseded, and keeps working until it expires. |
| Deletion warning email | `15` days before expiry | Says the superseded client secret is about to expire and be deleted. |
| Grace period | `0` days after expiry | as §4 |

- The glossary keeps **Rotation threshold** as the name of the number, and says **superseded client secret**, never "old"; the page does too.
- **A typed value isn't corrected.** One that breaks the order shows its error under its box ("The Heads-up email must go out before the rotation: more than 30 days before expiry."), turns its point and name red, and blocks Save.
- **Saving:** a drag sets the same form value typing does, so the dot and "not saved" on its row, the save bar, Discard and the leave question need nothing new. Nothing saves as it's dragged.
- **A Team:** a blank box follows the Organization, as today, and its point is hollow. Dragging a hollow point, or typing, sets the Team's own. The link, or clearing the box, goes back.
- **A binding** keeps today's behaviour, which isn't "blank follows": its boxes start filled with the value in force, and a value equal to that follows it (`web/src/components/Bindings.tsx:1350`). So dragging a point back onto the default follows it again.
- **Hollow and Locked points are walls** for their neighbours, at the value in force now.
- **A default that later changes** and crosses a value set below it is let through by the server, and a binding whose values no longer fit stops rotating and says why (`server/internal/bindings/rotate.go:384`; ADR-0015). The line draws each point where it is, the one out of order in red, and it can be dragged back.
- **Keyboard:** each movable point is a `slider` named by its row, with its value in words ("40 days before expiry, Organization default"). Left and Right move it the way they point, a day at a time; Up and Down add and take a day; Page Up and Page Down a week; Home and End its limits. The boxes are the exact way in.
- **Touch and motion:** a point takes the drag only on itself, so the page scrolls from anywhere else, and a press on the line moves nothing. Points settle in 180ms when a number is typed, and not at all under reduced motion.

## 6. The grace period

**Glossary.** New: "**Grace period**: how many days after a superseded client secret expires Lookout deletes it: 0 to 7, 0 unless set. Until then it's still listed in Entra and no longer works." Three entries change: Superseded client secret ("…until it expires, and is deleted once its grace period has passed"), Cleanup ("…on schedule when it has expired and its grace period has passed") and Team default (a fifth value). Propagation wait lists "grace period" as a word to avoid; that goes, as the words now mean this.

**Layers:** the same as the other three: an Organization default that can be Locked, a Team default, a binding's own value, inherited live. **The rule:** a whole number, 0 to 7. It has no rule with the other three, as it's on the far side of expiry.

**Which client secrets**

| | |
|---|---|
| A Rotation binding's superseded client secret | Yes |
| One an interrupted rotation left | Yes: it's tracked as superseded, so it takes the same path with no special case |
| A Forced cleanup | Ignores it, and deletes now, as it already does before expiry |
| A connection's own (self-rotation) | Unchanged. It has its own table and cleanup, and only Organization admins see it |
| An orphaned client secret | Unchanged: Orphan handling decides |
| An unmanaged Expired client secret | Unchanged: a person cleans it up |

**While it waits**, an expired superseded client secret must never read as an Expired one that someone has to act on. It doesn't today, and that holds:

- The Expired count and filter take only unmanaged client secrets, and a tracked superseded one is managed (`server/internal/db/queries/app_registrations.sql:407`). No change.
- "Superseded, still working" counts only those not yet expired (`:417`), so a waiting one leaves it, which is right. It's then in no count; I'd add none.
- The binding's page and the app registration's list show a superseded one's pill from its expiry: "Cleanup in 12 days", then "Cleanup due" (`web/src/labels.ts:1620`). The API adds `cleanupAt`, expiry plus the grace period, and the pill counts to that. Once expired, the date under it reads "Expired 13 Feb". The "Superseded" pill stays.
- Three places assume deletion at expiry and need the grace period added: the query that finds bindings due a cleanup (`server/internal/db/queries/bindings.sql:590`), the check in the cleanup itself (`server/internal/bindings/cleanup.go:116`), and the digest's upcoming cleanups (`server/internal/db/queries/digests.sql:307`).
- A paused binding's cleanups wait, as now. A binding deleted during the grace period leaves the client secret unmanaged and Expired, as one deleted before expiry does today.

**Emails.** The Deletion warning still counts from expiry, so its rule with the rotation doesn't change. When the dates differ it says both: "expires on 13 Feb, and Lookout deletes it on 16 Feb". Deleted goes out when Lookout deletes it, so after the grace period, and says when it expired. No new email at expiry.

**When the setting changes**, nothing is stored against a client secret: each cleanup run reads the value in force. Lower it, and those already past the new date go at the next run. Raise it, and those not yet deleted wait longer.

**Migration, API, audit.** A column on the Organization defaults (0, with its Lock), and a nullable one on Team defaults (with its Lock) and on Rotation bindings; `binding_policy_view` gains it. The API gains `gracePeriod` beside the other defaults, `gracePeriodDays` in overrides and effective values, and `cleanupAt`. The rule is added in Go, in `web/src/rotationPolicy.ts` and in the shared vectors. Audit entries for defaults carry it as they do the others, and a Lock lists what it clears. **Cost:** the largest slice here. It touches the rules in three languages, three queries, two emails and three forms, but adds no new kind of thing: each is a fifth value beside four.

## 7. Unmanaged client secrets

A card under the schedule: "Client secrets Lookout doesn't rotate. It only emails before they expire. These apply to the whole Organization." One setting, "Expiry warning emails": **three number boxes in a row**, `30` `14` `7`, then "days before expiry". An empty box sends one fewer. It replaces a text box that takes a comma-separated list.

The server keeps a list of any length, and that doesn't change. An Organization that saved more than three sees a box for each; boxes emptied past the third go on Save. Nothing is lost, and there's no migration.

## 8. The Lifetime

The five Lifetimes (90, 180, 365, 545, 730) are Lookout's own choice: Entra takes any length, and the `lifetime_days` columns already allow 1 to 730. So the Lifetime becomes a typed number.

- **The control:** a whole-number box, "`180` days", with four quick picks beside it (90, 180, 365, 730; only those the Organization allows), on all three layers. A Team's blank box follows the Organization; a binding's starts filled, as its other values do. **No second slider:** over 730 days a pixel is a day on a wide screen and more than two on a phone, and a second thing to drag would compete with the line under it.
- **"Lifetimes a Rotation binding may choose"**, the five checkboxes, becomes one number, in the Lifetime's row, under its box, on the Organization defaults only: "**Longest Lifetime a Team or Rotation binding may choose**", `730` days. Help: "A Team or a Rotation binding can set its own Lifetime in place of the default, but never longer than this." While the Lifetime is Locked the box is disabled and says why: "Not used while the Lifetime is Locked: every Team and Rotation binding uses the default." An existing list becomes its largest value. That loosens it: a list of 90 and 365 allowed exactly those two, and now allows every whole number from 7 to 365, so 200 and 30 too. An Organization that wants one exact value still Locks it. No shortest: shorter is the safer direction, it costs only more rotations, and the floor covers the absurd.
- **A floor of 7 days.** The order rules alone would allow 4 (1 < 2 < 3 < 4). The schedulers aren't the limit: rotations are looked for every minute and cleanups every 10 (`server/internal/bindings/rotate.go:48`, `cleanup.go:38`). The limit is the Failing rule: within 3 days of expiry, one failed rotation makes a binding failing (`rotate.go:42`). Under a week, nearly every rotation happens inside that window, so every hiccup alarms. At 7, the rotation can still be 5 days before expiry.
- **Nothing saved breaks:** every Lifetime in use is one of the five, all 90 or more.
- **The Entra tenant's `passwordLifetime` cap** stays as it is: a Lifetime over it is refused, and a longest Lifetime over it warns, as an allowed Lifetime does today.
- **What relies on the five**, all of which changes: `Lifetimes` and `notOffered` (`server/internal/rotationpolicy/rotationpolicy.go:33`, `:546`; `layers.go:246`), the fixes in error messages that list the choices ("Choose 90, 180 or 365 days" becomes "Choose 365 days or less"), `LIFETIMES` in `web/src/rotationPolicy.ts:27`, the `LifetimeDays` enum (`openapi.yaml:8854`), the CHECK on `allowed_lifetime_days` (migration 8), the shared vectors, and the three forms' selects. I found nothing in rotation, notifications, digests or self-rotation that reads the list.
- **Rules and API:** `lifetime_not_offered` becomes a range rule (7 to 730); the three `allowed_lifetimes_*` rules become one range rule and "at least the default" for the longest, with today's policy-cap warning. `lifetime.allowedDays` becomes `lifetime.maxDays`, which breaks any API client but the web app.
- **On the line:** a Lifetime the scale holds shows the whole life with no break (mock, 27 days). At 86 the scale is the last 60 days, so the break is there, as for longer ones. Lowering the Lifetime below the Heads-up moves nothing: those points go red at the left end, with their errors, as typing 90 under a 100-day Heads-up does today.

## 9. Details

- **Colour:** tokens only, no new ones. Names are `--fg` and days `--fg-2` on the card; the points are at least 3.4:1 against it in both themes. Red is kept for errors: a deleted point isn't red.
- **Nothing that isn't a control looks like one.** The only squares on the page are the Locked boxes.
- **Read-only:** a Team member sees the line, not movable, above today's list of values. A binding's page has it in its Rotation card, for its current client secret, with dates under the points and a Today mark.

## 10. Slices

Each is one pull request. The line comes first, with its last point fixed, and the grace period after, end to end: the line needs no server, and the grace period is then one more point on forms already rebuilt, not edits to forms about to be replaced.

1. **Organization defaults (M).** *Built (§13).* `RotationSchedule`, not yet movable, with all five points; the Lifetime's row is under the line but still a select, so that no server rule changes: the card, the rows renamed and reordered, the Unmanaged client secrets card with its three boxes, the seven messages reworded in Go and `web/src/rotationPolicy.ts`, `direction.md` and `/dev/components`.
2. **A Team's Defaults tab, the Team member's view and the binding dialogs (M).** *Built (§14).* Hollow, filled and Locked points, and the two links.
3. **Dragging and keys (M).** *Built (§15).*
4. **The Lifetime as a number (M).** *Built (§16).* §8, a slice of its own: the rules in Go, TypeScript and the vectors, the API, the migration of the list to its largest value, and the box on all three forms. It needs only slice 2, so it can come before the dragging.
5. **The grace period (L).** *Built (§17).* §6, with the last point and its box on all three layers. If it's too big to review, it splits into the server with the Organization's setting, then Teams and bindings.
6. **The binding's page, with dates (S).** *Built (§18).*

Tests that matter: a unit test each for the scale and a point's limits; a component test that an arrow key stops a day short of a neighbour and that a point Locked from above isn't a slider; one end-to-end step that drags a point, sees "1 unsaved change" and saves. For the grace period: the vectors, and a cleanup test that one expired 2 days ago waits under a grace period of 3 and goes under 1, and that a Forced cleanup ignores it. For the Lifetime: the vectors, and a migration test that a list of 90 and 365 becomes 365.

## 11. Decided last

Nothing is open. The owner settled the last three on 2026-12-23, each as recommended.

1. **The shortest Lifetime: 7 days** (§8), rather than none beyond the order rules, which allow 4.
2. **The first point isn't dragged.** It's set in its box only, as it never leaves the left end (§3), and takes no arrow keys either.
3. **The first point's words: "Created", "lasts 180 days"**, as its number isn't days before expiry like its neighbours'. Under 440px it's "180 days".

## 12. Unsure of

- I haven't read the Deletion warning and Deleted emails' templates, only that their data carries the expiry. The wording in §6 is a proposal.
- The fixed scale after expiry (§4) is honest only because the line is dotted there and each point says its days. If it misleads in use, drop the scale difference by showing the grace period only as a number.
- "Applications have 30 days" holds for a scheduled rotation. After a Forced rotation the superseded client secret keeps its own expiry, so the overlap can be longer; the binding's page, with real dates, is exact.
- The break is drawn as `//`. It reads as "days left out" to me; if it doesn't to the owner, the fallback is a short dotted stretch.
- Entra limits how many client secrets an app registration holds. At a 7-day Lifetime with a 7-day grace period about six superseded ones wait at once; I haven't checked that limit.
- Whether an Organization's Expiry warnings may be empty: the rules I read refuse only out-of-range and repeated values, so I've assumed three empty boxes save.

## 13. As built (slice 1)

Where the build differs from the sections above, or settles something they left out, and why:

- **Every message about these numbers uses the page's names**, in Go, TypeScript and the shared vectors, which hold their words. The order rules end with a fix, which the mockup leaves out: it says whom to ask when a value is Locked, and the vectors check that it never asks to change one.
  - "The Heads-up email must go out before the rotation: more than 30 days before expiry. Send the Heads-up email earlier or rotate later."
  - "The Deletion warning email must go out after the rotation: fewer than 30 days before expiry. Send the Deletion warning email later or rotate earlier."
  - "The rotation must come after the client secret is created: fewer than 90 days before expiry, its Lifetime. Rotate later or choose a longer Lifetime."
  - "The Heads-up email must go out after the client secret is created: fewer than 90 days before expiry, its Lifetime. Send the Heads-up email later or choose a longer Lifetime."
  - "The rotation must be at least 1 day before expiry.", and the same for the Heads-up email and the Deletion warning email.
  - "Each Expiry warning email must be 1 to 730 days before expiry."
  - "Two Expiry warning emails are on the same day. Change or empty one."
- **An order message doesn't repeat the value that's wrong**, as the old ones did ("The heads-up offset (100 days)…"). It's in the box above the message. A Rotation binding's page, which says why its values can't be used, has no box, but its Details show each value in force and where it comes from.
- **The line ends at expiry**, with no room or dotted tail after it, until the grace period (slice 5). So the last name ends with the line, as the first starts with it.
- **The Lifetime's help** doesn't give a range while it's a select: "How long a new client secret stays valid, from the day it's created."
- **The link from Notifications** still goes to `#notification-timing`, now the Rotation schedule card, and reads "Defaults' Rotation schedule", as no card is called Notification timing any more.
- **The audit log and the lists of what a Lock clears** name the values as the glossary does ("Rotation threshold"). So did a Team's and a binding's forms, and the lists of their values, until slice 2.
- **A number being typed keeps the line's scale**; it's refitted on leaving the box or on saving. If a press takes the focus, it's refitted once that press has clicked (since slice 2): a refit can move what's under the line by a row of names, and the press would miss.

## 14. As built (slice 2)

- **One set of rows.** The line and its four rows are `RotationScheduleFields`, which all three forms use, so their names and help can't drift apart. Each form says only where a value comes from and what a change does.
- **A Team's tab stays one card**, "Rotation bindings": the Key Vault first, then the line and its rows.
- **The list of values** a Team member sees under the line, and a binding's Details, use the page's names and the line's order too, with what the days count: "Heads-up email: 45 days before expiry · Team default". The Lifetime stays "180 days".
- **On a binding with no Team default for a value**, the link is "Use the Organization default".
- **A link is only on a value set here and not Locked.** A Team that Locks a value has to hold one, so going back would only lead to an error: it unticks Locked first.
- **A binding's rows say what each value does and, on a line of its own, where it comes from.** The mockup has only the second.
- **A hollow point with an error stays hollow**, in red: the value is still the level above's.
- **Expires is filled at every level** until the grace period (slice 5): nobody sets it yet.
- **A binding's Lifetime no longer allowed is still an option in its select**, so the box and the line agree. Saving it is refused, as before.
- **The messages for a value Locked above** use the page's names too: "The Payments Team's defaults lock the rotation to 21 days before expiry. Leave it at 21 days, or ask a Team owner to unlock it.", and "The Organization defaults lock the rotation, so no Team can set its own."
- **The message for a Lock with no value** does as well: "A Lock holds the value every Rotation binding of the Team uses, so set the Heads-up email to Lock it, or leave it unlocked to follow the Organization default."
- **Values a day apart:** their names never overlap, but their points partly cover each other, as at 14px they're wider than a day on the 60-day scale.
- **A value Locked while a binding's dialog is open** shows the Lock's number, on the line too, and no link. What was typed comes back if the Lock goes.
- **A lock is grey only for a value Locked above.** One Locked at this level keeps its point's colour, even with its box empty.
- **What the API refuses in a binding's dialog** shows under its row until one of the values changes, and doesn't disable Save: a Lock that's been lifted since can be tried again as it is. Once the form has loaded the Lock, its error goes.

## 15. As built (slice 3)

- **A point out of order is let back from where it is**, a day at a time, and no further out: its limits take in the value it has. In the mockup it jumps to the nearest day in order. Where its neighbours leave it no day at all, they don't hold it, as in the mockup.
- **Points nearer than 44px to each other** share the space between them, so that a press goes to the nearer one, even where they overlap. In the mockup the later one covers its neighbour.
- **A neighbour with no number holds nothing**, such as one whose box is empty on the Organization defaults: it has no point, so a point can be moved past where it was. Once it has a number again, whichever is out of order is red.
- **A press without a move changes nothing**, even on a hollow point, or on one whose value is off the scale and so drawn at its start.
- **The scale can shrink as well as grow** when a drag ends or a key is pressed, as it does when a typed number is finished.
- **Only the points are sliders**, with the names on the line hidden from screen readers. As a row's box and its point have the same name, tests find the box as a `textbox`.
- **For the grace period (slice 5):** the last point's days go the other way, so it needs its own limits (`limitsOf`), its own place for the pointer, and Left and Right the other way round.

## 16. As built (slice 4)

- **The rules' names:** `lifetime_range` replaces both `lifetime_max` and `lifetime_not_offered`, `lifetime_not_allowed` stays, for one over the Organization's longest, and the three `allowed_lifetimes_*` rules are `max_lifetime_range`, `max_lifetime_below_default` and `max_lifetime_policy_cap`.
- **A Lifetime out of range is the only error it causes.** The rules that compare it with the other values wait until it's 7 to 730, so nothing says "fewer than 1 days".
- **At 7 days**, the built-in 40, 30 and 15 days don't fit: the rotation and the Heads-up email each say they must be fewer than 7 days before expiry.
- **The longest's range is checked even while the Lifetime is Locked**, as it's still saved. Ticking Locked puts back the longest as saved, so its disabled box never holds a number that can't be.
- **The Organization's own quick picks** are all four, whatever its longest: one over it is an error on the longest, which says to raise it.
- **The line stays still while a Lifetime is typed**, since on the way to 180 it's 1, then 18. It's redrawn when the number is finished, or a quick pick pressed.
- **A Lifetime that wasn't on a narrowed list may be allowed now.** With a list of 90 and 365, a binding of 180 days was refused and didn't rotate. Upgraded, the longest is 365, so it rotates again.
- **Migrating down** can't bring back a list, so it's each of the five up to the longest. A Lifetime that isn't one of the five stays as it is, and the earlier version won't rotate with it until someone changes it.
- **For the grace period (slice 5):** its column and rules need nothing from the Lifetime's. A setting that belongs to another goes in its row as `nested`.

## 17. As built (slice 5)

- **Four emails changed, not two.** The Heads-up and Rotated emails said that the superseded client secret is deleted when it expires, so with a grace period they give the date it's deleted too. With none, every email is word for word as it was.
- **The Deletion warning is about expiry when the dates differ**, as that's when something can stop working: its subject, title and pill say "expires on 2 Dec 2026", and its text and table add when Lookout deletes it.
- **`cleanupAt` is on both kinds of client secret in the API**, a binding's and an app registration's, as both pages show the pill. It's null on one that isn't superseded.
- **`gracePeriod` is required in a save of the Organization defaults**, and `gracePeriodDays` in a Team's Locks, as every other value there is. An API client that leaves one out is refused, rather than setting it to 0 unawares. A Team's or a binding's own may be left out, which follows the default.
- **"Expired 13 Feb"** shows only under a pill that's counting down a grace period. With none, the date under "Cleanup due" is bare, as before.
- **Two of a binding's dialogs** assumed deletion at expiry. Clean up, on one that has expired and is waiting, says that nothing can sign in with it, rather than that something may stop working. Delete says when Lookout would have deleted it.
- **A grace period with no number** has no point, as the others: the small dot at expiry stays, and so does the room after it.
- **A lower value takes effect at the next cleanup run**, within 10 minutes, and that includes one lowered by a Lock or by a transfer to another Team, whose preview lists the change.
- **Migrating down** loses every grace period, and a client secret that was waiting is deleted at the earlier version's next cleanup run.
- **For the binding's page with dates (slice 6):** `RotationSchedule` takes `gracePeriod`, and with no `move` keeps only the room it uses. Real dates come from the current client secret's `endAt` and the binding's effective `gracePeriodDays`: its `cleanupAt` is null until it's superseded. The names under the last two points ("Expires, stops working" and "Deleted, 3 days later") are written in the component, so dates need a way in.

## 18. As built (slice 6)

- **The server didn't change.** A client secret's creation date is the `startAt` Entra gives, which the page already loads with its app registration. Its expiry is the binding's, and the other dates count back from that with the values in force, as Next rotation does.
- **There's no line** when either date isn't known, once the client secret has expired, while the binding is paused, when it has no current client secret, when its values can't be used, or when its whole life is no longer than the Heads-up's days. The card is then as it was. An expired one is still current, so Lookout doesn't delete it, and "Deleted" would be wrong. A paused binding neither rotates nor deletes, so "Rotates" and "Deleted" would be wrong too. A Broken binding has no line in practice, as its current client secret is gone from Entra.
- **A late rotation**, such as a failing binding's, has Today right of Rotates. The sentence on how long applications have goes, as they no longer have that long.
- **Today in the days left out** is above the break, with no stroke. The mockup shows no Today then, which would be most of a 180-day life.
- **Dates have their year**, as the page's others do ("13 Feb 2027", in the browser's time zone and format), so names take two rows more often than in the mockup, and three at 390px.
- **Screen readers read the names and dates**, in time order: the card's text gives no creation or deletion date. Today is hidden from them.
- **The card's text stays**, as nothing in it is replaced, under a new line that says which client secret it's about.
