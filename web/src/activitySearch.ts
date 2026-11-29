import { validateAuditSearch, type AuditFilters } from "./auditFilters";

/** A filter that names an object, which an Activity's filter bar may offer besides action, actor and dates. */
export type ActivityObjectFilter = "teamId" | "appRegistrationId" | "entraTenantId";

/**
 * An Activity's filters in its page's search, named and checked as the
 * audit log's are: with its Activity tab only, as a tab's own filters stay
 * with that tab's history entry when another opens. Of the filters naming
 * an object, only those its filter bar offers are kept, so none is set,
 * such as the one the Activity fixes, that the bar can't show or clear.
 */
export function activitySearch(
  search: Record<string, unknown>,
  offered: readonly ActivityObjectFilter[],
): AuditFilters {
  if (search.tab !== "activity") return {};
  const { teamId, appRegistrationId, entraTenantId, ...filters } = validateAuditSearch(search);
  const out: AuditFilters = filters;
  if (teamId !== undefined && offered.includes("teamId")) out.teamId = teamId;
  if (appRegistrationId !== undefined && offered.includes("appRegistrationId")) {
    out.appRegistrationId = appRegistrationId;
  }
  if (entraTenantId !== undefined && offered.includes("entraTenantId")) {
    out.entraTenantId = entraTenantId;
  }
  return out;
}
