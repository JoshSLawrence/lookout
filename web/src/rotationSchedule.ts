// Where the points and names of the rotation schedule's line go
// (components/RotationSchedule.tsx, docs/design/proposals/rotation-timeline.md
// §3): plain arithmetic, apart from the drawing.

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
