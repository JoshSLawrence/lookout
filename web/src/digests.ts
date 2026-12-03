import type { DigestCadence, DigestMonthDay, DigestWeekday } from "./api/client";

/** When a digest goes out, as the person edits it. */
export interface Schedule {
  cadence: DigestCadence;
  time: string;
  weekday: DigestWeekday;
  monthDay: DigestMonthDay;
}

/** Whether a draft schedule is the saved one, so there's nothing to save. */
export function sameSchedule(a: Schedule, b: Schedule): boolean {
  return (
    a.cadence === b.cadence &&
    a.time === b.time &&
    a.weekday === b.weekday &&
    a.monthDay === b.monthDay
  );
}

/**
 * What a digest's form saves: its draft, except that a field its cadence
 * hides keeps its saved value, whatever was picked before it hid. A Time
 * of day shows unless it's off, a Day only for a weekly one, and a Day of
 * the month only for a monthly one. So the form has something to save only
 * when what it shows differs from what's saved, and never saves a change
 * that isn't on screen; a field shown again still has what was picked.
 */
export function scheduleToSave(draft: Schedule, saved: Schedule): Schedule {
  return {
    cadence: draft.cadence,
    time: draft.cadence === "off" ? saved.time : draft.time,
    weekday: draft.cadence === "weekly" ? draft.weekday : saved.weekday,
    monthDay: draft.cadence === "monthly" ? draft.monthDay : saved.monthDay,
  };
}

/** A day of the month as an ordinal: 1st, 2nd, 3rd, 11th, 22nd, 31st. */
export function ordinal(day: number): string {
  const tens = day % 100;
  const suffix =
    tens >= 11 && tens <= 13
      ? "th"
      : day % 10 === 1
        ? "st"
        : day % 10 === 2
          ? "nd"
          : day % 10 === 3
            ? "rd"
            : "th";
  return `${String(day)}${suffix}`;
}

/**
 * The day of the month a monthly digest goes out, in a phrase: "on the
 * 15th", or, for the 29th to the 31st, which some months don't have, "on
 * the 31st, or the month’s last day,".
 */
export function onMonthDay(day: number): string {
  return day > 28 ? `on the ${ordinal(day)}, or the month’s last day,` : `on the ${ordinal(day)}`;
}
