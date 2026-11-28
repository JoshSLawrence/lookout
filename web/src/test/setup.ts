import "@testing-library/jest-dom/vitest";

import { cleanup } from "@testing-library/react";
import { afterAll, afterEach, beforeAll, beforeEach, vi } from "vitest";

import { browser } from "../signIn";
import { resetThemeChoice } from "../theme";
import { server } from "./server";

// jsdom doesn't implement scrolling, which the router's scroll restoration
// calls on navigation.
window.scrollTo = () => {};
// Nor this, which keeps a search's highlighted result in view.
Element.prototype.scrollIntoView = () => {};

// Any request without a handler fails the test.
beforeAll(() => {
  server.listen({ onUnhandledFrame: "error" });
});
// jsdom can't leave the page, so full-page navigations, such as starting
// sign-in, are recorded instead. Tests read them from browser.replace.
beforeEach(() => {
  vi.spyOn(browser, "replace").mockImplementation(() => undefined);
});
afterEach(() => {
  cleanup();
  server.resetHandlers();
  sessionStorage.clear();
  // The theme choice is shared by every component, as it is in the page;
  // each test starts from what it stores.
  resetThemeChoice();
  delete document.documentElement.dataset.palette;
});
afterAll(() => {
  server.close();
});
