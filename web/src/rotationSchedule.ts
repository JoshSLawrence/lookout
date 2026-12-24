// Where the points and names of the rotation schedule's line go
// (components/RotationSchedule.tsx; docs/design/direction.md §3, Rotation
// schedule): plain arithmetic, apart from the drawing.

/** How many of a client secret's last days the line can show. */
const SCALES = [60, 90, 180, 365, 730];

/**
 * How many of the last days the line shows: the smallest scale that holds
 * the largest of days with a fifth to spare, and never more than the
 * Lifetime. At the Lifetime, the whole life is on the line, with no break.
 */
export function scaleFor(days: readonly number[], lifetime: number): number {
  const wanted = (Math.max(1, ...days) * 6) / 5;
  return Math.min(SCALES.find((s) => s >= wanted) ?? Infinity, lifetime);
}

/** The three values whose points move, in days before expiry: null while one has no number. */
export interface ScheduleDays {
  headsUp: number | null;
  rotation: number | null;
  deletionWarning: number | null;
}

/**
 * The fewest and most days the point of key can be moved to: a day short of
 * its neighbours, from 1 to a day under the Lifetime. One already past them,
 * as after a default changed, is let back from where it is, but no further
 * out. Where its neighbours leave it no day at all, they don't hold it.
 */
export function limitsOf(
  key: keyof ScheduleDays,
  days: ScheduleDays,
  lifetime: number,
): [least: number, most: number] {
  const { headsUp, rotation, deletionWarning } = days;
  const after = { headsUp: rotation, rotation: deletionWarning, deletionWarning: null }[key];
  const before = { headsUp: null, rotation: headsUp, deletionWarning: rotation }[key];
  const least = Math.max(1, (after ?? 0) + 1);
  const most = Math.min(lifetime, before ?? lifetime) - 1;
  if (least > most) return [1, lifetime - 1];
  const now = days[key] ?? least;
  return [Math.min(least, now), Math.max(most, now)];
}

const DAY_MS = 24 * 60 * 60_000;

/** A client secret's own days and dates, for a line that shows them. */
export interface ScheduleDates {
  /** From its creation to its expiry, in days: not always a whole number, nor the Lifetime set. */
  lifetime: number;
  /** From now to its expiry, in days: where Today is. */
  daysLeft: number;
  /** When it's at each point, in ISO form. */
  on: Record<"created" | keyof ScheduleDays | "expires" | "gracePeriod", string>;
}

/**
 * The dates of a client secret created at startAt that expires at endAt,
 * counted from its expiry with the values in force. Null where a line would
 * mislead: either date isn't known, it has expired (still current, it isn't
 * deleted as the line would say), or its Heads-up would be before its creation.
 */
export function datesOf(
  startAt: string | null | undefined,
  endAt: string | null | undefined,
  days: Record<keyof ScheduleDays | "gracePeriod", number>,
  now = Date.now(),
): ScheduleDates | null {
  if (!startAt || !endAt) return null;
  const end = new Date(endAt).getTime();
  const lifetime = (end - new Date(startAt).getTime()) / DAY_MS;
  if (end <= now || days.headsUp >= lifetime) return null;
  const before = (n: number) => new Date(end - n * DAY_MS).toISOString();
  return {
    lifetime,
    daysLeft: (end - now) / DAY_MS,
    on: {
      created: startAt,
      headsUp: before(days.headsUp),
      rotation: before(days.rotation),
      deletionWarning: before(days.deletionWarning),
      expires: endAt,
      gracePeriod: before(-days.gracePeriod),
    },
  };
}

/** The least space between two names in a row, in pixels. */
const NAME_GAP = 8;

/** How far right of its place a name may sit, in pixels, if that saves a row. */
const NAME_SHIFT = 12;

/** A name under the line: where its point is, and how wide it is, in pixels. */
export interface ScheduleName {
  at: number;
  width: number;
}

/**
 * Where each name goes under a line of width pixels, in the order given:
 * centred on its point, inside the line's ends, in the first row, from 0,
 * where it covers no other.
 */
export function placeNames(
  names: readonly ScheduleName[],
  width: number,
): { left: number; row: number }[] {
  const placed = names.map(() => ({ left: 0, row: 0 }));
  /** Where the last name of each row ends. */
  const ends: number[] = [];
  const leftToRight = names.map((name, i) => ({ ...name, i })).sort((a, b) => a.at - b.at);
  for (const name of leftToRight) {
    const centred = Math.max(0, Math.min(width - name.width, name.at - name.width / 2));
    const free = ends.findIndex(
      (end) => centred >= end + NAME_GAP - NAME_SHIFT && end + NAME_GAP + name.width <= width,
    );
    const row = free < 0 ? ends.length : free;
    const left = Math.max(centred, (ends[row] ?? -NAME_GAP) + NAME_GAP);
    ends[row] = left + name.width;
    placed[name.i] = { left, row };
  }
  return placed;
}
