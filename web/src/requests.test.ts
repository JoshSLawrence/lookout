import { describe, expect, it } from "vitest";

import type { ClaimRequest, MembershipRequest } from "./api/client";
import { requestItem, requestName, requestSearchFields, validateRequestsSearch } from "./requests";
import { matches } from "./search";

const payments = { id: "7e7e7e7e-0000-4000-8000-000000000001", name: "Payments" };
const billing = { id: "7e7e7e7e-0000-4000-8000-000000000002", name: "Billing" };

function claim(id: string, over: Partial<ClaimRequest> = {}): ClaimRequest {
  return {
    id,
    appRegistration: {
      id: "c1c1c1c1-0000-4000-8000-000000000001",
      displayName: "Data Export",
      appId: "e1e1e1e1-0000-4000-8000-000000000001",
      entraTenantId: "aaaaaaaa-1111-4111-8111-111111111111",
    },
    team: payments,
    requestedBy: { id: "11111111-0000-4000-8000-000000000001", displayName: "Avery Operator" },
    justification: "Payments runs the export.",
    status: "pending",
    createdAt: "2026-11-15T12:00:00Z",
    decidedAt: null,
    decidedBy: null,
    reason: null,
    automatic: false,
    canDecide: false,
    canCancel: false,
    ...over,
  };
}

function membership(id: string, over: Partial<MembershipRequest> = {}): MembershipRequest {
  return {
    id,
    team: payments,
    requestedBy: { id: "22222222-0000-4000-8000-000000000002", displayName: "Alex Chen" },
    message: null,
    status: "pending",
    createdAt: "2026-11-15T12:00:00Z",
    decidedAt: null,
    decidedBy: null,
    reason: null,
    automatic: false,
    canDecide: false,
    canCancel: false,
    ...over,
  };
}

// Which requests are on which tab, filtered and searched, is the API's
// now: httpapi's TestRequestsAreTheListsByKind holds it to the lists by
// kind.

describe("requestItem", () => {
  it("takes a request as the API lists it, by its kind", () => {
    const c = claim("a");
    const m = membership("b");
    expect(requestItem({ kind: "claim", claimRequest: c })).toEqual({ kind: "claim", request: c });
    expect(requestItem({ kind: "membership", membershipRequest: m })).toEqual({
      kind: "membership",
      request: m,
    });
  });
});

describe("requestSearchFields", () => {
  const c = requestItem({ kind: "claim", claimRequest: claim("a", { team: billing }) });
  const m = requestItem({ kind: "membership", membershipRequest: membership("b") });

  it("looks at who asked, the Team, and the app registration's name and ID, as the API does", () => {
    expect(matches(requestSearchFields(c), "avery")).toBe(true);
    expect(matches(requestSearchFields(c), "billing")).toBe(true);
    expect(matches(requestSearchFields(c), "export data")).toBe(true);
    expect(matches(requestSearchFields(c), "e1e1e1e1")).toBe(true);
    expect(matches(requestSearchFields(c), "payments")).toBe(false);
    expect(matches(requestSearchFields(m), "alex payments")).toBe(true);
    expect(matches(requestSearchFields(m), "export")).toBe(false);
  });
});

describe("requestName", () => {
  it("names a request as its buttons do", () => {
    const c = requestItem({ kind: "claim", claimRequest: claim("a") });
    const m = requestItem({
      kind: "membership",
      membershipRequest: membership("b", { requestedBy: null }),
    });
    expect(requestName(c)).toBe("the Payments Team’s request for Data Export");
    expect(requestName(m)).toBe("a former member’s request to join the Payments Team");
  });
});

describe("validateRequestsSearch", () => {
  it("keeps a valid tab, kind and Team", () => {
    expect(
      validateRequestsSearch({
        tab: "yours",
        kind: "membership",
        teamId: payments.id.toUpperCase(),
      }),
    ).toEqual({ tab: "yours", kind: "membership", teamId: payments.id });
  });

  it("drops what it doesn't know", () => {
    expect(validateRequestsSearch({ tab: "all", kind: "join", teamId: "payments", x: 1 })).toEqual(
      {},
    );
  });

  it("keeps a search, trimmed and cut to 200 characters, and drops one of only spaces", () => {
    expect(validateRequestsSearch({ q: "  payroll  " })).toEqual({ q: "payroll" });
    expect(validateRequestsSearch({ q: 2026 })).toEqual({ q: "2026" });
    expect(validateRequestsSearch({ q: "   " })).toEqual({});
    expect(validateRequestsSearch({ q: "x".repeat(250) })).toEqual({ q: "x".repeat(200) });
  });

  it("drops To decide, the first tab, which has no parameter", () => {
    expect(validateRequestsSearch({ tab: "decide", kind: "claim" })).toEqual({ kind: "claim" });
  });
});
