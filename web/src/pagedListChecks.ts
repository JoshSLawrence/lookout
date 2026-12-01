import type {
  InfiniteData,
  Query,
  QueryClient,
  QueryFunctionContext,
  QueryKey,
} from "@tanstack/react-query";

/**
 * How a paged list's cached rows are checked against the server, outside
 * React (lists-at-scale.md §4.5): what's known of the rows beyond their
 * query's state (RowsState), one check runner per query, which holds the
 * check in flight, the one queued behind it and the marks that decide why
 * it runs, and onCheck, the one table of what a check's answer means.
 * usePagedList draws the rows and gives each runner a host for the list
 * it shows.
 */

/** How long a check's requests may take before they're given up, so the check ends and any queued behind it runs. */
export const pagedListCheckDeadlineMs = 30_000;

/** The meta that marks a paged list's query, for the watcher of its rows. */
export const pagedListMeta = "lookoutPagedList";

/** What's known of a paged list's rows beyond its query's own state. */
export interface RowsState {
  /**
   * When its rows were loaded: when its first page was, not a page added
   * since by Show more or the fetch ahead, nor a row put in place.
   */
  loadedAt: number;
  /** Whether something has marked them out of date since, such as a change made elsewhere. */
  outOfDate: boolean;
  /** The rows that changes the person made have put in place since the last check, by ID. */
  own: ReadonlySet<string>;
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

/** What's known of a cached paged list's rows, if anything is yet. */
export function knownRows(query: Cached): RowsState | undefined {
  return rowsOf.get(query);
}

/** What's known of a cached paged list's rows, from its query's state until something is. */
export function rowsState(query: Cached): RowsState {
  let rows = rowsOf.get(query);
  if (rows === undefined) {
    rows = { loadedAt: query.state.dataUpdatedAt, outOfDate: false, own: new Set() };
    rowsOf.set(query, rows);
  }
  return rows;
}

function setRows(query: Cached, rows: RowsState) {
  rowsOf.set(query, rows);
}

/** Rows loaded afresh at at: nothing about them is out of date, checked or the person's yet. */
function loadedRows(at: number): RowsState {
  return { loadedAt: at, outOfDate: false, own: new Set() };
}

/**
 * Why a check runs: on coming back to the rows, or for something that may
 * have changed them that the person didn't do (return); on a new visit
 * (visit); or for the person's own action on the page (own), which never
 * brings back a notice they dismissed.
 */
export type CheckWhy = "return" | "visit" | "own";

/**
 * One reason for two triggers of a check, the second queued behind the
 * first: the person's own action adds nothing to another reason, and any
 * other two may bring the notice back.
 */
export function bothWhy(a: CheckWhy, b: CheckWhy): CheckWhy {
  if (a === b || b === "own") return a;
  if (a === "own") return b;
  return "return";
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

/** What the notice that a list has changed adds to its title, from the totals. */
export function changeOf(
  was: number | undefined,
  now: number | undefined,
  noun: { one: string; many: string } | undefined,
): string | undefined {
  if (was === undefined || now === undefined || was === now || noun === undefined) return undefined;
  const by = Math.abs(now - was);
  return `It has ${by.toLocaleString()} ${now > was ? "more" : "fewer"} ${by === 1 ? noun.one : noun.many} now.`;
}

/** How a check reads a list's pages. */
export interface CheckRules<TPage, TItem> {
  /** A page's rows. */
  items: (page: TPage) => TItem[];
  /** How many there are in all, from the first page. */
  total?: (page: TPage) => number;
  /** A row's ID, for the rows the person's own changes put in place. */
  id?: (item: TItem) => string;
  /** What one row is, and several, for the notice's wording. */
  noun?: { one: string; many: string };
}

/** What a check started from. */
export interface CheckStart<TPage> {
  /** The cached first page, as it was. */
  first: TPage;
  /** When the rows had loaded. */
  loadedAt: number;
  /** The person's own changes then: by row, and how many there had been. */
  ownIds: ReadonlySet<string>;
  ownCount: number;
}

/** What a check's answer finds, and the list as it is when it lands. */
export interface CheckAnswer<TPage> {
  /** The server's first page now. */
  page: TPage;
  /** When the rows have loaded now: a refetch since moves it. */
  loadedAt: number;
  /** How many of the person's own changes there have been now. */
  ownCount: number;
  /** How many pages are shown now. */
  shown: number;
  /** Whether the list's own query is fetching now. */
  fetching: boolean;
  /** When it lands. */
  at: number;
}

/** What to show for a check's answer. */
export type CheckOutcome<TPage> =
  /** The rows were loaded again since it was asked: it's not of these. */
  | { kind: "stale" }
  /** The list is as the rows on screen have it: nothing to say. */
  | { kind: "matched"; total: number | undefined }
  /** A new visit's other first page, which replaces the cached pages, quietly. */
  | { kind: "replace"; page: TPage }
  /** Compared with what the last check found: changed, or not, from the rows shown. */
  | { kind: "checked"; total: number | undefined; changed: boolean };

/**
 * What a check's answer means, and the rows' state after it, as one table
 * (lists-at-scale.md §4.5, As built):
 *
 * 1. Rows loaded again since it was asked: nothing (stale).
 * 2. The first page and total as the rows on screen had them when it
 *    started: nothing to say, even of a change found before (matched).
 * 3. A new visit, showing only its first page, with nothing being fetched
 *    and no change of the person's own since it started: the other first
 *    page replaces the cached pages, quietly (replace).
 * 4. Else, compared with what the last check found: the person's own
 *    changes count quietly, as far as they could have moved the list; any
 *    other change says the list has changed, and words the notice afresh,
 *    unless the person's own action started the check and they dismissed
 *    it (checked).
 *
 * The person's own changes made while it was out are kept for the check
 * behind it. Every outcome but stale is a result: it uses up the marks
 * that someone else changed the list, which the runner counts.
 */
export function onCheck<TPage, TItem>(
  rows: RowsState,
  why: CheckWhy,
  start: CheckStart<TPage>,
  answer: CheckAnswer<TPage>,
  rules: CheckRules<TPage, TItem>,
): { rows: RowsState; outcome: CheckOutcome<TPage> } {
  if (answer.loadedAt !== start.loadedAt) return { rows, outcome: { kind: "stale" } };
  const { items, total, id, noun } = rules;
  const differs = (a: TPage, b: TPage, own: ReadonlySet<string>) =>
    firstPageDiffers(items(a), items(b), own, id);
  const was = total?.(start.first);
  const now = total?.(answer.page);
  const ownSince = new Set([...rows.own].filter((rowId) => !start.ownIds.has(rowId)));
  if (was === now && !differs(start.first, answer.page, new Set())) {
    // Without the notice: there's nothing left to say.
    return {
      rows: {
        loadedAt: rows.loadedAt,
        outOfDate: false,
        own: ownSince,
        checked: { first: answer.page, total: now, changed: false },
      },
      outcome: { kind: "matched", total: now },
    };
  }
  if (
    why === "visit" &&
    answer.shown <= 1 &&
    !answer.fetching &&
    answer.ownCount === start.ownCount
  ) {
    return { rows: loadedRows(answer.at), outcome: { kind: "replace", page: answer.page } };
  }
  const before = rows.checked;
  const own = rows.own;
  const baseline = (before?.first as TPage | undefined) ?? start.first;
  const baseTotal = before === undefined ? was : before.total;
  const quietTotal =
    baseTotal === now ||
    (baseTotal !== undefined && now !== undefined && Math.abs(now - baseTotal) <= own.size);
  // Found now, by this check, as against found by an earlier one.
  const found = !quietTotal || differs(baseline, answer.page, own);
  const changed = before?.changed === true || found;
  const dismissed = rows.notice?.dismissed === true;
  const notice =
    found && !(why === "own" && dismissed)
      ? { change: changeOf(was, now, noun), dismissed: false }
      : rows.notice;
  return {
    rows: {
      ...rows,
      checked: { first: answer.page, total: now, changed },
      own: ownSince,
      outOfDate: false,
      ...(notice === undefined ? {} : { notice }),
    },
    outcome: { kind: "checked", total: now, changed },
  };
}

/** What a list on screen gives its query's runner, while it's mounted. */
export interface CheckHost<TPage, TItem> {
  /** What a check starts from now, or undefined when it can't check, as while a new rows at a time loads. */
  start: () =>
    { first: TPage; pageParams: readonly string[]; pages: number; shown: number } | undefined;
  /** The list's queryFn, for one page, given TanStack Query's context for it. */
  fetchPage: (context: QueryFunctionContext<QueryKey, string>) => Promise<TPage>;
  /** How many pages are shown now. */
  shown: () => number;
  /** How the check reads the list's pages, as the list does now. */
  rules: () => CheckRules<TPage, TItem>;
  /** What to show for an answer. */
  show: (outcome: CheckOutcome<TPage>, start: { loadedAt: number }) => void;
  /** Something marked the list out of date: refetch it, or ask for a check. */
  invalidated: () => void;
}

/** A query's check runner: the check in flight, the one queued, and what decides why they run. */
interface Runner {
  client: QueryClient;
  queryKey: QueryKey;
  /** The list on screen that runs its checks, while one is. */
  host?: CheckHost<unknown, unknown>;
  /** The check in flight, and why the one queued behind it runs, if one is. */
  running?: { controller: AbortController; deadline: ReturnType<typeof setTimeout> };
  queued?: CheckWhy;
  /** How many times someone else changed the list (markChangedElsewhere), and how many of those a check has answered. */
  marks: number;
  answered: number;
  /** How many of the person's own changes have been put in place (patchPagedLists). */
  ownCount: number;
}

/**
 * How many checks have started, of every list: each check's queries are
 * numbered by it, so no two checks' keys are alike, also of two lists
 * whose keys overlap, as an audit log's and the same log filtered.
 */
let checkSerial = 0;

const runners = new WeakMap<object, Runner>();

/** A query's runner, made for client as it's first asked for. */
function runnerOf(client: QueryClient, query: Pick<Query, "queryKey">): Runner {
  let runner = runners.get(query);
  if (runner === undefined) {
    runner = { client, queryKey: query.queryKey, marks: 0, answered: 0, ownCount: 0 };
    runners.set(query, runner);
  }
  return runner;
}

/**
 * Gives a query's runner the list on screen that runs its checks, until
 * the function it answers is called: on unmounting or a new key, which
 * stops the check in flight and drops the one queued.
 */
export function attachCheckHost<TPage, TItem>(
  client: QueryClient,
  query: Query,
  host: CheckHost<TPage, TItem>,
): () => void {
  watchPagedLists(client);
  const runner = runnerOf(client, query);
  runner.host = host as unknown as CheckHost<unknown, unknown>;
  return () => {
    if (runner.host !== host) return;
    stopRunner(runner);
    runner.host = undefined;
  };
}

/**
 * Asks for a check of a list: now, or once the one in flight has ended,
 * with the reasons of all that queued. Someone else's change, marked since
 * a check last answered, makes the person's own action someone else's too.
 */
export function requestCheck(client: QueryClient, query: Query, why: CheckWhy) {
  const runner = runnerOf(client, query);
  if (runner.running !== undefined) {
    runner.queued = runner.queued === undefined ? why : bothWhy(runner.queued, why);
    return;
  }
  startCheck(query, runner, why);
}

/** Stops a list's check in flight and drops the one queued, as Refresh and a refetch do. */
export function stopChecks(client: QueryClient, query: Query) {
  stopRunner(runnerOf(client, query));
}

function stopRunner(runner: Runner) {
  if (runner.running !== undefined) {
    runner.running.controller.abort();
    clearTimeout(runner.running.deadline);
  }
  runner.running = undefined;
  runner.queued = undefined;
}

function startCheck(query: Query, runner: Runner, asked: CheckWhy) {
  const host = runner.host;
  const from = host?.start();
  if (host === undefined || from === undefined || query.state.data === undefined) return;
  const marksSeen = runner.marks;
  const why: CheckWhy = asked === "own" && marksSeen > runner.answered ? "return" : asked;
  const rows = rowsState(query);
  const start: CheckStart<unknown> = {
    first: from.first,
    loadedAt: rows.loadedAt,
    ownIds: new Set(rows.own),
    ownCount: runner.ownCount,
  };
  // No longer marked out of date in the query as it starts, keeping the
  // rows and any failed Show more's error: TanStack Query tells of an
  // invalidation only of a query that isn't already, so one made while
  // this is out still queues a check behind it.
  if (query.state.isInvalidated) query.setState({ isInvalidated: false });
  const updatedWhen = query.state.dataUpdatedAt;
  const controller = new AbortController();
  // Its own queries, numbered across every list, never another check's:
  // TanStack Query keeps a finished query a moment, and asked for again
  // with the same key it would fetch the old page, not this check's. Each
  // is cancelled and removed by its exact key, as a key's object parts
  // match partly, so a list's key would otherwise reach a filtered one's.
  checkSerial += 1;
  const checkKey = [...runner.queryKey, "check", checkSerial];
  const partKeys = (["first", "ahead"] as const).map((part) => [...checkKey, part]);
  const eachPart = (act: (queryKey: QueryKey) => void) => {
    for (const queryKey of partKeys) act(queryKey);
  };
  // A check that never answers is given up, as if it had failed, so the
  // one queued behind it still runs.
  const deadline = setTimeout(() => {
    eachPart((queryKey) => {
      void runner.client.cancelQueries({ queryKey, exact: true });
    });
  }, pagedListCheckDeadlineMs);
  const running = { controller, deadline };
  runner.running = running;
  // Each page on its own, beside the list's own query rather than in it,
  // which would refetch every page it holds. A failed check changes
  // nothing, so it isn't tried again.
  const fetchPage = async (pageParam: string, part: string) => {
    const queryKey = [...checkKey, part];
    controller.signal.addEventListener("abort", () => {
      void runner.client.cancelQueries({ queryKey, exact: true });
    });
    const page = await runner.client.infiniteQuery({
      queryKey,
      queryFn: (context) => host.fetchPage(context),
      initialPageParam: pageParam,
      getNextPageParam: () => undefined,
      gcTime: 0,
      retry: false,
    });
    return page.pages[0];
  };
  // The page fetched ahead, if there's one: the first not shown, which a
  // new visit's check leaves.
  const ahead = why !== "visit" && from.pages > from.shown ? from.shown : undefined;
  const aheadParam = ahead === undefined ? undefined : from.pageParams[ahead];
  const work = (async () => {
    const [fresh, next] = await Promise.allSettled([
      fetchPage(from.pageParams[0] ?? "", "first"),
      aheadParam === undefined ? Promise.resolve(undefined) : fetchPage(aheadParam, "ahead"),
    ]);
    if (controller.signal.aborted) return;
    // Put back only while nobody has seen it, nothing follows it, and no
    // rows were loaded since, so no row is shown twice or not at all.
    if (next.status === "fulfilled" && next.value !== undefined && ahead !== undefined) {
      const page = next.value;
      runner.client.setQueryData<InfiniteData<unknown, string>>(
        runner.queryKey,
        (d) =>
          d !== undefined &&
          query.state.dataUpdatedAt === updatedWhen &&
          host.shown() <= ahead &&
          d.pages.length === ahead + 1 &&
          d.pageParams[ahead] === aheadParam
            ? { ...d, pages: d.pages.with(ahead, page) }
            : d,
        { updatedAt: updatedWhen },
      );
    }
    // A check that fails, or is given up, changes nothing, and answers no mark.
    if (fresh.status === "rejected" || fresh.value === undefined) return;
    if (query.state.isInvalidated) query.setState({ isInvalidated: false });
    const { rows: after, outcome } = onCheck(
      rowsState(query),
      why,
      start,
      {
        page: fresh.value,
        loadedAt: rowsState(query).loadedAt,
        ownCount: runner.ownCount,
        shown: host.shown(),
        fetching: query.state.fetchStatus !== "idle",
        at: Date.now(),
      },
      host.rules(),
    );
    if (outcome.kind === "stale") return;
    // A result: it answers the marks of someone else's change it saw.
    runner.answered = Math.max(runner.answered, marksSeen);
    if (outcome.kind === "replace") {
      runner.client.setQueryData<InfiniteData<unknown, string>>(
        runner.queryKey,
        (d) => d && { pages: [outcome.page], pageParams: d.pageParams.slice(0, 1) },
      );
    }
    setRows(query, after);
    host.show(outcome, { loadedAt: start.loadedAt });
  })();
  // Then the one queued, if this one wasn't stopped: it always ends, as
  // its requests aren't tried again, and are given up at the deadline.
  void work.finally(() => {
    clearTimeout(deadline);
    eachPart((queryKey) => {
      runner.client.removeQueries({ queryKey, exact: true });
    });
    if (runner.running !== running) return;
    runner.running = undefined;
    const queued = runner.queued;
    runner.queued = undefined;
    if (queued !== undefined) startCheck(query, runner, queued);
  });
}

const watched = new WeakSet<QueryClient>();

/**
 * Watches a client's paged lists, also while their pages are left: when
 * their rows load (a fetch of the first page, not of a page after it, nor
 * a write such as a row put in place), when they're marked out of date,
 * which the list on screen answers, and when a fetch fails.
 */
export function watchPagedLists(client: QueryClient) {
  if (watched.has(client)) return;
  watched.add(client);
  client.getQueryCache().subscribe((event) => {
    if (event.type !== "updated" || event.query.meta?.[pagedListMeta] !== true) return;
    const { action, query } = event;
    if (action.type === "invalidate") {
      rowsState(query).outOfDate = true;
      runnerOf(client, query).host?.invalidated();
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
      // Loaded afresh. Marks of someone else's change wait for the next
      // check that answers: with the notice gone with the old rows, only
      // one can have been dismissed since.
      setRows(query, loadedRows(query.state.dataUpdatedAt));
    }
  });
}

/**
 * Says the next invalidation of the cached paged lists under queryKey is
 * of a change someone else made, such as a scheduled rotation that ended,
 * rather than of the person's own action on the page: the next check that
 * answers may bring back a notice they dismissed (lists-at-scale.md §4.5).
 * Call it before invalidating them.
 */
export function markChangedElsewhere(queryClient: QueryClient, queryKey: QueryKey) {
  for (const query of queryClient.getQueryCache().findAll({ queryKey })) {
    if (query.meta?.[pagedListMeta] === true) runnerOf(queryClient, query).marks += 1;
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
    const next: RowsState = rowsState(query);
    setRows(query, {
      ...next,
      ...(checked !== undefined && nextFirst !== checkedFirst
        ? { checked: { ...checked, first: nextFirst } }
        : {}),
      ...(own ? { own: new Set([...next.own, rowId]) } : {}),
    });
    // Each of the person's changes counts, also another to a row already theirs.
    if (own) runnerOf(queryClient, query).ownCount += 1;
  }
}

/**
 * Takes the row with rowId out of every cached page of the paged lists
 * under queryKey, keeping when they were loaded: after the person removed
 * it from a list, such as a member from the Organization, so it goes at
 * once, though more than one page is shown (lists-at-scale.md §4.5). It's
 * the person's own change, which a check then counts quietly: what the
 * last check found keeps the row, or, before any check, the first page as
 * it was, so the server's first page, which no longer has it, is that one
 * less the row, and the rows after moved up by one. The invalidation that
 * follows refetches a list that shows a page and holds at most one more,
 * and checks any other.
 */
export function removeFromPagedLists<TPage, TItem>(
  queryClient: QueryClient,
  queryKey: QueryKey,
  rowId: string,
  {
    items,
    withItems,
    id,
    total,
  }: PagedRows<TPage, TItem> & {
    /** How many rows there are in all, from the first page. */
    total: (page: TPage) => number;
  },
) {
  /** The page without the row, or the page itself if it hasn't it. */
  const without = (page: TPage) => {
    const rows = items(page);
    return rows.some((r) => id(r) === rowId)
      ? withItems(
          page,
          rows.filter((r) => id(r) !== rowId),
        )
      : page;
  };
  for (const query of queryClient.getQueryCache().findAll({ queryKey })) {
    const data = query.state.data as Partial<InfiniteData<TPage>> | undefined;
    if (!Array.isArray(data?.pages) || !Array.isArray(data.pageParams)) continue;
    const was = data.pages;
    const pages = was.map(without);
    const first = was[0];
    if (first === undefined || pages.every((page, i) => page === was[i])) continue;
    const state = rowsState(query);
    queryClient.setQueryData(
      query.queryKey,
      { pages, pageParams: data.pageParams },
      { updatedAt: query.state.dataUpdatedAt },
    );
    const next = rowsState(query);
    setRows(query, {
      ...next,
      // What a check compares the server's first page with: with the row,
      // so the row it no longer has is the person's own change.
      checked: state.checked ?? { first, total: total(first), changed: false },
      own: new Set([...next.own, rowId]),
    });
    runnerOf(queryClient, query).ownCount += 1;
  }
}
