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

/** A page of three tabs, Members first, and the open one's name. */
function Page() {
  const search: { tab?: PageTab } = useSearch({ strict: false });
  const [tab, openTab] = useUrlTab(search.tab, "members");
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
    validateSearch: (search: Record<string, unknown>): { tab?: PageTab } =>
      search.tab === "details" || search.tab === "activity" ? { tab: search.tab } : {},
    beforeLoad: () => gate.hold,
    component: Page,
  });
  const history = createMemoryHistory({ initialEntries: entries });
  const router = createRouter({ routeTree: root.addChildren([page]), history });
  render(<RouterProvider router={router} />);
  return { history, gate };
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
