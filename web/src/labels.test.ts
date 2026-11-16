import { describe, expect, it } from "vitest";

import { describeCleanup, describeExpiry } from "./labels";

const now = Date.parse("2026-11-16T12:00:00Z");
const HOUR = 60 * 60 * 1000;
const DAY = 24 * HOUR;
const at = (ms: number) => new Date(now + ms).toISOString();

describe("describeExpiry", () => {
  it("rounds to the nearest day beyond two days", () => {
    // A 180-day client secret created a few seconds ago.
    expect(describeExpiry(at(180 * DAY - 5000), now)).toBe("Expires in 180 days");
    expect(describeExpiry(at(179 * DAY + 13 * HOUR), now)).toBe("Expires in 180 days");
    expect(describeExpiry(at(179 * DAY + 11 * HOUR), now)).toBe("Expires in 179 days");
    expect(describeExpiry(at(2 * DAY), now)).toBe("Expires in 2 days");
    expect(describeExpiry(at(-3 * DAY - HOUR), now)).toBe("Expired 3 days ago");
  });

  it("counts hours under two days, so a day is never 47 hours", () => {
    expect(describeExpiry(at(47 * HOUR), now)).toBe("Expires in 47 hours");
    expect(describeExpiry(at(5 * HOUR + 10 * 60 * 1000), now)).toBe("Expires in 5 hours");
    expect(describeExpiry(at(10 * 60 * 1000), now)).toBe("Expires in 1 hour");
    expect(describeExpiry(at(-2 * HOUR), now)).toBe("Expired 2 hours ago");
  });

  it("says when there's no expiry", () => {
    expect(describeExpiry(null, now)).toBe("No expiry");
  });
});

describe("describeCleanup", () => {
  it("says when a superseded client secret is cleaned up", () => {
    expect(describeCleanup(at(12 * DAY), now)).toBe("Cleanup in 12 days");
    expect(describeCleanup(at(3 * HOUR), now)).toBe("Cleanup in 3 hours");
    expect(describeCleanup(at(-HOUR), now)).toBe("Cleanup due");
  });
});
