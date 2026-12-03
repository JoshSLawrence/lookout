import { describe, expect, it } from "vitest";

import type { MyTeamEmail } from "./api/client";
import { adminStopOutcome } from "./organizationAdminEmail";
import { splitStopSearch, stopOutcome, validateStopSearch } from "./teamEmailStop";

const payments: MyTeamEmail = {
  team: { id: "7e7e7e7e-0000-4000-8000-000000000001", name: "Payments" },
  role: "owner",
  digest: { cadence: "weekly", time: "08:00", weekday: "monday", monthDay: 1 },
  receives: { digest: true, routine: false, attention: true },
};

describe("validateStopSearch", () => {
  it("keeps the link's parameters as text, and nothing else", () => {
    expect(validateStopSearch({ team: payments.team.id, stop: "routine", other: "x" })).toEqual({
      team: payments.team.id,
      stop: "routine",
    });
    expect(validateStopSearch({})).toEqual({});
    // A value the router parsed as something else is kept, as text, so the
    // page can say the link is wrong.
    expect(validateStopSearch({ stop: 3 })).toEqual({ stop: "3" });
    expect(validateStopSearch({ team: "x".repeat(500) }).team).toHaveLength(64);
  });
});

describe("stopOutcome", () => {
  const teams = [payments];
  it("isn't a stop link without either parameter", () => {
    expect(stopOutcome({}, teams)).toBeUndefined();
  });

  it("confirms a group that's on", () => {
    expect(stopOutcome({ team: payments.team.id, stop: "digest" }, teams)).toEqual({
      kind: "confirm",
      team: payments,
      group: "digest",
    });
    // Whatever the ID's case.
    expect(stopOutcome({ team: payments.team.id.toUpperCase(), stop: "digest" }, teams)?.kind).toBe(
      "confirm",
    );
  });

  it("says a group is off already", () => {
    expect(stopOutcome({ team: payments.team.id, stop: "routine" }, teams)?.kind).toBe(
      "already-off",
    );
  });

  it("confirms a Team owner's Needs attention, as any Team member's", () => {
    expect(stopOutcome({ team: payments.team.id, stop: "attention" }, teams)).toEqual({
      kind: "confirm",
      team: payments,
      group: "attention",
    });
  });

  it("says a Team isn't the Account's", () => {
    expect(
      stopOutcome({ team: "7e7e7e7e-0000-4000-8000-000000000009", stop: "routine" }, teams),
    ).toEqual({ kind: "not-member" });
  });

  it.each([
    [{ team: payments.team.id, stop: "everything" }],
    [{ team: payments.team.id }],
    [{ stop: "routine" }],
    [{ team: "payments", stop: "routine" }],
    [{ team: payments.team.id, stop: "Routine" }],
  ])("refuses a link it can't read: %o", (search) => {
    expect(stopOutcome(search, teams)).toEqual({ kind: "invalid" });
  });
});

// An Organization admin's stop link (admin-email.md slice 4):
// ?as=organization-admin&stop={routine|attention|claim_requests}.
describe("splitStopSearch", () => {
  it("keeps as, so an Organization admin's link reaches its own handling", () => {
    expect(validateStopSearch({ as: "organization-admin", stop: "attention" })).toEqual({
      as: "organization-admin",
      stop: "attention",
    });
  });

  it("sends an Organization admin's link to the admin's card, and not to From your Teams", () => {
    const link = { as: "organization-admin", stop: "attention" };
    expect(splitStopSearch(link)).toEqual({ admin: link });
    // Even with a Team in it: as says whose it is.
    const both = { as: "organization-admin", team: payments.team.id, stop: "routine" };
    expect(splitStopSearch(both)).toEqual({ admin: both });
  });

  it("sends a Team's link, as before, to From your Teams", () => {
    const link = { team: payments.team.id, stop: "routine" };
    expect(splitStopSearch(link)).toEqual({ team: link });
    expect(stopOutcome(link, [payments])?.kind).toBe("already-off");
    // A stop alone, or any other as, is a Team's that it can't read.
    expect(splitStopSearch({ stop: "routine" })).toEqual({ team: { stop: "routine" } });
    expect(splitStopSearch({ as: "team-owner", stop: "routine" })).toEqual({
      team: { as: "team-owner", stop: "routine" },
    });
    expect(stopOutcome({ as: "team-owner", stop: "routine" }, [payments])).toEqual({
      kind: "invalid",
    });
  });

  it("is no link without any of its parameters", () => {
    expect(splitStopSearch({})).toEqual({});
  });

  it("is no link, and no warning, with another as and no Team or group, as before", () => {
    expect(splitStopSearch({ as: "foo" })).toEqual({});
    expect(stopOutcome({ as: "foo" }, [payments])).toBeUndefined();
    // An admin's link with no group is still an admin's, which it can't read.
    expect(splitStopSearch({ as: "organization-admin" })).toEqual({
      admin: { as: "organization-admin" },
    });
  });
});

describe("adminStopOutcome", () => {
  const receives = { routine: false, attention: true, claimRequests: true };

  it("confirms a group that's on, by the name the server stores", () => {
    expect(adminStopOutcome({ as: "organization-admin", stop: "attention" }, receives)).toEqual({
      kind: "confirm",
      group: "attention",
    });
    expect(
      adminStopOutcome({ as: "organization-admin", stop: "claim_requests" }, receives),
    ).toEqual({ kind: "confirm", group: "claimRequests" });
  });

  it("says a group is off already", () => {
    expect(adminStopOutcome({ as: "organization-admin", stop: "routine" }, receives)).toEqual({
      kind: "already-off",
      group: "routine",
    });
  });

  it("says the reader isn't an Organization admin", () => {
    expect(adminStopOutcome({ as: "organization-admin", stop: "routine" }, null)).toEqual({
      kind: "not-admin",
    });
  });

  it.each([
    [{ as: "organization-admin" }],
    [{ as: "organization-admin", stop: "everything" }],
    [{ as: "organization-admin", stop: "digest" }],
    [{ as: "organization-admin", stop: "claimRequests" }],
    [{ as: "organization-admin", stop: "toString" }],
    [{ as: "organization-admin", stop: "Attention" }],
  ])("refuses a link it can't read, admin or not: %o", (search) => {
    expect(adminStopOutcome(search, receives)).toEqual({ kind: "invalid" });
    expect(adminStopOutcome(search, null)).toEqual({ kind: "invalid" });
  });
});
