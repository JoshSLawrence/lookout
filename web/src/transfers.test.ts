import { describe, expect, it } from "vitest";

import type { RotationValue } from "./api/client";
import { transferSource, transferredThings } from "./transfers";

describe("transferredThings", () => {
  it.each([
    [3, 1, "Its 3 Rotation bindings, 1 exemption and its Notes go"],
    [1, 0, "Its 1 Rotation binding and its Notes go"],
    [0, 2, "Its 2 exemptions and its Notes go"],
    [0, 0, "Its Notes go"],
  ])("%i bindings and %i exemptions", (bindings, exemptions, want) => {
    const b = Array.from({ length: bindings }, () => ({}) as never);
    expect(transferredThings({ bindings: b, exemptions })).toBe(want);
  });
});

describe("transferSource", () => {
  const v = (source: RotationValue["source"]): RotationValue => ({
    days: 30,
    source,
    lockedBy: null,
  });
  it("names the Team whose default it is", () => {
    expect(transferSource(v("team"), "Payments")).toBe("Payments Team default");
    expect(transferSource(v("organization"), "Payments")).toBe("Organization default");
    expect(transferSource(v("binding"), "Payments")).toBe("this binding’s own");
  });
});
