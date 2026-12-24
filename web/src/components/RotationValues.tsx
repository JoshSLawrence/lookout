import { Lock } from "lucide-react";
import type { ReactNode } from "react";

import type { RotationBinding, RotationValues } from "../api/client";
import { rotationValueNames } from "../labels";
import { lockedByText, newBindingsUse, sourceText, valueText } from "../rotationValues";
import { DefinitionList } from "./ui";

/**
 * One of a Rotation binding's values, and, only if it differs, what a new
 * binding of its Team would have, and who Locks that.
 */
export function BindingValue({
  binding: b,
  field,
  teamName,
}: {
  binding: Pick<RotationBinding, "schedule" | "defaults">;
  field: keyof RotationValues;
  teamName?: string;
}) {
  const days = b.schedule[field];
  const now = b.defaults[field];
  const locked = lockedByText(now, teamName);
  return (
    <>
      <span className="text-fg tabular-nums">{valueText(field, days)}</span>
      {days !== now.days && (
        <span className="mt-0.5 block text-xs text-fg-3">
          {locked && <Lock aria-hidden size={12} className="mr-1 inline align-[-1px]" />}
          {newBindingsUse(now)}
          {locked && `, ${locked}`}.
        </span>
      )}
    </>
  );
}

/**
 * One of a Team's defaults, and whose it is: "30 days before expiry · Team
 * default", or the days and who Locks them.
 */
function ValueSource({
  values,
  field,
  teamName,
}: {
  values: RotationValues;
  field: keyof RotationValues;
  teamName?: string;
}) {
  const value = values[field];
  const locked = lockedByText(value, teamName);
  return (
    <span className="inline-flex flex-wrap items-center gap-x-2">
      <span className="text-fg tabular-nums">{valueText(field, value.days)}</span>
      {locked ? (
        <span className="inline-flex items-center gap-1 text-fg-3">
          <Lock aria-hidden size={12} className="shrink-0" />
          {locked}
        </span>
      ) : (
        <span className="text-fg-3">· {sourceText(value)}</span>
      )}
    </span>
  );
}

/**
 * The five values, each with whose default it is, as a definition list. Each
 * goes under its name where it's narrow, as on a phone.
 */
export function RotationValueList({
  values,
  teamName,
  first = [],
}: {
  values: RotationValues;
  /** The Team a Team Lock names. Without it, "this Team". */
  teamName?: string;
  /** Items before the five values, such as a Team's default Key Vault. */
  first?: { term: string; detail: ReactNode }[];
}) {
  return (
    <div className="@container">
      <DefinitionList
        className="@max-[520px]:grid-cols-1 @max-[520px]:gap-y-0.5 @max-[520px]:[&>dd]:mb-2"
        items={[
          ...first,
          ...rotationValueNames.map(([field, name]) => ({
            term: name,
            detail: <ValueSource values={values} field={field} teamName={teamName} />,
          })),
        ]}
      />
    </div>
  );
}
