import { describe, expect, it } from "vitest";

import type { AuditEntry, AuditObject } from "./api/client";
import {
  OpenableObjects,
  activityObject,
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
