import { defaultScheduler, notifyManager, type QueryClient } from "@tanstack/react-query";

// The real setTimeout, which a test's fake timers don't replace here.
const realSetTimeout = globalThis.setTimeout;

// TanStack Query tells each component that uses a query about a change on a
// timer, setTimeout(0). One scheduled as a test ends is still waiting when
// cleanup unmounts the app, and runs after it. After the last test of a file
// it can run once the file's window has gone: React then throws `window is not
// defined` as it schedules the update, and the run fails with every test passed
// (#370). So each one on the real clock is counted until it's delivered. One on
// a fake clock is left out: it never fires once the test restores the real one.
let undelivered = 0;
notifyManager.setScheduler((deliver) => {
  if (globalThis.setTimeout !== realSetTimeout) {
    defaultScheduler(deliver);
    return;
  }
  undelivered++;
  defaultScheduler(() => {
    undelivered--;
    deliver();
  });
});

const tracked = new Set<QueryClient>();

/**
 * Clears this query client after the test, with stopQueryClients. renderApp
 * tracks the clients it makes; a test that makes its own must track it here.
 */
export function trackQueryClient(client: QueryClient) {
  tracked.add(client);
}

/**
 * Runs after cleanup has unmounted the app. It delivers the changes TanStack
 * Query scheduled before cleanup, while there's still a window: they reach
 * components that are gone, and do nothing. That's what fixes #370. It returns
 * how many changes are still to deliver after that, 0 unless something
 * scheduled an update after cleanup.
 *
 * Separately, it clears each tracked client. A test can end with queries still
 * fetching, such as one whose handler is slow to answer, or a refetch on an
 * interval. Clearing cancels them, so they can't reach a later test's
 * handlers. setup.ts checks for requests without a handler after this, once
 * any the test started have reached MSW (#375).
 */
export async function stopQueryClients(): Promise<number> {
  for (const client of tracked) client.clear();
  tracked.clear();
  // On the real clock, even if the test left fake timers on, and after every
  // change already waiting, so it runs once they've been delivered.
  await new Promise<void>((resolve) => {
    realSetTimeout(resolve, 0);
  });
  return undelivered;
}
