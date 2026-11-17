import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";

import { Button } from "./Button";
import { ConfirmDialog, Dialog, DialogClose } from "./Dialog";
import { Field, Input } from "./Field";

function ClaimDialog() {
  return (
    <>
      <Button>Before</Button>
      <Dialog
        trigger={<Button variant="primary">Claim</Button>}
        title="Claim Payroll API"
        description="Your Team gets its expiry emails."
        footer={
          <>
            <DialogClose>
              <Button>Cancel</Button>
            </DialogClose>
            <Button variant="primary">Claim it</Button>
          </>
        }
      >
        <Field label="Reason">
          <Input />
        </Field>
      </Dialog>
    </>
  );
}

describe("Dialog", () => {
  it("opens with focus on its first field, titled and described", async () => {
    render(<ClaimDialog />);
    await userEvent.click(screen.getByRole("button", { name: "Claim" }));

    const dialog = screen.getByRole("dialog", { name: "Claim Payroll API" });
    expect(dialog).toHaveAccessibleDescription("Your Team gets its expiry emails.");
    expect(screen.getByRole("textbox", { name: "Reason" })).toHaveFocus();
  });

  it("traps focus inside it", async () => {
    render(<ClaimDialog />);
    await userEvent.click(screen.getByRole("button", { name: "Claim" }));
    const dialog = screen.getByRole("dialog");

    for (let i = 0; i < 5; i++) {
      await userEvent.tab();
      expect(dialog).toContainElement(document.activeElement as HTMLElement);
    }
    await userEvent.tab({ shift: true });
    expect(dialog).toContainElement(document.activeElement as HTMLElement);
  });

  it("closes on Escape and returns focus to what opened it", async () => {
    render(<ClaimDialog />);
    const trigger = screen.getByRole("button", { name: "Claim" });
    await userEvent.click(trigger);
    expect(screen.getByRole("dialog")).toBeInTheDocument();

    await userEvent.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(trigger).toHaveFocus();
  });

  it("closes from Cancel", async () => {
    render(<ClaimDialog />);
    await userEvent.click(screen.getByRole("button", { name: "Claim" }));
    await userEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });
});

describe("ConfirmDialog", () => {
  it("asks first, with focus on Cancel, then does it", async () => {
    const onConfirm = vi.fn();
    render(
      <ConfirmDialog
        label="Remove"
        confirmLabel="Remove Blake Member"
        description="Blake Member leaves every Team."
        onConfirm={onConfirm}
      />,
    );
    await userEvent.click(screen.getByRole("button", { name: "Remove" }));
    const dialog = screen.getByRole("dialog", { name: "Remove Blake Member?" });
    expect(dialog).toHaveAccessibleDescription("Blake Member leaves every Team.");
    expect(screen.getByRole("button", { name: "Cancel" })).toHaveFocus();
    expect(onConfirm).not.toHaveBeenCalled();

    await userEvent.click(screen.getByRole("button", { name: "Remove Blake Member" }));
    expect(onConfirm).toHaveBeenCalledOnce();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("does nothing when cancelled", async () => {
    const onConfirm = vi.fn();
    render(
      <ConfirmDialog
        label="Revoke"
        confirmLabel="Revoke Dana Invitee"
        description="Dana stops being a Platform operator."
        onConfirm={onConfirm}
      />,
    );
    await userEvent.click(screen.getByRole("button", { name: "Revoke" }));
    await userEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(onConfirm).not.toHaveBeenCalled();
    expect(screen.getByRole("button", { name: "Revoke" })).toHaveFocus();
  });
});
