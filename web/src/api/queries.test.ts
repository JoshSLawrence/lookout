import { describe, expect, it } from "vitest";

import { ApiError, UnauthorizedError } from "./client";
import { activityQuery, newQueryClient, retryTransient } from "./queries";

describe("an Activity's query", () => {
  it("asks for, and is keyed by, its rows at a time", () => {
    const { queryKey } = activityQuery("contoso", { teamId: "t" }, {}, 100);
    expect(queryKey.at(-1)).toBe(100);
  });

  const tenantId = "aaaaaaaa-1111-4111-8111-111111111111";
  const appId = "c1c1c1c1-0000-4000-8000-000000000001";

  it("keeps an Entra tenant's app registration filter, and fixes the tenant", () => {
    const { queryKey } = activityQuery(
      "contoso",
      { entraTenantId: tenantId },
      { appRegistrationId: appId, entraTenantId: "bbbbbbbb-2222-4222-8222-222222222222" },
    );
    expect(queryKey).toEqual([
      "orgs",
      "contoso",
      "audit",
      { appRegistrationId: appId, entraTenantId: tenantId },
      25,
    ]);
  });

  it("fixes an app registration's own, and its Entra tenant's", () => {
    const { queryKey } = activityQuery(
      "contoso",
      { appRegistrationId: appId },
      { appRegistrationId: "other", entraTenantId: tenantId, group: "claims" },
    );
    expect(queryKey).toEqual([
      "orgs",
      "contoso",
      "app-registrations",
      appId,
      "activity",
      { group: "claims" },
      25,
    ]);
  });

  it("fixes a Team's own, and keeps its app registration filter", () => {
    const { queryKey } = activityQuery(
      "contoso",
      { teamId: "7e7e7e7e-0000-4000-8000-000000000001" },
      { teamId: "other", appRegistrationId: appId, group: "claims" },
    );
    expect(queryKey).toEqual([
      "orgs",
      "contoso",
      "teams",
      "7e7e7e7e-0000-4000-8000-000000000001",
      "activity",
      { appRegistrationId: appId, group: "claims" },
      25,
    ]);
  });

  it("fixes a Key Vault connection's own, and keeps the rest", () => {
    const connectionId = "d1d1d1d1-0000-4000-8000-000000000001";
    const { queryKey } = activityQuery(
      "contoso",
      { keyVaultConnectionId: connectionId },
      { keyVaultConnectionId: "other", group: "connections" },
    );
    expect(queryKey).toEqual([
      "orgs",
      "contoso",
      "key-vaults",
      "connections",
      connectionId,
      "activity",
      { keyVaultConnectionId: connectionId, group: "connections" },
      25,
    ]);
  });
});

describe("the app's QueryClient", () => {
  it("retries every query with retryTransient, so a test's client can turn it off", () => {
    expect(newQueryClient().getDefaultOptions().queries?.retry).toBe(retryTransient);
  });

  it("retries a failure that might go away, three times", () => {
    for (const error of [
      new ApiError(503, "unavailable", "Down"),
      new TypeError("Failed to fetch"),
    ]) {
      expect([0, 1, 2, 3].map((failures) => retryTransient(failures, error))).toEqual([
        true,
        true,
        true,
        false,
      ]);
    }
  });

  it("doesn't retry one that won't", () => {
    expect(retryTransient(0, new UnauthorizedError())).toBe(false);
    expect(retryTransient(0, new ApiError(404, "not_found", "Gone"))).toBe(false);
  });
});
