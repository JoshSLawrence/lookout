import { useMatch, useRouterState } from "@tanstack/react-router";
import { useEffect, useState } from "react";

/**
 * Where each history entry's open rows are kept: in the tab's session
 * storage, by the entry's key, as the router keeps its scroll positions.
 * Not in history.state itself, as the router's history takes any change to
 * that for a navigation, which loads the page again.
 */
const storageKey = "lookout.open-rows.v1";

/** How many history entries' open rows are kept; the oldest go first. */
const MAX_ENTRIES = 100;

/** Each entry's open rows, by the entry's key, oldest entry first. */
type Store = Map<string, Set<string>>;

function isEntry(v: unknown): v is [string, string[]] {
  return (
    Array.isArray(v) &&
    v.length === 2 &&
    typeof v[0] === "string" &&
    Array.isArray(v[1]) &&
    v[1].every((row) => typeof row === "string")
  );
}

function load(): Store {
  try {
    const stored: unknown = JSON.parse(sessionStorage.getItem(storageKey) ?? "[]");
    return new Map(
      (Array.isArray(stored) ? stored : []).filter(isEntry).map(([k, rows]) => [k, new Set(rows)]),
    );
  } catch {
    // Without storage, or with something else in it, it starts afresh.
    return new Map();
  }
}

let store: Store | undefined;
function entries(): Store {
  store ??= load();
  return store;
}

let saving = false;
/** Saves the store once the changes of this moment are made. */
function save() {
  if (saving) return;
  saving = true;
  queueMicrotask(() => {
    saving = false;
    try {
      const all = [...entries()].map(([k, rows]) => [k, [...rows]]);
      sessionStorage.setItem(storageKey, JSON.stringify(all));
    } catch {
      // Without storage, a reload forgets them; Back and Forward still have them.
    }
  });
}

function record(entry: string, row: string, open: boolean) {
  const all = entries();
  let rows = all.get(entry);
  if (rows === undefined) {
    rows = new Set();
    all.set(entry, rows);
    for (const oldest of all.keys()) {
      if (all.size <= MAX_ENTRIES) break;
      all.delete(oldest);
    }
  } else if (rows.has(row) === open) {
    return;
  }
  if (open) rows.add(row);
  else rows.delete(row);
  save();
}

/**
 * Whether a row is open, such as an app registration's in a list, which is
 * kept with the history entry rather than in the URL (direction.md §3, Back
 * and Forward): Back, Forward and a reload open the rows that were open
 * when the entry was left, and a copied link opens none. row names it
 * within its page. A filter or a tab, which changes or opens an entry,
 * leaves open what's open.
 */
export function useEntryOpen(row: string): [boolean, (open: boolean) => void] {
  const entry = useRouterState({ select: (s) => s.location.state.__TSR_key ?? s.location.href });
  // The row's own page, not the one opening, whose rows may have the same names.
  const page = useMatch({ strict: false, select: (m) => m.pathname });
  const name = `${page} ${row}`;
  const [open, setOpen] = useState(() => entries().get(entry)?.has(name) === true);
  const [at, setAt] = useState(entry);
  if (at !== entry) {
    setAt(entry);
    // An entry left before, as on Back, as it was left; a new one as it is.
    const rows = entries().get(entry);
    if (rows !== undefined) setOpen(rows.has(name));
  }
  useEffect(() => {
    record(entry, name, open);
  }, [entry, name, open]);
  return [open, setOpen];
}
