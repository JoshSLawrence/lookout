import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";

import type { PagedListFoot } from "../../usePagedList";
import { ListFoot } from "./ListFoot";

function foot(overrides: Partial<PagedListFoot> = {}): PagedListFoot {
  return {
    shown: 25,
    total: 9999,
    hasMore: true,
    next: 25,
    loading: false,
    showMore: vi.fn(),
    rows: 25,
    setRows: vi.fn(),
    announcement: "",
    footRef: () => undefined,
    ...overrides,
  };
}

describe("ListFoot", () => {
  it("says how many are shown of how many, and Show more names how many it adds", async () => {
    const f = foot();
    render(<ListFoot foot={f} />);
    expect(screen.getByText(/^Showing/)).toHaveTextContent("Showing 25 of 9,999");
    await userEvent.click(screen.getByRole("button", { name: "Show 25 more" }));
    expect(f.showMore).toHaveBeenCalledOnce();
    expect(screen.getByRole("combobox", { name: "Rows at a time" })).toHaveValue("25");
  });

  it("says all are shown, with no button but Rows at a time", () => {
    render(<ListFoot foot={foot({ shown: 40, total: 40, hasMore: false, rows: 50 })} />);
    expect(screen.getByText(/^Showing/)).toHaveTextContent("Showing all 40");
    expect(screen.queryByRole("button")).toBeNull();
    expect(screen.getByRole("combobox", { name: "Rows at a time" })).toHaveValue("50");
  });

  it("isn't there for a list of 25 or fewer", () => {
    const { container } = render(
      <ListFoot foot={foot({ shown: 25, total: 25, hasMore: false })} />,
    );
    expect(container).toBeEmptyDOMElement();
  });

  it("keeps the button's place while its page loads, and ignores presses", async () => {
    const f = foot({ loading: true });
    render(<ListFoot foot={f} />);
    const button = screen.getByRole("button", { name: "Loading…" });
    expect(button).toHaveAttribute("aria-busy", "true");
    // Focusable, so focus doesn't drop to the page.
    expect(button).not.toBeDisabled();
    await userEvent.click(button);
    expect(f.showMore).not.toHaveBeenCalled();
  });

  it("is the audit log's, with no total", () => {
    render(<ListFoot foot={foot({ total: undefined })} older />);
    expect(screen.getByText(/^Showing/)).toHaveTextContent("Showing 25, the newest");
    expect(screen.getByRole("button", { name: "Load 25 older" })).toBeInTheDocument();
  });

  it("asks for a new rows at a time, and only for one of the choices", async () => {
    const f = foot();
    render(<ListFoot foot={f} />);
    await userEvent.selectOptions(screen.getByRole("combobox", { name: "Rows at a time" }), "100");
    expect(f.setRows).toHaveBeenCalledWith(100);
    expect(screen.getAllByRole("option").map((o) => (o as HTMLOptionElement).value)).toEqual([
      "25",
      "50",
      "100",
    ]);
  });

  it("announces what it's told in a hidden status line", () => {
    render(<ListFoot foot={foot({ announcement: "25 more members shown." })} />);
    expect(screen.getByRole("status")).toHaveTextContent("25 more members shown.");
    expect(screen.getByRole("status")).toHaveClass("sr-only");
  });
});
