import {
  QueryClient,
  QueryClientProvider,
  infiniteQueryOptions,
  type InfiniteData,
} from "@tanstack/react-query";
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  Outlet,
  RouterProvider,
  useSearch,
} from "@tanstack/react-router";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, onTestFinished, vi } from "vitest";

import { Cell, ListFoot, Table } from "./components/ui";
import { EntryMemory, entryKey } from "./entryMemory";
import { trackQueryClient } from "./test/queryClients";
import { usePagedList } from "./usePagedList";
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
/** What /slow's beforeLoad waits on, as an app route's waits on the session. */
let slowGate: Promise<void> = Promise.resolve();
/** How many items the list has. */
let listSize = 60;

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
  const all = items(filter);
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
    },
  );
  return (
    <>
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
    </>
  );
}

function renderList({ before }: { before?: (queryClient: QueryClient) => void } = {}) {
  const root = createRootRoute({ component: Outlet });
  const list = createRoute({
    getParentRoute: () => root,
    path: "/",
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
      <RouterProvider router={router} />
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
  slowGate = Promise.resolve();
  listSize = 60;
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

describe("Coming back to a list", () => {
  it("refetches every page it holds once they're stale: 40 requests for 1,000 rows", async () => {
    listSize = 1025;
    renderList({
      before: (queryClient) => {
        seed(queryClient, 40, 2 * 60_000);
      },
    });
    await screen.findByRole("link", { name: "Item 0001" });
    await waitFor(() => {
      expect(asked).toHaveLength(40);
    });
    await settle();
    expect(asked).toHaveLength(40);
  });
});
