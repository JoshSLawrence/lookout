import { describe, expect, it } from "vitest";

import type { EntraTenant } from "./api/client";
import { cantSync, sortTenants, syncState, validateEntraTenantSearch } from "./entraTenants";
import { selfRotation } from "./test/handlers";

const never: EntraTenant = {
  tenantId: "aaaaaaaa-1111-4111-8111-111111111111",
  displayName: "Contoso",
  usersMaySignIn: false,
  connection: {
    clientId: "bbbbbbbb-2222-4222-8222-222222222222",
    clientSecretSetAt: "2026-11-10T09:00:00Z",
    clientSecretUnreadable: null,
  },
  writeMode: { mode: null, grantedPermissions: [], checkedAt: null },
  passwordLifetime: { status: "unknown", maxLifetime: null, days: null },
  sync: {
    inProgress: false,
    lastStartedAt: null,
    lastFinishedAt: null,
    lastSucceededAt: null,
    lastFullSyncAt: null,
    lastError: null,
    lastErrorAt: null,
    lagSeconds: null,
  },
  selfRotation: selfRotation(),
  appRegistrationCount: 0,
  createdAt: "2026-11-10T09:00:00Z",
};

function with_(over: {
  sync?: Partial<EntraTenant["sync"]>;
  mode?: EntraTenant["writeMode"]["mode"];
}) {
  return {
    ...never,
    sync: { ...never.sync, ...over.sync },
    writeMode: { ...never.writeMode, mode: over.mode ?? null },
  };
}

describe("an Entra tenant's sync", () => {
  it("is never synced until a sync succeeds, and syncing while the first runs", () => {
    expect(syncState(never)).toBe("never");
    expect(syncState(with_({ sync: { inProgress: true } }))).toBe("first");
  });

  it("is synced once one has succeeded, even while the next runs", () => {
    const ok = { lastSucceededAt: "2026-11-15T12:00:02Z", lagSeconds: 12 };
    expect(syncState(with_({ sync: ok }))).toBe("synced");
    expect(syncState(with_({ sync: { ...ok, inProgress: true } }))).toBe("synced");
  });

  it("is failing while the last sync failed, whether or not one ever succeeded", () => {
    const failed = { lastError: "Entra refused.", lastErrorAt: "2026-11-15T12:01:00Z" };
    expect(syncState(with_({ sync: failed }))).toBe("failing");
    expect(syncState(with_({ sync: { ...failed, lastSucceededAt: "2026-11-15T12:00:02Z" } }))).toBe(
      "failing",
    );
  });

  it("can't sync while it's failing or its write mode is Insufficient", () => {
    expect(cantSync(never)).toBe(false);
    expect(cantSync(with_({ mode: "read_only" }))).toBe(false);
    expect(cantSync(with_({ mode: "insufficient" }))).toBe(true);
    expect(cantSync(with_({ sync: { lastError: "Entra refused." } }))).toBe(true);
  });
});

describe("the Entra tenants table's order", () => {
  it("puts those that can't sync first, then those never synced, then the rest, each by name", () => {
    const named = (displayName: string, t: EntraTenant = never) => ({ ...t, displayName });
    const synced = with_({ sync: { lastSucceededAt: "2026-11-15T12:00:02Z" } });
    const failing = with_({ sync: { lastError: "Entra refused." } });
    const insufficient = with_({ mode: "insufficient", sync: synced.sync });
    const first = with_({ sync: { inProgress: true } });
    const order = sortTenants([
      named("contoso", synced),
      named("Adatum", synced),
      named("Wide World", first),
      named("Fabrikam", never),
      named("Tailspin", insufficient),
      named("Northwind", failing),
    ]).map((t) => t.displayName);
    expect(order).toEqual(["Northwind", "Tailspin", "Fabrikam", "Wide World", "Adatum", "contoso"]);
  });
});

describe("an Entra tenant page's search", () => {
  it("keeps a known tab, and leaves out Connection, the one it opens on", () => {
    expect(validateEntraTenantSearch({ tab: "details" })).toEqual({ tab: "details" });
    expect(validateEntraTenantSearch({ tab: "app-registrations" })).toEqual({
      tab: "app-registrations",
    });
    expect(validateEntraTenantSearch({ tab: "activity" })).toEqual({ tab: "activity" });
    expect(validateEntraTenantSearch({ tab: "connection" })).toEqual({});
    expect(validateEntraTenantSearch({ tab: "nope" })).toEqual({});
    expect(validateEntraTenantSearch({})).toEqual({});
  });
});
