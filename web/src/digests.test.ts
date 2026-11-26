import { describe, expect, it } from "vitest";

import { scheduleToSave, type Schedule } from "./digests";

const saved: Schedule = { cadence: "weekly", time: "08:00", weekday: "monday" };

describe("scheduleToSave", () => {
  it("keeps what each cadence shows, and the saved value of what it hides", () => {
    const draft: Schedule = { cadence: "weekly", time: "09:30", weekday: "friday" };
    expect(scheduleToSave(draft, saved)).toEqual(draft);
    expect(scheduleToSave({ ...draft, cadence: "daily" }, saved)).toEqual({
      cadence: "daily",
      time: "09:30",
      weekday: "monday",
    });
    expect(scheduleToSave({ ...draft, cadence: "off" }, saved)).toEqual({
      cadence: "off",
      time: "08:00",
      weekday: "monday",
    });
  });
});
