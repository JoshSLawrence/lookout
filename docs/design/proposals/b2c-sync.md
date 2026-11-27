# B2C sync: syncing an Entra tenant that has no delta queries (#299)

Design proposal, not yet approved. Code references are as of `69b0ed8f`. Mockup: [b2c-sync/mock.html](b2c-sync/mock.html).

---

## 1. Summary

**Recommendation.** When Microsoft Graph refuses a delta query as unsupported, Lookout remembers that for the Entra tenant and syncs it with a **list sync** from then on: it pages through `GET /applications` and treats the result as the whole tenant, as a full sync does today. Nobody sets anything. The tenant that is failing in production starts syncing at the first sync after the deploy.

Four things keep it safe and cheap:

1. **Detected from the refusal, not from a tenant type.** Reading the tenant type needs a permission Lookout doesn't ask for (§3). The refusal is what matters to the sync anyway.
2. **The list is the truth, with three guards.** An app registration the list no longer has is marked deleted only after one direct read of it answers 404. A list that doesn't contain the connection's own app registration is thrown away as incomplete. A client secret the mirror first saw less than 10 minutes ago is never dropped (§4.4).
3. **Every 5 minutes, not every minute.** Each list sync rewrites the whole tenant's mirror, and nothing in Lookout needs it faster (§4.3).
4. **Nothing else changes.** Claims, Rotation bindings, rotation, the re-read, health and emails use the mirror and single-app Graph calls, which don't depend on delta (§6).

One real limit comes with B2C and is not about sync: most B2C app registrations may hold **two client secrets at most** (§6.3). Lookout should say so before a rotation fails on it. That is a later slice.

### Decisions for the owner

| # | Decision | Recommendation | The other choice |
|---|---|---|---|
| D1 | How Lookout knows a tenant needs a list sync | **Detect it**: Graph refuses the delta query with `Request_UnsupportedQuery`, Lookout records `sync_mode = list`. No setup step, no new permission, and the production tenant fixes itself | The Organization admin picks "Azure AD B2C" when adding the tenant. One more thing to get wrong, and the existing tenant needs editing |
| D2 | How often a list sync runs | **Every 5 minutes**, or the Organization's sync interval if that is longer. A constant | The Organization's sync interval (60 seconds). Same Graph requests as a delta sync for a tenant under 999 app registrations, but it rewrites every row each minute |
| D3 | Whether the UI says "Azure AD B2C" | **No.** It says what Lookout knows: this tenant has no delta queries, so it gets a list sync. Entra External ID tenants refuse delta too, so the refusal doesn't prove B2C | Read `tenantType` from `GET /organization` when `Organization.Read.All` is granted, as an optional permission, and show a B2C Pill. More setup for a label |
| D4 | The two-client-secret cap | **Warn before, explain after** (slice 3): the binding pre-check and the rotation failure name the cap and say to delete one client secret in Entra. Lookout never deletes a client secret it didn't create to make room | Leave it as a generic Graph error until someone hits it |
| D5 | A live test tenant | **Use an existing non-production B2C tenant if you have one**, with its own connection and one scratch app registration. I believe Microsoft stopped selling Azure AD B2C to new customers in May 2025, so a new one may not be possible (§13) | No live test: fakes only, plus a one-off manual check against the production tenant |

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

`ApplicationsDelta` (`internal/azure/graphclient.go:523`) returns a new `ErrDeltaUnsupported` when the delta request is refused with code `Request_UnsupportedQuery`. It matches the code only, never the message text, and only on this request, which sends nothing but `$select`.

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

Every 5 minutes: `ListEntraTenantsDueForSync` (`entra_tenants.sql:131`) uses `greatest(sync_interval_seconds, 300)` when `sync_mode = 'list'`.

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
3. **A new client secret isn't dropped.** `DeleteClientSecretsExcept` (`app_registrations.sql:73`) drops whatever the read didn't return. A list read just before a rotation's `addPassword` would drop the new client secret. The re-read has `RereadGrace` (10 minutes) for exactly this (`reread.go:19`). The list sync applies the same rule.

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

### 6.3 The two-client-secret cap (D4)

A rotation adds the new client secret before anything is removed. An app registration at the cap can't take one more, so `addPassword` fails. I expect most B2C app registrations to be capped, since the usual B2C audience is `AzureADandPersonalMicrosoftAccount`.

Slice 3:

- Mirror `signInAudience` (one more `$select` field, one column).
- **Pre-check**, when binding: a capped app registration that already holds two client secrets is refused with advice: "This app registration can hold two client secrets at most, and it has two. Delete one in Entra, then bind it."
- **Rotation failure**: the same advice on the binding, and in its email, in place of the generic Graph error. The error code Graph returns is not documented (a forum answer says `TooManyAppPasswords`), so the rule is "capped audience and two client secrets held", not a match on the code.
- A capped app registration with a binding shows a line on the binding card: "Holds two client secrets at most. Lookout needs one free to rotate."

Lookout never deletes a client secret it didn't create to make room. Whether Lookout's own cleanup of a superseded client secret frees the slot in time for the next rotation depends on the binding's lead time and the cleanup delay. The builder checks this in `internal/bindings/cleanup.go` and says in the pull request whether a capped app registration can rotate twice in a row unattended.

---

## 7. What the pages show

### 7.1 Until slice 1 ships

Nothing is built for the interim. Today the tenant shows **Failing** with Graph's own message, and Organization admins were emailed once. An "unsupported" state would cost about as much as the fix, and slice 1 removes the need for it.

### 7.2 After

The mockup shows each of these in light and dark.

- **Entra tenants table** (`EntraTenantsPage.tsx`, `syncOf`). The Sync cell keeps its Pills: Synced, Failing, Never synced, Stopped. Under Synced, the line reads "3 min ago · list sync" for a list-sync tenant. No new column, no new Pill.
- **Tenant page, Access card** (`EntraTenantPage.tsx:384`). One new row in the definition list, for every tenant: **Sync**. It reads "Delta query, every 60 seconds" or "List sync, every 5 minutes", and for a list sync one more sentence: "This Entra tenant has no delta queries, as Azure AD B2C tenants don't, so Lookout reads every app registration each time."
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

- `GLOSSARY.md`: **List sync**: "How Lookout syncs an Entra tenant that has no delta queries, such as an Azure AD B2C tenant: it reads every app registration each time. Detected, never set."
- `docs/setup/entra-connection.md`: the "Azure AD B2C tenants" section (§5), and the Sync section says which mode a tenant gets and how often.
- `docs/setup/key-vault.md:241` stops saying Lookout doesn't claim to support B2C, once slice 1 is verified live.

### Proposed change to ADR-0001 (a draft, not a new file)

Add after the paragraph on missed client secret deletions:

> Some Entra tenants have no delta queries: Azure AD B2C tenants refuse them. When Graph refuses a delta query as unsupported, Lookout records it on the Entra tenant and syncs it with a **list sync** instead: every 5 minutes, or the Organization's sync interval if longer, it reads every app registration in a few paged requests. It is detected and never set, and saving the connection makes Lookout try a delta query again. A list is not a snapshot, so an app registration it lacks is marked deleted only once a direct read answers 404, a list without the connection's own app registration is discarded, and a client secret first mirrored under 10 minutes ago is never dropped. Graph traffic still grows with the number of Entra tenants, not of people browsing.
>
> Considered: reading the tenant type (`organization.tenantType`): rejected, as it needs `Organization.Read.All` for something the refusal already says. Letting the Organization admin choose: rejected, as they can't know and a wrong choice fails or wastes work quietly.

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

**Live** (`internal/entra/live_test.go`): `TestLiveB2CSync`, skipped unless `LOOKOUT_TEST_LIVE_GRAPH` and `LOOKOUT_DEV_B2C_TENANT_ID`, `LOOKOUT_DEV_B2C_CONN_CLIENT_ID` and its client secret are set. It asserts the delta refusal (so we learn if Microsoft changes it), runs a list sync, and on one scratch app registration adds and removes a client secret and records the error for a third. See D5.

---

## 11. Slices

| # | Slice | Size | What it gives |
|---|---|---|---|
| 0 | **Read the evidence.** No code: the owner copies the failing tenant's "Last sync" error from the tenant page | Minutes | Confirms which call fails first (§13). If it isn't the delta query, slice 1 changes |
| 1 | **A B2C tenant syncs.** `ErrDeltaUnsupported`, `Applications`, `sync_mode`, the `list` kind, the 5-minute interval, the three guards, the lenient policy read, fake switch, Go tests, the ADR-0001 paragraph and the glossary entry | M | Production unblocked. The pages already show Synced |
| 2 | **Say which sync a tenant gets.** `sync.mode` in the API, the table line, the Access card row, the fourth fake tenant, screenshots, `entra-connection.md` and `key-vault.md` | S | Admins can see why it is every 5 minutes |
| 3 | **The two-client-secret cap.** `signInAudience`, pre-check, rotation advice, binding card line | M | Rotation on B2C app registrations fails with something to do, or not at all |
| 4 | **Live test**, once D5 gives a tenant | S | Proof against real B2C, kept |

Slices 2 and 3 don't depend on each other. If slice 0 can't be done quickly, build slice 1 anyway with the lenient policy read: it covers both likely causes.

---

## 12. Rejected as over-engineering

- **Skipping unchanged rows** (hash each app registration, upsert only on change). Worth it only for a large list-sync tenant. Measure first.
- **One request for apps and owners** (`$expand=owners` on the list). It would save one request per 15 minutes, and `$expand` caps at 20 owners, which needs the fallback anyway.
- **Change notifications for B2C.** ADR-0001 deferred webhooks, and B2C doesn't support them for directory objects as far as I know.
- **A per-Organization list-sync interval setting.** A constant until someone asks.
- **An "unsupported tenant" state** to show before slice 1. The fix is the same size.

---

## 13. What I could not confirm

1. **Which call fails first in production.** The issue says the delta query. The sync reads the app management policy just before it (`sync.go:353`), and that endpoint's behaviour in B2C is undocumented. Slice 0 settles it.
2. **The HTTP status of the delta refusal.** Only the code and message are documented. The design matches the code, so the status doesn't matter.
3. **That `/applications/delta` is refused like `/users/delta`.** The documented cause is general, and the issue reports it. Not seen first hand.
4. **`addPassword` and `removePassword` with an app-only token in B2C.** Not in Microsoft's B2C list, not excluded. `key-vaults.md` §11 left this open too.
5. **The error for a third client secret**, and whether every B2C user-flow app registration really has the capped audience.
6. **`$expand=owners` and `appRoleAssignments` in B2C.** Ordinary reads. Undocumented either way.
7. **That Azure AD B2C can no longer be bought by new customers** (from memory of Microsoft's B2C pages, not re-read for this proposal). It decides whether D5's test tenant can be new.
8. **Whether today's full sync has the "new client secret dropped" race** of §4.4, and what covers it. I found no grace in `DeleteClientSecretsExcept`. The builder should check before reusing the write path, since a list sync would hit it far more often.
9. **Sign-in from a B2C tenant** ("Users may sign in"). Out of scope. I would leave it off for a list-sync tenant until someone needs it.
