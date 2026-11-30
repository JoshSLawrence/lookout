import {
  hashKey,
  useInfiniteQuery,
  type InfiniteData,
  type QueryKey,
  type UseInfiniteQueryOptions,
  type UseInfiniteQueryResult,
} from "@tanstack/react-query";
import { useMatch, useRouterState } from "@tanstack/react-router";
import { useCallback, useEffect, useRef, useState } from "react";

import { EntryMemory, entryKey } from "./entryMemory";
import { useRowsAtATime, type RowsAtATime, type RowsTable } from "./useRowsAtATime";

/**
 * A list that shows a page at a time, and holds one more than it shows
 * (lists-at-scale.md §4.4): the next page is fetched once the foot comes
 * within a screen of the window, or takes focus, so Show more reveals it
 * at once, and then fetches the page after. A page is the table's rows at
 * a time (useRowsAtATime). A change of the query's key, such as a filter,
 * starts again at the first page and drops the page fetched ahead.
 */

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

export interface PagedList<TItem, TPage = unknown> {
  /** The rows shown, or undefined until the first page loads. */
  items: TItem[] | undefined;
  /** The query, whose pages include the one fetched ahead. */
  query: UseInfiniteQueryResult<InfiniteData<TPage>>;
  foot: PagedListFoot;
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

export function usePagedList<TPage, TItem, TKey extends QueryKey>(
  table: RowsTable,
  options: (
    rows: RowsAtATime,
  ) => UseInfiniteQueryOptions<TPage, Error, InfiniteData<TPage>, TKey, string>,
  {
    items: itemsOf,
    total: totalOf,
    describe,
  }: {
    /** A page's rows. */
    items: (page: TPage) => TItem[];
    /** How many there are in all, from the first page. Without it, the foot counts what's shown. */
    total?: (page: TPage) => number;
    /** What the hidden status line says once Show more has added some. */
    describe: (added: number, shown: number, total: number | undefined) => string;
  },
): PagedList<TItem, TPage> {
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
  const restore = () => {
    const kept = shownPages.get(entry)?.get(place);
    return kept?.key !== key ? 1 : Math.max(1, Math.min(kept.pages, loaded));
  };
  // Mounted mid-navigation, the entry isn't settled: the first idle render restores.
  const [state, setState] = useState(() => ({
    key,
    entry: idle ? entry : undefined,
    shown: restore(),
  }));
  let shown = state.shown;
  if (state.key !== key || state.entry !== entry) {
    if (!idle) {
      shown = state.key === key ? state.shown : restore();
    } else {
      shown = state.entry !== entry ? restore() : 1;
      setState({ key, entry, shown });
    }
  }
  const settledIn = state.key === key ? state.entry : undefined;
  useEffect(() => {
    if (settledIn !== undefined && !placeholder && loaded > 0) {
      rememberShown(settledIn, place, { key, pages: shown });
    }
  }, [settledIn, place, key, shown, loaded, placeholder]);

  const items = pages?.slice(0, shown).flatMap(itemsOf);
  const shownCount = items?.length ?? 0;
  const totalIn = (all: readonly TPage[] | undefined) => {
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
  };
}
