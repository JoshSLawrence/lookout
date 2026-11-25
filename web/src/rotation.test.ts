import { describe, expect, it } from "vitest";

import type { RotationBinding } from "./api/client";
import {
  FAILING_REFRESH_MS,
  ROTATION_REFRESH_MS,
  rotationRefetchMs,
  waitAdjective,
  waitLabel,
  whyNotWait,
} from "./rotation";

/** A binding, with only what these look at. */
function binding(over: Partial<RotationBinding> = {}): RotationBinding {
  return {
    state: "active",
    rotationQueued: false,
    rotation: null,
    currentClientSecret: null,
    ...over,
  } as RotationBinding;
}

const rotation = {
  startedAt: "2026-11-24T14:02:00Z",
  createdAt: null,
  writesAt: null,
  writeNow: null,
};

describe("rotationRefetchMs", () => {
  const queued = binding({ rotationQueued: true });
  const failing = binding({ rotationQueued: true, state: "failing" });
  const rotating = binding({ rotation });
  it.each<[string, RotationBinding[], number | false]>([
    ["no bindings", [], false],
    ["nothing to wait for", [binding()], false],
    [
      "a paused binding’s queued rotation",
      [binding({ rotationQueued: true, state: "paused" })],
      false,
    ],
    ["a queued rotation", [queued], ROTATION_REFRESH_MS],
    ["one in progress", [rotating], ROTATION_REFRESH_MS],
    ["a failing binding’s queued rotation", [failing], FAILING_REFRESH_MS],
    [
      "a failing binding’s in progress",
      [binding({ rotation, state: "failing" })],
      ROTATION_REFRESH_MS,
    ],
    ["a failing binding’s, and another’s", [failing, queued], ROTATION_REFRESH_MS],
  ])("with %s", (_, bindings, want) => {
    expect(rotationRefetchMs(bindings)).toBe(want);
  });

  it("is slower for a failing binding", () => {
    expect(FAILING_REFRESH_MS).toBeGreaterThan(ROTATION_REFRESH_MS);
  });
});

describe("whyNotWait", () => {
  const now = Date.parse("2026-11-24T14:00:00Z");
  const expiring = (seconds: number) =>
    binding({
      currentClientSecret: {
        endAt: new Date(now + seconds * 1000).toISOString(),
      } as RotationBinding["currentClientSecret"],
    });
  it.each<[string, RotationBinding, ReturnType<typeof whyNotWait>]>([
    ["is broken", binding({ state: "broken" }), "broken"],
    ["has no current client secret", binding(), null],
    ["has expired", expiring(0), "expired"],
    ["expires during the wait", expiring(300), "expiring"],
    ["expires within a minute of its end", expiring(659), "expiring"],
    ["expires a minute after its end", expiring(660), null],
  ])("when it %s", (_, b, want) => {
    expect(whyNotWait(b, 600, now)).toBe(want);
  });
});

it.each([
  [600, "10 minutes", "10-minute"],
  [60, "1 minute", "1-minute"],
  [30, "30 seconds", "30-second"],
  [1, "1 second", "1-second"],
  [90, "90 seconds", "90-second"],
])("says %i seconds in words", (seconds, label, adjective) => {
  expect(waitLabel(seconds)).toBe(label);
  expect(waitAdjective(seconds)).toBe(adjective);
});
