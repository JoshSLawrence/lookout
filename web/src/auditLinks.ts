import type { LinkProps } from "@tanstack/react-router";

import type { ActivityOf } from "./api/queries";
import type { AuditObject, AuditPage } from "./api/client";
import { connectionPage } from "./connectionPages";
import type { AuditName, AuditSentence } from "./labels";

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
  client_secret: "client secret",
  claim_request: "claim request",
  membership_request: "Membership request",
  invitation: "Invitation",
  extra_address: "extra address",
  team_settings: "Team settings",
  organization: "Organization",
  subscription: "Subscription",
};

/** The most links a sentence has: more would run together. */
export const maxLinks = 3;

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
 * or its kind isn't linked yet. A Rotation binding's page is under its app
 * registration's, so one named without it isn't.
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
    case "app_registration":
      return {
        to: "/o/$orgSlug/app-registrations/$appRegistrationId",
        params: { orgSlug, appRegistrationId: name.id },
      };
    case "rotation_binding":
      if (name.appRegistrationId === undefined) return undefined;
      return {
        to: "/o/$orgSlug/app-registrations/$appRegistrationId/bindings/$bindingId",
        params: { orgSlug, appRegistrationId: name.appRegistrationId, bindingId: name.id },
      };
    case "team":
      return { to: "/o/$orgSlug/teams/$teamId", params: { orgSlug, teamId: name.id } };
    case "account":
      return { to: "/o/$orgSlug/members/$accountId", params: { orgSlug, accountId: name.id } };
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

/** A name in an audit sentence that's a link: where to, and what a screen reader hears. */
export interface AuditLink {
  key: string;
  link: LinkProps;
  /**
   * Its accessible name: its words, then its kind ("Vault writer, Key Vault
   * connection"), or undefined, its words alone, for words that describe it
   * and so say its kind already ("the Mail connection").
   */
  label: string | undefined;
}

/**
 * Which names in a sentence are links, part by part, as auditNamePage says,
 * undefined for words and for the names that aren't: an object's name after
 * its first link, and any name after maxLinks of them.
 */
export function sentenceLinks(
  sentence: AuditSentence,
  orgSlug: string,
  objects: OpenableObjects,
  own?: Pick<AuditObject, "type" | "id">,
): (AuditLink | undefined)[] {
  const linked = new Set<string>();
  return sentence.map((part) => {
    if (typeof part === "string") return undefined;
    const key = `${part.type}:${part.id}`;
    if (linked.has(key) || linked.size >= maxLinks) return undefined;
    const link = auditNamePage(orgSlug, part, objects, own);
    if (link === undefined) return undefined;
    linked.add(key);
    return {
      key,
      link,
      label: part.description ? undefined : `${part.name}, ${auditObjectKind[part.type]}`,
    };
  });
}
