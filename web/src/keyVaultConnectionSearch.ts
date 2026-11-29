import { activitySearch } from "./activitySearch";
import type { AuditFilters } from "./auditFilters";

/** A Key Vault connection's page's tabs. Connection is the one it opens on. */
export const keyVaultConnectionTabs = ["connection", "vaults", "details", "activity"] as const;

/** A tab of a Key Vault connection's page. */
export type KeyVaultConnectionTab = (typeof keyVaultConnectionTabs)[number];

/**
 * A Key Vault connection's page's search: the open tab, such as ?tab=vaults,
 * unless it's Connection, and with the Activity tab, its filters, named as
 * the audit log's are.
 */
export interface KeyVaultConnectionSearch extends AuditFilters {
  tab?: Exclude<KeyVaultConnectionTab, "connection">;
}

/** Keeps a known tab, and the Activity's filters with its tab, from a URL's search. */
export function validateKeyVaultConnectionSearch(
  search: Record<string, unknown>,
): KeyVaultConnectionSearch {
  const tab = keyVaultConnectionTabs.find((t) => t === search.tab);
  if (tab === undefined || tab === "connection") return {};
  return tab === "activity" ? { tab, ...keyVaultConnectionActivityFilters(search) } : { tab };
}

/**
 * The Activity's filters in a Key Vault connection's page's search. It
 * offers no object filter: its entries are about the connection alone.
 */
export function keyVaultConnectionActivityFilters(search: Record<string, unknown>): AuditFilters {
  return activitySearch(search, []);
}

/**
 * The Key Vault connection that an old link to the Connections tab names in
 * its fragment, such as an email's #<id>, if it's an ID at all.
 */
export function linkedConnection(hash: string): string | undefined {
  const id = hash.replace(/^#/, "");
  return /^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i.test(id) ? id : undefined;
}
