import "@testing-library/jest-dom/vitest";

import { cleanup } from "@testing-library/react";
import { afterAll, afterEach, beforeAll, beforeEach, expect, vi } from "vitest";

import { browser } from "../signIn";
import { resetThemeChoice } from "../theme";
import { stopQueryClients } from "./queryClients";
import { server } from "./server";
import {
  describeUnhandledRequests,
  listenRecordingUnhandled,
  takeUnhandledRequests,
  testEnded,
  testStarted,
  waitForStragglers,
} from "./unhandledRequests";

// jsdom doesn't implement scrolling, which the router's scroll restoration
// calls on navigation.
window.scrollTo = () => {};
// Nor this, which keeps a search's highlighted result in view.
Element.prototype.scrollIntoView = () => {};

// Any request without a handler fails as a network error, and fails a test,
// in the afterEach or afterAll below (#375).
beforeAll(() => {
  listenRecordingUnhandled(server);
});

/** Fails with every problem found, not only the first. */
function expectNoProblems(...problems: (string | undefined)[]) {
  const found = problems.filter((p) => p !== undefined);
  expect(found, found.join("\n\n")).toEqual([]);
}

// jsdom can't leave the page, so full-page navigations, such as starting
// sign-in, are recorded instead. Tests read them from browser.replace.
beforeEach(() => {
  testStarted(expect.getState().currentTestName ?? "(a test with no name)");
  vi.spyOn(browser, "replace").mockImplementation(() => undefined);
});
afterEach(async () => {
  try {
    cleanup();
    const undelivered = await stopQueryClients();
    // A request is credited to the test running when fetch was called. Taken
    // after stopQueryClients, which waits a turn of the event loop on the
    // real clock, so a request the test made, even one it didn't wait for,
    // has reached MSW by then and fails this test.
    //
    // One that something the test left running makes later, such as a
    // timer, isn't this test's failure. Made before the next test starts,
    // it fails the next test, and the message names the test it came after.
    // Made while the next test runs, it fails that test, and is credited to
    // it. After a file's last test, afterAll waits for it briefly; any later
    // goes unseen.
    const unhandled = takeUnhandledRequests();
    server.resetHandlers();
    sessionStorage.clear();
    // The theme choice is shared by every component, as it is in the page;
    // each test starts from what it stores.
    resetThemeChoice();
    delete document.documentElement.dataset.palette;
    // Last, so that a failure here leaves the next test a clean start.
    expectNoProblems(
      describeUnhandledRequests(unhandled),
      undelivered === 0
        ? undefined
        : "Something scheduled an update after cleanup. It can run once the window has gone, " +
            "and fail the run (#370): find what this test leaves running after it ends, and " +
            `stop it. ${String(undelivered)} still to deliver.`,
    );
  } finally {
    testEnded();
  }
});
// After the file's own afterAll, if it has one: what that requests is caught
// here. The wait catches a request made just after the last test, such as
// from a short timer it left; the server is closed after it, so later ones
// go unseen.
afterAll(async () => {
  await waitForStragglers();
  server.close();
  expectNoProblems(describeUnhandledRequests(takeUnhandledRequests()));
});
