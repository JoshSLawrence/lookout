import { act, render, screen, waitFor } from "@testing-library/react";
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
let observersMade = 0;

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
      constructor(private readonly callback: () => void) {
        observersMade++;
      }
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
  observersMade = 0;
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
    expect(name).toHaveClass("truncate");
    expect(name).not.toHaveClass("line-clamp-2");
    expect(name).toHaveAttribute("title", long);
  });

  it("cuts the box around a Fragment of text and links, and measures the box", () => {
    contentHeight = 60;
    render(
      <Name>
        <>
          <a href="/o/contoso/key-vaults/1">contoso-prod</a> / test-secret
        </>
      </Name>,
    );
    const box = screen.getByRole("link", { name: "contoso-prod" }).parentElement;
    expect(box).toHaveClass("line-clamp-2");
    expect(box).not.toHaveClass("*:line-clamp-2");
    expect(box).toHaveAttribute("title", "contoso-prod / test-secret");
  });

  it("cuts the box around a Fragment of two elements, not each of them", () => {
    render(
      <Name>
        <>
          <a href="/o/contoso/key-vaults/1">contoso-prod</a>
          <a href="/o/contoso/bindings/1">test-secret</a>
        </>
      </Name>,
    );
    const box = screen.getByRole("link", { name: "contoso-prod" }).parentElement;
    expect(box).toHaveClass("line-clamp-2");
    expect(box).not.toHaveClass("*:line-clamp-2");
  });

  it("cuts the box around a component that renders text", () => {
    function Plain() {
      return long;
    }
    contentHeight = 60;
    render(
      <Name>
        <Plain />
      </Name>,
    );
    const box = screen.getByText(long);
    expect(box).toHaveClass("line-clamp-2");
    expect(box).toHaveAttribute("title", long);
  });

  it("cuts the box when its link turns into text, and the link when it turns back", () => {
    const { rerender } = render(
      <Name>
        <a href="/o/contoso/teams/1">Payments</a>
      </Name>,
    );
    const box = () => screen.getByText("Payments").closest("[data-name]");
    expect(box()).toHaveClass("*:line-clamp-2");
    rerender(<Name>Payments</Name>);
    expect(box()).toHaveClass("line-clamp-2");
    expect(box()).not.toHaveClass("*:line-clamp-2");
    rerender(
      <Name>
        <a href="/o/contoso/teams/1">Payments</a>
      </Name>,
    );
    expect(box()).toHaveClass("*:line-clamp-2");
    expect(box()).not.toHaveClass("line-clamp-2");
  });

  it("cuts one line where it runs out of room, without wrapping", () => {
    render(<Name lines={1}>{long}</Name>);
    const name = screen.getByText(long);
    expect(name).toHaveClass("truncate");
    expect(name).not.toHaveClass("whitespace-normal");
  });

  it("makes the one element inside it as wide as its text, up to the box's width", () => {
    render(
      <Name>
        <a href="/o/contoso/teams/1">Payments</a>
      </Name>,
    );
    const box = screen.getByRole("link", { name: "Payments" }).parentElement;
    expect(box).toHaveClass("*:w-fit");
    expect(box).toHaveClass("*:max-w-full");
  });

  it("breaks anywhere, for a table cell with a width of its own to keep", () => {
    render(<Name anywhere>contoso_payroll_api</Name>);
    const name = screen.getByText("contoso_payroll_api");
    expect(name).toHaveClass("[overflow-wrap:anywhere]");
    expect(name).not.toHaveClass("[overflow-wrap:break-word]");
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

  it("is cut at the side by a pixel, and has its title then", () => {
    vi.spyOn(HTMLElement.prototype, "scrollWidth", "get").mockReturnValue(201);
    render(<Name lines={1}>{long}</Name>);
    expect(screen.getByText(long)).toHaveAttribute("title", long);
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

  it("measures again when the name changes", async () => {
    const { rerender } = render(<Name>Payments</Name>);
    contentHeight = 60;
    rerender(<Name>{long}</Name>);
    await waitFor(() => {
      expect(screen.getByText(long)).toHaveAttribute("title", long);
    });
  });

  it("doesn't start measuring again when its parent renders again", () => {
    const { rerender } = render(<Name>Payments</Name>);
    rerender(<Name>Payments</Name>);
    rerender(<Name>Payments</Name>);
    expect(observersMade).toBe(1);
  });

  it("disconnects its observers when it's unmounted", () => {
    const observed = vi.spyOn(MutationObserver.prototype, "observe");
    const disconnected = vi.spyOn(MutationObserver.prototype, "disconnect");
    const { unmount } = render(<Name>{long}</Name>);
    expect(resized).toBeDefined();
    // One watches what the box holds, the other the name's text.
    expect(observed.mock.contexts).toHaveLength(2);
    unmount();
    expect(resized).toBeUndefined();
    for (const observer of observed.mock.contexts) {
      expect(disconnected.mock.contexts).toContain(observer);
    }
  });

  it("cuts a link inside it, not the box around it, so the link's focus ring isn't clipped", () => {
    contentHeight = 60;
    render(
      <Name>
        <a href="/o/contoso/teams/1">{long}</a>
      </Name>,
    );
    const link = screen.getByRole("link", { name: long });
    const box = link.parentElement;
    expect(box).toHaveClass("*:line-clamp-2");
    expect(box).not.toHaveClass("line-clamp-2");
    // The whole name is in the box's title, which the link's hover shows.
    expect(box).toHaveAttribute("title", long);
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

it("leaves words only a screen reader hears, and an icon's, out of its title", () => {
  vi.spyOn(HTMLElement.prototype, "scrollHeight", "get").mockReturnValue(60);
  vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockReturnValue(40);
  render(
    <Name>
      <a href="/o/contoso/teams/1">
        <svg aria-hidden>
          <title>Team</title>
        </svg>
        {long}
        <span className="sr-only">, opens the Team</span>
      </a>
    </Name>,
  );
  expect(screen.getByRole("link").parentElement).toHaveAttribute("title", long);
});
