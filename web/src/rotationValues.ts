import type { RotationValue, RotationValues } from "./api/client";

// How pages name a Rotation binding's values, and a Team's, and where each
// comes from. components/RotationValues.tsx shows them.

/** The four values, in the order every page lists them, with their names. */
export const rotationValueNames: [keyof RotationValues, string][] = [
  ["lifetimeDays", "Lifetime"],
  ["rotationThresholdDays", "Rotation threshold"],
  ["headsUpOffsetDays", "Heads-up offset"],
  ["deletionWarningOffsetDays", "Deletion-warning offset"],
];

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
