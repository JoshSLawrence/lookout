# Lookout

Lookout tracks the client secrets on Entra app registrations, assigns each app registration to a team that owns it, and rotates client secrets into Key Vault before they expire.

## Tenancy

**Organization**:
A business using Lookout, and the boundary that isolates its teams, configuration and data from every other Organization.
_Avoid_: Tenant, Lookout tenant, customer, workspace

**Account**:
One person's Lookout identity. It exists independently of any Organization and can be a member of many.
_Avoid_: User (when you mean the identity itself)

**Organization member**:
An Account that belongs to an Organization, having joined by accepting an Invitation, with the role that Invitation gave: Organization member or Organization admin. An Organization admin can change it later.

**Invitation**:
An offer to an email-style address to join an Organization, as an Organization member or an Organization admin. The Organization admin who sends it chooses the role, and any Organization admin can change it until it's accepted, declined or revoked. Only an Account whose UPN, from a home-tenant sign-in, is that address can accept it; its email never counts (ADR-0010). It stays pending until it is accepted or declined.
_Avoid_: Invite link

**Default Organization**:
The Organization an Account lands in after signing in, unless sign-in started from another page of Lookout, which it returns to. It starts as the Account's first Organization and the Account can change it.

**Entra tenant**:
A Microsoft Entra directory registered to an Organization so that Lookout can see its app registrations. It belongs to exactly one Organization.
_Avoid_: Tenant (unqualified), directory, Azure tenant

**Entra connection**:
The app registration and client secret that Lookout uses to read and manage one Entra tenant. It can also be the connection of a Registered vault in its Entra tenant, or the one an Organization admin chose for unregistered vaults. Lookout rotates that client secret itself, and the app registration can't be claimed by a Team. Its page is its Entra tenant's.
_Avoid_: Credential, service connection, integration

**Write mode**:
What an Entra connection may change in its Entra tenant, detected from the Microsoft Graph permissions granted to it and never set in Lookout. **Tenant-wide** can rotate client secrets on every app registration; **Owned-only** only on app registrations the connection is an Entra owner of; **Read-only** on none, though Lookout still shows the tenant; and **Insufficient** (neither Application.Read.All nor Application.ReadWrite.All) means Lookout can't sync the tenant: it stops each sync that checks the connection's permissions, as every sync does once a full sync is due.
_Avoid_: Permission level, access mode

**List sync**:
How Lookout syncs an Entra tenant that has no delta queries, such as an Azure AD B2C tenant: it reads every app registration each time, every list sync interval (an Organization setting, 5 minutes to start with). Detected when Microsoft Graph refuses a delta query, never set; saving the Entra connection, or testing it, makes Lookout try a delta query again, and testing it switches the tenant back to delta queries if Graph answers one.
_Avoid_: B2C sync, B2C mode

**Mail connection**:
The app registration, client secret and shared mailbox that an Organization sends notification email through. It is kept separate from every Entra connection and Key Vault connection, its client secret is rotated through the Entra connection of the same Entra tenant, and its app registration can't be claimed by a Team.
_Avoid_: Mailer, SMTP settings

**Key Vault connection**:
An app registration and client secret that Lookout uses only to reach vaults: a Registered vault's, or those an Organization admin chose it for as unregistered vaults. It needs no Microsoft Graph permission, belongs to one Organization, is never shared with or shown to Teams, and its app registration can't be claimed by a Team. Its Entra tenant and client ID never change, and its Entra tenant needn't be registered: if it is, to the same Organization, the client secret is rotated through that Entra tenant's Entra connection. Organization admins see them on the Key Vaults page's Connections tab, and each on a page of its own.
_Avoid_: Vault credential, service principal, Key Vault credential

## People and roles

**Platform operator**:
An Account that can create Organizations. Creating one makes that Account its first Organization admin. Being a Platform operator grants no access to Organizations the Account isn't a member of.
_Avoid_: Super admin, root

**Organization admin**:
A user who can act as an owner of any Team in their Organization and who manages the Organization's Entra tenants, Key Vaults, defaults and mail configuration. They get Organization admin email unless they opt out.
_Avoid_: Admin (unqualified), global admin

**Team**:
A group of users in an Organization that claims app registrations and is responsible for them.
_Avoid_: Group, squad

**Team owner**:
A Team member who can manage the Team's membership, claim and release app registrations, and configure rotation. Every Team has at least one Team owner.

**Team member**:
A user who belongs to a Team, can edit notes on the Team's app registrations, and receives their notifications unless they opt out. Someone becomes one when a Team owner adds them, or approves their Membership request.

**Membership request**:
An Organization member's request to join a Team as a Team member. It waits for one of that Team's Team owners, or an Organization admin, to approve or deny it.
_Avoid_: Join request, access request, team request

## Azure objects

**App registration**:
An Entra application object, as Lookout mirrors it.
_Avoid_: App, application, service principal, enterprise app

**Client secret**:
A password credential on an app registration. It is the only kind of credential that Lookout rotates.
_Avoid_: Secret (unqualified, because Key Vault also has secrets), password, key

**Certificate**:
A certificate credential on an app registration. Lookout shows its expiry but never changes it.

**Key Vault secret**:
An entry in an Azure Key Vault that Lookout writes a newly generated client secret into.
_Avoid_: Secret (unqualified)

## Ownership

**Claim**:
To assign an unclaimed app registration to a Team. A claimed app registration belongs to exactly one Team until it is released.
_Avoid_: Adopt, associate, take ownership

**Claim request**:
A Team's request to claim an app registration that it cannot claim directly. It waits for an Organization admin to approve or deny it.

**Transfer**:
To move a claimed app registration from the Team that claims it to another Team, with its Rotation bindings, exemptions and Notes. Nothing is rebuilt and nothing changes in Entra or Key Vault; from then on the receiving Team manages it and gets its email. Its Rotation bindings keep their Rotation schedules, whatever that Team's defaults and Locks. A Team owner of both Teams, or an Organization admin, transfers at once; a Team owner of the claiming Team alone sends a **Transfer request**.
_Avoid_: Move, reassign, hand over

**Transfer request**:
A Team owner's request that another Team, which they can't manage, take an app registration their Team claims. It waits for one of that Team's Team owners, or an Organization admin, to accept or decline it; accepting transfers it. It doesn't expire: its sender, a Team owner of the claiming Team or an Organization admin cancels it, and Lookout does when the app registration is released or either Team is deleted. Its sender doesn't see which of its Registered vaults aren't shared with the receiving Team; whoever accepts it does.
_Avoid_: Approve, deny (for a Transfer request: it's accepted or declined, as an Invitation is)

**Request**:
A Claim request, a Membership request or a Transfer request. The Requests view lists the ones a person can decide, the ones they submitted and the ones already decided.

**Release**:
To end a Team's claim on an app registration so that it becomes unclaimed.

**Managed**:
Describes a client secret that belongs to a Rotation binding; an app registration that a Team has claimed, that has no unmanaged client secret that still works, and that isn't Exempt; or a connection's app registration while its Self-rotation is on.
_Avoid_: Tracked, bound

**Partially managed**:
Describes an app registration that a Team has claimed and that has at least one unmanaged client secret that still works: one that hasn't expired and isn't superseded, on an app registration still in Entra. An expired one doesn't count: it's an Expired client secret, which needs deleting rather than managing.

**Exemption**:
A Team's recorded decision, with a reason, that Lookout won't manage a client secret, or any client secret of an app registration that has no Rotation binding, including those added later. An **Exempt** client secret isn't counted as unmanaged. Lookout still warns before it expires, unless the exemption turns that off, when it says nothing of its expiry at all. An app registration is Exempt when a Team has claimed it, it has no unmanaged client secret that still works and no Rotation binding, and it has an exemption of its own or exempt client secrets: Lookout manages nothing on it. Team owners of the claiming Team and Organization admins set and remove one; a transfer keeps it, for the receiving Team; releasing the app registration ends it, and so does a Rotation binding that starts from the client secret. An orphaned client secret can't be exempt.
_Avoid_: Ignore, mute, exclude, opt-out

**Unmanaged**:
Describes a client secret with no Rotation binding and no exemption, or an app registration that no Team has claimed, other than a connection's while its Self-rotation is on. An app registration's **Management** is whether it's Managed, Partially managed, Exempt or Unmanaged.

**Note**:
A single shared piece of text that Lookout stores against an app registration, client secret or Rotation binding and never writes back to Entra.
_Avoid_: Comment, description (Entra's own field)

**Activity**:
The part of the audit log that a Team, or the Team that claims an app registration, can see. A Team's Activity holds what happened to the Team, its claims and claim requests, and its app registrations while it claimed them. An app registration's Activity holds its whole history, from before the current claim too, but not other Teams' claim requests for it. Only Organization admins see the whole audit log.
_Avoid_: History, timeline, feed

## Rotation

**Rotation binding**:
A standing rotation arrangement on an app registration: which vault (a Registered vault, or an unregistered one by its vault URI) and Key Vault secret to write, when to rotate, and who to notify. It outlives every client secret it manages and has one current client secret, from its first rotation on: one created with a new client secret has none until Lookout has written the first. Each rotation replaces that current client secret with a new one. A transfer of its app registration keeps it, as it is, under the receiving Team. It ends when its app registration is released, or when a Team owner of the claiming Team or an Organization admin deletes it. Either way nothing changes in Entra or Key Vault: the client secrets it managed become unmanaged, and its Key Vault secret keeps its value.
_Avoid_: Rotation config, policy, rule

**Registered vault**:
A Key Vault that an Organization admin has registered to the Organization: a name, its vault URI, the connection Lookout reaches it with, and the Teams it's shared with. A Rotation binding that writes to it uses that connection, whichever Entra tenant its app registration is in. A vault URI is registered at most once in an Organization and can't be changed.
_Avoid_: Key Vault object, vault connection, target

**Health check**:
Lookout's own scheduled test of a Registered vault (listing the versions of a Key Vault secret that needn't exist, without reading a value), or of a Key Vault connection or an Entra connection's Key Vault token (getting one). It runs every 6 hours, 10 minutes after a first failure that may pass, and hourly while the vault or connection is **Failing**: a check found a problem a person has to fix, or one that may pass, 10 minutes or more after the first failure. A connection is never failing for a client secret that Lookout has just rotated to and Entra doesn't accept everywhere yet. Nor does Entra refusing a client secret that an Organization admin saved less than 12 minutes ago make anything failing: it can refuse one that was just created, at random, and what got no token with it is checked again when the 12 minutes are over. A self-rotation that switches a connection counts as a check that passed. The same test runs when an Organization admin presses Test, and counts as one. Only Organization admins see what it finds. Organization admin email says so once when a vault, Key Vault connection or Entra connection becomes failing, and once when it works again; then the next email that it's failing waits until the first check a day or more after. A vault that gets no Key Vault token never sends one: a token is its connection's, so that's reported through its connection. An Entra connection is checked by its syncs, which fail it as checks do, but for what may pass only once 3 in a row have failed (never for one failed or stopped sync), by the checks of its permissions that some syncs make (Write mode Insufficient), and, while vaults are reached with it, by a check of its Key Vault token, as a Key Vault connection is; any of them failing makes it failing.
_Avoid_: Probe, ping, monitor

**Shared with** (a Registered vault):
Which Teams may create a Rotation binding on a Registered vault, or move one to it: **All Teams**, or **Selected Teams**. It is checked for the Team that claims the app registration, never for a person, and never stops a binding that already exists.
_Avoid_: Vault access, permissions, grant

**Unregistered vault**:
A vault that a Rotation binding writes to by vault URI alone. Lookout reaches it with the connection that the Organization's setting named when the binding was created or last moved: the Entra connection of the app registration's own Entra tenant, or one that an Organization admin chose, an Entra connection or a Key Vault connection. The setting also says whether a binding may be created on an unregistered vault, or moved to one; it changes no binding that exists.
_Avoid_: Raw vault, ad-hoc vault, FQDN

**Current client secret**:
The client secret that a Rotation binding most recently wrote to its Key Vault secret.

**Superseded client secret**:
A client secret that a Rotation binding has replaced. It stays valid until it expires, and is deleted once its grace period has passed, unless the binding goes first: then it stays, unmanaged. For a connection, whose self-rotation replaces it, Lookout also keeps the superseded client secret's value sealed for an hour, as its **previous client secret**, and uses it if Entra refuses the new one. One that an **interrupted rotation** left is superseded too, though it was never current.
_Avoid_: Old secret, previous secret

**Grace period**:
How many days after a superseded client secret expires Lookout deletes it: 0 to 7, 0 unless set. Until then it's still listed in Entra and no longer works.

**Orphaned client secret**:
A client secret that Lookout created on an app registration but no longer has the value of, so no Key Vault secret or Lookout store holds it.
_Avoid_: Leaked secret, stray secret, untracked secret

**Orphan handling**:
An Organization's choice of what Lookout does with an orphaned client secret it finds: **Delete** it, the default, or **Report only**. Only Organization admins set it, and Teams can't override it.

**Expired client secret**:
An unmanaged client secret whose expiry has passed, however long ago, and that is still on its app registration in Entra. Superseded and orphaned client secrets, and those of a connection's app registration, are never counted as expired. Once a Team has claimed its app registration, a Team owner of that Team, or an Organization admin, can clean it up from Lookout, where its Entra tenant's write mode allows.
_Avoid_: Stale secret, dead secret

**Rotation**:
Replacing a Rotation binding's current client secret with a newly generated one and writing that value to the binding's Key Vault secret. It happens as many days before that client secret expires as its **Rotation schedule** says, or on demand as a **Forced rotation**.

**Interrupted rotation**:
A rotation that ended without recording what became of the client secret it created: the worker stopped or crashed, or the rotation failed and Lookout couldn't remove that client secret. The client secret stays in Entra. The next rotation records it as current if the Key Vault secret has it and it still works, and otherwise tracks it as superseded, marked as left by an interrupted rotation unless Lookout sent it to Key Vault or a rotation found it there. A later sighting clears the mark.

**Propagation wait**:
How long a rotation holds a new client secret's value in memory before writing it to the binding's Key Vault secret, so that Entra accepts it everywhere by the time an application reads it. A Team owner or Organization admin can skip it for one rotation: **Write now**.
_Avoid_: Delay

**Cleanup**:
Deleting from its app registration a client secret that's finished with: a superseded one, on schedule when it has expired and its grace period has passed or on demand as a **Forced cleanup**, or an Expired client secret, when a Team owner or Organization admin asks.

**Bulk action**:
One action a person applies to several rows of a table at once, such as cleaning up the Expired client secrets of 40 app registrations. Lookout does each row on its own, as that person: its own check, its own outcome and its own audit entry. A row the person can't act on is skipped, with the reason.
_Avoid_: Batch, mass action, multi-edit

**Broken binding**:
A Rotation binding whose current client secret no longer exists in Entra, because something outside Lookout changed it.

**Failing binding**:
A Rotation binding whose rotations keep failing: five in a row, one once its current client secret is within three days of expiry, or one that Lookout refuses because something else wrote its Key Vault secret's latest version: tagged as another app registration's, or untagged once the binding has written to it. Its current client secret still works, if it has one, and Lookout keeps trying; it's active again once a rotation succeeds.
_Avoid_: Failed binding, broken (for this)

**Self-rotation**:
Lookout rotating the client secret of its own Entra connection, Mail connection or Key Vault connection: the Entra connection's through itself, the others' through the Entra connection of the same Entra tenant, if it's registered to the same Organization. The new value goes into Lookout's own encrypted store, not a Key Vault, so a connection's app registration never has a Rotation binding. It's on unless an Organization admin turns it off.
_Avoid_: Auto-rotation, connection rotation binding

**Rotation schedule**:
The five values that say when things happen in the life of a managed client secret, in time order, each a whole number of days: **Lifetime**; **Heads-up email**, **Rotation** and **Deletion warning email**, counted back from its expiry; and **Grace period**, counted on from it. The API and the code call the middle three `headsUpOffset`, `rotationThreshold` and `deletionWarningOffset`. A Rotation binding has all five of its own, which change only when someone changes them on it.
_Avoid_: Timeline

**Lifetime**:
How long a newly generated client secret stays valid: a whole number of days, from 7 to 730 (24 months).
_Avoid_: Duration, TTL

**Organization default**:
A value of the **Rotation schedule** that a new Rotation binding starts with, unless its Team sets its own. Changing it changes no binding that exists. The Organization can **Lock** it. Lookout's own connections rotate by the Organization defaults, live.

**Team default**:
A value of the **Rotation schedule** that a Team's owners set for the Team's new Rotation bindings to start with: the Lifetime, Heads-up email, Rotation, Deletion warning email or Grace period. Changing it changes no binding that exists. Where the Team sets none, its new bindings start with the Organization default, live. The Team can **Lock** it, unless the Organization has. A Team also has a default Key Vault, where a new binding starts; Locked, every new or moved binding of the Team writes there, and bindings already elsewhere stay. A default Key Vault that's no longer shared with the Team, or removed, is cleared, with its Lock.
_Avoid_: Team policy, Team template, app registration default

**Lock**:
A rule on an Organization default or a Team default: a new Rotation binding must use it, and so must an existing one whose value of it is edited. A binding that already has another value keeps it. An Organization Lock also holds for Teams: it clears each Team's own default of that value.
_Avoid_: Override (for a binding's own value), enforce

**Longest Lifetime**:
The most days a Team default Lifetime, or the Lifetime of a new or edited Rotation binding, may be, set in the Organization defaults. A binding that already has a longer one keeps it, and keeps rotating.

**Current defaults**:
What a new Rotation binding of a Team would get now, for each value of the **Rotation schedule**: its Team default, or else the Organization default, or else Lookout's own. A binding with another value **differs from the current defaults**. That's worked out when it's asked, never recorded, and nothing is wrong with a binding that does. Someone who may edit it can **update it to the current defaults**, one binding or many in a **Bulk action**, choosing which values; one not chosen never changes.
_Avoid_: Drift, out of date, non-compliant, sync, reset (for updating)

## Notifications

**Notification event**:
Something that happens to a client secret that people can be emailed about: **Heads-up**, **Rotated**, **Deletion warning** and **Deleted** for managed client secrets, and **Expiry warning** and **Expired** for unmanaged ones. **Routine updates** are those Lookout handles itself: Heads-up, Rotated, Deletion warning and Deleted. **Needs attention** emails are those someone must act on: Rotation failed, Broken binding, Deleted in Entra and an orphaned client secret left in Entra, and, for unmanaged client secrets, Expiry warning and Expired.

**Recipient**:
Someone the owning Team's email goes to: every Team member who hasn't opted out, plus the Team's Extra addresses that get it.

**Organization admin email**:
The email Lookout sends to every Organization admin because they're one, in three groups: **Routine updates** (Lookout rotated a connection's client secret), **Needs attention** (a connection, a Registered vault or a Rotation binding has a problem, or an orphaned client secret was left on an app registration no Team claims) and **Claim requests** (a Team asks to claim an app registration). It goes to each Organization admin who hasn't opted out of its group, and to the Organization admin email Extra addresses that get it.
_Avoid_: Admin alerts, admin notifications, system email

**Extra address**:
An email address added so that a mailbox with no Account, such as a distribution list or a shared mailbox, gets email. A Team owner or Organization admin adds one to a Team, choosing which of its Team digest, Routine updates and Needs attention emails it gets (a new one gets only the Team digest), or to one Rotation binding, which gets that binding's events. An Organization admin adds one to the Organization digest, choosing the Member or the Admin version, on one schedule all of them share, or to Organization admin email, choosing which of its three groups it gets (a new one gets only Needs attention, unless they choose otherwise as they add it). Wherever it's added, an Extra address can't be an Organization member's email or UPN, ignoring a +tag, when it's added, and must be in one of the Organization's Allowed domains, when it's added and each time Lookout sends to it: one outside them stays listed, marked Blocked, and gets nothing. Only the Team's Team owners and Organization admins see a Team's, and only Organization admins the Organization digest's and Organization admin email's. One that's now an Organization admin's own address gets nothing as an Organization admin email Extra address. A Team member's Opt-out still stops their own address on a Rotation binding saved before members' addresses were refused.
_Avoid_: Extra recipient, CC, external recipient, guest

**Allowed domains**:
The email domains an Organization's Extra addresses may be in, matched exactly against the part of an address after its @, ignoring case: a subdomain is a domain of its own. They're in ASCII: a domain in another script is given in its ASCII form, xn--…. They start as the domain of the Mail connection's sender mailbox, and Organization admins change them under Administration › Email, adding domains, some of which Lookout suggests from the members' own, or allowing any domain.
_Avoid_: Allowlist, whitelist

**Notification contact**:
An optional address an Organization admin sets, such as a shared admin mailbox, for whoever reads an Extra address's email to write to about stopping it. While it's set, an Extra address's email names it in its footer and has a `List-Unsubscribe` header that drafts that request to it; a person still has to act on it.
_Avoid_: Unsubscribe address, support address

**Subscription**:
A saved rule that belongs to an Account and chooses notification events by Entra tenant, Team, app registration, client secret and whether something is managed. Lookout matches it against each event when the event happens, and it decides which events its owner receives but never when they happen. Teams have no Subscriptions: a Team takes on app registrations by claiming them, and anyone who wants other email sets up their own Subscription.
_Avoid_: Watch, follow, alert rule, Team Subscription

**Subscriber**:
An Account that has a Subscription. Every person receives a given notification event at most once, however many Subscriptions or Team memberships match it.

**Opt-out**:
A Team member's choice not to receive one group of a Team's email: its Team digest, its Routine updates or its Needs attention emails. It covers every way the Team reaches them, never their own Subscriptions, and ends when they leave the Team. A Team owner opts out as any Team member does, Needs attention included. The member sets it on their Notifications page, or from the link in the footer of the Team's email, which signs them in and asks them to confirm. An Organization admin's is their choice not to receive one group of Organization admin email. It stops only what reaches them as an Organization admin, never their Teams' email or their own Subscriptions, and ends when they stop being one. They set it on their Notifications page, or from the link in the footer of the email. Nothing keeps a group from reaching nobody.
_Avoid_: Mute, unsubscribe, snooze

**Digest**:
A scheduled summary email: it lists what needs attention now, then summarises, as counts that link to Lookout, what happened since the last one and what is due before the next. It is always complete, so it counts events even if people were already emailed about them, and it is separate from Subscriptions. It can also be sent on demand, to its recipients or only to the person sending it, without moving its schedule: the next scheduled one still covers everything since the last scheduled one. Each says when it was built ("As of …"): nothing is cached, so it's always built as it's sent.
_Avoid_: Report, newsletter

**Team digest**:
A Digest that covers one Team's claimed app registrations. Team owners configure it and it goes to that Team's Recipients: its Team members who haven't opted out of it, and its Extra addresses that get it. The Team's Team owners and Organization admins can send it on demand to its Recipients, and any of its Team members to themselves.

**Organization digest**:
A Digest that covers the whole Organization. Each Organization member chooses whether to receive it, and each member's is their own: its schedule, time zone and period. Organization admins can add Extra addresses to it, each getting the Member version (what a member's says) or the Admin version (what an Organization admin's says, with its connections' and Registered vaults' problems), on one shared schedule in the Organization's time zone. Any Organization member can send it on demand to themselves, and Organization admins to everyone who receives it, its Extra addresses included.

**Needs attention**:
What someone has to act on now: Broken, failing and paused Rotation bindings, expired client secrets, unmanaged client secrets about to expire, and orphaned client secrets still in Entra, whether left there under Report only or not yet deleted under Delete. The Digest and the Overview's counts define it the same way, and so do the app registration lists, which count the Rotation bindings.

**Share**:
A count as a percentage of the total it is part of, such as expired client secrets out of all client secrets, or expiring ones out of the active ones. It sets the colour of a Needs attention count on the Overview, and of a Team's expired and expiring client secrets in Your Teams and in the Team page's header: green at none, yellow for some, and red from 10% of the total once there are at least 3.
_Avoid_: Ratio, rate

## Deployment

**Key check value**:
A known value that a deployment records, encrypted with each version of its master key, so that Lookout can tell whether it has been given the deployment's own key for that version. The first start with a version records it, and from then on Lookout won't start with any other key for that version.
_Avoid_: Canary, key fingerprint
