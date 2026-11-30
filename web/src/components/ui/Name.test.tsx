import { act, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { Name } from "./Name";

// jsdom lays nothing out, so each test says how tall a name's content is
// and how tall its box is. The browser's own behaviour, two lines and a
// string with no spaces breaking, is in e2e/components.spec.ts.

const long =
  "Fabrikam Enterprise Resource Planning Integration Service for the Image Resizer Consolidation Programme";

let contentHeight = 40;
let boxHeight = 40;
let resized: (() => void) | undefined;

beforeEach(() => {
  contentHeight = 40;
  boxHeight = 40;
  vi.spyOn(HTMLElement.prototype, "scrollHeight", "get").mockImplementation(() => contentHeight);
  vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockImplementation(() => boxHeight);
  vi.spyOn(HTMLElement.prototype, "scrollWidth", "get").mockReturnValue(200);
  vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(200);
  vi.stubGlobal(
    "ResizeObserver",
    class {
      constructor(private readonly callback: () => void) {}
      observe() {
        resized = this.callback;
      }
      disconnect() {
        resized = undefined;
      }
    },
  );
});
afterEach(() => {
  resized = undefined;
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("Name", () => {
  it("wraps to two lines, then ends in an ellipsis, by default", () => {
    render(<Name>{long}</Name>);
    const name = screen.getByText(long);
    expect(name).toHaveClass("line-clamp-2");
    expect(name).toHaveClass("whitespace-normal");
    // block would undo the clamp's display.
    expect(name).not.toHaveClass("block");
  });

  it("breaks a string with no spaces to fit its box", () => {
    render(<Name>contoso-payroll-api-client-secret-for-the-image-resizer-consolidation</Name>);
    expect(
      screen.getByText("contoso-payroll-api-client-secret-for-the-image-resizer-consolidation"),
    ).toHaveClass("[overflow-wrap:break-word]");
  });

  it("takes another limit for a name with a rule of its own", () => {
    contentHeight = 60;
    boxHeight = 20;
    render(<Name lines={1}>{long}</Name>);
    const name = screen.getByText(long);
    expect(name).toHaveClass("line-clamp-1");
    expect(name).not.toHaveClass("line-clamp-2");
    expect(name).toHaveAttribute("title", long);
  });

  it("has no title while it isn't cut", () => {
    render(<Name>Payments</Name>);
    expect(screen.getByText("Payments")).not.toHaveAttribute("title");
  });

  it("has the whole name in its title while it's cut", () => {
    contentHeight = 60;
    render(<Name>{long}</Name>);
    expect(screen.getByText(long)).toHaveAttribute("title", long);
  });

  it("is cut when a string with no spaces is wider than its box", () => {
    vi.spyOn(HTMLElement.prototype, "scrollWidth", "get").mockReturnValue(320);
    render(<Name>contoso-payroll-api-client-secret</Name>);
    expect(screen.getByText("contoso-payroll-api-client-secret")).toHaveAttribute(
      "title",
      "contoso-payroll-api-client-secret",
    );
  });

  it("gains and loses its title as its box changes size", () => {
    render(<Name>{long}</Name>);
    const name = screen.getByText(long);
    expect(name).not.toHaveAttribute("title");

    contentHeight = 60;
    act(() => {
      resized?.();
    });
    expect(name).toHaveAttribute("title", long);

    contentHeight = 40;
    act(() => {
      resized?.();
    });
    expect(name).not.toHaveAttribute("title");
  });

  it("measures again when the name changes", () => {
    const { rerender } = render(<Name>Payments</Name>);
    contentHeight = 60;
    rerender(<Name>{long}</Name>);
    expect(screen.getByText(long)).toHaveAttribute("title", long);
  });

  it("takes the title from a link inside it, which keeps its own accessible name", () => {
    contentHeight = 60;
    render(
      <Name>
        <a href="/o/contoso/teams/1">{long}</a>
      </Name>,
    );
    const link = screen.getByRole("link", { name: long });
    expect(link.parentElement).toHaveAttribute("title", long);
  });

  it("is whole, with no limit and no title, in a page's title", () => {
    contentHeight = 60;
    render(
      <h1>
        <Name whole>{long}</Name>
      </h1>,
    );
    const name = screen.getByText(long);
    expect(name).not.toHaveClass("line-clamp-2");
    expect(name).toHaveClass("[overflow-wrap:break-word]");
    expect(name).not.toHaveAttribute("title");
  });
});
