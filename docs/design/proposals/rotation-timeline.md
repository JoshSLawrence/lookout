# The rotation schedule as one line

**Status: approved by the owner on 2026-12-23, and built.** [`direction.md` §3](../direction.md#3-component-patterns) (Rotation schedule) is the guide to it as it is. This keeps what was decided, and the reasons that aren't written down there. Sections keep the numbers that migrations refer to, so some are missing.

**Mockup:** [`rotation-timeline/mock.html`](rotation-timeline/mock.html). Open it in a browser: no server, no network. It starts dark and has a Light control. Everything in it works: drag a point, focus one and use the arrow keys, or type a number. It shows the Organization defaults, a Team's defaults, a Rotation binding's dialog and page, three values a day apart, deletion on the day of expiry and 7 days after, Lifetimes of 27 and 86 days and one over the longest allowed, 390px, and the Unmanaged client secrets card.

The summary was written before the build: its "today", and its code references (`path:line`), are as of `b872de47`.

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

- **Created isn't dragged**, and takes no arrow keys. It's always the left end, so a drag would change its number while it stayed put, or rescale the whole line under the pointer. Its box, the first row under the line, is easier to follow.
- **It says "lasts 180 days"** because its number, unlike its neighbours', isn't days before expiry.
- **A value Locked at this level still moves**, as whoever Locks it may change it.
- **Nothing says the scale but the break**, as each point says its days. The first round's flags, tick numbers, caption, words inside the bar and mark of the saved value were cut.
- **Red is kept for errors:** a deleted point isn't red.
- **"Applications have 30 days" holds for a scheduled rotation.** After a Forced rotation the superseded client secret keeps its own expiry, so they can have longer. The dates on the binding's page are exact.
- **On the binding's page**, a paused binding neither rotates nor deletes, and a current client secret that has expired isn't deleted, so a line with "Rotates" or "Deleted" would be wrong for either. That's why it has none. A Broken binding has none either, as its current client secret is gone from Entra.
- **A typed value isn't corrected.** One that breaks the order shows its error and blocks Save.
- **An error doesn't repeat the number that's wrong**, which is in the box above it. It ends with a fix, which never asks to change a Locked value.

## 4. The last point

- **The line keeps room after expiry while the grace period can be changed**, so that the point has somewhere to go and nothing shifts when it first moves.
- **Those days have a scale of their own:** at that of the rest, 7 days would be 25px beside 180. It's honest only because the line is dotted there and each point says its days. If it misleads in use, show the grace period only as a number.

## 6. The grace period

It has no rule with the other values, as it's on the far side of expiry.

| Client secret | Does the grace period apply? |
|---|---|
| A Rotation binding's superseded one, or one an interrupted rotation left | Yes |
| One a person cleans up (a Forced cleanup) | No: it's deleted now, as before expiry |
| A connection's own (self-rotation) | No: it has its own cleanup, and only Organization admins see it |
| An orphaned one | No: Orphan handling decides |
| An unmanaged Expired one | No: a person cleans it up |

- **While it waits**, it must never read as an Expired one that someone has to act on. It's in no count.
- **A binding deleted meanwhile** leaves the client secret unmanaged and Expired, as one deleted before expiry does.
- **The Deletion warning still counts from expiry**, as that's when something can stop working, so its rule with the rotation doesn't change. There's no new email at expiry.
- **Nothing is stored against a client secret:** each cleanup run reads the value in force. Lower it, even by a Lock or a transfer to another Team, and those past the new date go at the next run. Raise it, and those not yet deleted wait longer.
- **A save of the Organization defaults that leaves it out is refused**, rather than setting it to 0 unawares.
- **Migrating down** loses every grace period, and a client secret that was waiting is deleted at the earlier version's next cleanup run.
- **Not checked:** how many client secrets Entra lets an app registration hold. With a 7-day Lifetime and grace period, about six superseded ones wait at once.

## 8. The Lifetime

The five Lifetimes it replaces (90, 180, 365, 545 and 730 days) were Lookout's own choice: Entra takes any length.

- **No second slider.** Over 730 days a pixel is a day on a wide screen and more than two on a phone, and it would compete with the line.
- **The shortest is 7 days.** The order rules alone would allow 4. But within 3 days of expiry one failed rotation makes a binding failing, so under a week nearly every hiccup would alarm. At 7, the rotation can still be 5 days before expiry.
- **An Organization sets the longest, but no shortest:** shorter is the safer direction, and costs only more rotations.
- **A list of allowed Lifetimes became its largest**, which loosens it: 90 and 365 allowed exactly those two, and now allow every whole number from 7 to 365. So a binding of 180 days that was refused rotates again. An Organization that wants one exact value Locks it.
- **A Lifetime out of range is the only error it causes.** The rules that compare it with other values wait, so nothing says "fewer than 1 days".
- **The longest's range is checked even while the Lifetime is Locked**, as it's still saved.
- **Migrating down** can't bring back a list, so it's each of the five up to the longest. A Lifetime that isn't one of the five stays, and the earlier version won't rotate with it until someone changes it.
