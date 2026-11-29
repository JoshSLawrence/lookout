import type { LinkProps } from "@tanstack/react-router";

import type { ActivityOf } from "./api/queries";
import type { AuditObject, AuditPage } from "./api/client";
import { connectionPage } from "./connectionPages";
import type { AuditName } from "./labels";

/**
 * How a link in an audit sentence tells a screen reader its object's kind,
 * after its name: "Vault writer, Key Vault connection".
 */
export const auditObjectKind: Record<AuditObject["type"], string> = {
  app_registration: "app registration",
  rotation_binding: "Rotation binding",
  team: "Team",
  account: "member",
  entra_tenant: "Entra tenant",
  key_vault_connection: "Key Vault connection",
  key_vault: "Registered vault",
  mail_connection: "Mail connection",
};

/** An object's key in a set of them. */
function key(o: Pick<AuditObject, "type" | "id">): string {
  return `${o.type}:${o.id}`;
}

/**
 * The objects that loaded pages of audit entries say the reader may open,
 * which their sentences link to.
 */
export class OpenableObjects {
  private readonly keys: Set<string>;

  constructor(pages: Pick<AuditPage, "objects">[] = []) {
    this.keys = new Set(pages.flatMap((p) => p.objects.map(key)));
  }

  has(o: Pick<AuditObject, "type" | "id">): boolean {
    return this.keys.has(key(o));
  }
}

/** The object an Activity is of, which its own sentences don't link to. */
export function activityObject(of: ActivityOf): AuditObject {
  if ("teamId" in of) return { type: "team", id: of.teamId };
  if ("appRegistrationId" in of) return { type: "app_registration", id: of.appRegistrationId };
  if ("keyVaultConnectionId" in of) {
    return { type: "key_vault_connection", id: of.keyVaultConnectionId };
  }
  return { type: "entra_tenant", id: of.entraTenantId };
}

/**
 * The page of an object an audit sentence names, or undefined if it isn't
 * a link: it has no name to link, the page's objects don't have it (it's
 * gone, or the reader may not open it), it's the page's own object (own),
 * or its kind isn't linked yet. An Entra tenant, a Key Vault connection, a
 * Registered vault and the Mail connection are.
 */
export function auditNamePage(
  orgSlug: string,
  name: AuditName,
  objects: OpenableObjects,
  own?: Pick<AuditObject, "type" | "id">,
): LinkProps | undefined {
  if (name.name === "" || !objects.has(name)) return undefined;
  if (own !== undefined && own.type === name.type && own.id === name.id) return undefined;
  switch (name.type) {
    case "entra_tenant":
      return connectionPage(orgSlug, "entra", name.id);
    case "key_vault_connection":
      return connectionPage(orgSlug, "key_vault", name.id);
    case "key_vault":
      return connectionPage(orgSlug, "vault", name.id);
    case "mail_connection":
      return connectionPage(orgSlug, "mail", name.id);
    default:
      return undefined;
  }
}
