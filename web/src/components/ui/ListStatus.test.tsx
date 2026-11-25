import { render, screen } from "@testing-library/react";
import { expect, it } from "vitest";

import { ListStatus } from "./ListStatus";

function text(): string {
  return screen.getByRole("status").textContent;
}

it("says how many, in bold, with no full stop", () => {
  const { rerender } = render(<ListStatus count={6} noun="app registration" />);
  expect(text()).toBe("6 app registrations");
  expect(screen.getByText("6").tagName).toBe("B");
  rerender(<ListStatus count={1} noun="app registration" />);
  expect(text()).toBe("1 app registration");
  rerender(<ListStatus count={2} noun="entry" plural="entries" />);
  expect(text()).toBe("2 entries");
  rerender(<ListStatus count={0} noun="Team" />);
  expect(text()).toBe("0 Teams");
});

it("says each qualifier that applies, after a middle dot", () => {
  render(
    <ListStatus count={1} noun="Team" qualifiers={["Your Teams", false, undefined, "“pay”"]} />,
  );
  expect(text()).toBe("1 Team · Your Teams · “pay”");
});

it("says how many of them all match, in the number of them all", () => {
  render(<ListStatus count={1} of={2} noun="member" qualifiers={["“FABRIKAM”"]} />);
  expect(text()).toBe("1 of 2 members · “FABRIKAM”");
});

it("says nothing until there's a count, but is there to announce it", () => {
  render(
    <ListStatus count={undefined} noun="Team" qualifiers={["Your Teams"]}>
      <span>A filter</span>
    </ListStatus>,
  );
  expect(text()).toBe("");
  expect(screen.getByText("A filter")).toBeVisible();
});
