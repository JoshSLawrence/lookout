# Signing in

People sign in to Lookout with their Microsoft Entra work account. There are no
Lookout passwords ([ADR-0009](../adr/0009-entra-only-sign-in.md)).

## Who gets in

Lookout admits you if any of these is true:

- you're a Platform operator;
- you're a member of an Organization;
- you have a pending Invitation, addressed to your UPN (user principal name);
- your home Entra tenant is registered to an Organization with **Users may sign
  in** turned on.

The last lets you sign in, but doesn't make you a member: joining an Organization
always takes an Invitation. Personal Microsoft accounts and guest (B2B) accounts
never get in, so sign in with your account in your home tenant.

If Entra says **Need admin approval**, an admin of your Entra tenant has to
approve Lookout once: see
[Sign-in from other Entra tenants](../self-hosting.md#sign-in-from-other-entra-tenants).

## Why Invitations match the UPN

An Invitation matches only your UPN, ignoring case, and never your email address.
Any tenant admin can set a user's email to someone else's address, but Entra lets
a tenant give its members UPNs only in domains it has verified, and a domain can
be verified in only one tenant
([ADR-0010](../adr/0010-invitations-match-upn-only.md)).

## Sessions

A session ends after 12 hours, or after 2 hours unused. It's kept in Postgres,
behind an HttpOnly, Secure, SameSite=Lax cookie.

Each client IP may start signing in about 10 times a minute, in bursts of up to
20. Past that, the sign-in page says how long to wait. If everyone seems to share
one limit, whoever runs Lookout should check its
[trusted proxies](../self-hosting/configuration.md#client-ips).

## Where you land

Without a session, Lookout starts sign-in straight away, so if you're already
signed in to Entra you go straight in. You see the sign-in page instead after
**Sign out**, when there's a sign-in error to explain, or when it already tried in
that browser tab within the last minute.

Afterwards you return to the page you opened, such as a link to a Team, even if
the first try failed. Otherwise you land in your **Default Organization**. With no
Organizations, you land on your Account page, to accept an Invitation, or, as a
Platform operator, on a page that links to the operator console.

A page in an Organization you aren't a member of says it wasn't found, so that the
Organization's existence doesn't leak.

Sign-in works only at the deployment's own address, `LOOKOUT_PUBLIC_BASE_URL`.
Opened at any other, Lookout moves there.
