import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { trackScrollbarWidth } from "./scrollLock";

// jsdom lays nothing out and has no ResizeObserver, so the window's width,
// the root's and the observer are stand-ins.
describe("trackScrollbarWidth", () => {
  let clientWidth = 1265;
  let resized: (() => void) | undefined;
  let disconnected = false;

  beforeEach(() => {
    clientWidth = 1265;
    resized = undefined;
    disconnected = false;
    vi.spyOn(window, "innerWidth", "get").mockReturnValue(1280);
    vi.spyOn(document.documentElement, "clientWidth", "get").mockImplementation(() => clientWidth);
    vi.stubGlobal(
      "ResizeObserver",
      class {
        constructor(callback: () => void) {
          resized = callback;
        }
        observe() {}
        disconnect() {
          disconnected = true;
        }
      },
    );
  });

  afterEach(() => {
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
    document.body.removeAttribute("data-scroll-locked");
    document.documentElement.style.removeProperty("--scrollbar-width");
  });

  const width = () => document.documentElement.style.getPropertyValue("--scrollbar-width");

  it("is the scrollbar's width, measured again as the root's size changes", () => {
    const stop = trackScrollbarWidth();
    expect(width()).toBe("15px");
    clientWidth = 1280;
    resized?.();
    expect(width()).toBe("0px");
    stop();
    expect(disconnected).toBe(true);
  });

  it("keeps the width the scrollbar had while the page is locked, which hides it", () => {
    trackScrollbarWidth();
    document.body.setAttribute("data-scroll-locked", "1");
    clientWidth = 1280;
    resized?.();
    expect(width()).toBe("15px");
    document.body.removeAttribute("data-scroll-locked");
    clientWidth = 1265;
    resized?.();
    expect(width()).toBe("15px");
  });
});
