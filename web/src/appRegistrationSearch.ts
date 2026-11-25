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
 * that tab.
 */
export interface AppRegistrationSearch {
  tab?: Exclude<AppRegistrationTab, "bindings">;
  binding?: string;
}

/** Keeps a binding's ID, or else a known tab, from a URL's search. */
export function validateAppRegistrationSearch(
  search: Record<string, unknown>,
): AppRegistrationSearch {
  if (typeof search.binding === "string" && search.binding !== "") {
    return { binding: search.binding };
  }
  const tab = appRegistrationTabs.find((t) => t === search.tab);
  return tab === undefined || tab === "bindings" ? {} : { tab };
}
