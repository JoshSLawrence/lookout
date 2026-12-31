# Notifications and digests

Lookout emails people about the client secrets they look after. Each Organization
sends from its own mailbox, once an Organization admin has
[set up its Mail connection](../setup/mail-connection.md).

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../images/notifications-dark.webp">
  <img src="../images/notifications-light.webp" alt="The Notifications page: your Organization digest, and what each of your Teams emails you.">
</picture>

The **Notifications** page gathers everything Lookout emails *you* about the
Organization: your Organization digest, your Teams' email, your Subscriptions and,
if you're an Organization admin, Organization admin email.

## What Lookout emails about

| Group | Emails |
| --- | --- |
| **Routine updates**, which Lookout handles itself | **Heads-up** (a rotation is coming), **Rotated**, **Deletion warning** and **Deleted** |
| **Needs attention**, which someone must act on | **Rotation failed**, **Broken binding**, **Deleted in Entra**, an orphaned client secret left in Entra, and, for unmanaged client secrets, **Expiry warning** and **Expired** |

A binding's [Rotation schedule](rotation-bindings.md#the-rotation-schedule) sets
when its Heads-up and Deletion warning go out. Expiry warnings go out 30, 14 and 7
days before a client secret expires, unless an Organization admin changes that.

You get at most one email per event, however many ways it reaches you. Connecting
an Entra tenant doesn't flood anyone either: Lookout sends no warning that was due
more than a day before it first saw the client secret.

## Who gets what

- **Team members** get their Team's email. They can opt out of its Team digest,
  Routine updates or Needs attention, on the Notifications page or from the link in
  an email's footer.
- **Organization admins** also get email about connections, Registered vaults and
  Rotation bindings with problems, connections whose client secret Lookout has
  rotated, and Claim requests, and can opt out of each group too.
- **Extra addresses** are mailboxes with no Account, such as a distribution list.
  Add one to a Team, a Rotation binding, the Organization digest or Organization
  admin email. It must be in one of the Organization's **Allowed domains**.

### Subscriptions

To hear about anything else, make a **Subscription**. It chooses events by Entra
tenant, Team, app registration, client secret and whether they're managed.
**Subscribe to this filter**, on the App registrations page, starts one from the
list you're looking at.

## Digests

A digest is a scheduled summary, separate from the emails above.

| | Team digest | Organization digest |
| --- | --- | --- |
| Covers | The app registrations a Team has claimed | The whole Organization |
| Goes to | The Team's members, unless they opt out | Each member who turns it on, on their own schedule |
| Set by | A Team owner, on the Team's **Notifications** tab | Each member, on the **Notifications** page |

It's daily, weekly or monthly. A Team digest is weekly to begin with, on Mondays at
08:00, in the Organization's time zone, which Organization admins set on the
**Defaults** page. A monthly digest set for the 31st goes out on the last day of a
shorter month. **Send now** sends one at any time, without moving the schedule.

Each digest has:

1. **Needs attention**: what needs someone now, at most 5 lines, most severe first,
   with a link to the rest;
2. **Since the last digest**: counts of rotations, cleanups, failures and more,
   each linking to what it counts;
3. **Coming up before the next digest**: counts of scheduled rotations, cleanups
   and expiries of unmanaged client secrets.

It's skipped only when nothing happened, nothing is due and nothing needs
attention.

### Details worth knowing

- A digest is complete: it counts events that people were already emailed about.
- Each period is sent once. If the worker was down, one digest covers what it
  missed.
- Changing a digest's schedule or time zone never sends one straight away for a
  time that has already passed. The next goes out at the first send time after the
  change, and covers everything since the last one. A send time that the old and new
  schedules share still sends its digest, once. The exception is a change to the
  Organization's time zone: it always skips a Team digest that's due but not yet
  sent.
- A Team digest counts an event for the Team that claimed the app registration when
  it happened.

## Did it send?

Organization admins see every delivery on the **Email** page's **Deliveries** tab.
Lookout retries failures that might pass. One whose send was interrupted shows
**May have been sent**, and isn't sent again, so nobody gets it twice. Events and
deliveries are deleted after 90 days.
