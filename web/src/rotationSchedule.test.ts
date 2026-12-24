import { describe, expect, it } from "vitest";

import { datesOf, limitsOf, placeNames, scaleFor } from "./rotationSchedule";

describe("scaleFor", () => {
  it("is the smallest scale that holds the largest value with a fifth to spare", () => {
    expect(scaleFor([40, 30, 15], 180)).toBe(60);
    // 50 days leave exactly a fifth of 60, and 51 don't.
    expect(scaleFor([50, 30, 15], 180)).toBe(60);
    expect(scaleFor([51, 30, 15], 180)).toBe(90);
    expect(scaleFor([200, 30, 15], 730)).toBe(365);
    expect(scaleFor([700, 30, 15], 730)).toBe(730);
  });

  it("is never more than the Lifetime, which then fits whole", () => {
    expect(scaleFor([10, 7, 3], 27)).toBe(27);
    expect(scaleFor([85, 30, 15], 90)).toBe(90);
    // A value over the Lifetime is an error, and doesn't stretch the line.
    expect(scaleFor([200, 30, 15], 180)).toBe(180);
  });

  it("has a scale with no values, as while a box is empty", () => {
    expect(scaleFor([], 180)).toBe(60);
  });
});

describe("limitsOf", () => {
  const defaults = { headsUp: 40, rotation: 30, deletionWarning: 15 };

  it("stops a point a day short of its neighbours, the creation and expiry", () => {
    expect(limitsOf("headsUp", defaults, 180)).toEqual([31, 179]);
    expect(limitsOf("rotation", defaults, 180)).toEqual([16, 39]);
    expect(limitsOf("deletionWarning", defaults, 180)).toEqual([1, 29]);
    // A neighbour whose box has no number doesn't hold it.
    expect(limitsOf("rotation", { ...defaults, headsUp: null }, 180)).toEqual([16, 179]);
  });

  it("lets a point that's out of order back from where it is, and no further out", () => {
    expect(limitsOf("headsUp", { ...defaults, headsUp: 20 }, 180)).toEqual([20, 179]);
    expect(limitsOf("deletionWarning", { ...defaults, deletionWarning: 35 }, 180)).toEqual([1, 35]);
    expect(limitsOf("headsUp", { ...defaults, headsUp: 100 }, 90)).toEqual([31, 100]);
  });

  it("doesn't trap a point whose neighbours leave it no day", () => {
    const crossed = { headsUp: 20, rotation: 30, deletionWarning: 35 };
    expect(limitsOf("rotation", crossed, 180)).toEqual([1, 179]);
  });
});

describe("datesOf", () => {
  const days = { headsUp: 40, rotation: 30, deletionWarning: 15, gracePeriod: 3 };
  const startAt = "2026-09-01T09:00:00Z";
  const endAt = "2026-12-31T09:00:00Z";
  const on = (now: string, over = {}) =>
    datesOf(startAt, endAt, { ...days, ...over }, Date.parse(now));

  it("counts back from the client secret's own expiry, whatever its Lifetime was to be", () => {
    expect(on("2026-10-02T21:00:00Z")).toEqual({
      lifetime: 121,
      daysLeft: 89.5,
      on: {
        created: startAt,
        headsUp: "2026-11-21T09:00:00.000Z",
        rotation: "2026-12-01T09:00:00.000Z",
        deletionWarning: "2026-12-16T09:00:00.000Z",
        expires: endAt,
        gracePeriod: "2027-01-03T09:00:00.000Z",
      },
    });
  });

  it("puts Today after a rotation that's late, and has no line once it has expired", () => {
    expect(on("2026-12-11T09:00:00Z")?.daysLeft).toBe(20);
    expect(on("2026-12-31T08:59:00Z")).not.toBeNull();
    expect(on(endAt)).toBeNull();
    expect(on("2027-01-02T09:00:00Z")).toBeNull();
  });

  it("has no line without both dates, or for a life too short for its values", () => {
    expect(datesOf(null, endAt, days)).toBeNull();
    expect(datesOf(startAt, null, days)).toBeNull();
    expect(on("2026-10-02T09:00:00Z", { headsUp: 121 })).toBeNull();
  });
});

describe("placeNames", () => {
  /** Names of width, 60 by default, at each place. */
  const at = (places: number[], width = 60) => places.map((x) => ({ at: x, width }));

  it("keeps names that don't collide in one row, each centred on its point", () => {
    expect(placeNames(at([100, 200, 300]), 400)).toEqual([
      { left: 70, row: 0 },
      { left: 170, row: 0 },
      { left: 270, row: 0 },
    ]);
  });

  it("keeps the first and last inside the line's ends", () => {
    expect(placeNames(at([9, 391]), 400)).toEqual([
      { left: 0, row: 0 },
      { left: 340, row: 0 },
    ]);
  });

  it("moves a name up to 12px along to save a row, and no further", () => {
    // 8px apart at least: centred on 156, the second would start 4px short.
    expect(placeNames(at([100, 156]), 400)[1]).toEqual({ left: 138, row: 0 });
    expect(placeNames(at([100, 155]), 400)[1]).toEqual({ left: 125, row: 1 });
  });

  it("drops only the names that would cover their neighbour", () => {
    expect(placeNames(at([9, 200, 211, 222, 391]), 400).map((p) => p.row)).toEqual([0, 0, 1, 2, 0]);
  });

  it("places points that are out of order by where they are", () => {
    expect(placeNames(at([300, 100]), 400)).toEqual([
      { left: 270, row: 0 },
      { left: 70, row: 0 },
    ]);
  });
});
