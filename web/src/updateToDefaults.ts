import type { RotationBinding } from "./api/client";
import { expiresWithin, plural, rotationValueName, rotationValueNames } from "./labels";
import {
  validateSchedule,
  type Schedule,
  type TenantPolicy,
  type Violation,
  type ViolationRule,
} from "./rotationPolicy";

// "Update to current defaults" for one Rotation binding: which of its values
// differ from what a new binding would get, whether the ones ticked fit with
// the ones kept, and what saving them does. components/Bindings.tsx shows it.

export type ValueField = keyof Schedule;

type Values = Pick<RotationBinding, "schedule" | "defaults">;

/** The values a new binding of its Team would have another number for, in the rotation schedule's order. */
export function differingValues(b: Values): ValueField[] {
  return rotationValueNames
    .map(([field]) => field)
    .filter((field) => b.schedule[field] !== b.defaults[field].days);
}

/** The binding's own numbers, with the defaults' in place of those ticked. */
export function updatedSchedule(b: Values, ticked: ReadonlySet<ValueField>): Schedule {
  const schedule = { ...b.schedule };
  for (const field of ticked) schedule[field] = b.defaults[field].days;
  return schedule;
}

/** The two values that each rule about their order compares. */
const compared: Partial<Record<ViolationRule, [ValueField, ValueField]>> = {
  threshold_below_lifetime: ["rotationThresholdDays", "lifetimeDays"],
  heads_up_above_threshold: ["headsUpOffsetDays", "rotationThresholdDays"],
  heads_up_below_lifetime: ["headsUpOffsetDays", "lifetimeDays"],
  deletion_warning_below_threshold: ["deletionWarningOffsetDays", "rotationThresholdDays"],
};

/** Why the ticked and the kept numbers can't be saved together. */
export interface Problems {
  /** Two of them are in the wrong order. */
  misfits: string[];
  /** One can't be saved whatever the others are, such as over the Entra tenant's limit. */
  refusals: string[];
}

/** Checks what ticked would save by the API's rules, and says what to tick or untick instead. */
export function problemsOf(
  b: Values,
  ticked: ReadonlySet<ValueField>,
  policy: TenantPolicy,
  teamName?: string,
): Problems {
  const check = (t: ReadonlySet<ValueField>): Violation[] =>
    validateSchedule(
      { ...b.defaults, ...(teamName ? { teamName } : {}) },
      updatedSchedule(b, t),
      b.schedule,
      policy,
    );
  const next = updatedSchedule(b, ticked);
  const differing = differingValues(b);
  const out: Problems = { misfits: [], refusals: [] };
  for (const { rule, message } of check(ticked)) {
    const pair = compared[rule];
    if (!pair) {
      out.refusals.push(
        rule === "lifetime_policy_cap" && policy.maxPasswordLifetimeDays !== undefined
          ? `${policy.entraTenant ? `The Entra tenant ${policy.entraTenant}` : "The Entra tenant"} limits client secrets to ${plural(policy.maxPasswordLifetimeDays, "day")}, so it would refuse a Lifetime of ${plural(next.lifetimeDays, "day")}. Untick Lifetime, or ask an Entra admin to relax the policy.`
          : message,
      );
      continue;
    }
    // Only what puts this right: the defaults may not fit together either.
    const fixes = pair.filter((field) => {
      if (!differing.includes(field)) return false;
      const other = new Set(ticked);
      if (!other.delete(field)) other.add(field);
      return !check(other).some((v) => v.rule === rule);
    });
    const tick = fixes
      .filter((field) => !ticked.has(field))
      .map(
        (field) =>
          `tick ${rotationValueName(field)}${pair.some((f) => ticked.has(f)) ? " too" : ""}`,
      );
    const untick = fixes
      .filter((field) => ticked.has(field))
      .map((field) => `untick ${rotationValueName(field)}`);
    const fix = [...tick, ...untick].join(", or ") || "edit the binding instead";
    out.misfits.push(`${misfit(rule, next)} ${fix.charAt(0).toUpperCase()}${fix.slice(1)}.`);
  }
  return out;
}

/** What's wrong with the order of two of the values. */
function misfit(rule: ViolationRule, s: Schedule): string {
  const lifetime = plural(s.lifetimeDays, "day");
  const rotation = plural(s.rotationThresholdDays, "day");
  const headsUp = plural(s.headsUpOffsetDays, "day");
  switch (rule) {
    case "threshold_below_lifetime":
      return `The rotation, ${rotation} before expiry, must come after the client secret is created, ${lifetime} before expiry.`;
    case "heads_up_below_lifetime":
      return `The Heads-up email, ${headsUp}, must go out after the client secret is created, ${lifetime} before expiry.`;
    case "deletion_warning_below_threshold":
      return `The Deletion warning email, ${plural(s.deletionWarningOffsetDays, "day")}, must go out after the rotation, ${rotation} before expiry.`;
    default:
      return `The Heads-up email, ${headsUp}, must go out before the rotation, ${rotation} before expiry.`;
  }
}

/** What saving another schedule does to a binding, besides changing its numbers. */
export interface Effects {
  /**
   * Set if saving makes it rotate, when it wouldn't have: straight away, or,
   * if it's failing, at Lookout's next hourly try. It's because its current
   * client secret, which expires at endAt, is inside the rotation threshold,
   * or, without endAt, because someone asked for a rotation that its values
   * stopped.
   */
  rotates: { when: "now" | "hourly"; endAt?: string } | null;
  /**
   * How many superseded client secrets are deleted sooner, and when the first
   * of them is and would have been. at is null for straight away.
   */
  cleanup: { count: number; at: string | null; was: string } | null;
  /**
   * How long the client secrets it creates from now on last, if that changes.
   * A rotation in progress keeps the Lifetime it began with. currentEndAt is
   * when the current one expires, while it's there and hasn't.
   */
  lifetime: { days: number; rotating: boolean; currentEndAt: string | null } | null;
}

const DAY_MS = 24 * 60 * 60_000;

/**
 * What saving next, which must be a schedule the API takes, does to b. It
 * follows the server: ListBindingsDueForRotation and Rotator.Rotate for a
 * rotation, ListBindingsDueForCleanup for a cleanup.
 */
export function effectsOf(
  b: RotationBinding,
  next: Schedule,
  policy: TenantPolicy,
  now = Date.now(),
): Effects {
  const saved = b.schedule;
  const endAt = b.currentClientSecret?.endAt ?? null;
  // A paused or Broken binding neither rotates nor cleans up on schedule.
  const runs = b.state === "active" || b.state === "failing";
  // A Broken one rotates only for a request made since it broke, its repair.
  // One tried since then had one; a request from before doesn't count.
  const repairing =
    b.state === "broken" &&
    b.rotationQueued &&
    b.brokenAt !== null &&
    b.lastAttemptAt !== null &&
    new Date(b.lastAttemptAt) > new Date(b.brokenAt);

  const due = (s: Schedule) => expiresWithin(endAt, s.rotationThresholdDays, now);
  const did = b.invalidReason === null && (b.rotationQueued || due(saved));
  // A Lifetime it keeps saves over the Entra tenant's limit, and still can't rotate.
  const allowed = next.lifetimeDays <= (policy.maxPasswordLifetimeDays ?? Infinity);
  const does = allowed && (b.rotationQueued || due(next));
  // The one in progress goes on, and its client secret starts the count again.
  const rotates = (runs || repairing) && b.rotation === null && !did && does;

  const sooner = runs
    ? b.supersededClientSecrets.flatMap((s) => {
        if (s.endAt === null || s.cleanupAt === null || s.cleanupQueued) return [];
        const was = new Date(s.cleanupAt).getTime();
        const at = new Date(s.endAt).getTime() + next.gracePeriodDays * DAY_MS;
        return at < was && was > now ? [{ at, was }] : [];
      })
    : [];
  const first = sooner.sort((x, y) => x.at - y.at).at(0);

  return {
    rotates: rotates
      ? {
          when: b.failingSince !== null ? "hourly" : "now",
          // A Broken one's current client secret is gone, whenever it expires.
          ...(runs && endAt !== null && due(next) ? { endAt } : {}),
        }
      : null,
    cleanup: first
      ? {
          count: sooner.length,
          at: first.at > now ? new Date(first.at).toISOString() : null,
          was: new Date(first.was).toISOString(),
        }
      : null,
    lifetime:
      next.lifetimeDays === saved.lifetimeDays
        ? null
        : {
            days: next.lifetimeDays,
            rotating: b.rotation !== null,
            currentEndAt:
              endAt !== null && b.brokenAt === null && new Date(endAt).getTime() > now
                ? endAt
                : null,
          },
  };
}
