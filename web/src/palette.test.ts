import { existsSync, readFileSync } from "node:fs";
import { join } from "node:path";

import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { forgetUnknownPalette, paletteStorageKey, usePalette } from "./palette";
import { defaultPalette, palettes } from "./palettes";

const root = document.documentElement;
const html = readFileSync(join(import.meta.dirname, "../index.html"), "utf8");

/** index.html's SVG favicon link, as the page has it. */
function addFavicon() {
  const page = new DOMParser().parseFromString(html, "text/html");
  const link = page.querySelector('link[rel="icon"][type="image/svg+xml"]');
  if (!link) throw new Error("index.html has no SVG favicon");
  document.head.append(document.importNode(link, true));
}

function favicon() {
  return document.head.querySelector('link[rel="icon"][type="image/svg+xml"]');
}

function blockStorage() {
  const blocked = () => {
    throw new DOMException("The operation is insecure.", "SecurityError");
  };
  vi.spyOn(Storage.prototype, "getItem").mockImplementation(blocked);
  vi.spyOn(Storage.prototype, "setItem").mockImplementation(blocked);
  vi.spyOn(Storage.prototype, "removeItem").mockImplementation(blocked);
}

beforeEach(() => {
  localStorage.clear();
  delete root.dataset.palette;
  delete root.dataset.theme;
  addFavicon();
});

afterEach(() => {
  favicon()?.remove();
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

  it("shows, stores and swaps the favicon for each, and the default with nothing", () => {
    const { result } = renderHook(() => usePalette());

    act(() => {
      result.current.setPalette("evergreen");
    });
    expect(result.current.palette).toBe("evergreen");
    expect(root.dataset.palette).toBe("evergreen");
    expect(localStorage.getItem(paletteStorageKey)).toBe("evergreen");
    expect(favicon()).toHaveAttribute("href", "/favicon-evergreen.svg");

    act(() => {
      result.current.setPalette("tidewater");
    });
    expect(result.current.palette).toBe("tidewater");
    expect(root.dataset.palette).toBeUndefined();
    expect(localStorage.getItem(paletteStorageKey)).toBeNull();
    expect(favicon()).toHaveAttribute("href", "/favicon.svg");
  });

  it("changes for every component that asks", () => {
    const first = renderHook(() => usePalette());
    const second = renderHook(() => usePalette());

    act(() => {
      first.result.current.setPalette("evergreen");
    });
    expect(second.result.current.palette).toBe("evergreen");
  });

  it("still switches when storage is blocked", () => {
    blockStorage();
    const { result } = renderHook(() => usePalette());

    act(() => {
      result.current.setPalette("evergreen");
    });
    expect(result.current.palette).toBe("evergreen");
    expect(root.dataset.palette).toBe("evergreen");
  });
});

describe("forgetUnknownPalette", () => {
  it.each(["sepia", "tidewater"])("forgets a stored %s", (stored) => {
    localStorage.setItem(paletteStorageKey, stored);
    forgetUnknownPalette();
    expect(localStorage.getItem(paletteStorageKey)).toBeNull();
  });

  it("keeps a palette's name", () => {
    localStorage.setItem(paletteStorageKey, "evergreen");
    forgetUnknownPalette();
    expect(localStorage.getItem(paletteStorageKey)).toBe("evergreen");
  });

  it("doesn't throw when storage is blocked", () => {
    blockStorage();
    expect(forgetUnknownPalette).not.toThrow();
  });
});

describe("each palette's favicon", () => {
  it("is in web/public", () => {
    for (const p of palettes) {
      expect(existsSync(join(import.meta.dirname, "../public", p.favicon)), p.favicon).toBe(true);
    }
  });

  // The no-flash script swaps it in by these.
  it("is named by index.html, the default's as the link itself", () => {
    const link = favicon();
    const named = Object.fromEntries(
      [...(link?.attributes ?? [])]
        .filter((a) => a.name.startsWith("data-palette-"))
        .map((a) => [a.name.slice("data-palette-".length), a.value]),
    );
    const others = palettes.filter((p) => p.id !== defaultPalette);
    expect(named).toEqual(Object.fromEntries(others.map((p) => [p.id, p.favicon])));
    expect(link).toHaveAttribute("href", palettes[0].favicon);
  });
});

// The inline script in index.html applies the stored palette before first
// paint, as it does the theme (theme.test.ts has the rest of its tests).
describe("the no-flash script", () => {
  const script = /<script>([\s\S]*?)<\/script>/.exec(html)?.[1] ?? "";
  const run = () => {
    const element = document.createElement("script");
    element.textContent = script;
    document.head.append(element);
    element.remove();
  };

  it("applies a stored palette and its favicon", () => {
    localStorage.setItem(paletteStorageKey, "evergreen");
    run();
    expect(root.dataset.palette).toBe("evergreen");
    expect(favicon()).toHaveAttribute("href", "/favicon-evergreen.svg");
  });

  it.each(["tidewater", "sepia", "Evergreen", "evergreen-2", "href"])(
    "leaves the default for a stored %s",
    (stored) => {
      localStorage.setItem(paletteStorageKey, stored);
      run();
      expect(root.dataset.palette).toBeUndefined();
      expect(favicon()).toHaveAttribute("href", "/favicon.svg");
    },
  );

  it("applies the theme and the palette together", () => {
    localStorage.setItem("lookout-theme", "dark");
    localStorage.setItem(paletteStorageKey, "evergreen");
    run();
    expect(root.dataset.theme).toBe("dark");
    expect(root.dataset.palette).toBe("evergreen");
  });

  it("leaves the default when nothing is stored, or storage is blocked", () => {
    run();
    expect(root.dataset.palette).toBeUndefined();
    blockStorage();
    expect(run).not.toThrow();
    expect(root.dataset.palette).toBeUndefined();
  });
});
