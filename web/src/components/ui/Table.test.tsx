import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { Cell, Expander, Row, Table } from "./Table";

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

describe("a Table's container", () => {
  // Words only a screen reader hears (sr-only) are placed absolutely: a box
  // that isn't positioned doesn't clip them, and they widen the page.
  it("is positioned, so what's placed absolutely inside it is clipped by it, stacked or not", () => {
    for (const stack of [false, true]) {
      const { unmount } = render(
        <Table label="Teams" head={["Team"]} stack={stack}>
          <tr>
            <Cell>
              Payments<span className="sr-only">, 9 of 60 active</span>
            </Cell>
          </tr>
        </Table>,
      );
      const box = screen.getByRole("table").parentElement;
      expect(box).toHaveClass("relative", "overflow-x-auto");
      unmount();
    }
  });
});

describe("a numeric column's heading", () => {
  function headings(head: Parameters<typeof Table>[0]["head"]) {
    render(
      <Table label="Your Teams" head={head}>
        <tr />
      </Table>,
    );
    return screen.getAllByRole("columnheader");
  }

  /** A heading's parts that don't break, as their text. */
  const halves = (th: HTMLElement | undefined) =>
    [...(th?.querySelectorAll(".whitespace-nowrap") ?? [])].map((h) => h.textContent);

  // It wraps to two lines rather than widening the table (direction.md §3,
  // Tables): two halves that don't break, split where the longer is shortest.
  it("wraps between two halves that don't break, so it's two lines at most", () => {
    const [team, expiring, apps] = headings([
      "Team",
      { label: "Expiring in 30 days, unmanaged", kind: "num" },
      { label: "App registrations", kind: "num" },
    ]);
    expect(team).toHaveClass("whitespace-nowrap");
    expect(expiring).not.toHaveClass("whitespace-nowrap");
    expect(halves(expiring)).toEqual(["Expiring in 30", "days, unmanaged"]);
    expect(halves(apps)).toEqual(["App", "registrations"]);
    // Its name is the whole heading.
    expect(screen.getByRole("columnheader", { name: "Expiring in 30 days, unmanaged" })).toBe(
      expiring,
    );
  });

  it("stays one line when it's short, one word, or isn't text", () => {
    for (const th of headings([
      { label: "To decide", kind: "num" },
      { label: "Registrations", kind: "num" },
      { label: <span>Client secrets</span>, kind: "num" },
      { label: "Expand all the rows", kind: "num", hidden: true },
      { label: "Actions", kind: "actions" },
    ])) {
      expect(th).toHaveClass("whitespace-nowrap");
    }
  });
});

describe("a stacked Table", () => {
  function Stacked({ stack }: { stack?: boolean }) {
    return (
      <Table label="Audit log" head={["When", "Who", "What"]} stack={stack}>
        <Row>
          <Cell>16 Nov 2026</Cell>
          <Cell>Avery Operator</Cell>
          <Cell>Claimed Payroll API for Payments</Cell>
        </Row>
      </Table>
    );
  }

  // Under 640px of its width its parts are blocks, by a container query
  // that jsdom doesn't apply, and a browser may then stop treating them as
  // a table's. So it states their roles, at every width.
  it("states each part's role", () => {
    render(<Stacked stack />);
    const table = screen.getByRole("table", { name: "Audit log" });
    expect(table).toHaveAttribute("role", "table");
    for (const group of table.querySelectorAll("thead, tbody")) {
      expect(group).toHaveAttribute("role", "rowgroup");
    }
    const rows = within(table).getAllByRole("row");
    expect(rows).toHaveLength(2);
    for (const row of rows) expect(row).toHaveAttribute("role", "row");
    for (const name of ["When", "Who", "What"]) {
      expect(within(table).getByRole("columnheader", { name })).toHaveAttribute(
        "role",
        "columnheader",
      );
    }
    const cells = within(table).getAllByRole("cell");
    expect(cells.map((c) => c.textContent)).toEqual([
      "16 Nov 2026",
      "Avery Operator",
      "Claimed Payroll API for Payments",
    ]);
    for (const cell of cells) expect(cell).toHaveAttribute("role", "cell");
  });

  it("hides its headings from sight only, once it stacks", () => {
    render(<Stacked stack />);
    const thead = screen.getByRole("table").querySelector("thead");
    expect(thead).toHaveClass("@max-[40rem]:sr-only");
    expect(thead).not.toHaveClass("hidden");
  });

  it("measures its own container, not the window", () => {
    render(<Stacked stack />);
    expect(screen.getByRole("table").parentElement).toHaveClass("@container");
  });

  it("without stack, is as any Table: no roles stated", () => {
    const { container } = render(<Stacked />);
    expect(container.querySelectorAll("[role]")).toHaveLength(0);
    expect(screen.getByRole("columnheader", { name: "Who" })).toBeInTheDocument();
    expect(screen.getByRole("table").parentElement).not.toHaveClass("@container");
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
