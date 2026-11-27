// How bad a count is, by its share of the total it's part of: the colour
// rule of the Overview's Needs attention cards, and of the expired and
// expiring client secrets in Your Teams and the Team page's At a glance
// (docs/design/direction.md, Stat cards).

/**
 * None: nothing to act on. Some: a little. Many: a share of the total that
 * needs acting on soon.
 */
export type Severity = "none" | "some" | "many";

/** From this share of the total, in percent, a count is Many. */
export const manyPercent = 10;

/**
 * Below this count, a count is never Many, whatever its share: 1 of 2 is
 * 50%, but one client secret isn't a crisis.
 */
export const manyFloor = 3;

/**
 * How bad n out of d is: None at 0, Many at manyPercent of the total or more
 * and at least manyFloor, and Some otherwise. It works from the exact share,
 * not the rounded one formatShare shows. With no total there's nothing to
 * judge, so it's undefined.
 */
export function severity(n: number, d: number): Severity | undefined {
  if (d <= 0) return undefined;
  if (n <= 0) return "none";
  // In whole numbers, so 3 of 30 is exactly 10%.
  return n * 100 >= manyPercent * d && n >= manyFloor ? "many" : "some";
}

/**
 * n out of d as a whole percentage: "<1%" for a share under 1% but above
 * none, and never "100%" unless it's all of them.
 */
export function formatShare(n: number, d: number): string {
  if (d <= 0 || n <= 0) return "0%";
  if (n * 100 < d) return "<1%";
  const rounded = Math.round((n * 100) / d);
  return `${String(rounded === 100 && n < d ? 99 : rounded)}%`;
}

/**
 * A coverage card's share, managed out of total: a whole percentage that
 * reads 0% or 100% only when it's exactly that, "<1%" when some but under
 * 1% are managed, and ">99%" when all but under 1% are. With nothing to
 * measure it's a plain 0, as there's no share to show.
 */
export function formatCoverage(managed: number, total: number): string | number {
  if (total <= 0) return 0;
  if (managed <= 0) return "0%";
  if (managed >= total) return "100%";
  if (managed * 100 < total) return "<1%";
  if (managed * 100 > 99 * total) return ">99%";
  return `${String(Math.round((managed * 100) / total))}%`;
}

/** Each Severity's word, which a Pill shows beside its colour. */
export const severityWord: Record<Severity, string> = {
  none: "None",
  some: "Some",
  many: "Many",
};

/** Each Severity's Pill tone. */
export const severityTone = {
  none: "success",
  some: "warning",
  many: "danger",
} as const satisfies Record<Severity, string>;
