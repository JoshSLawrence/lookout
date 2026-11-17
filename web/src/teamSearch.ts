/** The Team page's tabs. */
export const teamTabs = [
  "members",
  "app-registrations",
  "digest",
  "subscriptions",
  "activity",
] as const;

/** A tab of the Team page. */
export type TeamTab = (typeof teamTabs)[number];

/** The Team page's search: the tab to open first, such as ?tab=activity, which a Team digest links to. */
export interface TeamSearch {
  tab?: TeamTab;
}

/** Keeps a known tab from a URL's search, and drops anything else. */
export function validateTeamSearch(search: Record<string, unknown>): TeamSearch {
  const tab = teamTabs.find((t) => t === search.tab);
  return tab === undefined ? {} : { tab };
}
