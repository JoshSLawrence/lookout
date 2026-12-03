import {
  focusManager,
  hashKey,
  useInfiniteQuery,
  useQueryClient,
  type InfiniteData,
  type QueryFunctionContext,
  type QueryKey,
  type UseInfiniteQueryOptions,
  type UseInfiniteQueryResult,
} from "@tanstack/react-query";
import { useMatch, useRouterState } from "@tanstack/react-router";
import { useCallback, useEffect, useEffectEvent, useLayoutEffect, useRef, useState } from "react";

import { useToast } from "./components/ui/useToast";
import { EntryMemory, entryKey } from "./entryMemory";
import {
  attachCheckHost,
  knownRows,
  pagedListMeta,
  requestCheck,
  rowsState,
  stopChecks,
  watchPagedLists,
  type CheckOutcome,
  type CheckWhy,
} from "./pagedListChecks";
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

export {
  firstPageDiffers,
  markChangedElsewhere,
  pagedListCheckDeadlineMs,
  patchPagedLists,
  removeFromPagedLists,
  type PagedRows,
} from "./pagedListChecks";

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
  /** When the rows were loaded, or undefined until they are. */
  loadedAt: number | undefined;
  /** Whether something has marked them out of date since, when the line says their age whatever it is. */
  outOfDate: boolean;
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
  /** The server's total now. */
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

function showing(shown: number, total: number | undefined): string {
  return total === undefined
    ? `Showing ${shown.toLocaleString()}.`
    : `Showing ${shown.toLocaleString()} of ${total.toLocaleString()}.`;
}

/** What the hidden status line says once Show more has added some rows, named by noun. */
function describeFrom(noun: { one: string; many: string } = { one: "row", many: "rows" }) {
  return (added: number, shown: number, total: number | undefined) =>
    `${added.toLocaleString()} more ${added === 1 ? noun.one : noun.many} shown. Showing ${shown.toLocaleString()} of ${(total ?? shown).toLocaleString()}.`;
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
    id: idOf,
    key: keyOf = idOf,
    part,
  }: {
    /** A page's rows. */
    items: (page: TPage) => TItem[];
    /** How many there are in all, from the first page. Without it, the foot counts what's shown. */
    total?: (page: TPage) => number;
    /**
     * What the hidden status line says once Show more has added some: by
     * default, from noun, "25 more Teams shown. Showing 50 of 60."
     */
    describe?: (added: number, shown: number, total: number | undefined) => string;
    /** What one row is, and several, for the notice that the list has changed. */
    noun?: { one: string; many: string };
    /** A row's ID, so a check knows the rows the person's own changes put in place (patchPagedLists). */
    id?: (item: TItem) => string;
    /**
     * What makes a row the same row on two pages, id by default. A row
     * whose place in the order moves past the cursor between two pages,
     * such as a binding that stops failing, comes again on the next: only
     * its first is shown. Without either, every row is shown.
     */
    key?: (item: TItem) => string;
    /**
     * Which of a page's lists of one kind of table this is, where it has
     * more than one, such as each tab of Requests: each keeps how many rows
     * it showed apart. They share their rows at a time.
     */
    part?: string;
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
    meta: { ...base.meta, [pagedListMeta]: true },
    placeholderData: (previous) => (resizing ? previous : undefined),
  });
  // Before the hook's own subscriptions, so it knows of an invalidation first.
  useEffect(() => {
    watchPagedLists(queryClient);
  }, [queryClient]);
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
  const place = part === undefined ? `${pathname} ${table}` : `${pathname} ${table} ${part}`;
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
  // The check of the rows, while it's of these: a new key drops it.
  const [check, setCheck] = useState<Check>();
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
      // So a filter turned on and off again doesn't bring back the notice.
      if (state.key !== key) setCheck(undefined);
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
  // Known as it mounts, before the router has rendered the page: asked
  // then, the window isn't put where it was, even for a frame.
  const mountedToTop = useRef(state.top ? entry : undefined);
  useLayoutEffect(() => {
    if (mountedToTop.current !== undefined) openAtTop(mountedToTop.current);
  }, []);

  // When the rows were loaded, which a page added since doesn't change,
  // whether they're marked out of date, and the check of them, while it's
  // of these rows.
  const cached = queryClient.getQueryCache().find({ queryKey: base.queryKey, exact: true });
  const known = cached === undefined ? undefined : knownRows(cached);
  const loadedAt =
    placeholder || query.data === undefined ? 0 : (known?.loadedAt ?? query.dataUpdatedAt);
  const outOfDate = known?.outOfDate === true;
  // A render on an invalidation, which changes nothing the query's result says.
  const [, setMarks] = useState(0);
  const checked = check?.key === key && check.loadedAt === loadedAt ? check : undefined;

  // The rows of pages, each once: a row a later page has again, as its
  // place moved past the cursor between them, is shown where it came first.
  const rowsOf = (some: readonly TPage[]): TItem[] => {
    const all = some.flatMap(itemsOf);
    if (keyOf === undefined) return all;
    const seen = new Set<string>();
    return all.filter((item) => {
      const k = keyOf(item);
      if (seen.has(k)) return false;
      seen.add(k);
      return true;
    });
  };
  const items = pages && rowsOf(pages.slice(0, shown));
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
    pages !== undefined && following !== undefined
      ? rowsOf(pages.slice(0, shown + 1)).length - shownCount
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
    if (all[from] === undefined) return;
    const after = rowsOf(all.slice(0, from + 1)).length;
    const count = after - rowsOf(all.slice(0, from)).length;
    before.current = new Set(rowsAbove(footEl.current));
    // At once, for a check that lands before React has drawn it.
    shownNow.current = from + 1;
    setState((s) => ({ ...s, shown: from + 1 }));
    setResizedTo(undefined);
    setAheadFor(key);
    setAnnouncement((describe ?? describeFrom(noun))(count, after, totalIn(all)));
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

  // The check of rows a minute old or more (lists-at-scale.md §4.5), which
  // the query's runner runs (pagedListChecks.ts), this list its host while
  // it's mounted with this key: on coming back to them, the first page,
  // which carries the true total, and the page fetched ahead again, with
  // the rows shown kept as they are; on a new visit, the first page only.
  // How many pages are shown now, for a check that lands later.
  const shownNow = useRef(shown);
  useEffect(() => {
    shownNow.current = shown;
  });
  /** The list's query in the cache, which its runner is for. */
  const listQuery = () =>
    queryClient.getQueryCache().find({ queryKey: base.queryKey, exact: true });
  /** Asks the runner for a check, for why, now or once the one in flight has ended. */
  const ask = (why: CheckWhy) => {
    const at = listQuery();
    if (at !== undefined) requestCheck(queryClient, at, why);
  };
  // What the host gives the runner: the latest of each, whenever it asks.
  // Each for the key it was attached for: for one commit after a new key,
  // they'd answer for the new one, which the old key's check isn't of.
  const hostStart = useEffectEvent((forKey: string) => {
    if (forKey !== key) return undefined;
    const data = queryClient.getQueryData<InfiniteData<TPage, string>>(base.queryKey);
    const first = data?.pages[0];
    if (placeholder || data === undefined || first === undefined) return undefined;
    return { first, pageParams: data.pageParams, pages: data.pages.length, shown };
  });
  const hostFetch = useEffectEvent(
    (forKey: string, context: QueryFunctionContext<QueryKey, string>) => {
      const queryFn = base.queryFn;
      if (forKey !== key) {
        return Promise.reject(new Error("The list has another key now: its check is given up."));
      }
      if (typeof queryFn !== "function") {
        return Promise.reject(new Error("A paged list's query has no queryFn to check it with."));
      }
      return Promise.resolve(queryFn({ ...context, queryKey: base.queryKey }));
    },
  );
  const hostShow = useEffectEvent(
    (forKey: string, outcome: CheckOutcome<TPage>, from: { loadedAt: number }) => {
      if (forKey !== key) return;
      if (outcome.kind === "replace") {
        setCheck(undefined);
      } else if (outcome.kind !== "stale") {
        const changed = outcome.kind === "checked" && outcome.changed;
        setCheck({ key, loadedAt: from.loadedAt, total: outcome.total, changed });
      }
      setMarks((n) => n + 1);
    },
  );
  // When something marks it out of date, such as a change made from it.
  // Showing one page, and holding no more than a page ahead, it's
  // refetched, as any query is: two requests at most. Showing more, or
  // holding more, as for another entry that showed more of it, it's
  // checked, and a change made from it has been put in place in its rows
  // (patchPagedLists): the person's own, unless the caller said someone
  // else's (markChangedElsewhere).
  const hostInvalidated = useEffectEvent((forKey: string) => {
    if (forKey !== key) return;
    setMarks((n) => n + 1);
    if (placeholder) return;
    const at = listQuery();
    if (at === undefined) return;
    if (shown <= 1 && loaded <= 2) {
      // A check still out would land over what the refetch brings.
      stopChecks(queryClient, at);
      void query.refetch();
    } else {
      requestCheck(queryClient, at, "own");
    }
  });
  // The host for this key, until it unmounts or the key changes, which
  // stops its check in flight and drops the one queued.
  const hostRules = useEffectEvent(() => ({ items: itemsOf, total: totalOf, id: idOf, noun }));
  // The query by its hash, which is the key: a new one if it was removed
  // from the cache while the list is mounted, which the host moves to.
  const cachedQuery = queryClient.getQueryCache().get(key);
  useEffect(() => {
    if (cachedQuery === undefined) return;
    return attachCheckHost(queryClient, cachedQuery, {
      start: () => hostStart(key),
      fetchPage: (context) => hostFetch(key, context),
      shown: () => shownNow.current,
      rules: () => hostRules(),
      show: (outcome, from) => {
        hostShow(key, outcome, from);
      },
      invalidated: () => {
        hostInvalidated(key);
      },
    });
  }, [queryClient, key, cachedQuery]);
  /** Whether the rows are a minute old or more, or something has marked them out of date. */
  const isOld = () => {
    const at = listQuery();
    if (at?.state.data === undefined) return false;
    const rows = rowsState(at);
    return rows.outOfDate || Date.now() - rows.loadedAt >= pagedListFreshMs;
  };
  const checkIfOld = useEffectEvent(() => {
    if (isOld()) ask("return");
  });
  // Once it's settled in its entry with its rows. Coming back to rows it
  // showed there, it keeps them, and checks them if they're old. A new
  // visit, or a filter, has no place to keep: rows that were cached before
  // it are checked with the first page, whatever their age, as a list that
  // isn't paged is refetched on mounting.
  const hasRows = loaded > 0 && !placeholder;
  // When it settled, and whether it was showing these rows already, as a
  // list that stays mounted in a hidden tab is while another tab opens an
  // entry: that isn't a new visit to them.
  const settledAt = useRef<{ key: string; entry: string; at: number; kept: boolean }>(undefined);
  const onSettled = useEffectEvent((at: string) => {
    const before = settledAt.current;
    if (before?.key !== key || before.entry !== at) {
      settledAt.current = { key, entry: at, at: Date.now(), kept: before?.key === key };
    }
    const now = settledAt.current;
    if (!hasRows || now === undefined) return;
    if (state.exact) {
      if (isOld()) ask("return");
    } else if (!now.kept && loadedAt < now.at) {
      ask("visit");
    }
  });
  useEffect(() => {
    if (settledIn !== undefined) onSettled(settledIn);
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

  const statusEl = useRef<HTMLElement | null>(null);
  const statusRef = useCallback((el: HTMLElement | null) => {
    statusEl.current = el;
  }, []);
  /** Starts the list again at its first page, at the top, with focus on the status line. */
  const refresh = () => {
    const at = listQuery();
    if (at !== undefined) stopChecks(queryClient, at);
    setCheck(undefined);
    setWaitingFor(undefined);
    setAheadFor(undefined);
    setState((s) => ({ ...s, shown: 1, top: false, exact: false }));
    queryClient.setQueryData<InfiniteData<TPage, string>>(
      base.queryKey,
      (d) => d && { pages: d.pages.slice(0, 1), pageParams: d.pageParams.slice(0, 1) },
      { updatedAt: query.dataUpdatedAt },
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
  // Its wording is the last check's that found a change (RowsState.notice):
  // a check that only answers the person's own changes neither rewords it
  // nor shows it again once dismissed. The notice is one object until a
  // check words it afresh, so the toast changes only with it.
  const notice = checked?.changed === true ? known?.notice : undefined;
  const noticeShown = notice !== undefined && !notice.dismissed ? notice : undefined;
  useEffect(() => {
    if (noticeShown === undefined) return;
    return toast.show({
      title: "This list has changed since it loaded.",
      ...(noticeShown.change === undefined ? {} : { description: noticeShown.change }),
      tone: "info",
      persistent: true,
      action: {
        label: "Refresh list",
        onClick: () => {
          onRefreshList();
        },
      },
      onDismiss: () => {
        noticeShown.dismissed = true;
      },
    });
  }, [noticeShown, toast]);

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
    status: { loadedAt: loadedAt === 0 ? undefined : loadedAt, outOfDate, refresh, ref: statusRef },
  };
}
