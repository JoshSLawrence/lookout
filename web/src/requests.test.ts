import { describe, expect, it } from "vitest";

import type { ClaimRequest, MembershipRequest } from "./api/client";
import {
  filterRequests,
  mergeRequests,
  partitionRequests,
  requestName,
  toDecideCount,
  validateRequestsSearch,
} from "./requests";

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

const ids = (rs: { request: { id: string } }[]) => rs.map((r) => r.request.id);

describe("partitionRequests", () => {
  it("puts in To decide only what the API says the Account may decide, oldest first", () => {
    const pending = mergeRequests(
      [
        claim("c-decide", { canDecide: true, createdAt: "2026-11-15T13:00:00Z" }),
        claim("c-team", { createdAt: "2026-11-15T11:00:00Z" }),
      ],
      [
        membership("m-decide", { canDecide: true, createdAt: "2026-11-15T10:00:00Z" }),
        membership("m-own", { canCancel: true, createdAt: "2026-11-15T12:00:00Z" }),
      ],
    );
    const { decide, yours, teams } = partitionRequests(pending, []);
    expect(ids(decide)).toEqual(["m-decide", "c-decide"]);
    expect(ids(yours)).toEqual(["m-own"]);
    expect(ids(teams)).toEqual(["c-team"]);
  });

  it("shows a plain member nothing to decide, and only their own requests under Yours", () => {
    const { decide, yours, teams } = partitionRequests(
      mergeRequests(
        [claim("c-own", { canCancel: true }), claim("c-team")],
        [membership("m-own", { canCancel: true })],
      ),
      [],
    );
    expect(decide).toEqual([]);
    expect(ids(yours)).toEqual(["c-own", "m-own"]);
    // A teammate's claim request is apart from them.
    expect(ids(teams)).toEqual(["c-team"]);
  });

  it("keeps a request the Account may both decide and cancel in both tabs", () => {
    const { decide, yours, teams } = partitionRequests(
      mergeRequests([claim("c-admin-own", { canDecide: true, canCancel: true })], []),
      [],
    );
    expect(ids(decide)).toEqual(["c-admin-own"]);
    expect(ids(yours)).toEqual(["c-admin-own"]);
    expect(teams).toEqual([]);
  });

  it("merges the decided ones, newest decision first", () => {
    const { decided } = partitionRequests(
      [],
      mergeRequests(
        [claim("c-old", { status: "approved", decidedAt: "2026-11-10T00:00:00Z" })],
        [
          membership("m-new", { status: "denied", decidedAt: "2026-11-12T00:00:00Z" }),
          membership("m-mid", { status: "cancelled", decidedAt: "2026-11-11T00:00:00Z" }),
        ],
      ),
    );
    expect(ids(decided)).toEqual(["m-new", "m-mid", "c-old"]);
  });
});

describe("filterRequests", () => {
  const all = mergeRequests(
    [claim("c-payments"), claim("c-billing", { team: billing })],
    [membership("m-payments"), membership("m-billing", { team: billing })],
  );

  it("keeps everything without filters", () => {
    expect(ids(filterRequests(all, {}))).toEqual([
      "c-payments",
      "c-billing",
      "m-payments",
      "m-billing",
    ]);
  });

  it("filters by kind", () => {
    expect(ids(filterRequests(all, { kind: "claim" }))).toEqual(["c-payments", "c-billing"]);
    expect(ids(filterRequests(all, { kind: "membership" }))).toEqual(["m-payments", "m-billing"]);
  });

  it("filters by Team, and by kind and Team together", () => {
    expect(ids(filterRequests(all, { teamId: billing.id }))).toEqual(["c-billing", "m-billing"]);
    expect(ids(filterRequests(all, { kind: "membership", teamId: billing.id }))).toEqual([
      "m-billing",
    ]);
  });
});

describe("toDecideCount", () => {
  it("counts the pending requests of both kinds the Account may decide", () => {
    expect(
      toDecideCount(
        [claim("a", { canDecide: true }), claim("b")],
        [membership("c", { canDecide: true }), membership("d", { canCancel: true })],
      ),
    ).toBe(2);
    expect(toDecideCount(undefined, undefined)).toBe(0);
  });
});

describe("requestName", () => {
  it("names a request as its buttons do", () => {
    const [c, m] = mergeRequests([claim("a")], [membership("b", { requestedBy: null })]);
    expect(c && requestName(c)).toBe("the Payments Team’s request for Data Export");
    expect(m && requestName(m)).toBe("a former member’s request to join the Payments Team");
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

  it("drops To decide, the first tab, which has no parameter", () => {
    expect(validateRequestsSearch({ tab: "decide", kind: "claim" })).toEqual({ kind: "claim" });
  });
});
