import type { SetupServer } from "msw/node";
import { expect } from "vitest";

/** A request no handler answered, and the test that made it. */
export type UnhandledRequest = { test: string; request: string };

// MSW 3's "error" strategy fails only the request, as a network error, and
// logs it; the test still passes (#375). So each one is recorded here too,
// and setup.ts fails the test that made it.
let recorded: UnhandledRequest[] = [];

// Which test started each request still being resolved. A request is
// attributed to the test that was running when it started, not when MSW
// found no handler for it, which can be after that test has ended.
const startedBy = new Map<string, string>();

function currentTest(): string {
  return expect.getState().currentTestName ?? "(outside any test)";
}

/**
 * Starts the server, recording the requests it has no handler for. MSW's
 * "error" strategy still fails each as a network error, a TypeError from
 * fetch, rather than sending it to the real network, and logs it.
 */
export function listenRecordingUnhandled(server: SetupServer) {
  server.events.on("request:start", ({ requestId }) => {
    startedBy.set(requestId, currentTest());
  });
  server.events.on("request:unhandled", ({ requestId, request }) => {
    recorded.push({
      test: startedBy.get(requestId) ?? currentTest(),
      request: `${request.method} ${request.url}`,
    });
  });
  server.events.on("request:end", ({ requestId }) => {
    startedBy.delete(requestId);
  });
  server.listen({ onUnhandledFrame: "error" });
}

/** Returns the requests recorded since it was last called, and forgets them. */
export function takeUnhandledRequests(): UnhandledRequest[] {
  const taken = recorded;
  recorded = [];
  return taken;
}

/** Fails unless requests is empty, naming each request and the test that made it. */
export function expectNoUnhandledRequests(requests: UnhandledRequest[]) {
  expect(requests, describeUnhandledRequests(requests)).toEqual([]);
}

function describeUnhandledRequests(requests: UnhandledRequest[]): string {
  const lines = requests.map(({ test, request }) => `  • ${request}, made by "${test}"`);
  const count = requests.length === 1 ? "A request" : `${String(requests.length)} requests`;
  return [
    `${count} had no MSW handler (#375):`,
    ...lines,
    "Add a handler for each with server.use, from src/test/handlers.ts if one fits. If the test " +
      "needs the request to fail, answer it with HttpResponse.error() or an error status, and " +
      "say why in a comment.",
  ].join("\n");
}
