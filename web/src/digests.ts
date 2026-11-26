import type { DigestCadence, DigestWeekday } from "./api/client";

/** When a digest goes out, as the person edits it. */
export interface Schedule {
  cadence: DigestCadence;
  time: string;
  weekday: DigestWeekday;
}

/** Whether a draft schedule is the saved one, so there's nothing to save. */
export function sameSchedule(a: Schedule, b: Schedule): boolean {
  return a.cadence === b.cadence && a.time === b.time && a.weekday === b.weekday;
}

/**
 * What a digest's form saves: its draft, except that a field its cadence
 * hides keeps its saved value, whatever was picked before it hid. A Time
 * of day shows unless it's off, and a Day only for a weekly one. So the
 * form has something to save only when what it shows differs from what's
 * saved, and never saves a change that isn't on screen; a field shown
 * again still has what was picked.
 */
export function scheduleToSave(draft: Schedule, saved: Schedule): Schedule {
  return {
    cadence: draft.cadence,
    time: draft.cadence === "off" ? saved.time : draft.time,
    weekday: draft.cadence === "weekly" ? draft.weekday : saved.weekday,
  };
}
