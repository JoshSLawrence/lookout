import { readFileSync } from "node:fs";
import { join } from "node:path";

import { describe, expect, it } from "vitest";

import {
  builtinDefaults,
  layer,
  resolve,
  resolveTeam,
  sameLifetime,
  validateDefaults,
  validateTeamDefaults,
  type Effective,
  type LifetimeDays,
  type OrganizationDefaults,
  type Overrides,
  type RotationValue,
  type TeamDefaults,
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
  resolveTeam: (Expectation & {
    name: string;
    defaults: Partial<OrganizationDefaults>;
    team: TeamDefaults;
    overrides: Overrides;
    policy?: TenantPolicy;
    /** As the Go side writes them: lockedBy is missing when nobody Locks it. */
    values: Record<
      string,
      Omit<RotationValue, "lockedBy"> & { lockedBy?: RotationValue["lockedBy"] }
    >;
    effective?: Effective;
  })[];
  validateTeamDefaults: (Expectation & {
    name: string;
    defaults: Partial<OrganizationDefaults>;
    team: TeamDefaults;
    policies?: TenantPolicy[];
    lockedByOrganization?: string[];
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

  describe("resolveTeam", () => {
    it.each(vectors.resolveTeam.map((v) => [v.name, v] as const))("%s", (_, v) => {
      const d = defaultsFrom(v.defaults);
      const want = Object.fromEntries(
        Object.entries(v.values).map(([k, x]) => [k, { ...x, lockedBy: x.lockedBy ?? null }]),
      );
      expect(layer(d, v.team, v.overrides)).toEqual(want);
      const got = resolveTeam(d, v.team, v.overrides, v.policy);
      check(got.violations, v);
      if (v.violations.length === 0) expect(got.effective).toEqual(v.effective);
    });
  });

  describe("validateTeamDefaults", () => {
    it.each(vectors.validateTeamDefaults.map((v) => [v.name, v] as const))("%s", (_, v) => {
      const got = validateTeamDefaults(defaultsFrom(v.defaults), v.team, v.policies);
      expect(got.lockedByOrganization).toEqual(v.lockedByOrganization ?? []);
      if (got.lockedByOrganization.length === 0) check(got.violations, v);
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
