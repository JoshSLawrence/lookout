# B2C sync: syncing an Entra tenant that has no delta queries (#299)

Design proposal, approved 2026-11-27 with the owner's decisions below, which override the rest where they differ. Code references are as of `69b0ed8f`. Mockup: [b2c-sync/mock.html](b2c-sync/mock.html).

---

## 1. Summary

**Recommendation.** When Microsoft Graph refuses a delta query as unsupported, Lookout remembers that for the Entra tenant and syncs it with a **list sync** from then on: it pages through `GET /applications` and treats the result as the whole tenant, as a full sync does today. Nobody sets anything. The tenant that is failing in production starts syncing at the first sync after the deploy.

Four things keep it safe and cheap:

1. **Detected from the refusal, not from a tenant type.** Reading the tenant type needs a permission Lookout doesn't ask for (§3). The refusal is what matters to the sync anyway.
2. **The list is the truth, with three guards.** An app registration the list no longer has is marked deleted only after one direct read of it answers 404. A list that doesn't contain the connection's own app registration is thrown away as incomplete. A client secret the mirror first saw less than 10 minutes ago is never dropped (§4.4).
3. **Every 5 minutes, not every minute.** Each list sync rewrites the whole tenant's mirror, and nothing in Lookout needs it faster (§4.3).
4. **Nothing else changes.** Claims, Rotation bindings, rotation, the re-read, health and emails use the mirror and single-app Graph calls, which don't depend on delta (§6).

One real limit comes with B2C and is not about sync: most B2C app registrations may hold **two client secrets at most** (§6.3). Lookout should say so clearly when a rotation fails on it. That is slice 3.

### The owner's decisions (2026-11-27)

| # | Decision |
|---|---|
| D1 | **Detected automatically.** A tenant switches to list sync only when Graph refuses the **delta request** with code `Request_UnsupportedQuery` (that code, on that request only). A 5xx, a 429 or any other 400 stays an ordinary sync failure. The fallback runs in the same sync, so the first sync after the deploy succeeds. No periodic re-probe of delta queries |
| D2 | **Every 5 minutes**, separate from the Organization's sync interval and not clamped by it. Slice 1 makes it one named value (`entra.ListSyncInterval`); slice 2 replaces it with a List sync interval setting on the Defaults page |
| D3 | **No "B2C" in the UI.** The wording is generic: "no delta queries", "list sync" |
| D4 | **The switch is recorded in the audit log**, by Lookout, on the Entra tenant, so it shows on the tenant's Activity tab too: "Switched to list sync: Microsoft Graph refused delta queries for this Entra tenant." |
| D5 | **Saving the connection resets the mode to delta** (§3). In slice 2, Test the connection also retries a delta query |
| D6 | **The two-client-secret cap** (slice 3): no up-front warning, only a clear failure message when an app registration is at its limit, such as "This app registration can hold two client secrets at most, and it already has two. Delete one in Entra, then rotate again." |
| D7 | **No live test for now.** There is no test tenant; the owner tests in production. Slice 4 is deferred |

---

## 2. What Microsoft documents

- **Delta is refused.** "The change tracking feature isn't supported in Microsoft Entra External ID in external tenants and Azure AD B2C tenants." ([delta query overview](https://learn.microsoft.com/en-us/graph/delta-query-overview))
- **The error.** Code `Request_UnsupportedQuery`, message "Change enumeration is not supported for requested tenant." The example is `users/delta`, but the stated cause is general: "differential or delta queries aren't supported in Azure AD B2C tenants." The page gives no HTTP status. ([troubleshooting page](https://learn.microsoft.com/en-us/troubleshoot/entra/entra-id/users-groups-entra-apis/delta-query-not-supported-for-aad-b2c-tenant))
- **Applications are manageable through Graph in B2C**: list, create, update and delete applications are listed. `addPassword` and `removePassword` are not listed, and not excluded. B2C has no advanced queries: no `$count`, `$search`, `not`, `ne`, `endsWith`. ([Manage Azure AD B2C with Microsoft Graph](https://learn.microsoft.com/en-us/azure/active-directory-b2c/microsoft-graph-operations)) Lookout uses none of those.
- **Tenant type.** `organization.tenantType` is `AAD`, `AAD B2C` or `CIAM`. Reading it as an application needs `Organization.Read.All` at least. `Application.Read.All` is not enough. ([organization](https://learn.microsoft.com/en-us/graph/api/resources/organization?view=graph-rest-1.0), [get organization](https://learn.microsoft.com/en-us/graph/api/organization-get?view=graph-rest-1.0))
- **Throttling.** Identity limits are per app and tenant: 3,500 resource units per 10 seconds for the smallest tenants, up to 8,000. `GET applications` costs 2, `$expand` adds 1. No different limit is stated for B2C. ([throttling limits](https://learn.microsoft.com/en-us/graph/throttling-limits))
- **Two client secrets.** App registrations whose `signInAudience` is `AzureADandPersonalMicrosoftAccount` or `PersonalMicrosoftAccount` have a "Maximum of two client secrets". ([validation differences](https://learn.microsoft.com/en-us/entra/identity-platform/supported-accounts-validation)) A B2C app registration made for user flows has the first of those audiences.

---

## 3. Detecting the tenant (D1)

`ApplicationsDelta` (`internal/azure/graphclient.go:523`) returns a new `ErrDeltaUnsupported` when the delta request is refused with a 400 and code `Request_UnsupportedQuery`. It matches the status and code, never the message text, and only on this request, which sends nothing but `$select`.

`sync` (`internal/entra/sync.go:366`) handles it the way it handles `ErrDeltaExpired` today: it logs once, switches to a list sync and carries on in the same run. The success transaction records `entra_tenants.sync_mode = 'list'`. Later syncs skip the delta attempt.

Saving the connection resets `sync_mode` to `delta`, with the rest of the sync state (`entra_tenants.sql:67`). The next sync tries delta once and falls back again. That costs one request, and means Lookout would pick delta up by itself if a tenant ever gained it.

Why not `tenantType`: it needs `Organization.Read.All` in every tenant, to learn something the refusal already tells the sync. Why not a setting: the admin can't know, and a wrong choice either fails (delta chosen for B2C) or wastes work quietly (list chosen for a workforce tenant).

Entra External ID external tenants refuse delta too. They would get a list sync by the same path. This proposal doesn't claim to support them, and tests none of it.

---

## 4. The list sync

### 4.1 What it reads

A new `TenantGraph.Applications(ctx)`: `GET /applications?$select=<applicationSelect>&$top=999`, following `@odata.nextLink`. It uses the same `$select` as today (`graphclient.go:30`), so each app registration comes with all its client secrets and certificates. The existing `get` already waits out `Retry-After` and retries.

A list sync is a third `Kind`, `list`. It reuses the full sync's write path (`sync.go:400`): upsert every app registration, then mark the rest deleted. The other reads keep their own clocks, which exist already:

| Read | When, in a list-sync tenant |
|---|---|
| App registrations, client secrets, certificates | Every list sync |
| Entra owners (`AllOwners`) | Every 15 minutes (`OwnersRefreshInterval`), as for delta |
| Permissions and sign-in approval | Every 5 minutes (`WriteModeRecheck`): in practice every list sync |
| App management policy (`PasswordLifetime`) | The first list sync after 02:00 UTC, which also records `last_full_sync_at` |

So "full sync" keeps its meaning on the page: the nightly run that checks everything.

### 4.2 Cost

- **Graph.** One request per 999 app registrations, 2 resource units each. A tenant of 3,000 is 4 requests, 8 units, against a budget of at least 3,500 per 10 seconds. A delta sync also makes one request each time, so for most tenants the request count doesn't change. Throttling is not the constraint.
- **Postgres.** This is the real cost. `mirror` (`sync.go:606`) upserts every app registration, client secret and certificate, in one transaction: about 5 statements per app registration. 500 app registrations is roughly 2,500 statements a run.
- **Time.** Well inside `SyncTimeout` (30 minutes).

If a large list-sync tenant ever shows up, the fix is to skip the upsert of an app registration whose row would not change. It is not built now (§12).

### 4.3 How often (D2)

Every 5 minutes: `ListEntraTenantsDueForSync` (`entra_tenants.sql:131`) uses `entra.ListSyncInterval` (5 minutes) when `sync_mode = 'list'`, whatever the Organization's sync interval (D2). Slice 2 makes it a setting.

Nothing needs it faster:

- A rotation writes the client secret it creates to the mirror itself.
- **Refresh** on one app registration reads it live.
- Claiming reads the Entra owners live (ADR-0004).
- The re-read finds a deleted bound client secret within 10 minutes either way (ADR-0001).

What gets slower: a new app registration, or a client secret someone adds in Entra, shows within 5 minutes, not 1. `lookout_entra_sync_lag_seconds` reads up to 300 for these tenants, so an alert set tighter than that needs loosening. `entra-connection.md` will say so.

### 4.4 Deleted app registrations and removed client secrets

Delta marks removals. A list doesn't, so absence is the signal, and a list read page by page is not a snapshot. Three guards make absence trustworthy:

1. **Confirm each deletion.** For an app registration in the mirror, not yet marked deleted, that the list didn't return, Lookout reads it directly (`Application`, 8 at a time). Only a 404 marks it deleted, as `refetch` does today (`sync.go:525`). Any other answer fails the sync. Normally there are none, so it costs nothing.
2. **The connection's own app registration must be in the list.** It always lives in the tenant (ADR-0001, "Saving a connection"). If the list lacks it, the list is incomplete: the sync fails as one that may pass, and writes nothing.
3. **A new client secret isn't dropped.** `DeleteClientSecretsExcept` (`app_registrations.sql:73`) drops whatever the read didn't return. A list read just before a rotation's `addPassword` would drop the new client secret. The re-read has `RereadGrace` (10 minutes) for exactly this (`reread.go:19`). The list sync applies the same rule. The builder found today's full and delta syncs had the same race, though rarer, and slice 1 closes it there too: no sync drops a client secret first mirrored after it began (§13, item 8).

A removed client secret needs nothing new: each app registration arrives with its full `passwordCredentials`, so the mirror drops it at the next list sync. That is sooner than delta manages, which can miss one (ADR-0001).

An app registration restored in Entra reappears in the list, and the upsert clears its deleted mark, as today.

### 4.5 Failures

Unchanged. A list sync that fails records `last_sync_error`, and counts towards `sync_failing_since` by today's rules (three failures over 10 minutes for what may pass, at once for what a person must fix). Three failures now take at least 10 minutes at this interval, which the rule already requires.

---

## 5. Permissions

Nothing new. `Application.Read.All` covers the list, single reads and `$expand=owners`. `Application.ReadWrite.All` or `Application.ReadWrite.OwnedBy` covers `addPassword` and `removePassword`. Write mode detection reads `servicePrincipals` and `appRoleAssignments`, which are ordinary directory reads.

In a B2C tenant the connection's app registration should be created as **"Accounts in this organizational directory only"**, with application permissions on Microsoft Graph and admin consent, as Microsoft's B2C guide describes. That is what ADR-0003 already asks for. `entra-connection.md` gains a short "Azure AD B2C tenants" section saying this.

Two calls the sync makes are undocumented for B2C, and either could be what actually fails first in production (§13):

- `GET /policies/defaultAppManagementPolicy`. Today a 403 reads as "unreadable" and a 404 as "not set" (`graphclient.go:750`), but a 400 fails the whole sync. In slice 1, any definite refusal of this one read records "unreadable" and the sync goes on. It only feeds the Client secret lifetime limit shown on the tenant page.
- `GET /applications?$expand=owners`. `$expand` is not an advanced query, so it should work.

---

## 6. Claims, bindings and rotation

### 6.1 Claims

No change. ADR-0004 matches a Team owner's own Entra identity (tenant ID and object ID) against the app registration's owners. People sign in from the workforce tenant, so they are rarely an owner in the B2C tenant by that identity. Their claims go to an Organization admin as claim requests. That is the existing path, and the right one here.

### 6.2 Rotation bindings

No change. ADR-0013 decides the vault credential from the Registered vault. Graph is reached with the B2C tenant's own Entra connection. The binding pre-check and each rotation call `Application`, `addPassword` and `removePassword` on one app registration, none of which is a delta query.

The re-read (every 10 minutes, bound app registrations only) stays as it is. It overlaps with the list sync, at a cost of one request per bound app registration, and it feeds the orphan sweep.

### 6.3 The two-client-secret cap (D6)

A rotation adds the new client secret before anything is removed. An app registration at the cap can't take one more, so `addPassword` fails. I expect most B2C app registrations to be capped, since the usual B2C audience is `AzureADandPersonalMicrosoftAccount`.

Slice 3, as the owner decided (D6): no up-front warning, no pre-check and no line on the binding card. Only a **rotation failure** at the cap gets a clear message on the binding, and in its email, in place of the generic Graph error: "This app registration can hold two client secrets at most, and it already has two. Delete one in Entra, then rotate again." The error code Graph returns is not documented (a forum answer says `TooManyAppPasswords`); the builder of slice 3 decides how to recognise it, for instance from `signInAudience` and the two client secrets held.

Lookout never deletes a client secret it didn't create to make room. Whether Lookout's own cleanup of a superseded client secret frees the slot in time for the next rotation depends on the binding's lead time and the cleanup delay. The builder checks this in `internal/bindings/cleanup.go` and says in the pull request whether a capped app registration can rotate twice in a row unattended.

---

## 7. What the pages show

### 7.1 Until slice 1 ships

Nothing is built for the interim. Today the tenant shows **Failing** with Graph's own message, and Organization admins were emailed once. An "unsupported" state would cost about as much as the fix, and slice 1 removes the need for it.

### 7.2 After

The mockup shows each of these in light and dark.

- **Entra tenants table** (`EntraTenantsPage.tsx`, `syncOf`). The Sync cell keeps its Pills: Synced, Failing, Never synced, Stopped. Under Synced, the line reads "3 min ago · list sync" for a list-sync tenant. No new column, no new Pill.
- **Tenant page, Access card** (`EntraTenantPage.tsx:384`). One new row in the definition list, for every tenant: **Sync**. It reads "Delta query, every 60 seconds" or "List sync, every 5 minutes", with the interval the tenant really has, and for a list sync one more sentence: "This Entra tenant has no delta queries, so Lookout reads every app registration each time." Slice 2 adds when it switched and how to undo it (save or test the connection).
- **Failing.** Same Pills, callout and email as any tenant. The advice is whatever failed: throttling, permissions, or the two new ones below.
- **New advice texts**, both for Organization admins:
  - Incomplete list: "Microsoft Graph returned a list of app registrations without this connection's own, so Lookout didn't trust it and changed nothing. Lookout tries again; if it lasts, check the connection's app registration still exists in this tenant."
  - Deletion not confirmed: covered by the existing Graph advice for the read that failed.

No page, tab or action is added, so no page rule in `direction.md` §3 is touched. No new component, so `/dev/components` doesn't change.

---

## 8. Schema and API

- Migration: `entra_tenants.sync_mode text NOT NULL DEFAULT 'delta' CHECK (sync_mode IN ('delta', 'list'))`. Slice 3 adds `app_registrations.sign_in_audience text`.
- `RecordSyncSucceeded` takes the mode and a null delta link for a list sync. `Sync` (`sync.go:236`) picks `list` when the mode is `list`, and must not read a null delta link as "never synced".
- OpenAPI: `EntraTenant.sync` gains `mode` (`delta` or `list`) and `intervalSeconds`, both read-only. Slice 3 adds `signInAudience` to the app registration.
- Metrics: the `kind` label gains `list`.

---

## 9. Docs, glossary and ADR

- `GLOSSARY.md` (slice 1): **List sync**: "How Lookout syncs an Entra tenant that has no delta queries, such as an Azure AD B2C tenant: it reads every app registration each time, every 5 minutes. Detected when Microsoft Graph refuses a delta query, never set; saving the Entra connection makes Lookout try a delta query again."
- `docs/setup/entra-connection.md`: slice 1 says in the Sync section which mode a tenant gets and how often; slice 2 adds the "Azure AD B2C tenants" section (§5) and the List sync interval setting.
- `docs/setup/key-vault.md:241` stops saying Lookout doesn't claim to support B2C, once slice 1 is verified live.

### Change to ADR-0001

Slice 1 adds two paragraphs to [ADR-0001](../../adr/0001-postgres-mirror-of-entra.md), after the one on missed client secret deletions: list sync every 5 minutes whatever the Organization's sync interval, detected and recorded in the audit log, reset by saving the connection, with the three guards; and the rejected alternatives (`organization.tenantType`, an admin's choice).

---

## 10. Test plan

**Fake Graph** (`internal/azure/fakegraph.go`): a per-tenant switch, `SetDeltaUnsupported(tenantID)`, makes `ApplicationsDelta` fail with a 400 `Request_UnsupportedQuery`. `Applications` is implemented from the same store. Slice 2 adds a fourth seeded tenant with the switch on, so fake mode and the e2e screenshots show a list-sync tenant.

**Go tests**, no real sleeps:

- Delta refused: the same run falls back, succeeds, and records `sync_mode = list`. The next run makes no delta request.
- Deletion: absent and 404 marks deleted. Absent and found leaves it. Absent and a 5xx fails the sync and writes nothing.
- Incomplete list: without the connection's own app registration, nothing is written and the failure may pass.
- Grace: a client secret mirrored a minute before the sync began survives a list that lacks it.
- A removed client secret is dropped. A restored app registration comes back.
- Schedule: due after 5 minutes, not after 60 seconds. The nightly run records `last_full_sync_at` and reads the policy.
- Connection saved: the mode resets, then falls back again.
- The policy read refused with a 400 doesn't fail the sync.
- `graphclient_test.go`: paging, `$top=999`, and the error mapping, against `httptest`.
- A workforce tenant's sync is unchanged: the existing suite passes untouched.

**Live** (`internal/entra/live_test.go`): `TestLiveB2CSync`, skipped unless `LOOKOUT_TEST_LIVE_GRAPH` and `LOOKOUT_DEV_B2C_TENANT_ID`, `LOOKOUT_DEV_B2C_CONN_CLIENT_ID` and its client secret are set. It asserts the delta refusal (so we learn if Microsoft changes it), runs a list sync, and on one scratch app registration adds and removes a client secret and records the error for a third. Deferred (D7): slice 4.

---

## 11. Slices

| # | Slice | Size | What it gives |
|---|---|---|---|
| 0 | **Read the evidence.** Done: production's "Last sync" error is "query app registrations: Microsoft Graph answered 400 Request_UnsupportedQuery: Change enumeration is not supported for requested tenant.", so the delta query fails first and the policy read before it passes | — | Slice 1 as planned |
| 1 | **A tenant without delta queries syncs.** `ErrDeltaUnsupported`, `Applications`, `sync_mode`, the `list` kind, the 5-minute interval as one named value, the three guards, the lenient policy read, the audit entry for the switch, fake switch, Go tests, the ADR-0001 paragraph and the glossary entry | M | Production unblocked. The pages already show Synced, and the Activity tab says when it switched |
| 2 | **Say which sync a tenant gets, and let admins change it.** `sync.mode` and the interval in the API; the Access card's Sync row, with the real interval, when it switched and how to undo it; Test the connection retries a delta query and switches back on success; a separate **List sync interval** on the Defaults page (default 5 minutes, from 5 minutes to 1 hour); the table line; the fourth fake tenant, screenshots, `entra-connection.md`'s setup section and `key-vault.md` | M | Admins can see why it is every 5 minutes, and choose |
| 3 | **The two-client-secret cap.** No up-front warning: only a clear failure message when an app registration is at its limit (D6) | S | A rotation that fails on the cap says what to do |
| 4 | **Live test.** Deferred: there is no test tenant (D7) | S | — |

Slices 2 and 3 don't depend on each other.

---

## 12. Rejected as over-engineering

- **Skipping unchanged rows** (hash each app registration, upsert only on change). Worth it only for a large list-sync tenant. Measure first.
- **One request for apps and owners** (`$expand=owners` on the list). It would save one request per 15 minutes, and `$expand` caps at 20 owners, which needs the fallback anyway.
- **Change notifications for B2C.** ADR-0001 deferred webhooks, and B2C doesn't support them for directory objects as far as I know.
- ~~**A per-Organization list-sync interval setting.** A constant until someone asks.~~ The owner asked for it: slice 2 (D2).
- **An "unsupported tenant" state** to show before slice 1. The fix is the same size.

---

## 13. What I could not confirm

1. **Which call fails first in production.** The issue says the delta query. The sync reads the app management policy just before it (`sync.go:353`), and that endpoint's behaviour in B2C is undocumented. Slice 0 settles it.
2. **The HTTP status of the delta refusal.** Only the code and message are documented. The design matches the code, so the status doesn't matter.
3. **That `/applications/delta` is refused like `/users/delta`.** The documented cause is general, and the issue reports it. Not seen first hand.
4. **`addPassword` and `removePassword` with an app-only token in B2C.** Not in Microsoft's B2C list, not excluded. `key-vaults.md` §11 left this open too.
5. **The error for a third client secret**, and whether every B2C user-flow app registration really has the capped audience.
6. **`$expand=owners` and `appRoleAssignments` in B2C.** Ordinary reads. Undocumented either way.
7. **That Azure AD B2C can no longer be bought by new customers** (from memory of Microsoft's B2C pages, not re-read for this proposal). It decided whether a test tenant could be new; there is none for now (D7).
8. **Whether today's full sync has the "new client secret dropped" race** of §4.4, and what covers it. Answered in slice 1: it had it. A sync that read an app registration before a rotation's `addPassword`, and wrote after the rotation mirrored the new client secret, dropped that client secret from the mirror until the next sync read it. Nothing broke: `binding_client_secrets` holds key IDs, not mirror rows, so the binding kept its current client secret, and a Broken binding needs `BrokenGrace` (10 minutes) and a live Graph read (`bindings.confirmBroken`). Slice 1 passes `DeleteClientSecretsExcept` a cutoff: a full or delta sync keeps any client secret first mirrored after it began (by the database's clock), and a list sync any first mirrored less than 10 minutes before it began.
9. **Sign-in from a B2C tenant** ("Users may sign in"). Out of scope. I would leave it off for a list-sync tenant until someone needs it.
