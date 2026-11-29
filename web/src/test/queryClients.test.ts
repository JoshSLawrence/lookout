import { QueryClient, QueryObserver, notifyManager } from "@tanstack/react-query";
import { afterAll, describe, expect, it, vi } from "vitest";

import { trackQueryClient } from "./queryClients";

// The setup's afterEach waits for TanStack Query's changes to be delivered
// (#370). These run in order: the first leaves fake timers on, as a test that
// fails before it restores them does, and the second checks that the afterEach
// in between didn't wait for a fake clock, and ran to its end.
describe("the setup's afterEach", () => {
  afterAll(() => {
    vi.useRealTimers();
  });

  it("doesn't wait for a test's fake timers, left on", () => {
    vi.useFakeTimers();
    const queryClient = new QueryClient();
    trackQueryClient(queryClient);
    new QueryObserver(queryClient, { queryKey: ["left"], enabled: false }).subscribe(
      notifyManager.batchCalls(() => undefined),
    );
    // A change to deliver, on the fake clock.
    queryClient.setQueryData(["left"], 1);
    sessionStorage.setItem("left", "by the first test");
  });

  it("still clears what the test before left", () => {
    expect(sessionStorage.getItem("left")).toBeNull();
  });
});
