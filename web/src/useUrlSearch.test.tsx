import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  Outlet,
  RouterProvider,
} from "@tanstack/react-router";
import { act, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useEffect } from "react";
import { describe, expect, it } from "vitest";

import { useReplaceSearch } from "./useUrlSearch";

/** The page's useReplaceSearch, as it last rendered. */
const kept: { replaceSearch?: ReturnType<typeof useReplaceSearch> } = {};

function Page() {
  const replace = useReplaceSearch();
  useEffect(() => {
    kept.replaceSearch = replace;
  }, [replace]);
  return (
    <button
      type="button"
      onClick={() => {
        void replace({ q: "pay" });
      }}
    >
      filter
    </button>
  );
}

function renderPages() {
  const root = createRootRoute({ component: Outlet });
  const page = createRoute({ getParentRoute: () => root, path: "/", component: Page });
  const other = createRoute({
    getParentRoute: () => root,
    path: "/other",
    component: () => <p>Other</p>,
  });
  const history = createMemoryHistory({ initialEntries: ["/elsewhere", "/"] });
  const router = createRouter({ routeTree: root.addChildren([page, other]), history });
  render(<RouterProvider router={router} />);
  return { history };
}

describe("useReplaceSearch", () => {
  it("changes the entry it's on, and opens none", async () => {
    const { history } = renderPages();
    await userEvent.click(await screen.findByRole("button", { name: "filter" }));
    const index = history.location.state.__TSR_index;
    await waitFor(() => {
      expect(history.location.search).toBe("?q=pay");
    });
    expect(history.location.state.__TSR_index).toBe(index);
  });

  it("changes nothing once the URL is another page's", async () => {
    const { history } = renderPages();
    await screen.findByRole("button", { name: "filter" });
    const fromThePage = kept.replaceSearch;
    expect(fromThePage).toBeDefined();
    act(() => {
      history.push("/other");
    });
    expect(await screen.findByText("Other")).toBeInTheDocument();
    await act(async () => {
      await fromThePage?.({ q: "pay" });
    });
    expect(history.location.pathname).toBe("/other");
    expect(history.location.search).toBe("");
  });

  describe("with ignoreBlocker, while a Back waits on a settings form's question", () => {
    /** Puts the browser on another entry than the router shows, as a held Back does. */
    function browserOn(index: number | undefined) {
      window.history.replaceState(index === undefined ? null : { __TSR_index: index }, "");
    }

    it("waits until the browser is back on the page's entry, then cleans up", async () => {
      const { history } = renderPages();
      await screen.findByRole("button", { name: "filter" });
      const index = history.location.state.__TSR_index;
      browserOn(index - 1);
      let done = false;
      void kept.replaceSearch?.({ q: "pay" }, { ignoreBlocker: true }).then(() => {
        done = true;
      });
      // Nothing yet: the entry the browser is on isn't the page's.
      await act(() => new Promise((r) => setTimeout(r, 20)));
      expect(history.location.search).toBe("");
      expect(done).toBe(false);

      // Keep editing brings the browser back.
      browserOn(index);
      act(() => {
        window.dispatchEvent(new PopStateEvent("popstate"));
      });
      await waitFor(() => {
        expect(history.location.search).toBe("?q=pay");
      });
      expect(done).toBe(true);
      expect(history.location.state.__TSR_index).toBe(index);
      browserOn(undefined);
    });

    it("drops the clean-up if the page is left", async () => {
      const { history } = renderPages();
      await screen.findByRole("button", { name: "filter" });
      const index = history.location.state.__TSR_index;
      browserOn(index - 1);
      let done = false;
      void kept.replaceSearch?.({ q: "pay" }, { ignoreBlocker: true }).then(() => {
        done = true;
      });
      // Discard changes lets the Back through.
      act(() => {
        history.push("/other");
      });
      expect(await screen.findByText("Other")).toBeInTheDocument();
      await waitFor(() => {
        expect(done).toBe(true);
      });
      expect(history.location.pathname).toBe("/other");
      expect(history.location.search).toBe("");
      browserOn(undefined);
    });
  });
});
