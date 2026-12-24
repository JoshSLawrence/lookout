import type { RotationValue, RotationValues } from "./api/client";
import { plural } from "./labels";

// How pages say a Rotation binding's values, and a Team's defaults and where
// each comes from. components/RotationValues.tsx shows them, by their names in
// labels.ts (rotationValueNames).

/** A value's days, and what they count: "180 days" of Lifetime, "30 days before expiry", "3 days after expiry". */
export function valueText(field: keyof RotationValues, days: number): string {
  if (field === "lifetimeDays") return plural(days, "day");
  return `${plural(days, "day")} ${field === "gracePeriodDays" ? "after" : "before"} expiry`;
}

/** Who Locks a value, as a phrase: "Locked by the Organization", "Locked by Payments". */
export function lockedByText(
  value: Pick<RotationValue, "lockedBy">,
  teamName?: string,
): string | null {
  switch (value.lockedBy) {
    case "organization":
      return "Locked by the Organization";
    case "team":
      return teamName ? `Locked by ${teamName}` : "Locked by this Team";
    default:
      return null;
  }
}

/** Whose default a value is, as a phrase: "Team default". */
export function sourceText(value: RotationValue): string {
  return value.source === "team" ? "Team default" : "Organization default";
}

/** What a new Rotation binding would have in place of a value that differs: "New bindings use 45 days". */
export function newBindingsUse(value: Pick<RotationValue, "days">): string {
  return `New bindings use ${plural(value.days, "day")}`;
}
