import type { SetupServer } from "msw/node";

/** A request no handler answered, and when it was made: by which test, or after which. */
export type UnhandledRequest = { request: string; made: string };

// MSW 3's "error" strategy fails only the request, as a network error, and
// logs it; the test still passes (#375). So each one is recorded here too,
// and setup.ts fails a test for it.
let recorded: UnhandledRequest[] = [];

// The real setTimeout, which a test's fake timers don't replace here.
const realSetTimeout = globalThis.setTimeout;

// The test running now, from its beforeEach to the end of its afterEach, and
// the last one to end. expect.getState() keeps a test's name after it ends,
// so it can't tell a request made between tests from one made in a test.
let running: string | undefined;
let lastEnded: string | undefined;

/** setup.ts calls this first in each test's beforeEach. */
export function testStarted(name: string) {
  running = name;
}

/** setup.ts calls this last in each test's afterEach. */
export function testEnded() {
  lastEnded = running;
  running = undefined;
}

function whoIsRunning(): string {
  if (running !== undefined) return `made by "${running}"`;
  if (lastEnded === undefined) return "made before the file's first test, such as in a beforeAll";
  return (
    `made after "${lastEnded}" ended: by something it left running, such as a timer, ` +
    "or by the file's afterAll"
  );
}

/**
 * Starts the server, recording the requests it has no handler for. MSW's
 * "error" strategy still fails each as a network error, a TypeError from
 * fetch, rather than sending it to the real network, and logs it.
 *
 * MSW finds there's no handler within microtasks of fetch being called, so
 * a request is credited to the test running when fetch was called.
 */
export function listenRecordingUnhandled(server: SetupServer) {
  server.events.on("request:unhandled", ({ request }) => {
    recorded.push({ request: `${request.method} ${request.url}`, made: whoIsRunning() });
  });
  server.listen({ onUnhandledFrame: "error" });
}

const sleep = (ms: number) =>
  new Promise<void>((resolve) => {
    realSetTimeout(resolve, ms);
  });

/**
 * Waits ms on the real clock, for a request the file's last test left to be
 * made, such as from a short timer. setup.ts's afterAll calls it before it
 * closes the server, after which a request goes unseen, to the real network.
 * Waiting for requests under way wouldn't help: MSW decides at once that one
 * has no handler. It's what's yet to be made that's missed.
 */
export async function waitForStragglers(ms = 20) {
  await sleep(ms);
}

/** Returns the requests recorded since it was last called, and forgets them. */
export function takeUnhandledRequests(): UnhandledRequest[] {
  const taken = recorded;
  recorded = [];
  return taken;
}

/** What's wrong when requests had no handler, naming each and the test that made it. */
export function describeUnhandledRequests(requests: UnhandledRequest[]): string | undefined {
  if (requests.length === 0) return undefined;
  const lines = requests.map(({ request, made }) => `  • ${request}, ${made}`);
  const count = requests.length === 1 ? "A request" : `${String(requests.length)} requests`;
  return [
    `${count} had no MSW handler (#375):`,
    ...lines,
    "Add a handler for each with server.use, from src/test/handlers.ts if one fits. If the test " +
      "needs the request to fail, answer it with HttpResponse.error() or an error status, and " +
      "say why in a comment.",
  ].join("\n");
}
