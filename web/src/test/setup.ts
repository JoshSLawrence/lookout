import "@testing-library/jest-dom/vitest";

import { cleanup } from "@testing-library/react";
import { afterAll, afterEach, beforeAll, beforeEach, expect, vi } from "vitest";

import { browser } from "../signIn";
import { resetThemeChoice } from "../theme";
import { stopQueryClients } from "./queryClients";
import { server } from "./server";
import {
  expectNoUnhandledRequests,
  listenRecordingUnhandled,
  takeUnhandledRequests,
} from "./unhandledRequests";

// jsdom doesn't implement scrolling, which the router's scroll restoration
// calls on navigation.
window.scrollTo = () => {};
// Nor this, which keeps a search's highlighted result in view.
Element.prototype.scrollIntoView = () => {};

// Any request without a handler fails as a network error, and fails the test
// that made it, in the afterEach below (#375).
beforeAll(() => {
  listenRecordingUnhandled(server);
});
// jsdom can't leave the page, so full-page navigations, such as starting
// sign-in, are recorded instead. Tests read them from browser.replace.
beforeEach(() => {
  vi.spyOn(browser, "replace").mockImplementation(() => undefined);
});
afterEach(async () => {
  cleanup();
  const undelivered = await stopQueryClients();
  // After stopQueryClients, which waits a turn of the event loop: a request
  // the test started as it ended has reached MSW by then, so it fails this
  // test rather than the next. One that started too late to be seen here is
  // still recorded under the test that made it, and fails the next test, or
  // the file in afterAll.
  const unhandled = takeUnhandledRequests();
  server.resetHandlers();
  sessionStorage.clear();
  // The theme choice is shared by every component, as it is in the page;
  // each test starts from what it stores.
  resetThemeChoice();
  delete document.documentElement.dataset.palette;
  // Last, so that a failure here leaves the next test a clean start.
  expectNoUnhandledRequests(unhandled);
  expect(
    undelivered,
    "Something scheduled an update after cleanup. It can run once the window has gone, and " +
      "fail the run (#370): find what this test leaves running after it ends, and stop it.",
  ).toBe(0);
});
afterAll(() => {
  server.close();
  expectNoUnhandledRequests(takeUnhandledRequests());
});
