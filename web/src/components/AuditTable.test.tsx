import { render, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import type { AuditEntry } from "../api/client";
import type { AuditList } from "../auditList";
import { AuditTable } from "./AuditTable";

const failed: AuditEntry = {
  id: "1",
  at: "2026-11-16T09:46:00Z",
  actor: { type: "account", account: { id: "a1", displayName: "Avery Operator" } },
  actingRole: "organization_admin",
  action: "rotation_binding.rotation_failed",
  target: { type: "rotation_binding", id: "b1" },
  organizationId: null,
  appRegistrationId: "a1",
  teamId: null,
  entraTenantId: null,
  details: { appRegistration: "Payroll API", keyVaultSecretName: "payroll-api" },
};

/** A list that has loaded one page of entries, with none older. */
function loaded(entries: AuditEntry[]): AuditList {
  return {
    items: entries,
    query: {
      data: { pages: [{ entries, nextCursor: null, objects: [] }], pageParams: [""] },
      error: null,
      isError: false,
      hasNextPage: false,
      isFetchingNextPage: false,
    } as unknown as AuditList["query"],
    foot: {
      shown: entries.length,
      total: undefined,
      hasMore: false,
      next: 25,
      loading: false,
      showMore: () => undefined,
      rows: 25,
      setRows: () => undefined,
      announcement: "",
      footRef: () => undefined,
    },
    status: {
      loadedAt: undefined,
      outOfDate: false,
      refresh: () => undefined,
      ref: () => undefined,
    },
  };
}

describe("AuditTable", () => {
  // Where it's narrower than 640px, as on a phone, its cells stack
  // (docs/design/proposals/audit-table-phone.md). jsdom applies no
  // container query, so e2e checks the layout; this checks the markup
  // that keeps it a table once its cells are blocks.
  it("is a stacked Table, whose parts state their roles", () => {
    render(<AuditTable list={loaded([failed])} />);
    const table = screen.getByRole("table", { name: "Audit log" });
    expect(table).toHaveAttribute("role", "table");
    // The headings stay, hidden from sight only once it stacks.
    const headings = within(table).getAllByRole("columnheader");
    expect(headings.map((h) => h.textContent)).toEqual(["When", "Who", "What"]);
    for (const heading of headings) expect(heading).toHaveAttribute("role", "columnheader");
    expect(table.querySelector("thead")).toHaveClass("@max-[40rem]:sr-only");
    const row = within(table).getByRole("row", { name: /Payroll API/ });
    expect(row).toHaveAttribute("role", "row");
  });

  it("puts a row's cells in the order When, Who, What", () => {
    render(<AuditTable list={loaded([failed])} />);
    const row = screen.getByRole("row", { name: /Payroll API/ });
    const cells = within(row).getAllByRole("cell");
    expect(cells).toHaveLength(3);
    const [when, who, what] = cells as [HTMLElement, HTMLElement, HTMLElement];
    for (const cell of [when, who, what]) expect(cell).toHaveAttribute("role", "cell");
    expect(within(when).getByText((_, el) => el?.tagName === "TIME")).toHaveAttribute(
      "dateTime",
      failed.at,
    );
    // Stacked, the role follows the name after " · ", which a screen
    // reader doesn't hear.
    expect(who).toHaveTextContent(/^Avery Operator · Organization admin$/);
    expect(within(who).getByText("·")).toHaveAttribute("aria-hidden");
    expect(what).toHaveTextContent(/^Failed.*Payroll API/);
  });

  // Who's name is two lines at most, then cut, in a column of 170px, and
  // What takes the spare width (direction.md, Names). jsdom has no layout,
  // so e2e (scale.spec.ts) checks the widths; this checks the markup.
  it("puts Who's name in a Name of two lines, and gives What the spare width", () => {
    render(<AuditTable list={loaded([failed])} />);
    const table = screen.getByRole("table", { name: "Audit log" });
    expect(within(table).getByRole("columnheader", { name: "What" })).toHaveClass("w-full");
    const row = within(table).getByRole("row", { name: /Payroll API/ });
    const who = within(row).getAllByRole("cell")[1];
    const name = who?.querySelector("[data-name]");
    expect(name).toHaveAttribute("data-lines", "2");
    expect(name).toHaveTextContent(/^Avery Operator$/);
    // At least 150px from 640px of the table's width, and breaking anywhere,
    // so a name with no spaces can't widen it; stacked, as wide as the name.
    expect(name).toHaveClass("@min-[40rem]:min-w-37.5", "[overflow-wrap:anywhere]");
    expect(name).not.toHaveClass("min-w-37.5");
    // Stacked, what it holds is a block of 24px lines, which a link's
    // padding would make taller (e2e: stacked.ts, audit-places.spec.ts).
    expect(name).toHaveClass("@max-[40rem]:inline-block", "@max-[40rem]:align-top");
    expect(who?.className).not.toMatch(/py-1/);
    expect(name?.className).not.toMatch(/py-1|-my-1/);
  });
});
