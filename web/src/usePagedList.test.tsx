import {
  QueryClient,
  QueryClientProvider,
  focusManager,
  infiniteQueryOptions,
  useQueryClient,
  type InfiniteData,
} from "@tanstack/react-query";
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterProvider,
  useSearch,
} from "@tanstack/react-router";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, onTestFinished, vi } from "vitest";

import { Cell, ListFoot, ListStatus, Table, ToastProvider } from "./components/ui";
import { EntryMemory, entryKey } from "./entryMemory";
import { RouterRoot } from "./RouterRoot";
import { trackQueryClient } from "./test/queryClients";
import {
  firstPageDiffers,
  markChangedElsewhere,
  pagedListCheckDeadlineMs,
  pagedListGcMs,
  patchPagedLists,
  removeFromPagedLists,
  usePagedList,
  type PagedRows,
} from "./usePagedList";
import { useReplaceSearch } from "./useUrlSearch";
import { resetRowsAtATime, rowsStorageKey, setRowsAtATime } from "./useRowsAtATime";

// A list of 60 items, Item 01 to Item 60, or, filtered by ?f=Fabrikam in
// the URL, Fabrikam 01 to 60, served by a fake API that records what it's
// asked and can hold its answers. Its queries go stale at once, as the
// app's do.

interface Page {
  items: string[];
  total: number;
  nextCursor: string | null;
}

interface Asked {
  filter: string;
  cursor: string;
  limit: number;
}

let asked: Asked[] = [];
let holding = false;
let held: (() => void)[] = [];
/** Whether the next request for a first page fails. */
let failFirstPage = false;
/** A page after the first whose next request fails, by its cursor. */
let failCursor: string | undefined;
/** What /slow's beforeLoad waits on, as an app route's waits on the session. */
let slowGate: Promise<void> = Promise.resolve();
/** What the list's route's beforeLoad waits on. */
let listGate: Promise<void> = Promise.resolve();
/** How many items the list has. */
let listSize = 60;
/** Items the server has changed since, and what each is now. */
let edits = new Map<string, string>();
/** Items, as they are now, that the server has taken out of the list. */
let taken = new Set<string>();
/** Items the server has added at the top of the list since. */
let addedFirst: string[] = [];
/** How many rows the list drew in its first render, each time it was mounted. */
let drawnOnMount: (number | undefined)[] = [];

function items(filter: string) {
  const width = Math.max(2, String(listSize).length);
  return Array.from(
    { length: listSize },
    (_, i) => `${filter} ${String(i + 1).padStart(width, "0")}`,
  );
}

async function fetchPage(filter: string, cursor: string, limit: number): Promise<Page> {
  asked.push({ filter, cursor, limit });
  if (holding) {
    await new Promise<void>((resolve) => {
      held.push(resolve);
    });
  }
  if (failFirstPage && cursor === "") {
    failFirstPage = false;
    throw new Error("The first page didn’t load.");
  }
  if (failCursor !== undefined && cursor === failCursor) {
    failCursor = undefined;
    throw new Error("Older items didn’t load.");
  }
  const all = [...addedFirst, ...items(filter)]
    .map((i) => edits.get(i) ?? i)
    .filter((i) => !taken.has(i));
  const from = cursor === "" ? 0 : Number(cursor);
  const to = Math.min(all.length, from + limit);
  return {
    items: all.slice(from, to),
    total: all.length,
    nextCursor: to < all.length ? String(to) : null,
  };
}

/** Lets every held answer go. */
function release() {
  holding = false;
  const answers = held;
  held = [];
  act(() => {
    answers.forEach((go) => {
      go();
    });
  });
}

/** An IntersectionObserver that a test drives. */
class FakeObserver {
  static all: FakeObserver[] = [];
  readonly root = null;
  readonly rootMargin = "";
  readonly thresholds = [];
  element: Element | undefined;
  gone = false;
  constructor(readonly callback: IntersectionObserverCallback) {
    FakeObserver.all.push(this);
  }
  observe(el: Element) {
    this.element = el;
  }
  unobserve() {}
  disconnect() {
    this.gone = true;
  }
  takeRecords() {
    return [];
  }
}

/** Brings the foot within a screen of the window, or takes it away. */
function footNear(near = true) {
  act(() => {
    for (const o of FakeObserver.all.filter((x) => !x.gone && x.element)) {
      o.callback(
        [{ isIntersecting: near, target: o.element } as IntersectionObserverEntry],
        o as unknown as IntersectionObserver,
      );
    }
  });
}

function List() {
  const search: { f?: unknown } = useSearch({ strict: false });
  const filter = typeof search.f === "string" ? search.f : "Item";
  // A filter changes the entry it's on.
  const replaceSearch = useReplaceSearch();
  const setFilter = (next: string) => {
    void replaceSearch(next === "Item" ? {} : { f: next });
  };
  const list = usePagedList(
    "app-registrations",
    (rows) =>
      infiniteQueryOptions({
        queryKey: ["items", filter, rows],
        queryFn: ({ pageParam }) => fetchPage(filter, pageParam, rows),
        initialPageParam: "",
        getNextPageParam: (last) => last.nextCursor ?? undefined,
      }),
    {
      items: (p) => p.items,
      total: (p) => p.total,
      describe: (added, shown, total) =>
        `${String(added)} more items shown. Showing ${String(shown)} of ${String(total)}.`,
      noun: { one: "item", many: "items" },
      // What a row is before a change renames it.
      id: (i) => i.split(",")[0] ?? i,
    },
  );
  useState(() => {
    drawnOnMount.push(list.items?.length);
  });
  const queryClient = useQueryClient();
  // A change made from the list, as a claim is: the server's answer goes
  // in place in the rows, then the list is marked out of date.
  const change = (item: string, to: string) => {
    changeOnServer(queryClient, item, to);
  };
  return (
    <>
      <ListStatus count={list.foot.total} noun="item" loaded={list.status} />
      <button
        type="button"
        onClick={() => {
          change(`${filter} 30`, `${filter} 30, changed`);
        }}
      >
        Change item 30
      </button>
      <button
        type="button"
        onClick={() => {
          change(`${filter} 10`, `${filter} 10, changed`);
        }}
      >
        Change item 10
      </button>
      <button
        type="button"
        onClick={() => {
          setFilter(filter === "Item" ? "Fabrikam" : "Item");
        }}
      >
        Filter
      </button>
      {list.items && (
        <Table head={["Name"]} label="Items">
          {list.items.map((i) => (
            <tr key={i}>
              <Cell>
                <a href={`#${i}`}>{i}</a>
              </Cell>
            </tr>
          ))}
        </Table>
      )}
      <ListFoot foot={list.foot} />
      {/* As AuditTable says a failed Show more. */}
      {list.query.error && <p role="alert">{list.query.error.message}</p>}
    </>
  );
}

function renderList({ before }: { before?: (queryClient: QueryClient) => void } = {}) {
  // The app's root, which keeps each entry's scroll position.
  const root = createRootRoute({ component: RouterRoot });
  const list = createRoute({
    getParentRoute: () => root,
    path: "/",
    beforeLoad: () => listGate,
    component: List,
    validateSearch: (search: Record<string, unknown>) =>
      typeof search.f === "string" ? { f: search.f } : {},
  });
  const other = createRoute({
    getParentRoute: () => root,
    path: "/other",
    component: () => <p>Elsewhere</p>,
  });
  const slow = createRoute({
    getParentRoute: () => root,
    path: "/slow",
    beforeLoad: () => slowGate,
    component: () => <p>Slow</p>,
  });
  const history = createMemoryHistory({ initialEntries: ["/"] });
  const router = createRouter({ routeTree: root.addChildren([list, other, slow]), history });
  // A replaced entry is the same entry under a new key, as RouterRoot says.
  let current = entryKey(history.location);
  const unsubscribe = history.subscribe(({ location, action }) => {
    const key = entryKey(location);
    if (action.type === "REPLACE") EntryMemory.replaced(current, key);
    current = key;
  });
  onTestFinished(unsubscribe);
  // The app's client keeps the default staleTime, 0.
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  trackQueryClient(queryClient);
  before?.(queryClient);
  render(
    <QueryClientProvider client={queryClient}>
      <ToastProvider>
        <RouterProvider router={router} />
      </ToastProvider>
    </QueryClientProvider>,
  );
  return { history, queryClient, router };
}

/**
 * Puts the list's first pages of 25 in the cache, as if they'd loaded ago
 * ms ago.
 */
function seed(queryClient: QueryClient, pages: number, ago: number) {
  const all = items("Item");
  const data: InfiniteData<Page, string> = { pages: [], pageParams: [] };
  for (let i = 0; i < pages; i++) {
    const from = i * 25;
    const to = Math.min(all.length, from + 25);
    data.pages.push({
      items: all.slice(from, to),
      total: all.length,
      nextCursor: to < all.length ? String(to) : null,
    });
    data.pageParams.push(i === 0 ? "" : String(from));
  }
  queryClient.setQueryData(["items", "Item", 25], data, { updatedAt: Date.now() - ago });
}

/** How patchPagedLists finds an item: by what it was before a change renamed it. */
const itemRows: PagedRows<Page, string> = {
  items: (page) => page.items,
  withItems: (page, items) => ({ ...page, items }),
  id: (item) => item.split(",")[0] ?? item,
};

/**
 * A change to item, which is now to, then the lists marked out of date.
 * The server's answer goes in place in the rows: as the person's own
 * change, as a claim's does, or, with own false, as the row an app
 * registration's own page loads after a change made there. With leaves,
 * it also takes the item out of the list, as a claim does on a list of
 * the unclaimed.
 */
function changeOnServer(
  queryClient: QueryClient,
  item: string,
  to: string,
  { leaves = false, own = true }: { leaves?: boolean; own?: boolean } = {},
) {
  edits.set(item, to);
  if (leaves) taken.add(to);
  patchPagedLists(queryClient, ["items"], to, itemRows, { own });
  void queryClient.invalidateQueries({ queryKey: ["items"] });
}

/** Waits a little, for what would happen next if anything were going to. */
async function settle() {
  await act(() => new Promise((resolve) => setTimeout(resolve, 30)));
}

const rows = () => within(screen.getByRole("table", { name: "Items" })).getAllByRole("link");
/** The foot's visible line, not its hidden status line. */
const shownLine = () => screen.getByText(/^Showing/, { ignore: "script, style, .sr-only" });
const footStatus = () => screen.getAllByRole("status").at(-1);

beforeEach(() => {
  asked = [];
  holding = false;
  held = [];
  failFirstPage = false;
  failCursor = undefined;
  slowGate = Promise.resolve();
  listGate = Promise.resolve();
  listSize = 60;
  edits = new Map();
  taken = new Set();
  addedFirst = [];
  drawnOnMount = [];
  FakeObserver.all = [];
  vi.stubGlobal("IntersectionObserver", FakeObserver);
});

afterEach(() => {
  release();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  localStorage.clear();
  resetRowsAtATime();
});

describe("usePagedList", () => {
  it("shows 25, and fetches ahead only once the foot is near", async () => {
    renderList();
    expect(await screen.findByRole("link", { name: "Item 01" })).toBeInTheDocument();
    expect(rows()).toHaveLength(25);
    expect(shownLine()).toHaveTextContent("Showing 25 of 60");
    expect(screen.getByRole("button", { name: "Show 25 more" })).toBeInTheDocument();
    expect(asked).toEqual([{ filter: "Item", cursor: "", limit: 25 }]);

    footNear();
    await waitFor(() => {
      expect(asked).toHaveLength(2);
    });
    expect(asked[1]).toEqual({ filter: "Item", cursor: "25", limit: 25 });
    // Nothing shows for it.
    expect(rows()).toHaveLength(25);
  });

  it("fetches ahead when the foot takes focus", async () => {
    renderList();
    await screen.findByRole("link", { name: "Item 01" });
    screen.getByRole("combobox", { name: "Rows at a time" }).focus();
    await waitFor(() => {
      expect(asked).toHaveLength(2);
    });
  });

  it("shows the page fetched ahead at once on Show more, and then fetches the one after", async () => {
    renderList();
    await screen.findByRole("link", { name: "Item 01" });
    footNear();
    await waitFor(() => {
      expect(asked).toHaveLength(2);
    });
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "Show 25 more" })).toBeEnabled();
    });
    // The page after is held, so a press that waited on a request would show nothing new.
    holding = true;
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    expect(rows()).toHaveLength(50);
    expect(shownLine()).toHaveTextContent("Showing 50 of 60");
    // Focus is on the first new row's name, and the foot says what was added.
    expect(screen.getByRole("link", { name: "Item 26" })).toHaveFocus();
    expect(footStatus()).toHaveTextContent("25 more items shown. Showing 50 of 60.");
    expect(asked.at(-1)).toEqual({ filter: "Item", cursor: "50", limit: 25 });
    release();
    // The last names how many it adds.
    expect(await screen.findByRole("button", { name: "Show 10 more" })).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Show 10 more" }));
    expect(rows()).toHaveLength(60);
    expect(shownLine()).toHaveTextContent("Showing all 60");
    expect(screen.queryByRole("button", { name: /^Show/ })).toBeNull();
    // Rows at a time stays, with the way back.
    expect(screen.getByRole("combobox", { name: "Rows at a time" })).toBeInTheDocument();
    expect(asked).toHaveLength(3);
  });

  it("shows a row once when its place moves past the cursor between two pages", async () => {
    renderList();
    await screen.findByRole("link", { name: "Item 01" });
    // A row comes in before the cursor, so the page after it starts with
    // the last row already shown: Item 25, again.
    addedFirst = ["Item 00"];
    footNear();
    await waitFor(() => {
      expect(asked).toHaveLength(2);
    });
    expect(await screen.findByRole("button", { name: "Show 24 more" })).toBeEnabled();
    await userEvent.click(screen.getByRole("button", { name: "Show 24 more" }));
    expect(rows()).toHaveLength(49);
    expect(screen.getAllByRole("link", { name: "Item 25" })).toHaveLength(1);
    expect(new Set(rows().map((r) => r.textContent)).size).toBe(49);
    expect(screen.getByRole("link", { name: "Item 26" })).toHaveFocus();
    // The count is still the first page's, until a check finds the new one.
    expect(footStatus()).toHaveTextContent("24 more items shown. Showing 49 of 60.");
  });

  it("waits for a page that wasn't fetched ahead, saying it's loading", async () => {
    renderList();
    await screen.findByRole("link", { name: "Item 01" });
    holding = true;
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    const button = screen.getByRole("button", { name: "Loading…" });
    expect(button).toHaveAttribute("aria-busy", "true");
    // Focus stays on it meanwhile.
    expect(button).toHaveFocus();
    expect(rows()).toHaveLength(25);
    release();
    await waitFor(() => {
      expect(rows()).toHaveLength(50);
    });
    expect(screen.getByRole("link", { name: "Item 26" })).toHaveFocus();
  });

  it("doesn't fetch ahead when the browser asks to save data", async () => {
    Object.defineProperty(navigator, "connection", {
      value: { saveData: true },
      configurable: true,
    });
    onTestFinished(() => {
      Reflect.deleteProperty(navigator, "connection");
    });
    renderList();
    await screen.findByRole("link", { name: "Item 01" });
    footNear();
    await settle();
    expect(asked).toHaveLength(1);

    // Nor after Show more: only the page asked for (R1).
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    await waitFor(() => {
      expect(rows()).toHaveLength(50);
    });
    await settle();
    expect(asked).toEqual([
      { filter: "Item", cursor: "", limit: 25 },
      { filter: "Item", cursor: "25", limit: 25 },
    ]);
  });

  it("starts a new key at its first page, and drops the page fetched ahead", async () => {
    renderList();
    await screen.findByRole("link", { name: "Item 01" });
    footNear();
    await waitFor(() => {
      expect(asked).toHaveLength(2);
    });
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    expect(rows()).toHaveLength(50);

    await userEvent.click(screen.getByRole("button", { name: "Filter" }));
    expect(await screen.findByRole("link", { name: "Fabrikam 01" })).toBeInTheDocument();
    expect(rows()).toHaveLength(25);
    expect(asked.find((a) => a.filter === "Fabrikam")).toEqual({
      filter: "Fabrikam",
      cursor: "",
      limit: 25,
    });
  });

  it("shows on Back as many pages as it showed, not the one fetched ahead", async () => {
    const { history } = renderList();
    await screen.findByRole("link", { name: "Item 01" });
    footNear();
    await waitFor(() => {
      expect(asked).toHaveLength(2);
    });
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    await waitFor(() => {
      expect(asked).toHaveLength(3);
    });

    act(() => {
      history.push("/other");
    });
    await screen.findByText("Elsewhere");
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    expect(rows()).toHaveLength(50);
  });

  it("comes back at its first page when its rows at a time changed elsewhere meanwhile", async () => {
    const { history } = renderList();
    await screen.findByRole("link", { name: "Item 01" });
    footNear();
    // Two pages of 50 are cached, then two of 25 are shown.
    const control = screen.getByRole("combobox", { name: "Rows at a time" });
    await userEvent.selectOptions(control, "50");
    await waitFor(() => {
      expect(asked).toContainEqual({ filter: "Item", cursor: "50", limit: 50 });
    });
    await userEvent.selectOptions(control, "25");
    await waitFor(() => {
      expect(rows()).toHaveLength(25);
    });
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "Show 25 more" })).toBeEnabled();
    });
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    await waitFor(() => {
      expect(rows()).toHaveLength(50);
    });

    act(() => {
      history.push("/other");
    });
    await screen.findByText("Elsewhere");
    // As if chosen on another list of the same kind.
    act(() => {
      setRowsAtATime("app-registrations", 50);
    });
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await settle();
    // One page of 50, not the two pages it showed at 25.
    expect(rows()).toHaveLength(50);
    expect(screen.getByRole("button", { name: "Show 10 more" })).toBeInTheDocument();
  });

  it("starts at the first page after a filter is turned on and off again (R2)", async () => {
    renderList();
    await screen.findByRole("link", { name: "Item 01" });
    footNear();
    await waitFor(() => {
      expect(asked).toHaveLength(2);
    });
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    expect(rows()).toHaveLength(50);

    await userEvent.click(screen.getByRole("button", { name: "Filter" }));
    expect(await screen.findByRole("link", { name: "Fabrikam 01" })).toBeInTheDocument();
    expect(rows()).toHaveLength(25);
    await userEvent.click(screen.getByRole("button", { name: "Filter" }));
    expect(await screen.findByRole("link", { name: "Item 01" })).toBeInTheDocument();
    await settle();
    expect(rows()).toHaveLength(25);
  });

  it("shows as many pages on Back to another entry of the same page, with another filter (R5)", async () => {
    const { history } = renderList();
    await screen.findByRole("link", { name: "Item 01" });
    act(() => {
      history.push("/?f=Fabrikam");
    });
    expect(await screen.findByRole("link", { name: "Fabrikam 01" })).toBeInTheDocument();
    footNear();
    await waitFor(() => {
      expect(asked).toContainEqual({ filter: "Fabrikam", cursor: "25", limit: 25 });
    });
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    expect(rows()).toHaveLength(50);

    act(() => {
      history.push("/");
    });
    expect(await screen.findByRole("link", { name: "Item 01" })).toBeInTheDocument();
    await settle();
    expect(rows()).toHaveLength(25);

    act(() => {
      history.back();
    });
    expect(await screen.findByRole("link", { name: "Fabrikam 01" })).toBeInTheDocument();
    await settle();
    expect(rows()).toHaveLength(50);

    // And again, after Forward.
    act(() => {
      history.forward();
    });
    expect(await screen.findByRole("link", { name: "Item 01" })).toBeInTheDocument();
    await settle();
    expect(rows()).toHaveLength(25);
    act(() => {
      history.back();
    });
    expect(await screen.findByRole("link", { name: "Fabrikam 01" })).toBeInTheDocument();
    await settle();
    expect(rows()).toHaveLength(50);
  });

  it("shows the next page on a press made while the list refetches (R3)", async () => {
    const { queryClient } = renderList();
    await screen.findByRole("link", { name: "Item 01" });
    // A refetch, as on coming back to the window, held until released.
    holding = true;
    act(() => {
      void queryClient.invalidateQueries({ queryKey: ["items"] });
    });
    await waitFor(() => {
      expect(asked).toHaveLength(2);
    });
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    expect(screen.getByRole("button", { name: "Loading…" })).toBeInTheDocument();
    release();
    await waitFor(() => {
      expect(rows()).toHaveLength(50);
    });
    // The first page, its refetch, then the page the press asked for.
    expect(asked[2]).toEqual({ filter: "Item", cursor: "25", limit: 25 });
  });

  it("asks again on a press made while a refetch runs that then fails", async () => {
    const { queryClient } = renderList();
    await screen.findByRole("link", { name: "Item 01" });
    holding = true;
    failFirstPage = true;
    act(() => {
      void queryClient.invalidateQueries({ queryKey: ["items"] });
    });
    await waitFor(() => {
      expect(asked).toHaveLength(2);
    });
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    release();
    await waitFor(() => {
      expect(rows()).toHaveLength(50);
    });
    expect(asked[2]).toEqual({ filter: "Item", cursor: "25", limit: 25 });
  });

  it("keeps what it shows while the router leaves for a page that's slow to load", async () => {
    const { history, router } = renderList();
    await screen.findByRole("link", { name: "Item 01" });
    footNear();
    await waitFor(() => {
      expect(asked).toHaveLength(2);
    });
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    expect(rows()).toHaveLength(50);
    // The page after is fetched ahead.
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "Show 10 more" })).toBeEnabled();
    });

    let open: () => void = () => undefined;
    slowGate = new Promise<void>((resolve) => {
      open = resolve;
    });
    act(() => {
      history.push("/slow");
    });
    await waitFor(() => {
      expect(router.state.status).toBe("pending");
    });
    await settle();
    expect(rows()).toHaveLength(50);
    // A press meanwhile isn't lost, and is remembered.
    await userEvent.click(screen.getByRole("button", { name: "Show 10 more" }));
    expect(rows()).toHaveLength(60);
    expect(router.state.status).toBe("pending");

    await act(async () => {
      open();
      await slowGate;
    });
    await screen.findByText("Slow");
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await settle();
    expect(rows()).toHaveLength(60);
  });

  it("fetches ahead once a refetch it waited on is done (R4)", async () => {
    const { queryClient } = renderList();
    await screen.findByRole("link", { name: "Item 01" });
    holding = true;
    act(() => {
      void queryClient.invalidateQueries({ queryKey: ["items"] });
    });
    await waitFor(() => {
      expect(asked).toHaveLength(2);
    });
    footNear();
    release();
    await waitFor(() => {
      expect(asked).toContainEqual({ filter: "Item", cursor: "25", limit: 25 });
    });
    // So the press is instant.
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    expect(rows()).toHaveLength(50);
  });

  it("fetches the page after Show more's ahead, even once the foot has moved away", async () => {
    renderList();
    await screen.findByRole("link", { name: "Item 01" });
    footNear();
    await waitFor(() => {
      expect(asked).toHaveLength(2);
    });
    // The rows push the foot more than a screen down. A press that doesn't
    // focus the button, as a tap in some browsers doesn't, so the foot
    // isn't near by focus either.
    footNear(false);
    fireEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    expect(rows()).toHaveLength(50);
    await waitFor(() => {
      expect(asked).toContainEqual({ filter: "Item", cursor: "50", limit: 25 });
    });
  });
});

describe("Rows at a time", () => {
  it("starts the list again at its top with that many, keeps focus, and is remembered", async () => {
    renderList();
    await screen.findByRole("link", { name: "Item 01" });
    footNear();
    await waitFor(() => {
      expect(asked).toHaveLength(2);
    });
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    expect(rows()).toHaveLength(50);
    const before = asked.length;

    const control = screen.getByRole("combobox", { name: "Rows at a time" });
    await userEvent.selectOptions(control, "100");
    await waitFor(() => {
      expect(rows()).toHaveLength(60);
    });
    // One request, from the top, with the new limit.
    expect(asked.slice(before)).toEqual([{ filter: "Item", cursor: "", limit: 100 }]);
    expect(screen.getByRole("combobox", { name: "Rows at a time" })).toHaveFocus();
    expect(shownLine()).toHaveTextContent("Showing all 60");
    expect(footStatus()).toHaveTextContent("Showing 60 of 60.");
    expect(localStorage.getItem(rowsStorageKey("app-registrations"))).toBe("100");

    await userEvent.selectOptions(control, "50");
    await waitFor(() => {
      expect(rows()).toHaveLength(50);
    });
    expect(screen.getByRole("button", { name: "Show 10 more" })).toBeInTheDocument();
    expect(control).toHaveFocus();

    // The default is never stored.
    await userEvent.selectOptions(control, "25");
    await waitFor(() => {
      expect(rows()).toHaveLength(25);
    });
    expect(localStorage.length).toBe(0);
  });

  it("opens with the stored choice", async () => {
    localStorage.setItem(rowsStorageKey("app-registrations"), "50");
    renderList();
    await screen.findByRole("link", { name: "Item 01" });
    expect(rows()).toHaveLength(50);
    expect(asked).toEqual([{ filter: "Item", cursor: "", limit: 50 }]);
    expect(screen.getByRole("combobox", { name: "Rows at a time" })).toHaveValue("50");
  });

  it("works with storage that throws", async () => {
    for (const method of ["getItem", "setItem", "removeItem"] as const) {
      vi.spyOn(Storage.prototype, method).mockImplementation(() => {
        throw new DOMException("blocked", "SecurityError");
      });
    }
    renderList();
    await screen.findByRole("link", { name: "Item 01" });
    expect(rows()).toHaveLength(25);
    await userEvent.selectOptions(screen.getByRole("combobox", { name: "Rows at a time" }), "50");
    await waitFor(() => {
      expect(rows()).toHaveLength(50);
    });
  });
});

/** The notice that the list has changed, if it's showing. */
const notice = () =>
  within(screen.getByRole("region", { name: "Notifications" })).queryByText(
    "This list has changed since it loaded.",
  );

/**
 * The calls to window.scrollTo that RouterRoot and the list made, less the
 * router's own, which puts a page it opens at the top and says how.
 */
function ownScrolls(scrollTo: { mock: { calls: unknown[][] } }) {
  return scrollTo.mock.calls.filter(
    ([to]) => typeof to === "object" && to !== null && !("behavior" in to),
  );
}

/** Moves the clock on, as if ms had passed. */
function later(ms: number) {
  vi.setSystemTime(Date.now() + ms);
}

/** Loads the first three pages, shows them, and leaves for /other with the page after fetched ahead. */
async function showThreePagesAndLeave(history: ReturnType<typeof renderList>["history"]) {
  await screen.findByRole("link", { name: "Item 01" });
  footNear();
  for (const name of ["Show 25 more", "Show 10 more"]) {
    await waitFor(() => {
      expect(screen.getByRole("button", { name })).toBeEnabled();
    });
    await userEvent.click(screen.getByRole("button", { name }));
  }
  expect(rows()).toHaveLength(60);
  act(() => {
    history.push("/other");
  });
  await screen.findByText("Elsewhere");
}

describe("Coming back to a list", () => {
  beforeEach(() => {
    // Only the clock that says how old the rows are: the timers stay real.
    vi.useFakeTimers({ toFake: ["Date"] });
  });

  it("asks twice, not 40 times, on Back to 40 cached pages over a minute old", async () => {
    listSize = 1025;
    const { history } = renderList({
      before: (queryClient) => {
        seed(queryClient, 40, 30_000);
      },
    });
    await screen.findByRole("link", { name: "Item 0001" });
    // A new visit checks its first page.
    await waitFor(() => {
      expect(asked).toHaveLength(1);
    });
    act(() => {
      history.push("/other");
    });
    await screen.findByText("Elsewhere");
    later(2 * 60_000);
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 0001" });
    await waitFor(() => {
      expect(asked).toHaveLength(3);
    });
    await settle();
    // The first page, with the true total, and the page fetched ahead, which nobody has seen.
    expect(asked.slice(1)).toEqual([
      { filter: "Item", cursor: "", limit: 25 },
      { filter: "Item", cursor: "25", limit: 25 },
    ]);
    expect(rows()).toHaveLength(25);
    expect(notice()).toBeNull();
  });

  it("checks the first page on a new visit, whatever its age, and keeps every cached page when it's the same", async () => {
    listSize = 1025;
    const { queryClient } = renderList({
      before: (client) => {
        seed(client, 40, 20_000);
      },
    });
    await screen.findByRole("link", { name: "Item 0001" });
    await waitFor(() => {
      expect(asked).toHaveLength(1);
    });
    await settle();
    expect(asked).toEqual([{ filter: "Item", cursor: "", limit: 25 }]);
    // For the entries that showed more of it.
    expect(queryClient.getQueryData<InfiniteData<Page>>(["items", "Item", 25])?.pages).toHaveLength(
      40,
    );
    expect(notice()).toBeNull();
  });

  it("replaces the cached pages with the first, quietly, on a new visit that finds it changed", async () => {
    listSize = 1025;
    const { queryClient } = renderList({
      before: (client) => {
        seed(client, 40, 20_000);
      },
    });
    edits.set("Item 0002", "Item 0002, renamed");
    expect(await screen.findByRole("link", { name: "Item 0002, renamed" })).toBeInTheDocument();
    await settle();
    expect(asked).toEqual([{ filter: "Item", cursor: "", limit: 25 }]);
    expect(queryClient.getQueryData<InfiniteData<Page>>(["items", "Item", 25])?.pages).toHaveLength(
      1,
    );
    expect(notice()).toBeNull();
    expect(screen.queryByRole("button", { name: "Refresh" })).toBeNull();
  });

  it("asks nothing on Back to rows under a minute old", async () => {
    const { history } = renderList();
    await showThreePagesAndLeave(history);
    const before = asked.length;
    later(50_000);
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await settle();
    expect(asked.length).toBe(before);
    expect(screen.queryByRole("button", { name: "Refresh" })).toBeNull();
  });

  it("draws every row it showed in its first render, on Back within 30 minutes, and asks nothing within the minute", async () => {
    const { history, queryClient } = renderList();
    await showThreePagesAndLeave(history);
    const before = asked.length;
    // The list's route is slow to load, as an app route waits on the session.
    let open: () => void = () => undefined;
    listGate = new Promise<void>((resolve) => {
      open = resolve;
    });
    drawnOnMount = [];
    act(() => {
      history.back();
    });
    await settle();
    await act(async () => {
      open();
      await listGate;
    });
    await screen.findByRole("link", { name: "Item 01" });
    expect(drawnOnMount).toEqual([60]);
    expect(rows()).toHaveLength(60);
    await settle();
    expect(asked.length).toBe(before);
    // It's kept for 30 minutes after its page is left, where others keep 5.
    const cached = queryClient.getQueryCache().find({ queryKey: ["items", "Item", 25] });
    expect(cached?.gcTime).toBe(pagedListGcMs);
    expect(pagedListGcMs).toBe(30 * 60_000);
  });

  it("says how old the rows are on Back after 12 minutes, checks them with two requests, and keeps them", async () => {
    const { history } = renderList();
    await showThreePagesAndLeave(history);
    const before = asked.length;
    later(12 * 60_000);
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    expect(rows()).toHaveLength(60);
    expect(screen.getAllByRole("status")[0]?.parentElement).toHaveTextContent(
      "60 items · loaded 12 min ago Refresh",
    );
    await waitFor(() => {
      expect(asked.length).toBe(before + 1);
    });
    await settle();
    // All 60 are shown, so there's no page ahead to fetch again: one request.
    expect(asked.slice(before)).toEqual([{ filter: "Item", cursor: "", limit: 25 }]);
    expect(notice()).toBeNull();
  });

  it("puts the server's count in the status line, and says the list has changed until that's dismissed", async () => {
    const { history } = renderList();
    await screen.findByRole("link", { name: "Item 01" });
    footNear();
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "Show 25 more" })).toBeEnabled();
    });
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    await waitFor(() => {
      expect(asked).toContainEqual({ filter: "Item", cursor: "50", limit: 25 });
    });
    act(() => {
      history.push("/other");
    });
    await screen.findByText("Elsewhere");
    // Five were added meanwhile.
    listSize = 65;
    later(12 * 60_000);
    const before = asked.length;
    holding = true;
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    // The cached count, with how old it is, until the check lands.
    expect(screen.getAllByRole("status")[0]?.parentElement).toHaveTextContent(
      "60 items · loaded 12 min ago Refresh",
    );
    release();
    await waitFor(() => {
      expect(screen.getAllByRole("status")[0]).toHaveTextContent("65 items");
    });
    expect(shownLine()).toHaveTextContent("Showing 50 of 65");
    // Two requests: the first page, and the page ahead again.
    expect(asked.slice(before)).toEqual([
      { filter: "Item", cursor: "", limit: 25 },
      { filter: "Item", cursor: "50", limit: 25 },
    ]);
    expect(notice()).toBeInTheDocument();
    expect(screen.getByText("It has 5 more items now.")).toBeInTheDocument();
    // The rows are kept.
    expect(rows()).toHaveLength(50);
    expect(rows()[0]).toHaveTextContent("Item 01");

    await userEvent.click(
      screen.getByRole("button", { name: "Dismiss: This list has changed since it loaded." }),
    );
    await waitFor(() => {
      expect(notice()).toBeNull();
    });
    expect(rows()).toHaveLength(50);
  });

  it("says the list has changed when its first page has, with the same total", async () => {
    const { history } = renderList();
    await showThreePagesAndLeave(history);
    edits.set("Item 03", "Item 03, renamed");
    later(2 * 60_000);
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(notice()).toBeInTheDocument();
    });
    expect(screen.queryByText(/^It has/)).toBeNull();
    // Kept as it was until the person refreshes.
    expect(screen.getByRole("link", { name: "Item 03" })).toBeInTheDocument();
  });

  it("starts again at the top with Refresh list: one request, one page, focus on the status line", async () => {
    const scrollTo = vi.spyOn(window, "scrollTo");
    const { history, queryClient } = renderList();
    await showThreePagesAndLeave(history);
    listSize = 61;
    later(5 * 60_000);
    act(() => {
      history.back();
    });
    await waitFor(() => {
      expect(notice()).toBeInTheDocument();
    });
    const before = asked.length;
    scrollTo.mockClear();
    await userEvent.click(screen.getByRole("button", { name: "Refresh list" }));
    expect(rows()).toHaveLength(25);
    expect(scrollTo).toHaveBeenLastCalledWith({ left: 0, top: 0 });
    expect(screen.getAllByRole("status")[0]).toHaveFocus();
    await waitFor(() => {
      expect(notice()).toBeNull();
    });
    await waitFor(() => {
      expect(screen.getAllByRole("status")[0]).toHaveTextContent(/^61 items$/);
    });
    expect(asked.slice(before)).toEqual([{ filter: "Item", cursor: "", limit: 25 }]);
    expect(queryClient.getQueryData<InfiniteData<Page>>(["items", "Item", 25])?.pages).toHaveLength(
      1,
    );
    // The rows are new, so their age isn't said.
    expect(screen.queryByRole("button", { name: "Refresh" })).toBeNull();
  });

  it("starts again at the top with the status line's Refresh", async () => {
    const scrollTo = vi.spyOn(window, "scrollTo");
    const { history } = renderList();
    await showThreePagesAndLeave(history);
    later(3 * 60_000);
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    expect(rows()).toHaveLength(60);
    await settle();
    const before = asked.length;
    scrollTo.mockClear();
    await userEvent.click(screen.getByRole("button", { name: "Refresh" }));
    expect(rows()).toHaveLength(25);
    expect(scrollTo).toHaveBeenLastCalledWith({ left: 0, top: 0 });
    expect(screen.getAllByRole("status")[0]).toHaveFocus();
    await waitFor(() => {
      expect(screen.queryByRole("button", { name: "Refresh" })).toBeNull();
    });
    expect(asked.slice(before)).toEqual([{ filter: "Item", cursor: "", limit: 25 }]);
  });

  it("comes back where it was left within 30 minutes, and at its first page, at the top, once the cache has gone", async () => {
    const scrollTo = vi.spyOn(window, "scrollTo");
    const scrollY = vi.spyOn(window, "scrollY", "get");
    const { history, queryClient } = renderList();
    await screen.findByRole("link", { name: "Item 01" });
    footNear();
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "Show 25 more" })).toBeEnabled();
    });
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    // Left 900px down.
    scrollY.mockReturnValue(900);
    act(() => {
      history.push("/other");
    });
    await screen.findByText("Elsewhere");
    scrollY.mockReturnValue(0);
    scrollTo.mockClear();
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    expect(rows()).toHaveLength(50);
    await settle();
    expect(ownScrolls(scrollTo)).toEqual([[{ left: 0, top: 900 }]]);

    // Gone from the cache, as after 30 minutes away.
    scrollY.mockReturnValue(900);
    act(() => {
      history.push("/other");
    });
    await screen.findByText("Elsewhere");
    queryClient.removeQueries({ queryKey: ["items"] });
    scrollTo.mockClear();
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await settle();
    expect(rows()).toHaveLength(25);
    // Straight to the top, never where it was left, even for a frame.
    expect(ownScrolls(scrollTo).length).toBeGreaterThan(0);
    expect(ownScrolls(scrollTo).every(([to]) => JSON.stringify(to) === '{"left":0,"top":0}')).toBe(
      true,
    );
  });

  it("keeps the window where it is when a filter is turned on and off again", async () => {
    const scrollTo = vi.spyOn(window, "scrollTo");
    renderList();
    await screen.findByRole("link", { name: "Item 01" });
    footNear();
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "Show 25 more" })).toBeEnabled();
    });
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    scrollTo.mockClear();
    await userEvent.click(screen.getByRole("button", { name: "Filter" }));
    await screen.findByRole("link", { name: "Fabrikam 01" });
    await userEvent.click(screen.getByRole("button", { name: "Filter" }));
    await screen.findByRole("link", { name: "Item 01" });
    await settle();
    expect(ownScrolls(scrollTo)).toEqual([]);
  });

  it("checks the rows when the window comes back after a minute or more in the background", async () => {
    renderList();
    await screen.findByRole("link", { name: "Item 01" });
    await settle();
    const before = asked.length;
    act(() => {
      focusManager.setFocused(false);
    });
    later(30_000);
    act(() => {
      focusManager.setFocused(true);
    });
    await settle();
    expect(asked.length).toBe(before);

    act(() => {
      focusManager.setFocused(false);
    });
    later(2 * 60_000);
    act(() => {
      focusManager.setFocused(true);
    });
    await waitFor(() => {
      expect(asked.length).toBe(before + 1);
    });
    expect(asked.at(-1)).toEqual({ filter: "Item", cursor: "", limit: 25 });
    onTestFinished(() => {
      focusManager.setFocused(undefined);
    });
  });
  it("keeps the server's count, the rows' age and the notice through Show more after Back (B1)", async () => {
    listSize = 100;
    const { history } = renderList();
    await screen.findByRole("link", { name: "Item 001" });
    footNear();
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "Show 25 more" })).toBeEnabled();
    });
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    await waitFor(() => {
      expect(asked).toContainEqual({ filter: "Item", cursor: "50", limit: 25 });
    });
    act(() => {
      history.push("/other");
    });
    await screen.findByText("Elsewhere");
    listSize = 105;
    later(12 * 60_000);
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 001" });
    await waitFor(() => {
      expect(notice()).toBeInTheDocument();
    });
    // The page fetched ahead is shown, and the one after it fetched.
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    await waitFor(() => {
      expect(asked).toContainEqual({ filter: "Item", cursor: "75", limit: 25 });
    });
    await settle();
    expect(rows()).toHaveLength(75);
    expect(screen.getAllByRole("status")[0]?.parentElement).toHaveTextContent(
      "105 items · loaded 12 min ago Refresh",
    );
    expect(shownLine()).toHaveTextContent("Showing 75 of 105");
    expect(notice()).toBeInTheDocument();
  });

  it("keeps the rows' age through Show more on a list sat on for 12 minutes (B1)", async () => {
    listSize = 100;
    renderList();
    await screen.findByRole("link", { name: "Item 001" });
    footNear();
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "Show 25 more" })).toBeEnabled();
    });
    later(12 * 60_000);
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    await waitFor(() => {
      expect(asked).toContainEqual({ filter: "Item", cursor: "50", limit: 25 });
    });
    await settle();
    expect(screen.getAllByRole("status")[0]?.parentElement).toHaveTextContent(
      "100 items · loaded 12 min ago Refresh",
    );
  });

  it("asks twice at most when one page shown over 40 cached is marked out of date (B2)", async () => {
    listSize = 1025;
    const { queryClient } = renderList({
      before: (client) => {
        seed(client, 40, 20_000);
      },
    });
    await screen.findByRole("link", { name: "Item 0001" });
    await waitFor(() => {
      expect(asked).toHaveLength(1);
    });
    await settle();
    act(() => {
      void queryClient.invalidateQueries({ queryKey: ["items"] });
    });
    await waitFor(() => {
      expect(asked).toHaveLength(3);
    });
    await settle();
    expect(asked.slice(1)).toEqual([
      { filter: "Item", cursor: "", limit: 25 },
      { filter: "Item", cursor: "25", limit: 25 },
    ]);
  });

  it("has a change made on a row's own page on Back within the minute, and says the rows' age (B3)", async () => {
    const { history, queryClient } = renderList();
    await showThreePagesAndLeave(history);
    // On the row's own page, which has it as the API answers.
    act(() => {
      changeOnServer(queryClient, "Item 30", "Item 30, exempt", { own: false });
    });
    const before = asked.length;
    holding = true;
    act(() => {
      history.back();
    });
    expect(await screen.findByRole("link", { name: "Item 30, exempt" })).toBeInTheDocument();
    expect(rows()).toHaveLength(60);
    // Marked out of date, it says how old they are, and checks them.
    expect(screen.getAllByRole("status")[0]?.parentElement).toHaveTextContent(
      "60 items · loaded 0 s ago Refresh",
    );
    await waitFor(() => {
      expect(asked.length).toBe(before + 1);
    });
    release();
    // Checked, and under a minute old, there's nothing to say of their age.
    await waitFor(() => {
      expect(screen.queryByRole("button", { name: "Refresh" })).toBeNull();
    });
    expect(notice()).toBeNull();
  });

  it("has a change made on a row's own page on Back to a list of one page (B3)", async () => {
    const { history, queryClient } = renderList();
    await screen.findByRole("link", { name: "Item 01" });
    await settle();
    act(() => {
      history.push("/other");
    });
    await screen.findByText("Elsewhere");
    act(() => {
      changeOnServer(queryClient, "Item 10", "Item 10, exempt", { own: false });
    });
    holding = true;
    act(() => {
      history.back();
    });
    expect(await screen.findByRole("link", { name: "Item 10, exempt" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Refresh" })).toBeInTheDocument();
    release();
    await waitFor(() => {
      expect(screen.queryByRole("button", { name: "Refresh" })).toBeNull();
    });
    expect(notice()).toBeNull();
  });

  it("doesn't put back the page ahead once Show more has shown it while the check ran (S2)", async () => {
    listSize = 100;
    const { history } = renderList();
    await screen.findByRole("link", { name: "Item 001" });
    footNear();
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "Show 25 more" })).toBeEnabled();
    });
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    await waitFor(() => {
      expect(asked).toContainEqual({ filter: "Item", cursor: "50", limit: 25 });
    });
    act(() => {
      history.push("/other");
    });
    await screen.findByText("Elsewhere");
    edits.set("Item 060", "Item 060, renamed");
    later(12 * 60_000);
    holding = true;
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 001" });
    // Shows the page fetched ahead from the cache while the check is out.
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    expect(screen.getByRole("link", { name: "Item 060" })).toBeInTheDocument();
    release();
    await settle();
    await settle();
    expect(screen.getByRole("link", { name: "Item 060" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Item 060, renamed" })).toBeNull();
  });

  it("doesn't try a failed check again (S4)", async () => {
    const { history } = renderList({
      before: (client) => {
        client.setDefaultOptions({ queries: { retry: 3, retryDelay: 0 } });
      },
    });
    await showThreePagesAndLeave(history);
    later(12 * 60_000);
    failFirstPage = true;
    const before = asked.length;
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(asked.length).toBe(before + 1);
    });
    await settle();
    await settle();
    expect(asked.length).toBe(before + 1);
    // Nothing changed: the rows and their age stay.
    expect(rows()).toHaveLength(60);
    expect(screen.getByRole("button", { name: "Refresh" })).toBeInTheDocument();
    expect(notice()).toBeNull();
  });
  it("keeps the rows Show more showed during a new visit's check, and says the list has changed (P1)", async () => {
    listSize = 1025;
    renderList({
      before: (client) => {
        seed(client, 40, 20_000);
      },
    });
    edits.set("Item 0002", "Item 0002, renamed");
    holding = true;
    await screen.findByRole("link", { name: "Item 0001" });
    await waitFor(() => {
      expect(asked).toHaveLength(1);
    });
    // The page after is cached, so it's shown at once, while the check is out.
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    expect(rows()).toHaveLength(50);
    release();
    await waitFor(() => {
      expect(notice()).toBeInTheDocument();
    });
    await settle();
    expect(rows()).toHaveLength(50);
    expect(screen.getByRole("link", { name: "Item 0002" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Show 25 more" })).toBeEnabled();
  });

  it("notices another's change after the person's own was counted quietly (P2)", async () => {
    const { history, queryClient } = renderList();
    await screen.findByRole("link", { name: "Item 01" });
    footNear();
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "Show 25 more" })).toBeEnabled();
    });
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    await waitFor(() => {
      expect(asked).toContainEqual({ filter: "Item", cursor: "50", limit: 25 });
    });
    await settle();
    act(() => {
      changeOnServer(queryClient, "Item 10", "Item 10, claimed", { leaves: true });
    });
    await waitFor(() => {
      expect(screen.getAllByRole("status")[0]).toHaveTextContent(/^59 items$/);
    });
    await settle();
    expect(notice()).toBeNull();
    act(() => {
      history.push("/other");
    });
    await screen.findByText("Elsewhere");
    // Someone else takes 5 out meanwhile.
    for (const n of [41, 42, 43, 44, 45]) taken.add(`Item ${String(n)}`);
    later(20 * 60_000);
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(notice()).toBeInTheDocument();
    });
    expect(screen.getAllByRole("status")[0]).toHaveTextContent(/^54 items$/);
  });

  it.each([
    { what: "on the first page", item: "Item 10" },
    { what: "past the first page", item: "Item 30" },
  ])(
    "takes out at once a row the person removed $what, and counts it quietly",
    async ({ item }) => {
      const { queryClient } = renderList();
      await screen.findByRole("link", { name: "Item 01" });
      footNear();
      await waitFor(() => {
        expect(screen.getByRole("button", { name: "Show 25 more" })).toBeEnabled();
      });
      await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
      await waitFor(() => {
        expect(asked).toContainEqual({ filter: "Item", cursor: "50", limit: 25 });
      });
      await settle();
      const before = asked.length;
      act(() => {
        taken.add(item);
        removeFromPagedLists(queryClient, ["items"], item, {
          ...itemRows,
          total: (page) => page.total,
        });
        void queryClient.invalidateQueries({ queryKey: ["items"] });
      });
      // Gone at once, with the rows after it moved up.
      expect(screen.queryByRole("link", { name: item })).toBeNull();
      expect(rows()).toHaveLength(49);
      // One check, not every page again, and its count is the server's.
      await waitFor(() => {
        expect(screen.getAllByRole("status")[0]).toHaveTextContent(/^59 items$/);
      });
      await settle();
      expect(notice()).toBeNull();
      expect(asked.length - before).toBeLessThanOrEqual(2);
      expect(asked.slice(before)[0]).toEqual({ filter: "Item", cursor: "", limit: 25 });
    },
  );

  it("still notices another's change beside a row the person removed", async () => {
    const { queryClient } = renderList();
    await screen.findByRole("link", { name: "Item 01" });
    footNear();
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "Show 25 more" })).toBeEnabled();
    });
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    await waitFor(() => {
      expect(asked).toContainEqual({ filter: "Item", cursor: "50", limit: 25 });
    });
    await settle();
    // Someone else took two out meanwhile: more than the one removed.
    taken.add("Item 41");
    taken.add("Item 42");
    act(() => {
      taken.add("Item 10");
      removeFromPagedLists(queryClient, ["items"], "Item 10", {
        ...itemRows,
        total: (page) => page.total,
      });
      void queryClient.invalidateQueries({ queryKey: ["items"] });
    });
    await waitFor(() => {
      expect(notice()).toBeInTheDocument();
    });
    expect(screen.getAllByRole("status")[0]).toHaveTextContent(/^57 items$/);
  });

  it("notices others' changes beyond what the person's own could have made (P3)", async () => {
    listSize = 20;
    const { history, queryClient } = renderList();
    await screen.findByRole("link", { name: "Item 01" });
    await settle();
    act(() => {
      history.push("/other");
    });
    await screen.findByText("Elsewhere");
    // The person's own change, and three taken out by someone else.
    act(() => {
      changeOnServer(queryClient, "Item 05", "Item 05, claimed");
    });
    for (const n of [15, 16, 17]) taken.add(`Item ${String(n)}`);
    act(() => {
      history.back();
    });
    expect(await screen.findByRole("link", { name: "Item 05, claimed" })).toBeInTheDocument();
    await waitFor(() => {
      expect(notice()).toBeInTheDocument();
    });
    expect(screen.getAllByRole("status")[0]).toHaveTextContent(/^17 items$/);
    expect(rows()).toHaveLength(20);
  });

  it("doesn't count a row a page loaded as the person's own change (P3)", async () => {
    listSize = 20;
    const { history, queryClient } = renderList();
    await screen.findByRole("link", { name: "Item 01" });
    await settle();
    act(() => {
      history.push("/other");
    });
    await screen.findByText("Elsewhere");
    // Someone else renamed one and took one out: an app registration's page
    // loads the renamed row, which isn't the person's change.
    act(() => {
      changeOnServer(queryClient, "Item 05", "Item 05, renamed", { own: false });
    });
    // The last, so the rows above it don't move.
    taken.add("Item 20");
    act(() => {
      history.back();
    });
    expect(await screen.findByRole("link", { name: "Item 05, renamed" })).toBeInTheDocument();
    await waitFor(() => {
      expect(notice()).toBeInTheDocument();
    });
    expect(screen.getAllByRole("status")[0]).toHaveTextContent(/^19 items$/);
  });
  it("notices another's change of a single row after the person's own was counted (P2)", async () => {
    const { history, queryClient } = renderList();
    await screen.findByRole("link", { name: "Item 01" });
    footNear();
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "Show 25 more" })).toBeEnabled();
    });
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    await waitFor(() => {
      expect(asked).toContainEqual({ filter: "Item", cursor: "50", limit: 25 });
    });
    await settle();
    act(() => {
      changeOnServer(queryClient, "Item 10", "Item 10, claimed", { leaves: true });
    });
    await waitFor(() => {
      expect(screen.getAllByRole("status")[0]).toHaveTextContent(/^59 items$/);
    });
    await settle();
    act(() => {
      history.push("/other");
    });
    await screen.findByText("Elsewhere");
    // Someone else takes one out, past the first page: only the total shows it.
    taken.add("Item 41");
    later(20 * 60_000);
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(notice()).toBeInTheDocument();
    });
    expect(screen.getAllByRole("status")[0]).toHaveTextContent(/^58 items$/);
  });

  it("notices a total moved by more than the person's own changes could move it (P3)", async () => {
    const { history, queryClient } = renderList();
    await screen.findByRole("link", { name: "Item 01" });
    footNear();
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "Show 25 more" })).toBeEnabled();
    });
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    await waitFor(() => {
      expect(asked).toContainEqual({ filter: "Item", cursor: "50", limit: 25 });
    });
    act(() => {
      history.push("/other");
    });
    await screen.findByText("Elsewhere");
    // The person's own claim takes one out; someone else takes three, all
    // past the first page, so only the total shows it.
    act(() => {
      changeOnServer(queryClient, "Item 30", "Item 30, claimed", { leaves: true });
    });
    for (const n of [41, 42, 43]) taken.add(`Item ${String(n)}`);
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(notice()).toBeInTheDocument();
    });
    expect(screen.getAllByRole("status")[0]).toHaveTextContent(/^56 items$/);
  });
  it("says nothing of a row a page loaded, after an earlier check (A)", async () => {
    const { history, queryClient } = renderList();
    await showThreePagesAndLeave(history);
    later(2 * 60_000);
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await settle();
    await settle();
    expect(notice()).toBeNull();
    act(() => {
      history.forward();
    });
    await screen.findByText("Elsewhere");
    // An exemption on the row's own page, which loads it as the server has it.
    act(() => {
      changeOnServer(queryClient, "Item 10", "Item 10, exempt", { own: false });
    });
    act(() => {
      history.back();
    });
    expect(await screen.findByRole("link", { name: "Item 10, exempt" })).toBeInTheDocument();
    await settle();
    await settle();
    expect(notice()).toBeNull();
  });

  it("answers the out-of-date mark when a new visit's check finds no change (B)", async () => {
    const { history, queryClient } = renderList();
    await screen.findByRole("link", { name: "Item 01" });
    await settle();
    act(() => {
      history.push("/other");
    });
    await screen.findByText("Elsewhere");
    act(() => {
      void queryClient.invalidateQueries({ queryKey: ["items"] });
    });
    const before = asked.length;
    later(5_000);
    act(() => {
      history.push("/");
    });
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(asked.length).toBe(before + 1);
    });
    await settle();
    await settle();
    expect(screen.queryByRole("button", { name: "Refresh" })).toBeNull();
  });

  it("doesn't put older rows back when a new visit's check answers after a refetch (C)", async () => {
    const { queryClient } = renderList({
      before: (client) => {
        seed(client, 1, 20_000);
      },
    });
    edits.set("Item 02", "Item 02, renamed");
    holding = true;
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(asked).toHaveLength(1);
    });
    // A claim from the list, which refetches it, while the check is out.
    act(() => {
      changeOnServer(queryClient, "Item 10", "Item 10, claimed");
    });
    await waitFor(() => {
      expect(asked).toHaveLength(2);
    });
    await act(async () => {
      held[1]?.();
      await new Promise((resolve) => setTimeout(resolve, 30));
    });
    expect(await screen.findByRole("link", { name: "Item 10, claimed" })).toBeInTheDocument();
    // The check, answered last, with the row as it was when it was asked.
    edits.delete("Item 10");
    await act(async () => {
      held[0]?.();
      await new Promise((resolve) => setTimeout(resolve, 30));
    });
    held = [];
    holding = false;
    await settle();
    await settle();
    expect(screen.getByRole("link", { name: "Item 10, claimed" })).toBeInTheDocument();
  });

  it("keeps the notice's wording, and doesn't show it again once dismissed, after the person's own change (D)", async () => {
    const { history, queryClient } = renderList();
    await screen.findByRole("link", { name: "Item 01" });
    footNear();
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "Show 25 more" })).toBeEnabled();
    });
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    await waitFor(() => {
      expect(asked).toContainEqual({ filter: "Item", cursor: "50", limit: 25 });
    });
    act(() => {
      history.push("/other");
    });
    await screen.findByText("Elsewhere");
    listSize = 65;
    later(12 * 60_000);
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(notice()).toBeInTheDocument();
    });
    expect(screen.getByText("It has 5 more items now.")).toBeInTheDocument();
    await userEvent.click(
      screen.getByRole("button", { name: "Dismiss: This list has changed since it loaded." }),
    );
    await waitFor(() => {
      expect(notice()).toBeNull();
    });
    // The person's own claim, which takes a row out, and is checked.
    const before = asked.length;
    act(() => {
      changeOnServer(queryClient, "Item 10", "Item 10, claimed", { leaves: true });
    });
    await waitFor(() => {
      expect(asked.length).toBeGreaterThan(before);
    });
    await waitFor(() => {
      expect(screen.getAllByRole("status")[0]).toHaveTextContent(/^64 items$/);
    });
    await settle();
    expect(notice()).toBeNull();
    expect(screen.queryByText(/^It has/)).toBeNull();
    // Nor on coming back to the same rows, which a check finds changed again.
    act(() => {
      history.push("/other");
    });
    await screen.findByText("Elsewhere");
    later(2 * 60_000);
    const away = asked.length;
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(asked.length).toBeGreaterThan(away);
    });
    await settle();
    await settle();
    expect(notice()).toBeNull();
  });
  it("shows a new notice for a change found after the last was dismissed (S1)", async () => {
    const { history } = renderList();
    await showThreePagesAndLeave(history);
    listSize = 65;
    later(12 * 60_000);
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(notice()).toBeInTheDocument();
    });
    await userEvent.click(
      screen.getByRole("button", { name: "Dismiss: This list has changed since it loaded." }),
    );
    await waitFor(() => {
      expect(notice()).toBeNull();
    });
    act(() => {
      history.forward();
    });
    await screen.findByText("Elsewhere");
    // Five more meanwhile, since the change already said.
    listSize = 70;
    later(2 * 60_000);
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(notice()).toBeInTheDocument();
    });
    expect(screen.getByText("It has 10 more items now.")).toBeInTheDocument();
    expect(screen.getAllByRole("status")[0]).toHaveTextContent(/^70 items$/);
  });

  it("rewords a notice still on screen for a change found since (S1)", async () => {
    const { history } = renderList();
    await showThreePagesAndLeave(history);
    listSize = 65;
    later(12 * 60_000);
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(screen.getByText("It has 5 more items now.")).toBeInTheDocument();
    });
    act(() => {
      history.forward();
    });
    await screen.findByText("Elsewhere");
    listSize = 70;
    later(2 * 60_000);
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(screen.getByText("It has 10 more items now.")).toBeInTheDocument();
    });
    // The old one goes, as it leaves.
    await waitFor(() => {
      expect(screen.queryByText("It has 5 more items now.")).toBeNull();
    });
    expect(
      within(screen.getByRole("region", { name: "Notifications" })).getAllByText(
        "This list has changed since it loaded.",
      ),
    ).toHaveLength(1);
  });

  it("replaces the rows quietly on a new visit even when the fetch ahead lands during its check (S2)", async () => {
    renderList({
      before: (client) => {
        seed(client, 1, 20_000);
      },
    });
    edits.set("Item 02", "Item 02, renamed");
    holding = true;
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(asked).toHaveLength(1);
    });
    // The foot comes near, and the page after is fetched ahead meanwhile.
    footNear();
    await waitFor(() => {
      expect(asked).toHaveLength(2);
    });
    expect(asked[1]).toEqual({ filter: "Item", cursor: "25", limit: 25 });
    await act(async () => {
      held[1]?.();
      await new Promise((resolve) => setTimeout(resolve, 30));
    });
    // Then the check answers: the first page has changed.
    await act(async () => {
      held[0]?.();
      await new Promise((resolve) => setTimeout(resolve, 30));
    });
    held = [];
    holding = false;
    expect(await screen.findByRole("link", { name: "Item 02, renamed" })).toBeInTheDocument();
    await settle();
    expect(notice()).toBeNull();
  });

  it("doesn't bring the notice back when a filter is turned on and off again (N2)", async () => {
    const { history } = renderList();
    await showThreePagesAndLeave(history);
    listSize = 65;
    later(12 * 60_000);
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(notice()).toBeInTheDocument();
    });
    await userEvent.click(screen.getByRole("button", { name: "Filter" }));
    await screen.findByRole("link", { name: "Fabrikam 01" });
    await waitFor(() => {
      expect(notice()).toBeNull();
    });
    // Its new visit's check is held, so only an old notice could show meanwhile.
    holding = true;
    await userEvent.click(screen.getByRole("button", { name: "Filter" }));
    await screen.findByRole("link", { name: "Item 01" });
    await settle();
    expect(notice()).toBeNull();
  });
  it("says the list has changed when a new visit's check lands while the fetch ahead is out (R5a)", async () => {
    renderList({
      before: (client) => {
        seed(client, 1, 20_000);
      },
    });
    edits.set("Item 02", "Item 02, renamed");
    holding = true;
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(asked).toHaveLength(1);
    });
    footNear();
    await waitFor(() => {
      expect(asked).toHaveLength(2);
    });
    // The check first, then the fetch ahead, which would write the old
    // first page back over a quiet replace.
    await act(async () => {
      held[0]?.();
      await new Promise((resolve) => setTimeout(resolve, 30));
    });
    await act(async () => {
      held[1]?.();
      await new Promise((resolve) => setTimeout(resolve, 30));
    });
    release();
    await settle();
    expect(notice()).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Item 02" })).toBeInTheDocument();
  });

  it("says the list has changed when a new visit's check lands while Show more waits for its page (R5b)", async () => {
    renderList({
      before: (client) => {
        seed(client, 1, 20_000);
      },
    });
    edits.set("Item 02", "Item 02, renamed");
    holding = true;
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(asked).toHaveLength(1);
    });
    // The foot isn't near, so nothing was fetched ahead: Show more waits.
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    await waitFor(() => {
      expect(asked).toHaveLength(2);
    });
    await act(async () => {
      held[0]?.();
      await new Promise((resolve) => setTimeout(resolve, 30));
    });
    await act(async () => {
      held[1]?.();
      await new Promise((resolve) => setTimeout(resolve, 30));
    });
    release();
    await settle();
    await settle();
    expect(rows()).toHaveLength(50);
    expect(notice()).toBeInTheDocument();
  });

  it("keeps the rows Show more showed when its page lands in the same tick as a new visit's check (R5c)", async () => {
    renderList({
      before: (client) => {
        seed(client, 1, 20_000);
      },
    });
    edits.set("Item 02", "Item 02, renamed");
    holding = true;
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(asked).toHaveLength(1);
    });
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    await waitFor(() => {
      expect(asked).toHaveLength(2);
    });
    // Show more's page, then the check, before React has drawn the first.
    await act(async () => {
      held[1]?.();
      held[0]?.();
      await new Promise((resolve) => setTimeout(resolve, 30));
    });
    held = [];
    holding = false;
    await settle();
    expect(rows()).toHaveLength(50);
    expect(shownLine()).toHaveTextContent("Showing 50 of 60");
    expect(notice()).toBeInTheDocument();
  });

  it("takes the notice away when the list is back as it was loaded (R5d)", async () => {
    const { history, queryClient } = renderList();
    await showThreePagesAndLeave(history);
    listSize = 65;
    later(12 * 60_000);
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(notice()).toBeInTheDocument();
    });
    act(() => {
      history.forward();
    });
    await screen.findByText("Elsewhere");
    // Back to the 60 on screen.
    listSize = 60;
    later(2 * 60_000);
    const before = asked.length;
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(asked.length).toBeGreaterThan(before);
    });
    // The one shown before has gone, as its list was left.
    await waitFor(() => {
      expect(notice()).toBeNull();
    });
    await settle();
    await settle();
    expect(notice()).toBeNull();
    expect(screen.getAllByRole("status")[0]).toHaveTextContent(/^60 items$/);
    // And it stays away, as nothing has changed since.
    act(() => {
      history.forward();
    });
    await screen.findByText("Elsewhere");
    later(2 * 60_000);
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await settle();
    await settle();
    expect(notice()).toBeNull();
    // Nor after the person's own claim, which a check counts quietly: the
    // change found before was answered when the list matched again.
    act(() => {
      changeOnServer(queryClient, "Item 10", "Item 10, claimed", { leaves: true });
    });
    await waitFor(() => {
      expect(screen.getAllByRole("status")[0]).toHaveTextContent(/^59 items$/);
    });
    await settle();
    expect(notice()).toBeNull();
  });

  it("doesn't bring the notice back for the person's own change to a row only the last check had (R5e)", async () => {
    const { history, queryClient } = renderList();
    await screen.findByRole("link", { name: "Item 01" });
    await settle();
    act(() => {
      history.push("/other");
    });
    await screen.findByText("Elsewhere");
    // Someone else takes Item 05 out: Item 26 moves onto the server's first page.
    taken.add("Item 05");
    later(2 * 60_000);
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(notice()).toBeInTheDocument();
    });
    await userEvent.click(
      screen.getByRole("button", { name: "Dismiss: This list has changed since it loaded." }),
    );
    await waitFor(() => {
      expect(notice()).toBeNull();
    });
    act(() => {
      history.forward();
    });
    await screen.findByText("Elsewhere");
    // The person's own claim of Item 26, which no cached page has.
    act(() => {
      changeOnServer(queryClient, "Item 26", "Item 26, claimed");
    });
    later(2 * 60_000);
    const before = asked.length;
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(asked.length).toBeGreaterThan(before);
    });
    await settle();
    await settle();
    expect(notice()).toBeNull();
  });

  it("never brings back a dismissed notice from a check the person's own action started (R5f)", async () => {
    const { queryClient } = renderList();
    await screen.findByRole("link", { name: "Item 01" });
    footNear();
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "Show 25 more" })).toBeEnabled();
    });
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    await waitFor(() => {
      expect(asked).toContainEqual({ filter: "Item", cursor: "50", limit: 25 });
    });
    await settle();
    // An action on the page, such as a toggle, marks the list out of date,
    // and its first page has changed: the first notice is shown.
    edits.set("Item 03", "Item 03, by the toggle");
    act(() => {
      void queryClient.invalidateQueries({ queryKey: ["items"] });
    });
    await waitFor(() => {
      expect(notice()).toBeInTheDocument();
    });
    await userEvent.click(
      screen.getByRole("button", { name: "Dismiss: This list has changed since it loaded." }),
    );
    await waitFor(() => {
      expect(notice()).toBeNull();
    });
    // Three more toggles, each with a change: the count follows, quietly.
    for (const [i, size] of [61, 62, 63].entries()) {
      edits.set(`Item 0${String(i + 4)}`, `Item 0${String(i + 4)}, by the toggle`);
      listSize = size;
      act(() => {
        void queryClient.invalidateQueries({ queryKey: ["items"] });
      });
      await waitFor(() => {
        expect(screen.getAllByRole("status")[0]).toHaveTextContent(
          new RegExp(`^${String(size)} items$`),
        );
      });
      await settle();
      expect(notice()).toBeNull();
    }
  });
  it("brings back a dismissed notice for a change someone else made, such as a rotation that ended (S1)", async () => {
    const { history, queryClient } = renderList();
    await showThreePagesAndLeave(history);
    listSize = 61;
    later(12 * 60_000);
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(notice()).toBeInTheDocument();
    });
    await userEvent.click(
      screen.getByRole("button", { name: "Dismiss: This list has changed since it loaded." }),
    );
    await waitFor(() => {
      expect(notice()).toBeNull();
    });
    // A scheduled rotation ends: someone else's change, which the page says so.
    edits.set("Item 02", "Item 02, rotated");
    act(() => {
      markChangedElsewhere(queryClient, ["items"]);
      void queryClient.invalidateQueries({ queryKey: ["items"] });
    });
    await waitFor(() => {
      expect(notice()).toBeInTheDocument();
    });
    // The next, unmarked, is the person's own again, and stays quiet.
    await userEvent.click(
      screen.getByRole("button", { name: "Dismiss: This list has changed since it loaded." }),
    );
    await waitFor(() => {
      expect(notice()).toBeNull();
    });
    edits.set("Item 03", "Item 03, by the person");
    const before = asked.length;
    act(() => {
      void queryClient.invalidateQueries({ queryKey: ["items"] });
    });
    await waitFor(() => {
      expect(asked.length).toBeGreaterThan(before);
    });
    await settle();
    await settle();
    expect(notice()).toBeNull();
  });

  it("keeps a check's reason when another trigger arrives while it's out: someone else's change still says so (S2)", async () => {
    const { history, queryClient } = renderList();
    await showThreePagesAndLeave(history);
    listSize = 61;
    later(12 * 60_000);
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(notice()).toBeInTheDocument();
    });
    await userEvent.click(
      screen.getByRole("button", { name: "Dismiss: This list has changed since it loaded." }),
    );
    await waitFor(() => {
      expect(notice()).toBeNull();
    });
    act(() => {
      history.forward();
    });
    await screen.findByText("Elsewhere");
    // Someone else changes a row meanwhile; Back's check is held.
    edits.set("Item 02", "Item 02, by someone else");
    later(2 * 60_000);
    holding = true;
    const before = asked.length;
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(asked.length).toBe(before + 1);
    });
    // The person's own action marks it out of date while Back's check is out.
    act(() => {
      void queryClient.invalidateQueries({ queryKey: ["items"] });
    });
    release();
    await waitFor(() => {
      expect(notice()).toBeInTheDocument();
    });
    // The queued check ran after it, against what it found: one more request.
    await waitFor(() => {
      expect(asked.length).toBe(before + 2);
    });
    await settle();
    expect(asked.length).toBe(before + 2);
  });

  it("keeps a check's reason when another trigger arrives while it's out: the person's own change stays quiet (S2)", async () => {
    const { history, queryClient } = renderList();
    await showThreePagesAndLeave(history);
    listSize = 61;
    later(12 * 60_000);
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(notice()).toBeInTheDocument();
    });
    await userEvent.click(
      screen.getByRole("button", { name: "Dismiss: This list has changed since it loaded." }),
    );
    await waitFor(() => {
      expect(notice()).toBeNull();
    });
    // The person's own action adds a row at the top, as an audit entry would,
    // and its check is held.
    edits.set("Item 01", "Item 01, by the person");
    holding = true;
    const before = asked.length;
    act(() => {
      void queryClient.invalidateQueries({ queryKey: ["items"] });
    });
    await waitFor(() => {
      expect(asked.length).toBe(before + 1);
    });
    // The window comes back after a minute away while it's out.
    act(() => {
      focusManager.setFocused(false);
    });
    later(2 * 60_000);
    act(() => {
      focusManager.setFocused(true);
    });
    onTestFinished(() => {
      focusManager.setFocused(undefined);
    });
    release();
    await waitFor(() => {
      expect(asked.length).toBe(before + 2);
    });
    await settle();
    await settle();
    expect(notice()).toBeNull();
  });

  it("drops a queued check on Refresh, and asks nothing more (S2)", async () => {
    const { history, queryClient } = renderList();
    await showThreePagesAndLeave(history);
    later(12 * 60_000);
    holding = true;
    const before = asked.length;
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(asked.length).toBe(before + 1);
    });
    // Queued behind Back's check.
    act(() => {
      void queryClient.invalidateQueries({ queryKey: ["items"] });
    });
    await userEvent.click(screen.getByRole("button", { name: "Refresh" }));
    // Refresh's own request.
    await waitFor(() => {
      expect(asked.length).toBe(before + 2);
    });
    release();
    await settle();
    await settle();
    expect(asked.length).toBe(before + 2);
    expect(rows()).toHaveLength(25);
  });
  it("runs the queued check for every reason that queued, not only the last (S2)", async () => {
    const { history, queryClient } = renderList();
    await showThreePagesAndLeave(history);
    listSize = 61;
    later(12 * 60_000);
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(notice()).toBeInTheDocument();
    });
    await userEvent.click(
      screen.getByRole("button", { name: "Dismiss: This list has changed since it loaded." }),
    );
    await waitFor(() => {
      expect(notice()).toBeNull();
    });
    act(() => {
      history.forward();
    });
    await screen.findByText("Elsewhere");
    onTestFinished(() => {
      focusManager.setFocused(undefined);
    });
    // Back's check, held.
    later(2 * 60_000);
    holding = true;
    const before = asked.length;
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(asked.length).toBe(before + 1);
    });
    // Behind it: the window back after a minute away, then the person's own
    // action, last.
    act(() => {
      focusManager.setFocused(false);
    });
    later(2 * 60_000);
    act(() => {
      focusManager.setFocused(true);
    });
    act(() => {
      void queryClient.invalidateQueries({ queryKey: ["items"] });
    });
    // Back's answers with nothing new; then someone else changes a row,
    // which the queued check finds.
    await act(async () => {
      held[0]?.();
      await new Promise((resolve) => setTimeout(resolve, 30));
    });
    await waitFor(() => {
      expect(asked.length).toBe(before + 2);
    });
    edits.set("Item 02", "Item 02, by someone else");
    release();
    await waitFor(() => {
      expect(notice()).toBeInTheDocument();
    });
  });

  it("starts a check asked for in the same moment as Refresh, after dropping the one under way (S2)", async () => {
    const { history } = renderList();
    await showThreePagesAndLeave(history);
    later(12 * 60_000);
    holding = true;
    const before = asked.length;
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(asked.length).toBe(before + 1);
    });
    onTestFinished(() => {
      focusManager.setFocused(undefined);
    });
    // Refresh, and the window back after a minute away, at once.
    act(() => {
      screen.getByRole("button", { name: "Refresh" }).click();
      focusManager.setFocused(false);
      later(2 * 60_000);
      focusManager.setFocused(true);
    });
    // Refresh's request, and the check's: neither is lost.
    await waitFor(() => {
      expect(asked.length).toBe(before + 3);
    });
    release();
    await settle();
  });
  it("doesn't start a queued check again when its key comes back (B1)", async () => {
    const { history } = renderList();
    await showThreePagesAndLeave(history);
    later(12 * 60_000);
    holding = true;
    const before = asked.length;
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(asked.length).toBe(before + 1);
    });
    onTestFinished(() => {
      focusManager.setFocused(undefined);
    });
    // Queued behind Back's check, then run.
    act(() => {
      focusManager.setFocused(false);
    });
    later(2 * 60_000);
    act(() => {
      focusManager.setFocused(true);
    });
    release();
    await waitFor(() => {
      expect(asked.length).toBe(before + 2);
    });
    await settle();
    // Someone else renames a row; a filter is turned on and off again.
    edits.set("Item 02", "Item 02, renamed");
    await userEvent.click(screen.getByRole("button", { name: "Filter" }));
    await screen.findByRole("link", { name: "Fabrikam 01" });
    await settle();
    const items = asked.filter((a) => a.filter === "Item").length;
    await userEvent.click(screen.getByRole("button", { name: "Filter" }));
    // The new visit's one check, which puts the new first page in quietly.
    expect(await screen.findByRole("link", { name: "Item 02, renamed" })).toBeInTheDocument();
    await settle();
    await settle();
    expect(asked.filter((a) => a.filter === "Item").length).toBe(items + 1);
    expect(notice()).toBeNull();
  });

  it("queues someone else's change made while the person's own check is out, and their next stays quiet (S1)", async () => {
    const { history, queryClient } = renderList();
    await showThreePagesAndLeave(history);
    listSize = 61;
    later(12 * 60_000);
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(notice()).toBeInTheDocument();
    });
    await userEvent.click(
      screen.getByRole("button", { name: "Dismiss: This list has changed since it loaded." }),
    );
    await waitFor(() => {
      expect(notice()).toBeNull();
    });
    // The person's own action: its check, held.
    holding = true;
    const before = asked.length;
    act(() => {
      void queryClient.invalidateQueries({ queryKey: ["items"] });
    });
    await waitFor(() => {
      expect(asked.length).toBe(before + 1);
    });
    // A rotation ends meanwhile.
    act(() => {
      markChangedElsewhere(queryClient, ["items"]);
      void queryClient.invalidateQueries({ queryKey: ["items"] });
    });
    // The person's check answers with nothing new; the rotation's, after it, finds its change.
    await act(async () => {
      held[0]?.();
      await new Promise((resolve) => setTimeout(resolve, 30));
    });
    await waitFor(() => {
      expect(asked.length).toBe(before + 2);
    });
    edits.set("Item 02", "Item 02, rotated");
    release();
    await waitFor(() => {
      expect(notice()).toBeInTheDocument();
    });
    await userEvent.click(
      screen.getByRole("button", { name: "Dismiss: This list has changed since it loaded." }),
    );
    await waitFor(() => {
      expect(notice()).toBeNull();
    });
    // The person's next action is theirs again.
    edits.set("Item 03", "Item 03, by the person");
    const after = asked.length;
    act(() => {
      void queryClient.invalidateQueries({ queryKey: ["items"] });
    });
    await waitFor(() => {
      expect(asked.length).toBeGreaterThan(after);
    });
    await settle();
    await settle();
    expect(notice()).toBeNull();
  });

  it("keeps the person's second claim, made while the first's check is out, as their own (S1)", async () => {
    const { queryClient } = renderList();
    await screen.findByRole("link", { name: "Item 01" });
    footNear();
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "Show 25 more" })).toBeEnabled();
    });
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    await waitFor(() => {
      expect(asked).toContainEqual({ filter: "Item", cursor: "50", limit: 25 });
    });
    await settle();
    // The first claim, whose check is held.
    holding = true;
    const before = asked.length;
    act(() => {
      changeOnServer(queryClient, "Item 10", "Item 10, claimed", { leaves: true });
    });
    await waitFor(() => {
      expect(asked.length).toBeGreaterThan(before);
    });
    // The second, while it's out: put in place, but not yet on the server.
    act(() => {
      edits.set("Item 20", "Item 20, claimed");
      patchPagedLists(queryClient, ["items"], "Item 20, claimed", itemRows, { own: true });
      void queryClient.invalidateQueries({ queryKey: ["items"] });
    });
    // The first check answers before the second claim reaches the server.
    await act(async () => {
      for (const go of held.splice(0)) go();
      await new Promise((resolve) => setTimeout(resolve, 30));
    });
    taken.add("Item 10, claimed");
    taken.add("Item 20, claimed");
    release();
    await waitFor(() => {
      expect(screen.getAllByRole("status")[0]).toHaveTextContent(/^58 items$/);
    });
    await settle();
    await settle();
    expect(notice()).toBeNull();
  });

  it("uses up the mark of someone else's change with the check that finds it, also while the list was left (S2)", async () => {
    const { history, queryClient } = renderList();
    await showThreePagesAndLeave(history);
    // A rotation ends while the list isn't on screen, as on an app
    // registration's Bindings tab before its Activity is opened again.
    edits.set("Item 02", "Item 02, rotated");
    act(() => {
      markChangedElsewhere(queryClient, ["items"]);
      void queryClient.invalidateQueries({ queryKey: ["items"] });
    });
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(notice()).toBeInTheDocument();
    });
    await userEvent.click(
      screen.getByRole("button", { name: "Dismiss: This list has changed since it loaded." }),
    );
    await waitFor(() => {
      expect(notice()).toBeNull();
    });
    // Then the person's own action, such as an exemption: quiet.
    edits.set("Item 03", "Item 03, exempt");
    const before = asked.length;
    act(() => {
      void queryClient.invalidateQueries({ queryKey: ["items"] });
    });
    await waitFor(() => {
      expect(asked.length).toBeGreaterThan(before);
    });
    await settle();
    await settle();
    expect(notice()).toBeNull();
  });

  it("gives up a check that never answers, so what's queued behind it still runs (S3)", async () => {
    // Timers that still run as time passes, which the deadline can be moved past.
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"], shouldAdvanceTime: true });
    const { history, queryClient } = renderList();
    await showThreePagesAndLeave(history);
    later(12 * 60_000);
    holding = true;
    const before = asked.length;
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(asked.length).toBe(before + 1);
    });
    // A rotation ends while that check hangs.
    act(() => {
      markChangedElsewhere(queryClient, ["items"]);
      void queryClient.invalidateQueries({ queryKey: ["items"] });
    });
    await settle();
    expect(asked.length).toBe(before + 1);
    // At the deadline it's given up, and the queued check starts.
    act(() => {
      vi.advanceTimersByTime(pagedListCheckDeadlineMs);
    });
    await waitFor(() => {
      expect(asked.length).toBe(before + 2);
    });
    release();
    await settle();
  });
  it("keeps the person's claim made while a check is out, when that check finds the list unchanged (SF1)", async () => {
    const { history, queryClient } = renderList();
    await showThreePagesAndLeave(history);
    later(12 * 60_000);
    holding = true;
    const before = asked.length;
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(asked.length).toBe(before + 1);
    });
    // A claim on a list of the unclaimed while Back's check is out: put in
    // place, but not yet on the server.
    act(() => {
      patchPagedLists(queryClient, ["items"], "Item 10, claimed", itemRows, { own: true });
      void queryClient.invalidateQueries({ queryKey: ["items"] });
    });
    // Back's check answers before the claim reaches the server: the list as
    // it was when the check started.
    await act(async () => {
      held[0]?.();
      await new Promise((resolve) => setTimeout(resolve, 30));
    });
    await waitFor(() => {
      expect(asked.length).toBe(before + 2);
    });
    // Then the claim reaches the server, and takes the row out of the list.
    edits.set("Item 10", "Item 10, claimed");
    taken.add("Item 10, claimed");
    release();
    await waitFor(() => {
      expect(screen.getAllByRole("status")[0]).toHaveTextContent(/^59 items$/);
    });
    await settle();
    await settle();
    expect(notice()).toBeNull();
  });

  it("doesn't put back a row the person claimed while a new visit's check was out (SF2)", async () => {
    listSize = 1025;
    const { queryClient } = renderList({
      before: (client) => {
        seed(client, 40, 20_000);
      },
    });
    // Someone else renamed a row meanwhile.
    edits.set("Item 0002", "Item 0002, renamed");
    holding = true;
    await screen.findByRole("link", { name: "Item 0001" });
    await waitFor(() => {
      expect(asked).toHaveLength(1);
    });
    // A claim while the visit's check is out: put in place, not yet on the server.
    act(() => {
      patchPagedLists(queryClient, ["items"], "Item 0005, claimed", itemRows, { own: true });
      void queryClient.invalidateQueries({ queryKey: ["items"] });
    });
    expect(screen.getByRole("link", { name: "Item 0005, claimed" })).toBeInTheDocument();
    await act(async () => {
      held[0]?.();
      await new Promise((resolve) => setTimeout(resolve, 30));
    });
    edits.set("Item 0005", "Item 0005, claimed");
    release();
    await settle();
    await settle();
    expect(screen.getByRole("link", { name: "Item 0005, claimed" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Item 0005" })).toBeNull();
    // The notice is for someone else's rename, kept until the person refreshes.
    await waitFor(() => {
      expect(notice()).toBeInTheDocument();
    });
    expect(screen.getByRole("link", { name: "Item 0002" })).toBeInTheDocument();
  });

  it("refetches on an invalidation after a refetch that failed (SF3)", async () => {
    const { queryClient } = renderList();
    await screen.findByRole("link", { name: "Item 01" });
    await settle();
    failFirstPage = true;
    const before = asked.length;
    act(() => {
      void queryClient.invalidateQueries({ queryKey: ["items"] });
    });
    await waitFor(() => {
      expect(asked.length).toBe(before + 1);
    });
    await settle();
    act(() => {
      void queryClient.invalidateQueries({ queryKey: ["items"] });
    });
    await waitFor(() => {
      expect(asked.length).toBe(before + 2);
    });
  });

  it("keeps a failed Show more's error through a later check (SF3)", async () => {
    const { queryClient } = renderList();
    await screen.findByRole("link", { name: "Item 01" });
    footNear();
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "Show 25 more" })).toBeEnabled();
    });
    // The page after the one shown fails to load.
    failCursor = "50";
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Older items didn’t load.");
    // A change made from it marks it out of date: its check runs, and the error stays.
    const before = asked.length;
    act(() => {
      void queryClient.invalidateQueries({ queryKey: ["items"] });
    });
    await waitFor(() => {
      expect(asked.length).toBeGreaterThan(before);
    });
    await settle();
    await settle();
    expect(screen.getByRole("alert")).toHaveTextContent("Older items didn’t load.");
  });
  it("doesn't put back a row the person changed again while a new visit's check was out (SF-A)", async () => {
    listSize = 1025;
    const { queryClient } = renderList({
      before: (client) => {
        seed(client, 40, 20_000);
        // The person claims Item 0005 on its own page.
        edits.set("Item 0005", "Item 0005, claimed");
        patchPagedLists(client, ["items"], "Item 0005, claimed", itemRows, { own: true });
      },
    });
    // Someone else renames another row meanwhile.
    edits.set("Item 0002", "Item 0002, renamed");
    holding = true;
    await screen.findByRole("link", { name: "Item 0005, claimed" });
    await waitFor(() => {
      expect(asked).toHaveLength(1);
    });
    // Opened as a new visit, the person releases it while the check is out:
    // put in place, not yet on the server.
    act(() => {
      patchPagedLists(queryClient, ["items"], "Item 0005, released", itemRows, { own: true });
      void queryClient.invalidateQueries({ queryKey: ["items"] });
    });
    expect(screen.getByRole("link", { name: "Item 0005, released" })).toBeInTheDocument();
    await act(async () => {
      held[0]?.();
      await new Promise((resolve) => setTimeout(resolve, 30));
    });
    edits.set("Item 0005", "Item 0005, released");
    release();
    await settle();
    await settle();
    expect(screen.getByRole("link", { name: "Item 0005, released" })).toBeInTheDocument();
    // The notice is for someone else's rename, kept until the person refreshes.
    await waitFor(() => {
      expect(notice()).toBeInTheDocument();
    });
    expect(screen.getByRole("link", { name: "Item 0002" })).toBeInTheDocument();
  });

  it("keeps the mark of someone else's change when its check fails, for the next that answers (SF-B)", async () => {
    const { history, queryClient } = renderList();
    await showThreePagesAndLeave(history);
    listSize = 61;
    later(12 * 60_000);
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(notice()).toBeInTheDocument();
    });
    await userEvent.click(
      screen.getByRole("button", { name: "Dismiss: This list has changed since it loaded." }),
    );
    await waitFor(() => {
      expect(notice()).toBeNull();
    });
    // A rotation ends, and its check fails.
    edits.set("Item 02", "Item 02, rotated");
    failFirstPage = true;
    const before = asked.length;
    act(() => {
      markChangedElsewhere(queryClient, ["items"]);
      void queryClient.invalidateQueries({ queryKey: ["items"] });
    });
    await waitFor(() => {
      expect(asked.length).toBe(before + 1);
    });
    await settle();
    expect(notice()).toBeNull();
    // The person's next action: its check is the first to answer, and finds the rotation's change.
    act(() => {
      void queryClient.invalidateQueries({ queryKey: ["items"] });
    });
    await waitFor(() => {
      expect(notice()).toBeInTheDocument();
    });
  });
  it("stops its check, and drops the one queued, when the list is left (the runner's queue)", async () => {
    const { history, queryClient } = renderList();
    await showThreePagesAndLeave(history);
    later(12 * 60_000);
    holding = true;
    const before = asked.length;
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(asked.length).toBe(before + 1);
    });
    // Queued behind it.
    act(() => {
      void queryClient.invalidateQueries({ queryKey: ["items"] });
    });
    const checking = () =>
      queryClient
        .getQueryCache()
        .findAll({ queryKey: ["items", "Item", 25, "check"] })
        .some((q) => q.state.fetchStatus === "fetching");
    expect(checking()).toBe(true);
    act(() => {
      history.push("/other");
    });
    await screen.findByText("Elsewhere");
    expect(checking()).toBe(false);
    release();
    await settle();
    await settle();
    expect(asked.length).toBe(before + 1);
  });

  it("drops the queued check for good on Refresh: a later check runs alone (the runner's queue)", async () => {
    const { history, queryClient } = renderList();
    await showThreePagesAndLeave(history);
    later(12 * 60_000);
    holding = true;
    const before = asked.length;
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(asked.length).toBe(before + 1);
    });
    act(() => {
      void queryClient.invalidateQueries({ queryKey: ["items"] });
    });
    await userEvent.click(screen.getByRole("button", { name: "Refresh" }));
    release();
    await waitFor(() => {
      expect(screen.queryByRole("button", { name: "Refresh" })).toBeNull();
    });
    await settle();
    // Two pages shown, so a change made from it is checked, not refetched.
    footNear();
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "Show 25 more" })).toBeEnabled();
    });
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    await waitFor(() => {
      expect(asked).toContainEqual({ filter: "Item", cursor: "50", limit: 25 });
    });
    await settle();
    const after = asked.length;
    act(() => {
      void queryClient.invalidateQueries({ queryKey: ["items"] });
    });
    await waitFor(() => {
      expect(asked.length).toBeGreaterThan(after);
    });
    await settle();
    await settle();
    // The first page and the page ahead: one check, not the dropped one after it.
    expect(asked.length - after).toBe(2);
  });
  it("asks a queued check's page ahead afresh, never an earlier check's, and draws no row twice (B1)", async () => {
    const errors = vi.spyOn(console, "error");
    listSize = 100;
    const { history, queryClient } = renderList();
    await screen.findByRole("link", { name: "Item 001" });
    footNear();
    await waitFor(() => {
      expect(asked).toContainEqual({ filter: "Item", cursor: "25", limit: 25 });
    });
    act(() => {
      history.push("/other");
    });
    await screen.findByText("Elsewhere");
    later(12 * 60_000);
    holding = true;
    // Back's check: the first page, and the page ahead, "25".
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 001" });
    await waitFor(() => {
      expect(held.length).toBe(2);
    });
    // Show more shows the page ahead, and the next, "50", is fetched ahead.
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    await waitFor(() => {
      expect(held.length).toBe(3);
    });
    // Queued behind Back's check.
    act(() => {
      void queryClient.invalidateQueries({ queryKey: ["items"] });
    });
    await settle();
    // The fetch ahead lands, then Back's check, then the queued one.
    const fetchAhead = held.splice(2, 1)[0];
    act(() => {
      fetchAhead?.();
    });
    await settle();
    release();
    await settle();
    await settle();
    // "25" was asked by the first fetch ahead and Back's check, and not again:
    // the queued check's page ahead is "50".
    expect(asked.filter((a) => a.cursor === "25")).toHaveLength(2);
    expect(asked.at(-1)).toEqual({ filter: "Item", cursor: "50", limit: 25 });
    await userEvent.click(screen.getByRole("button", { name: /^Show \d+ more$/ }));
    const names = rows().map((r) => r.textContent);
    expect(names).toHaveLength(75);
    expect(new Set(names).size).toBe(75);
    expect(errors).not.toHaveBeenCalled();
  });

  it("doesn't put the page ahead back once Show more has shown it, with nothing fetched after it (S2)", async () => {
    listSize = 100;
    const { history } = renderList();
    await screen.findByRole("link", { name: "Item 001" });
    // The page ahead is fetched while the browser doesn't save data.
    footNear();
    await waitFor(() => {
      expect(asked).toContainEqual({ filter: "Item", cursor: "25", limit: 25 });
    });
    act(() => {
      history.push("/other");
    });
    await screen.findByText("Elsewhere");
    // Then it does: nothing is fetched ahead after Show more.
    Object.defineProperty(navigator, "connection", {
      value: { saveData: true },
      configurable: true,
    });
    onTestFinished(() => {
      Reflect.deleteProperty(navigator, "connection");
    });
    // Someone else renames a row on the page ahead.
    edits.set("Item 030", "Item 030, renamed");
    later(12 * 60_000);
    holding = true;
    const before = asked.length;
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 001" });
    // Back's check: the first page and the page ahead, held.
    await waitFor(() => {
      expect(asked.slice(before)).toEqual([
        { filter: "Item", cursor: "", limit: 25 },
        { filter: "Item", cursor: "25", limit: 25 },
      ]);
    });
    // Show more shows the page ahead from the cache while the check is out.
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    expect(rows()).toHaveLength(50);
    release();
    await settle();
    await settle();
    // The rows the person is reading stay as they were.
    expect(asked.length).toBe(before + 2);
    expect(screen.getByRole("link", { name: "Item 030" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Item 030, renamed" })).toBeNull();
  });

  it("still answers an invalidation after its query was removed from the cache while it's on screen (N4)", async () => {
    const { queryClient } = renderList();
    await screen.findByRole("link", { name: "Item 01" });
    await settle();
    act(() => {
      queryClient.removeQueries({ queryKey: ["items", "Item", 25], exact: true });
    });
    // The next render takes up a new query, which loads.
    const before = asked.length;
    footNear();
    await waitFor(() => {
      expect(asked.length).toBeGreaterThan(before);
    });
    await screen.findByRole("link", { name: "Item 01" });
    await settle();
    const after = asked.length;
    act(() => {
      void queryClient.invalidateQueries({ queryKey: ["items"] });
    });
    await waitFor(() => {
      expect(asked.length).toBeGreaterThan(after);
    });
  });
});

describe("A change made from a list", () => {
  it("counts the person's own change quietly: the total moves, with no notice (S3)", async () => {
    const { queryClient } = renderList();
    await screen.findByRole("link", { name: "Item 01" });
    footNear();
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "Show 25 more" })).toBeEnabled();
    });
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    await waitFor(() => {
      expect(asked).toContainEqual({ filter: "Item", cursor: "50", limit: 25 });
    });
    await settle();
    // Claimed on a list of the unclaimed: it leaves the list, from the first page.
    act(() => {
      changeOnServer(queryClient, "Item 10", "Item 10, claimed", { leaves: true });
    });
    await waitFor(() => {
      expect(screen.getAllByRole("status")[0]).toHaveTextContent(/^59 items$/);
    });
    expect(screen.getByRole("link", { name: "Item 10, claimed" })).toBeInTheDocument();
    await settle();
    expect(notice()).toBeNull();
    // And again.
    act(() => {
      changeOnServer(queryClient, "Item 20", "Item 20, claimed", { leaves: true });
    });
    await waitFor(() => {
      expect(screen.getAllByRole("status")[0]).toHaveTextContent(/^58 items$/);
    });
    await settle();
    expect(notice()).toBeNull();
    expect(rows()).toHaveLength(50);
  });

  it("is refetched after a change, once a check has answered one made elsewhere", async () => {
    const { history, queryClient } = renderList();
    await screen.findByRole("link", { name: "Item 01" });
    await settle();
    act(() => {
      history.push("/other");
    });
    await screen.findByText("Elsewhere");
    // Changed elsewhere meanwhile, so it's out of date: Back checks it.
    act(() => {
      void queryClient.invalidateQueries({ queryKey: ["items"] });
    });
    const before = asked.length;
    act(() => {
      history.back();
    });
    await screen.findByRole("link", { name: "Item 01" });
    await waitFor(() => {
      expect(asked.length).toBe(before + 1);
    });
    await settle();
    // Then a change made from it, which only marks it out of date.
    act(() => {
      void queryClient.invalidateQueries({ queryKey: ["items"] });
    });
    await waitFor(() => {
      expect(asked.length).toBe(before + 2);
    });
    expect(asked.slice(before)).toEqual([
      { filter: "Item", cursor: "", limit: 25 },
      { filter: "Item", cursor: "", limit: 25 },
    ]);
  });

  it("refetches a list that shows one page, as any query is", async () => {
    renderList();
    await screen.findByRole("link", { name: "Item 01" });
    await settle();
    const before = asked.length;
    await userEvent.click(screen.getByRole("button", { name: "Change item 10" }));
    expect(screen.getByRole("link", { name: "Item 10, changed" })).toBeInTheDocument();
    await waitFor(() => {
      expect(asked.length).toBe(before + 1);
    });
    await settle();
    expect(asked.slice(before)).toEqual([{ filter: "Item", cursor: "", limit: 25 }]);
  });

  it("puts the row in place in a list that shows more, and checks it with the first page and the page ahead", async () => {
    renderList();
    await screen.findByRole("link", { name: "Item 01" });
    footNear();
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "Show 25 more" })).toBeEnabled();
    });
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    await waitFor(() => {
      expect(asked).toContainEqual({ filter: "Item", cursor: "50", limit: 25 });
    });
    await settle();
    const before = asked.length;
    await userEvent.click(screen.getByRole("button", { name: "Change item 30" }));
    expect(screen.getByRole("link", { name: "Item 30, changed" })).toBeInTheDocument();
    await waitFor(() => {
      expect(asked.length).toBe(before + 2);
    });
    await settle();
    // Not the three pages it holds again.
    expect(asked.slice(before)).toEqual([
      { filter: "Item", cursor: "", limit: 25 },
      { filter: "Item", cursor: "50", limit: 25 },
    ]);
    expect(rows()).toHaveLength(50);
    expect(notice()).toBeNull();
  });
});

describe("firstPageDiffers", () => {
  const id = (item: string) => item.split(",")[0] ?? item;
  const page = (...n: number[]) => n.map((i) => `Item ${String(i).padStart(2, "0")}`);

  it("is any difference at all, with no change of the person's own", () => {
    expect(firstPageDiffers(page(1, 2, 3), page(1, 2, 3), new Set(), id)).toBe(false);
    expect(firstPageDiffers(page(1, 2, 3), page(1, 2), new Set(), id)).toBe(true);
    expect(firstPageDiffers(page(1, 2, 3), page(1, 3, 2), new Set(), id)).toBe(true);
  });

  it("lets the person's own rows move the rest by as many rows as there are of them", () => {
    const own = new Set(["Item 02"]);
    // Taken out by the person's change: the rest move up by one.
    expect(firstPageDiffers(page(1, 2, 3, 4), page(1, 3, 4, 5), own, id)).toBe(false);
    // A short page that lost its own row.
    expect(firstPageDiffers(page(1, 2, 3, 4), page(1, 3, 4), own, id)).toBe(false);
    // Three rows fewer at its end is more than one row of the person's could do.
    expect(firstPageDiffers(page(1, 2, 3, 4, 5), page(1, 3), own, id)).toBe(true);
    // Another row changed is a change.
    expect(
      firstPageDiffers(page(1, 2, 3, 4), ["Item 01", "Item 03, renamed", "Item 04"], own, id),
    ).toBe(true);
  });
});
