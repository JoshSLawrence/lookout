import { activitySearch } from "./activitySearch";
import type { AuditFilters } from "./auditFilters";
import { cutToMaxLength } from "./search";

/** The Team page's tabs. */
export const teamTabs = [
  "members",
  "app-registrations",
  "notifications",
  "defaults",
  "activity",
] as const;

/**
 * Tabs the Team page had, and the tab that has their content now: the
 * Digest tab became Notifications, and links to it live on in email.
 */
const renamedTabs = new Map<unknown, TeamTab>([["digest", "notifications"]]);

/** A tab of the Team page. */
export type TeamTab = (typeof teamTabs)[number];

/**
 * The Team page's search: the tab to open first, such as ?tab=activity;
 * with the Members tab, the first, its search, ?q=…; and with the Activity
 * tab, its filters, named and checked as the audit log's are, so a link
 * such as a Team digest's opens the Activity filtered:
 * ?tab=activity&action=rotation_binding.rotated&since=…&until=….
 */
export interface TeamSearch extends AuditFilters {
  tab?: TeamTab;
  /** The Team members whose name, email or username has every word of it. */
  q?: string;
}

/**
 * Keeps a known tab from a URL's search, or the tab a renamed one became,
 * the Members tab's search with that tab only, and the Activity's filters
 * with the Activity tab only; drops anything else.
 */
export function validateTeamSearch(search: Record<string, unknown>): TeamSearch {
  const tab = teamTabs.find((t) => t === search.tab) ?? renamedTabs.get(search.tab);
  if (tab === undefined) {
    // An unknown tab opens Members, but not with a search it never had.
    return search.tab === undefined ? membersSearch(search) : {};
  }
  if (tab === "members") return { tab, ...membersSearch(search) };
  if (tab !== "activity") return { tab };
  return { tab, ...teamActivityFilters({ ...search, tab }) };
}

/** The Members tab's search, trimmed and cut to the one search's 200 characters, if there's one. */
function membersSearch(search: Record<string, unknown>): { q?: string } {
  // A search of digits only comes back from the URL as a number.
  if (typeof search.q !== "string" && typeof search.q !== "number") return {};
  const q = cutToMaxLength(String(search.q)).trim();
  return q ? { q } : {};
}

/** The Activity's filters in a Team page search. */
export function activityFilters(search: TeamSearch): AuditFilters {
  return teamActivityFilters(search as Record<string, unknown>);
}

/**
 * The audit log's filters that a Team's Activity offers: all but the Team,
 * which it fixes.
 */
function teamActivityFilters(search: Record<string, unknown>): AuditFilters {
  return activitySearch(search, ["appRegistrationId", "entraTenantId"]);
}
