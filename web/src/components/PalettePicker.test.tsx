import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it } from "vitest";

import { paletteStorageKey } from "../palette";
import { PalettePicker } from "./PalettePicker";

const root = document.documentElement;

beforeEach(() => {
  localStorage.clear();
  delete root.dataset.palette;
});

describe("PalettePicker", () => {
  it("has a radio for each colour scheme, named and described, with the one shown chosen", () => {
    render(<PalettePicker />);
    const group = screen.getByRole("radiogroup", { name: "Colour scheme" });
    const tidewater = within(group).getByRole("radio", { name: "Tidewater Default" });
    expect(tidewater).toBeChecked();
    expect(tidewater).toHaveAccessibleDescription("Fog greys and a cold-sea blue.");
    const evergreen = within(group).getByRole("radio", { name: "Evergreen" });
    expect(evergreen).not.toBeChecked();
    expect(evergreen).toHaveAccessibleDescription("Fir green and fog.");
    expect(within(group).getByRole("radio", { name: "Dusk" })).toHaveAccessibleDescription(
      "Violet and indigo, after the sun has gone.",
    );
    expect(within(group).getByRole("radio", { name: "Sundown" })).toHaveAccessibleDescription(
      "Warm stone and a low sun.",
    );
    expect(within(group).getByRole("radio", { name: "Abyss" })).toHaveAccessibleDescription(
      "Sea foam and fathomless black.",
    );
    expect(within(group).getAllByRole("radio")).toHaveLength(5);
  });

  it("previews each, its mark too, in its own colours, hidden from assistive technology", () => {
    const { container } = render(<PalettePicker />);
    const previews = container.querySelectorAll("span[data-palette]");
    expect([...previews].map((p) => p.getAttribute("data-palette"))).toEqual([
      "tidewater",
      "evergreen",
      "dusk",
      "sundown",
      "abyss",
    ]);
    for (const preview of previews) expect(preview).toHaveAttribute("aria-hidden", "true");
    // Each with the mark in its own colours.
    expect(
      [...container.querySelectorAll("[data-testid='brand-mark']")].map((m) =>
        m.getAttribute("data-palette-mark"),
      ),
    ).toEqual(["tidewater", "evergreen", "dusk", "sundown", "abyss"]);
  });

  it("shows and stores a choice when it's chosen, with no Save", async () => {
    const { container } = render(<PalettePicker />);
    await userEvent.click(screen.getByRole("radio", { name: "Evergreen" }));
    expect(screen.getByRole("radio", { name: "Evergreen" })).toBeChecked();
    expect(root.dataset.palette).toBe("evergreen");
    expect(localStorage.getItem(paletteStorageKey)).toBe("evergreen");

    // Anywhere on its row: its line,
    await userEvent.click(screen.getByText("Fog greys and a cold-sea blue."));
    expect(screen.getByRole("radio", { name: "Tidewater Default" })).toBeChecked();
    expect(root.dataset.palette).toBeUndefined();
    expect(localStorage.getItem(paletteStorageKey)).toBeNull();

    // its preview,
    const preview = container.querySelector('span[data-palette="evergreen"]');
    if (!preview) throw new Error("Evergreen has no preview");
    await userEvent.click(preview);
    expect(screen.getByRole("radio", { name: "Evergreen" })).toBeChecked();
    expect(root.dataset.palette).toBe("evergreen");

    // and its label.
    await userEvent.click(screen.getByText("Tidewater"));
    expect(screen.getByRole("radio", { name: "Tidewater Default" })).toBeChecked();
  });

  it("shows the scheme the page already has", () => {
    root.dataset.palette = "evergreen";
    render(<PalettePicker />);
    expect(screen.getByRole("radio", { name: "Evergreen" })).toBeChecked();
  });
});
