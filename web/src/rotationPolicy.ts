import type { components } from "./api/schema.gen";

// The rules for Organization defaults and the values a Rotation binding
// takes from them, mirrored from server/internal/rotationpolicy so the UI
// can check them as people type. The API checks them again and is the
// authority. Both test suites run server/internal/rotationpolicy/testdata/
// vectors.json, so the two can't drift apart: change a rule in both places
// and in the vectors together. Rule names come from openapi.yaml's
// ViolationRule enum, so TypeScript refuses any rule the API doesn't
// document.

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

/**
 * The Organization defaults these rules check: all of them but the sync
 * intervals, which aren't about rotation.
 */
export type RotationDefaults = Omit<
  OrganizationDefaults,
  "syncIntervalSeconds" | "listSyncIntervalSeconds"
>;

/** The defaults an Organization starts with, and its starting sync intervals. */
export function builtinDefaults(): OrganizationDefaults {
  return {
    lifetime: { days: 180, locked: false, allowedDays: [...LIFETIMES] },
    rotationThreshold: { days: 30, locked: false },
    headsUpOffset: { days: 40, locked: false },
    deletionWarningOffset: { days: 15, locked: false },
    unmanagedExpiryWarningOffsets: { days: [30, 14, 7] },
    syncIntervalSeconds: 60,
    listSyncIntervalSeconds: 300,
  };
}

/**
 * The rules that check the Lifetime against the Entra tenants'
 * passwordLifetime policies. The API applies them to Organization defaults
 * only when the Lifetime changes.
 */
export const POLICY_CAP_RULES: readonly ViolationRule[] = [
  "lifetime_policy_cap",
  "allowed_lifetimes_policy_cap",
];

/**
 * Whether a and b are the same Lifetime default, ignoring the order of the
 * allowed Lifetimes.
 */
export function sameLifetime(
  a: RotationDefaults["lifetime"],
  b: RotationDefaults["lifetime"],
): boolean {
  const sorted = (xs: readonly number[]) => [...xs].sort((x, y) => x - y).join(",");
  return (
    a.days === b.days && a.locked === b.locked && sorted(a.allowedDays) === sorted(b.allowedDays)
  );
}

/** What an Entra tenant's app management policy says about client secrets. */
export interface TenantPolicy {
  /**
   * The Entra tenant's display name, which messages about its policy name.
   * Missing, they say "the Entra tenant".
   */
  entraTenant?: string;
  /**
   * The policy's passwordLifetime restriction, in days, if it has one and
   * Lookout knows it.
   */
  maxPasswordLifetimeDays?: number;
}

/** What the policy limits client secrets to. Only for a policy with a limit. */
function limits(p: TenantPolicy, limit: number): string {
  const who =
    p.entraTenant === undefined || p.entraTenant === ""
      ? "The Entra tenant's app management policy"
      : `The app management policy of Entra tenant "${p.entraTenant}"`;
  return `${who} limits client secrets to ${String(limit)} days (passwordLifetime)`;
}

/** The lowest limit of any of the policies, if any has one. */
function strictest(policies: readonly TenantPolicy[]): number | undefined {
  const caps = policies.flatMap((p) =>
    p.maxPasswordLifetimeDays === undefined ? [] : [p.maxPasswordLifetimeDays],
  );
  return caps.length > 0 ? Math.min(...caps) : undefined;
}

/** The values a Rotation binding sets for itself. Missing means the default. */
export interface Overrides {
  lifetimeDays?: number;
  rotationThresholdDays?: number;
  headsUpOffsetDays?: number;
  deletionWarningOffsetDays?: number;
}

/** A Rotation binding's values once its overrides are resolved. */
export interface Effective {
  lifetimeDays: number;
  rotationThresholdDays: number;
  headsUpOffsetDays: number;
  deletionWarningOffsetDays: number;
}

interface FieldNames {
  lifetime: string;
  threshold: string;
  headsUp: string;
  deletionWarning: string;
}

const defaultsFields: FieldNames = {
  lifetime: "lifetime.days",
  threshold: "rotationThreshold.days",
  headsUp: "headsUpOffset.days",
  deletionWarning: "deletionWarningOffset.days",
};

const overrideFields: FieldNames = {
  lifetime: "lifetimeDays",
  threshold: "rotationThresholdDays",
  headsUp: "headsUpOffsetDays",
  deletionWarning: "deletionWarningOffsetDays",
};

export const ALLOWED_LIFETIMES_FIELD = "lifetime.allowedDays";
export const UNMANAGED_OFFSETS_FIELD = "unmanagedExpiryWarningOffsets.days";

/** What checkValues needs besides the values. */
interface CheckContext {
  fields: FieldNames;
  /** Which values are Locked, so fixes never ask to change them. */
  lifetime: boolean;
  threshold: boolean;
  headsUp: boolean;
  deletionWarning: boolean;
  /** The Lifetimes to offer. */
  choices: readonly number[];
}

const ASK_ADMIN = "Ask an Organization admin to change the Organization defaults.";

/**
 * Checks Organization defaults against the rules and the passwordLifetime
 * policies of the Organization's Entra tenants, and returns every rule they
 * break. Policies without a limit are skipped. An Organization admin can
 * change any of the defaults, Locked or not.
 */
export function validateDefaults(
  d: RotationDefaults,
  policies: readonly TenantPolicy[] = [],
): Violation[] {
  const v = checkValues(effectiveOf(d), policies, {
    fields: defaultsFields,
    lifetime: false,
    threshold: false,
    headsUp: false,
    deletionWarning: false,
    choices: LIFETIMES,
  });
  const allowed: number[] = d.lifetime.allowedDays;
  const invalid = allowed.length === 0 || hasDuplicate(allowed) || allowed.some(notOffered);
  if (invalid) {
    v.push({
      field: ALLOWED_LIFETIMES_FIELD,
      rule: "allowed_lifetimes_invalid",
      message: `Allow one or more of the Lifetimes Lookout offers (${daysList(LIFETIMES, "or")}), each once.`,
    });
  } else if (!d.lifetime.locked && !allowed.includes(d.lifetime.days)) {
    v.push({
      field: ALLOWED_LIFETIMES_FIELD,
      rule: "allowed_lifetimes_exclude_default",
      message: `The allowed Lifetimes don't include the default Lifetime of ${String(d.lifetime.days)} days. Allow it, or choose an allowed Lifetime as the default.`,
    });
  }
  // While the Lifetime is Locked, the allowed Lifetimes are ignored.
  if (!invalid && !d.lifetime.locked) v.push(...checkAllowedLifetimes(allowed, policies));

  const offsets = d.unmanagedExpiryWarningOffsets.days;
  if (offsets.some((x) => x < 1 || x > MAX_OFFSET_DAYS)) {
    v.push({
      field: UNMANAGED_OFFSETS_FIELD,
      rule: "unmanaged_offset_range",
      message: `Each Expiry warning offset must be between 1 and ${String(MAX_OFFSET_DAYS)} days.`,
    });
  }
  if (hasDuplicate(offsets)) {
    v.push({
      field: UNMANAGED_OFFSETS_FIELD,
      rule: "unmanaged_offset_duplicate",
      message: "Each Expiry warning offset can appear only once. Remove the repeated ones.",
    });
  }
  return v;
}

/**
 * Checks an unlocked Lifetime's allowed Lifetimes against each policy,
 * naming the allowed Lifetimes over its limit. The fix it suggests meets
 * every policy, not just that one.
 */
function checkAllowedLifetimes(
  allowed: readonly number[],
  policies: readonly TenantPolicy[],
): Violation[] {
  const v: Violation[] = [];
  for (const p of policies) {
    const limit = p.maxPasswordLifetimeDays;
    if (limit === undefined) continue;
    const over = allowed.filter((d) => d > limit).sort((a, b) => a - b);
    if (over.length === 0) continue;
    const strict = Math.min(limit, strictest(policies) ?? limit);
    const which = over.length > 1 ? "the allowed Lifetimes of " : "the allowed Lifetime of ";
    v.push({
      field: ALLOWED_LIFETIMES_FIELD,
      rule: "allowed_lifetimes_policy_cap",
      message: `${limits(p, limit)}, so it would refuse ${which}${daysList(over, "and")}. ${fixes(
        // Only if some Lifetime on offer meets every policy.
        {
          locked: !LIFETIMES.some((d) => d <= strict),
          text: `allow only Lifetimes of ${String(strict)} days or less`,
        },
        { locked: false, text: "ask an Entra admin to relax the policy" },
      )}`,
    });
  }
  return v;
}

/**
 * Applies a Rotation binding's overrides to the Organization defaults and
 * checks the result. An override of a Locked default breaks the `locked`
 * rule unless it equals the default. An unlocked Lifetime must be one of
 * the allowed Lifetimes.
 */
export function resolve(
  d: RotationDefaults,
  o: Overrides,
  policy: TenantPolicy = {},
): { effective: Effective; violations: [] } | { effective: undefined; violations: Violation[] } {
  const e = effectiveOf(d);
  const f = overrideFields;
  const v: Violation[] = [];
  const settings: {
    field: string;
    name: string;
    def: { days: number; locked: boolean };
    override: number | undefined;
    set: (n: number) => void;
  }[] = [
    {
      field: f.lifetime,
      name: "Lifetime",
      def: d.lifetime,
      override: o.lifetimeDays,
      set: (n) => (e.lifetimeDays = n),
    },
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
  for (const x of settings) {
    if (x.override === undefined) continue;
    if (!x.def.locked) x.set(x.override);
    else if (x.override !== x.def.days) {
      const days = String(x.def.days);
      v.push({
        field: x.field,
        rule: "locked",
        message: `The Organization defaults lock the ${x.name} to ${days} days. Leave it at ${days} days, or ask an Organization admin to unlock it.`,
      });
    }
  }

  const allowed: number[] = d.lifetime.allowedDays;
  v.push(
    ...checkValues(e, [policy], {
      fields: f,
      lifetime: d.lifetime.locked,
      threshold: d.rotationThreshold.locked,
      headsUp: d.headsUpOffset.locked,
      deletionWarning: d.deletionWarningOffset.locked,
      choices: allowed,
    }),
  );
  if (!d.lifetime.locked && !notOffered(e.lifetimeDays) && !allowed.includes(e.lifetimeDays)) {
    v.push({
      field: f.lifetime,
      rule: "lifetime_not_allowed",
      message: `The Organization defaults don't allow a Lifetime of ${String(e.lifetimeDays)} days. Choose ${daysList(allowed, "or")}.`,
    });
  }
  return v.length > 0 ? { effective: undefined, violations: v } : { effective: e, violations: [] };
}

function effectiveOf(d: RotationDefaults): Effective {
  return {
    lifetimeDays: d.lifetime.days,
    rotationThresholdDays: d.rotationThreshold.days,
    headsUpOffsetDays: d.headsUpOffset.days,
    deletionWarningOffsetDays: d.deletionWarningOffset.days,
  };
}

/** One way to fix a broken rule, unless the value it changes is Locked. */
interface Fix {
  locked: boolean;
  text: string;
}

/** The fixes that don't change a Locked value, as a sentence. */
function fixes(...fs: Fix[]): string {
  const open = fs.filter((f) => !f.locked).map((f) => f.text);
  if (open.length === 0) return ASK_ADMIN;
  const s = open.join(" or ");
  return `${s.charAt(0).toUpperCase()}${s.slice(1)}.`;
}

/**
 * The rules that hold for any set of values, against each policy, each
 * checked on its own.
 */
function checkValues(
  e: Effective,
  policies: readonly TenantPolicy[],
  c: CheckContext,
): Violation[] {
  const v: Violation[] = [];
  const f = c.fields;
  const n = String;
  const lifetime = e.lifetimeDays;
  const threshold = e.rotationThresholdDays;
  const headsUp = e.headsUpOffsetDays;
  const deletion = e.deletionWarningOffsetDays;
  const choose: Fix = { locked: c.lifetime, text: `choose ${daysList(c.choices, "or")}` };

  if (lifetime > MAX_LIFETIME_DAYS) {
    v.push({
      field: f.lifetime,
      rule: "lifetime_max",
      message: `A Lifetime can't be longer than ${n(MAX_LIFETIME_DAYS)} days (24 months). ${fixes(choose)}`,
    });
  } else if (notOffered(lifetime)) {
    v.push({
      field: f.lifetime,
      rule: "lifetime_not_offered",
      message: `${n(lifetime)} days isn't a Lifetime Lookout offers. ${fixes(choose)}`,
    });
  }
  // The strictest limit of all the policies, so that a fix suggested for
  // one policy doesn't break another.
  const limit = strictest(policies);
  for (const p of policies) {
    const own = p.maxPasswordLifetimeDays;
    if (own === undefined || lifetime <= own) continue;
    const strict = Math.min(own, limit ?? own);
    v.push({
      field: f.lifetime,
      rule: "lifetime_policy_cap",
      message: `${limits(p, own)}, so a Lifetime of ${n(lifetime)} days would be refused. ${fixes(
        // Only if some Lifetime on offer meets every policy.
        {
          locked: c.lifetime || !c.choices.some((d) => d <= strict),
          text: `choose a Lifetime of ${n(strict)} days or less`,
        },
        { locked: false, text: "ask an Entra admin to relax the policy" },
      )}`,
    });
  }

  for (const [field, name, days] of [
    [f.threshold, "Rotation threshold", threshold],
    [f.headsUp, "Heads-up offset", headsUp],
    [f.deletionWarning, "Deletion-warning offset", deletion],
  ] as const) {
    if (days < 1)
      v.push({ field, rule: "days_positive", message: `${name} must be at least 1 day.` });
  }

  // A longer Lifetime is a fix only if one on offer, within every policy,
  // is longer than days.
  const longerLifetime = (days: number): Fix => ({
    locked: c.lifetime || !c.choices.some((d) => d > days && (limit === undefined || d <= limit)),
    text: "choose a longer Lifetime",
  });
  if (threshold >= lifetime) {
    v.push({
      field: f.threshold,
      rule: "threshold_below_lifetime",
      message: `The rotation threshold (${n(threshold)} days) must be less than the Lifetime (${n(lifetime)} days), or a new client secret would be rotated as soon as it's created. ${fixes(
        { locked: c.threshold, text: "lower the rotation threshold" },
        longerLifetime(threshold),
      )}`,
    });
  }
  if (headsUp <= threshold) {
    v.push({
      field: f.headsUp,
      rule: "heads_up_above_threshold",
      message: `The heads-up offset (${n(headsUp)} days) must be more than the rotation threshold (${n(threshold)} days), so the Heads-up goes out before the rotation. ${fixes(
        { locked: c.headsUp, text: "raise the heads-up offset" },
        { locked: c.threshold, text: "lower the rotation threshold" },
      )}`,
    });
  }
  if (headsUp >= lifetime) {
    v.push({
      field: f.headsUp,
      rule: "heads_up_below_lifetime",
      message: `The heads-up offset (${n(headsUp)} days) must be less than the Lifetime (${n(lifetime)} days). ${fixes(
        { locked: c.headsUp, text: "lower the heads-up offset" },
        longerLifetime(headsUp),
      )}`,
    });
  }
  if (deletion >= threshold) {
    v.push({
      field: f.deletionWarning,
      rule: "deletion_warning_below_threshold",
      message: `The deletion-warning offset (${n(deletion)} days) must be less than the rotation threshold (${n(threshold)} days), so the Deletion warning comes after the client secret is superseded. ${fixes(
        { locked: c.deletionWarning, text: "lower the deletion-warning offset" },
        { locked: c.threshold, text: "raise the rotation threshold" },
      )}`,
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

/** Writes days as "90, 180 or 365 days". */
export function daysList(days: readonly number[], conj: "or" | "and"): string {
  const s = days.map(String);
  if (s.length === 0) return "no days";
  if (s.length === 1) return `${s[0] ?? ""} days`;
  return `${s.slice(0, -1).join(", ")} ${conj} ${s[s.length - 1] ?? ""} days`;
}
