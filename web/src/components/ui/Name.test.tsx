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

// A browser's Range rectangles and layout, which jsdom doesn't have: the
// text's own width, and the box's drawn and laid-out widths.
describe("Name, at the side, to a fraction of a pixel", () => {
  let textWidth = 0;
  let drawnWidth = 96;
  let layoutWidth = 96;

  beforeEach(() => {
    // Whole pixels say nothing is cut: the Range decides.
    vi.spyOn(HTMLElement.prototype, "scrollWidth", "get").mockReturnValue(96);
    vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(96);
    vi.spyOn(HTMLElement.prototype, "offsetWidth", "get").mockImplementation(() => layoutWidth);
    vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(
      () => ({ width: drawnWidth }) as DOMRect,
    );
    Object.defineProperty(Range.prototype, "getBoundingClientRect", {
      configurable: true,
      value: () => ({ width: textWidth }),
    });
    drawnWidth = 96;
    layoutWidth = 96;
  });
  afterEach(() => {
    Reflect.deleteProperty(Range.prototype, "getBoundingClientRect");
  });

  function link(padding = 0) {
    render(
      <Name lines={1}>
        <a
          href="/o/contoso/teams/1"
          style={{ paddingLeft: `${String(padding)}px`, paddingRight: `${String(padding)}px` }}
        >
          Payments Platform
        </a>
      </Name>,
    );
    return screen.getByRole("link").parentElement;
  }

  it("is cut when its text is wider than its box by more than 1/64px", () => {
    textWidth = 96.1;
    expect(link()).toHaveAttribute("title", "Payments Platform");
  });

  it("isn't cut when its text is wider by less than 1/64px, a rounding", () => {
    textWidth = 96.01;
    expect(link()).not.toHaveAttribute("title");
  });

  it("measures the box less its padding", () => {
    drawnWidth = 104;
    layoutWidth = 104;
    textWidth = 96.1;
    expect(link(4)).toHaveAttribute("title", "Payments Platform");
  });

  it("isn't cut when its padding leaves room for its text", () => {
    drawnWidth = 104;
    layoutWidth = 104;
    textWidth = 95.9;
    expect(link(4)).not.toHaveAttribute("title");
  });

  it("isn't cut by text far wider than its box, such as a screen reader's, placed outside", () => {
    textWidth = 292.9;
    expect(link()).not.toHaveAttribute("title");
  });

  it("isn't cut when it's drawn scaled, as a dialog is as it opens", () => {
    // scale(0.98): drawn at 94.08px, laid out at 96px, its text exactly fits.
    drawnWidth = 94.08;
    layoutWidth = 96;
    textWidth = 94.08;
    expect(link()).not.toHaveAttribute("title");
  });
});

it("leaves words only a screen reader hears out of its title", () => {
  vi.spyOn(HTMLElement.prototype, "scrollHeight", "get").mockReturnValue(60);
  vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockReturnValue(40);
  render(
    <Name>
      <a href="/o/contoso/teams/1">
        {long}
        <span className="sr-only">, opens the Team</span>
      </a>
    </Name>,
  );
  expect(screen.getByRole("link").parentElement).toHaveAttribute("title", long);
});
