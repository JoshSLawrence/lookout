import { useMatch, useRouterState } from "@tanstack/react-router";
import { useEffect, useState } from "react";

import { EntryMemory, entryKey } from "./entryMemory";

/** Each history entry's open rows, by the entry's key. */
const openRows = new EntryMemory<ReadonlySet<string>>();

function record(entry: string, row: string, open: boolean) {
  const rows = openRows.get(entry);
  if (rows?.has(row) === open) return;
  const next = new Set(rows);
  if (open) next.add(row);
  else next.delete(row);
  openRows.set(entry, next);
}

/**
 * Closes every row a page has open in a history entry, as a paged list
 * does once it comes back without its rows (lists-at-scale.md §4.5): the
 * rows that were open aren't there. page is its pathname.
 */
export function forgetOpenRows(entry: string, page: string) {
  const rows = openRows.get(entry);
  if (rows === undefined) return;
  const kept = [...rows].filter((name) => !name.startsWith(`${page} `));
  if (kept.length < rows.size) openRows.set(entry, new Set(kept));
}

/**
 * Whether a row is open, such as an app registration's in a list, which is
 * kept with the history entry rather than in the URL (direction.md §3, Back
 * and Forward): Back and Forward open the rows that were open when the
 * entry was left, and a copied link opens none. It's kept in memory, not
 * browser storage, so a reload or a new tab opens none either. row names it
 * within its page. A filter or a tab, which changes or opens an entry,
 * leaves open what's open.
 */
export function useEntryOpen(row: string): [boolean, (open: boolean) => void] {
  const entry = useRouterState({ select: (s) => entryKey(s.location) });
  // The row's own page, not the one opening, whose rows may have the same names.
  const page = useMatch({ strict: false, select: (m) => m.pathname });
  const name = `${page} ${row}`;
  const [open, setOpen] = useState(() => openRows.get(entry)?.has(name) === true);
  const [at, setAt] = useState(entry);
  if (at !== entry) {
    setAt(entry);
    // An entry left before, as on Back, as it was left; a new one as it is.
    const rows = openRows.get(entry);
    if (rows !== undefined) setOpen(rows.has(name));
  }
  useEffect(() => {
    record(entry, name, open);
  }, [entry, name, open]);
  return [open, setOpen];
}
