import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { describe, expect, it, vi } from "vitest";

import { Switch } from "./Switch";

function Controlled({ start = false }: { start?: boolean }) {
  const [on, setOn] = useState(start);
  return <Switch label="Routine updates" checked={on} onCheckedChange={setOn} />;
}

describe("Switch", () => {
  it("is a switch named by its label, with its state written beside it", () => {
    render(<Controlled />);
    const sw = screen.getByRole("switch", { name: "Routine updates" });
    expect(sw).not.toBeChecked();
    expect(sw).toHaveAttribute("type", "button");
    // Colour isn't the only signal: the state is written too, for sight,
    // while the switch's own state is what a screen reader reads.
    expect(screen.getByText("Off")).toHaveAttribute("aria-hidden", "true");
  });

  it("turns on and off when pressed, or with Space or Enter", async () => {
    render(<Controlled />);
    const sw = screen.getByRole("switch", { name: "Routine updates" });
    await userEvent.click(sw);
    expect(sw).toBeChecked();
    expect(screen.getByText("On")).toBeInTheDocument();

    await userEvent.keyboard(" ");
    expect(sw).not.toBeChecked();
    await userEvent.keyboard("{Enter}");
    expect(sw).toBeChecked();
    // Pressing its label presses it too.
    await userEvent.click(screen.getByText("Routine updates"));
    expect(sw).not.toBeChecked();
  });

  it("can be reached by Tab, and shows a focus ring there", async () => {
    render(<Controlled />);
    await userEvent.tab();
    const sw = screen.getByRole("switch", { name: "Routine updates" });
    expect(sw).toHaveFocus();
    expect(sw.className).toContain("focus-visible:outline-ring");
  });

  it("can hide its label, keeping it as the switch's name", () => {
    render(
      <Switch label="Team digest from Payments" labelHidden checked onCheckedChange={vi.fn()} />,
    );
    expect(screen.getByRole("switch", { name: "Team digest from Payments" })).toBeChecked();
    expect(screen.queryByText("Team digest from Payments")).toBeNull();
  });

  it("can't be pressed or focused while disabled", async () => {
    const change = vi.fn();
    render(<Switch label="Team digest" checked disabled onCheckedChange={change} />);
    const sw = screen.getByRole("switch", { name: "Team digest" });
    expect(sw).toBeDisabled();
    await userEvent.click(sw);
    await userEvent.tab();
    expect(sw).not.toHaveFocus();
    expect(change).not.toHaveBeenCalled();
  });

  it("when locked, stays focusable and says why it can't change, in place of its state", async () => {
    const change = vi.fn();
    render(
      <Switch
        label="Needs attention"
        checked
        locked="Always on for this address"
        onCheckedChange={change}
      />,
    );
    const sw = screen.getByRole("switch", { name: "Needs attention" });
    expect(sw).toBeChecked();
    expect(sw).toHaveAttribute("aria-disabled", "true");
    expect(sw).toHaveAccessibleDescription("Always on for this address");
    expect(screen.queryByText("On")).toBeNull();

    await userEvent.tab();
    expect(sw).toHaveFocus();
    await userEvent.click(sw);
    await userEvent.keyboard(" ");
    expect(change).not.toHaveBeenCalled();
    expect(sw).toBeChecked();
  });
});
