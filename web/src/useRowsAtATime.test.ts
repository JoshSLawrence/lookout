import { act, renderHook } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import {
  defaultRows,
  readRowsAtATime,
  resetRowsAtATime,
  rowsStorageKey,
  useRowsAtATime,
} from "./useRowsAtATime";

const key = rowsStorageKey("app-registrations");

afterEach(() => {
  vi.restoreAllMocks();
  localStorage.clear();
  resetRowsAtATime();
});

describe("useRowsAtATime", () => {
  it("keeps each kind of table's choice under its own key", () => {
    // A Team's members (#391), a bulk action's rows (#400) and Requests
    // (#393) each have their own.
    expect(rowsStorageKey("team-members")).toBe("lookout-rows:team-members");
    expect(rowsStorageKey("bulk-action-items")).toBe("lookout-rows:bulk-action-items");
    expect(rowsStorageKey("requests")).toBe("lookout-rows:requests");
    localStorage.setItem(rowsStorageKey("team-members"), "100");
    localStorage.setItem(rowsStorageKey("bulk-action-items"), "50");
    localStorage.setItem(rowsStorageKey("requests"), "100");
    expect(readRowsAtATime("team-members")).toBe(100);
    expect(readRowsAtATime("bulk-action-items")).toBe(50);
    expect(readRowsAtATime("requests")).toBe(100);
    expect(readRowsAtATime("members")).toBe(25);
    expect(readRowsAtATime("app-registrations")).toBe(25);
  });

  it("is 25 with nothing stored", () => {
    expect(defaultRows).toBe(25);
    const { result } = renderHook(() => useRowsAtATime("app-registrations"));
    expect(result.current[0]).toBe(25);
  });

  it("uses a stored 50 or 100, for that table only", () => {
    localStorage.setItem(key, "50");
    expect(readRowsAtATime("app-registrations")).toBe(50);
    expect(readRowsAtATime("audit")).toBe(25);
    localStorage.setItem(key, "100");
    expect(readRowsAtATime("app-registrations")).toBe(100);
  });

  it("ignores anything else stored", () => {
    for (const stored of ["75", "0", "25.5", "fifty", "", "1e2x"]) {
      localStorage.setItem(key, stored);
      expect(readRowsAtATime("app-registrations"), stored).toBe(25);
    }
  });

  it("stores a choice, and removes the key on choosing the default", () => {
    const { result } = renderHook(() => useRowsAtATime("app-registrations"));
    act(() => {
      result.current[1](100);
    });
    expect(result.current[0]).toBe(100);
    expect(localStorage.getItem(key)).toBe("100");
    act(() => {
      result.current[1](25);
    });
    expect(result.current[0]).toBe(25);
    expect(localStorage.getItem(key)).toBeNull();
    expect(localStorage.length).toBe(0);
  });

  it("gives every component the same choice for a table", () => {
    const a = renderHook(() => useRowsAtATime("audit"));
    const b = renderHook(() => useRowsAtATime("audit"));
    const other = renderHook(() => useRowsAtATime("app-registrations"));
    act(() => {
      a.result.current[1](50);
    });
    expect(b.result.current[0]).toBe(50);
    expect(other.result.current[0]).toBe(25);
  });

  it("still works while storage throws on reading and on writing", () => {
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
      throw new DOMException("blocked", "SecurityError");
    });
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new DOMException("blocked", "SecurityError");
    });
    vi.spyOn(Storage.prototype, "removeItem").mockImplementation(() => {
      throw new DOMException("blocked", "SecurityError");
    });
    const { result } = renderHook(() => useRowsAtATime("app-registrations"));
    expect(result.current[0]).toBe(25);
    act(() => {
      result.current[1](50);
    });
    // Kept for as long as the page is open.
    expect(result.current[0]).toBe(50);
    act(() => {
      result.current[1](25);
    });
    expect(result.current[0]).toBe(25);
  });
});
