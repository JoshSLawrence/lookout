import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { SelectionBar } from "./SelectionBar";

// The bar's own width, as useWidth measures it: jsdom lays nothing out.
const width = vi.hoisted(() => ({ px: 0 }));
vi.mock("../../useWidth", () => ({ useWidth: () => width.px }));

function bar(labels: string[]) {
  const clicked: string[] = [];
  render(
    <SelectionBar
      stick={false}
      status={() => <p>886 app registrations</p>}
      words={{ count: 3, before: "", after: " selected" }}
      label="Actions for the selected app registrations"
      actions={labels.map((label) => ({
        label,
        danger: label.startsWith("Clean up"),
        onClick: () => {
          clicked.push(label);
        },
      }))}
      onSelectAll={() => undefined}
      onClear={() => undefined}
    />,
  );
  return {
    clicked,
    toolbar: screen.getByRole("toolbar", { name: "Actions for the selected app registrations" }),
  };
}

const three = ["Claim…", "Request…", "Clean up expired…"];

describe("SelectionBar's actions by its width (bulk-actions.md §11.2)", () => {
  beforeEach(() => {
    width.px = 0;
  });

  it("shows every action where it's wide, or not measured yet", () => {
    for (const px of [0, 900]) {
      width.px = px;
      const { toolbar } = bar(three);
      expect(
        within(toolbar)
          .getAllByRole("button")
          .map((b) => b.textContent),
      ).toEqual(["Clear", ...three]);
      document.body.innerHTML = "";
    }
  });

  it("keeps two actions as buttons below 640px", () => {
    width.px = 390;
    const { toolbar } = bar(["Claim…", "Clean up expired…"]);
    expect(within(toolbar).queryByRole("button", { name: "More" })).not.toBeInTheDocument();
  });

  it("puts more than two behind More below 640px, the one that deletes last", async () => {
    width.px = 390;
    const { toolbar, clicked } = bar(three);
    expect(
      within(toolbar)
        .getAllByRole("button")
        .map((b) => b.textContent),
    ).toEqual(["Clear", "Claim…", "More"]);
    // More is one of the toolbar's buttons, by the arrow keys.
    await userEvent.click(within(toolbar).getByRole("button", { name: "Claim…" }));
    await userEvent.keyboard("{ArrowRight}");
    expect(within(toolbar).getByRole("button", { name: "More" })).toHaveFocus();
    await userEvent.keyboard("{Enter}");
    const menu = await screen.findByRole("menu", {
      name: "More actions for the selected app registrations",
    });
    expect(
      within(menu)
        .getAllByRole("menuitem")
        .map((m) => m.textContent),
    ).toEqual(["Request…", "Clean up expired…"]);
    await userEvent.click(within(menu).getByRole("menuitem", { name: "Request…" }));
    expect(clicked).toEqual(["Claim…", "Request…"]);
  });
});
