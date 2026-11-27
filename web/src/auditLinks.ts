import type { LinkProps } from "@tanstack/react-router";

import type { AuditEntry } from "./api/client";
import { connectionPage } from "./connectionPages";

/**
 * The object an audit entry is about that has a page to open, an Entra
 * tenant (whose page is its Entra connection's), a Key Vault connection, a
 * Registered vault or the Mail connection (the Email page): its name, the
 * words its entry's sentence says just before it, which tell its name from
 * the same word elsewhere in the sentence ("Vault" in "Key Vault"), and its
 * page.
 */
export interface AuditObject {
  name: string;
  lead: string;
  link: LinkProps;
}

/** A string from an audit entry's details, or "". */
function text(d: Record<string, unknown>, key: string): string {
  const v = d[key];
  return typeof v === "string" ? v : "";
}

/** What an entry's details.changes say a field changed from and to. */
function changed(d: Record<string, unknown>, field: string): { from: string; to: string } {
  const changes = d.changes;
  const c =
    typeof changes === "object" && changes !== null
      ? (changes as Record<string, unknown>)[field]
      : undefined;
  if (typeof c !== "object" || c === null) return { from: "", to: "" };
  return {
    from: text(c as Record<string, unknown>, "from"),
    to: text(c as Record<string, unknown>, "to"),
  };
}

/**
 * The entry's object with a page, by its target, as describeAuditEntry
 * names it: undefined for any other, and for one the entry removed, which
 * has no page any more. A rename links the name it gave.
 */
export function auditObject(orgSlug: string, e: AuditEntry): AuditObject | undefined {
  const d = e.details;
  const { type, id } = e.target;
  switch (type) {
    case "entra_tenant": {
      const link = connectionPage(orgSlug, "entra", id);
      if (e.action === "entra_tenant.removed" || link === undefined) return undefined;
      // Its sentence doesn't name the Entra tenant: the words for it link to it.
      if (e.action === "entra_tenant.switched_to_list_sync") {
        return { name: "this Entra tenant", lead: "delta queries for ", link };
      }
      // Its sentence doesn't name the Entra tenant: in the audit log, the words
      // for it link to it.
      if (e.action === "entra_tenant.switched_to_list_sync") {
        return { name: "this Entra tenant", lead: "delta queries for ", link };
      }
      // A self-rotation's entry names it by its connection.
      const lead = e.action.startsWith("connection.") ? "Entra connection of " : "Entra tenant ";
      return { name: text(d, "displayName"), lead, link };
    }
    case "key_vault_connection": {
      const link = connectionPage(orgSlug, "key_vault", id);
      if (e.action === "key_vault_connection.removed" || link === undefined) return undefined;
      if (e.action === "key_vault_connection.updated") {
        const name = changed(d, "displayName");
        return { name: name.to, lead: `Key Vault connection ${name.from} to `, link };
      }
      return { name: text(d, "displayName"), lead: "Key Vault connection ", link };
    }
    case "key_vault": {
      const link = connectionPage(orgSlug, "vault", id);
      if (e.action === "key_vault.removed" || link === undefined) return undefined;
      if (e.action === "key_vault.updated") {
        const name = changed(d, "name");
        return { name: name.to, lead: `Registered vault ${name.from} to `, link };
      }
      const lead =
        e.action === "key_vault.registered" ? "Registered the vault " : "Registered vault ";
      return { name: text(d, "name"), lead, link };
    }
    case "mail_connection": {
      const link = connectionPage(orgSlug, "mail", id);
      return link && { name: "Mail connection", lead: "the ", link };
    }
    default:
      return undefined;
  }
}

/**
 * A sentence split around its object's name where its lead-in says it, so
 * the name can be a link: undefined when the sentence doesn't say it so.
 */
export function splitAround(
  sentence: string,
  object: Pick<AuditObject, "name" | "lead">,
): [string, string, string] | undefined {
  if (object.name === "") return undefined;
  const at = sentence.indexOf(object.lead + object.name);
  if (at < 0) return undefined;
  const start = at + object.lead.length;
  const end = start + object.name.length;
  return [sentence.slice(0, start), object.name, sentence.slice(end)];
}
