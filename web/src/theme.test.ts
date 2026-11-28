import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import { join } from "node:path";

import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { themeStorageKey, useTheme } from "./theme";

const root = document.documentElement;

/** A stand-in for the browser's prefers-color-scheme: dark query. */
function stubSystemTheme(dark: boolean) {
  let matches = dark;
  const listeners = new Set<() => void>();
  Object.defineProperty(window, "matchMedia", {
    configurable: true,
    value: (query: string) => ({
      media: query,
      get matches() {
        return matches;
      },
      addEventListener: (_: string, listener: () => void) => listeners.add(listener),
      removeEventListener: (_: string, listener: () => void) => listeners.delete(listener),
    }),
  });
  return (nowDark: boolean) => {
    matches = nowDark;
    listeners.forEach((listener) => {
      listener();
    });
  };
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
  delete root.dataset.theme;
});

afterEach(() => {
  Reflect.deleteProperty(window, "matchMedia");
});

describe("useTheme", () => {
  it("follows the browser while nothing is stored", () => {
    const setSystemDark = stubSystemTheme(true);
    const { result } = renderHook(() => useTheme());
    expect(result.current.choice).toBe("system");
    expect(result.current.resolved).toBe("dark");

    act(() => {
      setSystemDark(false);
    });
    expect(result.current.resolved).toBe("light");
  });

  it("reads the stored choice", () => {
    stubSystemTheme(false);
    localStorage.setItem(themeStorageKey, "dark");
    const { result } = renderHook(() => useTheme());
    expect(result.current.choice).toBe("dark");
    expect(result.current.resolved).toBe("dark");
  });

  it("cycles through the choices, storing and applying each", () => {
    stubSystemTheme(true);
    const { result } = renderHook(() => useTheme());

    act(() => {
      result.current.setChoice("light");
    });
    expect(result.current).toMatchObject({ choice: "light", resolved: "light" });
    expect(localStorage.getItem(themeStorageKey)).toBe("light");
    expect(root.dataset.theme).toBe("light");

    act(() => {
      result.current.setChoice("dark");
    });
    expect(result.current).toMatchObject({ choice: "dark", resolved: "dark" });
    expect(localStorage.getItem(themeStorageKey)).toBe("dark");
    expect(root.dataset.theme).toBe("dark");

    act(() => {
      result.current.setChoice("system");
    });
    expect(result.current).toMatchObject({ choice: "system", resolved: "dark" });
    expect(localStorage.getItem(themeStorageKey)).toBeNull();
    expect(root.dataset.theme).toBeUndefined();
  });

  it("ignores a stored value that isn't a choice", () => {
    localStorage.setItem(themeStorageKey, "sepia");
    const { result } = renderHook(() => useTheme());
    expect(result.current.choice).toBe("system");
  });

  it("still switches when storage is blocked", () => {
    blockStorage();
    const { result } = renderHook(() => useTheme());
    expect(result.current.choice).toBe("system");

    act(() => {
      result.current.setChoice("dark");
    });
    expect(result.current.choice).toBe("dark");
    expect(root.dataset.theme).toBe("dark");
  });

  it("is the same choice for every component that asks", () => {
    stubSystemTheme(false);
    const menu = renderHook(() => useTheme());
    const page = renderHook(() => useTheme());

    act(() => {
      page.result.current.setChoice("dark");
    });
    expect(menu.result.current.choice).toBe("dark");
    expect(menu.result.current.resolved).toBe("dark");
  });

  it("resolves to light where the browser can't say", () => {
    const { result } = renderHook(() => useTheme());
    expect(result.current.resolved).toBe("light");
  });
});

// The inline script in index.html applies the stored choice before first
// paint. The Content-Security-Policy allows it by its hash alone.
describe("the no-flash script", () => {
  const html = readFileSync(join(import.meta.dirname, "../index.html"), "utf8");
  const scripts = [...html.matchAll(/<script>([\s\S]*?)<\/script>/g)].map((m) => m[1] ?? "");

  it("is the page's only inline script", () => {
    expect(scripts).toHaveLength(1);
  });

  const script = scripts[0] ?? "";
  // Runs it as the page does, in a script element.
  const run = () => {
    const element = document.createElement("script");
    element.textContent = script;
    document.head.append(element);
    element.remove();
  };

  it.each([
    ["light", "light"],
    ["dark", "dark"],
    ["system", undefined],
    ["sepia", undefined],
  ])("sets data-theme for a stored %s", (stored, expected) => {
    localStorage.setItem(themeStorageKey, stored);
    run();
    expect(root.dataset.theme).toBe(expected);
  });

  it("leaves data-theme unset when nothing is stored", () => {
    run();
    expect(root.dataset.theme).toBeUndefined();
  });

  it("doesn't throw when storage is blocked", () => {
    blockStorage();
    expect(run).not.toThrow();
    expect(root.dataset.theme).toBeUndefined();
  });

  it("is allowed by the Content-Security-Policy's hash, without unsafe-inline", () => {
    const headers = readFileSync(
      join(import.meta.dirname, "../nginx/security-headers.conf"),
      "utf8",
    );
    const csp = /Content-Security-Policy "([^"]+)"/.exec(headers)?.[1] ?? "";
    const hash = createHash("sha256").update(script).digest("base64");
    const scriptSrc = csp.split(";").find((d) => d.trim().startsWith("script-src")) ?? "";
    expect(scriptSrc, "update the hash in nginx/security-headers.conf").toContain(
      `'sha256-${hash}'`,
    );
    expect(csp).not.toContain("unsafe-inline");
  });
});
