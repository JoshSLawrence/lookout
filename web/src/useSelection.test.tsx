import { act, renderHook } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { useSelection } from "./useSelection";

const ids = (n: number, from = 0) => Array.from({ length: n }, (_, i) => `r${String(from + i)}`);

/** The hook over a list whose key, rows and total can change. */
function setUp(initial: { key?: string; rows?: string[] | undefined; total?: number } = {}) {
  return renderHook(
    (p: { key: string; rows: string[] | undefined; total: number }) => useSelection(p),
    {
      initialProps: { key: "q1", rows: ids(25), total: 886, ...initial },
    },
  );
}

describe("useSelection", () => {
  it("ticks and unticks rows by ID, and says the heading's state", () => {
    const { result } = setUp();
    expect(result.current.empty).toBe(true);
    expect(result.current.head).toBe("none");
    act(() => {
      result.current.toggle("r0", true);
      result.current.toggle("r3", true);
    });
    expect(result.current.selected).toBe(2);
    expect(result.current.head).toBe("some");
    expect(result.current.isSelected("r3")).toBe(true);
    act(() => {
      result.current.toggle("r3", false);
    });
    expect(result.current.selected).toBe(1);
    expect(result.current.state).toEqual({ kind: "ids", ids: new Set(["r0"]) });
  });

  it("ticks every row between the last box pressed and this one with Shift", () => {
    const { result } = setUp();
    act(() => {
      result.current.toggle("r2", true);
    });
    act(() => {
      result.current.toggle("r6", true, true);
    });
    expect(result.current.selected).toBe(5);
    // And unticks a range the same way, back up the list.
    act(() => {
      result.current.toggle("r4", false, true);
    });
    expect(ids(7).filter((id) => result.current.isSelected(id))).toEqual(["r2", "r3"]);
  });

  it("ticks the rows shown from the heading, then all that match, less those unticked after", () => {
    const { result } = setUp();
    act(() => {
      result.current.toggleShown();
    });
    expect(result.current.head).toBe("all");
    expect(result.current.selected).toBe(25);
    act(() => {
      result.current.selectAllMatching();
    });
    expect(result.current.state).toEqual({ kind: "all", except: new Set() });
    expect(result.current.selected).toBe(886);
    act(() => {
      result.current.toggle("r1", false);
      result.current.toggle("r2", false);
    });
    expect(result.current.selected).toBe(884);
    expect(result.current.head).toBe("some");
    expect(result.current.state).toEqual({ kind: "all", except: new Set(["r1", "r2"]) });
    // The heading's box ticks those shown again, keeping all that match.
    act(() => {
      result.current.toggleShown();
    });
    expect(result.current.state).toEqual({ kind: "all", except: new Set() });
    // And, with every row shown ticked, unticks the lot.
    act(() => {
      result.current.toggleShown();
    });
    expect(result.current.empty).toBe(true);
    expect(result.current.state.kind).toBe("ids");
  });

  it("keeps the selection through Show more, with new rows ticked only when it's all that match", () => {
    const { result, rerender } = setUp();
    act(() => {
      result.current.toggle("r0", true);
    });
    rerender({ key: "q1", rows: ids(50), total: 886 });
    expect(result.current.selected).toBe(1);
    expect(result.current.isSelected("r30")).toBe(false);
    act(() => {
      result.current.selectAllMatching();
    });
    rerender({ key: "q1", rows: ids(75), total: 886 });
    expect(result.current.isSelected("r60")).toBe(true);
    expect(result.current.head).toBe("all");
  });

  it("keeps rows by ID through a reload, and lets go of one that has left the list", () => {
    const { result, rerender } = setUp();
    act(() => {
      result.current.toggle("r0", true);
      result.current.toggle("r1", true);
    });
    rerender({ key: "q1", rows: ids(24, 1), total: 885 });
    expect(result.current.selected).toBe(1);
    expect(result.current.state).toEqual({ kind: "ids", ids: new Set(["r1"]) });
  });

  it("clears when the query changes: a search, a filter, a sort or the page size", () => {
    const { result, rerender } = setUp();
    act(() => {
      result.current.toggleShown();
      result.current.selectAllMatching();
    });
    expect(result.current.selected).toBe(886);
    rerender({ key: "q2", rows: ids(25), total: 213 });
    expect(result.current.empty).toBe(true);
    expect(result.current.state).toEqual({ kind: "ids", ids: new Set() });
  });

  it("clears on Clear", () => {
    const { result } = setUp();
    act(() => {
      result.current.toggle("r0", true);
    });
    act(() => {
      result.current.clear();
    });
    expect(result.current.empty).toBe(true);
  });
});
