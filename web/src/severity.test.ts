import { describe, expect, it } from "vitest";

import { formatShare, manyFloor, manyPercent, severity } from "./severity";

describe("severity", () => {
  it("is None at 0, whatever the total", () => {
    expect(severity(0, 1)).toBe("none");
    expect(severity(0, 1012)).toBe("none");
  });

  it("has nothing to judge with no total", () => {
    expect(severity(0, 0)).toBeUndefined();
  });

  it("turns Many at exactly 10% of the total", () => {
    expect(manyPercent).toBe(10);
    expect(severity(9, 100)).toBe("some");
    expect(severity(10, 100)).toBe("many");
    expect(severity(100, 1001)).toBe("some");
    expect(severity(101, 1010)).toBe("many");
    // Exactly 10%, where the share in floating point might fall just short.
    expect(severity(3, 30)).toBe("many");
    expect(severity(7, 70)).toBe("many");
  });

  it("is never Many below a count of 3", () => {
    expect(manyFloor).toBe(3);
    expect(severity(1, 2)).toBe("some");
    expect(severity(2, 2)).toBe("some");
    expect(severity(3, 3)).toBe("many");
  });

  it("is Some for a small share of a large total", () => {
    expect(severity(10, 1012)).toBe("some");
    expect(severity(312, 1012)).toBe("many");
  });
});

describe("formatShare", () => {
  it("rounds to a whole percentage", () => {
    expect(formatShare(312, 1012)).toBe("31%");
    expect(formatShare(1, 2)).toBe("50%");
    expect(formatShare(1, 100)).toBe("1%");
  });

  it("says <1% for a share under 1%, but not for none", () => {
    expect(formatShare(4, 1012)).toBe("<1%");
    expect(formatShare(0, 1012)).toBe("0%");
  });

  it("says 99% unless it's all of them", () => {
    expect(formatShare(999, 1000)).toBe("99%");
    expect(formatShare(1000, 1000)).toBe("100%");
    expect(formatShare(3, 3)).toBe("100%");
  });

  it("is 0% with no total", () => {
    expect(formatShare(0, 0)).toBe("0%");
  });
});
