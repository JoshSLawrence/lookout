# Lookout: membership requests, the member Overview, Members and Invitations, and finding Teams

A design proposal for the four maintainer requests. It reads the repo at `main`
(`openapi.yaml`, `server/internal/httpapi/authz.go`, `server/internal/tenancy`,
`server/internal/claims`, `web/src/pages/org/*`, `web/src/components/Sidebar.tsx`),
`GLOSSARY.md`, `docs/adr/0004`, `docs/design/direction.md` and the v1 spec (#3).
Glossary terms are used as written there; new terms are proposed in §1.4.

## 0. Summary

| # | Request | Recommendation |
|---|---|---|
| 1 | Membership requests, merged approvals | Add **Membership request** (a member asks to join a Team; a Team owner or Organization admin decides). One **Requests** page for every member with three tabs, **To decide**, **Yours** and **Decided**, and a kind filter. The server decides who can act on each item; the sidebar badge counts what *you* can decide. |
| 2 | Overview for regular members | The Overview becomes role-aware without a new page: a **Your Teams** table (claimed, expiring, unmanaged, pending requests per Team) and the existing Organization counts, with the fourth card becoming **Requests** for everyone. Members see Your Teams first; admins see the Organization counts first. |
| 3 | Members and Invitations | One admin page, **Members**, with tabs **Members** and **Invitations** and an **Invite** primary action. Non-admins lose the Organization member list and member detail; they get a **member search** picker for adding people to a Team, keep Team owners' names everywhere, and see a Team's full member list only for Teams they're on. |
| 4 | Finding Teams | `GET /teams` gains `q`, `mine` and `limit`, returning `total`; the Teams page gets a search box and a **Your Teams / All Teams** toggle (default All Teams, since #349), with **Request to join** as the row action. |

Decisions that are the maintainer's are in §6.

---

## 1. Team membership requests and a unified Requests view

### 1.1 Current behaviour

- Joining a Team is push-only. `POST /orgs/{slug}/teams/{teamId}/members` (`addTeamMember`) is for Team owners and Organization admins (`tenancy.AddTeamMember`, authorized inside `LockTeam`). A member who wants to join has no action in the product; they ask out of band.
- Any Organization member can **create** a Team (`createTeam`) and becomes its first Team owner. So "I can't join Payments" is today answered either by an owner adding you or by you making `Payments 2`.
- Claim requests: `POST .../app-registrations/{id}/claim-requests` (Team owners of the Team, or admins), `GET /orgs/{slug}/claim-requests?status=pending|decided` (admins see all; members see their Teams' and their own; `OrgMemberRoutes`), `approve`/`deny` (admin-only: not in any member route map, so `authorize` rejects non-admins with 403), `cancel` (submitter only, `ClaimRoutes`). Statuses `pending | approved | denied | cancelled`, with `automatic` for decisions Lookout makes (another claim, Team deleted). Every admin is emailed on submit (`KindClaimRequestSubmitted`), the Team's owners on decision (`KindClaimRequestDecided`). Rate limit: 10 per Account per Organization per hour; a resubmit for the same app registration within the hour emails nobody. Audit: `claim_request.submitted|approved|denied|cancelled`.
- The **Requests** page (`/o/:slug/requests`, `RequestsPage.tsx`) is admin-only in the sidebar (Administration group, count pill from `claimRequestsQuery(pending).length`). It renders pending requests as a card each with an inline reason field, which contradicts direction.md §2.4 ("requests" are listed among tables; "never a card per table row") and §3 Dialogs ("forms that need input open a dialog").
- Non-admins can see their Teams' claim requests only in the app registration page rail (`PendingClaimRequests` in `Claims.tsx`), where the submitter can cancel. The Overview shows them a "Pending Claim requests" count with no link.

### 1.2 Recommendation

**One Requests page for everyone, in the Organization nav group, with the server deciding per item who can act.** Three tabs:

- **To decide** — pending items the signed-in Account can approve or deny. For an Organization admin that is every pending Claim request and every pending Membership request in the Organization. For a Team owner it is the pending Membership requests for the Teams they own. For a plain member it is empty.
- **Yours** — pending items you submitted (Membership requests, Claim requests): exactly those whose `canCancel` is true, each with **Cancel**. Below them, in a section of their own titled "Your Teams' pending requests", your Teams' other pending Claim requests (what `listClaimRequests` already returns to members), showing who asked and with no Cancel; the section is left out when it's empty.
- **Decided** — approved, denied and cancelled items you could see, newest first, with the reason and whether Lookout decided it automatically.

A kind filter above the table, **All · Claim requests · Membership requests**, is a filter chip row (the master list's pattern), reflected in the URL (`?kind=`). An optional `?teamId=` narrows to one Team so the Team page can link straight to "requests to join Payments".

The sidebar item moves from Administration to the Organization group (after Teams). Its count pill is the **To decide** count, so it is only ever non-zero for someone who has something to do, which is what a badge should mean. `aria-label="Requests, 3 to decide"`.

**Alternatives rejected**

- *Two pages (admin Requests, Team "Join requests" tab).* Two inboxes with two badges for one person who is both admin and Team owner, and the maintainer's reason for asking. Rejected.
- *A single polymorphic `GET /requests` endpoint returning a union.* Cleaner for the client, but it means a second listing of Claim requests, a union schema in `openapi.yaml` and shared pagination across two tables. Rejected for v1: two typed lists merged in the client is lean, both lists are small (pending items), and the existing `listClaimRequests` stays as it is. Revisit if a third kind arrives.
- *Open joining (no approval) or an "open Team" flag.* Team membership grants Note editing and the Team's notification emails; the maintainer asked for owner approval. A per-Team flag is a feature beyond the request. Rejected.
- *Requesting a Team owner role.* Owners promote after joining, as today. Rejected.
- *Emailing Organization admins about every Membership request.* Admins can act, but it is the Team's decision first and admins already see it in To decide. See Decision 1.

### 1.3 How it works

**Submitting.** On the Teams page or a Team page, a member who is not on the Team clicks **Request to join**. A dialog asks for an optional message (≤ 2000 characters, the claim justification limit). The Team's owners are emailed. The row then shows a `Request pending` pill (warning tone, dot) and **Cancel request**.

**Deciding.** A Team owner of that Team, or an Organization admin, opens Requests → To decide and clicks **Approve** (primary, sm) or **Deny** (danger ghost, sm). Each opens a dialog that quotes the message, takes an optional reason and confirms. Approving adds the requester as a **Team member** (never Team owner) in the same transaction. The requester is emailed the outcome with the reason.

**Scope of "can decide".** Computed server-side inside the transaction, as `claims` and `tenancy` do today (`LockTeam` for Team owners, `IsAdmin()` for admins); the list endpoints return a `canDecide` boolean per item so the client partitions To decide / Yours without re-deriving roles.

### 1.4 Domain model changes

**New glossary terms**

> **Membership request**: An Organization member's request to join a Team as a Team member. It waits for one of that Team's Team owners, or an Organization admin, to approve or deny it.
> _Avoid_: Join request, access request, team request

> **Request**: A Claim request or a Membership request. The Requests view lists the ones a person can decide, the ones they submitted and the ones already decided.

(Adjust the **Team member** entry to note that someone becomes one by being added by a Team owner or by an approved Membership request.)

**Lifecycle.** Same states as a Claim request, so the Decided tab, pills and audit labels share vocabulary:

| State | Meaning | Set by |
|---|---|---|
| `pending` | Waiting for a decision | Submit |
| `approved` | The requester joined the Team as a Team member | A Team owner or admin; or Lookout (`automatic`) when a Team owner added them directly while it was pending |
| `denied` | Not joining | A Team owner or admin |
| `cancelled` | Withdrawn or moot | The requester; or Lookout (`automatic`) when the Team is deleted or the requester is removed from the Organization |

Invariants: at most one pending request per `(team, account)`; a pending request's account is an Organization member and not on the Team; `decided_at IS NULL ⇔ status = 'pending'`.

**Who can act**

| Action | Requester | Team owner of that Team | Organization admin |
|---|---|---|---|
| Submit (any member not on the Team) | ✓ | — | — (admins add directly) |
| Cancel | ✓ (pending only) | | |
| Approve / deny | | ✓ | ✓ |
| See the request | ✓ | ✓ | ✓ |

**Notifications.** Two new event kinds, modelled on the claim request pair and, like them, *not* subscribable and *not* in Digests (`notify.SubscribableKinds` covers client-secret events only; Digests cover client secrets; the glossary's "Everything else" bucket in #3 already names "claim request submitted and decided, Invitations"):

- `membership_request_submitted` → every Team owner of the Team, deduplicated per person. Links to `/o/{slug}/requests?kind=membership&teamId=…`.
- `membership_request_decided` → the requester. Links to the Team page.

Subject lines in the existing voice: `Alex Chen asks to join Payments` / `You've joined Payments` / `Your request to join Payments was denied`.

**Audit.** New group `membership_requests` (plural, like the other groups) with `membership_request.submitted`, `.approved`, `.denied`, `.cancelled` (actor, Team as related object, requester and reason in details, `automatic` when Lookout decided). Approval also writes `team.member_added` with `details.via = "membership_request"`, so the Team's membership history stays complete in one action.

**Rate limit.** Reuse the claim-request bucket (`00014_claim_request_budget`): an Account may submit 10 Requests of either kind per Organization per hour, and resubmitting for the same Team within the hour emails nobody. One budget is easier to explain than two, and both exist only to stop email floods.

**Edge cases**

| Case | Behaviour |
|---|---|
| Team with no owners | Can't happen: every Team keeps at least one Team owner (`removeTeamMember`/`setTeamMemberRole` enforce it). Organization admins can always decide, so a Team whose owners are inactive isn't stuck. |
| Requester is removed from the Organization | `tenancy.RemoveMember` cancels their pending Membership requests in the same transaction (`automatic`, reason "No longer a member of the Organization"). The row keeps a name snapshot via `requested_by … ON DELETE SET NULL` like `claim_requests`; the UI shows "a former member" as `RequestsPage` does for Claim requests. |
| Requester is added directly while pending | `tenancy.AddTeamMember` approves it automatically (reason "Added to the Team by <name>"), which sends the decided email, so the person learns they're in. |
| Team is deleted | Pending requests for it are cancelled automatically, as `DeleteTeam` does for Claim requests; `team_name` is snapshotted so Decided still reads. |
| Duplicate | `409 membership_request_pending` (partial unique index on pending). Already on the Team: `409 already_team_member`. |
| Denied, then asks again | Allowed; the old denial and its reason stay in Decided. Rate limit and the no-email-within-the-hour rule apply. |
| Cancel after decision | `409 request_decided`, as for Claim requests. |
| Approver stopped being a Team owner between page load and click | `403` from `LockTeam`; the page refetches and the row leaves To decide. |
| Mail connection missing | Events are recorded and show as failed deliveries, as today; the request still works in the UI. |

### 1.5 API changes

New routes, all under `OrgPrefix`, added to a new `MembershipRequestRoutes` map (member-reachable; `tenancy` authorizes inside the transaction, the pattern `ClaimRoutes` uses):

| Method and path | Who | Notes |
|---|---|---|
| `POST /orgs/{slug}/teams/{teamId}/membership-requests` | Any Organization member not on the Team | Body `{ message?: string }` (≤ 2000). `201 MembershipRequest`. `409 already_team_member`, `409 membership_request_pending`, `429` with `Retry-After`. |
| `GET /orgs/{slug}/membership-requests?status=pending\|decided&teamId=&limit=` | Any member | Admins see all; Team owners see their Teams'; everyone sees their own. Same `status` semantics and ordering as `listClaimRequests`. |
| `POST /orgs/{slug}/membership-requests/{id}/approve` | Team owner of that Team, or admin | Body `{ reason?: string }`. Adds the Team member. `409 request_decided`. |
| `POST /orgs/{slug}/membership-requests/{id}/deny` | Team owner of that Team, or admin | Body `{ reason?: string }`. |
| `POST /orgs/{slug}/membership-requests/{id}/cancel` | The requester | `409 request_decided`. |

Schema `MembershipRequest`: `id, team {id, name}, requestedBy (AccountName | null), message (string | null), status, createdAt, decidedAt, decidedBy, reason, automatic, canDecide, canCancel`. Add `canDecide` (= admin) and `canCancel` (= submitter and pending) to `ClaimRequest` too, so the Requests page treats both kinds the same way; `PendingClaimRequests` in `Claims.tsx` can drop its `requestedBy === me` check.

`Team` gains `myMembershipRequest: { id, createdAt } | null` so the Teams list and Team page can show `Request pending` and Cancel without a second query.

The sidebar badge is `pendingClaimRequests.filter(canDecide).length + pendingMembershipRequests.filter(canDecide).length`, two queries the Requests page shares through TanStack Query. If that ever costs too much, add `GET /orgs/{slug}/requests/summary`; not now.

Isolation tests (`isolation_test.go`) cover every new route; non-members get 404 as elsewhere.

**Migration:** `membership_requests` modelled on `claim_requests` (00013): `organization_id, team_id (SET NULL), team_name, account_id REFERENCES accounts ON DELETE SET NULL, account_name, message, status, created_at, decided_at, decided_by, reason, automatic`, partial unique index on `(team_id, account_id) WHERE status = 'pending'`, index on `(organization_id, status, created_at)`. The audit related-object columns from #61 take the Team.

### 1.6 UI

**Requests page** (`/o/:slug/requests`, every member). Page header "Requests" with description: "Claim requests for app registrations a Team isn't an Entra owner of, and Membership requests from people who want to join a Team. You see what you can decide, what you submitted, and what's been decided." Pills: `3 to decide` (warning, dot) when > 0.

- `Tabs` (routed via `?tab=`): **To decide** (count) · **Yours** (count) · **Decided**.
- Filter chips: All · Claim requests · Membership requests; `role="status"` line "3 requests · Membership requests" above the table.
- **To decide** table: expander, `Request` (two lines: `billing-api` with the app registration linked, or `Alex Chen`, beside the kind pill, no dot: `Claim request` info tone / `Membership request` neutral; then `→ Payments` with the Team linked), `Requested by`, `Submitted` (`Time`), actions. Below 640px every table keeps only the Request column (and Reason on Decided), with the rest of the request and its actions stacked in that cell, so the sticky actions never cover what they act on. The expander opens the justification or message as a nested panel on `--surface-2` (direction §2.4). Actions: **Approve** (primary sm) and **Deny** (danger ghost sm). Both open a `Dialog`: title "Approve Alex Chen's request to join the Payments Team?", one line of consequence ("They become a Team member: they can edit the Team's Notes and receive its notification emails."), the quoted message, `Field` "Reason (optional)", footer Cancel / Approve. Deny uses `danger-solid`. Success shows a toast ("Approved: Alex Chen joined the Payments Team.") and the row leaves the table.
- **Yours** table: Request, `Request pending` pill, Submitted, Actions: **Cancel** (danger ghost → `ConfirmDialog`). Then, when there are any, the section "Your Teams' pending requests": Request, Requested by, Submitted, no actions.
- **Decided** table: Request, Outcome (pill + `Automatic` outline pill), Decided (time, "by Name"), Reason. This is today's Decided table, with the kind in the Request column.
- Empty states: "Nothing to decide" / "You haven't asked for anything" (with "Browse Teams" action) / "Nothing decided yet".

**Team page.** Non-members see the header action **Request to join** (primary) or, while pending, the `Request pending` pill and a ghost **Cancel request**. Team owners see, on the Members tab, a `Callout` tone info: "2 people are asking to join. Review them in Requests" linking to `/requests?kind=membership&teamId=…`.

**Sidebar.** Organization group: Overview, App registrations, Teams, Requests (count), Subscriptions. Administration: Members, Entra tenants, Defaults, Mail connection, Email deliveries, Audit log. Update direction.md §3 App shell accordingly.

### 1.7 Security and privacy

- Approval is bounded by what a Team owner can already do (add anyone). No new privilege: a Membership request is a pull version of `addTeamMember`.
- Any member can put text in a Team owner's inbox: the message is capped, escaped by the templates like a claim justification, rate-limited by the shared bucket and deduplicated per owner.
- A Membership request reveals to the requester the names of who decided it, which the Team's owners already publish on the Teams page.
- `GET membership-requests` for non-admins is filtered in SQL by `account_id = me OR team_id IN (my owned Teams)`; add it to the isolation tests.

---

## 2. The Overview for regular members

### 2.1 Current behaviour

`OrgHomePage.tsx` shows four `Count` cards for everyone: App registrations, Unmanaged, Expiring within 30 days, Pending Claim requests. The first three link to the master list (any member can browse it). The fourth links to Requests only for admins; a member gets a dead card reading "Your Teams' requests, waiting". Nothing on the page is about the member's own Teams.

### 2.2 Recommendation

Keep one Overview route and make two sections, ordered by role:

1. **Your Teams** — a table (direction: tables for lists you compare across): `Team` (link), `Your role` (pill), `App registrations` (claimed count), `Expiring within 30 days` (warning pill when > 0, as the Team page's "At a glance"), `Unmanaged client secrets`, and for Team owners `To decide` (pending Membership requests for the Team, linking to Requests filtered by Team). Up to 10 Teams; a "See all your Teams" link to `/teams?mine=true` after that. Empty state for someone on no Team: icon `Users`, "You're not on a Team yet", "Ask to join one, or create your own. Team members get the expiry emails for the app registrations their Team claims.", primary-small **Browse Teams** → `/teams?mine=false`.
2. **Organization** — the four counts as today, with the fourth card becoming **Requests** for everyone: count = To decide count for anyone who can decide something (admin or Team owner), label "Requests to decide", detail "Waiting for your decision"; for a member who owns nothing it is their own pending requests, label "Your pending requests", detail "Waiting for a decision". It always links to Requests.

Members see Your Teams first; Organization admins see Organization first (their mandate is the Organization; they're often on Teams too). Nothing else changes.

**Alternatives rejected**

- *A separate member dashboard route.* Two Overviews to keep in step for a page whose only difference is section order. Rejected.
- *Server-side "my teams summary" endpoint.* Nice, but the Team page already composes these numbers from `GET app-registrations/count?teamId=…&expiringWithinDays=30` etc. Members are on few Teams, so a handful of count queries per Team is fine for v1. Add an endpoint if the Overview gets slow.
- *Show the member's notification history or recent audit.* #52 (Team-scoped Activity) covers the audit side; adding it here is scope creep.

### 2.3 Changes

- **Domain:** none.
- **API:** `GET /orgs/{slug}/teams?mine=true` from §4 feeds the table. Counts from the existing count endpoint with `teamId`, `expiringWithinDays`, `managed`. Each Team row's Membership requests to decide from `GET requests/counts?kind=membership&teamId=…`, one request a Team, and the requests card's from `GET requests/counts` (lists-at-scale slice 7, #393), counted on the server.
- **UI:** `OrgHomePage.tsx` gains `YourTeams` (table + empty state) and the role-ordered layout; the `Count` card for requests takes the new label/detail/link. Skeleton rows while loading (never a lone "Loading…").
- **Security:** no new data is exposed; the Organization counts were already visible to members and match what the master list shows them.

---

## 3. Members and Invitations

### 3.1 Current behaviour

- `GET /orgs/{slug}/members` and `GET /orgs/{slug}/members/{accountId}` are in `OrgMemberRoutes`: **any Organization member** can list every member with role and last sign-in, and open anyone's detail page listing every Team they're on. The sidebar shows **Members** to everyone, in the Organization group.
- `GET /orgs/{slug}/teams/{teamId}/members` is also member-open: anyone can read any Team's roster with last sign-ins.
- Invitations have their own admin page (`/invitations`), with Invite as its primary action.
- Admin actions on a member are split across two pages: role toggle and Remove on `MembersPage`; transfer ownership and remove-with-replacements on `MemberPage`.
- The full member list is also used as a picker: `TeamPage` (`AddMemberDialog`, replacement owner selects) and `MemberPage` (transfer target, replacements) take `membersQuery` and render a `<Select>` of everyone. Team owners who aren't admins need that picker.
- Actor names appear in the Organization audit log (admin-only today; #52 will show Team-scoped entries to Team members) and on Claim requests (`requestedBy`, `decidedBy`).

### 3.2 Recommendation

**One admin page, Members, with two tabs, and a directory that non-admins can search but not browse.**

- **Members page** (`/o/:slug/members`, Administration group, admin-only): `Tabs` **Members** (count) · **Invitations** (pending count). Header primary action **Invite** on both tabs (the dialog from `InvitationsPage`). The Members tab is today's table plus a search `Input` (client-side filter over name, email and username, since the list is already loaded) and the status line. The Invitations tab is today's Invitations table. `/invitations` redirects to `/members?tab=invitations`. The member detail page (`/members/:accountId`) stays as the place for transfer and removal with replacements, now admin-only.
- **Non-admins** lose the Members nav item, `GET members`, `GET members/{id}`, and rosters of Teams they're not on. They keep: Team names, each Team's owners (names, on the Teams page and Team page), the full roster of Teams they are on (with last sign-in, per the spec), names on Requests they can see, actor names on Team-scoped Activity once #52 lands, and their own Account.
- **Pickers** for Team owners (Add a member, replacement Team owner) and admins (transfer target) move from "select from everyone" to a **member search**: `GET /orgs/{slug}/member-search?q=` (any member, 2–100 characters, matches name, email and username, case-insensitive substring, returns up to 20 `AccountSummary`). It replaces the `<Select>` with an `Input` + results list in the same dialog. That also fixes the "hundreds of members in a native select" problem the maintainer will hit next.

**Alternatives rejected**

- *Keep `GET members` open but strip role and last sign-in for non-admins.* Still the full directory and every name; the maintainer's objection was to the list itself. Rejected.
- *Open `GET members` to Team owners only.* Any member can create a Team and become an owner, so it is open to everyone with one click. Rejected.
- *Team owners add only people who requested to join.* Breaks the normal "add my colleague" flow. Rejected.
- *Sections instead of tabs on the Members page.* Both lists can be long and the Invitations list has its own statuses and actions; tabs with counts keep the page scannable.
- *Calling the page "People".* Not a glossary term; "Members" is. See Decision 3.

### 3.3 Changes

**Domain:** none. A short ADR is worth writing because it is a policy: "ADR-0012: The Organization member directory is for Organization admins" (one paragraph: what non-admins can see, and why owners' names stay public).

**API and authz**

| Route | Today | Proposed |
|---|---|---|
| `GET /orgs/{slug}/members` | any member | admin-only (remove from `OrgMemberRoutes`) |
| `GET /orgs/{slug}/members/{accountId}` | any member | admin-only |
| `GET /orgs/{slug}/member-search?q=&limit=` | — | new; any member; `AccountSummary[]`, 2 ≤ len(q) ≤ 100, limit ≤ 20 |
| `GET /orgs/{slug}/teams/{teamId}/members` | any member | Team members of that Team and admins; others `403 team_member_required` ("Only this Team's members and Organization admins can see who's on it. Ask one of its Team owners, listed on the Team, to add you, or request to join.") |
| `GET /orgs/{slug}/teams`, `GET .../teams/{teamId}` | any member | unchanged: `owners` (names) and `memberCount` stay |
| Claim and Membership request listings | scoped | unchanged: names of requester and decider are visible to whoever may see the request |
| Audit | admin-only | unchanged; #52 unchanged |

`openapi.yaml` descriptions updated ("Organization admins only." on the two member routes). The isolation tests get the three authz changes.

**UI**

- `MembersPage.tsx` + `InvitationsPage.tsx` → `MembersPage.tsx` with `Tabs`; `InviteDialog` moves to the header; add the search `Input`. Sidebar: Members moves to Administration; Invitations item removed. `direction.md` §3 App shell updated.
- `MemberPage.tsx`: unchanged, now reached only by admins.
- `TeamPage.tsx`: non-members see Members tab content replaced by "Team owners" (the `owners` from `Team`) and the **Request to join** action (§1/§4); members see the roster. `AddMemberDialog` and the replacement-owner picker use the search picker. Promotion and demotion are unchanged; `Delete Team…` is the last action in the page header ([`direction.md`](direction.md)).
- New `MemberSearch` UI component (Field + Input + listbox of results with avatar, name, email), reused by `MemberPage` transfer and removal pickers.

### 3.4 Security and privacy

- Narrows who can enumerate people: a member can no longer export the directory or map every Team's roster. Owners' names remain public inside the Organization because that is the contact surface for claims and joining.
- The search endpoint is still an enumeration oracle with effort (two-character substrings). Mitigations: Organization members only (404 outside), limit 20, `AccountSummary` only (no role, no last sign-in, no Team memberships), and it is covered by the general per-session rate limiting. That is the trade-off Entra's own people picker makes.
- Team rosters with last sign-in are visible only to the Team and admins, which matches the spec's "member lists show each person's last sign-in" without making it Organization-wide.
- No change to what emails say.

---

## 4. Finding Teams

### 4.1 Current behaviour

`GET /orgs/{slug}/teams` returns every Team by name with `owners`, `memberCount`, `myRole`, `canManage`; no filter, no paging. `TeamsPage.tsx` renders them all in one table with a "Your role" column. With hundreds of Teams the only tool is the browser's find.

### 4.2 Recommendation

- **API:** `GET /orgs/{slug}/teams` gains `q` (case-insensitive substring of the name, ≤ 100), `mine` (boolean: only Teams the Account is on), `limit` (default 200, max 500). `TeamList` gains `total` (the count after filtering) so the page can say "Showing 200 of 340 Teams: narrow the search". No cursor paging in v1: Teams are small rows, and `q` plus `limit` keeps the page honest. `Team` gains `myMembershipRequest` (§1). *Superseded by `proposals/lists-at-scale.md` §6.3: the list pages by cursor, 25 at a time, and searches by the one search's rules.*
- **Teams page:** a filter bar above the table (the master list's pattern): a search `Input` (debounced, `?q=`) and a **Your Teams / All Teams** segmented toggle (`?mine=`), with count pills on each. Default is **All Teams**, since #349; a link that means Your Teams says `?mine=true`. The status line reads "3 Teams · Your Teams · 'pay'". The row action group (nowrap) is **Request to join** for Teams you aren't on, `Request pending` pill + **Cancel request** while pending, and nothing for Teams you are on (the role pill says so). **Create a Team** stays the header primary.
- **Links:** Overview's Your Teams → `/teams?mine=true`; its empty state → `/teams?mine=false`; the Account page's Teams list already covers cross-Organization.

**Alternatives rejected**

- *Client-side filtering of the full list.* Fine at 50 Teams, not at "hundreds" with owners embedded per row, and it leaves `listTeams` unbounded. Rejected.
- *A "Favourite Teams" feature.* Beyond the request; "Your Teams" already answers "quickly see mine". Rejected.
- *Sidebar sub-items for your Teams.* Doesn't scale past three and duplicates the Overview. Rejected.

### 4.3 Changes

- **Domain:** none.
- **API:** the three query parameters and `total`; `openapi.yaml` and `dbq` query updated; `tenancy.ListTeams` takes a filter struct.
- **UI:** `TeamsPage.tsx` filter bar, URL search params, row actions, "nothing matches" empty state with **Clear filters**. The segmented toggle is a two-item `Tabs` local variant or two filter chips (direction has no segmented control; chips are closer to the master list).
- **Security:** none new. `mine` is computed from the Account's own memberships; `q` is parameterised SQL.

---

## 5. Cross-cutting

**Navigation after the change**

```
Organization              Administration (admins)
  Overview                  Members            ← Members + Invitations
  App registrations         Entra tenants
  Teams                     Defaults
  Requests  (n)             Mail connection
  Subscriptions             Email deliveries
                            Audit log
```

**Glossary and docs:** add Membership request and Request; touch Team member; add ADR-0012 (member directory); update direction.md §3 App shell (sidebar groups, "Requests shows a count pill for everyone, counting what they can decide").

**Tests:** Go integration tests for every new route including spec validation; isolation tests for the authz changes; Vitest for the Requests, Members, Teams and Overview pages; Playwright for request-to-join → approve → member sees the Team, and for the Members/Invitations tabs.

**What this does not do:** no open Teams, no owner-role requests, no Team-owner cancellation of their Team's Claim requests (still the submitter only), no request expiry, no member-facing audit beyond #52.

---

## 6. Decisions for the maintainer

1. **Who is emailed when a Membership request is submitted.** *Recommended:* the Team's owners only. Admins see it in To decide and are a backstop, not the first responder; emailing every admin for every join would copy the noise of claim requests onto a far more frequent event.
2. **What non-members see of a Team's roster.** *Recommended:* owners only (names already on the Teams page), full roster once you're on the Team or an admin. The alternative, rosters open to all members, keeps today's behaviour but conflicts with "I don't see why a non-admin should see all memberships".
3. **Name of the merged admin page.** *Recommended:* **Members** with tabs Members and Invitations, because it's the glossary term; the tab repeating the title is a familiar pattern. The alternative is "People", a navigation label rather than a domain term.
