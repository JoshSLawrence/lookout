import { useState } from "react";

import type { SelectionState } from "./bulkActions";

/** The heading's box: none ticked, some, or every row shown. */
export type HeadState = "none" | "some" | "all";

export interface Selection {
  /** What's selected, to send: the rows ticked by ID, or all that match, less those unticked. */
  state: SelectionState;
  /** How many are selected: of total when it's all that match, else of the rows shown. */
  selected: number;
  /** Whether nothing is selected. */
  empty: boolean;
  /** The heading's box. */
  head: HeadState;
  isSelected: (id: string) => boolean;
  /**
   * Ticks or unticks one row; with shift, every row between it and the
   * last box pressed, to the same.
   */
  toggle: (id: string, on: boolean, shift?: boolean) => void;
  /** The heading's box: ticks every row shown, or, when all are, unticks them. */
  toggleShown: () => void;
  /** Selects every row that matches the list's query, loaded or not. */
  selectAllMatching: () => void;
  clear: () => void;
}

interface Held {
  /** The list's query, as a key: a new one starts afresh. */
  key: string;
  state: SelectionState;
  /** The last box pressed, for Shift. */
  last: string | undefined;
}

const none = (key: string): Held => ({
  key,
  state: { kind: "ids", ids: new Set() },
  last: undefined,
});

/**
 * The rows ticked in a table with selection (bulk-actions.md §4, §5): the
 * IDs, or "all that match" with its exceptions, and the last box pressed.
 * A new query key, a change of search, filter, sort or page size, clears
 * it; Show more keeps it, as its key is the same; a reload keeps it by ID,
 * and a row that has left the rows shown leaves it. It isn't kept with
 * the history entry, nor in the URL: leaving the page clears it (§4.3,
 * §4.4).
 */
export function useSelection({
  key,
  rows,
  total,
}: {
  /** The list's query, as a key. */
  key: string;
  /** The IDs of the rows shown, in order, or undefined while they load. */
  rows: readonly string[] | undefined;
  /** How many rows match, by the server. */
  total: number | undefined;
}): Selection {
  const [held, setHeld] = useState<Held>(() => none(key));
  let current = held;
  if (held.key !== key) {
    current = none(key);
    setHeld(current);
  }
  const shown = rows ?? [];
  const shownSet = new Set(shown);
  const { state } = current;
  // A row ticked by ID that has left the rows shown, such as after a
  // reload, leaves the selection.
  const ids =
    state.kind === "ids" ? new Set([...state.ids].filter((id) => shownSet.has(id))) : undefined;
  const effective: SelectionState = ids ? { kind: "ids", ids } : state;
  const isSelected = (id: string) =>
    effective.kind === "ids" ? effective.ids.has(id) : !effective.except.has(id);
  const ticked = shown.filter(isSelected).length;
  const selected =
    effective.kind === "ids"
      ? effective.ids.size
      : Math.max(0, (total ?? shown.length) - effective.except.size);
  const head: HeadState =
    ticked === 0 ? "none" : ticked === shown.length && shown.length > 0 ? "all" : "some";

  const update = (f: (h: Held) => Held) => {
    setHeld((h) => (h.key === key ? f(h) : f(none(key))));
  };
  const set = (s: SelectionState, id: string, on: boolean): SelectionState => {
    if (s.kind === "ids") {
      const next = new Set(s.ids);
      if (on) next.add(id);
      else next.delete(id);
      return { kind: "ids", ids: next };
    }
    const except = new Set(s.except);
    if (on) except.delete(id);
    else except.add(id);
    return { kind: "all", except };
  };

  return {
    state: effective,
    selected,
    empty: selected === 0,
    head,
    isSelected,
    toggle: (id, on, shift = false) => {
      update((h) => {
        let s: SelectionState =
          h.state.kind === "ids"
            ? { kind: "ids", ids: new Set([...h.state.ids].filter((i) => shownSet.has(i))) }
            : h.state;
        const from = shift && h.last !== undefined ? shown.indexOf(h.last) : -1;
        const to = shown.indexOf(id);
        if (from >= 0 && to >= 0) {
          for (let i = Math.min(from, to); i <= Math.max(from, to); i++) {
            const row = shown[i];
            if (row !== undefined) s = set(s, row, on);
          }
        } else {
          s = set(s, id, on);
        }
        return { ...h, state: s, last: id };
      });
    },
    toggleShown: () => {
      update((h) => {
        // Every row shown is ticked: untick them, which, from all that
        // match, starts afresh, as nothing shown is selected.
        if (head === "all") {
          return h.state.kind === "all"
            ? none(key)
            : { ...h, state: { kind: "ids", ids: new Set() } };
        }
        if (h.state.kind === "all") {
          const except = new Set(h.state.except);
          for (const id of shown) except.delete(id);
          return { ...h, state: { kind: "all", except } };
        }
        return { ...h, state: { kind: "ids", ids: new Set(shown) } };
      });
    },
    selectAllMatching: () => {
      update((h) => ({ ...h, state: { kind: "all", except: new Set() } }));
    },
    clear: () => {
      update(() => none(key));
    },
  };
}
