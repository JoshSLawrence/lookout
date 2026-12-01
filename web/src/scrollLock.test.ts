import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { trackScrollbarWidth } from "./scrollLock";

// jsdom lays nothing out and has no ResizeObserver, so the window's width,
// the root's and the resize observer are stand-ins. Its MutationObserver is
// real: it reports after the current task, as a browser's does.
describe("trackScrollbarWidth", () => {
  let clientWidth = 1265;
  let resized: (() => void) | undefined;
  let disconnected = false;
  let stop: (() => void) | undefined;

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
    stop?.();
    stop = undefined;
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
    document.body.removeAttribute("data-scroll-locked");
    document.documentElement.style.removeProperty("--scrollbar-width");
  });

  const width = () => document.documentElement.style.getPropertyValue("--scrollbar-width");

  it("is the scrollbar's width, measured again as the root's size changes", () => {
    stop = trackScrollbarWidth();
    expect(width()).toBe("15px");
    clientWidth = 1280;
    resized?.();
    expect(width()).toBe("0px");
    stop();
    expect(disconnected).toBe(true);
  });

  it("keeps the width the scrollbar had while the page is locked, which hides it", () => {
    stop = trackScrollbarWidth();
    document.body.setAttribute("data-scroll-locked", "1");
    clientWidth = 1280;
    resized?.();
    expect(width()).toBe("15px");
    document.body.removeAttribute("data-scroll-locked");
    clientWidth = 1265;
    resized?.();
    expect(width()).toBe("15px");
  });

  it("is measured again as the lock ends, though the root's size doesn't change", async () => {
    stop = trackScrollbarWidth();
    document.body.setAttribute("data-scroll-locked", "1");
    // The window grows taller while locked: the page can't scroll once it
    // unlocks, and the root was already as wide as the window.
    clientWidth = 1280;
    await Promise.resolve();
    expect(width()).toBe("15px");
    document.body.removeAttribute("data-scroll-locked");
    await vi.waitFor(() => {
      expect(width()).toBe("0px");
    });
  });
});
