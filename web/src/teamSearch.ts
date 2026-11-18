import { validateAuditSearch, type AuditFilters } from "./auditFilters";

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

/**
 * The Team page's search: the tab to open first, such as ?tab=activity,
 * and, with the Activity tab, its filters, named and checked as the audit
 * log's are, so a link such as a Team digest's opens the Activity filtered:
 * ?tab=activity&action=rotation_binding.rotated&since=…&until=….
 */
export interface TeamSearch extends AuditFilters {
  tab?: TeamTab;
}

/**
 * Keeps a known tab from a URL's search, and the Activity's filters with
 * the Activity tab only; drops anything else.
 */
export function validateTeamSearch(search: Record<string, unknown>): TeamSearch {
  const tab = teamTabs.find((t) => t === search.tab);
  if (tab === undefined) return {};
  if (tab !== "activity") return { tab };
  return { tab, ...validateAuditSearch(search) };
}

/** The Activity's filters in a Team page search. */
export function activityFilters(search: TeamSearch): AuditFilters {
  return search.tab === "activity" ? validateAuditSearch(search as Record<string, unknown>) : {};
}
