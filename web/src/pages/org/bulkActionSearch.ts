/** The outcomes the result page filters by, as its chips (bulk-actions.md §9.3). */
export const outcomeFilters = ["done", "skipped", "failed"] as const;
export type OutcomeFilter = (typeof outcomeFilters)[number];

export interface BulkActionSearch {
  outcome?: OutcomeFilter;
}

/** Keeps only an outcome the page filters by. */
export function validateBulkActionSearch(search: Record<string, unknown>): BulkActionSearch {
  const outcome = outcomeFilters.find((o) => o === search.outcome);
  return outcome ? { outcome } : {};
}
