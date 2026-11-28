import { act, renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it } from "vitest";

import { usePalette } from "./palette";

const root = document.documentElement;

beforeEach(() => {
  delete root.dataset.palette;
});

describe("usePalette", () => {
  it("is the default while the page has none", () => {
    const { result } = renderHook(() => usePalette());
    expect(result.current.palette).toBe("tidewater");
  });

  it("is the one on the page", () => {
    root.dataset.palette = "evergreen";
    const { result } = renderHook(() => usePalette());
    expect(result.current.palette).toBe("evergreen");
  });

  it("is the default for a name that isn't a palette", () => {
    root.dataset.palette = "sepia";
    const { result } = renderHook(() => usePalette());
    expect(result.current.palette).toBe("tidewater");
  });

  it("shows another, and the default with no attribute", () => {
    const { result } = renderHook(() => usePalette());

    act(() => {
      result.current.setPalette("evergreen");
    });
    expect(result.current.palette).toBe("evergreen");
    expect(root.dataset.palette).toBe("evergreen");

    act(() => {
      result.current.setPalette("tidewater");
    });
    expect(result.current.palette).toBe("tidewater");
    expect(root.dataset.palette).toBeUndefined();
  });

  it("changes for every component that asks", () => {
    const first = renderHook(() => usePalette());
    const second = renderHook(() => usePalette());

    act(() => {
      first.result.current.setPalette("evergreen");
    });
    expect(second.result.current.palette).toBe("evergreen");
  });
});
