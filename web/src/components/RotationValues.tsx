import { Lock } from "lucide-react";
import type { ReactNode } from "react";

import type { RotationValue, RotationValues } from "../api/client";
import { lockedByText, rotationValueNames, sourceText } from "../rotationValues";
import { DefinitionList } from "./ui";

/**
 * One of a Rotation binding's values, or a Team's, and where it comes
 * from: "365 days · Team default", or the days and who Locks them.
 */
export function ValueSource({ value, teamName }: { value: RotationValue; teamName?: string }) {
  const locked = lockedByText(value, teamName);
  return (
    <span className="inline-flex flex-wrap items-center gap-x-2">
      <span className="text-fg tabular-nums">{value.days} days</span>
      {locked ? (
        <span className="inline-flex items-center gap-1 text-fg-3">
          <Lock aria-hidden size={12} />
          {locked}
        </span>
      ) : (
        <span className="text-fg-3">· {sourceText(value)}</span>
      )}
    </span>
  );
}

/** The four values, each with where it comes from, as a definition list. */
export function RotationValueList({
  values,
  teamName,
  first = [],
}: {
  values: RotationValues;
  /** The Team a Team Lock names. Without it, "this Team". */
  teamName?: string;
  /** Items before the four values, such as a Team's default Key Vault. */
  first?: { term: string; detail: ReactNode }[];
}) {
  return (
    <DefinitionList
      items={[
        ...first,
        ...rotationValueNames.map(([key, name]) => ({
          term: name,
          detail: <ValueSource value={values[key]} teamName={teamName} />,
        })),
      ]}
    />
  );
}
