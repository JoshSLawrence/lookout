import type { RotationValue, TransferPreview } from "./api/client";
import { plural } from "./labels";

// How the Transfer dialog (components/Claims.tsx) words what a transfer of an
// app registration to another Team moves, and where each value comes from
// before and after (#408).

/**
 * What the Transfer dialog's opening sentence says moves: "Its 3 Rotation
 * bindings, 1 exemption and its Notes go", or "Its Notes go".
 */
export function transferredThings(p: Pick<TransferPreview, "bindings" | "exemptions">): string {
  const things: string[] = [];
  if (p.bindings.length > 0) things.push(plural(p.bindings.length, "Rotation binding"));
  if (p.exemptions > 0) things.push(plural(p.exemptions, "exemption"));
  return things.length === 0 ? "Its Notes go" : `Its ${things.join(", ")} and its Notes go`;
}

/** Where a value comes from, naming the Team whose it is: "Payments Team default". */
export function transferSource(v: RotationValue, team: string): string {
  switch (v.source) {
    case "team":
      return `${team} Team default`;
    case "binding":
      return "this binding’s own";
    default:
      return "Organization default";
  }
}
