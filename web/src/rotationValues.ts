import type { RotationValue, RotationValues } from "./api/client";
import { plural } from "./labels";

// How pages name a Rotation binding's values, and a Team's, and where each
// comes from. components/RotationValues.tsx shows them.

/** The five values, in time order as in the rotation schedule, with its names. */
export const rotationValueNames: [keyof RotationValues, string][] = [
  ["lifetimeDays", "Lifetime"],
  ["headsUpOffsetDays", "Heads-up email"],
  ["rotationThresholdDays", "Rotation"],
  ["deletionWarningOffsetDays", "Deletion warning email"],
  ["gracePeriodDays", "Grace period"],
];

/** A value's name to start a heading with: "Rotation", "Heads-up email". */
export function rotationValueName(field: keyof RotationValues): string {
  return rotationValueNames.find(([f]) => f === field)?.[1] ?? field;
}

/** A value's days, and what they count: "180 days" of Lifetime, "30 days before expiry", "3 days after expiry". */
export function valueText(field: keyof RotationValues, days: number): string {
  if (field === "lifetimeDays") return plural(days, "day");
  return `${plural(days, "day")} ${field === "gracePeriodDays" ? "after" : "before"} expiry`;
}

/** Who Locks a value, as a phrase: "Locked by the Organization", "Locked by Payments". */
export function lockedByText(value: RotationValue, teamName?: string): string | null {
  switch (value.lockedBy) {
    case "organization":
      return "Locked by the Organization";
    case "team":
      return teamName ? `Locked by ${teamName}` : "Locked by this Team";
    default:
      return null;
  }
}

/** Where a value comes from, as a phrase: "Team default". */
export function sourceText(value: RotationValue): string {
  switch (value.source) {
    case "team":
      return "Team default";
    case "binding":
      return "this binding’s own";
    default:
      return "Organization default";
  }
}
