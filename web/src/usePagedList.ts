import {
  focusManager,
  hashKey,
  useInfiniteQuery,
  useQueryClient,
  type InfiniteData,
  type Query,
  type QueryClient,
  type QueryKey,
  type UseInfiniteQueryOptions,
  type UseInfiniteQueryResult,
} from "@tanstack/react-query";
import { useMatch, useRouterState } from "@tanstack/react-router";
import { useCallback, useEffect, useEffectEvent, useLayoutEffect, useRef, useState } from "react";

import { useToast } from "./components/ui/useToast";
import { EntryMemory, entryKey } from "./entryMemory";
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

/** How long a check's requests may take before they're given up, so the check ends and any queued behind it runs. */
export const pagedListCheckDeadlineMs = 30_000;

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

/** The meta that marks a paged list's query, for the watcher of its rows. */
const pagedListMeta = "lookoutPagedList";

/** What's known of a paged list's rows beyond its query's own state. */
interface RowsState {
  /**
   * When its rows were loaded: when its first page was, not a page added
   * since by Show more or the fetch ahead, nor a row put in place.
   */
  loadedAt: number;
  /** Whether something has marked them out of date since, such as a change made elsewhere. */
  outOfDate: boolean;
  /**
   * Whether the next invalidation is of a change someone else made, which
   * markChangedElsewhere says, as rotation news does: its check may bring
   * back a notice the person dismissed. Any other invalidation is of the
   * person's own action on the page.
   */
  elsewhere?: boolean;
  /** The rows that changes the person made have put in place since the last check, by ID. */
  own: Set<string>;
  /**
   * What the last check found: the server's first page and total then,
   * which the next check compares with, and whether the list had changed
   * from the rows shown by then. A check that finds the first page and the
   * total as the cached first page had them when it started, as on screen
   * with the rows put in place before then (patchPagedLists), clears that.
   */
  checked?: { first: unknown; total: number | undefined; changed: boolean };
  /**
   * The notice that the list has changed, once a check has found it: its
   * wording, as the last check that found a change put it, and whether the
   * person has dismissed it. A check that finds another change since words
   * it afresh and shows it again, unless the person's own action on the
   * page started that check; one that finds the rows as they were loaded
   * takes it away.
   */
  notice?: { change: string | undefined; dismissed: boolean };
}

/** A cached query, as far as its rows' state needs it. */
type Cached = Pick<Query, "state">;

const rowsOf = new WeakMap<Cached, RowsState>();
const watched = new WeakSet<QueryClient>();

function rowsState(query: Cached): RowsState {
  let rows = rowsOf.get(query);
  if (rows === undefined) {
    rows = { loadedAt: query.state.dataUpdatedAt, outOfDate: false, own: new Set() };
    rowsOf.set(query, rows);
  }
  return rows;
}

function rowsLoaded(query: Cached, at: number) {
  rowsOf.set(query, { loadedAt: at, outOfDate: false, own: new Set() });
}

/**
 * Watches a client's paged lists, also while their pages are left: when
 * their rows load (a fetch of the first page, not of a page after it, nor
 * a write such as a row put in place), and when they're marked out of date.
 */
function watchPagedLists(client: QueryClient) {
  if (watched.has(client)) return;
  watched.add(client);
  client.getQueryCache().subscribe((event) => {
    if (event.type !== "updated" || event.query.meta?.[pagedListMeta] !== true) return;
    const { action, query } = event;
    if (action.type === "invalidate") {
      rowsState(query).outOfDate = true;
    } else if (action.type === "error" && query.state.isInvalidated) {
      // A failed fetch marks the query out of date, and TanStack Query then
      // tells of no invalidation until a fetch succeeds: none would refetch
      // or check the list. The rows' own mark says whether they're out of date.
      query.setState({ isInvalidated: false });
    } else if (
      action.type === "success" &&
      action.manual !== true &&
      query.state.fetchMeta?.fetchMore === undefined
    ) {
      rowsLoaded(query, query.state.dataUpdatedAt);
    }
  });
}

/**
 * Says the next invalidation of the cached paged lists under queryKey is
 * of a change someone else made, such as a scheduled rotation that ended,
 * rather than of the person's own action on the page: its check may bring
 * back a notice they dismissed (lists-at-scale.md §4.5). Call it before
 * invalidating them.
 */
export function markChangedElsewhere(queryClient: QueryClient, queryKey: QueryKey) {
  for (const query of queryClient.getQueryCache().findAll({ queryKey })) {
    if (query.meta?.[pagedListMeta] === true) rowsState(query).elsewhere = true;
  }
}

/** How patchPagedLists finds a row in a list's pages, and puts one back. */
export interface PagedRows<TPage, TItem> {
  items: (page: TPage) => TItem[];
  withItems: (page: TPage, items: TItem[]) => TPage;
  id: (item: TItem) => string;
}

/**
 * Puts a row, as the API answered it, in place of the row with its ID in
 * every cached page of the paged lists under queryKey, keeping when they
 * were loaded (lists-at-scale.md §4.5). Only a list that has the row, and
 * whose row differs, is written; it's found by ID, and only that row is
 * compared. With own, it's the person's own change, which a check then
 * counts quietly, rather than saying the list has changed: a change made
 * from a list, such as a claim. A row a page loads isn't: it's only the
 * server's row as it is now. The invalidation that follows a change made
 * from a list refetches one that shows a page and holds at most one
 * more, and checks any other, rather than refetching every page.
 */
export function patchPagedLists<TPage, TItem>(
  queryClient: QueryClient,
  queryKey: QueryKey,
  row: TItem,
  { items, withItems, id }: PagedRows<TPage, TItem>,
  { own }: { own: boolean },
) {
  const rowId = id(row);
  const json = JSON.stringify(row);
  /** The page with row in place of the row with its ID, or the page itself if it has none, or it's the same. */
  const patched = (page: TPage) => {
    const rows = items(page);
    const at = rows.findIndex((r) => id(r) === rowId);
    if (at < 0 || JSON.stringify(rows[at]) === json) return page;
    return withItems(page, rows.with(at, row));
  };
  for (const query of queryClient.getQueryCache().findAll({ queryKey })) {
    const data = query.state.data as Partial<InfiniteData<TPage>> | undefined;
    if (!Array.isArray(data?.pages) || !Array.isArray(data.pageParams)) continue;
    const was = data.pages;
    const pages = was.map(patched);
    const inPages = pages.some((page, i) => page !== was[i]);
    // What the last check found has it too, as the next check compares
    // with that: also where no cached page has it, as when it moved onto
    // the server's first page since the rows loaded.
    const state = rowsState(query);
    const checked = state.checked;
    const checkedFirst = checked === undefined ? undefined : (checked.first as TPage);
    const nextFirst = checkedFirst === undefined ? undefined : patched(checkedFirst);
    if (!inPages && nextFirst === checkedFirst) continue;
    if (inPages) {
      queryClient.setQueryData(
        query.queryKey,
        { pages, pageParams: data.pageParams },
        { updatedAt: query.state.dataUpdatedAt },
      );
    }
    if (checked !== undefined && nextFirst !== checkedFirst) {
      state.checked = { ...checked, first: nextFirst };
    }
    if (own) state.own.add(rowId);
  }
}

/**
 * Whether a first page's rows differ from those before, less the rows the
 * person's own changes put in place (own, by id). Such a row that a change
 * took out of the list, or put in, moves the rest up or down by a row: the
 * rows both have must be as they were, and their lengths may differ by no
 * more than how many of those rows either has.
 */
export function firstPageDiffers<TItem>(
  was: readonly TItem[],
  now: readonly TItem[],
  own: ReadonlySet<string>,
  id: ((item: TItem) => string) | undefined,
): boolean {
  const ids = new Set<string>();
  const others = (rows: readonly TItem[]) =>
    rows
      .filter((item) => {
        const itemId = id?.(item);
        if (itemId === undefined || !own.has(itemId)) return true;
        ids.add(itemId);
        return false;
      })
      .map((item) => JSON.stringify(item));
  const a = others(was);
  const b = others(now);
  const both = Math.min(a.length, b.length);
  return (
    Math.abs(a.length - b.length) > ids.size || a.slice(0, both).some((row, i) => row !== b[i])
  );
}

/**
 * Why a check runs: on coming back to the rows, or for something that may
 * have changed them that the person didn't do (return); on a new visit
 * (visit); or for the person's own action on the page (own), which never
 * brings back a notice they dismissed.
 */
type CheckWhy = "return" | "visit" | "own";

/**
 * One reason for two triggers of a check, the second queued behind the
 * first: the person's own action adds nothing to another reason, and any
 * other two may bring the notice back.
 */
function bothWhy(a: CheckWhy, b: CheckWhy): CheckWhy {
  if (a === b || b === "own") return a;
  if (a === "own") return b;
  return "return";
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
    id: idOf,
  }: {
    /** A page's rows. */
    items: (page: TPage) => TItem[];
    /** How many there are in all, from the first page. Without it, the foot counts what's shown. */
    total?: (page: TPage) => number;
    /** What the hidden status line says once Show more has added some. */
    describe: (added: number, shown: number, total: number | undefined) => string;
    /** What one row is, and several, for the notice that the list has changed. */
    noun?: { one: string; many: string };
    /** A row's ID, so a check knows the rows the person's own changes put in place (patchPagedLists). */
    id?: (item: TItem) => string;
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
  const known = cached === undefined ? undefined : rowsOf.get(cached);
  const loadedAt =
    placeholder || query.data === undefined ? 0 : (known?.loadedAt ?? query.dataUpdatedAt);
  const outOfDate = known?.outOfDate === true;
  // A render on an invalidation, which changes nothing the query's result says.
  const [, setMarks] = useState(0);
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
    // At once, for a check that lands before React has drawn it.
    shownNow.current = from + 1;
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

  // The check of rows a minute old or more (lists-at-scale.md §4.5). On
  // coming back to them: the first page, which carries the true total, and
  // the page fetched ahead again, as nobody has seen it, with the rows shown
  // kept as they are. On a new visit, which has no place to keep: the
  // first page only, which replaces the rows, quietly, if they've changed,
  // while only the first page is shown and nothing is being fetched; else
  // it says the list has changed, as on coming back.
  // The check under way, and why the one queued behind it runs, if one is:
  // a trigger while one is under way waits for it, rather than aborting it,
  // so neither's reason is lost, and it compares with what that one found.
  const checking = useRef<{ controller: AbortController; next?: CheckWhy } | null>(null);
  // The check queued once the one before it has ended, until it starts.
  const [queued, setQueued] = useState<{ key: string; why: CheckWhy }>();
  // The queued check started last, so it starts once: not again on a render
  // after, nor when its key comes back.
  const startedQueued = useRef<object | undefined>(undefined);
  /**
   * Stops the check under way, and drops the one waiting behind it and the
   * one queued to start, as Refresh, a refetch and a new key do.
   */
  const stopChecks = () => {
    checking.current?.controller.abort();
    checking.current = null;
    setQueued(undefined);
  };
  useEffect(
    () => () => {
      checking.current?.controller.abort();
      checking.current = null;
      setQueued(undefined);
    },
    [key],
  );
  // How many pages are shown now, for a check that lands later.
  const shownNow = useRef(shown);
  useEffect(() => {
    shownNow.current = shown;
  });
  const differs = (was: TPage, now: TPage, own: ReadonlySet<string>) =>
    firstPageDiffers(itemsOf(was), itemsOf(now), own, idOf);
  /** A check, for why (CheckWhy), or queued behind the one under way. */
  const startCheck = useEffectEvent((asked: CheckWhy = "return") => {
    const listQuery = queryClient.getQueryCache().find({ queryKey: base.queryKey, exact: true });
    // Each check uses up the mark that something else changed the list
    // (markChangedElsewhere): then the person's own action is someone
    // else's too, and may bring a notice back.
    let why = asked;
    if (listQuery !== undefined && rowsState(listQuery).elsewhere === true) {
      rowsState(listQuery).elsewhere = false;
      if (why === "own") why = "return";
    }
    const running = checking.current;
    if (running !== null) {
      running.next = running.next === undefined ? why : bothWhy(running.next, why);
      return;
    }
    const visit = why === "visit";
    const queryFn = base.queryFn;
    const data = queryClient.getQueryData<InfiniteData<TPage, string>>(base.queryKey);
    const first = data?.pages[0];
    if (
      placeholder ||
      typeof queryFn !== "function" ||
      data === undefined ||
      first === undefined ||
      listQuery === undefined
    ) {
      return;
    }
    const controller = new AbortController();
    const run: { controller: AbortController; next?: CheckWhy } = { controller };
    checking.current = run;
    const at = key;
    const rows = rowsState(listQuery);
    const loadedWhen = rows.loadedAt;
    // The person's own changes this check answers: not those made while it's out.
    const ownAtStart = new Set(rows.own);
    // No longer marked out of date in the query as it starts, keeping when
    // the rows loaded: TanStack Query tells of an invalidation only of a
    // query that isn't already, so one made while this is out still queues
    // a check behind it.
    // Only the mark: not the rows, nor a failed Show more's error.
    if (listQuery.state.isInvalidated) listQuery.setState({ isInvalidated: false });
    const updatedWhen = listQuery.state.dataUpdatedAt;
    // A check that never answers is given up, as if it had failed, so any
    // queued behind it still runs.
    const deadline = setTimeout(() => {
      void queryClient.cancelQueries({ queryKey: [...base.queryKey, "check"] });
    }, pagedListCheckDeadlineMs);
    // Each page on its own, by the list's queryFn, beside the list's own
    // query rather than in it, which would refetch every page it holds. A
    // failed check changes nothing, so it isn't tried again.
    const fetchPage = async (pageParam: string, part: string): Promise<TPage | undefined> => {
      const queryKey = [...base.queryKey, "check", part];
      controller.signal.addEventListener("abort", () => {
        void queryClient.cancelQueries({ queryKey, exact: true });
      });
      const page = await queryClient.infiniteQuery({
        queryKey,
        queryFn: (context) => queryFn({ ...context, queryKey: base.queryKey }),
        initialPageParam: pageParam,
        getNextPageParam: () => undefined,
        gcTime: 0,
        retry: false,
      });
      return page.pages[0];
    };
    // The page fetched ahead, if there's one: the first not shown.
    const ahead = !visit && data.pages.length > shown ? shown : undefined;
    const aheadParam = ahead === undefined ? undefined : data.pageParams[ahead];
    const work = (async () => {
      const [fresh, next] = await Promise.allSettled([
        fetchPage(data.pageParams[0] ?? "", "first"),
        aheadParam === undefined ? Promise.resolve(undefined) : fetchPage(aheadParam, "ahead"),
      ]);
      if (controller.signal.aborted) return;
      // Put back only while nobody has seen it, and nothing follows it, so
      // no row is shown twice or not at all.
      if (next.status === "fulfilled" && next.value !== undefined && ahead !== undefined) {
        const page = next.value;
        queryClient.setQueryData<InfiniteData<TPage, string>>(
          base.queryKey,
          (d) =>
            d !== undefined &&
            listQuery.state.dataUpdatedAt === updatedWhen &&
            shownNow.current <= ahead &&
            d.pages.length === ahead + 1 &&
            d.pageParams[ahead] === aheadParam
              ? { ...d, pages: d.pages.with(ahead, page) }
              : d,
          { updatedAt: updatedWhen },
        );
      }
      if (fresh.status === "rejected" || fresh.value === undefined) return;
      // Rows loaded again meanwhile, as by a refetch, aren't the ones it checked.
      if (rowsState(listQuery).loadedAt !== loadedWhen) return;
      // Checked, the list is no longer marked out of date in the query
      // (TanStack Query tells of an invalidation only of a query that isn't
      // already), so the next change made from it is answered too. Its rows
      // are still as old as they were, and the status line says so.
      if (listQuery.state.isInvalidated) listQuery.setState({ isInvalidated: false });
      const page = fresh.value;
      const was = totalOf?.(first);
      const now = totalOf?.(page);
      // The first page and total are as the rows on screen have them: the
      // list matches what's shown, so there's nothing to say, even of a
      // change found before. It answers the mark that they were out of date
      // and the person's own changes, and is what the next check compares with.
      if (was === now && !differs(first, page, new Set())) {
        rows.checked = { first: page, total: now, changed: false };
        rows.notice = undefined;
        // Those made while it was out are for the check behind it.
        rows.own = new Set([...rows.own].filter((id) => !ownAtStart.has(id)));
        rows.outOfDate = false;
        setCheck({ key: at, loadedAt: loadedWhen, total: now, changed: false });
        setMarks((n) => n + 1);
        return;
      }
      // Another first page, on a new visit, replaces every cached page with
      // it, quietly, while only the first page is shown and nothing is being
      // fetched, as a fetch under way would write the old first page back
      // with its own. Otherwise those rows are the person's, or about to be,
      // and it says the list has changed, as on coming back. Rows loaded
      // since the check was asked were ruled out above.
      // Nor over a change the person made while it was out, which its first
      // page may not have yet.
      if (
        visit &&
        shownNow.current <= 1 &&
        listQuery.state.fetchStatus === "idle" &&
        [...rows.own].every((id) => ownAtStart.has(id))
      ) {
        queryClient.setQueryData<InfiniteData<TPage, string>>(
          base.queryKey,
          (d) => d && { pages: [page], pageParams: d.pageParams.slice(0, 1) },
        );
        rowsLoaded(listQuery, Date.now());
        setCheck(undefined);
        return;
      }
      // Compared with what the last check found, if there was one, else with
      // the rows loaded. The person's own changes since count quietly, as
      // far as they go: a total that moved by no more than they could have
      // moved it, and rows moved by no more than those they put in or took
      // out. Only another says the list has changed, and once it has, it
      // has, until a check finds the list as the rows on screen have it, or
      // the rows are loaded again.
      const before = rows.checked;
      const own = rows.own;
      const baseline = (before?.first as TPage | undefined) ?? first;
      const baseTotal = before === undefined ? was : before.total;
      const quietTotal =
        baseTotal === now ||
        (baseTotal !== undefined && now !== undefined && Math.abs(now - baseTotal) <= own.size);
      // Found now, by this check, as against found by an earlier one.
      const found = !quietTotal || differs(baseline, page, own);
      const changed = before?.changed === true || found;
      // The next check compares with this one, and the person's changes,
      // and the mark that the rows were out of date, are answered.
      rows.checked = { first: page, total: now, changed };
      rows.own = new Set([...rows.own].filter((id) => !ownAtStart.has(id)));
      rows.outOfDate = false;
      // Worded by the check that found a change, and shown again only for a
      // change found since: one that only answers the person's own changes
      // neither rewords it nor brings it back once dismissed, and nor does
      // one their own action on the page started, whatever it finds.
      const dismissed = rows.notice?.dismissed === true;
      if (found && !(why === "own" && dismissed)) {
        rows.notice = { change: changeOf(was, now, noun), dismissed: false };
      }
      setCheck({ key: at, loadedAt: loadedWhen, total: now, changed });
    })();
    // Then the one queued, if this one wasn't stopped: it always ends, as
    // its requests aren't tried again, and are given up at the deadline.
    void work.finally(() => {
      clearTimeout(deadline);
      if (checking.current !== run) return;
      checking.current = null;
      if (run.next !== undefined && !controller.signal.aborted) {
        setQueued({ key: at, why: run.next });
      }
    });
  });
  // The queued check, started once the one before it has ended, while the
  // list is still the one it was queued for.
  useEffect(() => {
    if (queued?.key !== key || startedQueued.current === queued) return;
    startedQueued.current = queued;
    startCheck(queued.why);
  }, [queued, key]);
  /** Whether the rows are a minute old or more, or something has marked them out of date. */
  const isOld = () => {
    const listQuery = queryClient.getQueryCache().find({ queryKey: base.queryKey, exact: true });
    if (listQuery?.state.data === undefined) return false;
    const rows = rowsState(listQuery);
    return rows.outOfDate || Date.now() - rows.loadedAt >= pagedListFreshMs;
  };
  const checkIfOld = useEffectEvent(() => {
    if (isOld()) startCheck();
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
      if (isOld()) startCheck();
    } else if (!now.kept && loadedAt < now.at) {
      startCheck("visit");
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
  // When something marks it out of date, such as a change made from it.
  // Showing one page, and holding no more than a page ahead, it's
  // refetched, as any query is: two requests at most. Showing more, or
  // holding more, as for another entry that showed more of it, it's
  // checked, and a change made from it has been put in place in its rows
  // (patchPagedLists).
  const onInvalidated = useEffectEvent(() => {
    setMarks((n) => n + 1);
    if (placeholder) return;
    if (shown <= 1 && loaded <= 2) {
      // A check still out would land over what the refetch brings, which
      // loads the rows again, the mark that something else changed them too.
      stopChecks();
      void query.refetch();
    } else {
      // The person's own, unless the caller said someone else's (startCheck).
      startCheck("own");
    }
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

  const statusEl = useRef<HTMLElement | null>(null);
  const statusRef = useCallback((el: HTMLElement | null) => {
    statusEl.current = el;
  }, []);
  /** Starts the list again at its first page, at the top, with focus on the status line. */
  const refresh = () => {
    stopChecks();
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
