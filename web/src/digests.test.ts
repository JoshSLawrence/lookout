import { describe, expect, it } from "vitest";

import { onMonthDay, ordinal, scheduleToSave, type Schedule } from "./digests";

const saved: Schedule = { cadence: "weekly", time: "08:00", weekday: "monday", monthDay: 1 };

describe("scheduleToSave", () => {
  it("keeps what each cadence shows, and the saved value of what it hides", () => {
    const draft: Schedule = { cadence: "weekly", time: "09:30", weekday: "friday", monthDay: 15 };
    expect(scheduleToSave(draft, saved)).toEqual({ ...draft, monthDay: 1 });
    expect(scheduleToSave({ ...draft, cadence: "daily" }, saved)).toEqual({
      cadence: "daily",
      time: "09:30",
      weekday: "monday",
      monthDay: 1,
    });
    expect(scheduleToSave({ ...draft, cadence: "monthly" }, saved)).toEqual({
      cadence: "monthly",
      time: "09:30",
      weekday: "monday",
      monthDay: 15,
    });
    expect(scheduleToSave({ ...draft, cadence: "off" }, saved)).toEqual({
      cadence: "off",
      time: "08:00",
      weekday: "monday",
      monthDay: 1,
    });
  });
});

describe("ordinal", () => {
  it("names each day of the month", () => {
    const want: Record<number, string> = {
      1: "1st",
      2: "2nd",
      3: "3rd",
      4: "4th",
      11: "11th",
      12: "12th",
      13: "13th",
      21: "21st",
      22: "22nd",
      23: "23rd",
      28: "28th",
      30: "30th",
      31: "31st",
    };
    for (const [day, name] of Object.entries(want)) expect(ordinal(Number(day))).toBe(name);
  });
});

describe("onMonthDay", () => {
  it("says a day some months don't have falls back to the month's last day", () => {
    expect(onMonthDay(15)).toBe("on the 15th");
    expect(onMonthDay(28)).toBe("on the 28th");
    expect(onMonthDay(29)).toBe("on the 29th, or the month’s last day,");
    expect(onMonthDay(31)).toBe("on the 31st, or the month’s last day,");
  });
});
