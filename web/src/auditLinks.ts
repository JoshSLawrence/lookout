import type { LinkProps } from "@tanstack/react-router";

import type { AuditEntry } from "./api/client";
import { connectionPage } from "./connectionPages";

/**
 * The object an audit entry is about that has a page to open, an Entra
 * tenant (whose page is its Entra connection's), a Key Vault connection, a
 * Registered vault or the Mail connection (the Email page): its name as the
 * entry's sentence says it, the last time it says it if `last`, and its
 * page.
 */
export interface AuditObject {
  name: string;
  last?: boolean;
  link: LinkProps;
}

/** A string from an audit entry's details, or "". */
function text(d: Record<string, unknown>, key: string): string {
  const v = d[key];
  return typeof v === "string" ? v : "";
}

/** What an entry's details.changes say a field changed to, or "". */
function changedTo(d: Record<string, unknown>, field: string): string {
  const changes = d.changes;
  if (typeof changes !== "object" || changes === null) return "";
  const change = (changes as Record<string, unknown>)[field];
  if (typeof change !== "object" || change === null) return "";
  return text(change as Record<string, unknown>, "to");
}

/**
 * The entry's object with a page, by its target, as describeAuditEntry
 * names it: undefined for any other, and for one the entry removed, which
 * has no page any more.
 */
export function auditObject(orgSlug: string, e: AuditEntry): AuditObject | undefined {
  const d = e.details;
  const { type, id } = e.target;
  switch (type) {
    case "entra_tenant": {
      const link = connectionPage(orgSlug, "entra", id);
      if (e.action === "entra_tenant.removed" || link === undefined) return undefined;
      return { name: text(d, "displayName"), link };
    }
    case "key_vault_connection": {
      const link = connectionPage(orgSlug, "key_vault", id);
      if (e.action === "key_vault_connection.removed" || link === undefined) return undefined;
      // A rename links the name it has now.
      if (e.action === "key_vault_connection.updated") {
        return { name: changedTo(d, "displayName"), last: true, link };
      }
      return { name: text(d, "displayName"), link };
    }
    case "key_vault": {
      const link = connectionPage(orgSlug, "vault", id);
      if (e.action === "key_vault.removed" || link === undefined) return undefined;
      if (e.action === "key_vault.updated") return { name: changedTo(d, "name"), last: true, link };
      return { name: text(d, "name"), link };
    }
    case "mail_connection": {
      const link = connectionPage(orgSlug, "mail", id);
      return link && { name: "Mail connection", link };
    }
    default:
      return undefined;
  }
}

/**
 * A sentence split around its object's name, so the name can be a link:
 * undefined when the sentence doesn't say it.
 */
export function splitAround(
  sentence: string,
  object: Pick<AuditObject, "name" | "last">,
): [string, string, string] | undefined {
  if (object.name === "") return undefined;
  const at = object.last ? sentence.lastIndexOf(object.name) : sentence.indexOf(object.name);
  if (at < 0) return undefined;
  const end = at + object.name.length;
  return [sentence.slice(0, at), object.name, sentence.slice(end)];
}
