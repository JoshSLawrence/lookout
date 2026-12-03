import { describe, expect, it } from "vitest";

import type { AuditEntry, AuditObject } from "./api/client";
import {
  OpenableObjects,
  activityObject,
  actorLink,
  auditNamePage,
  maxLinks,
  sentenceLinks,
} from "./auditLinks";
import { auditSentence, describeAuditEntry, type AuditName } from "./labels";

function entry(over: Pick<AuditEntry, "action" | "target" | "details">): AuditEntry {
  return {
    id: "1",
    at: "2026-11-16T09:46:00Z",
    actor: { type: "system", account: null },
    actingRole: "organization_admin",
    organizationId: null,
    appRegistrationId: null,
    teamId: null,
    entraTenantId: null,
    ...over,
  };
}

/**
 * The entry's sentence around the name it links, and where to, when the
 * page's objects are objects (by default, the entry's target) and its own
 * object own. Undefined when it links nothing.
 */
function linked(
  e: AuditEntry,
  objects: AuditObject[] = [e.target as AuditObject],
  own?: AuditObject,
) {
  const openable = new OpenableObjects([{ objects }]);
  const parts = auditSentence(e);
  const words = (from: number, to?: number) =>
    parts
      .slice(from, to)
      .map((p) => (typeof p === "string" ? p : p.name))
      .join("");
  for (const [i, part] of parts.entries()) {
    if (typeof part === "string") continue;
    const link = auditNamePage("contoso", part, openable, own);
    if (link === undefined) continue;
    return { parts: [words(0, i), part.name, words(i + 1)], to: link.to, params: link.params };
  }
  return undefined;
}

const connection = { type: "key_vault_connection", id: "bbbbbbbb-0000-4000-8000-000000000001" };
const vault = { type: "key_vault", id: "cccccccc-0000-4000-8000-000000000001" };

describe("an audit entry's link", () => {
  it("is on the object's own name, not the same word earlier in the sentence", () => {
    // "Vault" is in "Key Vault" first.
    expect(
      linked(
        entry({
          action: "connection.rotated",
          target: connection,
          details: { connection: "key_vault", displayName: "Vault" },
        }),
      ),
    ).toEqual({
      parts: ["Rotated the client secret of the Key Vault connection ", "Vault", ""],
      to: "/o/$orgSlug/key-vaults/connections/$connectionId",
      params: { orgSlug: "contoso", connectionId: connection.id },
    });
    // "Lookout" is the sentence's second word.
    expect(
      linked(
        entry({
          action: "key_vault.connection_changed",
          target: vault,
          details: {
            name: "Lookout",
            changes: {
              connection: { from: "Contoso", to: "Fabrikam" },
              connectionKind: { from: "entra", to: "entra" },
            },
          },
        }),
      )?.parts,
    ).toEqual([
      "Changed how Lookout reaches the Registered vault ",
      "Lookout",
      ", from Contoso’s Entra connection to Fabrikam’s",
    ]);
  });

  it("is on the name a rename gave, even when it's the old one's word too", () => {
    expect(
      linked(
        entry({
          action: "key_vault_connection.updated",
          target: connection,
          details: { changes: { displayName: { from: "Writer", to: "Writer 2" } } },
        }),
      )?.parts,
    ).toEqual(["Renamed the Key Vault connection Writer to ", "Writer 2", ""]);
    expect(
      linked(
        entry({
          action: "key_vault.updated",
          target: vault,
          details: { changes: { name: { from: "to", to: "to" } } },
        }),
      )?.parts,
    ).toEqual(["Renamed the Registered vault to to ", "to", ""]);
  });

  it("is on the Entra tenant's name, by its connection or itself", () => {
    const tenant = { type: "entra_tenant", id: "aaaaaaaa-1111-4111-8111-111111111111" };
    expect(
      linked(
        entry({
          action: "connection.rotation_failed",
          target: tenant,
          details: { connection: "entra", displayName: "Entra" },
        }),
      )?.parts,
    ).toEqual(["Self-rotation of the Entra connection of ", "Entra", " failed"]);
    expect(
      linked(
        entry({
          action: "entra_tenant.registered",
          target: tenant,
          details: { displayName: "Entra" },
        }),
      )?.parts,
    ).toEqual(["Registered the Entra tenant ", "Entra", ""]);
  });

  it("is on the words for the Entra tenant a switch to list sync doesn't name", () => {
    const tenant = { type: "entra_tenant", id: "aaaaaaaa-1111-4111-8111-111111111111" };
    expect(
      linked(
        entry({
          action: "entra_tenant.switched_to_list_sync",
          target: tenant,
          details: { displayName: "Contoso customers" },
        }),
      ),
    ).toEqual({
      parts: [
        "Switched to list sync: Microsoft Graph refused delta queries for ",
        "this Entra tenant",
        ".",
      ],
      to: "/o/$orgSlug/entra-tenants/$tenantId",
      params: { orgSlug: "contoso", tenantId: tenant.id },
    });
  });

  it("is on the words for the Entra tenant a switch back to delta query doesn't name", () => {
    const tenant = { type: "entra_tenant", id: "aaaaaaaa-1111-4111-8111-111111111111" };
    expect(
      linked(
        entry({
          action: "entra_tenant.switched_to_delta_sync",
          target: tenant,
          details: { displayName: "Contoso customers" },
        }),
      ),
    ).toEqual({
      parts: [
        "Switched back to delta query: Microsoft Graph accepted delta queries for ",
        "this Entra tenant",
        ".",
      ],
      to: "/o/$orgSlug/entra-tenants/$tenantId",
      params: { orgSlug: "contoso", tenantId: tenant.id },
    });
  });

  it("is on the Mail connection", () => {
    expect(
      linked(
        entry({
          action: "connection.rotated",
          target: { type: "mail_connection", id: "x" },
          details: { connection: "mail" },
        }),
      ),
    ).toEqual({
      parts: ["Rotated the client secret of the ", "Mail connection", ""],
      to: "/o/$orgSlug/email",
      params: { orgSlug: "contoso" },
    });
  });

  it("is plain where the page's objects don't have it: it's gone, or the reader may not open it", () => {
    const registered = entry({
      action: "key_vault.registered",
      target: vault,
      details: { name: "Payments prod", vaultUri: "https://contoso-payments.vault.azure.net/" },
    });
    expect(linked(registered, [])).toBeUndefined();
    // Another object of the same ID is another object.
    expect(linked(registered, [{ type: "key_vault_connection", id: vault.id }])).toBeUndefined();
    // An entry that removed it is plain by the same rule, not as a special case.
    expect(
      linked(
        entry({
          action: "key_vault.removed",
          target: vault,
          details: { name: "Payments prod", vaultUri: "https://contoso-payments.vault.azure.net/" },
        }),
        [vault as AuditObject],
      )?.parts,
    ).toEqual([
      "Removed the Registered vault ",
      "Payments prod",
      " (https://contoso-payments.vault.azure.net/)",
    ]);
  });

  it("is plain in the Activity of the object it names", () => {
    const tenant = { type: "entra_tenant", id: "aaaaaaaa-1111-4111-8111-111111111111" } as const;
    const rotated = entry({
      action: "connection.rotated",
      target: tenant,
      details: { connection: "entra", displayName: "Contoso" },
    });
    expect(linked(rotated, [tenant], activityObject({ entraTenantId: tenant.id }))).toBeUndefined();
    expect(linked(rotated, [tenant], activityObject({ teamId: tenant.id }))?.parts).toEqual([
      "Rotated the client secret of the Entra connection of ",
      "Contoso",
      "",
    ]);
    const added = entry({
      action: "key_vault_connection.created",
      target: connection,
      details: { displayName: "Vault writer", clientId: "c0c0c0c0-0000-4000-8000-000000000001" },
    });
    expect(
      linked(
        added,
        [connection as AuditObject],
        activityObject({ keyVaultConnectionId: connection.id }),
      ),
    ).toBeUndefined();
  });

  it("opens an app registration's, a Rotation binding's and a Team's page", () => {
    const objects = new OpenableObjects([
      {
        objects: [
          { type: "app_registration", id: "a1" },
          { type: "rotation_binding", id: "b1" },
          { type: "team", id: "t1" },
        ],
      },
    ]);
    const page = (name: AuditName) => auditNamePage("contoso", name, objects);
    expect(page({ type: "app_registration", id: "a1", name: "Payroll API" })).toEqual({
      to: "/o/$orgSlug/app-registrations/$appRegistrationId",
      params: { orgSlug: "contoso", appRegistrationId: "a1" },
    });
    expect(
      page({ type: "rotation_binding", id: "b1", name: "payroll", appRegistrationId: "a1" }),
    ).toEqual({
      to: "/o/$orgSlug/app-registrations/$appRegistrationId/bindings/$bindingId",
      params: { orgSlug: "contoso", appRegistrationId: "a1", bindingId: "b1" },
    });
    // Its page is under its app registration's.
    expect(page({ type: "rotation_binding", id: "b1", name: "payroll" })).toBeUndefined();
    expect(page({ type: "team", id: "t1", name: "Payments" })).toEqual({
      to: "/o/$orgSlug/teams/$teamId",
      params: { orgSlug: "contoso", teamId: "t1" },
    });
  });

  it("is never an empty name", () => {
    expect(
      linked(entry({ action: "key_vault.shared", target: vault, details: { allTeams: true } })),
    ).toBeUndefined();
  });

  it("names the object's kind for a screen reader alone", () => {
    // The sentence reads as it always has.
    const e = entry({
      action: "key_vault_connection.client_secret_replaced",
      target: connection,
      details: { displayName: "Vault writer" },
    });
    expect(describeAuditEntry(e)).toBe(
      "Replaced the client secret of the Key Vault connection Vault writer",
    );
    expect(auditSentence(e)).toEqual([
      "Replaced the client secret of the Key Vault connection ",
      { type: "key_vault_connection", id: connection.id, name: "Vault writer" },
    ]);
  });
});

describe("a sentence's links", () => {
  const vaults = ["1", "2", "3", "4"].map((n): AuditName => ({
    type: "key_vault",
    id: `cccccccc-0000-4000-8000-00000000000${n}`,
    name: `Vault ${n}`,
  }));
  const [first, second, third, fourth] = vaults as [AuditName, AuditName, AuditName, AuditName];
  const all = new OpenableObjects([{ objects: vaults.map(({ type, id }) => ({ type, id })) }]);
  /** Which parts are links, by their accessible names. */
  const names = (parts: (string | AuditName)[]) =>
    sentenceLinks(parts, "contoso", all).map((l) => l && (l.label ?? "words"));

  it("links an object once, the first time the sentence names it", () => {
    expect(names(["Moved ", first, " to ", second, ", then back to ", first])).toEqual([
      undefined,
      "Vault 1, Registered vault",
      undefined,
      "Vault 2, Registered vault",
      undefined,
      undefined,
    ]);
  });

  it(`links at most ${String(maxLinks)} names`, () => {
    expect(names([first, ", ", second, ", ", third, " and ", fourth])).toEqual([
      "Vault 1, Registered vault",
      undefined,
      "Vault 2, Registered vault",
      undefined,
      "Vault 3, Registered vault",
      undefined,
      undefined,
    ]);
    // A name that isn't a link doesn't count.
    const some = new OpenableObjects([
      { objects: [second, third, fourth].map(({ type, id }) => ({ type, id })) },
    ]);
    expect(
      sentenceLinks([first, second, third, fourth], "contoso", some).map((l) => l?.label),
    ).toEqual([
      undefined,
      "Vault 2, Registered vault",
      "Vault 3, Registered vault",
      "Vault 4, Registered vault",
    ]);
  });

  it("gives words that describe an object no kind after them, as they say it", () => {
    const mail: AuditName = {
      type: "mail_connection",
      id: "o",
      name: "Mail connection",
      description: true,
    };
    const links = sentenceLinks(
      ["Changed the ", mail],
      "contoso",
      new OpenableObjects([{ objects: [{ type: "mail_connection", id: "o" }] }]),
    );
    expect(links[1]?.label).toBeUndefined();
    expect(links[1]?.link.to).toBe("/o/$orgSlug/email");
  });
});

describe("the places an audit sentence links to (#294, slice 6)", () => {
  const appId = "aaaaaaaa-0000-4000-8000-000000000001";
  const teamId = "dddddddd-0000-4000-8000-000000000001";
  /** Where each linked part of e's sentence goes, and what a screen reader hears. */
  const places = (e: AuditEntry, objects: AuditObject[], own?: AuditObject) =>
    sentenceLinks(auditSentence(e), "contoso", new OpenableObjects([{ objects }]), own).flatMap(
      (l) => (l === undefined ? [] : [{ label: l.label, ...l.link }]),
    );
  const at = (over: Partial<AuditEntry> & Pick<AuditEntry, "action" | "target" | "details">) => ({
    ...entry(over),
    ...over,
  });

  it("opens a client secret on its app registration's Client secrets tab, marked", () => {
    const e = at({
      action: "client_secret.orphan_reported",
      target: { type: "app_registration", id: appId },
      appRegistrationId: appId,
      details: { appRegistration: "Payroll API", clientSecret: "ci", keyId: "k1" },
    });
    expect(places(e, [{ type: "client_secret", id: "k1" }])).toEqual([
      {
        label: "ci, client secret",
        to: "/o/$orgSlug/app-registrations/$appRegistrationId",
        params: { orgSlug: "contoso", appRegistrationId: appId },
        search: { tab: "client-secrets", clientSecret: "k1" },
      },
    ]);
    // Several with one name open the tab, and mark none of them.
    const several = at({
      action: "client_secret.orphan_ambiguous",
      target: { type: "app_registration", id: appId },
      appRegistrationId: appId,
      details: { appRegistration: "Payroll API", clientSecret: "ci", keyIds: ["k1", "k2"] },
    });
    expect(places(several, [{ type: "client_secret", id: "k2" }])).toEqual([
      {
        label: "ci, client secret",
        to: "/o/$orgSlug/app-registrations/$appRegistrationId",
        params: { orgSlug: "contoso", appRegistrationId: appId },
        search: { tab: "client-secrets" },
      },
    ]);
  });

  it("opens a client secret on the app registration beside its key ID, as the server pairs them", () => {
    const beside = "6f1c2a8e-0d3b-4c5a-9e7f-1a2b3c4d5e6f";
    const e = at({
      action: "client_secret.orphan_reported",
      target: { type: "app_registration", id: appId },
      appRegistrationId: appId,
      details: {
        appRegistration: "Payroll API",
        appRegistrationId: beside,
        clientSecret: "ci",
        keyId: "k1",
      },
    });
    expect(places(e, [{ type: "client_secret", id: "k1" }])).toEqual([
      {
        label: "ci, client secret",
        to: "/o/$orgSlug/app-registrations/$appRegistrationId",
        params: { orgSlug: "contoso", appRegistrationId: beside },
        search: { tab: "client-secrets", clientSecret: "k1" },
      },
    ]);
  });

  it("opens a decided request in Requests, Decided, filtered to its kind and Team", () => {
    const team: AuditObject = { type: "team", id: teamId };
    // The request's link, beside the Team's own where it's offered.
    const requestLinks = (e: AuditEntry, objects: AuditObject[]) =>
      places(e, objects).filter((l) => l.to === "/o/$orgSlug/requests");
    const e = at({
      action: "claim_request.denied",
      target: { type: "claim_request", id: "r1" },
      appRegistrationId: appId,
      teamId,
      details: { appRegistration: "Payroll API", team: "Payments" },
    });
    expect(requestLinks(e, [{ type: "claim_request", id: "r1" }, team])).toEqual([
      {
        label: "claim request, Payments, Payroll API",
        to: "/o/$orgSlug/requests",
        params: { orgSlug: "contoso" },
        search: { tab: "decided", kind: "claim", teamId },
      },
    ]);
    // A deleted Team's request is still in the list, with no Team to
    // filter by: the link filters to its kind alone.
    expect(places(e, [{ type: "claim_request", id: "r1" }])).toEqual([
      {
        label: "claim request, Payments, Payroll API",
        to: "/o/$orgSlug/requests",
        params: { orgSlug: "contoso" },
        search: { tab: "decided", kind: "claim" },
      },
    ]);
    const m = at({
      action: "membership_request.denied",
      target: { type: "membership_request", id: "mr1" },
      teamId,
      details: { accountId: "m1", displayName: "Alex Kim", team: "Payments" },
    });
    expect(requestLinks(m, [{ type: "membership_request", id: "mr1" }, team])).toEqual([
      {
        label: "request, Alex Kim, Payments",
        to: "/o/$orgSlug/requests",
        params: { orgSlug: "contoso" },
        search: { tab: "decided", kind: "membership", teamId },
      },
    ]);
  });

  it("opens an Invitation, and an extra address, by the address", () => {
    const invited = at({
      action: "invitation.sent",
      target: { type: "invitation", id: "i1" },
      details: { email: "ana@fabrikam.example" },
    });
    expect(places(invited, [{ type: "invitation", id: "i1" }])).toEqual([
      {
        label: "ana@fabrikam.example, Invitation",
        to: "/o/$orgSlug/members",
        params: { orgSlug: "contoso" },
        search: { tab: "invitations" },
      },
    ]);
    const added = at({
      action: "team.extra_address_added",
      target: { type: "team", id: teamId },
      teamId,
      details: { team: "Payments", extraAddressId: "x1", address: "it-ops@contoso.example" },
    });
    expect(places(added, [{ type: "extra_address", id: "x1" }])).toEqual([
      {
        label: "it-ops@contoso.example, extra address",
        to: "/o/$orgSlug/teams/$teamId",
        params: { orgSlug: "contoso", teamId },
        search: { tab: "notifications" },
      },
    ]);
    const digest = at({
      action: "organization.digest_extra_address_added",
      target: { type: "organization", id: "o1" },
      details: { extraAddressId: "x2", address: "audit@contoso.example", version: "admin" },
    });
    expect(places(digest, [{ type: "extra_address", id: "x2" }])).toEqual([
      {
        label: "audit@contoso.example, extra address",
        to: "/o/$orgSlug/email/extra-addresses",
        params: { orgSlug: "contoso" },
      },
    ]);
  });

  it("opens Organization admin email's extra addresses on its tab, and the tab by its words once one is removed", () => {
    const organization: AuditObject = { type: "organization", id: "o1" };
    const address: AuditObject = { type: "extra_address", id: "x3" };
    const details = {
      extraAddressId: "x3",
      address: "lookout-admins@contoso.example",
      receives: { routine: false, attention: true, claimRequests: false },
    };
    const tab = {
      to: "/o/$orgSlug/email/organization-admins",
      params: { orgSlug: "contoso" },
    };
    const added = at({
      action: "organization.admin_extra_address_added",
      target: organization,
      details,
    });
    expect(places(added, [organization, address])).toEqual([
      { label: "lookout-admins@contoso.example, extra address", ...tab },
    ]);
    const changed = at({
      action: "organization.admin_extra_address_changed",
      target: organization,
      details: { ...details, from: details.receives, to: details.receives },
    });
    expect(places(changed, [organization, address])).toEqual([
      { label: "lookout-admins@contoso.example, extra address", ...tab },
    ]);
    // Removed since, its address is plain, and the words link the tab instead.
    expect(places(added, [organization])).toEqual([{ label: undefined, ...tab }]);
    expect(places(changed, [organization])).toEqual([{ label: undefined, ...tab }]);
    // A reader who may open neither: nothing links.
    expect(places(added, [])).toEqual([]);
    // One removed links the tab it was on, by its words.
    const removed = at({
      action: "organization.admin_extra_address_removed",
      target: organization,
      details,
    });
    expect(places(removed, [organization])).toEqual([{ label: undefined, ...tab }]);
    // A reader who may not open the Organization's settings: plain.
    expect(places(removed, [])).toEqual([]);
  });

  it("opens a Team's Defaults and Notifications tabs from its own Activity, where its name is plain", () => {
    const team: AuditObject = { type: "team", id: teamId };
    const settings: AuditObject = { type: "team_settings", id: teamId };
    const changed = at({
      action: "team.rotation_defaults_changed",
      target: team,
      teamId,
      details: { team: "Payments", from: { lifetimeDays: 90 }, to: { lifetimeDays: 30 } },
    });
    expect(places(changed, [team, settings], team)).toEqual([
      {
        label: "defaults, Payments",
        to: "/o/$orgSlug/teams/$teamId",
        params: { orgSlug: "contoso", teamId },
        search: { tab: "defaults" },
      },
    ]);
    const digest = at({
      action: "team.digest_changed",
      target: team,
      teamId,
      details: { team: "Payments", to: { cadence: "off" } },
    });
    expect(places(digest, [team, settings], team)).toEqual([
      {
        label: "Team digest, Payments",
        to: "/o/$orgSlug/teams/$teamId",
        params: { orgSlug: "contoso", teamId },
        search: { tab: "notifications" },
      },
    ]);
    // Another reader's Team, whose settings they may not open: neither links.
    expect(places(changed, [team])).toEqual([
      {
        label: "Payments, Team",
        to: "/o/$orgSlug/teams/$teamId",
        params: { orgSlug: "contoso", teamId },
      },
    ]);
  });

  it("opens an app registration's Note on its Details tab, from its own Activity too", () => {
    const app: AuditObject = { type: "app_registration", id: appId };
    const e = at({
      action: "note.edited",
      target: app,
      appRegistrationId: appId,
      details: { appRegistration: "Payroll API" },
    });
    expect(places(e, [app], app)).toEqual([
      {
        label: "Note, Payroll API",
        to: "/o/$orgSlug/app-registrations/$appRegistrationId",
        params: { orgSlug: "contoso", appRegistrationId: appId },
        search: { tab: "details" },
      },
    ]);
    // Elsewhere, both the Note and the app registration link.
    expect(places(e, [app]).map((l) => l.label)).toEqual([
      "Note, Payroll API",
      "Payroll API, app registration",
    ]);
  });

  it("opens the Organization's settings where they are, by words that say it all", () => {
    const organization: AuditObject = { type: "organization", id: "o1" };
    const orphans = at({
      action: "organization.orphan_handling_changed",
      target: organization,
      details: { from: "report_only", to: "delete" },
    });
    expect(places(orphans, [organization])).toEqual([
      { label: undefined, to: "/o/$orgSlug/defaults", params: { orgSlug: "contoso" } },
    ]);
    const schedule = at({
      action: "organization.digest_extra_schedule_changed",
      target: organization,
      details: { to: { cadence: "off" } },
    });
    expect(places(schedule, [organization])).toEqual([
      { label: undefined, to: "/o/$orgSlug/email/extra-addresses", params: { orgSlug: "contoso" } },
    ]);
    const vaults = at({
      action: "key_vault_settings.updated",
      target: organization,
      details: {
        from: { unregisteredVaults: "allowed" },
        to: { unregisteredVaults: "not_allowed" },
      },
    });
    expect(places(vaults, [organization])).toEqual([
      { label: undefined, to: "/o/$orgSlug/key-vaults", params: { orgSlug: "contoso" } },
    ]);
    // A reader who may not open them: plain.
    expect(places(orphans, [])).toEqual([]);
  });

  it("opens the reader's own Subscription", () => {
    const e = at({
      action: "subscription.updated",
      target: { type: "subscription", id: "s1" },
      details: {},
    });
    expect(places(e, [{ type: "subscription", id: "s1" }])).toEqual([
      {
        label: "Subscription, yours",
        to: "/o/$orgSlug/notifications",
        params: { orgSlug: "contoso" },
        hash: "subscriptions",
      },
    ]);
  });

  it("opens a bulk action's result page, where its list is, from its first count (#467)", () => {
    const id = "b0b0b0b0-0000-4000-8000-000000000001";
    const bulk = { type: "bulk_action", id } as const;
    const of = (action: AuditEntry["action"], details: Record<string, unknown>) =>
      at({ action, target: bulk, details });
    const cleanup = of("bulk_action.finished", {
      action: "app_registrations.clean_up_expired",
      done: 596,
      clientSecretsDeleted: 668,
      failed: 0,
    });
    expect(places(cleanup, [bulk])).toEqual([
      {
        label: "596 app registrations, bulk action",
        to: "/o/$orgSlug/bulk-actions/$bulkActionId",
        params: { orgSlug: "contoso", bulkActionId: id },
        search: {},
      },
    ]);
    expect(linked(cleanup, [bulk])?.parts).toEqual([
      "Cleaned up 668 expired client secrets on ",
      "596 app registrations",
      "",
    ]);
    // Each action's under its own list.
    const decide = of("bulk_action.started", { action: "requests.approve", rows: 40, skipped: 2 });
    expect(linked(decide, [bulk])).toMatchObject({
      parts: ["Started approving ", "40 requests", ", skipping 2"],
      to: "/o/$orgSlug/requests/bulk-actions/$bulkActionId",
    });
    const teams = of("bulk_action.stopped", { action: "teams.delete", done: 1, notStarted: 2 });
    expect(linked(teams, [bulk])).toMatchObject({
      parts: ["Stopped deleting Teams: ", "1 Team", " deleted, 2 not started"],
      to: "/o/$orgSlug/teams/bulk-actions/$bulkActionId",
    });
    const invitations = of("bulk_action.finished", { action: "invitations.revoke", done: 3 });
    expect(linked(invitations, [bulk])?.to).toBe("/o/$orgSlug/members/bulk-actions/$bulkActionId");
    // A Team's members' is under the Team while it's there, and under
    // Members once it's gone.
    const team = of("bulk_action.started", {
      action: "team_members.remove",
      rows: 12,
      skipped: 0,
      team: "Payments",
      teamId,
    });
    expect(linked(team, [bulk, { type: "team", id: teamId }])).toMatchObject({
      parts: ["Started removing ", "12 members", " from the Payments Team"],
      to: "/o/$orgSlug/teams/$teamId/bulk-actions/$bulkActionId",
      params: { orgSlug: "contoso", teamId, bulkActionId: id },
    });
    expect(linked(team, [bulk])).toMatchObject({
      to: "/o/$orgSlug/members/bulk-actions/$bulkActionId",
      params: { orgSlug: "contoso", bulkActionId: id },
    });
    // Plain once its result page has gone, 30 days after it ended, or for a
    // reader who may not open it: the page's objects don't have it.
    expect(linked(cleanup, [])).toBeUndefined();
    expect(describeAuditEntry(cleanup)).toBe(
      "Cleaned up 668 expired client secrets on 596 app registrations",
    );
  });

  it(`links names before words, so that words are left plain past ${String(maxLinks)}`, () => {
    const e = at({
      action: "team.rotation_defaults_changed",
      target: { type: "team", id: teamId },
      teamId,
      details: {
        team: "Payments",
        from: {
          vault: { vaultUri: "https://a.vault.azure.net/", registeredVaultId: "v1", name: "Old" },
        },
        to: {
          vault: { vaultUri: "https://b.vault.azure.net/", registeredVaultId: "v2", name: "New" },
        },
      },
    });
    const objects: AuditObject[] = [
      { type: "team", id: teamId },
      { type: "team_settings", id: teamId },
      { type: "key_vault", id: "v1" },
      { type: "key_vault", id: "v2" },
    ];
    expect(describeAuditEntry(e)).toBe("Changed the Payments Team’s defaults: Key Vault Old → New");
    expect(places(e, objects).map((l) => l.label)).toEqual([
      "Payments, Team",
      "Old, Registered vault",
      "New, Registered vault",
    ]);
    // With one of them gone, the words link.
    expect(places(e, objects.slice(0, 3)).map((l) => l.label)).toEqual([
      "Payments, Team",
      "defaults, Payments",
      "Old, Registered vault",
    ]);
  });
});

describe("the Who column's link", () => {
  const blake = { id: "eeeeeeee-0000-4000-8000-000000000001", displayName: "Blake Owner" };
  const e = (account: typeof blake | null): AuditEntry => ({
    ...entry({ action: "team.created", target: { type: "team", id: "t1" }, details: {} }),
    actor: { type: account === null ? "system" : "account", account },
  });

  it("opens the member's page, for a reader who may open it", () => {
    const link = actorLink(
      "contoso",
      e(blake),
      new OpenableObjects([{ objects: [{ type: "account", id: blake.id }] }]),
    );
    expect(link?.label).toBe("Blake Owner, member");
    expect(link?.link).toEqual({
      to: "/o/$orgSlug/members/$accountId",
      params: { orgSlug: "contoso", accountId: blake.id },
    });
  });

  it("is plain for Lookout, a former member, and a reader who may not open it", () => {
    const objects = new OpenableObjects([{ objects: [{ type: "account", id: blake.id }] }]);
    expect(actorLink("contoso", e(null), objects)).toBeUndefined();
    expect(actorLink("contoso", e(blake), new OpenableObjects())).toBeUndefined();
  });
});
