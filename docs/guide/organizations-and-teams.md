# Organizations and Teams

An **Organization** is a business using Lookout. It has its own members, Teams,
Entra tenants, Key Vaults, settings and audit log, isolated from every other
Organization's ([ADR-0007](../adr/0007-organizations-from-day-one.md)). Inside
it, **Teams** claim app registrations and look after them.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../images/team-dark.webp">
  <img src="../images/team-light.webp" alt="A Team's page, with tabs for its members, app registrations, notifications, defaults and Activity.">
</picture>

## Who can do what

| Role | What they can do |
| --- | --- |
| **Platform operator** | Create Organizations, and make others Platform operators, in the operator console (`/platform`). It gives no access to an Organization they aren't a member of |
| **Organization admin** | Manage the Organization's members, Entra tenants, Key Vaults, defaults and email; decide Claim requests; read the audit log; act as a Team owner of any Team |
| **Organization member** | See every app registration, and every Team and its Team owners; create a Team, or ask to join one |
| **Team owner** | Manage the Team's members, claim and release app registrations, set up rotation, and set the Team's defaults and digest |
| **Team member** | Edit Notes on the Team's app registrations, read its Activity, and get its email |

The first Platform operator is
[named in the deployment's configuration](../self-hosting.md#3-name-the-first-platform-operator).
Whoever creates an Organization becomes its first Organization admin.

## Inviting people

An Organization admin invites people with **Invite** on the **Members** page, as
Organization members or Organization admins. Use their UPN, the name they sign in
to Entra with ([why](signing-in.md#why-invitations-match-the-upn)).

Lookout emails each Invitation, with a link to the Account page, where the person
accepts or declines it. It expires after 14 days. Until it's accepted, an
Organization admin can change its role, resend it or revoke it.

## Members

Organization admins see the member directory, with each member's role, last
sign-in and Teams, and can promote, demote and remove people. Other members can
only search members, by name, email or username, at most 20 at a time and about 30
searches a minute
([ADR-0012](../adr/0012-member-directory-for-organization-admins.md)).

## Teams

Any Organization member can create a Team, and becomes its first Team owner. Team
owners add other members, as Team members or Team owners. Someone can also ask to
join: their Membership request waits on the **Requests** page for a Team owner or
an Organization admin.

Everyone in the Organization sees every Team and its Team owners. Only its own
Team members and Organization admins see its full member list.

**A Team always has a Team owner.** Demoting or removing the last one, their
leaving the Team, or removing them from the Organization needs a replacement named
in the same step. Organization admins can also transfer all of a member's Team
ownership to someone else, after a preview.
