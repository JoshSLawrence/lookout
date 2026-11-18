import { describe, expect, it } from "vitest";

import {
  auditRangeError,
  earliestToDay,
  isFiltered,
  toAuditQuery,
  validateAuditSearch,
} from "./auditFilters";

const id = "7E7E7E7E-0000-4000-8000-000000000001";

describe("validateAuditSearch", () => {
  it("keeps the filters the API accepts, and drops the rest", () => {
    expect(
      validateAuditSearch({
        from: "2026-11-01",
        to: "2026-02-31",
        actor: "nobody",
        group: "claims",
        teamId: id,
        appRegistrationId: "not-a-uuid",
        entraTenantId: 42,
        cursor: "5",
      }),
    ).toEqual({ from: "2026-11-01", group: "claims", teamId: id.toLowerCase() });
  });

  it("prefers an action to its group, and takes system as the actor", () => {
    expect(
      validateAuditSearch({ group: "claims", action: "app_registration.claimed", actor: "system" }),
    ).toEqual({ action: "app_registration.claimed", actor: "system" });
  });
});

describe("since and until", () => {
  it("keeps exact moments with an offset, as UTC, and drops the rest", () => {
    expect(
      validateAuditSearch({
        since: "2026-11-16T08:00:00+09:00",
        until: "2026-11-23T08:00:00.123456Z",
      }),
    ).toEqual({ since: "2026-11-15T23:00:00.000Z", until: "2026-11-23T08:00:00.123Z" });
    for (const bad of [
      "2026-11-16",
      "2026-11-16T08:00:00",
      "yesterday",
      "2026-13-40T08:00:00Z",
      42,
    ]) {
      expect(validateAuditSearch({ since: bad, until: bad })).toEqual({});
    }
  });

  it("asks for exactly the period, ahead of the days", () => {
    expect(
      toAuditQuery({
        from: "2026-11-01",
        to: "2026-11-30",
        since: "2026-11-15T23:00:00.000Z",
        until: "2026-11-22T23:00:00.000Z",
      }),
    ).toEqual({ from: "2026-11-15T23:00:00.000Z", to: "2026-11-22T23:00:00.000Z" });
    expect(toAuditQuery({ to: "2026-12-31", since: "2026-11-15T23:00:00.000Z" })).toEqual({
      from: "2026-11-15T23:00:00.000Z",
      to: new Date(2027, 0, 1).toISOString(),
    });
  });

  it("refuses a period that ends before it starts", () => {
    expect(
      auditRangeError({ since: "2026-11-15T23:00:00.000Z", until: "2026-11-22T23:00:00.000Z" }),
    ).toBeNull();
    expect(
      auditRangeError({ since: "2026-11-22T23:00:00.000Z", until: "2026-11-15T23:00:00.000Z" }),
    ).toMatch(/ends before it starts/);
  });

  it("refuses a mixed range whose To date ends before the link's since", () => {
    // Since mid-15 Dec in the browser's time zone; To 10 Dec ends at the
    // start of 11 Dec, before it.
    const since = new Date(2026, 11, 15, 12).toISOString();
    expect(auditRangeError({ since, to: "2026-12-10" })).toMatch(/ends before it starts/);
    expect(auditRangeError({ since, to: "2026-12-15" })).toBeNull();
    expect(auditRangeError({ from: "2026-12-20", until: since })).toMatch(/ends before it starts/);
  });
});

describe("earliestToDay", () => {
  it("is the From date, or the day a link's since falls on", () => {
    expect(
      earliestToDay({ from: "2026-12-01", since: new Date(2026, 11, 15, 12).toISOString() }),
    ).toBe("2026-12-01");
    expect(earliestToDay({ since: new Date(2026, 11, 15, 12).toISOString() })).toBe("2026-12-15");
    expect(earliestToDay({})).toBeUndefined();
  });
});

describe("toAuditQuery", () => {
  it("asks for whole days in the browser's time zone, to exclusive", () => {
    expect(toAuditQuery({ from: "2026-12-31", to: "2026-12-31", actor: "system" })).toEqual({
      from: new Date(2026, 11, 31).toISOString(),
      to: new Date(2027, 0, 1).toISOString(),
      actor: "system",
    });
  });
});

describe("auditRangeError", () => {
  it("allows a one-day range and refuses an inverted one", () => {
    expect(auditRangeError({ from: "2026-11-01", to: "2026-11-01" })).toBeNull();
    expect(auditRangeError({ from: "2026-11-02", to: "2026-11-01" })).toMatch(/on or after/);
  });
});

describe("isFiltered", () => {
  it("is true once any filter is set", () => {
    expect(isFiltered({})).toBe(false);
    expect(isFiltered({ teamId: id })).toBe(true);
  });
});
