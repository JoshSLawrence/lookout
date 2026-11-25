import { render, screen, within } from "@testing-library/react";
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
