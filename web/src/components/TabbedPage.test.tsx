import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { expect, it } from "vitest";

import { PageAction, TabbedPage } from "./TabbedPage";

function Page({ open }: { open: "vaults" | "settings" }) {
  return (
    <TabbedPage
      title="Key Vaults"
      tabs={
        <>
          <a href="#vaults">Vaults</a>
          <a href="#settings">Settings</a>
        </>
      }
    >
      {open === "vaults" ? (
        <>
          <PageAction>
            <button type="button">Register a vault</button>
          </PageAction>
          <p>Three vaults</p>
        </>
      ) : (
        <p>The settings</p>
      )}
    </TabbedPage>
  );
}

it("shows the open tab's action in the page's header, over the tabs", () => {
  const { rerender } = render(<Page open="vaults" />);
  const header = screen.getByRole("heading", { level: 1, name: "Key Vaults" }).closest("header");
  if (!header) throw new Error("no header");
  expect(within(header).getByRole("button", { name: "Register a vault" })).toBeVisible();
  expect(
    within(screen.getByRole("navigation", { name: "Key Vaults" })).getAllByRole("link"),
  ).toHaveLength(2);

  rerender(<Page open="settings" />);
  expect(screen.getByText("The settings")).toBeVisible();
  expect(screen.queryByRole("button")).toBeNull();
});

function LocalPage() {
  const [open, setOpen] = useState("bindings");
  return (
    <TabbedPage
      title="Payroll API"
      actions={<button type="button">Release</button>}
      notices={<p>Deleted in Entra</p>}
      open={open}
      onOpen={setOpen}
      tabs={[
        {
          value: "bindings",
          label: "Rotation bindings",
          count: 3,
          content: (
            <>
              <PageAction>
                <button type="button">Create a Rotation binding</button>
              </PageAction>
              <label>
                Search <input />
              </label>
            </>
          ),
        },
        { value: "details", label: "Details", content: <p>The details</p> },
      ]}
    />
  );
}

it("shows the open tab's action before the page's own, when its tabs are one route's", async () => {
  render(<LocalPage />);
  const header = screen.getByRole("heading", { level: 1, name: "Payroll API" }).closest("header");
  if (!header) throw new Error("no header");
  const buttons = () =>
    within(header)
      .getAllByRole("button")
      .map((b) => b.textContent);
  expect(buttons()).toEqual(["Create a Rotation binding", "Release"]);
  expect(screen.getByRole("tablist", { name: "Payroll API" })).toBeVisible();
  await userEvent.type(screen.getByLabelText("Search"), "payroll");

  await userEvent.click(screen.getByRole("tab", { name: "Details" }));
  expect(buttons()).toEqual(["Release"]);
  expect(screen.getByText("The details")).toBeVisible();

  // A panel keeps its state meanwhile.
  await userEvent.click(screen.getByRole("tab", { name: "Rotation bindings, 3" }));
  expect(buttons()).toEqual(["Create a Rotation binding", "Release"]);
  expect(screen.getByLabelText("Search")).toHaveValue("payroll");
});

it("shows its notices between its header and its tabs, whichever is open", async () => {
  render(<LocalPage />);
  const notice = screen.getByText("Deleted in Entra");
  const tabs = screen.getByRole("tablist");
  const heading = screen.getByRole("heading", { level: 1 });
  expect(heading.compareDocumentPosition(notice)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
  expect(notice.compareDocumentPosition(tabs)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
  await userEvent.click(screen.getByRole("tab", { name: "Details" }));
  expect(notice).toBeVisible();
});
