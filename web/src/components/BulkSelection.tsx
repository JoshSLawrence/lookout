import { hashKey } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";

import type { BulkActionName, BulkSelection, RotationValueField } from "../api/client";
import { selectionWords, type SelectionState } from "../bulkActions";
import { useSelection, type Selection } from "../useSelection";
import { BulkConfirmDialog } from "./BulkActions";
import type { SelectionAction, SelectionWords } from "./ui";

/** One action of a selection bar, as a page has its rows. */
export interface BarAction<Row> {
  action: BulkActionName;
  label: string;
  some: (applies: number, selected: number) => string;
  danger: boolean;
  /** Whether it applies to the row, as the row's own button's guess. */
  applies: (row: Row) => boolean;
}

/**
 * Selection on a list (bulk-actions.md §4, §5): the rows ticked, what the
 * bar says of them, its actions, and the dialog an action opens. Any
 * change to the list's query, its page size included, starts afresh.
 */
export function useBulkSelection<Row>({
  orgSlug,
  queryKey,
  rows,
  id,
  sendId = (rowId) => rowId,
  total,
  what,
  plural,
  actions,
  query,
  scope = {},
  startingValues,
  afterStart,
}: {
  orgSlug: string;
  /** The list's query key, with its page size: a new one clears the selection. */
  queryKey: readonly unknown[];
  /** The rows shown, or undefined while they load. */
  rows: readonly Row[] | undefined;
  id: (row: Row) => string;
  /** The ID the API takes for a row's, where it isn't the same. */
  sendId?: (id: string) => string;
  /** How many rows match, by the server. */
  total: number | undefined;
  /** What "all that match" names, such as the list's search: "that match “pat”". */
  what: string;
  /** What several rows are: "members", "Invitations". */
  plural: string;
  /** The bar's actions, in its order, the one that removes last. */
  actions: BarAction<Row>[];
  /** The selection of all that match, less those unticked, as the API takes it. */
  query: (except: string[]) => BulkSelection;
  /** What every selection from the list is of, by IDs or by its query: a Team's members' Team. */
  scope?: Pick<BulkSelection, "teamId">;
  /** The values an update to the defaults starts with ticked, by the list's filter. */
  startingValues?: RotationValueField[];
  /** Where focus goes once one has started: the table's heading. */
  afterStart: () => HTMLElement | null | undefined;
}): {
  selection: Selection;
  words: SelectionWords | undefined;
  barActions: SelectionAction[];
  dialog: ReactNode;
} {
  const shown = rows ?? [];
  const selection = useSelection({ key: hashKey(queryKey), rows: rows?.map(id), total });
  const [acting, setActing] = useState<{ action: BulkActionName; sent: BulkSelection }>();
  const words =
    selection.empty || total === undefined
      ? undefined
      : selectionWords({
          selection: selection.state,
          selected: selection.selected,
          total,
          shown: shown.length,
          allShownTicked: selection.head === "all",
          what,
          plural,
        });
  const sent = (state: SelectionState): BulkSelection =>
    state.kind === "ids"
      ? { ...scope, ids: [...state.ids].map(sendId) }
      : { ...scope, ...query([...state.except].map(sendId)) };
  // An action is there only if it applies to a selected row; with all that
  // match, the browser can't know, so it is, with no count (§3): the
  // dialog counts.
  const barActions = actions.flatMap((a): SelectionAction[] => {
    let label = a.label;
    if (selection.state.kind === "ids") {
      const ticked = shown.filter((r) => selection.isSelected(id(r)));
      const applies = ticked.filter((r) => a.applies(r)).length;
      if (applies === 0) return [];
      if (applies < ticked.length) label = a.some(applies, ticked.length);
    }
    return [
      {
        label: `${label}…`,
        danger: a.danger,
        onClick: () => {
          setActing({ action: a.action, sent: sent(selection.state) });
        },
      },
    ];
  });
  const dialog = acting && (
    <BulkConfirmDialog
      orgSlug={orgSlug}
      action={acting.action}
      selection={acting.sent}
      startingValues={startingValues}
      onClose={() => {
        setActing(undefined);
      }}
      onStarted={() => {
        selection.clear();
      }}
      afterStart={afterStart}
    />
  );
  return { selection, words, barActions, dialog };
}
