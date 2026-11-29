import { defaultScheduler, notifyManager, type QueryClient } from "@tanstack/react-query";
import { vi } from "vitest";

// TanStack Query tells the components that use a query about each change on
// a timer, setTimeout(0). One scheduled as a test ends runs after its cleanup,
// and after the last test of a file it can run once the file's window has gone:
// React then throws `window is not defined`, and the run fails with every test
// passed (#370). So each one on the real clock is counted until it's delivered.
// One on a fake clock is left out: it never fires once the test restores the
// real one.
let undelivered = 0;
notifyManager.setScheduler((deliver) => {
  if (vi.isFakeTimers()) {
    defaultScheduler(deliver);
    return;
  }
  undelivered++;
  defaultScheduler(() => {
    undelivered--;
    deliver();
  });
});

const clients = new Set<QueryClient>();

/** Stops this query client after the test, with stopQueryClients. */
export function trackQueryClient(client: QueryClient) {
  clients.add(client);
}

/**
 * Stops the query clients the test made, once cleanup has unmounted what used
 * them, and returns how many changes TanStack Query has still to deliver: 0
 * unless something keeps it busy after the test.
 *
 * A test can end with queries still fetching, such as the Organization's
 * requests for counts that it has no handler for. Those fail as network errors,
 * which the app retries for seconds. Clearing a client cancels its fetches and
 * their retries without a word. Then what was scheduled before cleanup is
 * delivered, to components that are gone, while there's still a window.
 */
export async function stopQueryClients(): Promise<number> {
  for (const client of clients) client.clear();
  clients.clear();
  // Scheduled after every delivery already waiting, so it runs once they have.
  await new Promise<void>((resolve) => {
    notifyManager.schedule(resolve);
  });
  return undelivered;
}
