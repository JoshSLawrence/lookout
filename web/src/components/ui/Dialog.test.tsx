import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useRef, useState } from "react";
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

  it("names its subject on the title's second line, inside the heading", () => {
    render(
      <Dialog
        open
        title="Claim the app registration"
        subject="Contoso authentication"
        description="Your Team gets its expiry emails."
      />,
    );
    const dialog = screen.getByRole("dialog", {
      name: "Claim the app registration Contoso authentication",
    });
    expect(dialog).toHaveAccessibleDescription("Your Team gets its expiry emails.");
    expect(screen.getByText("Contoso authentication").closest("h2")).toHaveTextContent(
      "Claim the app registration Contoso authentication",
    );
  });

  it("keeps its form's submit to itself, inside a form of the page's", async () => {
    const dialogSubmit = vi.fn();
    const pageSubmit = vi.fn();
    render(
      // A settings form with a Dialog inside it in React's tree, as the
      // Notifications page's Send now is: the Dialog's portal puts it
      // outside in the DOM, but React carries its submit up regardless.
      <form
        aria-label="Settings"
        onSubmit={(e) => {
          e.preventDefault();
          pageSubmit();
        }}
      >
        <Dialog
          trigger={<Button>Send now</Button>}
          title="Send it now"
          form={{ label: "Send it now", onSubmit: dialogSubmit }}
          footer={
            <Button type="submit" variant="primary">
              Send
            </Button>
          }
        >
          <Field label="Note">
            <Input />
          </Field>
        </Dialog>
      </form>,
    );
    await userEvent.click(screen.getByRole("button", { name: "Send now" }));
    await userEvent.type(screen.getByRole("textbox", { name: "Note" }), "now{Enter}");
    await userEvent.click(screen.getByRole("button", { name: "Send" }));
    expect(dialogSubmit).toHaveBeenCalledTimes(2);
    expect(pageSubmit).not.toHaveBeenCalled();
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

  it("empties a search box with text on Escape, and closes on the next", async () => {
    render(
      <Dialog trigger={<Button>Teams</Button>} title="Teams">
        <Input type="search" aria-label="Search Teams" defaultValue="" />
      </Dialog>,
    );
    const trigger = screen.getByRole("button", { name: "Teams" });
    await userEvent.click(trigger);
    const search = screen.getByRole("searchbox", { name: "Search Teams" });
    await userEvent.type(search, "pay");

    // The dialog leaves that Escape to the box: a SearchBox empties itself
    // on it, as a browser's own search input does.
    await userEvent.keyboard("{Escape}");
    expect(screen.getByRole("dialog", { name: "Teams" })).toBeInTheDocument();

    // Empty, Escape is the dialog's.
    await userEvent.clear(search);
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

  it("stays above its backdrop when something moves the body's children", async () => {
    // As a password manager's autofill button does, beside a field that has
    // focus: it stays the body's last child by moving whatever is added
    // after it to just before it, one at a time.
    const button = document.createElement("div");
    document.body.append(button);
    const keepLast = new MutationObserver(() => {
      const last = document.body.lastElementChild;
      if (last !== null && last !== button) document.body.insertBefore(last, button);
    });
    keepLast.observe(document.body, { childList: true });
    try {
      render(<ClaimDialog />);
      await userEvent.click(screen.getByRole("button", { name: "Claim" }));
      const dialog = screen.getByRole("dialog", { name: "Claim Payroll API" });
      // The backdrop and the dialog have the same z-index, so the later in
      // the body is painted on top.
      const backdrop = document.querySelector(".bg-scrim");
      expect(backdrop).not.toBeNull();
      expect(backdrop?.compareDocumentPosition(dialog)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
    } finally {
      keepLast.disconnect();
      button.remove();
    }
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

  it("once confirmed, moves focus to its section's heading, as the trigger goes", async () => {
    function Members() {
      const [members, setMembers] = useState(["Blake Member", "Dana Invitee"]);
      return (
        <main>
          <h1>Contoso</h1>
          <section>
            <h2>Members</h2>
            <ul>
              {members.map((m) => (
                <li key={m}>
                  {m}
                  <ConfirmDialog
                    label="Remove"
                    triggerLabel={`Remove ${m}…`}
                    confirmLabel={`Remove ${m}`}
                    description={`${m} leaves every Team.`}
                    onConfirm={() => {
                      setMembers((ms) => ms.filter((x) => x !== m));
                    }}
                  />
                </li>
              ))}
            </ul>
          </section>
        </main>
      );
    }
    render(<Members />);
    await userEvent.click(screen.getByRole("button", { name: "Remove Blake Member…" }));
    await userEvent.click(screen.getByRole("button", { name: "Remove Blake Member" }));

    expect(screen.queryByText("Blake Member")).not.toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Members" })).toHaveFocus();
    expect(document.body).not.toHaveFocus();
  });

  it("once confirmed, moves focus off a trigger the action disables", async () => {
    function Revoke() {
      const [busy, setBusy] = useState(false);
      return (
        <section>
          <h2>Platform operators</h2>
          <ConfirmDialog
            label="Revoke"
            confirmLabel="Revoke Dana Invitee"
            description="Dana stops being a Platform operator."
            disabled={busy}
            onConfirm={() => {
              setBusy(true);
            }}
          />
        </section>
      );
    }
    render(<Revoke />);
    await userEvent.click(screen.getByRole("button", { name: "Revoke" }));
    await userEvent.click(screen.getByRole("button", { name: "Revoke Dana Invitee" }));
    expect(screen.getByRole("button", { name: "Revoke" })).toBeDisabled();
    expect(screen.getByRole("heading", { name: "Platform operators" })).toHaveFocus();
  });

  it("once confirmed, leaves focus where the action moved it before the dialog was gone", async () => {
    function Members() {
      const [members, setMembers] = useState(["Blake Member", "Dana Invitee"]);
      const after = useRef<HTMLButtonElement>(null);
      return (
        <section>
          <h2>Members</h2>
          <ul>
            {members.map((m) => (
              <li key={m}>
                {m}
                <ConfirmDialog
                  label="Remove"
                  triggerLabel={`Remove ${m}…`}
                  confirmLabel={`Remove ${m}`}
                  description={`${m} leaves every Team.`}
                  onConfirm={() => {
                    setMembers((ms) => ms.filter((x) => x !== m));
                    // Done at once, before the dialog's focus returns.
                    setTimeout(() => after.current?.focus(), 0);
                  }}
                />
              </li>
            ))}
          </ul>
          <button ref={after} type="button">
            Invite
          </button>
        </section>
      );
    }
    render(<Members />);
    await userEvent.click(screen.getByRole("button", { name: "Remove Blake Member…" }));
    await userEvent.click(screen.getByRole("button", { name: "Remove Blake Member" }));
    await waitFor(() => {
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    });
    // Its own timer, which returns focus, is next.
    await new Promise((resolve) => setTimeout(resolve, 10));
    expect(screen.getByRole("button", { name: "Invite" })).toHaveFocus();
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
