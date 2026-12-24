import type { components } from "./api/schema.gen";
import { plural } from "./labels";

// The rules for Organization defaults, Team defaults, and the values a
// Rotation binding takes from them, mirrored from
// server/internal/rotationpolicy so the UI can check them as people type. The API checks them again and is the
// authority. Both test suites run server/internal/rotationpolicy/testdata/
// vectors.json, so the two can't drift apart: change a rule in both places
// and in the vectors together. Rule names come from openapi.yaml's
// ViolationRule enum, so TypeScript refuses any rule the API doesn't
// document.

type Schemas = components["schemas"];
export type OrganizationDefaults = Schemas["OrganizationDefaults"];
export type ViolationRule = Schemas["ViolationRule"];
export type Violation = Schemas["Violation"];
export type RotationValue = Schemas["RotationValue"];
export type RotationValues = Schemas["RotationValues"];
export type ValueSource = RotationValue["source"];
/** Who Locks a value: the Organization or the Team. Null is nobody. */
export type LockedBy = RotationValue["lockedBy"];

/** The longest Lifetime Lookout ever gives a client secret: 24 months. */
export const MAX_LIFETIME_DAYS = 730;

/** The shortest: under a week, one failed rotation makes a binding failing. */
export const MIN_LIFETIME_DAYS = 7;

/** Bounds every notification offset. */
export const MAX_OFFSET_DAYS = MAX_LIFETIME_DAYS;

/** The longest Grace period: how many days after a superseded client secret expires Lookout deletes it. */
export const MAX_GRACE_PERIOD_DAYS = 7;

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
    lifetime: { days: 180, locked: false, maxDays: MAX_LIFETIME_DAYS },
    rotationThreshold: { days: 30, locked: false },
    headsUpOffset: { days: 40, locked: false },
    deletionWarningOffset: { days: 15, locked: false },
    gracePeriod: { days: 0, locked: false },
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
  "max_lifetime_policy_cap",
];

/** Whether a and b are the same Lifetime default. */
export function sameLifetime(
  a: RotationDefaults["lifetime"],
  b: RotationDefaults["lifetime"],
): boolean {
  return a.days === b.days && a.locked === b.locked && a.maxDays === b.maxDays;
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
  return `${who} limits client secrets to ${plural(limit, "day")} (passwordLifetime)`;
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
  gracePeriodDays?: number;
}

/**
 * A Team's defaults for its Rotation bindings: its own value of each of the
 * five, missing to follow the Organization default, and which of them it
 * Locks. A Lock holds only a value the Team sets.
 */
export interface TeamDefaults extends Overrides {
  /** The Team's name, which messages about its Locks name it by. */
  name?: string;
  locked?: {
    lifetimeDays?: boolean;
    rotationThresholdDays?: boolean;
    headsUpOffsetDays?: boolean;
    deletionWarningOffsetDays?: boolean;
    gracePeriodDays?: boolean;
  };
}

/** A Rotation binding's values once its overrides are resolved. */
export interface Effective {
  lifetimeDays: number;
  rotationThresholdDays: number;
  headsUpOffsetDays: number;
  deletionWarningOffsetDays: number;
  gracePeriodDays: number;
}

interface FieldNames {
  lifetime: string;
  threshold: string;
  headsUp: string;
  deletionWarning: string;
  gracePeriod: string;
}

const defaultsFields: FieldNames = {
  lifetime: "lifetime.days",
  threshold: "rotationThreshold.days",
  headsUp: "headsUpOffset.days",
  deletionWarning: "deletionWarningOffset.days",
  gracePeriod: "gracePeriod.days",
};

const overrideFields: FieldNames = {
  lifetime: "lifetimeDays",
  threshold: "rotationThresholdDays",
  headsUp: "headsUpOffsetDays",
  deletionWarning: "deletionWarningOffsetDays",
  gracePeriod: "gracePeriodDays",
};

export const MAX_LIFETIME_FIELD = "lifetime.maxDays";
export const UNMANAGED_OFFSETS_FIELD = "unmanagedExpiryWarningOffsets.days";

/** What checkValues needs besides the values. */
interface CheckContext {
  fields: FieldNames;
  /** Who Locks each value, so fixes never ask to change it, and say whom to ask instead. */
  lifetime: LockedBy;
  threshold: LockedBy;
  headsUp: LockedBy;
  deletionWarning: LockedBy;
  /** The longest Lifetime to suggest. */
  maxLifetime: number;
}

const ASK_ADMIN = "Ask an Organization admin to change the Organization defaults.";
const ASK_TEAM_OWNER = "Ask a Team owner to change the Team's defaults.";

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
    lifetime: null,
    threshold: null,
    headsUp: null,
    deletionWarning: null,
    maxLifetime: MAX_LIFETIME_DAYS,
  });
  // While the Lifetime is Locked, the longest isn't used, but it's still
  // kept, so it's always a Lifetime.
  const { days, locked, maxDays: longest } = d.lifetime;
  if (!inLifetimeRange(longest)) {
    v.push({
      field: MAX_LIFETIME_FIELD,
      rule: "max_lifetime_range",
      message: `The longest Lifetime must be ${String(MIN_LIFETIME_DAYS)} to ${String(MAX_LIFETIME_DAYS)} days.`,
    });
  } else if (!locked) {
    if (inLifetimeRange(days) && longest < days) {
      v.push({
        field: MAX_LIFETIME_FIELD,
        rule: "max_lifetime_below_default",
        message: `The longest Lifetime (${String(longest)} days) is shorter than the default (${String(days)} days). Raise it, or lower the default.`,
      });
    }
    v.push(...checkMaxLifetime(longest, policies));
  }

  const offsets = d.unmanagedExpiryWarningOffsets.days;
  if (offsets.some((x) => x < 1 || x > MAX_OFFSET_DAYS)) {
    v.push({
      field: UNMANAGED_OFFSETS_FIELD,
      rule: "unmanaged_offset_range",
      message: `Each Expiry warning email must be 1 to ${String(MAX_OFFSET_DAYS)} days before expiry.`,
    });
  }
  if (hasDuplicate(offsets)) {
    v.push({
      field: UNMANAGED_OFFSETS_FIELD,
      rule: "unmanaged_offset_duplicate",
      message: "Two Expiry warning emails are on the same day. Change or empty one.",
    });
  }
  return v;
}

/**
 * Checks an unlocked Lifetime's longest against each policy. The fix it
 * suggests meets every policy, not just that one.
 */
function checkMaxLifetime(longest: number, policies: readonly TenantPolicy[]): Violation[] {
  const v: Violation[] = [];
  for (const p of policies) {
    const limit = p.maxPasswordLifetimeDays;
    if (limit === undefined || longest <= limit) continue;
    const strict = Math.min(limit, strictest(policies) ?? limit);
    v.push({
      field: MAX_LIFETIME_FIELD,
      rule: "max_lifetime_policy_cap",
      message: `${limits(p, limit)}, so it would refuse the longest Lifetime of ${String(longest)} days. ${fixes(
        // Only if some Lifetime meets every policy.
        fixFor(
          strict < MIN_LIFETIME_DAYS,
          `allow only Lifetimes of ${String(strict)} days or less`,
        ),
        { locked: null, text: "ask an Entra admin to relax the policy" },
      )}`,
    });
  }
  return v;
}

/**
 * One passwordLifetime limit that Organization defaults break, with every
 * Entra tenant whose policy sets it, said once.
 */
export interface PolicyCap {
  field: string;
  rule: ViolationRule;
  limit: number;
  /** The Entra tenants whose policies set the limit, in the order given. */
  entraTenants: string[];
  /**
   * What's wrong and how to fix it. It names up to three Entra tenants;
   * with more, it counts them, in count's words.
   */
  message: string;
  /** With more than three Entra tenants, how the message counts them: "5 Entra tenants". */
  count?: string;
}

/** "A", "A and B", "A, B and C". */
function andList(names: readonly string[]): string {
  if (names.length < 2) return names[0] ?? "";
  return `${names.slice(0, -1).join(", ")} and ${names[names.length - 1] ?? ""}`;
}

/**
 * The passwordLifetime limits that Organization defaults break, each said
 * once for all the Entra tenants whose policies set it, strictest first:
 * the Defaults page's warning names up to three tenants, and counts more
 * (ui-review-at-scale.md §5.3). validateDefaults, as the API, gives one
 * violation for each tenant; with one tenant, the message is the same.
 */
export function policyCaps(d: RotationDefaults, policies: readonly TenantPolicy[]): PolicyCap[] {
  const strict = strictest(policies);
  if (strict === undefined) return [];
  const byLimit = new Map<number, TenantPolicy[]>();
  for (const p of policies) {
    const limit = p.maxPasswordLifetimeDays;
    if (limit !== undefined) byLimit.set(limit, [...(byLimit.get(limit) ?? []), p]);
  }
  // A fix is offered only if some Lifetime meets every policy.
  const unavailable = strict < MIN_LIFETIME_DAYS;
  const relax = (n: number) => `ask an Entra admin to relax the ${n === 1 ? "policy" : "policies"}`;
  /** The whole message, from what's refused and the fix that changes the Lifetimes. */
  const capOf = (
    ps: TenantPolicy[],
    limit: number,
    rule: ViolationRule,
    field: string,
    refused: { one: string; several: string },
    fix: Fix,
  ): PolicyCap => {
    const tenants = ps.map((p) => p.entraTenant ?? "");
    const [only] = ps;
    if (ps.length === 1 && only) {
      return {
        field,
        rule,
        limit,
        entraTenants: tenants,
        message: `${limits(only, limit)}, so ${refused.one}. ${fixes(fix, { locked: null, text: relax(1) })}`,
      };
    }
    const count = `${String(ps.length)} Entra tenants`;
    const named = ps.length <= 3 ? `, ${andList(tenants)},` : "";
    const open = [fix, { locked: null, text: relax(ps.length) }]
      .filter((f) => f.locked === null)
      .map((f) => f.text)
      .join(" or ");
    return {
      field,
      rule,
      limit,
      entraTenants: tenants,
      message: `The app management policies of ${count}${named} limit client secrets to ${plural(limit, "day")}, so they would refuse ${refused.several}. ${open.charAt(0).toUpperCase()}${open.slice(1)}.`,
      ...(ps.length > 3 ? { count } : {}),
    };
  };

  const caps: PolicyCap[] = [];
  const limitsInOrder = [...byLimit.entries()].sort(([a], [b]) => a - b);
  const lifetime = d.lifetime.days;
  for (const [limit, ps] of limitsInOrder) {
    if (!inLifetimeRange(lifetime) || lifetime <= limit) continue;
    const days = `a Lifetime of ${String(lifetime)} days`;
    caps.push(
      capOf(
        ps,
        limit,
        "lifetime_policy_cap",
        defaultsFields.lifetime,
        { one: `${days} would be refused`, several: days },
        lifetimeFix(null, unavailable, `choose a Lifetime of ${String(strict)} days or less`),
      ),
    );
  }
  // As validateDefaults: a longest Lifetime that's out of range, or not used
  // while the Lifetime is Locked, isn't checked against the policies.
  const longest = d.lifetime.maxDays;
  if (d.lifetime.locked || !inLifetimeRange(longest)) return caps;
  for (const [limit, ps] of limitsInOrder) {
    if (longest <= limit) continue;
    const which = `the longest Lifetime of ${String(longest)} days`;
    caps.push(
      capOf(
        ps,
        limit,
        "max_lifetime_policy_cap",
        MAX_LIFETIME_FIELD,
        { one: `it would refuse ${which}`, several: which },
        fixFor(unavailable, `allow only Lifetimes of ${String(strict)} days or less`),
      ),
    );
  }
  return caps;
}

/**
 * The rule for which value a Rotation binding uses, for one of the five:
 * the first that applies of the Organization default, Locked; the Team
 * default, Locked; the binding's own value; the Team default; the
 * Organization default. binding_policy_view and rotationpolicy.Layer give
 * the same answer.
 */
function pick(
  org: { days: number; locked: boolean },
  team: number | undefined,
  teamLocked: boolean,
  own: number | undefined,
): RotationValue {
  if (org.locked) return { days: org.days, source: "organization", lockedBy: "organization" };
  if (teamLocked && team !== undefined) return { days: team, source: "team", lockedBy: "team" };
  if (own !== undefined) return { days: own, source: "binding", lockedBy: null };
  if (team !== undefined) return { days: team, source: "team", lockedBy: null };
  return { days: org.days, source: "organization", lockedBy: null };
}

/**
 * The values a Rotation binding with overrides o uses, under the
 * Organization defaults d and its Team's defaults t, and where each comes
 * from, without checking them: resolveTeam does.
 */
export function layer(d: RotationDefaults, t: TeamDefaults, o: Overrides): RotationValues {
  return {
    lifetimeDays: pick(d.lifetime, t.lifetimeDays, t.locked?.lifetimeDays === true, o.lifetimeDays),
    rotationThresholdDays: pick(
      d.rotationThreshold,
      t.rotationThresholdDays,
      t.locked?.rotationThresholdDays === true,
      o.rotationThresholdDays,
    ),
    headsUpOffsetDays: pick(
      d.headsUpOffset,
      t.headsUpOffsetDays,
      t.locked?.headsUpOffsetDays === true,
      o.headsUpOffsetDays,
    ),
    deletionWarningOffsetDays: pick(
      d.deletionWarningOffset,
      t.deletionWarningOffsetDays,
      t.locked?.deletionWarningOffsetDays === true,
      o.deletionWarningOffsetDays,
    ),
    gracePeriodDays: pick(
      d.gracePeriod,
      t.gracePeriodDays,
      t.locked?.gracePeriodDays === true,
      o.gracePeriodDays,
    ),
  };
}

/** The days of each of the values. */
export function effectiveOfValues(v: RotationValues): Effective {
  return {
    lifetimeDays: v.lifetimeDays.days,
    rotationThresholdDays: v.rotationThresholdDays.days,
    headsUpOffsetDays: v.headsUpOffsetDays.days,
    deletionWarningOffsetDays: v.deletionWarningOffsetDays.days,
    gracePeriodDays: v.gracePeriodDays.days,
  };
}

/** How messages name the Team whose defaults Lock a value. */
function teamName(t: TeamDefaults): string {
  return t.name ? `The ${t.name} Team's defaults` : "The Team's defaults";
}

/**
 * Applies a Rotation binding's overrides to the Organization defaults, for
 * a binding whose Team sets no defaults of its own, as resolveTeam does.
 */
export function resolve(
  d: RotationDefaults,
  o: Overrides,
  policy: TenantPolicy = {},
): { effective: Effective; violations: [] } | { effective: undefined; violations: Violation[] } {
  return resolveTeam(d, {}, o, policy);
}

/**
 * Applies a Rotation binding's overrides to its Team's defaults and the
 * Organization defaults, by the rule in pick, and checks the result. An
 * override of a Locked value, the Organization's or the Team's, breaks the
 * `locked` rule unless it equals the value. A Lifetime the Organization
 * doesn't Lock must be at most the longest it allows.
 */
export function resolveTeam(
  d: RotationDefaults,
  t: TeamDefaults,
  o: Overrides,
  policy: TenantPolicy = {},
): { effective: Effective; violations: [] } | { effective: undefined; violations: Violation[] } {
  const values = layer(d, t, o);
  const e = effectiveOfValues(values);
  const f = overrideFields;
  const v: Violation[] = [];
  const settings: [string, string, RotationValue, number | undefined][] = [
    [f.lifetime, "Lifetime", values.lifetimeDays, o.lifetimeDays],
    [f.threshold, "rotation", values.rotationThresholdDays, o.rotationThresholdDays],
    [f.headsUp, "Heads-up email", values.headsUpOffsetDays, o.headsUpOffsetDays],
    [
      f.deletionWarning,
      "Deletion warning email",
      values.deletionWarningOffsetDays,
      o.deletionWarningOffsetDays,
    ],
    [f.gracePeriod, "Grace period", values.gracePeriodDays, o.gracePeriodDays],
  ];
  for (const [field, name, value, override] of settings) {
    if (override === undefined || value.lockedBy === null || override === value.days) continue;
    const days = plural(value.days, "day");
    const when =
      field === f.lifetime ? "" : field === f.gracePeriod ? " after expiry" : " before expiry";
    const [who, ask] =
      value.lockedBy === "team"
        ? [teamName(t), "ask a Team owner to unlock it"]
        : ["The Organization defaults", "ask an Organization admin to unlock it"];
    v.push({
      field,
      rule: "locked",
      message: `${who} lock the ${name} to ${days}${when}. Leave it at ${days}, or ${ask}.`,
    });
  }

  v.push(
    ...checkValues(e, [policy], {
      fields: f,
      lifetime: values.lifetimeDays.lockedBy,
      threshold: values.rotationThresholdDays.lockedBy,
      headsUp: values.headsUpOffsetDays.lockedBy,
      deletionWarning: values.deletionWarningOffsetDays.lockedBy,
      maxLifetime: d.lifetime.maxDays,
    }),
  );
  if (values.lifetimeDays.lockedBy !== "organization") v.push(...checkAllowed(e.lifetimeDays, d));
  return v.length > 0 ? { effective: undefined, violations: v } : { effective: e, violations: [] };
}

/**
 * Checks a Team's own values, the overrides in t, against the Organization
 * defaults d, as a Team owner saves them. The fields it sets that the
 * Organization Locks to another value come back in lockedByOrganization,
 * before any rule is checked: the API refuses them with 409
 * locked_by_organization. The rest, with the Organization's values where
 * the Team sets none, must meet the rules Organization defaults do.
 * policies are checked only when the Team sets a Lifetime; the caller
 * passes them only when it changes it.
 */
export function validateTeamDefaults(
  d: RotationDefaults,
  t: TeamDefaults,
  policies: readonly TenantPolicy[] = [],
): { lockedByOrganization: string[]; violations: Violation[] } {
  const f = overrideFields;
  const lockedByOrganization = (
    [
      [f.lifetime, d.lifetime, t.lifetimeDays],
      [f.threshold, d.rotationThreshold, t.rotationThresholdDays],
      [f.headsUp, d.headsUpOffset, t.headsUpOffsetDays],
      [f.deletionWarning, d.deletionWarningOffset, t.deletionWarningOffsetDays],
      [f.gracePeriod, d.gracePeriod, t.gracePeriodDays],
    ] as const
  ).flatMap(([field, org, own]) =>
    org.locked && own !== undefined && own !== org.days ? [field] : [],
  );
  if (lockedByOrganization.length > 0) return { lockedByOrganization, violations: [] };

  // The Team's own Locks don't stop its Team owners changing a value.
  const values = layer(d, { ...t, locked: {} }, {});
  const e = effectiveOfValues(values);
  const setsLifetime = t.lifetimeDays !== undefined && !d.lifetime.locked;
  const v = checkValues(e, setsLifetime ? policies : [], {
    fields: f,
    lifetime: values.lifetimeDays.lockedBy,
    threshold: values.rotationThresholdDays.lockedBy,
    headsUp: values.headsUpOffsetDays.lockedBy,
    deletionWarning: values.deletionWarningOffsetDays.lockedBy,
    maxLifetime: d.lifetime.maxDays,
  });
  if (setsLifetime) v.push(...checkAllowed(e.lifetimeDays, d));
  // A Lock holds a value the Team sets. One of what the Organization Locks
  // isn't kept, so it holds nothing to check.
  const locks = [
    [f.lifetime, "Lifetime", t.locked?.lifetimeDays, d.lifetime.locked, t.lifetimeDays],
    [
      f.threshold,
      "rotation",
      t.locked?.rotationThresholdDays,
      d.rotationThreshold.locked,
      t.rotationThresholdDays,
    ],
    [
      f.headsUp,
      "Heads-up email",
      t.locked?.headsUpOffsetDays,
      d.headsUpOffset.locked,
      t.headsUpOffsetDays,
    ],
    [
      f.deletionWarning,
      "Deletion warning email",
      t.locked?.deletionWarningOffsetDays,
      d.deletionWarningOffset.locked,
      t.deletionWarningOffsetDays,
    ],
    [
      f.gracePeriod,
      "Grace period",
      t.locked?.gracePeriodDays,
      d.gracePeriod.locked,
      t.gracePeriodDays,
    ],
  ] as const;
  for (const [field, name, locked, orgLocked, own] of locks) {
    if (locked === true && !orgLocked && own === undefined) {
      v.push({
        field,
        rule: "lock_needs_value",
        message: `A Lock holds the value every Rotation binding of the Team uses, so set the ${name} to Lock it, or leave it unlocked to follow the Organization default.`,
      });
    }
  }
  return { lockedByOrganization: [], violations: v };
}

/**
 * Checks a Lifetime set below the Organization, which doesn't Lock its own,
 * against the longest it allows. One out of range breaks `lifetime_range`
 * instead.
 */
function checkAllowed(lifetime: number, d: RotationDefaults): Violation[] {
  const { maxDays } = d.lifetime;
  if (!inLifetimeRange(lifetime) || lifetime <= maxDays) return [];
  return [
    {
      field: overrideFields.lifetime,
      rule: "lifetime_not_allowed",
      message: `The Organization defaults don't allow a Lifetime of ${String(lifetime)} days. Choose ${String(maxDays)} days or less.`,
    },
  ];
}

function effectiveOf(d: RotationDefaults): Effective {
  return {
    lifetimeDays: d.lifetime.days,
    rotationThresholdDays: d.rotationThreshold.days,
    headsUpOffsetDays: d.headsUpOffset.days,
    deletionWarningOffsetDays: d.deletionWarningOffset.days,
    gracePeriodDays: d.gracePeriod.days,
  };
}

/** One way to fix a broken rule, unless the value it changes is Locked, and by whom. */
interface Fix {
  locked: LockedBy;
  text: string;
}

/** A fix that's open unless locked. */
function fixFor(locked: boolean, text: string): Fix {
  return { locked: locked ? "organization" : null, text };
}

/**
 * A fix that changes the Lifetime: Locked by whoever Locks it, and
 * otherwise open unless unavailable, when no Lifetime allowed would do.
 */
function lifetimeFix(locked: LockedBy, unavailable: boolean, text: string): Fix {
  return { locked: locked === null && unavailable ? "organization" : locked, text };
}

/**
 * The fixes that don't change a Locked value, as a sentence. With none, it
 * says whom to ask: a Team owner if the Team Locks any of the values, and
 * otherwise an Organization admin.
 */
function fixes(...fs: Fix[]): string {
  const open = fs.filter((f) => f.locked === null).map((f) => f.text);
  if (open.length === 0) return fs.some((f) => f.locked === "team") ? ASK_TEAM_OWNER : ASK_ADMIN;
  const s = open.join(" or ");
  return `${s.charAt(0).toUpperCase()}${s.slice(1)}.`;
}

/**
 * The rules that hold for any set of values, against each policy, each
 * checked on its own, but nothing is compared with a Lifetime out of range.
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

  const validLifetime = inLifetimeRange(lifetime);
  if (!validLifetime) {
    const text =
      lifetime < MIN_LIFETIME_DAYS
        ? `choose ${n(MIN_LIFETIME_DAYS)} days or more`
        : `choose ${n(c.maxLifetime)} days or less`;
    v.push({
      field: f.lifetime,
      rule: "lifetime_range",
      message: `A Lifetime must be ${n(MIN_LIFETIME_DAYS)} to ${n(MAX_LIFETIME_DAYS)} days. ${fixes({ locked: c.lifetime, text })}`,
    });
  }
  // The longest Lifetime that would do, within the strictest of all the
  // policies, so that a fix suggested for one policy doesn't break another.
  const longest = Math.min(c.maxLifetime, strictest(policies) ?? c.maxLifetime);
  for (const p of policies) {
    const limit = p.maxPasswordLifetimeDays;
    if (limit === undefined || !validLifetime || lifetime <= limit) continue;
    v.push({
      field: f.lifetime,
      rule: "lifetime_policy_cap",
      message: `${limits(p, limit)}, so a Lifetime of ${n(lifetime)} days would be refused. ${fixes(
        // Only if some Lifetime meets every policy.
        lifetimeFix(
          c.lifetime,
          longest < MIN_LIFETIME_DAYS,
          `choose a Lifetime of ${n(longest)} days or less`,
        ),
        { locked: null, text: "ask an Entra admin to relax the policy" },
      )}`,
    });
  }

  for (const [field, name, days] of [
    [f.threshold, "rotation", threshold],
    [f.headsUp, "Heads-up email", headsUp],
    [f.deletionWarning, "Deletion warning email", deletion],
  ] as const) {
    if (days < 1)
      v.push({
        field,
        rule: "days_positive",
        message: `The ${name} must be at least 1 day before expiry.`,
      });
  }
  if (e.gracePeriodDays < 0 || e.gracePeriodDays > MAX_GRACE_PERIOD_DAYS) {
    v.push({
      field: f.gracePeriod,
      rule: "grace_period_range",
      message: `The Grace period must be 0 to ${n(MAX_GRACE_PERIOD_DAYS)} days after expiry.`,
    });
  }

  // A longer Lifetime is a fix only if one that would do is longer than
  // days.
  const longerLifetime = (days: number): Fix =>
    lifetimeFix(
      c.lifetime,
      longest < MIN_LIFETIME_DAYS || longest <= days,
      "choose a longer Lifetime",
    );
  if (validLifetime && threshold >= lifetime) {
    v.push({
      field: f.threshold,
      rule: "threshold_below_lifetime",
      message: `The rotation must come after the client secret is created: fewer than ${n(lifetime)} days before expiry, its Lifetime. ${fixes(
        { locked: c.threshold, text: "rotate later" },
        longerLifetime(threshold),
      )}`,
    });
  }
  if (headsUp <= threshold) {
    v.push({
      field: f.headsUp,
      rule: "heads_up_above_threshold",
      message: `The Heads-up email must go out before the rotation: more than ${plural(threshold, "day")} before expiry. ${fixes(
        { locked: c.headsUp, text: "send the Heads-up email earlier" },
        { locked: c.threshold, text: "rotate later" },
      )}`,
    });
  }
  if (validLifetime && headsUp >= lifetime) {
    v.push({
      field: f.headsUp,
      rule: "heads_up_below_lifetime",
      message: `The Heads-up email must go out after the client secret is created: fewer than ${n(lifetime)} days before expiry, its Lifetime. ${fixes(
        { locked: c.headsUp, text: "send the Heads-up email later" },
        longerLifetime(headsUp),
      )}`,
    });
  }
  if (deletion >= threshold) {
    v.push({
      field: f.deletionWarning,
      rule: "deletion_warning_below_threshold",
      message: `The Deletion warning email must go out after the rotation: fewer than ${plural(threshold, "day")} before expiry. ${fixes(
        { locked: c.deletionWarning, text: "send the Deletion warning email later" },
        { locked: c.threshold, text: "rotate earlier" },
      )}`,
    });
  }
  return v;
}

/** Whether it's a Lifetime Lookout gives a client secret. */
export function inLifetimeRange(days: number): boolean {
  return days >= MIN_LIFETIME_DAYS && days <= MAX_LIFETIME_DAYS;
}

function hasDuplicate(xs: readonly number[]): boolean {
  return new Set(xs).size !== xs.length;
}
