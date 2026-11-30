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
 * one-time instruction once read, which isn't leaving. While a Back or
 * Forward waits on the form's question, the browser is already on another
 * entry, which isn't the page's to change: the clean-up waits until the
 * browser is back on the page's entry, as after Keep editing, and is
 * dropped if the page is left.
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
      const onPage = () => samePath(router.latestLocation.pathname, page);
      const replace = () =>
        navigate({
          to: ".",
          // The open page's own search, which its route checks.
          search: search as Options["search"],
          replace: true,
          resetScroll: !keepScroll,
          ...(state === undefined ? {} : { state }),
          ...(ignoreBlocker ? { ignoreBlocker } : {}),
        });
      // The entry the page is on now, which is the one to clean up.
      const entry = keyOf(router.history.location.state);
      const browserOnEntry = () => {
        const browser = keyOf(window.history.state);
        // Where either can't say, as with a history in memory, it is.
        return entry === undefined || browser === undefined || browser === entry;
      };
      // Without ignoreBlocker a held way out is the blocker's to deal with.
      if (!ignoreBlocker || browserOnEntry()) {
        if (onPage()) await replace();
        return;
      }
      await new Promise<void>((resolve) => {
        let done = false;
        const finish = () => {
          done = true;
          unsubscribe();
          window.removeEventListener("popstate", check);
          resolve();
        };
        // After the router has heard of each move, a turn later.
        function check() {
          setTimeout(() => {
            if (done) return;
            // Another entry, as Discard changes lets the Back go to, even
            // one of this page: there's nothing of this one's to clean.
            if (!onPage() || keyOf(router.history.location.state) !== entry) {
              finish();
            } else if (browserOnEntry()) {
              finish();
              void replace();
            }
          }, 0);
        }
        const unsubscribe = router.subscribe("onResolved", check);
        window.addEventListener("popstate", check);
      });
    },
    [navigate, router, page],
  );
}

/**
 * A history entry's key, as the router keeps it in its state, to tell the
 * entry the page is on from one a Back or Forward, held by a settings
 * form's question, has already taken the browser to.
 */
function keyOf(state: unknown): string | undefined {
  const key = (state as { __TSR_key?: unknown } | null)?.__TSR_key;
  return typeof key === "string" ? key : undefined;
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
