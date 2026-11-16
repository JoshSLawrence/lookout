import { readFileSync } from "node:fs";
import { join } from "node:path";

import { describe, expect, it } from "vitest";

import {
  builtinDefaults,
  resolve,
  validateDefaults,
  type Effective,
  type OrganizationDefaults,
  type Overrides,
  type TenantPolicy,
  type Violation,
} from "./rotationPolicy";

// The same vectors the Go tests run against server/internal/rotationpolicy,
// so the mirror can't drift from the API's rules.
interface Vectors {
  validateDefaults: {
    name: string;
    defaults: Partial<OrganizationDefaults>;
    policy?: TenantPolicy;
    violations: [string, string][];
  }[];
  resolve: {
    name: string;
    defaults: Partial<OrganizationDefaults>;
    overrides: Overrides;
    policy?: TenantPolicy;
    violations: [string, string][];
    effective?: Effective;
  }[];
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

function pairs(violations: Violation[]): string[] {
  for (const v of violations) expect(v.message, `${v.field} ${v.rule}`).not.toBe("");
  return violations.map((v) => `${v.field} ${v.rule}`).sort();
}

function wantPairs(want: [string, string][]): string[] {
  return want.map(([field, rule]) => `${field} ${rule}`).sort();
}

describe("the shared rotation policy vectors", () => {
  it("has vectors", () => {
    expect(vectors.validateDefaults.length).toBeGreaterThan(0);
    expect(vectors.resolve.length).toBeGreaterThan(0);
  });

  describe("validateDefaults", () => {
    it.each(vectors.validateDefaults.map((v) => [v.name, v] as const))("%s", (_, v) => {
      expect(pairs(validateDefaults(defaultsFrom(v.defaults), v.policy))).toEqual(
        wantPairs(v.violations),
      );
    });
  });

  describe("resolve", () => {
    it.each(vectors.resolve.map((v) => [v.name, v] as const))("%s", (_, v) => {
      const got = resolve(defaultsFrom(v.defaults), v.overrides, v.policy);
      expect(pairs(got.violations)).toEqual(wantPairs(v.violations));
      if (v.violations.length === 0) expect(got.effective).toEqual(v.effective);
    });
  });
});
