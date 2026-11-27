/** A Key Vault connection's page's tabs. Connection is the one it opens on. */
export const keyVaultConnectionTabs = ["connection", "vaults", "details", "activity"] as const;

/** A tab of a Key Vault connection's page. */
export type KeyVaultConnectionTab = (typeof keyVaultConnectionTabs)[number];

/** A Key Vault connection's page's search: the open tab, such as ?tab=vaults, unless it's Connection. */
export interface KeyVaultConnectionSearch {
  tab?: Exclude<KeyVaultConnectionTab, "connection">;
}

/** Keeps a known tab from a URL's search. */
export function validateKeyVaultConnectionSearch(
  search: Record<string, unknown>,
): KeyVaultConnectionSearch {
  const tab = keyVaultConnectionTabs.find((t) => t === search.tab);
  return tab === undefined || tab === "connection" ? {} : { tab };
}

/**
 * The Key Vault connection that an old link to the Connections tab names in
 * its fragment, such as an email's #<id>, if it's an ID at all.
 */
export function linkedConnection(hash: string): string | undefined {
  const id = hash.replace(/^#/, "");
  return /^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i.test(id) ? id : undefined;
}
