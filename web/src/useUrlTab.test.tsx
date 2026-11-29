import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterProvider,
  useSearch,
} from "@tanstack/react-router";
import { act, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import { useUrlTab } from "./useUrlTab";

type PageTab = "details" | "activity";

/** The page's search, as its route checks it. */
function validatePageSearch(search: Record<string, unknown>): { tab?: PageTab } {
  return search.tab === "details" || search.tab === "activity" ? { tab: search.tab } : {};
}

/** Each tab Page has shown, a render each. */
const rendered: string[] = [];

/** A page of three tabs, Members first, and the open one's name. */
function Page() {
  // As the app's pages do, as a search that isn't strict keeps what the
  // route's check dropped.
  const search = validatePageSearch(useSearch({ strict: false }));
  const [tab, openTab] = useUrlTab(search.tab, "members");
  rendered.push(tab);
  return (
    <>
      <p role="status">{tab}</p>
      {(["members", "details", "activity"] as const).map((t) => (
        <button
          key={t}
          type="button"
          onClick={() => {
            openTab(t);
          }}
        >
          {t}
        </button>
      ))}
      <button
        type="button"
        onClick={() => {
          openTab("members", { replace: true });
        }}
      >
        members by itself
      </button>
    </>
  );
}

/**
 * Renders Page in memory, at the last of entries, where each navigation
 * waits for gate.hold, when there is one, before it loads.
 */
function renderPage(entries: string[]) {
  const gate: { hold?: Promise<void> } = {};
  const root = createRootRoute();
  const page = createRoute({
    getParentRoute: () => root,
    path: "/",
    validateSearch: validatePageSearch,
    beforeLoad: () => gate.hold,
    component: Page,
  });
  const history = createMemoryHistory({ initialEntries: entries });
  const router = createRouter({ routeTree: root.addChildren([page]), history });
  render(<RouterProvider router={router} />);
  return { history, gate, router };
}

const shown = () => screen.findByRole("status");
const press = (name: string) => userEvent.click(screen.getByRole("button", { name }));

describe("useUrlTab", () => {
  it("opens a tab in a history entry of its own, and the first tab with no parameter", async () => {
    const { history } = renderPage(["/elsewhere", "/?tab=details"]);
    expect(await shown()).toHaveTextContent("details");
    const index = history.location.state.__TSR_index;

    await press("activity");
    await waitFor(() => {
      expect(history.location.search).toBe("?tab=activity");
    });
    expect(history.location.state.__TSR_index).toBe(index + 1);
    await press("members");
    await waitFor(() => {
      expect(history.location.search).toBe("");
    });
    expect(history.location.state.__TSR_index).toBe(index + 2);

    act(() => {
      history.back();
    });
    await waitFor(() => {
      expect(screen.getByRole("status")).toHaveTextContent("activity");
    });
  });

  it("opens the first tab for a ?tab= that names none, and drops it in place of its entry", async () => {
    const { history } = renderPage(["/elsewhere", "/?tab=nope"]);
    expect(await shown()).toHaveTextContent("members");
    const index = history.location.state.__TSR_index;
    await waitFor(() => {
      expect(history.location.search).toBe("");
    });
    expect(history.location.state.__TSR_index).toBe(index);
    expect(screen.getByRole("status")).toHaveTextContent("members");
  });

  it("changes the entry it's on for a tab the page opens by itself", async () => {
    const { history } = renderPage(["/elsewhere", "/?tab=details"]);
    expect(await shown()).toHaveTextContent("details");
    const index = history.location.state.__TSR_index;
    await press("members by itself");
    await waitFor(() => {
      expect(history.location.search).toBe("");
    });
    expect(history.location.state.__TSR_index).toBe(index);
    expect(screen.getByRole("status")).toHaveTextContent("members");
  });

  it("shows the tab opened from the click on, never the one before, while its navigation lands", async () => {
    const { history, gate, router } = renderPage(["/elsewhere", "/?tab=details"]);
    expect(await shown()).toHaveTextContent("details");
    let release = () => {};
    gate.hold = new Promise((resolve) => {
      release = resolve;
    });

    await press("activity");
    const from = rendered.lastIndexOf("activity");
    expect(from).toBeGreaterThanOrEqual(0);
    gate.hold = undefined;
    await act(async () => {
      release();
      await Promise.resolve();
    });
    // Once the router has resolved it, and what that set off has rendered.
    await waitFor(() => {
      expect(router.state.resolvedLocation?.searchStr).toBe("?tab=activity");
    });
    await act(async () => {});
    expect(history.location.search).toBe("?tab=activity");
    expect(screen.getByRole("status")).toHaveTextContent("activity");
    expect(rendered.slice(from)).not.toContain("details");
  });

  it("shows a tab at once, and gives way to Back pressed before its navigation settles", async () => {
    // Two entries on Details: Back from the second shows the same tab.
    const { history, gate } = renderPage(["/elsewhere", "/?tab=details", "/?tab=details"]);
    expect(await shown()).toHaveTextContent("details");
    let release = () => {};
    gate.hold = new Promise((resolve) => {
      release = resolve;
    });

    // The tab shows before its navigation has loaded.
    await press("activity");
    expect(screen.getByRole("status")).toHaveTextContent("activity");

    // Back overtakes it, and the URL's tab shows, though it hasn't changed.
    gate.hold = undefined;
    act(() => {
      history.back();
    });
    await waitFor(() => {
      expect(screen.getByRole("status")).toHaveTextContent("details");
    });
    expect(history.location.search).toBe("?tab=details");
    release();
    await act(() => Promise.resolve());
    expect(screen.getByRole("status")).toHaveTextContent("details");
  });
});

/** A page whose kind filter is its own, not one tab's: it stays as each tab opens. */
function FilteredPage() {
  const raw: Record<string, unknown> = useSearch({ strict: false });
  const search = validatePageSearch(raw);
  const kind = typeof raw.kind === "string" ? raw.kind : undefined;
  const [tab, openTab] = useUrlTab(search.tab, "members", { kind });
  return (
    <>
      <p role="status">{tab}</p>
      {(["members", "details"] as const).map((t) => (
        <button
          key={t}
          type="button"
          onClick={() => {
            openTab(t);
          }}
        >
          {t}
        </button>
      ))}
    </>
  );
}

describe("useUrlTab, with search to keep", () => {
  function renderFiltered(entries: string[]) {
    const root = createRootRoute();
    const page = createRoute({
      getParentRoute: () => root,
      path: "/",
      validateSearch: (search: Record<string, unknown>) => ({
        ...validatePageSearch(search),
        ...(typeof search.kind === "string" ? { kind: search.kind } : {}),
      }),
      component: FilteredPage,
    });
    const history = createMemoryHistory({ initialEntries: entries });
    const router = createRouter({ routeTree: root.addChildren([page]), history });
    render(<RouterProvider router={router} />);
    return { history };
  }

  it("keeps it as each tab opens, the first with no tab", async () => {
    const { history } = renderFiltered(["/?kind=claim"]);
    expect(await shown()).toHaveTextContent("members");
    await press("details");
    await waitFor(() => {
      expect(history.location.search).toBe("?tab=details&kind=claim");
    });
    await press("members");
    await waitFor(() => {
      expect(history.location.search).toBe("?kind=claim");
    });
  });

  it("keeps it when a ?tab= names none", async () => {
    const { history } = renderFiltered(["/elsewhere", "/?tab=nope&kind=claim"]);
    expect(await shown()).toHaveTextContent("members");
    await waitFor(() => {
      expect(history.location.search).toBe("?kind=claim");
    });
  });
});
