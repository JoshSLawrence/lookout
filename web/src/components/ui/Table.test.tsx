import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { Cell, Expander, Table } from "./Table";

function Rows() {
  const [open, setOpen] = useState(false);
  return (
    <Table
      label="App registrations"
      head={[{ label: "Expand", hidden: true }, "Name", { label: "Client secrets", kind: "num" }]}
    >
      <tr>
        <Cell>
          <Expander
            expanded={open}
            onToggle={() => {
              setOpen(!open);
            }}
            label="the client secrets of Payroll API"
            controls="payroll-secrets"
          />
        </Cell>
        <Cell>Payroll API</Cell>
        <Cell num>3</Cell>
      </tr>
      {open && (
        <tr id="payroll-secrets">
          <Cell colSpan={3}>payroll-old</Cell>
        </tr>
      )}
    </Table>
  );
}

describe("Table", () => {
  it("renders its headings, with hidden ones still named", () => {
    render(<Rows />);
    expect(screen.getByRole("table", { name: "App registrations" })).toBeInTheDocument();
    expect(screen.getByRole("columnheader", { name: "Expand" })).toBeInTheDocument();
    expect(screen.getByRole("columnheader", { name: "Client secrets" })).toHaveClass("text-right");
    expect(screen.getByRole("cell", { name: "3" })).toHaveClass("tabular-nums");
  });

  it("always hides an actions column's heading, which still names the column", () => {
    render(
      <Table label="Vaults" head={["Name", { label: "Actions", kind: "actions" }]}>
        <tr />
      </Table>,
    );
    const heading = screen.getByRole("columnheader", { name: "Actions" });
    expect(heading).toHaveClass("text-right");
    expect(within(heading).getByText("Actions")).toHaveClass("sr-only");
    expect(screen.getByText("Name")).not.toHaveClass("sr-only");
  });
});

describe("Expander", () => {
  it("toggles aria-expanded and its label", async () => {
    render(<Rows />);
    const expander = screen.getByRole("button", { name: "Show the client secrets of Payroll API" });
    expect(expander).toHaveAttribute("aria-expanded", "false");
    expect(expander).toHaveAttribute("aria-controls", "payroll-secrets");
    expect(screen.queryByRole("cell", { name: "payroll-old" })).not.toBeInTheDocument();

    await userEvent.click(expander);
    expect(expander).toHaveAttribute("aria-expanded", "true");
    expect(expander).toHaveAccessibleName("Hide the client secrets of Payroll API");
    expect(screen.getByRole("cell", { name: "payroll-old" })).toBeInTheDocument();

    await userEvent.click(expander);
    expect(expander).toHaveAttribute("aria-expanded", "false");
    expect(expander).toHaveAccessibleName("Show the client secrets of Payroll API");
  });
});

describe("a Table wider than its container", () => {
  beforeEach(() => {
    // jsdom lays nothing out: every table overflows, and the observer
    // reports at once.
    vi.stubGlobal(
      "ResizeObserver",
      class {
        constructor(private readonly callback: () => void) {}
        observe() {
          this.callback();
        }
        disconnect() {
          // Nothing to stop.
        }
      },
    );
    vi.spyOn(HTMLElement.prototype, "scrollWidth", "get").mockReturnValue(600);
    vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(390);
  });
  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it("is a tab stop named by its label", async () => {
    render(
      <Table label="Email deliveries" head={["When"]}>
        <tr>
          <Cell>Today</Cell>
        </tr>
      </Table>,
    );
    const region = await screen.findByRole("region", { name: "Email deliveries" });
    expect(region).toHaveAttribute("tabindex", "0");
  });

  it("without a label, takes the name of the heading it sits under", async () => {
    render(
      <section>
        <h2>Platform audit log</h2>
        <Table head={["When"]}>
          <tr>
            <Cell>Today</Cell>
          </tr>
        </Table>
      </section>,
    );
    const region = await screen.findByRole("region", { name: "Platform audit log" });
    expect(region).toHaveAttribute("tabindex", "0");
  });
});
