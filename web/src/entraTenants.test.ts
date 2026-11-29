import { describe, expect, it } from "vitest";

import type { EntraTenant } from "./api/client";
import { ApiError } from "./api/client";
import {
  cantSync,
  everyWords,
  keepsReloading,
  lastSyncFailed,
  passwordLifetime,
  sortTenants,
  syncModeWords,
  syncState,
  validateEntraTenantSearch,
  validateEntraTenantsSearch,
} from "./entraTenants";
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
    failingSince: null,
    lagSeconds: null,
    mode: "delta",
    intervalSeconds: 60,
    modeChangedAt: null,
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

  it("is failing once the worker counts its syncs as failing, as the Overview does", () => {
    const failing = { lastError: "Entra refused.", failingSince: "2026-11-15T11:40:00Z" };
    expect(syncState(with_({ sync: failing }))).toBe("failing");
    expect(
      syncState(with_({ sync: { ...failing, lastSucceededAt: "2026-11-15T11:00:02Z" } })),
    ).toBe("failing");
    expect(cantSync(with_({ sync: failing }))).toBe(true);
    expect(lastSyncFailed(with_({ sync: failing }))).toBe(false);
  });

  it("isn't failing after one sync that failed: its last sync failed, and that's all", () => {
    const once = { lastError: "Entra refused.", lastErrorAt: "2026-11-15T12:01:00Z" };
    const after = with_({ sync: { ...once, lastSucceededAt: "2026-11-15T12:00:02Z" } });
    expect(syncState(after)).toBe("synced");
    expect(syncState(with_({ sync: once }))).toBe("never");
    expect(cantSync(after)).toBe(false);
    expect(lastSyncFailed(after)).toBe(true);
    expect(lastSyncFailed(never)).toBe(false);
  });

  it("is stopped while its write mode is Insufficient, as the server records it", () => {
    // A sync that Insufficient stops keeps its error and counts no failure:
    // failingSince stays as it was, null here.
    const stopped = with_({
      mode: "insufficient",
      sync: { lastError: "Grant Application.Read.All.", lastErrorAt: "2026-11-15T12:01:00Z" },
    });
    expect(syncState(stopped)).toBe("stopped");
    expect(cantSync(stopped)).toBe(true);
    expect(lastSyncFailed(stopped)).toBe(false);
    // Whether or not it once synced, or its syncs were failing before.
    expect(
      syncState(
        with_({
          mode: "insufficient",
          sync: { lastSucceededAt: "2026-11-15T11:00:00Z", failingSince: "2026-11-15T11:40:00Z" },
        }),
      ),
    ).toBe("stopped");
  });

  it("reads a failingSince the API leaves out as not failing", () => {
    const sync: Partial<EntraTenant["sync"]> = { ...never.sync };
    delete sync.failingSince;
    const left = { ...never, sync } as EntraTenant;
    expect(syncState(left)).toBe("never");
    expect(cantSync(left)).toBe(false);
  });

  it("can't sync while it's failing or its write mode is Insufficient", () => {
    expect(cantSync(never)).toBe(false);
    expect(cantSync(with_({ mode: "read_only" }))).toBe(false);
    expect(cantSync(with_({ mode: "insufficient" }))).toBe(true);
    expect(cantSync(with_({ sync: { failingSince: "2026-11-15T11:40:00Z" } }))).toBe(true);
  });
});

describe("an Entra tenant's Client secret lifetime limit", () => {
  const limit = (p: EntraTenant["passwordLifetime"]) =>
    passwordLifetime({ ...never, passwordLifetime: p });

  it("says what to grant only when a permission would let Lookout read it", () => {
    expect(limit({ status: "unreadable", maxLifetime: null, days: null })).toMatch(
      /grant the connection Policy\.Read\.ApplicationConfiguration/,
    );
    const unsupported = limit({ status: "unsupported", maxLifetime: null, days: null });
    expect(unsupported).toBe("Not offered in this Entra tenant");
    expect(unsupported).not.toMatch(/grant|Policy/);
    expect(limit({ status: "set", maxLifetime: "P90D", days: 90 })).toBe(
      "90 days (app management policy)",
    );
  });
});

describe("an Entra tenant's page", () => {
  it("stops reloading once the API refuses it, and keeps on through what may pass", () => {
    expect(keepsReloading(null)).toBe(true);
    expect(keepsReloading(new ApiError(404, "not_found", "No such Entra tenant."))).toBe(false);
    expect(keepsReloading(new ApiError(403, "forbidden", "Admins only."))).toBe(false);
    expect(keepsReloading(new ApiError(400, "bad_request", "Not a tenant ID."))).toBe(false);
    expect(keepsReloading(new ApiError(503, "unavailable", "Try again."))).toBe(true);
    // A timeout, or too many requests, passes.
    expect(keepsReloading(new ApiError(408, "timeout", "Took too long."))).toBe(true);
    expect(keepsReloading(new ApiError(429, "too_many_requests", "Slow down."))).toBe(true);
    expect(keepsReloading(new Error("offline"))).toBe(true);
  });
});

describe("the Entra tenants table's order", () => {
  it("puts those that can't sync first, then those never synced, then the rest, each by name", () => {
    const named = (displayName: string, t: EntraTenant = never) => ({ ...t, displayName });
    const synced = with_({ sync: { lastSucceededAt: "2026-11-15T12:00:02Z" } });
    const failing = with_({ sync: { failingSince: "2026-11-15T11:40:00Z" } });
    // One failed sync is just synced, sorted by name.
    const once = with_({ sync: { ...synced.sync, lastError: "Entra refused." } });
    const insufficient = with_({
      mode: "insufficient",
      sync: { ...synced.sync, lastError: "Grant Application.Read.All." },
    });
    const first = with_({ sync: { inProgress: true } });
    const order = sortTenants([
      named("contoso", synced),
      named("Adatum", synced),
      named("Wide World", first),
      named("Fabrikam", never),
      named("Tailspin", insufficient),
      named("Northwind", failing),
      named("Alpine", once),
    ]).map((t) => t.displayName);
    expect(order).toEqual([
      "Northwind",
      "Tailspin",
      "Fabrikam",
      "Wide World",
      "Adatum",
      "Alpine",
      "contoso",
    ]);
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

describe("how an Entra tenant syncs, in words", () => {
  it("says how often in seconds under two minutes, then minutes, then hours", () => {
    expect(everyWords(30)).toBe("every 30 seconds");
    expect(everyWords(60)).toBe("every 60 seconds");
    expect(everyWords(90)).toBe("every 90 seconds");
    expect(everyWords(120)).toBe("every 2 minutes");
    expect(everyWords(300)).toBe("every 5 minutes");
    expect(everyWords(330)).toBe("every 330 seconds");
    expect(everyWords(3600)).toBe("every hour");
  });

  it("says delta query or list sync, with the interval it really gets", () => {
    expect(syncModeWords(never)).toBe("Delta query, every 60 seconds");
    expect(syncModeWords(with_({ sync: { intervalSeconds: 1800 } }))).toBe(
      "Delta query, every 30 minutes",
    );
    expect(syncModeWords(with_({ sync: { mode: "list", intervalSeconds: 300 } }))).toBe(
      "List sync, every 5 minutes",
    );
    expect(syncModeWords(with_({ sync: { mode: "list", intervalSeconds: 3600 } }))).toBe(
      "List sync, every hour",
    );
  });
});

describe("the Entra tenant page's Activity filters", () => {
  const team = "7e7e7e7e-0000-4000-8000-000000000001";
  it("are kept with its tab, less the Entra tenant it fixes", () => {
    expect(
      validateEntraTenantSearch({
        tab: "activity",
        group: "connections",
        teamId: team,
        entraTenantId: never.tenantId,
      }),
    ).toEqual({ tab: "activity", group: "connections", teamId: team });
    expect(validateEntraTenantSearch({ tab: "details", group: "connections" })).toEqual({
      tab: "details",
    });
  });
});

describe("validateEntraTenantsSearch", () => {
  it.each([true, "true"])("keeps can't sync, from %j", (cantSync) => {
    expect(validateEntraTenantsSearch({ cantSync })).toEqual({ cantSync: true });
  });

  it.each([{}, { cantSync: false }, { cantSync: "yes" }, { x: 1 }])(
    "shows all for %j",
    (search) => {
      expect(validateEntraTenantsSearch(search)).toEqual({});
    },
  );
});
