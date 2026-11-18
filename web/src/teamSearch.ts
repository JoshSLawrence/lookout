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
  return { tab, ...teamActivityFilters(search) };
}

/** The Activity's filters in a Team page search. */
export function activityFilters(search: TeamSearch): AuditFilters {
  return search.tab === "activity" ? teamActivityFilters(search as Record<string, unknown>) : {};
}

/**
 * The audit log's filters that a Team's Activity offers: all but the Team,
 * which it fixes, so none is set that the filter bar can't show or clear.
 */
function teamActivityFilters(search: Record<string, unknown>): AuditFilters {
  const filters = validateAuditSearch(search);
  delete filters.teamId;
  return filters;
}
