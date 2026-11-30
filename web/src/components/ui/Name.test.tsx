import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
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

// A browser's Range rectangles and layout, which jsdom doesn't have: each
// text's own width, the box's drawn width, and its computed width.
describe("Name, at the side, to a fraction of a pixel", () => {
  /** Each text's width, by its text. */
  let textWidths = new Map<string, number>();
  let drawnWidth = 96;

  beforeEach(() => {
    // Whole pixels say nothing is cut: the Ranges decide.
    vi.spyOn(HTMLElement.prototype, "scrollWidth", "get").mockReturnValue(96);
    vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(96);
    vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(
      () => ({ width: drawnWidth }) as DOMRect,
    );
    Object.defineProperty(Range.prototype, "getBoundingClientRect", {
      configurable: true,
      value(this: Range) {
        const width = textWidths.get(this.startContainer.textContent ?? "") ?? 0;
        return { left: 0, right: width, width };
      },
    });
    textWidths = new Map();
    drawnWidth = 96;
  });
  afterEach(() => {
    Reflect.deleteProperty(Range.prototype, "getBoundingClientRect");
  });

  /** A one-line linked name, laid out width px wide with padding px a side. */
  function link({ width = 96, padding = 0, srOnly = "", borderBox = false } = {}) {
    render(
      <Name lines={1}>
        <a
          href="/o/contoso/teams/1"
          style={{
            boxSizing: borderBox ? "border-box" : "content-box",
            width: `${String(width)}px`,
            paddingLeft: `${String(padding)}px`,
            paddingRight: `${String(padding)}px`,
          }}
        >
          Payments Platform
          {srOnly && <span className="sr-only">{srOnly}</span>}
        </a>
      </Name>,
    );
    return screen.getByRole("link").parentElement;
  }

  it("is cut when its text is wider than its box by 2/64px", () => {
    textWidths.set("Payments Platform", 96 + 2 / 64);
    expect(link()).toHaveAttribute("title", "Payments Platform");
  });

  it("is cut when its text is wider by 1/64px, as WebKit and Firefox draw an ellipsis for it", () => {
    textWidths.set("Payments Platform", 96 + 1 / 64);
    expect(link()).toHaveAttribute("title", "Payments Platform");
  });

  it("is cut when its text is wider by a fraction of 1/64px, as WebKit draws an ellipsis for it", () => {
    textWidths.set("Payments Platform", 96 + 0.3 / 64);
    expect(link()).toHaveAttribute("title", "Payments Platform");
  });

  it("isn't cut when its text is exactly as wide as its box", () => {
    textWidths.set("Payments Platform", 96);
    expect(link()).not.toHaveAttribute("title");
  });

  it("is cut when its text is wider by 2/128px on a display of twice the density", () => {
    vi.stubGlobal("devicePixelRatio", 2);
    textWidths.set("Payments Platform", 96 + 2 / 128);
    expect(link()).toHaveAttribute("title", "Payments Platform");
  });

  it("is cut when its text is wider by 1/128px on a display of twice the density", () => {
    vi.stubGlobal("devicePixelRatio", 2);
    textWidths.set("Payments Platform", 96 + 1 / 128);
    expect(link()).toHaveAttribute("title", "Payments Platform");
  });

  it("isn't cut when its text is exactly as wide on a display of twice the density", () => {
    vi.stubGlobal("devicePixelRatio", 2);
    textWidths.set("Payments Platform", 96);
    expect(link()).not.toHaveAttribute("title");
  });

  it("isn't cut when it exactly fits, though its computed width is a little over", () => {
    // Chromium writes 121.59375px as "121.594px", which is a little over.
    drawnWidth = 121.59375;
    textWidths.set("Payments Platform", 121.59375);
    expect(link({ width: 121.594 })).not.toHaveAttribute("title");
  });

  it("is cut when its text is wider by 1/64px, though its computed width is a little under", () => {
    // And 121.578125px as "121.578px", which is a little under.
    drawnWidth = 121.578125;
    textWidths.set("Payments Platform", 121.59375);
    expect(link({ width: 121.578 })).toHaveAttribute("title", "Payments Platform");
  });

  it("isn't cut when it exactly fits, though its computed width is a little under", () => {
    drawnWidth = 121.578125;
    textWidths.set("Payments Platform", 121.578125);
    expect(link({ width: 121.578 })).not.toHaveAttribute("title");
  });

  it("measures a border box, as Tailwind's preflight makes every element, less its padding", () => {
    // 103.5px wide with box-sizing: border-box and 4px of padding a side,
    // a whole number of layout units at 1x: 95.5px for the text, exactly.
    drawnWidth = 103.5;
    textWidths.set("Payments Platform", 95.5);
    expect(link({ width: 103.5, padding: 4, borderBox: true })).not.toHaveAttribute("title");
    cleanup();
    textWidths.set("Payments Platform", 95.5 + 1 / 64);
    expect(link({ width: 103.5, padding: 4, borderBox: true })).toHaveAttribute(
      "title",
      "Payments Platform",
    );
  });

  it("isn't cut when its padding is laid out a little narrower than it's specified, at a zoom such as 110%", () => {
    // 4px of padding a side laid out as 3.994px, at 1.1: a border box as
    // wide as its text and that padding, 103.488px, whose text looks
    // 0.012px, 0.84 of a layout unit, over the 95.488px its computed
    // padding leaves.
    vi.stubGlobal("devicePixelRatio", 1.1);
    drawnWidth = 103.488;
    textWidths.set("Payments Platform", 95.5);
    expect(link({ width: 103.488, padding: 4, borderBox: true })).not.toHaveAttribute("title");
  });

  it("is cut past a unit for each side whose padding isn't on whole layout units", () => {
    // At 1.1, 4px is 281.6 units: a unit, 1/70.4px, allowed a side.
    vi.stubGlobal("devicePixelRatio", 1.1);
    drawnWidth = 103.5;
    textWidths.set("Payments Platform", 95.5 + 1.9 / 70.4);
    expect(link({ width: 95.5, padding: 4 })).not.toHaveAttribute("title");
    cleanup();
    textWidths.set("Payments Platform", 95.5 + 2.1 / 70.4);
    expect(link({ width: 95.5, padding: 4 })).toHaveAttribute("title", "Payments Platform");
  });

  it("is cut two units over with padding on whole layout units, as Chromium draws an ellipsis there", () => {
    drawnWidth = 103.5;
    textWidths.set("Payments Platform", 95.5 + 2 / 64);
    expect(link({ width: 95.5, padding: 4 })).toHaveAttribute("title", "Payments Platform");
  });

  it("measures the box less its padding, at a fraction of a pixel", () => {
    // Laid out 95.5px wide inside 4px of padding a side.
    drawnWidth = 103.5;
    textWidths.set("Payments Platform", 95.6);
    expect(link({ width: 95.5, padding: 4 })).toHaveAttribute("title", "Payments Platform");
  });

  it("isn't cut when its padding leaves room for its text", () => {
    drawnWidth = 103.5;
    textWidths.set("Payments Platform", 95.4);
    expect(link({ width: 95.5, padding: 4 })).not.toHaveAttribute("title");
  });

  it("measures only the text that's seen, not words only a screen reader hears", () => {
    textWidths.set("Payments Platform", 95.5).set(", opens the Team’s page", 292.9);
    expect(link({ srOnly: ", opens the Team’s page" })).not.toHaveAttribute("title");
  });

  it("is cut by a fraction of a pixel with words only a screen reader hears, and they aren't in its title", () => {
    textWidths.set("Payments Platform", 96.3).set(", opens the Team’s page", 292.9);
    expect(link({ srOnly: ", opens the Team’s page" })).toHaveAttribute(
      "title",
      "Payments Platform",
    );
  });

  it("is cut by a fraction of 1/64px when it's drawn scaled, as a dialog is as it opens", () => {
    // scale(0.98), with no padding: laid out 96px, drawn 94.08px; its text
    // 0.3/64px wider, drawn.
    drawnWidth = 96 * 0.98;
    textWidths.set("Payments Platform", (96 + 0.3 / 64) * 0.98);
    expect(link()).toHaveAttribute("title", "Payments Platform");
  });

  it("isn't cut when it exactly fits drawn scaled", () => {
    drawnWidth = 96 * 0.98;
    textWidths.set("Payments Platform", 96 * 0.98);
    expect(link()).not.toHaveAttribute("title");
  });

  it("isn't cut when it's drawn scaled, as a dialog is as it opens", () => {
    // scale(0.98), with padding: laid out 95.5px inside 4px a side, so
    // 103.5px, and drawn at 101.43px; its text, drawn, exactly fits.
    drawnWidth = 103.5 * 0.98;
    textWidths.set("Payments Platform", 95.5 * 0.98);
    expect(link({ width: 95.5, padding: 4 })).not.toHaveAttribute("title");
  });

  it("is cut when it's drawn scaled and its text is wider", () => {
    drawnWidth = 103.5 * 0.98;
    textWidths.set("Payments Platform", 95.7 * 0.98);
    expect(link({ width: 95.5, padding: 4 })).toHaveAttribute("title", "Payments Platform");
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

it("measures again when the display's density changes, and watches the new one", () => {
  const listeners: (() => void)[] = [];
  const queries: string[] = [];
  const removed: string[] = [];
  vi.stubGlobal(
    "matchMedia",
    vi.fn((query: string) => {
      queries.push(query);
      return {
        addEventListener: (_: string, listener: () => void) => listeners.push(listener),
        removeEventListener: () => removed.push(query),
      };
    }),
  );
  const { unmount } = render(<Name>{long}</Name>);
  const name = screen.getByText(long);
  expect(name).not.toHaveAttribute("title");
  expect(queries).toEqual(["(resolution: 1dppx)"]);

  // Moved to a display of twice the density, where it no longer fits.
  vi.stubGlobal("devicePixelRatio", 2);
  contentHeight = 60;
  act(() => {
    listeners.at(-1)?.();
  });
  expect(name).toHaveAttribute("title", long);
  expect(queries).toEqual(["(resolution: 1dppx)", "(resolution: 2dppx)"]);
  // It stopped watching the old density for the new one, and stops
  // watching altogether when it's gone.
  expect(removed).toEqual(["(resolution: 1dppx)"]);
  unmount();
  expect(removed).toEqual(["(resolution: 1dppx)", "(resolution: 2dppx)"]);
});
