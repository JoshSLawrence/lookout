import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { describe, expect, it } from "vitest";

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
