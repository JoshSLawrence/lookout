import type { components } from "./api/schema.gen";

// The rules for Organization defaults and the values a Rotation binding
// takes from them, mirrored from server/internal/rotationpolicy so the UI
// can check them as people type. The API checks them again and is the
// authority. Both test suites run server/internal/rotationpolicy/testdata/
// vectors.json, so the two can't drift apart: change a rule in both places
// and in the vectors together.

type Schemas = components["schemas"];
export type OrganizationDefaults = Schemas["OrganizationDefaults"];
export type LifetimeDays = Schemas["LifetimeDays"];
export type ViolationRule = Schemas["ViolationRule"];
export type Violation = Schemas["Violation"];

/** The longest Lifetime Lookout ever gives a client secret: 24 months. */
export const MAX_LIFETIME_DAYS = 730;

/** The Lifetimes, in days, that Lookout offers. */
export const LIFETIMES: readonly LifetimeDays[] = [90, 180, 365, 545, 730];

/** Bounds every notification offset. */
export const MAX_OFFSET_DAYS = MAX_LIFETIME_DAYS;

/** The defaults an Organization starts with. */
export function builtinDefaults(): OrganizationDefaults {
  return {
    lifetime: { days: 180, locked: false, allowedDays: [...LIFETIMES] },
    rotationThreshold: { days: 30, locked: false },
    headsUpOffset: { days: 40, locked: false },
    deletionWarningOffset: { days: 15, locked: false },
    unmanagedExpiryWarningOffsets: { days: [30, 14, 7], locked: false },
  };
}

/** What an Entra tenant's app management policy says about client secrets. */
export interface TenantPolicy {
  /** The policy's passwordLifetime restriction, in days, if it has one. */
  maxPasswordLifetimeDays?: number;
}

/** The values a Rotation binding sets for itself. Missing means the default. */
export interface Overrides {
  lifetimeDays?: number;
  rotationThresholdDays?: number;
  headsUpOffsetDays?: number;
  deletionWarningOffsetDays?: number;
  unmanagedExpiryWarningOffsetsDays?: number[];
}

/** The values that apply once overrides are resolved against the defaults. */
export interface Effective {
  lifetimeDays: number;
  rotationThresholdDays: number;
  headsUpOffsetDays: number;
  deletionWarningOffsetDays: number;
  unmanagedExpiryWarningOffsetsDays: number[];
}

interface FieldNames {
  lifetime: string;
  threshold: string;
  headsUp: string;
  deletionWarning: string;
  unmanagedOffsets: string;
}

const defaultsFields: FieldNames = {
  lifetime: "lifetime.days",
  threshold: "rotationThreshold.days",
  headsUp: "headsUpOffset.days",
  deletionWarning: "deletionWarningOffset.days",
  unmanagedOffsets: "unmanagedExpiryWarningOffsets.days",
};

const overrideFields: FieldNames = {
  lifetime: "lifetimeDays",
  threshold: "rotationThresholdDays",
  headsUp: "headsUpOffsetDays",
  deletionWarning: "deletionWarningOffsetDays",
  unmanagedOffsets: "unmanagedExpiryWarningOffsetsDays",
};

/** The field of OrganizationDefaults that the allowed-Lifetime rules name. */
export const ALLOWED_LIFETIMES_FIELD = "lifetime.allowedDays";

/** Checks Organization defaults and returns every rule they break. */
export function validateDefaults(d: OrganizationDefaults, policy: TenantPolicy = {}): Violation[] {
  const v = checkValues(effectiveOf(d), policy, defaultsFields);
  const allowed: number[] = d.lifetime.allowedDays;
  if (allowed.length === 0 || hasDuplicate(allowed) || allowed.some(notOffered)) {
    v.push({
      field: ALLOWED_LIFETIMES_FIELD,
      rule: "allowed_lifetimes_invalid",
      message: `Allow one or more of the Lifetimes Lookout offers (${daysList(LIFETIMES, "or")}), each once.`,
    });
  } else if (!allowed.includes(d.lifetime.days)) {
    v.push({
      field: ALLOWED_LIFETIMES_FIELD,
      rule: "allowed_lifetimes_exclude_default",
      message: `The allowed Lifetimes don't include the default Lifetime of ${String(d.lifetime.days)} days. Allow it, or choose an allowed Lifetime as the default.`,
    });
  } else if (!d.lifetime.locked && !sameSet(allowed, LIFETIMES)) {
    v.push({
      field: ALLOWED_LIFETIMES_FIELD,
      rule: "allowed_lifetimes_need_lock",
      message:
        "Only a Locked Lifetime can narrow the allowed Lifetimes. Lock the Lifetime, or allow every Lifetime.",
    });
  }
  return v;
}

/**
 * Applies a Rotation binding's overrides to the Organization defaults and
 * checks the result. An override of a Locked default breaks the `locked`
 * rule, unless it equals the default or, for the Lifetime, is one of its
 * allowed Lifetimes.
 */
export function resolve(
  d: OrganizationDefaults,
  o: Overrides,
  policy: TenantPolicy = {},
): { effective: Effective; violations: [] } | { effective: undefined; violations: Violation[] } {
  const e = effectiveOf(d);
  const v: Violation[] = [];
  const f = overrideFields;

  if (o.lifetimeDays !== undefined) {
    if (d.lifetime.locked && !(d.lifetime.allowedDays as number[]).includes(o.lifetimeDays)) {
      v.push({
        field: f.lifetime,
        rule: "locked",
        message: `The Organization defaults lock the Lifetime to ${daysList(d.lifetime.allowedDays, "or")}. Choose one of those, or ask an Organization admin to change the Organization defaults.`,
      });
    } else {
      e.lifetimeDays = o.lifetimeDays;
    }
  }
  const days: {
    field: string;
    name: string;
    def: { days: number; locked: boolean };
    override: number | undefined;
    set: (n: number) => void;
  }[] = [
    {
      field: f.threshold,
      name: "rotation threshold",
      def: d.rotationThreshold,
      override: o.rotationThresholdDays,
      set: (n) => (e.rotationThresholdDays = n),
    },
    {
      field: f.headsUp,
      name: "heads-up offset",
      def: d.headsUpOffset,
      override: o.headsUpOffsetDays,
      set: (n) => (e.headsUpOffsetDays = n),
    },
    {
      field: f.deletionWarning,
      name: "deletion-warning offset",
      def: d.deletionWarningOffset,
      override: o.deletionWarningOffsetDays,
      set: (n) => (e.deletionWarningOffsetDays = n),
    },
  ];
  for (const x of days) {
    if (x.override === undefined) continue;
    if (!x.def.locked) x.set(x.override);
    else if (x.override !== x.def.days) {
      v.push(lockedViolation(x.field, x.name, `${String(x.def.days)} days`));
    }
  }
  const offsets = o.unmanagedExpiryWarningOffsetsDays;
  if (offsets !== undefined) {
    const def = d.unmanagedExpiryWarningOffsets;
    if (!def.locked) e.unmanagedExpiryWarningOffsetsDays = [...offsets];
    else if (!sameSet(offsets, def.days) || hasDuplicate(offsets)) {
      v.push(
        lockedViolation(f.unmanagedOffsets, "Expiry warning offsets", daysList(def.days, "and")),
      );
    }
  }

  v.push(...checkValues(e, policy, f));
  return v.length > 0 ? { effective: undefined, violations: v } : { effective: e, violations: [] };
}

function lockedViolation(field: string, name: string, value: string): Violation {
  return {
    field,
    rule: "locked",
    message: `The Organization defaults lock the ${name} to ${value}. Leave it as it is, or ask an Organization admin to unlock it.`,
  };
}

function effectiveOf(d: OrganizationDefaults): Effective {
  return {
    lifetimeDays: d.lifetime.days,
    rotationThresholdDays: d.rotationThreshold.days,
    headsUpOffsetDays: d.headsUpOffset.days,
    deletionWarningOffsetDays: d.deletionWarningOffset.days,
    unmanagedExpiryWarningOffsetsDays: [...d.unmanagedExpiryWarningOffsets.days],
  };
}

/** The rules that hold for any set of values, each checked on its own. */
function checkValues(e: Effective, policy: TenantPolicy, f: FieldNames): Violation[] {
  const v: Violation[] = [];
  const lifetime = e.lifetimeDays;
  const n = String;

  if (lifetime > MAX_LIFETIME_DAYS) {
    v.push({
      field: f.lifetime,
      rule: "lifetime_max",
      message: `A Lifetime can't be longer than ${n(MAX_LIFETIME_DAYS)} days (24 months). Choose ${daysList(LIFETIMES, "or")}.`,
    });
  } else if (notOffered(lifetime)) {
    v.push({
      field: f.lifetime,
      rule: "lifetime_not_offered",
      message: `${n(lifetime)} days isn't a Lifetime Lookout offers. Choose ${daysList(LIFETIMES, "or")}.`,
    });
  }
  const limit = policy.maxPasswordLifetimeDays;
  if (limit !== undefined && lifetime > limit) {
    v.push({
      field: f.lifetime,
      rule: "lifetime_policy_cap",
      message: `The Entra tenant's app management policy limits client secrets to ${n(limit)} days (passwordLifetime), so a Lifetime of ${n(lifetime)} days would be refused. Choose a Lifetime of ${n(limit)} days or less, or ask an Entra admin to relax the policy.`,
    });
  }

  for (const [field, name, days] of [
    [f.threshold, "Rotation threshold", e.rotationThresholdDays],
    [f.headsUp, "Heads-up offset", e.headsUpOffsetDays],
    [f.deletionWarning, "Deletion-warning offset", e.deletionWarningOffsetDays],
  ] as const) {
    if (days < 1)
      v.push({ field, rule: "days_positive", message: `${name} must be at least 1 day.` });
  }

  const threshold = e.rotationThresholdDays;
  const headsUp = e.headsUpOffsetDays;
  const deletion = e.deletionWarningOffsetDays;
  if (threshold >= lifetime) {
    v.push({
      field: f.threshold,
      rule: "threshold_below_lifetime",
      message: `The rotation threshold (${n(threshold)} days) must be less than the Lifetime (${n(lifetime)} days), or a new client secret would be rotated as soon as it's created. Lower the rotation threshold or choose a longer Lifetime.`,
    });
  }
  if (headsUp <= threshold) {
    v.push({
      field: f.headsUp,
      rule: "heads_up_above_threshold",
      message: `The heads-up offset (${n(headsUp)} days) must be more than the rotation threshold (${n(threshold)} days), so the Heads-up goes out before the rotation. Raise the heads-up offset or lower the rotation threshold.`,
    });
  }
  if (headsUp >= lifetime) {
    v.push({
      field: f.headsUp,
      rule: "heads_up_below_lifetime",
      message: `The heads-up offset (${n(headsUp)} days) must be less than the Lifetime (${n(lifetime)} days). Lower the heads-up offset or choose a longer Lifetime.`,
    });
  }
  if (deletion >= threshold) {
    v.push({
      field: f.deletionWarning,
      rule: "deletion_warning_below_threshold",
      message: `The deletion-warning offset (${n(deletion)} days) must be less than the rotation threshold (${n(threshold)} days), so the Deletion warning comes after the client secret is superseded. Lower the deletion-warning offset or raise the rotation threshold.`,
    });
  }

  const offsets = e.unmanagedExpiryWarningOffsetsDays;
  if (offsets.some((d) => d < 1 || d > MAX_OFFSET_DAYS)) {
    v.push({
      field: f.unmanagedOffsets,
      rule: "unmanaged_offset_range",
      message: `Each Expiry warning offset must be between 1 and ${n(MAX_OFFSET_DAYS)} days.`,
    });
  }
  if (hasDuplicate(offsets)) {
    v.push({
      field: f.unmanagedOffsets,
      rule: "unmanaged_offset_duplicate",
      message: "Each Expiry warning offset can appear only once. Remove the repeated ones.",
    });
  }
  return v;
}

function notOffered(days: number): boolean {
  return !(LIFETIMES as readonly number[]).includes(days);
}

function hasDuplicate(xs: readonly number[]): boolean {
  return new Set(xs).size !== xs.length;
}

/** Whether a and b hold the same values, ignoring order and repeats. */
function sameSet(a: readonly number[], b: readonly number[]): boolean {
  return a.every((x) => b.includes(x)) && b.every((x) => a.includes(x));
}

/** Writes days as "90, 180 or 365 days". */
export function daysList(days: readonly number[], conj: "or" | "and"): string {
  const s = days.map(String);
  if (s.length === 0) return "no days";
  if (s.length === 1) return `${s[0] ?? ""} days`;
  return `${s.slice(0, -1).join(", ")} ${conj} ${s[s.length - 1] ?? ""} days`;
}
