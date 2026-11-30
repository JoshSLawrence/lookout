import {
  useNavigate,
  useRouter,
  useRouterState,
  type RegisteredRouter,
  type RouteById,
  type RouteIds,
} from "@tanstack/react-router";
import { useEffect, useEffectEvent, useRef, useState } from "react";

type RouteTree = RegisteredRouter["routeTree"];
// Each route's on its own, as not every route has a tab.
type TabOf<Search> = Search extends unknown
  ? "tab" extends keyof Search
    ? NonNullable<Search["tab"]>
    : never
  : never;

/** A tab that one of the app's routes takes in its search, as ?tab=…. */
type UrlTab = TabOf<RouteById<RouteTree, RouteIds<RouteTree>>["types"]["fullSearchSchema"]>;

/**
 * The open tab of a page whose tabs live in its URL, as ?tab=…, so Back and
 * Forward return to it (direction.md §3, Back and Forward). inUrl is the
 * tab the URL names, as the route's search has checked it; the first tab
 * has no parameter.
 *
 * Opening a tab opens a history entry, so Back returns to the tab before.
 * It leaves behind the rest of that tab's search, such as its Activity's
 * filters, which stay with that entry. replace is for a tab the page opens
 * by itself rather than one a person chose, such as once a link's one-time
 * instruction is read: it changes the entry it's on.
 *
 * keep is the search that's the page's rather than one tab's, such as
 * filters that apply to every tab: it stays as each tab opens.
 *
 * A tab shows as soon as it's opened, before the URL has followed, so what
 * opens one can focus something in it at once. While a settings form on the
 * page has unsaved changes, it waits for the URL instead: the form asks
 * before the tab changes (direction.md §3, Saving settings), and a
 * navigation it keeps from happening never settles, so a tab shown at once
 * would stay open over the form.
 */
export function useUrlTab<Tab extends UrlTab, First extends string>(
  inUrl: Tab | undefined,
  first: First,
  keep: Record<string, unknown> = {},
) {
  const navigate = useNavigate();
  const router = useRouter();
  const fromUrl: Tab | First = inUrl ?? first;
  // The tab just opened, until its navigation settles, whether it's
  // committed or overtaken, such as by Back: then the URL's tab shows.
  const [opening, setOpening] = useState<Tab | First>();
  const latest = useRef(0);
  const tab = opening ?? fromUrl;
  const go = (next: Tab | First, replace: boolean) =>
    navigate({
      to: ".",
      // Every tab but the first is one the route's search takes.
      search: { ...(next === first ? {} : { tab: next as Tab }), ...keep },
      replace,
      // A tab is a part of the page, which stays where it is.
      resetScroll: false,
    });
  const openTab = (next: Tab | First, { replace = false }: { replace?: boolean } = {}) => {
    const n = ++latest.current;
    // A blocker is there only while a form has something to ask about.
    const held = router.history._getBlockers().length > 0;
    setOpening(held ? undefined : next);
    // Settled either way, the URL's tab shows again: a navigation that
    // fails shows the router's own error.
    const settled = () => {
      if (latest.current === n) setOpening(undefined);
    };
    void go(next, replace).then(settled, settled);
  };

  // A ?tab= that names none of the page's tabs, such as a mistyped link's,
  // shows the first, and leaves the URL in place of its entry, so the URL
  // never names a tab that isn't shown. It's read only once the router is
  // idle, when the URL and the route's checked search agree.
  const named = useRouterState({
    select: (s) =>
      s.status === "idle" && (s.location.search as { tab?: unknown }).tab !== undefined,
  });
  const unknown = named && inUrl === undefined;
  const dropUnknown = useEffectEvent(() => {
    go(first, true).catch(() => {
      // The router shows its own error.
    });
  });
  useEffect(() => {
    if (unknown) dropUnknown();
  }, [unknown]);
  return [tab, openTab] as const;
}
