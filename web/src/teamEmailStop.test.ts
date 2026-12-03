import { describe, expect, it } from "vitest";

import type { MyTeamEmail } from "./api/client";
import { stopOutcome, validateStopSearch } from "./teamEmailStop";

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
