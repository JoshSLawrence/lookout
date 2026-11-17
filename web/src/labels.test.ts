import { describe, expect, it } from "vitest";

import type { AppRegistration } from "./api/client";
import { clientSecretBadge, describeCleanup, describeExpiry, expiryTone } from "./labels";
import { selfRotation } from "./test/handlers";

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

describe("expiryTone", () => {
  // Each case: the time left, the text describeExpiry shows, and the tone.
  it.each([
    [-1 * HOUR, "Expired 1 hour ago", "danger"],
    [47 * HOUR, "Expires in 47 hours", "danger"],
    [6 * DAY + 11 * HOUR, "Expires in 6 days", "danger"],
    [6 * DAY + 13 * HOUR, "Expires in 7 days", "warning"],
    [29 * DAY + 11 * HOUR, "Expires in 29 days", "warning"],
    [29 * DAY + 13 * HOUR, "Expires in 30 days", "neutral"],
    [31 * DAY, "Expires in 31 days", "neutral"],
  ])("agrees with the text at %d ms: %s is %s", (ms, text, tone) => {
    expect(describeExpiry(at(ms), now)).toBe(text);
    expect(expiryTone(at(ms), now)).toBe(tone);
  });

  it("is outline with no expiry", () => {
    expect(expiryTone(null, now)).toBe("outline");
  });
});

describe("describeCleanup", () => {
  it("says when a superseded client secret is cleaned up", () => {
    expect(describeCleanup(at(12 * DAY), now)).toBe("Cleanup in 12 days");
    expect(describeCleanup(at(3 * HOUR), now)).toBe("Cleanup in 3 hours");
    expect(describeCleanup(at(-HOUR), now)).toBe("Cleanup due");
  });
});

describe("clientSecretBadge", () => {
  const secret = {
    id: "5f5f5f5f-0000-4000-8000-000000000001",
    keyId: "5e5e5e5e-0000-4000-8000-000000000001",
    displayName: "connection",
    hint: "abc",
    startAt: null,
    endAt: null,
    managed: false,
    superseded: false,
    orphaned: false,
  };
  const app = (sr: AppRegistration["selfRotation"]) => ({ selfRotation: sr }) as AppRegistration;

  it("says a connection's client secret is Lookout's, never unmanaged", () => {
    expect(clientSecretBadge(secret, app(selfRotation()))).toBe("Self-rotated");
    expect(clientSecretBadge(secret, app(selfRotation({ clientSecretKeyId: null })))).toBe(
      "Lookout connection",
    );
    expect(clientSecretBadge({ ...secret, superseded: true }, app(selfRotation()))).toBe(
      "Superseded",
    );
  });

  it("says managed or unmanaged otherwise", () => {
    expect(clientSecretBadge(secret, app(null))).toBe("Unmanaged");
    expect(clientSecretBadge({ ...secret, managed: true }, app(null))).toBe("Managed");
  });
});
