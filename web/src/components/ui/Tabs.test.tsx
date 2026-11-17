import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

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
    expect(screen.getByRole("tab", { name: /^Members, ?4$/ })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(screen.getByRole("tabpanel")).toHaveTextContent("Four Team members.");
  });

  it("moves the selection with the arrow keys", async () => {
    render(<Tabs label="Team" tabs={tabs} />);
    await userEvent.tab();
    expect(screen.getByRole("tab", { name: /^Members, ?4$/ })).toHaveFocus();

    await userEvent.keyboard("{ArrowRight}");
    const apps = screen.getByRole("tab", { name: "App registrations" });
    expect(apps).toHaveFocus();
    expect(apps).toHaveAttribute("aria-selected", "true");
    expect(screen.getByRole("tabpanel")).toHaveTextContent("Twelve app registrations.");

    await userEvent.keyboard("{ArrowRight}{ArrowRight}");
    expect(screen.getByRole("tab", { name: /^Members, ?4$/ })).toHaveAttribute(
      "aria-selected",
      "true",
    );

    await userEvent.keyboard("{ArrowLeft}");
    expect(screen.getByRole("tab", { name: "Subscriptions" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(screen.getByRole("tabpanel")).toHaveTextContent("No Subscriptions.");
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
