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
import { describe, expect, it } from "vitest";

import { useEntryOpen } from "./useEntryOpen";

/** A row that opens and closes, as a list's does. */
function Row({ name }: { name: string }) {
  const [open, setOpen] = useEntryOpen(name);
  return (
    <button
      type="button"
      aria-expanded={open}
      onClick={() => {
        setOpen(!open);
      }}
    >
      {name}
    </button>
  );
}

function List() {
  return (
    <>
      <Row name="Payroll" />
      <Row name="Billing" />
    </>
  );
}

/** Another page, whose row has the same name as one of the list's. */
function Other() {
  return <Row name="Payroll" />;
}

function renderPages() {
  const root = createRootRoute({ component: Outlet });
  const list = createRoute({ getParentRoute: () => root, path: "/", component: List });
  const other = createRoute({ getParentRoute: () => root, path: "/other", component: Other });
  const history = createMemoryHistory({ initialEntries: ["/"] });
  const router = createRouter({ routeTree: root.addChildren([list, other]), history });
  render(<RouterProvider router={router} />);
  return { history };
}

const row = (name: string) => screen.getByRole("button", { name });

describe("useEntryOpen", () => {
  it("opens on Back and Forward what was open when the entry was left, and nothing on another page", async () => {
    const { history } = renderPages();
    await userEvent.click(await screen.findByRole("button", { name: "Payroll" }));
    expect(row("Payroll")).toHaveAttribute("aria-expanded", "true");
    expect(row("Billing")).toHaveAttribute("aria-expanded", "false");

    act(() => {
      history.push("/other");
    });
    await waitFor(() => {
      expect(screen.queryByRole("button", { name: "Billing" })).toBeNull();
    });
    // The same name on another page is another row.
    expect(row("Payroll")).toHaveAttribute("aria-expanded", "false");

    act(() => {
      history.back();
    });
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "Billing" })).toBeInTheDocument();
    });
    expect(row("Payroll")).toHaveAttribute("aria-expanded", "true");
    expect(row("Billing")).toHaveAttribute("aria-expanded", "false");

    act(() => {
      history.forward();
    });
    await waitFor(() => {
      expect(screen.queryByRole("button", { name: "Billing" })).toBeNull();
    });
    expect(row("Payroll")).toHaveAttribute("aria-expanded", "false");
  });

  it("leaves open what's open when a filter changes the entry, and keeps it with the new one", async () => {
    const { history } = renderPages();
    await userEvent.click(await screen.findByRole("button", { name: "Billing" }));
    // As a filter does: the same page, in place of its entry.
    act(() => {
      history.replace("/?q=pay");
    });
    await waitFor(() => {
      expect(history.location.search).toBe("?q=pay");
    });
    expect(row("Billing")).toHaveAttribute("aria-expanded", "true");

    act(() => {
      history.push("/other");
    });
    await waitFor(() => {
      expect(screen.queryByRole("button", { name: "Billing" })).toBeNull();
    });
    act(() => {
      history.back();
    });
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "Billing" })).toHaveAttribute(
        "aria-expanded",
        "true",
      );
    });
  });
});
