import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderHook } from "@testing-library/react";
import type { ReactNode } from "react";
import { expect, it, vi } from "vitest";

import type { RotationBinding } from "./api/client";
import { trackQueryClient } from "./test/queryClients";
import { markChangedElsewhere } from "./usePagedList";
import { useRotationNews } from "./useRotationNews";

vi.mock("./usePagedList", async (importOriginal) => ({
  ...(await importOriginal<typeof import("./usePagedList")>()),
  markChangedElsewhere: vi.fn(),
}));

/** As much of a Rotation binding as its rotation news reads. */
function binding(overrides: Partial<RotationBinding>): RotationBinding {
  return {
    keyVaultSecretName: "payroll-api",
    lastRotatedAt: "2026-10-01T09:41:00Z",
    consecutiveFailures: 0,
    rotationQueued: false,
    rotation: null,
    ...overrides,
  } as RotationBinding;
}

it("says the app registrations' lists changed elsewhere before it reloads them, as a rotation ends", () => {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  trackQueryClient(queryClient);
  const invalidate = vi.spyOn(queryClient, "invalidateQueries");
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  );
  const { rerender } = renderHook(
    ({ b }: { b: RotationBinding }) => useRotationNews("contoso", b, () => undefined),
    { wrapper, initialProps: { b: binding({ rotationQueued: true }) } },
  );
  expect(markChangedElsewhere).not.toHaveBeenCalled();

  // The rotation, which may have been scheduled, ends.
  rerender({ b: binding({ lastRotatedAt: "2026-11-30T09:41:00Z" }) });
  const key = ["orgs", "contoso", "app-registrations"];
  expect(markChangedElsewhere).toHaveBeenCalledWith(queryClient, key);
  expect(invalidate).toHaveBeenCalledWith({ queryKey: key });
  const marked = vi.mocked(markChangedElsewhere).mock.invocationCallOrder[0] ?? Infinity;
  const reloaded = invalidate.mock.invocationCallOrder[0] ?? -Infinity;
  expect(marked).toBeLessThan(reloaded);
});
