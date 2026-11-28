import { describe, expect, it } from "vitest";

import type { AuditEntry } from "./api/client";
import { auditObject, splitAround } from "./auditLinks";
import { describeAuditEntry } from "./labels";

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

/** The entry's sentence around the name it links, and where to. */
function linked(e: AuditEntry) {
  const object = auditObject("contoso", e);
  const parts = object && splitAround(describeAuditEntry(e), object);
  return parts && { parts, to: object.link.to, params: object.link.params };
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
});
