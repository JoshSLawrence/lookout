import { fireEvent, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { describe, expect, it, vi } from "vitest";

import { Button } from "./Button";
import { Combobox, type ComboboxOption } from "./Combobox";
import { Dialog } from "./Dialog";

const teams: ComboboxOption[] = [
  "Billing",
  "Identity",
  "Partner Payments",
  "Payments",
  "Platform",
].map((label, i) => ({ id: `t${String(i)}`, label }));
const payments = teams[3] as ComboboxOption;

/**
 * A Combobox over teams, as TeamSearch uses it: choose one, whose text
 * changing clears the choice, or clearOnPick, which lists what's chosen
 * after it. It lists every Team with nothing typed or the choice
 * untouched, else those whose name contains the text.
 */
function Teams({
  initial,
  clearOnPick = false,
  busy = false,
  onClaim,
}: {
  initial?: ComboboxOption;
  clearOnPick?: boolean;
  busy?: boolean;
  /** Shows a Claim button, disabled until an option is chosen, as the Claim dialog's verb is. */
  onClaim?: () => void;
}) {
  const [chosen, setChosen] = useState(initial);
  const [added, setAdded] = useState<string[]>([]);
  const [text, setText] = useState(initial?.label ?? "");
  const [open, setOpen] = useState(false);
  const picked = !clearOnPick && chosen !== undefined;
  const q = text.trim().toLowerCase();
  const options =
    picked || q === "" ? teams : teams.filter((t) => t.label.toLowerCase().includes(q));
  return (
    <>
      <Combobox
        label="Team"
        value={text}
        onValueChange={(t) => {
          setText(t);
          if (!clearOnPick) setChosen(undefined);
        }}
        options={options}
        chosenId={chosen?.id}
        picked={picked}
        onPick={(o) => {
          if (clearOnPick) {
            setAdded([...added, o.label]);
            setText("");
          } else {
            setChosen(o);
            setText(o.label);
          }
        }}
        clearOnPick={clearOnPick}
        open={open}
        onOpenChange={setOpen}
        busy={busy}
        message={options.length === 0 ? `No Teams match “${text.trim()}”.` : undefined}
        footer={options.length > 3 ? "More match." : undefined}
        announcement={`${String(options.length)} Teams match.`}
        showLabel="Show Teams"
      />
      <p data-testid="chosen">{clearOnPick ? added.join(", ") : (chosen?.label ?? "none")}</p>
      <Button>After</Button>
      {onClaim && (
        <Button disabled={chosen === undefined} onClick={onClaim}>
          Claim
        </Button>
      )}
    </>
  );
}

/** The form around it, which counts its submissions. */
function InForm(props: Parameters<typeof Teams>[0] & { onSubmit: () => void }) {
  const { onSubmit, ...rest } = props;
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        onSubmit();
      }}
    >
      <Teams {...rest} />
    </form>
  );
}

const combobox = () => screen.getByRole("combobox", { name: "Team" });
const chosen = () => screen.getByTestId("chosen").textContent;
const optionNames = () =>
  within(screen.getByRole("listbox", { name: "Team" }))
    .getAllByRole("option")
    .map((o) => o.textContent);
const highlighted = () => {
  const id = combobox().getAttribute("aria-activedescendant");
  return id === null ? null : document.getElementById(id)?.textContent;
};

describe("Combobox", () => {
  it("doesn't open on focus, and opens on typing, the first result highlighted", async () => {
    render(<Teams />);
    await userEvent.click(combobox());
    expect(combobox()).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByRole("listbox")).toBeNull();

    await userEvent.type(combobox(), "pay");
    expect(combobox()).toHaveAttribute("aria-expanded", "true");
    expect(optionNames()).toEqual(["Partner Payments", "Payments"]);
    expect(highlighted()).toBe("Partner Payments");

    // Moving the highlight, then typing, highlights the first again.
    await userEvent.keyboard("{ArrowDown}");
    expect(highlighted()).toBe("Payments");
    await userEvent.type(combobox(), "m");
    expect(highlighted()).toBe("Partner Payments");
    // Its controls name the listbox, and the live region says the result.
    expect(combobox()).toHaveAttribute("aria-controls", screen.getByRole("listbox").id);
    expect(screen.getByText("2 Teams match.")).toBeInTheDocument();
  });

  it("opens on ↓ with the chosen option highlighted, and on ↑ with the last", async () => {
    render(<Teams initial={payments} />);
    await userEvent.click(combobox());
    await userEvent.keyboard("{ArrowDown}");
    expect(optionNames()).toEqual(teams.map((t) => t.label));
    expect(highlighted()).toBe("Payments");
    // Only the chosen option is selected.
    expect(screen.getByRole("option", { name: "Payments" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(screen.getByRole("option", { name: "Billing" })).toHaveAttribute(
      "aria-selected",
      "false",
    );

    // ↓ and ↑ move, and stop at either end.
    await userEvent.keyboard("{ArrowDown}{ArrowDown}{ArrowDown}");
    expect(highlighted()).toBe("Platform");
    await userEvent.keyboard("{ArrowUp}{ArrowUp}{ArrowUp}{ArrowUp}{ArrowUp}{ArrowUp}");
    expect(highlighted()).toBe("Billing");

    await userEvent.keyboard("{Escape}");
    expect(combobox()).toHaveAttribute("aria-expanded", "false");
    await userEvent.keyboard("{ArrowUp}");
    expect(highlighted()).toBe("Platform");
  });

  it("opens with nothing chosen on ↓ with the first highlighted, and from the chevron", async () => {
    render(<Teams />);
    await userEvent.click(combobox());
    await userEvent.keyboard("{ArrowDown}");
    expect(highlighted()).toBe("Billing");
    await userEvent.keyboard("{Escape}");

    // The chevron isn't a tab stop, and focus stays in the input.
    const chevron = screen.getByRole("button", { name: "Show Teams" });
    expect(chevron).toHaveAttribute("tabindex", "-1");
    await userEvent.click(chevron);
    expect(combobox()).toHaveAttribute("aria-expanded", "true");
    expect(chevron).toHaveAttribute("aria-expanded", "true");
    expect(combobox()).toHaveFocus();
    await userEvent.click(chevron);
    expect(combobox()).toHaveAttribute("aria-expanded", "false");
  });

  it("chooses on Enter, never submitting the form, and keeps focus", async () => {
    const onSubmit = vi.fn();
    render(<InForm onSubmit={onSubmit} />);
    await userEvent.click(combobox());
    // Closed, Enter does nothing.
    await userEvent.keyboard("{Enter}");
    expect(onSubmit).not.toHaveBeenCalled();

    await userEvent.type(combobox(), "pay{ArrowDown}{Enter}");
    expect(chosen()).toBe("Payments");
    expect(combobox()).toHaveValue("Payments");
    expect(combobox()).toHaveAttribute("aria-expanded", "false");
    expect(combobox()).toHaveAttribute("data-picked");
    expect(combobox()).toHaveFocus();
    await userEvent.keyboard("{Enter}");
    expect(onSubmit).not.toHaveBeenCalled();
  });

  it("does nothing on Enter while the options are loading", async () => {
    render(<Teams busy />);
    await userEvent.type(combobox(), "pay");
    expect(screen.getByRole("listbox")).toHaveAttribute("aria-busy", "true");
    await userEvent.keyboard("{Enter}");
    expect(chosen()).toBe("none");
    expect(combobox()).toHaveAttribute("aria-expanded", "true");
  });

  it("doesn't choose on an Enter that confirms IME composition", async () => {
    render(<Teams />);
    await userEvent.type(combobox(), "pay");
    fireEvent.keyDown(combobox(), { key: "Enter", isComposing: true });
    fireEvent.keyDown(combobox(), { key: "Enter", keyCode: 229 });
    expect(chosen()).toBe("none");
  });

  it("closes on Escape, then clears text that isn't the choice", async () => {
    render(<Teams />);
    await userEvent.type(combobox(), "pay");
    await userEvent.keyboard("{Escape}");
    expect(combobox()).toHaveAttribute("aria-expanded", "false");
    expect(combobox()).toHaveValue("pay");
    await userEvent.keyboard("{Escape}");
    expect(combobox()).toHaveValue("");
  });

  it("chooses on a click, keeping focus in the input", async () => {
    render(<Teams />);
    await userEvent.type(combobox(), "iden");
    await userEvent.click(screen.getByRole("option", { name: "Identity" }));
    expect(chosen()).toBe("Identity");
    expect(combobox()).toHaveFocus();
    expect(screen.queryByRole("listbox")).toBeNull();
  });

  it("clears the choice once its text changes, and on emptying, closing the list", async () => {
    render(<Teams initial={payments} />);
    await userEvent.click(combobox());
    await userEvent.type(combobox(), "{Backspace}");
    expect(chosen()).toBe("none");
    expect(combobox()).not.toHaveAttribute("data-picked");
    await userEvent.clear(combobox());
    expect(combobox()).toHaveAttribute("aria-expanded", "false");
  });

  it("selects the chosen option's name on focus, so typing replaces it", async () => {
    render(<Teams initial={payments} />);
    await userEvent.click(combobox());
    const input = combobox() as HTMLInputElement;
    expect([input.selectionStart, input.selectionEnd]).toEqual([0, "Payments".length]);
    await userEvent.keyboard("bil");
    expect(combobox()).toHaveValue("bil");
    expect(optionNames()).toEqual(["Billing"]);
  });

  it("moves on with Tab without choosing, closing the list", async () => {
    render(<Teams />);
    await userEvent.type(combobox(), "bill");
    expect(highlighted()).toBe("Billing");
    await userEvent.tab();
    expect(screen.getByRole("button", { name: "After" })).toHaveFocus();
    expect(screen.queryByRole("listbox")).toBeNull();
    expect(chosen()).toBe("none");
  });

  it("chooses an exact name as focus leaves, and clears any other text", async () => {
    render(<Teams />);
    await userEvent.type(combobox(), "  payments ");
    await userEvent.tab();
    expect(chosen()).toBe("Payments");
    expect(combobox()).toHaveValue("Payments");

    await userEvent.clear(combobox());
    await userEvent.type(combobox(), "pay");
    await userEvent.tab();
    expect(chosen()).toBe("none");
    expect(combobox()).toHaveValue("");
  });

  it("chooses an exact name on a press elsewhere, so the press works on what that enables", async () => {
    const onClaim = vi.fn();
    render(<Teams onClaim={onClaim} />);
    await userEvent.type(combobox(), "payments");
    expect(screen.getByRole("button", { name: "Claim" })).toBeDisabled();
    // One click, as the press comes before focus leaves.
    await userEvent.click(screen.getByRole("button", { name: "Claim" }));
    expect(chosen()).toBe("Payments");
    expect(onClaim).toHaveBeenCalledOnce();
    expect(screen.getByRole("button", { name: "Claim" })).toHaveFocus();
  });

  it("chooses nothing on a press in its own list or on its chevron, but what's pressed", async () => {
    render(<Teams />);
    await userEvent.type(combobox(), "payments");
    expect(optionNames()).toEqual(["Partner Payments", "Payments"]);
    await userEvent.click(screen.getByRole("option", { name: "Partner Payments" }));
    expect(chosen()).toBe("Partner Payments");
    await userEvent.clear(combobox());
    await userEvent.type(combobox(), "billing");
    await userEvent.click(screen.getByRole("button", { name: "Show Teams" }));
    expect(chosen()).toBe("none");
    expect(combobox()).toHaveFocus();
  });

  it("with clearOnPick, empties the input on choosing, and clears text as focus leaves", async () => {
    render(<Teams clearOnPick />);
    await userEvent.type(combobox(), "pay{Enter}");
    expect(chosen()).toBe("Partner Payments");
    expect(combobox()).toHaveValue("");
    expect(combobox()).toHaveFocus();
    expect(combobox()).not.toHaveAttribute("data-picked");
    await userEvent.type(combobox(), "Billing");
    await userEvent.tab();
    expect(combobox()).toHaveValue("");
    expect(chosen()).toBe("Partner Payments");
  });

  it("says when nothing matches, with no options, and says when more match than are shown", async () => {
    render(<Teams />);
    await userEvent.type(combobox(), "zebra");
    expect(screen.getByText("No Teams match “zebra”.")).toBeVisible();
    expect(screen.queryByRole("listbox")).toBeNull();
    expect(combobox()).toHaveAttribute("aria-expanded", "false");

    await userEvent.clear(combobox());
    await userEvent.keyboard("{ArrowDown}");
    // The line isn't an option.
    const more = screen.getByText("More match.");
    expect(screen.getByRole("listbox")).not.toContainElement(more);
  });
});

describe("Combobox in a Dialog", () => {
  function InDialog({ initial }: { initial?: ComboboxOption }) {
    return (
      <Dialog open title="Claim the app registration" subject="Payroll API">
        <Teams {...(initial ? { initial } : {})} />
      </Dialog>
    );
  }

  it("leaves Escape to the dialog while its text is the choice", async () => {
    const onOpenChange = vi.fn();
    render(
      <Dialog open onOpenChange={onOpenChange} title="Claim the app registration">
        <Teams initial={payments} />
      </Dialog>,
    );
    expect(combobox()).toHaveFocus();
    // The list open takes the first Escape.
    await userEvent.keyboard("{ArrowDown}");
    await userEvent.keyboard("{Escape}");
    expect(combobox()).toHaveAttribute("aria-expanded", "false");
    expect(onOpenChange).not.toHaveBeenCalled();
    // Then the dialog takes it, and the choice stays.
    await userEvent.keyboard("{Escape}");
    expect(onOpenChange).toHaveBeenCalledWith(false);
    expect(chosen()).toBe("Payments");
  });

  it("clears text that isn't the choice before the dialog takes Escape", async () => {
    const onOpenChange = vi.fn();
    render(
      <Dialog open onOpenChange={onOpenChange} title="Claim the app registration">
        <Teams />
      </Dialog>,
    );
    await userEvent.type(combobox(), "zebra");
    // The popover says nothing matches, and the first Escape closes it.
    await userEvent.keyboard("{Escape}");
    expect(screen.queryByText("No Teams match “zebra”.")).toBeNull();
    expect(onOpenChange).not.toHaveBeenCalled();
    await userEvent.keyboard("{Escape}");
    expect(combobox()).toHaveValue("");
    expect(onOpenChange).not.toHaveBeenCalled();
    await userEvent.keyboard("{Escape}");
    expect(onOpenChange).toHaveBeenCalledWith(false);
  });

  it("puts its list in the dialog, outside the part that scrolls", async () => {
    render(<InDialog />);
    await userEvent.type(combobox(), "pay");
    const dialog = screen.getByRole("dialog", { name: "Claim the app registration Payroll API" });
    const listbox = screen.getByRole("listbox", { name: "Team" });
    expect(dialog).toContainElement(listbox);
    const scrolling = dialog.firstElementChild as HTMLElement;
    expect(scrolling).toHaveClass("overflow-y-auto");
    expect(scrolling).not.toContainElement(listbox);
  });
});
