import { render, screen } from "@testing-library/react";
import { Plus } from "lucide-react";
import { describe, expect, it } from "vitest";

import { Button } from "./Button";

describe("Button", () => {
  it("is a plain button by default", () => {
    render(<Button>Save</Button>);
    const button = screen.getByRole("button", { name: "Save" });
    expect(button).toHaveAttribute("type", "button");
    expect(button).not.toHaveAttribute("aria-busy");
    expect(button).toBeEnabled();
  });

  it("while loading, sets aria-busy, shows its loading label and can't be pressed", () => {
    const { rerender } = render(
      <Button variant="primary" icon={Plus} loading={false} loadingLabel="Claiming…">
        Claim
      </Button>,
    );
    const button = screen.getByRole("button", { name: "Claim" });
    expect(button).not.toHaveAttribute("aria-busy");

    rerender(
      <Button variant="primary" icon={Plus} loading loadingLabel="Claiming…">
        Claim
      </Button>,
    );
    expect(button).toHaveAttribute("aria-busy", "true");
    expect(button).toHaveAccessibleName("Claiming…");
    expect(button).toBeDisabled();
  });

  it("keeps its width while loading: both labels stay laid out in one cell", () => {
    const { rerender } = render(
      <Button loading={false} loadingLabel="Claiming…">
        Claim
      </Button>,
    );
    const button = screen.getByRole("button");
    const layers = () => [...button.querySelectorAll(":scope > span > span")];

    // Idle: the loading layer is there already, holding its room, but hidden.
    expect(layers()).toHaveLength(2);
    expect(layers()[0]).toHaveTextContent("Claim");
    expect(layers()[1]).toHaveClass("invisible");
    expect(layers()[1]).toHaveTextContent("Claiming…");

    // Loading: the idle layer stays, hidden, so the width doesn't change.
    rerender(
      <Button loading loadingLabel="Claiming…">
        Claim
      </Button>,
    );
    expect(layers()).toHaveLength(2);
    expect(layers()[0]).toHaveClass("invisible");
    expect(layers()[0]).toHaveTextContent("Claim");
    expect(layers()[1]).not.toHaveClass("invisible");
    for (const layer of layers()) {
      expect(layer).toHaveClass("col-start-1", "row-start-1");
    }
  });

  it("with keepFocus, stays focused while loading, marked aria-disabled", () => {
    const { rerender } = render(
      <Button loading={false} keepFocus loadingLabel="Exporting…">
        Export
      </Button>,
    );
    const button = screen.getByRole("button", { name: "Export" });
    button.focus();
    rerender(
      <Button loading keepFocus loadingLabel="Exporting…">
        Export
      </Button>,
    );
    expect(button).toBeEnabled();
    expect(button).toHaveFocus();
    expect(button).toHaveAttribute("aria-disabled", "true");
    expect(button).toHaveAttribute("aria-busy", "true");
  });

  it("is a square icon button when it has only an icon", () => {
    render(<Button icon={Plus} aria-label="Add" size="sm" />);
    expect(screen.getByRole("button", { name: "Add" })).toHaveClass("w-7");
  });
});
