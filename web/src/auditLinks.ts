import type { LinkProps } from "@tanstack/react-router";

import type { ActivityOf } from "./api/queries";
import type { AuditEntry, AuditObject, AuditPage } from "./api/client";
import { bulkResultPage } from "./bulkActions";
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
  transfer_request: "transfer request",
  membership_request: "Membership request",
  invitation: "Invitation",
  extra_address: "extra address",
  team_settings: "Team settings",
  organization: "Organization",
  subscription: "Subscription",
  bulk_action: "bulk action",
};

/** The most links a sentence has: more would run together. */
export const maxLinks = 3;

/** An object's key in a set of them. */
function key(o: Pick<AuditObject, "type" | "id">): string {
  return `${o.type}:${o.id}`;
}

/**
 * The objects that loaded pages of audit entries say the reader may open,
 * which their sentences link to. The Organization's settings are one a
 * page, so they're matched by kind, whatever the ID.
 */
export class OpenableObjects {
  private readonly keys: Set<string>;
  private readonly organization: boolean;

  constructor(pages: Pick<AuditPage, "objects">[] = []) {
    const objects = pages.flatMap((p) => p.objects);
    this.keys = new Set(objects.map(key));
    this.organization = objects.some((o) => o.type === "organization");
  }

  has(o: Pick<AuditObject, "type" | "id">): boolean {
    if (o.type === "organization") return this.organization;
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

/** Whether the page's objects have name, or, for several, any one of them. */
function openable(name: AuditName, objects: OpenableObjects): boolean {
  const ids = name.anyOf ?? [name.id];
  return ids.some((id) => objects.has({ type: name.type, id }));
}

/**
 * The place of an object an audit sentence names, or undefined if it isn't
 * a link: it has no name to link, the page's objects don't have it (it's
 * gone, or the reader may not open it), it's the page's own object (own),
 * or its kind isn't linked. A part of the page's own object in another
 * place, such as a Team's Defaults in its Activity, is a link. A Rotation
 * binding's page is under its app registration's, so one named without it
 * isn't; nor is a client secret, whose app registration's Client secrets
 * tab shows it, and marks it, unless it's one of several with one name.
 */
export function auditNamePage(
  orgSlug: string,
  name: AuditName,
  objects: OpenableObjects,
  own?: Pick<AuditObject, "type" | "id">,
): LinkProps | undefined {
  if (name.name === "" || !openable(name, objects)) return undefined;
  if (
    own !== undefined &&
    name.place === undefined &&
    own.type === name.type &&
    own.id === name.id
  ) {
    return undefined;
  }
  switch (name.type) {
    case "app_registration":
      return {
        to: "/o/$orgSlug/app-registrations/$appRegistrationId",
        params: { orgSlug, appRegistrationId: name.id },
        ...(name.place === "details" ? { search: { tab: "details" } } : {}),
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
    case "client_secret":
      if (name.appRegistrationId === undefined) return undefined;
      return {
        to: "/o/$orgSlug/app-registrations/$appRegistrationId",
        params: { orgSlug, appRegistrationId: name.appRegistrationId },
        // One of several with one name opens their tab, unmarked.
        search:
          name.anyOf === undefined
            ? { tab: "client-secrets", clientSecret: name.id }
            : { tab: "client-secrets" },
      };
    // A decided request is in the Requests list's Decided tab, filtered
    // to its kind and Team (#294, D12). A deleted Team's are still there,
    // with no Team to filter by, so a Team that's gone isn't the filter.
    case "claim_request":
    case "transfer_request":
    case "membership_request": {
      const team = name.teamId;
      return {
        to: "/o/$orgSlug/requests",
        params: { orgSlug },
        search: {
          tab: "decided",
          kind:
            name.type === "claim_request"
              ? "claim"
              : name.type === "transfer_request"
                ? "transfer"
                : "membership",
          ...(team !== undefined && objects.has({ type: "team", id: team })
            ? { teamId: team }
            : {}),
        },
      };
    }
    case "invitation":
      return { to: "/o/$orgSlug/members", params: { orgSlug }, search: { tab: "invitations" } };
    // A Team's, on its Notifications tab; Organization admin email's, on
    // its tab; the Organization digest's, on Extra addresses.
    case "extra_address":
      if (name.place === "organization-admin-email") {
        return { to: "/o/$orgSlug/email/organization-admins", params: { orgSlug } };
      }
      return name.teamId === undefined
        ? { to: "/o/$orgSlug/email/extra-addresses", params: { orgSlug } }
        : {
            to: "/o/$orgSlug/teams/$teamId",
            params: { orgSlug, teamId: name.teamId },
            search: { tab: "notifications" },
          };
    case "team_settings":
      return {
        to: "/o/$orgSlug/teams/$teamId",
        params: { orgSlug, teamId: name.id },
        search: { tab: name.place === "notifications" ? "notifications" : "defaults" },
      };
    case "organization":
      switch (name.place) {
        case "extra-addresses":
          return { to: "/o/$orgSlug/email/extra-addresses", params: { orgSlug } };
        case "organization-admin-email":
          return { to: "/o/$orgSlug/email/organization-admins", params: { orgSlug } };
        case "key-vaults":
          return { to: "/o/$orgSlug/key-vaults", params: { orgSlug } };
        default:
          return { to: "/o/$orgSlug/defaults", params: { orgSlug } };
      }
    case "subscription":
      return { to: "/o/$orgSlug/notifications", params: { orgSlug }, hash: "subscriptions" };
    // Its result page, where its list is. A Team's members' is under the
    // Team while it's there, and under Members once it's gone.
    case "bulk_action":
      if (name.bulkAction === undefined) return undefined;
      return bulkResultPage(orgSlug, {
        id: name.id,
        action: name.bulkAction,
        ...(name.teamId !== undefined && objects.has({ type: "team", id: name.teamId })
          ? { teamId: name.teamId }
          : {}),
      });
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
   * connection"), or the names that say which words are ("claim request,
   * Payments, Payroll API"), or undefined, its words alone, for words that
   * describe it and so say its kind already ("the Mail connection") or say
   * it all ("Organization defaults").
   */
  label: string | undefined;
}

/** A name's accessible name, as AuditLink's label says. */
function linkLabel(name: AuditName): string | undefined {
  if (name.description) return undefined;
  if (name.words) {
    return name.about === undefined || name.about.length === 0
      ? undefined
      : [name.name, ...name.about].join(", ");
  }
  return `${name.name}, ${auditObjectKind[name.type]}`;
}

/**
 * Which names in a sentence are links, part by part, as auditNamePage says,
 * undefined for words and for the names that aren't: an object's name after
 * its first link, and any after maxLinks of them. Names link before words
 * for an object (AuditName.words), so where a sentence would have more than
 * maxLinks, words are what's left plain (#294, §12.1). Words that stand in
 * for a name (AuditName.insteadOf) link only where that name doesn't.
 */
export function sentenceLinks(
  sentence: AuditSentence,
  orgSlug: string,
  objects: OpenableObjects,
  own?: Pick<AuditObject, "type" | "id">,
): (AuditLink | undefined)[] {
  const out: (AuditLink | undefined)[] = sentence.map(() => undefined);
  const linked = new Set<string>();
  // The objects linked, whatever their place, for words that stand in for one.
  const objectsLinked = new Set<string>();
  for (const words of [false, true]) {
    sentence.forEach((part, i) => {
      if (typeof part === "string" || (part.words === true) !== words) return;
      const standsFor = part.insteadOf;
      if (standsFor && objectsLinked.has(`${standsFor.type}:${standsFor.id}`)) return;
      // An object's places are each their own link: an app registration,
      // and its Note.
      const key = `${part.type}:${part.id}:${part.place ?? ""}`;
      if (linked.has(key) || linked.size >= maxLinks) return;
      const link = auditNamePage(orgSlug, part, objects, own);
      if (link === undefined) return;
      linked.add(key);
      objectsLinked.add(`${part.type}:${part.id}`);
      out[i] = { key, link, label: linkLabel(part) };
    });
  }
  return out;
}

/**
 * The Who column's link, to the member's page, for the reader who may open
 * it, as the page's objects say: an Organization admin. Lookout, and anyone
 * not a member now, isn't one. It's outside the sentence, so it doesn't
 * count toward its links.
 */
export function actorLink(
  orgSlug: string,
  entry: AuditEntry,
  objects: OpenableObjects,
): AuditLink | undefined {
  const account = entry.actor.account;
  if (account === null) return undefined;
  const name: AuditName = { type: "account", id: account.id, name: account.displayName };
  const link = auditNamePage(orgSlug, name, objects);
  if (link === undefined) return undefined;
  return { key: `account:${account.id}`, link, label: linkLabel(name) };
}
