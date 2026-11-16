# Sign-in is Entra-only, through a dedicated sign-in app registration

Accounts are global, so sign-in happens before Lookout knows which Organization someone belongs to, and it can't use any Organization's Entra connection. Each deployment configures one **sign-in app registration**, set to "accounts in any organizational directory" and holding only the `openid profile email` permissions. Lookout rejects a sign-in when the person's home Entra tenant isn't registered to an Organization that allows sign-in. An Account is keyed on its Entra tenant ID and object ID, which is what lets Lookout check exactly whether someone owns an app registration in Entra (ADR-0004). The sign-in app registration has no data permissions, so taking it over gives an attacker nothing beyond the ability to sign in.

## Considered Options

- **Generic OIDC (Keycloak, Okta, …)**: deferred because nobody needs it yet. These providers don't supply an Entra object ID, so their users could never claim directly and would always go through claim requests. Matching Entra owners by email instead would be spoofable.
- **Local username and password**: rejected. It would add a credential store to secure.
