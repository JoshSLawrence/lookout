# Audit log and Activity

Lookout records what changes an Organization: when, who did it, or that Lookout
did, and what it concerns.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../images/audit-log-dark.webp">
  <img src="../images/audit-log-light.webp" alt="The audit log: a table of when, who and what, with filters and an Export button.">
</picture>

## Who sees what

| View | Where | Who can read it |
| --- | --- | --- |
| **Audit log**: the whole Organization | **Administration › Audit log** | Organization admins |
| **A Team's Activity**: the Team, its claims, and its app registrations while it claimed them | The Team's **Activity** tab | Its Team members, and Organization admins |
| **An app registration's Activity**: its whole history, from before the current claim too | Its **Activity** tab | Team members of the Team that claims it now, and Organization admins |

In Activity, Team members don't see another Team's Claim requests for the same app
registration.

## Filtering

Filter by date range, who did it, action or group of actions, Team, app
registration and Entra tenant, in any combination. A rotation shows up under its
app registration and Team as well as its Rotation binding.

## Exporting

**Export** downloads what the filters keep, as CSV or JSON, up to 10,000 entries at
a time. CSV cells that a spreadsheet would run as formulas are neutralised. Each
download is itself recorded, with its filters and how many entries it held. Lookout
limits how many run at once, so that they can't slow it down for everyone else: if
it refuses one, try again shortly.

## Can it be changed?

Not through Lookout. A Postgres trigger rejects every update and delete, and the
running app connects as a [database role](../self-hosting/database.md) that may only
add entries and read them, and can't disable the trigger. The owner role, which only
`lookout migrate` uses, and a database administrator could, so protect those
credentials.
