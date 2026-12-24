import type { BindingDiffers, BulkAction, DifferingBindingFilters } from "./api/client";
import { counted, rotationValueNames } from "./labels";
import type { ValueField } from "./updateToDefaults";

// Updating Rotation bindings to the current defaults, in bulk
// (defaults-grandfathering.md §2, "Update many"): its words and arithmetic,
// apart from the components that show them, as bulkMembers.ts has the lists
// of people's.

/** The one bulk action of the Rotation bindings that differ from the current defaults. */
export const UPDATE_TO_DEFAULTS = "rotation_bindings.update_to_defaults";

/** Whether the action is of Rotation bindings. */
export function onBindings(action: string): action is typeof UPDATE_TO_DEFAULTS {
  return action === UPDATE_TO_DEFAULTS;
}

/**
 * Update to current defaults, the bar's one action. It applies to every row
 * the list has: it lists only those that differ, to whoever may edit them.
 */
export const updateToDefaults = {
  action: UPDATE_TO_DEFAULTS,
  label: "Update to current defaults",
  some: (applies: number, selected: number) =>
    `Update ${applies.toLocaleString()} of ${selected.toLocaleString()} to current defaults`,
  danger: false,
  applies: () => true,
} as const;

/** What the "Differs in" filter offers, in its order. */
export const differsOptions: [BindingDiffers, string][] = [
  ["any", "Any value"],
  ...rotationValueNames.flatMap(([field, name]): [BindingDiffers, string][] =>
    field === "lifetimeDays"
      ? [
          [field, name],
          ["lifetimeOverLongest", "Lifetime over the longest allowed"],
        ]
      : [[field, name]],
  ),
];

/** The value the filter is about, or undefined for any. */
export function filteredValue(differs: BindingDiffers): ValueField | undefined {
  if (differs === "any") return undefined;
  return differs === "lifetimeOverLongest" ? "lifetimeDays" : differs;
}

/** The filter as the status line and a result page say it: "any value differs", "Lifetime differs". */
export function differsSaid(differs: BindingDiffers): string {
  if (differs === "any") return "any value differs";
  const name = differsOptions.find(([d]) => d === differs)?.[1] ?? "";
  return differs === "lifetimeOverLongest" ? name : `${name} differs`;
}

/** What "all that match" names: the search, when it's the only filter, or just those that match. */
export function bindingsMatchWhat({ q, teamId, differs }: DifferingBindingFilters): string {
  return q !== undefined && teamId === undefined && differs === undefined
    ? `that match “${q}”`
    : "that match";
}

/** The values the dialog starts with ticked: the one the list is filtered to, or all five. */
export function startingValues(differs: BindingDiffers): ValueField[] {
  const only = filteredValue(differs);
  return only ? [only] : rotationValueNames.map(([field]) => field);
}

/** How many would rotate straight away if exactly these values were updated. */
export function rotationsFor(
  b: Pick<BulkAction, "rotations">,
  ticked: ReadonlySet<ValueField>,
): number {
  return (
    b.rotations?.find(
      (r) => r.values.length === ticked.size && r.values.every((v) => ticked.has(v)),
    )?.count ?? 0
  );
}

/** What the verb is, with its count: "Update 1,204 Rotation bindings". */
export function updateVerbCount(n: number): string {
  return `Update ${counted(n, "Rotation binding")}`;
}

/** The dialog's paragraph: whose defaults, and what stays. */
export function updateConsequence(b: BulkAction): string {
  return b.counts.waiting === 1
    ? "It takes its own Team’s current default for the values ticked. Nothing unticked changes."
    : "Each takes its own Team’s current default for the values ticked. Nothing unticked changes.";
}

/** What the line says of the rows skipped as it ran, each kind in a sentence. */
export function updateSkippedWords(b: BulkAction): string[] {
  const n = (k: number) => k.toLocaleString();
  const skipped = (reason?: string) =>
    b.skipped
      .filter((s) => s.asItRan && (reason === undefined || s.reason === reason))
      .reduce((sum, s) => sum + s.count, 0);
  const left = skipped("left_as_it_is");
  const nothing = skipped("nothing_to_update");
  const deleted = skipped("already_deleted");
  const other = skipped() - left - nothing - deleted;
  return [
    left > 0 &&
      (left === 1
        ? "1 was left as it is, and its result says why."
        : `${n(left)} were left as they are, and each one’s result says why.`),
    nothing > 0 && `${n(nothing)} had nothing to update.`,
    deleted > 0 &&
      (deleted === 1
        ? "1 was already deleted by the time Lookout came to it."
        : `${n(deleted)} were already deleted by the time Lookout came to them.`),
    other > 0 &&
      (other === 1
        ? "1 more was skipped as Lookout came to it."
        : `${n(other)} more were skipped as Lookout came to them.`),
  ].filter((w): w is string => typeof w === "string");
}

/** The bold part of how one ended: "Updated 1,204 Rotation bindings to current defaults.". */
export function updateEndingLead(b: BulkAction): string {
  return b.counts.done === 0
    ? "Nothing was updated."
    : `Updated ${counted(b.counts.done, "Rotation binding")} to current defaults.`;
}
