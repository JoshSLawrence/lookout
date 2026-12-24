# Choose the role when inviting

**Status: approved by the owner on 23 Dec 2026, and built in one slice.** Decisions 1, 2, 3, 5, 7 and 8 are as recommended. The owner changed two (§8): a pending Invitation's role can be changed (4), and nothing happens to an Invitation when the person who sent it is made a member or removed (6). §3, §4, §6 and §7 say what was built.

For the Members page's Invite dialog and Invitations tab, read against `origin/main` at `b872de47`, which §2 describes. The mock is [`invitation-roles/mock.html`](invitation-roles/mock.html).

Out of scope: choosing Teams or Team roles for an invitee.

## 1. Why

Many of the people an Organization admin invites are to be Organization admins. Today each joins as an Organization member, and the inviter has to wait for them to accept, remember, and come back to make them one.

## 2. What the code does today

- An Invitation is a row with an address. It creates no Account and nothing in Entra; the Account is created at the invitee's first sign-in (`invitations.go`, `Invite`).
- `AcceptInvitation` calls `AddMember` with `RoleMember` written in (`invitations.go:352`).
- Resend changes only `sent_at` and `expires_at`. It keeps `invited_by`.
- Inviting an address that is already a member is refused (`ErrAlreadyMember`). If the Account became a member some other way before accepting, `AddMember` does nothing and the audit entry says `alreadyMember`.
- Making an Organization admin a member, or removing them, doesn't touch the Invitations they sent: those stay pending and can be accepted (`organizations.go`, `SetMemberRole`, `removeMemberIn`).

So the proposed approach holds: store a role on the Invitation and have accepting use it, in the same transaction. No placeholder Accounts.

## 3. The dialog

A **Role** radio group under Email address, with two options (mock §1, A):

- **Organization member**, the default: "Sees its app registrations and Teams, and can create Teams or ask to join them."
- **Organization admin**: "Also manages its members, Entra tenants, Key Vaults, defaults and mail configuration, and can act as a Team owner of any Team." This is what the role-change dialog already says.

It opens on Organization member every time, so an Organization admin is always a choice made for this Invitation. Send Invitation is unchanged, and there is no second confirmation: the choice is two lines above the button, it shows in the table, and it can be changed or revoked until it's accepted.

A select (B) hides the other role's description. A checkbox (C) is shortest but never names Organization member.

## 4. The Invitations table

A **Role** column after Email, with the Members tab's own `Pill`s: accent "Organization admin", neutral "Member". Wide: Email, Role, Status, Invited by, Expires, Actions. Under 640px the role `Pill` follows the status `Pill` under the address (mock §2). No filter by role.

**Changing the role.** While an Invitation is pending or expired, its row has Resend as a button and a ghost ⋯, "More actions for morgan@contoso.example", as a member's row does. The menu has "Make Organization admin" or "Make Organization member", whichever it isn't, then "Revoke…" in red, last, with the confirmation Revoke always had. Under 640px Resend goes over the ⋯.

The role change asks nothing first, as it can be changed back until it's accepted. A toast says it's done: "The Invitation to morgan@contoso.example now makes them an Organization admin." It changes only the role: not the expiry, the address or who invited them. It sends no email: the invitee's Account page shows the new role at once, and a later Resend's email says it. The bulk Resend and Revoke are unchanged, and there's no bulk role change.

## 5. What the invitee sees

- **The email** gains one row in its facts, "Role", between Organization and Invited by: "Organization admin" or "Organization member". Nothing else in it changes. An email sent before a role change still says the old role; the Account page always has the current one.
- **Their Account page**'s Pending Invitations table gains a Role column with the same `Pill` (mock §3).

They should know before accepting: an Organization admin gets Organization admin email and can change the Organization.

## 6. Security

Only Organization admins can invite, or change an Invitation's role, checked under the Organization's lock (`lockAsAdmin`). The rules:

- **An Invitation outlives its sender's role.** When an Organization admin is made a member or removed, the Invitations they sent stay as they are, for Organization admin too, until they're accepted, declined, revoked or expire, as before. The table shows each one's role and who sent it, and any Organization admin can change or revoke it.
- **An Invitation never changes a member's role.** An address that is already a member can't be invited, as before. If the Account is already a member when it accepts, its role stays as it is.
- **Resend keeps the role**, the address and who invited them, and starts a new 14 days. Only an Organization admin can resend.
- **Accepting uses the role on the row at that moment.** It takes the Organization's lock, then the Invitation's, in one transaction, the order a Resend, a role change and a Revoke take them in. So one that got there first wins, whole, and one that comes after finds the Invitation answered. Accepting used to take the two the other way round, so it could deadlock with a Resend or a Revoke at the same moment, and one of them failed.

## 7. API, data and build

- **Migration:** `invitations.role text NOT NULL DEFAULT 'member' CHECK (role IN ('member', 'admin'))`, as `organization_members.role` is. Existing pending Invitations become member ones.
- **API:** `POST …/invitations` takes an optional `role` (`member` or `admin`; `member` if left out; anything else is a 400). `Invitation` and `MyInvitation` gain a required `role`. `PUT …/invitations/{invitationId}/role` with `{role}` changes it and answers the Invitation, as `PUT …/members/{accountId}/role` does for a member. It's 409 `invitation_answered` once the Invitation is accepted, declined or revoked, as Resend and Revoke are.
- **Service:** `Invite` stores it; `SetInvitationRole` changes it; `AcceptInvitation` passes it to `AddMember`. `SetMemberRole` and `removeMemberIn` don't change.
- **Audit:** `invitation.sent`, `invitation.resent` and `invitation.accepted` gain `role` in their details. The audit log's sentence for an admin Invitation says "as an Organization admin", but not for one accepted by someone already a member, whose role it didn't change. `invitation.role_changed` is new, with the address and the role from and to: "Changed the Invitation to morgan@contoso.example from Member to Organization admin". Setting the role it already has succeeds, and changes and records nothing.
- **Email:** `InvitationEmail` gains the role, and the template its row.

**One slice.** It's one column carried through one path. Tests that matter:

1. Accepting an admin Invitation makes an Organization admin, and the audit entry says so.
2. An Invitation sent with no role makes an Organization member.
3. Changing a pending Invitation's role, then accepting it, gives the new role, with an audit entry and no email. A member can't change it, and an answered Invitation's can't be changed. A change and an acceptance at the same moment take turns.
4. The dialog opens on Organization member and sends the role chosen; the table shows it, wide and compact; the row's menu changes it.
5. The email's golden files gain the Role row.

## 8. Decisions

Decided by the owner on 23 Dec 2026.

1. **The dialog's control.** A: a radio group with a line about each role, as recommended. Not B, a select, or C, a checkbox, "Make them an Organization admin".
2. **The default.** Organization member, every time the dialog opens, as recommended. Not the role of the last Invitation sent.
3. **The table.** A Role column after Email, under the address when compact, as recommended. Not an "Organization admin" `Pill` by the address of those only.
4. **Changing a pending Invitation's role.** **Changed by the owner:** it can be changed, as an update to the Invitation. Recommended was not to offer it: revoke and invite again.
5. **Telling the invitee.** A Role row in the email and a Role column on their Account page, as recommended.
6. **The inviter is made a member or removed.** **Changed by the owner:** nothing happens to the Invitations they sent. Recommended was that their pending admin Invitations become member ones.
7. **Confirming an admin Invitation.** No extra step, as recommended.
8. **Slices.** One, as recommended.
