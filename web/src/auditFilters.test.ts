import { describe, expect, it } from "vitest";

import { auditRangeError, isFiltered, toAuditQuery, validateAuditSearch } from "./auditFilters";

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
