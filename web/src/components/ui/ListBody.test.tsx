import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { ListBody } from "./ListBody";

function Body({ rows, failed = false }: { rows: string[] | undefined; failed?: boolean }) {
  return (
    <ListBody
      rows={rows}
      failed={failed}
      head={["Name", "Team"]}
      label="Teams"
      loading="Loading Teams…"
      empty={<p>No Teams yet.</p>}
    >
      {(names) => (
        <ul aria-label="Loaded">
          {names.map((n) => (
            <li key={n}>{n}</li>
          ))}
        </ul>
      )}
    </ListBody>
  );
}

describe("ListBody", () => {
  it("shows a skeleton table, named and busy, under the real header while the rows load", () => {
    render(<Body rows={undefined} />);
    const table = screen.getByRole("table", { name: "Teams", busy: true });
    expect(table).toHaveTextContent("NameTeam");
    expect(screen.getByText("Loading Teams…")).toHaveClass("sr-only");
    expect(screen.queryByRole("table", { name: "Teams", busy: false })).toBeNull();
  });

  it("shows nothing when the rows couldn't load", () => {
    const { container } = render(<Body rows={undefined} failed />);
    expect(container).toBeEmptyDOMElement();
  });

  it("shows its empty state once there are none, and the rows once there are", () => {
    const { rerender } = render(<Body rows={[]} />);
    expect(screen.getByText("No Teams yet.")).toBeInTheDocument();
    expect(screen.queryByRole("table")).toBeNull();
    rerender(<Body rows={["Payments", "Billing"]} />);
    expect(screen.getByRole("list", { name: "Loaded" })).toHaveTextContent("PaymentsBilling");
    expect(screen.queryByText("No Teams yet.")).toBeNull();
  });
});
