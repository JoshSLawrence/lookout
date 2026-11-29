import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { edgeFade } from "./edgeFade";
import { Tabs } from "./Tabs";

const tabs = [
  { value: "members", label: "Members", count: 4, content: <p>Four Team members.</p> },
  { value: "apps", label: "App registrations", content: <p>Twelve app registrations.</p> },
  { value: "subs", label: "Subscriptions", content: <p>No Subscriptions.</p> },
];

describe("Tabs", () => {
  it("shows the first tab's panel", () => {
    render(<Tabs label="Team" tabs={tabs} />);
    expect(screen.getByRole("tablist", { name: "Team" })).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "Members, 4" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(screen.getByRole("tabpanel")).toHaveTextContent("Four Team members.");
  });

  it("moves focus with the arrow keys, and opens a tab with Enter or Space", async () => {
    const onValueChange = vi.fn();
    render(<Tabs label="Team" tabs={tabs} onValueChange={onValueChange} />);
    await userEvent.tab();
    const members = screen.getByRole("tab", { name: "Members, 4" });
    expect(members).toHaveFocus();

    // Passing a tab only moves focus: its panel isn't shown, or asked for.
    await userEvent.keyboard("{ArrowRight}");
    const apps = screen.getByRole("tab", { name: "App registrations" });
    expect(apps).toHaveFocus();
    expect(apps).toHaveAttribute("aria-selected", "false");
    expect(members).toHaveAttribute("aria-selected", "true");
    expect(screen.getByRole("tabpanel")).toHaveTextContent("Four Team members.");
    await userEvent.keyboard("{ArrowRight}{ArrowRight}");
    expect(members).toHaveFocus();
    await userEvent.keyboard("{ArrowLeft}");
    const subs = screen.getByRole("tab", { name: "Subscriptions" });
    expect(subs).toHaveFocus();
    expect(onValueChange).not.toHaveBeenCalled();

    await userEvent.keyboard("{Enter}");
    expect(subs).toHaveAttribute("aria-selected", "true");
    expect(screen.getByRole("tabpanel")).toHaveTextContent("No Subscriptions.");
    expect(onValueChange).toHaveBeenCalledExactlyOnceWith("subs");

    await userEvent.keyboard("{Home}");
    expect(members).toHaveFocus();
    await userEvent.keyboard(" ");
    expect(members).toHaveAttribute("aria-selected", "true");
    expect(screen.getByRole("tabpanel")).toHaveTextContent("Four Team members.");
    expect(onValueChange).toHaveBeenLastCalledWith("members");
  });

  it("brings Shift+Tab back to the open tab, not the one the arrows left focus on", async () => {
    render(<Tabs label="Team" tabs={tabs} />);
    await userEvent.tab();
    const members = screen.getByRole("tab", { name: "Members, 4" });
    expect(members).toHaveFocus();
    await userEvent.keyboard("{ArrowRight}{ArrowRight}");
    expect(screen.getByRole("tab", { name: "Subscriptions" })).toHaveFocus();
    await userEvent.tab();
    expect(screen.getByRole("tabpanel")).toHaveFocus();
    await userEvent.tab({ shift: true });
    expect(members).toHaveFocus();
    // The arrows still move from there.
    await userEvent.keyboard("{ArrowRight}");
    expect(screen.getByRole("tab", { name: "App registrations" })).toHaveFocus();
  });

  it("brings Shift+Tab back to the open tab from a tab left of it, too", async () => {
    render(<Tabs label="Team" tabs={tabs} defaultValue="subs" />);
    await userEvent.tab();
    const subs = screen.getByRole("tab", { name: "Subscriptions" });
    expect(subs).toHaveFocus();
    await userEvent.keyboard("{Home}");
    expect(screen.getByRole("tab", { name: "Members, 4" })).toHaveFocus();
    await userEvent.tab();
    expect(screen.getByRole("tabpanel")).toHaveTextContent("No Subscriptions.");
    expect(screen.getByRole("tabpanel")).toHaveFocus();
    await userEvent.tab({ shift: true });
    expect(subs).toHaveFocus();
  });

  it("goes on to the open panel with Tab from any tab, and leaves the row with Shift+Tab", async () => {
    render(
      <>
        <button type="button">Before</button>
        <Tabs label="Team" tabs={tabs} defaultValue="subs" />
      </>,
    );
    await userEvent.tab();
    await userEvent.tab();
    expect(screen.getByRole("tab", { name: "Subscriptions" })).toHaveFocus();
    // A tab left of the open one, then Tab: the open panel, not the open tab.
    await userEvent.keyboard("{Home}");
    expect(screen.getByRole("tab", { name: "Members, 4" })).toHaveFocus();
    await userEvent.tab();
    expect(screen.getByRole("tabpanel")).toHaveFocus();

    // Back in, another tab that isn't open, then Shift+Tab: out of the row.
    await userEvent.tab({ shift: true });
    await userEvent.keyboard("{Home}{ArrowRight}");
    expect(screen.getByRole("tab", { name: "App registrations" })).toHaveFocus();
    await userEvent.tab({ shift: true });
    expect(screen.getByRole("button", { name: "Before" })).toHaveFocus();
  });

  it("leaves the row with Shift+Tab from a tab right of the open one", async () => {
    render(
      <>
        <button type="button">Before</button>
        <Tabs label="Team" tabs={tabs} />
      </>,
    );
    await userEvent.tab();
    await userEvent.tab();
    expect(screen.getByRole("tab", { name: "Members, 4" })).toHaveFocus();
    await userEvent.keyboard("{End}");
    expect(screen.getByRole("tab", { name: "Subscriptions" })).toHaveFocus();
    await userEvent.tab({ shift: true });
    expect(screen.getByRole("button", { name: "Before" })).toHaveFocus();
  });

  it("opens and focuses a tab clicked while focus is outside the row", async () => {
    const onValueChange = vi.fn();
    function Controlled() {
      const [value, setValue] = useState("members");
      return (
        <Tabs
          label="Team"
          tabs={tabs}
          value={value}
          onValueChange={(v) => {
            onValueChange(v);
            setValue(v);
          }}
        />
      );
    }
    render(
      <>
        <button type="button">Before</button>
        <Tabs label="Uncontrolled" tabs={tabs} />
        <Controlled />
      </>,
    );
    for (const row of ["Uncontrolled", "Team"]) {
      const before = screen.getByRole("button", { name: "Before" });
      before.focus();
      const tablist = within(screen.getByRole("tablist", { name: row }));
      const apps = tablist.getByRole("tab", { name: "App registrations" });
      // Focus never goes to the tab that was open, not even on its way.
      const onMembers = vi.fn();
      tablist.getByRole("tab", { name: "Members, 4" }).addEventListener("focus", onMembers);
      // Pointer down, focus, then click, in the order a browser has them.
      await userEvent.click(apps);
      expect(apps).toHaveAttribute("aria-selected", "true");
      expect(apps).toHaveFocus();
      expect(onMembers).not.toHaveBeenCalled();
    }
    expect(onValueChange).toHaveBeenCalledExactlyOnceWith("apps");
  });

  it("keeps focus on a clicked tab whose value arrives after focus does, as a URL's can", async () => {
    // Like a tab in the URL: the value changes only after the navigation,
    // in a later task, so the clicked tab isn't open yet when it takes focus.
    function Late() {
      const [value, setValue] = useState("members");
      return (
        <Tabs
          label="Team"
          tabs={tabs}
          value={value}
          onValueChange={(v) => {
            setTimeout(() => {
              setValue(v);
            }, 0);
          }}
        />
      );
    }
    render(
      <>
        <button type="button">Before</button>
        <Late />
      </>,
    );
    screen.getByRole("button", { name: "Before" }).focus();
    const apps = screen.getByRole("tab", { name: "App registrations" });
    // Focus never goes to the tab that was open, not even on its way.
    const members = screen.getByRole("tab", { name: "Members, 4" });
    const onMembers = vi.fn();
    members.addEventListener("focus", onMembers);
    await userEvent.click(apps);
    await waitFor(() => {
      expect(apps).toHaveAttribute("aria-selected", "true");
    });
    expect(apps).toHaveFocus();
    expect(onMembers).not.toHaveBeenCalled();
  });

  it("keeps every panel mounted, hiding all but the selected one", async () => {
    render(<Tabs label="Team" tabs={tabs} />);
    for (const tab of screen.getAllByRole("tab")) {
      const panel = document.getElementById(tab.getAttribute("aria-controls") ?? "");
      expect(panel).toHaveAttribute("role", "tabpanel");
      if (tab.getAttribute("aria-selected") === "true") {
        expect(panel).toBeVisible();
      } else {
        expect(panel).not.toBeVisible();
      }
    }

    await userEvent.click(screen.getByRole("tab", { name: "Subscriptions" }));
    const members = screen.getByRole("tab", { name: /^Members/ });
    const membersPanel = document.getElementById(members.getAttribute("aria-controls") ?? "");
    expect(membersPanel).toHaveTextContent("Four Team members.");
    expect(membersPanel).not.toBeVisible();
  });

  it("selects a tab on click", async () => {
    render(<Tabs label="Team" tabs={tabs} />);
    await userEvent.click(screen.getByRole("tab", { name: "Subscriptions" }));
    expect(screen.getByRole("tabpanel")).toHaveTextContent("No Subscriptions.");
  });
});

describe("a tab row wider than the page", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it("fades out at the end with tabs hidden past it, and at both ends once scrolled", () => {
    // jsdom lays nothing out, so the row reports its size as a phone's.
    vi.stubGlobal(
      "ResizeObserver",
      class {
        constructor(private readonly callback: () => void) {}
        observe() {
          this.callback();
        }
        disconnect() {
          // Nothing to stop.
        }
      },
    );
    vi.spyOn(HTMLElement.prototype, "scrollWidth", "get").mockReturnValue(425);
    vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(358);
    render(<Tabs label="Team" tabs={tabs} />);
    const list = screen.getByRole("tablist", { name: "Team" });
    expect(list).toHaveAttribute("data-hidden-edges", "end");
    expect(list.style.maskImage).toBe(edgeFade("end")?.maskImage);

    list.scrollLeft = 30;
    fireEvent.scroll(list);
    expect(list).toHaveAttribute("data-hidden-edges", "both");
    list.scrollLeft = 67;
    fireEvent.scroll(list);
    expect(list).toHaveAttribute("data-hidden-edges", "start");
  });

  it("doesn't fade a row that fits", () => {
    render(<Tabs label="Team" tabs={tabs} />);
    const list = screen.getByRole("tablist", { name: "Team" });
    expect(list).not.toHaveAttribute("data-hidden-edges");
    expect(list.style.maskImage).toBe("");
    expect(edgeFade(undefined)).toBeUndefined();
  });
});

describe("a tab that takes focus", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("is brought fully into view, as the arrow keys move to it", async () => {
    const shown: { name: string | null; options: unknown }[] = [];
    vi.spyOn(Element.prototype, "scrollIntoView").mockImplementation(function (
      this: Element,
      options?: boolean | ScrollIntoViewOptions,
    ) {
      shown.push({ name: this.textContent, options });
    });
    render(<Tabs label="Team" tabs={tabs} />);
    await userEvent.tab();
    await userEvent.keyboard("{ArrowRight}{ArrowRight}");
    expect(screen.getByRole("tab", { name: "Subscriptions" })).toHaveFocus();
    expect(shown.at(-1)).toEqual({
      name: "Subscriptions",
      options: { inline: "nearest", block: "nearest" },
    });
  });
});
