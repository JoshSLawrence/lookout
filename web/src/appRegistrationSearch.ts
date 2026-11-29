import { activitySearch } from "./activitySearch";
import type { AuditFilters } from "./auditFilters";

/** The app registration page's tabs. Rotation bindings is the one it opens on. */
export const appRegistrationTabs = [
  "bindings",
  "client-secrets",
  "certificates",
  "details",
  "activity",
] as const;

/** A tab of the app registration page. */
export type AppRegistrationTab = (typeof appRegistrationTabs)[number];

/**
 * The app registration page's search: the open tab, such as ?tab=activity,
 * unless it's Rotation bindings, the default; or, in a link to one of its
 * Rotation bindings in the table, that binding's ID, ?binding=…, which opens
 * that tab; or, in a link to one of its client secrets, its key ID,
 * ?clientSecret=…, which opens the Client secrets tab. Each tab's own filters are kept with it: Rotation bindings'
 * ?needsAttention=true, and the Activity's, named as the audit log's are.
 */
export interface AppRegistrationSearch extends AuditFilters {
  tab?: Exclude<AppRegistrationTab, "bindings">;
  binding?: string;
  /** A client secret's key ID, whose row a link marks. */
  clientSecret?: string;
  /** Shows only the Rotation bindings that need attention. */
  needsAttention?: true;
}

/**
 * Keeps a binding's ID, or else a client secret's key ID, or else a known
 * tab and its filters, from a URL's search. Each ID is a one-time
 * instruction, kept alone: the page reads it, then takes it out.
 */
export function validateAppRegistrationSearch(
  search: Record<string, unknown>,
): AppRegistrationSearch {
  if (typeof search.binding === "string" && search.binding !== "") {
    return { binding: search.binding };
  }
  if (typeof search.clientSecret === "string" && search.clientSecret !== "") {
    return { clientSecret: search.clientSecret };
  }
  const tab = appRegistrationTabs.find((t) => t === search.tab);
  if (tab === undefined || tab === "bindings") {
    return search.needsAttention === true || search.needsAttention === "true"
      ? { needsAttention: true }
      : {};
  }
  return tab === "activity" ? { tab, ...appRegistrationActivityFilters(search) } : { tab };
}

/**
 * The Activity's filters in an app registration page's search. It offers
 * the Team, as Teams have claimed it in turn, and fixes the rest.
 */
export function appRegistrationActivityFilters(search: Record<string, unknown>): AuditFilters {
  return activitySearch(search, ["teamId"]);
}
