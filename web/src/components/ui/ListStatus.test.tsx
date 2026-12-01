import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, it, onTestFinished, vi } from "vitest";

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

it("says what it searches while a search is out, without its qualifiers or age", () => {
  const { rerender } = render(
    <ListStatus
      count={9999}
      of={10_000}
      noun="member"
      qualifiers={["“anders”"]}
      loaded={{ loadedAt: 0, outOfDate: true, refresh: () => undefined, ref: () => undefined }}
      searching
    />,
  );
  expect(text()).toBe("Searching 9,999 members…");
  expect(screen.queryByRole("button", { name: "Refresh" })).toBeNull();
  rerender(<ListStatus count={1} noun="Team" searching />);
  expect(text()).toBe("Searching 1 Team…");
  // Before the whole list is counted.
  rerender(<ListStatus count={undefined} noun="Team" searching />);
  expect(text()).toBe("Searching Teams…");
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

it("says how old a paged list's rows are, outside the live region, with Refresh", async () => {
  vi.useFakeTimers({ toFake: ["Date"] });
  onTestFinished(() => {
    vi.useRealTimers();
  });
  const refresh = vi.fn();
  const loadedAt = Date.now() - 30_000;
  const status = (outOfDate: boolean) => ({
    loadedAt,
    outOfDate,
    refresh,
    ref: () => undefined,
  });
  const { container, rerender } = render(
    <ListStatus count={9999} noun="member" loaded={status(false)} />,
  );
  // Under a minute old, it says nothing of it.
  expect(container).toHaveTextContent(/^9,999 members$/);
  expect(screen.queryByRole("button", { name: "Refresh" })).toBeNull();
  // Marked out of date, it says how old they are, whatever that is.
  rerender(<ListStatus count={9999} noun="member" loaded={status(true)} />);
  expect(container).toHaveTextContent("9,999 members · loaded 30 s ago Refresh");

  vi.setSystemTime(loadedAt + 12 * 60_000);
  rerender(<ListStatus count={9999} noun="member" loaded={status(false)} />);
  expect(container).toHaveTextContent("9,999 members · loaded 12 min ago Refresh");
  // Read out when the count changes, not each minute.
  expect(text()).toBe("9,999 members");
  vi.useRealTimers();
  await userEvent.click(screen.getByRole("button", { name: "Refresh" }));
  expect(refresh).toHaveBeenCalledOnce();
});
