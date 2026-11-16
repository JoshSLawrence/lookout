import { readFileSync } from "node:fs";
import { join } from "node:path";

import { describe, expect, it } from "vitest";

import {
  builtinDefaults,
  resolve,
  sameLifetime,
  validateDefaults,
  type Effective,
  type LifetimeDays,
  type OrganizationDefaults,
  type Overrides,
  type TenantPolicy,
  type Violation,
} from "./rotationPolicy";

// The same vectors the Go tests run against server/internal/rotationpolicy,
// so the mirror can't drift from the API's rules.
interface Expectation {
  violations: [string, string][];
  forbiddenHints?: string[];
  requiredHints?: string[];
}

interface Vectors {
  validateDefaults: (Expectation & {
    name: string;
    defaults: Partial<OrganizationDefaults>;
    policies?: TenantPolicy[];
  })[];
  resolve: (Expectation & {
    name: string;
    defaults: Partial<OrganizationDefaults>;
    overrides: Overrides;
    policy?: TenantPolicy;
    effective?: Effective;
  })[];
}

const vectors = JSON.parse(
  readFileSync(
    join(import.meta.dirname, "../../server/internal/rotationpolicy/testdata/vectors.json"),
    "utf8",
  ),
) as Vectors;

/** Each top-level key a vector gives replaces that built-in default whole. */
function defaultsFrom(patch: Partial<OrganizationDefaults>): OrganizationDefaults {
  return { ...builtinDefaults(), ...patch };
}

function check(violations: Violation[], want: Expectation) {
  for (const v of violations) expect(v.message, `${v.field} ${v.rule}`).not.toBe("");
  expect(violations.map((v) => `${v.field} ${v.rule}`).sort()).toEqual(
    want.violations.map(([field, rule]) => `${field} ${rule}`).sort(),
  );
  const messages = violations.map((v) => v.message.toLowerCase());
  for (const hint of want.forbiddenHints ?? []) {
    for (const m of messages) expect(m).not.toContain(hint.toLowerCase());
  }
  for (const hint of want.requiredHints ?? []) {
    expect(
      messages.some((m) => m.includes(hint.toLowerCase())),
      `no message suggests "${hint}":\n${messages.join("\n")}`,
    ).toBe(true);
  }
}

describe("the shared rotation policy vectors", () => {
  it("has vectors", () => {
    expect(vectors.validateDefaults.length).toBeGreaterThan(0);
    expect(vectors.resolve.length).toBeGreaterThan(0);
  });

  describe("validateDefaults", () => {
    it.each(vectors.validateDefaults.map((v) => [v.name, v] as const))("%s", (_, v) => {
      check(validateDefaults(defaultsFrom(v.defaults), v.policies), v);
    });
  });

  describe("resolve", () => {
    it.each(vectors.resolve.map((v) => [v.name, v] as const))("%s", (_, v) => {
      const got = resolve(defaultsFrom(v.defaults), v.overrides, v.policy);
      check(got.violations, v);
      if (v.violations.length === 0) expect(got.effective).toEqual(v.effective);
    });
  });
});

describe("sameLifetime", () => {
  const a: OrganizationDefaults["lifetime"] = { days: 180, locked: false, allowedDays: [365, 180] };
  it("ignores the order of the allowed Lifetimes", () => {
    const reordered: LifetimeDays[] = [180, 365];
    expect(sameLifetime(a, { ...a, allowedDays: reordered })).toBe(true);
  });
  it("sees a change of days, lock or allowed Lifetimes", () => {
    expect(sameLifetime(a, { ...a, days: 365 })).toBe(false);
    expect(sameLifetime(a, { ...a, locked: true })).toBe(false);
    expect(sameLifetime(a, { ...a, allowedDays: [180] })).toBe(false);
  });
});
