import { describe, expect, it } from "vitest";

import { transferredThings } from "./transfers";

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
