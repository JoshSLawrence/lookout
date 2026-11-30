import { useMatch, useNavigate, useRouter } from "@tanstack/react-router";
import { useCallback } from "react";

import type { AuditFilters } from "./auditFilters";

/** The open page's next search, or how to make it from the last. */
type SearchChange = object | ((prev: Record<string, unknown>) => object);

/**
 * Changes what the open page's URL says, other than its tab: a filter, a
 * toggle, a search or a sort, or a link's one-time instruction once read.
 * It changes the history entry it's on rather than opening one, so Back
 * leaves the page as a whole rather than undoing one change at a time
 * (direction.md §3, Back and Forward). A tab opens through useUrlTab
 * instead, and the route's search check has the last word on what stays.
 *
 * keepScroll leaves the page where it is, as for a filter within a tab;
 * otherwise it goes to the top, as a list that starts over does. state
 * changes the entry's history state too, such as to take out what a
 * navigation left for the page once it's read. ignoreBlocker makes the
 * change without asking a settings form on the page about its unsaved
 * changes: for the page's own clean-up of its URL, such as a link's
 * one-time instruction once read, which isn't leaving.
 *
 * It changes nothing once the URL is another page's, as when a change comes
 * just as the page is left: that entry isn't this page's to change.
 *
 * ESLint allows a navigation that replaces only here and in useUrlTab. It's
 * the same function from render to render, so an effect can depend on it.
 */
export function useReplaceSearch() {
  const navigate = useNavigate();
  const router = useRouter();
  // The page's own path, from the route it's rendered in.
  const page = useMatch({ strict: false, select: (m) => m.pathname });
  type Options = Parameters<typeof navigate>[0];
  return useCallback(
    async (
      search: SearchChange,
      {
        keepScroll = false,
        state,
        ignoreBlocker = false,
      }: { keepScroll?: boolean; state?: Options["state"]; ignoreBlocker?: boolean } = {},
    ) => {
      if (samePath(router.latestLocation.pathname, page)) {
        await navigate({
          to: ".",
          // The open page's own search, which its route checks.
          search: search as Options["search"],
          replace: true,
          resetScroll: !keepScroll,
          ...(state === undefined ? {} : { state }),
          ...(ignoreBlocker ? { ignoreBlocker } : {}),
        });
      }
    },
    [navigate, router, page],
  );
}

/** Whether two paths are one, whether or not either ends in a slash. */
function samePath(a: string, b: string): boolean {
  const trim = (p: string) => (p.length > 1 ? p.replace(/\/+$/, "") : p);
  return trim(a) === trim(b);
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
