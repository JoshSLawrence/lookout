import { useCallback, useSyncExternalStore } from "react";

/**
 * How many rows a table shows at a time, per browser, for each kind of
 * table: how many it opens with, how many Show more adds, and the API's
 * limit (lists-at-scale.md §4.2, D2). It's kept in
 * localStorage["lookout-rows:<table>"], as the theme is, and never in the
 * URL: it's how one person likes to read, not what they're reading.
 */

/** The choices, smallest first. The first is the default. */
export const rowsChoices = [25, 50, 100] as const;

export type RowsAtATime = (typeof rowsChoices)[number];

/** The default, which is never stored. */
export const defaultRows: RowsAtATime = rowsChoices[0];

/**
 * A kind of table, not one object's: every Team's Activity shares one
 * choice. Slice by slice, more lists join (lists-at-scale.md §10).
 */
export type RowsTable =
  | "admin-email-choices"
  | "app-registrations"
  | "audit"
  | "bulk-action-items"
  | "deliveries"
  | "differing-bindings"
  | "invitations"
  | "members"
  | "requests"
  | "team-members"
  | "teams"
  | "unregistered-vaults"
  | "vault-bindings";

export function rowsStorageKey(table: RowsTable): string {
  return `lookout-rows:${table}`;
}

export function isRowsAtATime(value: unknown): value is RowsAtATime {
  return rowsChoices.some((n) => n === value);
}

/**
 * The choices made on this page, which outlast storage that's blocked, as
 * in some private windows: the control still works until the page reloads.
 */
const chosen = new Map<RowsTable, RowsAtATime>();
const listeners = new Set<() => void>();

/** The table's rows at a time: the one chosen on this page, else the one stored, else the default. */
export function readRowsAtATime(table: RowsTable): RowsAtATime {
  const made = chosen.get(table);
  if (made !== undefined) return made;
  try {
    const stored = Number(localStorage.getItem(rowsStorageKey(table)));
    // Anything else stored, such as a size since removed, is ignored.
    if (isRowsAtATime(stored)) return stored;
  } catch {
    // Storage is blocked: nothing was stored.
  }
  return defaultRows;
}

/**
 * Sets the table's rows at a time, and stores it. The default is never
 * stored: choosing it removes the key, so a browser that never changes it
 * keeps its storage empty.
 */
export function setRowsAtATime(table: RowsTable, rows: RowsAtATime) {
  chosen.set(table, rows);
  try {
    if (rows === defaultRows) localStorage.removeItem(rowsStorageKey(table));
    else localStorage.setItem(rowsStorageKey(table), String(rows));
  } catch {
    // Nothing to do: the page keeps the choice until it reloads.
  }
  listeners.forEach((listener) => {
    listener();
  });
}

/** Forgets the choices made on this page, so the next read is from storage. For tests. */
export function resetRowsAtATime() {
  chosen.clear();
}

function subscribe(onChange: () => void) {
  listeners.add(onChange);
  return () => {
    listeners.delete(onChange);
  };
}

/**
 * The table's rows at a time, and a setter that stores it. Every component
 * that asks about the same table sees the same choice, and changes with it.
 */
export function useRowsAtATime(table: RowsTable): [RowsAtATime, (rows: RowsAtATime) => void] {
  const rows = useSyncExternalStore(subscribe, () => readRowsAtATime(table));
  const set = useCallback(
    (next: RowsAtATime) => {
      setRowsAtATime(table, next);
    },
    [table],
  );
  return [rows, set];
}
