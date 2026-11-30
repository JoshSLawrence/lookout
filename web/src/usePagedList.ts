import {
  focusManager,
  hashKey,
  useInfiniteQuery,
  useQueryClient,
  type InfiniteData,
  type QueryClient,
  type QueryKey,
  type UseInfiniteQueryOptions,
  type UseInfiniteQueryResult,
} from "@tanstack/react-query";
import { useMatch, useRouterState } from "@tanstack/react-router";
import { useCallback, useEffect, useEffectEvent, useRef, useState } from "react";

import { useToast } from "./components/ui/useToast";
import { EntryMemory, entryKey } from "./entryMemory";
import { formatLag } from "./labels";
import { openAtTop } from "./scrollMemory";
import { forgetOpenRows } from "./useEntryOpen";
import { useRowsAtATime, type RowsAtATime, type RowsTable } from "./useRowsAtATime";

/**
 * A list that shows a page at a time, and holds one more than it shows
 * (lists-at-scale.md §4.4): the next page is fetched once the foot comes
 * within a screen of the window, or takes focus, so Show more reveals it
 * at once, and then fetches the page after. A page is the table's rows at
 * a time (useRowsAtATime). A change of the query's key, such as a filter,
 * starts again at the first page and drops the page fetched ahead.
 *
 * Coming back to a list is all or nothing (§4.5): while it's cached, for
 * 30 minutes after its page is left, every row that was shown is drawn in
 * the first render, so the window comes back exactly where it was; after
 * that it opens at its first page, at the top. It never refetches itself,
 * as an infinite query would ask for every page it holds, one after
 * another: rows a minute old or more are checked with the first page, and
 * the page fetched ahead is fetched again, never more than two requests.
 */

/** How long a paged list stays cached once its page is left. Everything else keeps TanStack Query's 5 minutes. */
export const pagedListGcMs = 30 * 60_000;

/** How old a paged list's rows are before the status line says so, and coming back checks them. */
export const pagedListFreshMs = 60_000;

/** What a list's foot (ListFoot) shows, and does. */
export interface PagedListFoot {
  /** How many rows are shown. */
  shown: number;
  /** How many there are in all, or undefined for a list with no total, such as the audit log. */
  total: number | undefined;
  /** Whether there are rows past those shown. */
  hasMore: boolean;
  /** How many Show more adds. */
  next: number;
  /** Whether Show more is waiting: for its page, which wasn't fetched ahead, or for a new rows at a time. */
  loading: boolean;
  /** Shows the next page: at once if it was fetched ahead, else once it's loaded. */
  showMore: () => void;
  rows: RowsAtATime;
  /** Starts the list again, at its top, with that many rows at a time. */
  setRows: (rows: RowsAtATime) => void;
  /** What the foot's hidden status line says, after Show more or a new rows at a time. */
  announcement: string;
  /** The foot's element, for the fetch ahead to watch. */
  footRef: (el: HTMLElement | null) => void;
}

/** What a list's status line (ListStatus) says of its rows' age, and does. */
export interface PagedListStatus {
  /** How long ago the rows were loaded, such as "12 min ago", once that's a minute or more. */
  ago: string | undefined;
  /** Starts the list again at its first page, at the top of the window, with focus on the status line. */
  refresh: () => void;
  /** The status line's count, which takes focus once refresh has started the list again. */
  ref: (el: HTMLElement | null) => void;
}

export interface PagedList<TItem, TPage = unknown> {
  /** The rows shown, or undefined until the first page loads. */
  items: TItem[] | undefined;
  /** The query, whose pages include the one fetched ahead. */
  query: UseInfiniteQueryResult<InfiniteData<TPage>>;
  foot: PagedListFoot;
  status: PagedListStatus;
}

/** What a check of rows loaded a while ago found: the first page again, with the true total. */
interface Check {
  /** The list's key, and when the rows it checked were loaded. */
  key: string;
  loadedAt: number;
  /** The total loaded, and the server's now. */
  was: number | undefined;
  total: number | undefined;
  /** Whether the total or the first page's rows differ from those loaded. */
  changed: boolean;
}

/** The last list a table showed in a history entry: its query's key, and how many pages. */
interface Shown {
  key: string;
  pages: number;
}

/**
 * How many pages each table showed, by its history entry, then by its
 * page and table: kept as useEntryOpen keeps open rows, so Back shows as
 * many as were shown, while the cache still holds them, and not the page
 * fetched ahead. Only the last list each showed is kept, so a filter
 * turned off again, which changes the entry it's on, starts at the first
 * page.
 */
const shownPages = new EntryMemory<ReadonlyMap<string, Shown>>();

function rememberShown(entry: string, table: string, shown: Shown) {
  const tables = shownPages.get(entry);
  const kept = tables?.get(table);
  if (kept?.key === shown.key && kept.pages === shown.pages) return;
  shownPages.set(entry, new Map(tables).set(table, shown));
}

/** Whether the browser asks to save data, when the next page isn't fetched until asked for. */
function savesData(): boolean {
  const connection = (navigator as Navigator & { connection?: { saveData?: boolean } }).connection;
  return connection?.saveData === true;
}

/** The body rows of the table above the foot: the nearest element before it that has one. */
function rowsAbove(foot: HTMLElement | null): Element[] {
  for (let el = foot?.previousElementSibling; el; el = el.previousElementSibling) {
    const table = el.matches("table") ? el : el.querySelector("table");
    if (table) return [...table.querySelectorAll(":scope > tbody > tr")];
  }
  return [];
}

/**
 * Focuses the first link in the first row that wasn't there before, or
 * else the row itself: after Show more, the button focus was on has moved
 * down by a page, and the new rows start where it was (lists-at-scale.md
 * §4.7). It doesn't scroll.
 */
function focusFirstNew(foot: HTMLElement | null, before: ReadonlySet<Element>) {
  const row = rowsAbove(foot).find((r) => !before.has(r));
  if (!(row instanceof HTMLElement)) return;
  const name = row.querySelector<HTMLElement>("a[href]");
  if (name) {
    name.focus({ preventScroll: true });
    return;
  }
  if (!row.hasAttribute("tabindex")) row.tabIndex = -1;
  row.focus({ preventScroll: true });
}

/**
 * Puts rows that a change made from a list has changed in every cached
 * page of the paged lists under queryKey, from the API's answer, keeping
 * when they were loaded (lists-at-scale.md §4.5). The invalidation that
 * follows the change then refetches a list that shows one page, and checks
 * one that shows more with one request, rather than refetching every page.
 */
export function patchPagedLists<TPage>(
  queryClient: QueryClient,
  queryKey: QueryKey,
  patch: (page: TPage) => TPage,
) {
  for (const query of queryClient.getQueryCache().findAll({ queryKey })) {
    const data = query.state.data as Partial<InfiniteData<TPage>> | undefined;
    if (!Array.isArray(data?.pages) || !Array.isArray(data.pageParams)) continue;
    const pages = data.pages;
    queryClient.setQueryData(
      query.queryKey,
      { pages: pages.map(patch), pageParams: data.pageParams },
      { updatedAt: query.state.dataUpdatedAt },
    );
  }
}

/** What the notice that a list has changed adds to its title, from the totals. */
function changeOf(
  was: number | undefined,
  now: number | undefined,
  noun: { one: string; many: string } | undefined,
): string | undefined {
  if (was === undefined || now === undefined || was === now || noun === undefined) return undefined;
  const by = Math.abs(now - was);
  return `It has ${by.toLocaleString()} ${now > was ? "more" : "fewer"} ${by === 1 ? noun.one : noun.many} now.`;
}

function showing(shown: number, total: number | undefined): string {
  return total === undefined
    ? `Showing ${shown.toLocaleString()}.`
    : `Showing ${shown.toLocaleString()} of ${total.toLocaleString()}.`;
}

export function usePagedList<TPage, TItem, TKey extends QueryKey>(
  table: RowsTable,
  options: (
    rows: RowsAtATime,
  ) => UseInfiniteQueryOptions<TPage, Error, InfiniteData<TPage>, TKey, string>,
  {
    items: itemsOf,
    total: totalOf,
    describe,
    noun,
  }: {
    /** A page's rows. */
    items: (page: TPage) => TItem[];
    /** How many there are in all, from the first page. Without it, the foot counts what's shown. */
    total?: (page: TPage) => number;
    /** What the hidden status line says once Show more has added some. */
    describe: (added: number, shown: number, total: number | undefined) => string;
    /** What one row is, and several, for the notice that the list has changed. */
    noun?: { one: string; many: string };
  },
): PagedList<TItem, TPage> {
  const queryClient = useQueryClient();
  const toast = useToast();
  const [rows, storeRows] = useRowsAtATime(table);
  const base = options(rows);
  const key = hashKey(base.queryKey);
  // The key of a new rows at a time, from when it's chosen until the next
  // Show more: until it lands, the rows shown, and the foot with its
  // control, stay, so the control keeps focus (lists-at-scale.md §4.2).
  const [resizedTo, setResizedTo] = useState<string>();
  const resizing = resizedTo === key;
  const query = useInfiniteQuery({
    ...base,
    gcTime: pagedListGcMs,
    // Never stale, so it never refetches itself: not on mounting, focus or
    // reconnecting, nor when it's invalidated, each of which would ask for
    // every page it holds, one after another (40 for 1,000 rows). It's
    // checked instead, below. A list not yet loaded still loads.
    staleTime: "static",
    placeholderData: (previous) => (resizing ? previous : undefined),
  });
  const placeholder = query.isPlaceholderData;
  // While a new rows at a time loads, the old first page stands in.
  const pages = placeholder ? query.data.pages.slice(0, 1) : query.data?.pages;
  const loaded = pages?.length ?? 0;

  // How many pages are shown. Back or Forward to an entry shows as many as
  // it last did, while that was this list and the cache still holds them;
  // a new entry, or a new key in the same entry, such as a filter, the
  // first. While the router navigates, the location and the search the key
  // is made from change a render apart, in either order, so the entry is
  // only settled once it's idle. Meanwhile the list keeps what it shows
  // until its key changes, as the page being left stays on screen until
  // the next one loads, and then shows what's remembered for the new
  // location and key. The count is remembered for the entry it was
  // settled in, while the key is still the one it showed there.
  const entry = useRouterState({ select: (s) => entryKey(s.location) });
  const idle = useRouterState({ select: (s) => s.status === "idle" });
  const pathname = useMatch({ strict: false, select: (m) => m.pathname });
  const place = `${pathname} ${table}`;
  // As many pages as the entry showed, exactly, while the cache still
  // holds them all; else the first, and the window at the top, if this
  // list was shown there before (lists-at-scale.md §4.5).
  // exact is whether it's coming back to rows it showed there.
  const restore = (): { shown: number; top: boolean; exact: boolean } => {
    const kept = shownPages.get(entry)?.get(place);
    if (kept === undefined) return { shown: 1, top: false, exact: false };
    if (kept.key === key && loaded >= kept.pages) {
      return { shown: kept.pages, top: false, exact: true };
    }
    return { shown: 1, top: true, exact: false };
  };
  // Mounted mid-navigation, the entry isn't settled: the first idle render restores.
  const [state, setState] = useState(() => ({
    key,
    entry: idle ? entry : undefined,
    ...restore(),
  }));
  let shown = state.shown;
  if (state.key !== key || state.entry !== entry) {
    if (!idle) {
      shown = state.key === key ? state.shown : restore().shown;
    } else {
      const next = state.entry !== entry ? restore() : { shown: 1, top: false, exact: false };
      shown = next.shown;
      setState({ key, entry, ...next });
    }
  }
  const settledIn = state.key === key ? state.entry : undefined;
  useEffect(() => {
    if (settledIn !== undefined && !placeholder && loaded > 0) {
      rememberShown(settledIn, place, { key, pages: shown });
    }
  }, [settledIn, place, key, shown, loaded, placeholder]);
  // Back or Forward to it once the cache has let it go: the first page, at
  // the top, with every row closed, as they belong to rows that aren't
  // there. A filter, which changes the entry it's on, keeps the window.
  const toTop = state.top && settledIn !== undefined;
  useEffect(() => {
    if (!toTop) return;
    openAtTop(settledIn);
    forgetOpenRows(settledIn, pathname);
  }, [toTop, settledIn, pathname]);

  // When the rows were loaded, and the check of them, while it's of these.
  const loadedAt = placeholder ? 0 : query.dataUpdatedAt;
  const [check, setCheck] = useState<Check>();
  const checked = check?.key === key && check.loadedAt === loadedAt ? check : undefined;

  const items = pages?.slice(0, shown).flatMap(itemsOf);
  const shownCount = items?.length ?? 0;
  // The count is the server's: the check's, once there's one.
  const totalIn = (all: readonly TPage[] | undefined) => {
    if (checked?.total !== undefined) return checked.total;
    const first = all?.[0];
    return first === undefined || totalOf === undefined ? undefined : totalOf(first);
  };
  const total = totalIn(pages);
  const ready = loaded > shown;
  const hasMore = placeholder
    ? query.data.pages.length > 1 || query.hasNextPage
    : ready || (loaded === shown && query.hasNextPage);
  const following = pages?.[shown];
  const next =
    following !== undefined
      ? itemsOf(following).length
      : total !== undefined
        ? Math.max(1, Math.min(rows, total - shownCount))
        : rows;

  // The key whose Show more is waiting for its page; a new key drops it.
  const [waitingFor, setWaitingFor] = useState<string>();
  const waiting = waitingFor === key;
  const [announcement, setAnnouncement] = useState("");
  const footEl = useRef<HTMLElement | null>(null);
  const before = useRef<ReadonlySet<Element> | null>(null);
  // The key now, for a page that lands after the list has moved on.
  const current = useRef(key);
  useEffect(() => {
    current.current = key;
  }, [key]);

  const { hasNextPage, isFetching, isFetchNextPageError, fetchNextPage } = query;
  // The key whose page after the one Show more showed is wanted, as the
  // foot has moved down by a page and may no longer be near the window.
  const [aheadFor, setAheadFor] = useState<string>();

  /** Shows page from of all, and asks for the one after it to be fetched ahead. */
  const reveal = (from: number, all: readonly TPage[]) => {
    const added = all[from];
    if (added === undefined) return;
    const count = itemsOf(added).length;
    const after = all.slice(0, from + 1).flatMap(itemsOf).length;
    before.current = new Set(rowsAbove(footEl.current));
    setState((s) => ({ ...s, shown: from + 1 }));
    setResizedTo(undefined);
    setAheadFor(key);
    setAnnouncement(describe(count, after, totalIn(all)));
  };

  // Focus goes to the first new row once it's drawn.
  useEffect(() => {
    if (before.current === null) return;
    focusFirstNew(footEl.current, before.current);
    before.current = null;
  }, [shown]);

  const showMore = () => {
    if (waiting || placeholder || pages === undefined) return;
    if (ready) {
      reveal(shown, pages);
      return;
    }
    if (!hasNextPage) return;
    // A press that beat its page shows it once it lands.
    const at = key;
    const from = shown;
    setWaitingFor(at);
    void (async () => {
      let result = await fetchNextPage({ cancelRefetch: false });
      // A refetch that was running answers that, and fetches no next page,
      // whether it worked or failed: once it's done, ask again, as the
      // person did.
      if (
        current.current === at &&
        !result.isFetchNextPageError &&
        (result.data?.pages.length ?? 0) <= from &&
        result.hasNextPage
      ) {
        result = await fetchNextPage({ cancelRefetch: false });
      }
      setWaitingFor((w) => (w === at ? undefined : w));
      if (current.current !== at || result.isFetchNextPageError) return;
      reveal(from, result.data?.pages ?? []);
    })();
  };

  // The fetch ahead: once the foot is within a screen of the window, or
  // has focus, and while no more than what's shown is loaded.
  const [near, setNear] = useState(false);
  const footRef = useCallback((el: HTMLElement | null) => {
    footEl.current = el;
    if (!el) return;
    const onFocus = () => {
      setNear(true);
    };
    el.addEventListener("focusin", onFocus);
    const observer =
      typeof IntersectionObserver === "undefined"
        ? undefined
        : new IntersectionObserver(
            (entries) => {
              setNear(entries.some((e) => e.isIntersecting));
            },
            // A screen above and below the window.
            { rootMargin: "100% 0px 100% 0px" },
          );
    observer?.observe(el);
    return () => {
      footEl.current = null;
      el.removeEventListener("focusin", onFocus);
      observer?.disconnect();
    };
  }, []);
  // Not during a refetch, which would answer the call and fetch nothing:
  // once it's done, this runs again.
  const wantsAhead =
    (near || aheadFor === key) &&
    loaded > 0 &&
    loaded === shown &&
    !placeholder &&
    hasNextPage &&
    !isFetching &&
    !isFetchNextPageError &&
    !savesData();
  useEffect(() => {
    if (wantsAhead) void fetchNextPage({ cancelRefetch: false });
  }, [wantsAhead, fetchNextPage]);

  const setRows = (next: RowsAtATime) => {
    if (next === rows) return;
    setResizedTo(hashKey(options(next).queryKey));
    storeRows(next);
  };

  // The check of rows a minute old or more (lists-at-scale.md §4.5): the
  // first page, which carries the true total, and the page fetched ahead
  // again, as nobody has seen it. The rows shown stay as they are.
  const checking = useRef<AbortController | null>(null);
  useEffect(
    () => () => {
      checking.current?.abort();
    },
    [key],
  );
  const startCheck = useEffectEvent(() => {
    const queryFn = base.queryFn;
    const data = queryClient.getQueryData<InfiniteData<TPage, string>>(base.queryKey);
    const first = data?.pages[0];
    if (placeholder || typeof queryFn !== "function" || data === undefined || first === undefined) {
      return;
    }
    checking.current?.abort();
    const controller = new AbortController();
    checking.current = controller;
    const at = key;
    const loadedWhen = queryClient.getQueryState(base.queryKey)?.dataUpdatedAt ?? 0;
    // Each page on its own, by the list's queryFn, beside the list's own
    // query rather than in it, which would refetch every page it holds.
    const fetchPage = async (pageParam: string, part: string): Promise<TPage | undefined> => {
      const queryKey = [...base.queryKey, "check", part];
      controller.signal.addEventListener("abort", () => {
        void queryClient.cancelQueries({ queryKey, exact: true });
      });
      const data = await queryClient.infiniteQuery({
        queryKey,
        queryFn: (context) => queryFn({ ...context, queryKey: base.queryKey }),
        initialPageParam: pageParam,
        getNextPageParam: () => undefined,
        gcTime: 0,
      });
      return data.pages[0];
    };
    // The page fetched ahead, if there's one: the first not shown.
    const ahead = data.pages.length > shown ? shown : undefined;
    const aheadParam = ahead === undefined ? undefined : data.pageParams[ahead];
    void (async () => {
      const [fresh, next] = await Promise.allSettled([
        fetchPage(data.pageParams[0] ?? "", "first"),
        aheadParam === undefined ? Promise.resolve(undefined) : fetchPage(aheadParam, "ahead"),
      ]);
      if (controller.signal.aborted) return;
      if (next.status === "fulfilled" && next.value !== undefined && ahead !== undefined) {
        const page = next.value;
        queryClient.setQueryData<InfiniteData<TPage, string>>(
          base.queryKey,
          (d) =>
            d !== undefined && d.pageParams[ahead] === aheadParam
              ? { ...d, pages: d.pages.with(ahead, page) }
              : d,
          { updatedAt: loadedWhen },
        );
      }
      // A check that fails changes nothing: the age still says how old they are.
      if (fresh.status === "rejected" || fresh.value === undefined) return;
      // Checked, the list is no longer marked out of date, keeping when its
      // rows loaded: TanStack Query tells of an invalidation only of a query
      // that wasn't already, so the next change made from it still refetches
      // or checks it.
      if (queryClient.getQueryState(base.queryKey)?.isInvalidated === true) {
        queryClient.setQueryData<InfiniteData<TPage, string>>(base.queryKey, (d) => d, {
          updatedAt: loadedWhen,
        });
      }
      const page = fresh.value;
      const was = totalOf?.(first);
      const now = totalOf?.(page);
      const changed =
        was !== now || JSON.stringify(itemsOf(page)) !== JSON.stringify(itemsOf(first));
      setCheck({ key: at, loadedAt: loadedWhen, was, total: now, changed });
    })();
  });
  /** Whether the rows are a minute old or more, or something has marked them out of date. */
  const isOld = () => {
    const at = queryClient.getQueryState(base.queryKey);
    if (at?.data === undefined) return false;
    return at.isInvalidated || Date.now() - at.dataUpdatedAt >= pagedListFreshMs;
  };
  const checkIfOld = useEffectEvent(() => {
    if (isOld()) startCheck();
  });
  // Once it's settled in its entry with its rows. Coming back to rows it
  // showed there, it keeps them and checks them. Anything else, such as a
  // new visit or a filter, isn't a place to keep: it shows the first page,
  // so old rows start afresh, with one request for the first page.
  const hasRows = loaded > 0 && !placeholder;
  const onSettled = useEffectEvent(() => {
    if (!isOld()) return;
    if (state.exact) {
      startCheck();
      return;
    }
    queryClient.setQueryData<InfiniteData<TPage, string>>(
      base.queryKey,
      (d) => d && { pages: d.pages.slice(0, 1), pageParams: d.pageParams.slice(0, 1) },
      { updatedAt: loadedAt },
    );
    void query.refetch();
  });
  useEffect(() => {
    if (settledIn !== undefined && hasRows) onSettled();
  }, [settledIn, key, hasRows]);
  // When a window that's been in the background for a minute or more comes
  // back to the front.
  useEffect(() => {
    let hiddenSince: number | undefined;
    return focusManager.subscribe((focused) => {
      if (!focused) {
        hiddenSince ??= Date.now();
        return;
      }
      const away = hiddenSince === undefined ? 0 : Date.now() - hiddenSince;
      hiddenSince = undefined;
      if (away >= pagedListFreshMs) checkIfOld();
    });
  }, []);
  // When something marks it out of date, such as a change made from it:
  // showing one page, it's refetched, as any query is; showing more, it's
  // checked, and the change itself has been put in place in its rows
  // (patchPagedLists).
  const onInvalidated = useEffectEvent(() => {
    if (placeholder) return;
    if (shown <= 1) void query.refetch();
    else startCheck();
  });
  useEffect(
    () =>
      queryClient.getQueryCache().subscribe((event) => {
        if (
          event.type === "updated" &&
          event.action.type === "invalidate" &&
          event.query.queryHash === key
        ) {
          onInvalidated();
        }
      }),
    [queryClient, key],
  );

  // How old the rows are, said once they're a minute old, and again each minute.
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (loadedAt === 0) return;
    const age = Date.now() - loadedAt;
    const wait =
      age < pagedListFreshMs
        ? pagedListFreshMs - age
        : 60_000 - ((age - pagedListFreshMs) % 60_000);
    const timer = setTimeout(() => {
      setNow(Date.now());
    }, wait);
    return () => {
      clearTimeout(timer);
    };
  }, [loadedAt, now]);
  const age = loadedAt === 0 ? 0 : now - loadedAt;
  const ago = age >= pagedListFreshMs ? `${formatLag(Math.floor(age / 1000))} ago` : undefined;

  const statusEl = useRef<HTMLElement | null>(null);
  const statusRef = useCallback((el: HTMLElement | null) => {
    statusEl.current = el;
  }, []);
  /** Starts the list again at its first page, at the top, with focus on the status line. */
  const refresh = () => {
    checking.current?.abort();
    setCheck(undefined);
    setWaitingFor(undefined);
    setAheadFor(undefined);
    setState((s) => ({ ...s, shown: 1, top: false, exact: false }));
    queryClient.setQueryData<InfiniteData<TPage, string>>(
      base.queryKey,
      (d) => d && { pages: d.pages.slice(0, 1), pageParams: d.pageParams.slice(0, 1) },
      { updatedAt: loadedAt },
    );
    void query.refetch();
    window.scrollTo({ left: 0, top: 0 });
    const line = statusEl.current;
    if (line) {
      if (!line.hasAttribute("tabindex")) line.tabIndex = -1;
      line.focus({ preventScroll: true });
    }
  };
  const onRefreshList = useEffectEvent(refresh);

  // A check that found a change says so until it's dismissed, wherever the
  // window is, and keeps the rows: the person chose their place, and
  // decides when to give it up. Leaving the list, or refreshing it, takes
  // the notice away.
  const changed = checked?.changed === true;
  const change = changeOf(checked?.was, checked?.total, noun);
  useEffect(() => {
    if (!changed) return;
    return toast.show({
      title: "This list has changed since it loaded.",
      ...(change === undefined ? {} : { description: change }),
      tone: "info",
      persistent: true,
      action: {
        label: "Refresh list",
        onClick: () => {
          onRefreshList();
        },
      },
    });
  }, [changed, change, toast]);

  return {
    items,
    query,
    foot: {
      shown: shownCount,
      total,
      hasMore,
      next,
      loading: waiting || placeholder,
      showMore,
      rows,
      setRows,
      // Once a new rows at a time lands, it says how many are shown.
      announcement: resizing ? (placeholder ? "" : showing(shownCount, total)) : announcement,
      footRef,
    },
    status: { ago, refresh, ref: statusRef },
  };
}
