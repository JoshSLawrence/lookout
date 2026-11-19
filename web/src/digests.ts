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
