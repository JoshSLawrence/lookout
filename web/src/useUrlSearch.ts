import { useNavigate } from "@tanstack/react-router";

import type { AuditFilters } from "./auditFilters";

/** The open page's next search, or how to make it from the last. */
type SearchChange =
  Record<string, unknown> | ((prev: Record<string, unknown>) => Record<string, unknown>);

/**
 * Changes what the open page's URL says, other than its tab: a filter, a
 * toggle, a search or a sort, or a link's one-time instruction once read.
 * It changes the history entry it's on rather than opening one, so Back
 * leaves the page as a whole rather than undoing one change at a time
 * (direction.md §3, Back and Forward). A tab opens through useUrlTab
 * instead, and the route's search check has the last word on what stays.
 *
 * keepScroll leaves the page where it is, as for a filter within a tab;
 * otherwise it goes to the top, as a list that starts over does.
 */
export function useReplaceSearch() {
  const navigate = useNavigate();
  return (search: SearchChange, { keepScroll = false }: { keepScroll?: boolean } = {}) =>
    navigate({
      to: ".",
      // The open page's own search, which its route checks.
      search: search as Parameters<typeof navigate>[0]["search"],
      replace: true,
      resetScroll: !keepScroll,
    });
}

/**
 * The changes to an Activity's filters, which live in its page's URL with
 * its Activity tab, as ?tab=activity&group=…: each changes the entry it's on,
 * and leaves the page where it is.
 */
export function useUrlActivityFilters() {
  const replaceSearch = useReplaceSearch();
  return (filters: AuditFilters) => {
    void replaceSearch({ tab: "activity", ...filters }, { keepScroll: true });
  };
}
