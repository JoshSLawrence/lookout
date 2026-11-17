# The Organization member directory is for Organization admins

Only Organization admins can list an Organization's members, with their roles and last sign-ins, or open a member's page, with every Team they're on. Every other Organization member can search the members by name, email or username, typing at least two characters, and get back at most 20 Accounts: who they are, but no role, sign-in times or Teams. That's enough to add a colleague to a Team without being able to export the whole Organization. A Team's full member list is for its own Team members and Organization admins; anyone else in the Organization gets 403 `team_member_required`. Last sign-ins are for Organization admins alone, wherever Team members are listed or returned: any member can create a Team and add anyone to it, so showing them to a Team's members would show them to everyone. Every member still sees every Team, with its member count and its Team owners by name. The Team owners are whom to ask about claims and joining, so hiding them would leave people with no one to ask. A member outside a Team sees only its Team owners.

Being an Organization member doesn't mean you should be able to map who is on which Team, and who signs in when. Any member can create a Team and so become a Team owner, so the Team owner role can't be what opens the directory.

## Considered Options

- **Keep the member list open, without roles and sign-ins, for non-admins**: rejected. It's still the whole directory, with every name, which is what this decision is about.
- **Open the member list to Team owners**: rejected. Any member can create a Team and become a Team owner, so this would open it to everyone, one click later.
- **Let Team owners add only people who asked to join**: rejected. It breaks the ordinary "add my colleague" flow.
- **No search, only invitations to Teams by email address**: rejected. Typing a name is what people expect, and the search is limited to the Organization's own members, at most 20 at a time, with no more than an Account's name and addresses. With two-character queries it's still possible to enumerate members with some effort, as it is with Entra's own people picker, so each Account that isn't an Organization admin may search only about 30 times a minute, in bursts of up to 10.
