# Invitations match only the UPN of a home-tenant token

An Invitation goes to an address, and the person who signs in with that address can accept it. Lookout matches that address only against the user principal name (UPN) in a token issued by the person's home tenant, compared ignoring case, and never against the `email` claim. A tenant's admins can set any user's `email` to any address, including someone else's in another tenant, so anyone who controls a tenant could accept that person's Invitations. A UPN can't be spoofed that way. Entra lets a tenant give its members UPNs only in domains it has verified, and a domain can be verified in only one tenant. Lookout stores the UPN on the Account at each sign-in, and the sign-in gate, the Account page, accepting and declining all use it.

That only holds for a member of the tenant that issued the token. A guest's UPN in the host tenant (`local#EXT#@host.onmicrosoft.com`) never matches. Lookout also rejects guest (B2B) tokens outright. Someone can edit the authorize URL to name a tenant where they're a guest, and get a token from that tenant whose `preferred_username` is their home address. Such a token has an `idp` claim naming another tenant, and Lookout turns it away with "sign in with your home organization account". This keeps Accounts keyed on the home tenant (ADR-0009).

## Considered Options

- **Match `email` or the UPN**: rejected, because `email` is spoofable across tenants, as above.
- **Require the `xms_edov` claim (email domain owner verified) to trust `email`**: deferred. It's an optional claim that each sign-in app registration would have to be set up to send, and the UPN already identifies work accounts.
- **Look up the tenant's verified domains in Graph**: rejected. The sign-in app registration has no data permissions (ADR-0009).
